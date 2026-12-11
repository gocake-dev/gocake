package belongstomanytest

import (
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// CjPost is a post with an author and tags carrying their junction rows.
type CjPost struct {
	orm.Entity
	ID       int
	Title    string
	Body     string
	AuthorID *int
	Author   *ormtest.JdUser
	Tags     []ormtest.JdTag
}

// Ports: ORM/TableTest::testReciprocalBelongsToMany, ORM/TableTest::testFindCleanEntities, ORM/TableTest::testFindPersistedEntities
// Reading articles with their tags gives each tag the junction row that
// links it, so that a page can show what is recorded about the link; what
// was read is clean and stored, so saving it again writes nothing.
func TestJoinDataContain(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		ctx := t.Context()
		c, _ := datasource.Get(db.Conn)
		conn := c.(*database.Connection)
		for _, stmt := range []string{
			"ALTER TABLE jd_posts ADD COLUMN author_id INTEGER",
			"INSERT INTO jd_users (username, password) VALUES ('mariano', 'secret'), ('larry', 'secret')",
			"UPDATE jd_posts SET author_id = 1 WHERE id <> 2",
			"UPDATE jd_posts SET author_id = 2 WHERE id = 2",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		posts := orm.NewTable[CjPost](orm.TableConfig{Alias: "Posts", Table: "jd_posts", Connection: db.Conn})
		authors := orm.NewTable[ormtest.JdUser](orm.TableConfig{Alias: "Authors", Table: "jd_users", Connection: db.Conn})
		orm.AddBelongsTo(posts, "Authors", authors, orm.BelongsToConfig{Property: "author", ForeignKey: []string{"author_id"}})
		orm.AddBelongsToMany(posts, "Tags", db.Tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: db.Links})

		first, err := posts.Find().Contain("Tags").OrderByAsc("Posts.id").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(first.Tags) != 2 || first.Tags[0].JoinData == nil {
			t.Fatalf("first post's tags %+v, want two with _joinData", first.Tags)
		}

		results, err := posts.Find().Contain("Tags", "Authors").OrderByAsc("Posts.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(results) != 3 {
			t.Fatalf("%d posts, want 3", len(results))
		}
		wantTags := map[int][]int{1: {1, 2}, 2: {1, 3}, 3: {}}
		var seen []*ormtest.JdLink
		for i := range results {
			p := &results[i]
			if len(p.Dirty()) != 0 || posts.IsNew(p) {
				t.Errorf("post %d: dirty %v, new %v; want clean and stored", p.ID, p.Dirty(), posts.IsNew(p))
			}
			if p.Author == nil || len(p.Author.Dirty()) != 0 || authors.IsNew(p.Author) {
				t.Errorf("post %d: author %+v, want a clean stored one", p.ID, p.Author)
			}
			if len(p.Tags) != len(wantTags[p.ID]) {
				t.Fatalf("post %d: tags %+v, want %v", p.ID, p.Tags, wantTags[p.ID])
			}
			for k := range p.Tags {
				tag := &p.Tags[k]
				j := tag.JoinData
				if tag.ID != wantTags[p.ID][k] || len(tag.Dirty()) != 0 || db.Tags.IsNew(tag) {
					t.Errorf("post %d: tag %+v, want the clean stored tag %d", p.ID, tag, wantTags[p.ID][k])
				}
				if j == nil || j.PostID != p.ID || j.TagID != tag.ID || j.Active != 1 || j.ID == 0 {
					t.Errorf("post %d tag %d: _joinData %+v, want its junction row", p.ID, tag.ID, j)
					continue
				}
				if len(j.Dirty()) != 0 || db.Links.IsNew(j) {
					t.Errorf("post %d tag %d: _joinData dirty %v, new %v; want clean and stored", p.ID, tag.ID, j.Dirty(), db.Links.IsNew(j))
				}
				for _, other := range seen {
					if other == j {
						t.Errorf("post %d tag %d: _joinData shared with another tag", p.ID, tag.ID)
					}
				}
				seen = append(seen, j)
			}
		}

		// The custom junction property is filled the same way.
		kp, err := db.Kposts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 2}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(kp.Tags) != 2 || kp.Tags[1].Junction == nil || kp.Tags[1].Junction.TagID != 3 || kp.Tags[1].Junction.PostID != 2 {
			t.Errorf("custom junction property: tags %+v", kp.Tags)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testJunctionProperty
// The property holding the junction row is _joinData unless the
// association names another, which code reading the rows must know.
func TestJunctionPropertyName(t *testing.T) {
	posts := orm.NewTable[ormtest.JdPost](orm.TableConfig{Alias: "Posts"})
	tags := orm.NewTable[ormtest.JdTag](orm.TableConfig{Alias: "Tags"})
	links := orm.NewTable[ormtest.JdLink](orm.TableConfig{Alias: "PostsTags", Table: "jd_posts_tags"})
	a := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links})
	if got := a.JunctionProperty(); got != "_joinData" {
		t.Errorf("default junction property %q, want _joinData", got)
	}
	for _, name := range []string{"junction", "_pivot"} {
		kposts := orm.NewTable[ormtest.KdPost](orm.TableConfig{Alias: "Posts"})
		ktags := orm.NewTable[ormtest.KdTag](orm.TableConfig{Alias: "Tags"})
		a := orm.AddBelongsToMany(kposts, "Tags", ktags, orm.BelongsToManyConfig{ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links, JunctionProperty: name})
		if got := a.JunctionProperty(); got != name {
			t.Errorf("junction property %q, want %q", got, name)
		}
	}
}

// Ports: ORM/MarshallerTest::testMergeBelongsToManyIdsRetainJoinData
// Patching a read article with the keys of tags it already has keeps the
// junction rows those tags were read with (the same entities), so that
// saving does not lose what is recorded about each link.
func TestJoinDataRetainedOnMerge(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		db := ormtest.SeedJoinData(t, kind, dsn)
		post := containedPost(t, db.Posts, 1)
		post.SetAccess(true, "*")
		original := post.Tags[0].JoinData
		if original == nil {
			t.Fatal("contained tag has no _joinData")
		}
		patchPost(t, db.Posts, post, map[string]any{
			"title": "Haz moar tags",
			"tags":  []any{map[string]any{"id": 1}},
		}, orm.Associated("Tags"))
		if len(post.Tags) != 1 || !post.IsDirty("tags") || post.Tags[0].ID != 1 {
			t.Fatalf("tags %+v, want tag 1, dirty", post.Tags)
		}
		if post.Tags[0].JoinData != original {
			t.Errorf("_joinData %p, want the same entity %p", post.Tags[0].JoinData, original)
		}
	})
}
