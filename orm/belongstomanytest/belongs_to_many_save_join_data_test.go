package belongstomanytest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/TableTest::testSaveBelongsToManyJoinData
// Saving a post patched with junction data for a tag it already has
// writes that data into the existing junction row, links a new tag with a
// junction row of its own and unlinks the tag left out, so that what a
// form records about each link is kept.
func TestSaveJoinData(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		before := ormtest.JunctionRows(t, db, 1)
		post := containedPost(t, db.Posts, 1)
		patchPost(t, db.Posts, post, map[string]any{"tags": []any{
			tagRow(map[string]any{"id": 1}, map[string]any{"highlighted": 1}),
			map[string]any{"id": 3},
		}})
		if saved, err := db.Posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		after := ormtest.JunctionRows(t, db, 1)
		if len(after) != 2 || after[1] != [2]int{before[1][0], 1} {
			t.Errorf("junction rows %v, want tag 1's row %d highlighted and tag 3 linked", after, before[1][0])
		}
		if _, ok := after[3]; !ok {
			t.Errorf("junction rows %v, want tag 3 linked", after)
		}
		for i, tag := range post.Tags {
			j := tag.JoinData
			if j == nil || j.PostID != 1 || j.TagID != tag.ID || j.ID != after[tag.ID][0] || len(j.Dirty()) != 0 || tag.IsDirty("_joinData") {
				t.Errorf("tag %d: _joinData %+v, want its saved, clean junction row", i, j)
			}
		}
		if post.IsDirty("tags") {
			t.Error("tags still dirty after the save")
		}
	})
}

// Ports: ORM/TableTest::testSaveBelongsToManyJoinDataOnExistingRecord
// A stored tag added to a read post gets a junction row of its own when
// the post is saved, and every tag then holds its stored junction row, so
// that the post can be shown or saved again without reading it.
func TestSaveJoinDataOnExistingRecord(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		post := containedPost(t, db.Posts, 1)
		tag, err := db.Tags.Get(ctx, 3)
		if err != nil {
			t.Fatal(err)
		}
		post.Tags = append(post.Tags, *tag)
		post.SetDirty("tags", true)
		if saved, err := db.Posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if db.Posts.IsNew(post) || len(post.Tags) != 3 {
			t.Fatalf("post %+v", post)
		}
		rows := ormtest.JunctionRows(t, db, 1)
		for i := range post.Tags {
			tag := &post.Tags[i]
			if db.Tags.IsNew(tag) || tag.JoinData == nil || db.Links.IsNew(tag.JoinData) || tag.JoinData.ID != rows[tag.ID][0] {
				t.Errorf("tag %d: %+v, want stored with its junction row %v", i, tag.JoinData, rows[tag.ID])
			}
		}
		if len(rows) != 3 {
			t.Errorf("junction rows %v, want three", rows)
		}
	})
}

// Ports: ORM/RulesCheckerIntegrationTest::testSaveBelongsToManyWithValidationErrorInJointEntity
// The junction table's rules run on each link: a link they refuse fails
// the whole save, and the post, its new tags and their junction property
// are left as they were, so that the form can be corrected and sent again.
func TestSaveJoinDataRuleFailure(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		db.Links.Rules().Add(orm.RuleInvoker[ormtest.JdLink]{Rule: func(_ context.Context, j *ormtest.JdLink) (bool, error) {
			return j.PostID > 4, nil
		}})
		post := &ormtest.JdPost{Title: "A Title", Body: "A body", Tags: []ormtest.JdTag{{Name: "Something New"}, {Name: "100"}}}
		post.SetDirty("tags", true)
		saved, err := db.Posts.Save(ctx, post)
		if err != nil || saved {
			t.Fatalf("Save = %v, %v; want false", saved, err)
		}
		if !db.Posts.IsNew(post) {
			t.Errorf("post id %d, want new", post.ID)
		}
		for i := range post.Tags {
			tag := &post.Tags[i]
			if !db.Tags.IsNew(tag) || tag.JoinData != nil {
				t.Errorf("tag %d: id %d, _joinData %+v; want new and none", i, tag.ID, tag.JoinData)
			}
		}
		if n, err := db.Tags.Find().Count(ctx); err != nil || n != 3 {
			t.Errorf("tags count %d (%v), want the three seeded", n, err)
		}
		if rows := ormtest.JunctionRows(t, db, 4); len(rows) != 0 {
			t.Errorf("junction rows %v, want none", rows)
		}
	})
}

// A linked tag holding junction data marshalled from a request (keys not
// yet set) has its link replaced by that row, as CakePHP's _diffLinks does,
// and no pair is linked twice.
func TestSaveJoinDataReplacesLinkOfNewJunctionEntity(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		before := ormtest.JunctionRows(t, db, 1)
		post, err := db.Posts.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		patchPost(t, db.Posts, post, map[string]any{"tags": []any{
			tagRow(map[string]any{"id": 2}, map[string]any{"highlighted": true}),
		}})
		if saved, err := db.Posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		after := ormtest.JunctionRows(t, db, 1)
		if len(after) != 1 || after[2][1] != 1 || after[2][0] == before[2][0] {
			t.Errorf("junction rows %v (before %v), want only tag 2 in a new highlighted row", after, before)
		}
	})
}

// PdTag has no junction property.
type PdTag struct {
	orm.Entity
	ID   int
	Name string
}

// PdPost has tags whose links are saved through jd_posts_tags.
type PdPost struct {
	orm.Entity
	ID    int
	Title string
	Body  string
	Tags  []PdTag
}

// With a junction table but no junction property on the target, each new
// link is still saved through the junction table, so its rules and events
// run; a link that is already there is left alone, and a link the rules
// refuse fails the save and keeps the links that were there.
func TestSaveThroughWithoutJunctionProperty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		posts := orm.NewTable[PdPost](orm.TableConfig{Alias: "Posts", Table: "jd_posts", Connection: db.Conn})
		tags := orm.NewTable[PdTag](orm.TableConfig{Alias: "Tags", Table: "jd_tags", Connection: db.Conn})
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: db.Links})
		var checked []int
		db.Links.Rules().Add(orm.RuleInvoker[ormtest.JdLink]{Rule: func(_ context.Context, j *ormtest.JdLink) (bool, error) {
			checked = append(checked, j.TagID)
			return j.TagID != 3, nil
		}})
		before := ormtest.JunctionRows(t, db, 1)
		post, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 1}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		post.Tags = append(post.Tags, PdTag{Name: "fresh"})
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		after := ormtest.JunctionRows(t, db, 1)
		fresh := post.Tags[2].ID
		if len(checked) != 1 || checked[0] != fresh || len(after) != 3 || after[1] != before[1] || after[2] != before[2] {
			t.Errorf("rules checked %v, rows %v (before %v); want only the new tag %d's link saved", checked, after, before, fresh)
		}

		post.Tags = append(post.Tags[:0:0], PdTag{Name: "refused"})
		post.Tags[0].ID = 3
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post); err != nil || saved {
			t.Errorf("Save = %v, %v; want false from the junction rule", saved, err)
		}
		if rows := ormtest.JunctionRows(t, db, 1); len(rows) != 3 || rows[3] != [2]int{} {
			t.Errorf("junction rows %v after the refused save, want the three links kept", rows)
		}
	})
}
