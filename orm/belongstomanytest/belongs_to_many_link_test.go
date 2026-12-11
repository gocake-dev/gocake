package belongstomanytest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Association/BelongsToManyTest::testLinkWithNotPersistedSource, ORM/Association/BelongsToManyTest::testLinkWithNotPersistedTarget, ORM/Association/BelongsToManyTest::testUnlinkWithNotPersistedSource, ORM/Association/BelongsToManyTest::testUnlinkWithNotPersistedTarget
// Links join two stored rows: linking or unlinking a source or a target
// that has no key yet is the caller's mistake, reported before anything
// is written.
func TestBelongsToManyLinkNeedsStoredEntities(t *testing.T) {
	posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts"})
	tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags"})
	assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{JoinTable: "tags_articles", ForeignKey: "post_id", TargetForeignKey: "tag_id"})
	ctx := context.Background()
	for name, call := range map[string]func(*ormtest.Post, []ormtest.Tag) (bool, error){
		"link":   func(p *ormtest.Post, ts []ormtest.Tag) (bool, error) { return assoc.Link(ctx, p, ts) },
		"unlink": func(p *ormtest.Post, ts []ormtest.Tag) (bool, error) { return assoc.Unlink(ctx, p, ts) },
	} {
		ok, err := call(&ormtest.Post{}, []ormtest.Tag{{ID: 2}, {ID: 3}})
		if ok || !errors.Is(err, orm.ErrSourceNotPersisted) || err.Error() != "orm: source entity needs to be persisted before links can be created or removed" {
			t.Errorf("%s with a new source = %v, %v", name, ok, err)
		}
		ok, err = call(&ormtest.Post{ID: 1}, []ormtest.Tag{{ID: 2}, {Name: "new"}})
		if ok || !errors.Is(err, orm.ErrTargetNotPersisted) || err.Error() != "orm: cannot link entities that have not been persisted yet" {
			t.Errorf("%s with a new target = %v, %v", name, ok, err)
		}
	}
}

// Ports: ORM/Association/BelongsToManyTest::testLinkSuccessSaveAppend, ORM/Association/BelongsToManyTest::testLinkSaveAppendSharedTarget, ORM/TableTest::testLinkBelongsToMany
// Link adds links without loading or saving the targets: the property
// gets the targets appended, the junction gets a row for each link it
// lacks (a link that exists is not written twice), and several sources
// may link the same target.
func TestBelongsToManyLink(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		posts, tags, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{SaveStrategy: orm.SaveAppend})
		assoc := ormtest.MustBTM[ormtest.Post, ormtest.Tag](posts)

		post, err := posts.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := assoc.Link(ctx, post, []ormtest.Tag{{ID: 2, Name: "add"}, {ID: 3, Name: "adder"}}); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if ids := []int{post.Tags[0].ID, post.Tags[1].ID}; len(post.Tags) != 2 || ids[0] != 2 || ids[1] != 3 {
			t.Errorf("in-memory tags %+v", post.Tags)
		}
		if got := ormtest.TagIDs(getPost(t, posts, 1).Tags); !slices.Equal(got, []int{1, 2, 3}) {
			t.Errorf("persisted tags %v", got)
		}
		if tag, err := tags.Get(ctx, 2); err != nil || tag.Name != "tag2" {
			t.Errorf("Link saved the target: %+v, %v", tag, err)
		}

		// A target shared by two sources.
		if _, err := conn.Execute(ctx, "DELETE FROM posts_tags"); err != nil {
			t.Fatal(err)
		}
		one, _ := posts.Get(ctx, 1)
		two, _ := posts.Get(ctx, 2)
		tagTwo, _ := tags.Get(ctx, 2)
		tagThree, _ := tags.Get(ctx, 3)
		if ok, err := assoc.Link(ctx, one, []ormtest.Tag{*tagThree, *tagTwo}); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if ok, err := assoc.Link(ctx, two, []ormtest.Tag{*tagThree}); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if len(one.Tags) != 2 || one.Tags[0].ID != 3 || one.Tags[1].ID != 2 || len(two.Tags) != 1 || two.Tags[0].ID != 3 {
			t.Errorf("in-memory tags %+v, %+v", one.Tags, two.Tags)
		}
		if got := ormtest.JunctionCount(t, posts); got[1] != 2 || got[2] != 1 || len(got) != 2 {
			t.Errorf("links %v, want 3 rows", got)
		}

		// TableTest: a stored target built in code and one just saved.
		post = &ormtest.Post{ID: 1}
		fresh := ormtest.Tag{Name: "Foo"}
		if ok, err := tags.Save(ctx, &fresh); err != nil || !ok {
			t.Fatal(ok, err)
		}
		linked := []ormtest.Tag{{ID: 1}, fresh}
		if ok, err := assoc.Link(ctx, post, linked); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if len(post.Tags) != 2 || post.Tags[0].ID != 1 || post.Tags[1].ID != fresh.ID || tags.IsNew(&post.Tags[1]) {
			t.Errorf("property %+v", post.Tags)
		}
		if got := ormtest.TagIDs(getPost(t, posts, 1).Tags); !slices.Equal(got, []int{1, 2, 3, fresh.ID}) {
			t.Errorf("persisted tags %v", got)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testLinkSuccessWithMocks
// With a junction table each link is saved through it, once per target,
// so its rules and events run; the targets in the property hold the saved
// junction rows. A junction save that is refused rolls every link back.
func TestBelongsToManyLinkThrough(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		db := ormtest.SeedJoinData(t, kind, dsn)
		assoc := ormtest.MustBTM[ormtest.JdPost, ormtest.JdTag](db.Posts)
		saves, refuse := 0, false
		db.Links.OnBeforeSave(func(_ context.Context, ev *event.Event, _ *ormtest.JdLink, _ bool) error {
			saves++
			if refuse && saves == 2 {
				ev.StopPropagation()
				ev.SetResult(false)
			}
			return nil
		})

		post, err := db.Posts.Get(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		targets := []ormtest.JdTag{{ID: 2}, {ID: 3}}
		if ok, err := assoc.Link(ctx, post, targets); err != nil || !ok {
			t.Fatalf("Link = %v, %v", ok, err)
		}
		if saves != 2 || len(post.Tags) != 2 || post.Tags[0].ID != 2 || post.Tags[1].ID != 3 {
			t.Fatalf("%d saves, property %+v", saves, post.Tags)
		}
		for _, tag := range post.Tags {
			j := tag.JoinData
			if j == nil || j.ID == 0 || j.PostID != 3 || j.TagID != tag.ID || tag.IsDirty("_joinData") {
				t.Errorf("junction row of tag %d: %+v", tag.ID, j)
			}
		}
		if targets[0].JoinData != nil {
			t.Error("Link changed the targets passed in")
		}
		if got := tagIDs2(containedPost(t, db.Posts, 3).Tags); !slices.Equal(got, []int{2, 3}) {
			t.Errorf("persisted tags %v", got)
		}

		saves, refuse = 0, true
		post, _ = db.Posts.Get(ctx, 3)
		if ok, err := assoc.Link(ctx, post, []ormtest.JdTag{{ID: 1}, {ID: 2}}); err != nil || ok {
			t.Fatalf("refused Link = %v, %v", ok, err)
		}
		if len(post.Tags) != 2 || post.Tags[0].JoinData != nil {
			t.Errorf("property after a refused link %+v", post.Tags)
		}
		if got := tagIDs2(containedPost(t, db.Posts, 3).Tags); !slices.Equal(got, []int{2, 3}) {
			t.Errorf("a refused Link kept links: %v", got)
		}
	})
}

// tagIDs2 returns the sorted ids of tags.
func tagIDs2(tags []ormtest.JdTag) []int {
	var out []int
	for _, tag := range tags {
		out = append(out, tag.ID)
	}
	slices.Sort(out)
	return out
}

// Ports: ORM/Association/BelongsToManyTest::testUnlinkSuccess, ORM/Association/BelongsToManyTest::testUnlinkWithoutPropertyClean, ORM/Association/BelongsToManyTest::testUnlinkFailure
// Unlink deletes the junction rows through the junction table and leaves
// the targets; the property loses the unlinked targets unless asked to
// keep them; a junction delete that is refused unlinks nothing and leaves
// the property as it was.
func TestBelongsToManyUnlinkThrough(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		db := seedSpecialTags(t, kind, dsn)
		contained := func(posts *orm.Table[StPost], id int) *StPost {
			t.Helper()
			p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": id}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}

		// The refused delete first, while the link exists.
		posts, _, assoc := db.posts(nil)
		refuse := true
		db.special.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *StSpecialTag) error {
			if refuse {
				ev.StopPropagation()
				ev.SetResult(false)
			}
			return nil
		})
		post := contained(posts, 2)
		if len(post.Tags) != 1 {
			t.Fatalf("tags %+v", post.Tags)
		}
		if ok, err := assoc.Unlink(ctx, post, post.Tags); err != nil || ok {
			t.Fatalf("refused Unlink = %v, %v", ok, err)
		}
		if len(post.Tags) != 1 || len(contained(posts, 2).Tags) != 1 {
			t.Error("a refused Unlink unlinked")
		}
		refuse = false

		// Without cleaning the property, under junction conditions.
		posts, _, assoc = db.posts(map[string]any{"SpecialTags.highlighted": true})
		post = contained(posts, 2)
		initial := slices.Clone(post.Tags)
		if ok, err := assoc.Unlink(ctx, post, initial, orm.UnlinkKeepProperty()); err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if len(post.Tags) != 1 || post.Tags[0].ID != initial[0].ID {
			t.Errorf("property changed: %+v", post.Tags)
		}
		if n := len(contained(posts, 2).Tags); n != 0 {
			t.Errorf("%d links left", n)
		}

		// Cleaning the property.
		if _, err := db.conn.Execute(ctx, "INSERT INTO st_special_tags (post_id, tag_id, highlighted) VALUES (2, 1, TRUE)"); err != nil {
			t.Fatal(err)
		}
		posts, tags, assoc := db.posts(nil)
		post = contained(posts, 2)
		if ok, err := assoc.Unlink(ctx, post, post.Tags); err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if len(post.Tags) != 0 || post.IsDirty("tags") {
			t.Errorf("property %+v (dirty %v)", post.Tags, post.IsDirty("tags"))
		}
		if n := len(contained(posts, 2).Tags); n != 0 {
			t.Errorf("%d links left", n)
		}
		if n, err := tags.Find().Count(ctx); err != nil || n != 3 {
			t.Errorf("%d tags, %v", n, err)
		}
	})
}

// Ports: ORM/TableTest::testUnlinkBelongsToMany, ORM/TableTest::testUnlinkBelongsToManyMultiple
// Without a junction table the rows are deleted by their keys: the
// unlinked target leaves the property, which is then clean, and targets
// built in code with their keys unlink as well as loaded ones.
func TestBelongsToManyUnlink(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		assoc := ormtest.MustBTM[ormtest.Post, ormtest.Tag](posts)

		post := getPost(t, posts, 1)
		first := slices.IndexFunc(post.Tags, func(tag ormtest.Tag) bool { return tag.ID == 1 })
		if ok, err := assoc.Unlink(ctx, post, post.Tags[first:first+1]); err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if len(post.Tags) != 1 || post.Tags[0].ID != 2 || post.IsDirty("tags") {
			t.Errorf("property %+v", post.Tags)
		}
		if got := ormtest.TagIDs(getPost(t, posts, 1).Tags); !slices.Equal(got, []int{2}) {
			t.Errorf("persisted tags %v", got)
		}

		if ok, err := assoc.Unlink(ctx, &ormtest.Post{ID: 2}, []ormtest.Tag{{ID: 1}, {ID: 3}}); err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		if got := getPost(t, posts, 2).Tags; len(got) != 0 {
			t.Errorf("tags left %+v", got)
		}
	})
}

// Ports: ORM/TableTest::testUnlinkBelongsToManyPassingJoint
// A target holding its junction entity is unlinked by deleting that
// entity; the others by the junction rows their keys name.
func TestBelongsToManyUnlinkPassingJoint(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()
		links := orm.NewTable[ormtest.LkLink](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[ormtest.LkPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[ormtest.LkTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links})

		targets := []ormtest.LkTag{{ID: 1}, {ID: 2, JoinData: &ormtest.LkLink{PostID: 1, TagID: 2}}}
		if ok, err := assoc.Unlink(ctx, &ormtest.LkPost{ID: 1}, targets); err != nil || !ok {
			t.Fatalf("Unlink = %v, %v", ok, err)
		}
		left, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(left.Tags) != 0 {
			t.Errorf("tags left %+v", left.Tags)
		}
	})
}

// A target's junction entity decides which row Unlink deletes only when
// it was read or saved, its key unchanged, and it names the link: a
// client that may send _joinData must not reach another source's
// junction row by its id (REV-144). Any other junction entity is replaced
// by the row the two key columns name.
func TestBelongsToManyUnlinkIgnoresForeignJoint(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		db := ormtest.SeedJoinData(t, kind, dsn)
		assoc := ormtest.MustBTM[ormtest.JdPost, ormtest.JdTag](db.Posts)
		// jd_posts_tags: 1 (post 1, tag 1), 2 (1, 2), 3 (2, 1), 4 (2, 3).
		conn, err := db.Links.Connection()
		if err != nil {
			t.Fatal(err)
		}
		for i, joinData := range []map[string]any{
			{"id": 3},
			{"id": 3, "post_id": 1, "tag_id": 2},
		} {
			if i > 0 {
				if _, err := conn.Execute(ctx, "INSERT INTO jd_posts_tags (post_id, tag_id, active) VALUES (1, 2, 1)"); err != nil {
					t.Fatal(err)
				}
			}
			post, err := db.Posts.Get(ctx, 1)
			if err != nil {
				t.Fatal(err)
			}
			patchPost(t, db.Posts, post, map[string]any{"tags": []any{map[string]any{"id": 2, "_joinData": joinData}}})
			if ok, err := assoc.Unlink(ctx, post, post.Tags); err != nil || !ok {
				t.Fatalf("Unlink = %v, %v", ok, err)
			}
			if _, err := db.Links.Get(ctx, 3); err != nil {
				t.Errorf("_joinData %v: another post's junction row was deleted: %v", joinData, err)
			}
			if got := tagIDs2(containedPost(t, db.Posts, 1).Tags); !slices.Equal(got, []int{1}) {
				t.Errorf("_joinData %v: post 1 has tags %v, want [1]", joinData, got)
			}
		}
	})
}
