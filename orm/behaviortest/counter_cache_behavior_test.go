package behaviortest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// The entities of CounterCacheBehaviorTest's fixtures.
type (
	CCUser struct {
		orm.Entity
		ID             int
		Name           string
		PostCount      int
		CommentCount   int
		PostsPublished int
	}
	CCCategory struct {
		orm.Entity
		ID        int
		Name      string
		PostCount int
	}
	CCPost struct {
		orm.Entity
		ID                int
		Title             string
		UserID            *int
		CategoryID        *int
		Published         bool
		User              *CCUser
		Category          *CCCategory
		UserCategoryPosts []CCUserCategoryPost
	}
	CCComment struct {
		orm.Entity
		ID     int
		Title  string
		UserID *int
		User   *CCUser
	}
	CCUserCategoryPost struct {
		orm.Entity
		ID         int
		CategoryID int
		UserID     int
		PostCount  int
	}
)

// ccTables are the fixture tables, with no associations or behaviors.
type ccTables struct {
	users      *orm.Table[CCUser]
	categories *orm.Table[CCCategory]
	posts      *orm.Table[CCPost]
	comments   *orm.Table[CCComment]
	ucp        *orm.Table[CCUserCategoryPost]
	conn       *database.Connection
}

// counterCacheFixtures makes CakePHP's counter cache fixtures: users
// Alexander (2 posts, 2 comments, 1 published) and Steven (1, 1, 1);
// categories Sport (1 post) and Music (2); posts Rock and Roll (user 1,
// category 1, unpublished), Music (1, 2, published), Food (2, 2,
// published); three comments; user/category post counts.
func counterCacheFixtures(t *testing.T, kind, dsn string) ccTables {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE counter_cache_users (id " + pk + ", name VARCHAR(255) NOT NULL, post_count INTEGER NULL, comment_count INTEGER NULL, posts_published INTEGER NULL)",
		"CREATE TABLE counter_cache_categories (id " + pk + ", name VARCHAR(255) NOT NULL, post_count INTEGER NULL)",
		"CREATE TABLE counter_cache_posts (id " + pk + ", title VARCHAR(255), user_id INTEGER NULL, category_id INTEGER NULL, published BOOLEAN NOT NULL DEFAULT FALSE)",
		"CREATE TABLE counter_cache_comments (id " + pk + ", title VARCHAR(255), user_id INTEGER NULL)",
		"CREATE TABLE counter_cache_user_category_posts (id " + pk + ", category_id INTEGER NOT NULL, user_id INTEGER NOT NULL, post_count INTEGER NULL)",
		"INSERT INTO counter_cache_users (name, post_count, comment_count, posts_published) VALUES ('Alexander', 2, 2, 1), ('Steven', 1, 1, 1)",
		"INSERT INTO counter_cache_categories (name, post_count) VALUES ('Sport', 1), ('Music', 2)",
		"INSERT INTO counter_cache_posts (title, user_id, category_id, published) VALUES ('Rock and Roll', 1, 1, FALSE), ('Music', 1, 2, TRUE), ('Food', 2, 2, TRUE)",
		"INSERT INTO counter_cache_comments (title, user_id) VALUES ('First Comment', 1), ('Second Comment', 1), ('Third Comment', 2)",
		"INSERT INTO counter_cache_user_category_posts (category_id, user_id, post_count) VALUES (1, 1, 1), (2, 1, 1), (2, 2, 1)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return ccTables{
		users:      orm.NewTable[CCUser](orm.TableConfig{Alias: "Users", Table: "counter_cache_users", Connection: name}),
		categories: orm.NewTable[CCCategory](orm.TableConfig{Alias: "Categories", Table: "counter_cache_categories", Connection: name}),
		posts:      orm.NewTable[CCPost](orm.TableConfig{Alias: "Post", Table: "counter_cache_posts", Connection: name}),
		comments:   orm.NewTable[CCComment](orm.TableConfig{Alias: "Comment", Table: "counter_cache_comments", Connection: name}),
		ucp:        orm.NewTable[CCUserCategoryPost](orm.TableConfig{Alias: "UserCategoryPosts", Table: "counter_cache_user_category_posts", Connection: name}),
		conn:       conn,
	}
}

// postsWithUsers is the fixture with Post belongsTo Users and the
// CounterCache behavior configured with counters.
func postsWithUsers(t *testing.T, kind, dsn string, counters ...orm.Counter) (ccTables, *orm.CounterCacheBehavior) {
	t.Helper()
	f := counterCacheFixtures(t, kind, dsn)
	orm.AddBelongsTo(f.posts, "Users", f.users, orm.BelongsToConfig{})
	b := &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{"Users": counters}}
	f.posts.AddBehavior("CounterCache", b)
	return f, b
}

func ccUser(t *testing.T, f ccTables, id int) *CCUser {
	t.Helper()
	u, err := f.users.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func ccCategory(t *testing.T, f ccTables, id int) *CCCategory {
	t.Helper()
	c, err := f.categories.Get(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func ccNewPost() *CCPost {
	one := 1
	return &CCPost{Title: "Test 123", UserID: &one}
}

func ccSave[E any](t *testing.T, ctx context.Context, table *orm.Table[E], e *E) {
	t.Helper()
	if saved, err := table.Save(ctx, e); err != nil || !saved {
		t.Fatalf("Save = %v, %v", saved, err)
	}
}

// publishedFinder is PublishedPostsTable::findPublished as a behavior
// finder.
type publishedFinder struct{}

func (publishedFinder) FindPublished(q orm.AnyQuery, _ ...any) (orm.AnyQuery, error) {
	return q.Where(map[string]any{"published": true}), nil
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testAdd, ORM/Behavior/CounterCacheBehaviorTest::testAddIgnore
// Adding a post counts it on its user, unless the save asks to leave the
// counters alone (a bulk import fixing them afterwards).
func TestCounterCacheAdd(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "post_count"})
		if n := ccUser(t, f, 1).PostCount; n != 2 {
			t.Fatalf("before = %d", n)
		}
		ccSave(t, ctx, f.posts, ccNewPost())
		if n := ccUser(t, f, 1).PostCount; n != 3 {
			t.Errorf("after add = %d, want 3", n)
		}
		ccSave(t, orm.WithoutCounterCache(ctx), f.posts, ccNewPost())
		if n := ccUser(t, f, 1).PostCount; n != 3 {
			t.Errorf("after an ignored add = %d, want 3", n)
		}
	})
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testAddScope, ORM/Behavior/CounterCacheBehaviorTest::testMultiple
// A counter with conditions counts only the matching rows, and several
// counters of one association are kept side by side.
func TestCounterCacheScopeAndMultiple(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f, _ := postsWithUsers(t, kind, dsn,
			orm.Counter{Field: "post_count"},
			orm.Counter{Field: "posts_published", Conditions: map[string]any{"published": true}})
		before := ccUser(t, f, 1)
		e := ccNewPost()
		e.Published = true
		ccSave(t, ctx, f.posts, e)
		after := ccUser(t, f, 1)
		if before.PostsPublished != 1 || after.PostsPublished != 2 || before.PostCount != 2 || after.PostCount != 3 {
			t.Errorf("published %d → %d, posts %d → %d", before.PostsPublished, after.PostsPublished, before.PostCount, after.PostCount)
		}
		ccSave(t, ctx, f.posts, ccNewPost())
		if u := ccUser(t, f, 1); u.PostsPublished != 2 || u.PostCount != 4 {
			t.Errorf("an unpublished post: published %d, posts %d", u.PostsPublished, u.PostCount)
		}
	})
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testSaveWithNullForeignKey
// A row that belongs to nothing updates no counter and does not fail.
func TestCounterCacheNullForeignKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		f := counterCacheFixtures(t, kind, dsn)
		orm.AddBelongsTo(f.comments, "Users", f.users, orm.BelongsToConfig{})
		f.comments.AddBehavior("CounterCache", &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{"Users": {{Field: "comment_count"}}}})
		ccSave(t, context.Background(), f.comments, &CCComment{Title: "Orphan comment"})
		if u := ccUser(t, f, 1); u.CommentCount != 2 {
			t.Errorf("comment_count = %d", u.CommentCount)
		}
	})
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testDelete, ORM/Behavior/CounterCacheBehaviorTest::testDeleteIgnore
// Deleting a post counts its user's posts again, unless the delete asks
// to leave the counters alone.
func TestCounterCacheDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "post_count"})
		posts, err := f.posts.Find().OrderByAsc("Post.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if deleted, err := f.posts.Delete(orm.WithoutCounterCache(ctx), &posts[0]); err != nil || !deleted {
			t.Fatal(deleted, err)
		}
		if n := ccUser(t, f, 1).PostCount; n != 2 {
			t.Errorf("after an ignored delete = %d, want 2", n)
		}
		if deleted, err := f.posts.Delete(ctx, &posts[1]); err != nil || !deleted {
			t.Fatal(deleted, err)
		}
		if n := ccUser(t, f, 1).PostCount; n != 0 {
			t.Errorf("after delete = %d, want 0 (both of its posts are gone)", n)
		}
	})
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testUpdate
// Moving a post to another user and category recounts both the new and
// the old ones; moving it to none recounts the old ones only, and back
// recounts the new ones.
func TestCounterCacheUpdate(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f := counterCacheFixtures(t, kind, dsn)
		orm.AddBelongsTo(f.posts, "Users", f.users, orm.BelongsToConfig{})
		orm.AddBelongsTo(f.posts, "Categories", f.categories, orm.BelongsToConfig{})
		f.posts.AddBehavior("CounterCache", &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{
			"Users": {{Field: "post_count"}}, "Categories": {{Field: "post_count"}},
		}})
		counts := func() [4]int {
			return [4]int{ccUser(t, f, 1).PostCount, ccUser(t, f, 2).PostCount, ccCategory(t, f, 1).PostCount, ccCategory(t, f, 2).PostCount}
		}
		if got := counts(); got != [4]int{2, 1, 1, 2} {
			t.Fatalf("before = %v", got)
		}
		post, err := f.posts.Find().OrderByAsc("Post.id").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, step := range []struct {
			data map[string]any
			want [4]int
		}{
			{map[string]any{"user_id": 2, "category_id": 2}, [4]int{1, 2, 0, 3}},
			{map[string]any{"user_id": nil, "category_id": nil}, [4]int{1, 1, 0, 2}},
			{map[string]any{"user_id": 2, "category_id": 2}, [4]int{1, 2, 0, 3}},
		} {
			if err := f.posts.PatchEntity(ctx, post, step.data); err != nil {
				t.Fatal(err)
			}
			ccSave(t, ctx, f.posts, post)
			if got := counts(); got != step.want {
				t.Errorf("after %v: %v, want %v", step.data, got, step.want)
			}
		}
	})
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testCustomFind, ORM/Behavior/CounterCacheBehaviorTest::testCustomFindWithoutSubquery
// A counter can count through a finder, in a subquery or with a count
// query of its own.
func TestCounterCacheFinder(t *testing.T) {
	for _, noSub := range []bool{false, true} {
		run := func(t *testing.T) {
			testdb.Run(t, func(t *testing.T, kind, dsn string) {
				f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "posts_published", Finder: "published", NoSubquery: noSub})
				f.posts.AddBehavior("Published", publishedFinder{})
				e := ccNewPost()
				e.Published = true
				ccSave(t, context.Background(), f.posts, e)
				if n := ccUser(t, f, 1).PostsPublished; n != 2 {
					t.Errorf("NoSubquery %v: posts_published = %d, want 2", noSub, n)
				}
			})
		}
		t.Run(map[bool]string{false: "subquery", true: "count"}[noSub], run)
	}
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testLambdaNumber, ORM/Behavior/CounterCacheBehaviorTest::testLambdaFalse
// A Count func gets the saved entity and the table and gives the value;
// nil leaves the counter alone.
func TestCounterCacheFunc(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		var value any = 2
		entity := ccNewPost()
		var f ccTables
		f, _ = postsWithUsers(t, kind, dsn, orm.Counter{Field: "posts_published", Count: func(_ context.Context, ev *event.Event, e any, table orm.AnyTable, original bool) (any, error) {
			if e != any(entity) || table != orm.AnyTable(f.posts) || original || ev.Name() != orm.EventAfterSave {
				t.Errorf("entity %p, table %v, original %v, event %s", e, table, original, ev.Name())
			}
			return value, nil
		}})
		ccSave(t, ctx, f.posts, entity)
		if n := ccUser(t, f, 1).PostsPublished; n != 2 {
			t.Errorf("after a func returning 2: %d", n)
		}
		value = nil
		entity = ccNewPost()
		ccSave(t, ctx, f.posts, entity)
		if n := ccUser(t, f, 1).PostsPublished; n != 2 {
			t.Errorf("after a func returning nil: %d, want it left at 2", n)
		}
	})
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testLambdaNumberUpdate, ORM/Behavior/CounterCacheBehaviorTest::testLambdaSubquery
// When a save changes the foreign key the func is also asked for the old
// target (original true); a func may answer with a query, which the
// UPDATE runs as a subquery.
func TestCounterCacheFuncUpdateAndSubquery(t *testing.T) {
	t.Run("update", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			ctx := context.Background()
			f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "posts_published", Count: func(_ context.Context, _ *event.Event, _ any, _ orm.AnyTable, original bool) (any, error) {
				if original {
					return 1, nil
				}
				return 2, nil
			}})
			e := ccNewPost()
			ccSave(t, ctx, f.posts, e)
			if n := ccUser(t, f, 1).PostsPublished; n != 2 {
				t.Errorf("between = %d", n)
			}
			two := 2
			e.UserID = &two
			e.SetDirty("user_id", true)
			ccSave(t, ctx, f.posts, e)
			if u1, u2 := ccUser(t, f, 1).PostsPublished, ccUser(t, f, 2).PostsPublished; u1 != 1 || u2 != 2 {
				t.Errorf("after the move: user 1 %d (want 1), user 2 %d (want 2)", u1, u2)
			}
		})
	})
	t.Run("subquery", func(t *testing.T) {
		testdb.Run(t, func(t *testing.T, kind, dsn string) {
			f, _ := postsWithUsers(t, kind, dsn, orm.Counter{Field: "posts_published", Count: func(_ context.Context, _ *event.Event, _ any, table orm.AnyTable, _ bool) (any, error) {
				conn, err := table.Connection()
				if err != nil {
					return nil, err
				}
				return conn.SelectQuery().Select(4), nil
			}})
			ccSave(t, context.Background(), f.posts, ccNewPost())
			if n := ccUser(t, f, 1).PostsPublished; n != 4 {
				t.Errorf("posts_published = %d, want 4", n)
			}
		})
	})
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testBindingKey
// The counter is kept on the target rows the association's binding key
// selects, not on the target's primary key, here a key of two columns:
// the row of user 1 in category 2 counts the posts of that user in that
// category, and the row of user 2 in category 2 is left alone.
func TestCounterCacheBindingKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f := counterCacheFixtures(t, kind, dsn)
		orm.AddHasMany(f.posts, "UserCategoryPosts", f.ucp, orm.HasManyConfig{
			BindingKey: []string{"category_id", "user_id"}, ForeignKey: []string{"category_id", "user_id"},
		})
		f.posts.AddBehavior("CounterCache", &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{"UserCategoryPosts": {{Field: "post_count"}}}})
		row := func(user int) int {
			r, err := f.ucp.Find().Where(map[string]any{"user_id": user, "category_id": 2}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return r.PostCount
		}
		before1, before2 := row(1), row(2)
		if before1 != 1 {
			t.Fatalf("before = %d", before1)
		}
		e := ccNewPost()
		two := 2
		e.CategoryID = &two
		ccSave(t, ctx, f.posts, e)
		if n := row(1); n != 2 {
			t.Errorf("after = %d, want 2 (user 1's posts in category 2)", n)
		}
		if n := row(2); n != before2 {
			t.Errorf("user 2's row = %d, want %d unchanged", n, before2)
		}
	})
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testIgnoreDirty, ORM/Behavior/CounterCacheBehaviorTest::testIgnoreDirtyMixed
// A counter set by hand on the associated entity in the same save is
// kept when the counter says IgnoreDirty; others are recounted.
func TestCounterCacheIgnoreDirty(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		run := func(t *testing.T) {
			testdb.Run(t, func(t *testing.T, kind, dsn string) {
				ctx := context.Background()
				counters := []orm.Counter{{Field: "post_count", IgnoreDirty: true}, {Field: "comment_count", IgnoreDirty: true}}
				data := map[string]any{"id": 1, "post_count": 10, "comment_count": 10}
				want := [3]int{10, 10, 1}
				if mixed {
					counters = counters[:1]
					delete(data, "comment_count")
					want = [3]int{10, 2, 1}
				}
				f, _ := postsWithUsers(t, kind, dsn, counters...)
				post, err := f.posts.Find().Contain("Users").Where(map[string]any{"title": "Rock and Roll"}).FirstOrFail(ctx)
				if err != nil {
					t.Fatal(err)
				}
				if err := f.posts.PatchEntity(ctx, post, map[string]any{"posts_published": true, "user": data}); err != nil {
					t.Fatal(err)
				}
				ccSave(t, ctx, f.posts, post)
				u := ccUser(t, f, 1)
				if got := [3]int{u.PostCount, u.CommentCount, u.PostsPublished}; got != want {
					t.Errorf("mixed %v: %v, want %v", mixed, got, want)
				}
			})
		}
		t.Run(map[bool]string{false: "all", true: "mixed"}[mixed], run)
	}
}

// Ports: ORM/Behavior/CounterCacheBehaviorTest::testUpdateCounterCache, ORM/Behavior/CounterCacheBehaviorTest::testUpdateCounterCacheSkipsClosureButContinues
// UpdateCounterCache recounts every target row, or one page of them,
// skipping Count funcs without stopping at them.
func TestCounterCacheUpdateCounterCache(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		f, b := postsWithUsers(t, kind, dsn,
			orm.Counter{Field: "posts_published", Count: func(context.Context, *event.Event, any, orm.AnyTable, bool) (any, error) {
				return nil, errors.New("funcs are never called by UpdateCounterCache")
			}},
			orm.Counter{Field: "post_count"})
		reset := func() {
			if _, err := f.users.UpdateAll(ctx, map[string]any{"post_count": 0}, nil); err != nil {
				t.Fatal(err)
			}
		}
		reset()
		if err := b.UpdateCounterCache(ctx, "Users", 0, 0); err != nil {
			t.Fatal(err)
		}
		if u1, u2 := ccUser(t, f, 1).PostCount, ccUser(t, f, 2).PostCount; u1 != 2 || u2 != 1 {
			t.Errorf("all pages: %d, %d", u1, u2)
		}
		reset()
		if err := b.UpdateCounterCache(ctx, "", 1, 2); err != nil {
			t.Fatal(err)
		}
		if u1, u2 := ccUser(t, f, 1).PostCount, ccUser(t, f, 2).PostCount; u1 != 0 || u2 != 1 {
			t.Errorf("page 2 of 1: %d, %d", u1, u2)
		}
		if err := b.UpdateCounterCache(ctx, "Authors", 0, 0); !errors.Is(err, orm.ErrCounterCache) {
			t.Errorf("unknown association: %v", err)
		}
	})
}

// A counter without a field is refused when the behavior is loaded, and
// a counter of an association the table lacks fails the save.
func TestCounterCacheConfigErrors(t *testing.T) {
	posts := orm.NewTable[CCPost](orm.TableConfig{Alias: "Post"})
	err := posts.Behaviors().Load("CounterCache", &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{"Users": {{}}}})
	if !errors.Is(err, orm.ErrCounterCache) {
		t.Errorf("Load = %v", err)
	}
	b := &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{"Users": {{Field: "post_count"}}}}
	posts.AddBehavior("CounterCache", b)
	if err := b.AfterDelete(context.Background(), event.New(orm.EventAfterDelete, posts, nil), ccNewPost()); !errors.Is(err, orm.ErrUnknownAssociation) {
		t.Errorf("AfterDelete = %v", err)
	}
}
