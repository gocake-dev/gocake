package behaviortest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// ccFirstPost returns the fixture's first post, Rock and Roll (user 1).
func ccFirstPost(t *testing.T, f ccTables) *CCPost {
	t.Helper()
	post, err := f.posts.Find().OrderByAsc("Post.id").First(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return post
}

// ccSpoilCounts sets every user's post_count to 99, so that a recount
// shows.
func ccSpoilCounts(t *testing.T, f ccTables) {
	t.Helper()
	if _, err := f.conn.Execute(context.Background(), "UPDATE counter_cache_users SET post_count = 99"); err != nil {
		t.Fatal(err)
	}
}

// A post moved to another user by setting its belongsTo target recounts
// the user it leaves as well as the one it joins, although the foreign
// key changes only when the target is saved, after Model.beforeSave
// (CakePHP's afterSave reads extractOriginalChanged after the parents
// were saved). Otherwise the old parent keeps counting a post it lost.
func TestCounterCacheBelongsToTargetChangesKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "post_count"})
		post := ccFirstPost(t, f)
		post.User = ccUser(t, f, 2)
		post.SetDirty("user", true)
		ccSave(t, ctx, f.posts, post)
		if got := [2]int{ccUser(t, f, 1).PostCount, ccUser(t, f, 2).PostCount}; got != [2]int{1, 2} {
			t.Errorf("after moving to stored user 2: %v, want [1 2]", got)
		}

		post.User = &CCUser{Name: "Newcomer"}
		post.SetDirty("user", true)
		ccSave(t, ctx, f.posts, post)
		if post.UserID == nil || *post.UserID != post.User.ID {
			t.Fatalf("user_id = %v, want the new user's id %d", post.UserID, post.User.ID)
		}
		if got := [2]int{ccUser(t, f, 2).PostCount, ccUser(t, f, post.User.ID).PostCount}; got != [2]int{1, 1} {
			t.Errorf("after moving to a new user: %v, want [1 1]", got)
		}
	})
}

// A foreign key a later Model.beforeSave listener changes, by plain
// assignment, recounts the old parent too: what counts is the stored
// row, not when or how the key changed.
func TestCounterCacheKeyChangedByLaterListener(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "post_count"})
		f.posts.OnBeforeSave(func(_ context.Context, _ *event.Event, p *CCPost, _ bool) error {
			two := 2
			p.UserID = &two
			p.SetDirty("user_id", true)
			return nil
		})
		post := ccFirstPost(t, f)
		if err := f.posts.PatchEntity(ctx, post, map[string]any{"title": "Moved"}); err != nil {
			t.Fatal(err)
		}
		ccSave(t, ctx, f.posts, post)
		if got := [2]int{ccUser(t, f, 1).PostCount, ccUser(t, f, 2).PostCount}; got != [2]int{1, 2} {
			t.Errorf("counts = %v, want [1 2]", got)
		}
	})
}

// Deleting a post whose foreign key was changed in memory recounts both
// the user it names now and the one its row named
// (CounterCacheBehavior::afterDelete -> _processAssociation ->
// extractOriginalChanged), so the user that really lost the post is
// corrected.
func TestCounterCacheDeleteChangedKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "post_count"})
		post := ccFirstPost(t, f)
		two := 2
		post.UserID = &two
		ccSpoilCounts(t, f)
		if deleted, err := f.posts.Delete(ctx, post); err != nil || !deleted {
			t.Fatal(deleted, err)
		}
		if got := [2]int{ccUser(t, f, 1).PostCount, ccUser(t, f, 2).PostCount}; got != [2]int{1, 1} {
			t.Errorf("counts = %v, want [1 1]", got)
		}
	})
}

// A save stopped after Model.beforeSave leaves nothing behind for the
// next save of the same entity: an IgnoreDirty hit of the failed save
// must not skip the counter of a later one that writes no counter.
func TestCounterCacheFailedSaveLeavesNoState(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "post_count", IgnoreDirty: true})
		stop := true
		f.posts.OnBeforeSave(func(_ context.Context, ev *event.Event, _ *CCPost, _ bool) error {
			if stop {
				ev.StopPropagation()
				ev.SetResult(false)
			}
			return nil
		})
		post, err := f.posts.Find().Contain("Users").Where(map[string]any{"title": "Rock and Roll"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := f.posts.PatchEntity(ctx, post, map[string]any{"user": map[string]any{"id": 1, "post_count": 10}}); err != nil {
			t.Fatal(err)
		}
		if saved, err := f.posts.Save(ctx, post); err != nil || saved {
			t.Fatalf("stopped Save = %v, %v", saved, err)
		}
		stop = false
		post.User.Clean()
		ccSpoilCounts(t, f)
		if err := f.posts.PatchEntity(ctx, post, map[string]any{"title": "Retitled"}); err != nil {
			t.Fatal(err)
		}
		ccSave(t, ctx, f.posts, post)
		if n := ccUser(t, f, 1).PostCount; n != 2 {
			t.Errorf("post_count = %d, want 2 (recounted)", n)
		}
	})
}
