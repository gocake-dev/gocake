package belongstomanytest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// StTag is a tag linked to posts through st_posts_tags or st_special_tags.
type StTag struct {
	orm.Entity
	ID    int
	Name  string
	Posts []StPost
}

// StPost has tags.
type StPost struct {
	orm.Entity
	ID    int
	Title string
	Tags  []StTag
}

// StSpecialTag is a row of st_special_tags, a junction whose links may be
// highlighted.
type StSpecialTag struct {
	orm.Entity
	ID          int
	PostID      int
	TagID       int
	Highlighted bool
}

// specialTagsTables are the tables of CakePHP's articles, tags,
// articles_tags and special_tags fixtures.
type specialTagsTables struct {
	conn    *database.Connection
	name    string
	special *orm.Table[StSpecialTag]
}

// seedSpecialTags makes st_posts (1 to 3), st_tags (tag1 to tag3),
// st_posts_tags (post 1 has tags 1 and 2, post 2 tags 1 and 3) and
// st_special_tags (post 1 tag 3 not highlighted, post 2 tag 1 and post 10
// tag 10 highlighted).
func seedSpecialTags(t *testing.T, kind, dsn string) specialTagsTables {
	t.Helper()
	name := ormtest.CreateTable(t, kind, dsn, "title VARCHAR(50)", "st_posts")
	c, _ := datasource.Get(name)
	conn := c.(*database.Connection)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE st_tags (id " + pk + ", name VARCHAR(50))",
		"CREATE TABLE st_posts_tags (post_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (post_id, tag_id))",
		"CREATE TABLE st_special_tags (id " + pk + ", post_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, highlighted BOOLEAN)",
		"INSERT INTO st_posts (title) VALUES ('First Post'), ('Second Post'), ('Third Post')",
		"INSERT INTO st_tags (name) VALUES ('tag1'), ('tag2'), ('tag3')",
		"INSERT INTO st_posts_tags (post_id, tag_id) VALUES (1, 1), (1, 2), (2, 1), (2, 3)",
		"INSERT INTO st_special_tags (post_id, tag_id, highlighted) VALUES (1, 3, FALSE), (2, 1, TRUE), (10, 10, TRUE)",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return specialTagsTables{
		conn:    conn,
		name:    name,
		special: orm.NewTable[StSpecialTag](orm.TableConfig{Alias: "SpecialTags", Table: "st_special_tags", Connection: name}),
	}
}

// posts returns a new Posts table with Tags through SpecialTags under
// conditions.
func (s specialTagsTables) posts(conditions any) (*orm.Table[StPost], *orm.Table[StTag], *orm.BelongsToMany[StPost, StTag]) {
	posts := orm.NewTable[StPost](orm.TableConfig{Alias: "Posts", Table: "st_posts", Connection: s.name})
	tags := orm.NewTable[StTag](orm.TableConfig{Alias: "Tags", Table: "st_tags", Connection: s.name})
	assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
		ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: s.special, Conditions: conditions,
	})
	return posts, tags, assoc
}

// Ports: ORM/Association/BelongsToManyTest::testAssociationProxyFindNoJoinRecords, ORM/Association/BelongsToManyTest::testAssociationProxyFindWithConditions, ORM/Association/BelongsToManyTest::testAssociationProxyFindWithComplexConditions, ORM/Association/BelongsToManyTest::testAssociationProxyFindWithConditionsMatching
// An association's Find is the targets it can link to: without junction
// conditions every target, linked or not; with them only the targets a
// link they cover reaches (an OR group counts as junction conditions).
// When a join call joins the junction again, it replaces the Find's join,
// and the conditions still hold.
func TestBelongsToManyProxyFind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		s := seedSpecialTags(t, kind, dsn)

		for name, conditions := range map[string]any{
			"conditions":         map[string]any{"SpecialTags.highlighted": true},
			"complex conditions": map[string]any{"OR": map[string]any{"SpecialTags.highlighted": true}},
		} {
			_, _, assoc := s.posts(conditions)
			found, err := assoc.Find().All(ctx)
			if err != nil {
				t.Fatal(name, err)
			}
			if len(found) != 1 || found[0].ID != 1 {
				t.Errorf("%s: Find = %+v, want tag 1 only", name, found)
			}
		}

		posts, tags, assoc := s.posts(map[string]any{"SpecialTags.highlighted": true})
		orm.AddBelongsToMany(tags, "Posts", posts, orm.BelongsToManyConfig{
			ForeignKey: "tag_id", TargetForeignKey: "post_id", Through: s.special,
			Conditions: map[string]any{"SpecialTags.highlighted": true},
		})
		n, err := assoc.Find().Matching("Posts", func(q orm.AnyQuery) orm.AnyQuery {
			return q.Where(map[string]any{"Posts.id": 1})
		}).Count(ctx)
		if err != nil || n != 0 {
			t.Errorf("Find matching post 1 = %d, %v; want 0: its only link is not highlighted", n, err)
		}

		plain := orm.NewTable[StPost](orm.TableConfig{Alias: "Posts", Table: "st_posts", Connection: s.name})
		plainTags := orm.NewTable[StTag](orm.TableConfig{Alias: "Tags", Table: "st_tags", Connection: s.name})
		unconditioned := orm.AddBelongsToMany(plain, "Tags", plainTags, orm.BelongsToManyConfig{
			ForeignKey: "post_id", TargetForeignKey: "tag_id", JoinTable: "st_posts_tags",
		})
		if _, err := s.conn.Execute(ctx, "DELETE FROM st_posts_tags"); err != nil {
			t.Fatal(err)
		}
		all, err := unconditioned.Find().All(ctx)
		if err != nil || len(all) != 3 {
			t.Errorf("Find without links = %d tags, %v; want 3", len(all), err)
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testBelongsToManyAssociationWithArrayConditions, ORM/Association/BelongsToManyTest::testBelongsToManyAssociationWithExpressionConditions
// Matching through a belongsToMany keeps its conditions: those on the
// junction in the junction's join, an expression in the target's, so
// that the posts found are those the association links.
func TestBelongsToManyMatchingWithConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		s := seedSpecialTags(t, kind, dsn)
		for name, conditions := range map[string]any{
			"array":      map[string]any{"SpecialTags.highlighted": true},
			"expression": []any{database.NewQueryExpression("name LIKE 'tag%'", nil, "AND")},
		} {
			posts, _, _ := s.posts(conditions)
			rows, err := posts.Find().Matching("Tags", func(q orm.AnyQuery) orm.AnyQuery {
				return q.Where(map[string]any{"Tags.name": "tag1"})
			}).AllRows(ctx)
			if err != nil {
				t.Fatal(name, err)
			}
			if len(rows) != 1 {
				t.Fatalf("%s: %d posts, want 1", name, len(rows))
			}
			matching, _ := rows[0][orm.MatchingProperty].(map[string]any)
			if len(matching) == 0 {
				t.Errorf("%s: no _matchingData in %v", name, rows[0])
			}
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testReplaceLinkWithConditions
// Replacing the links of a post (a SaveReplace save, which is how
// CakePHP's saveAssociated calls replaceLinks) touches only the links the
// association covers: the post's link the conditions hide stays.
func TestBelongsToManyReplaceWithConditions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		s := seedSpecialTags(t, kind, dsn)
		posts, _, _ := s.posts(map[string]any{"SpecialTags.highlighted": true})
		get := func() *StPost {
			p, err := posts.Find().Contain("Tags").Where(map[string]any{"Posts.id": 1}).FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		post := get()
		if len(post.Tags) != 0 {
			t.Fatalf("contained tags = %+v, want none: the link is not highlighted", post.Tags)
		}
		post.Tags = []StTag{}
		post.SetDirty("tags", true)
		if saved, err := posts.Save(ctx, post); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if len(post.Tags) != 0 || post.IsDirty("tags") {
			t.Errorf("tags = %+v, dirty %v; want empty and clean", post.Tags, post.IsDirty("tags"))
		}
		if fresh := get(); len(fresh.Tags) != 0 {
			t.Errorf("fresh tags = %+v, want none", fresh.Tags)
		}
		n, err := s.special.Find().Where(map[string]any{"post_id": 1}).Count(ctx)
		if err != nil || n != 1 {
			t.Errorf("junction rows of post 1 = %d, %v; want 1: the link the conditions hide stays", n, err)
		}
	})
}

// The proxy methods and the finder of a belongsToMany: Contain and Find
// go through the finder; Exists, UpdateAll and DeleteAll keep the target
// conditions and leave the junction conditions out, as Association's
// methods keep only the where clause of find().
func TestBelongsToManyProxyWrites(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		s := seedSpecialTags(t, kind, dsn)
		_, tags, assoc := s.posts(map[string]any{"Tags.name !=": "tag2", "SpecialTags.highlighted": true})
		tags.AddFinder("notTag3", func(q *orm.Query[StTag], _ ...any) (*orm.Query[StTag], error) {
			return q.Where(map[string]any{"Tags.name !=": "tag3"}), nil
		})

		exists, err := assoc.Exists(ctx, map[string]any{"Tags.id": 2})
		if err != nil || exists {
			t.Errorf("Exists(tag 2) = %v, %v; want false: the target conditions hide it", exists, err)
		}
		exists, err = assoc.Exists(ctx, map[string]any{"Tags.id": 3})
		if err != nil || !exists {
			t.Errorf("Exists(tag 3) = %v, %v; want true: no link is needed", exists, err)
		}
		n, err := assoc.UpdateAll(ctx, map[string]any{"name": "renamed"}, nil)
		if err != nil || n != 2 {
			t.Errorf("UpdateAll = %d, %v; want 2 (tags 1 and 3)", n, err)
		}
		n, err = assoc.DeleteAll(ctx, map[string]any{"id": 3})
		if err != nil || n != 1 {
			t.Errorf("DeleteAll(tag 3) = %d, %v; want 1", n, err)
		}

		withFinder := orm.NewTable[StPost](orm.TableConfig{Alias: "Posts", Table: "st_posts", Connection: s.name})
		finderAssoc := orm.AddBelongsToMany(withFinder, "Tags", tags, orm.BelongsToManyConfig{
			ForeignKey: "post_id", TargetForeignKey: "tag_id", JoinTable: "st_posts_tags", Finder: "notTag3",
		})
		if _, err := s.conn.Execute(ctx, "INSERT INTO st_tags (id, name) VALUES (3, 'tag3')"); err != nil {
			t.Fatal(err)
		}
		post, err := withFinder.Find().Contain("Tags").Where(map[string]any{"Posts.id": 2}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got := len(post.Tags); got != 1 || post.Tags[0].ID != 1 {
			t.Errorf("contained tags = %+v, want tag 1 only: the finder hides tag 3", post.Tags)
		}
		found, err := finderAssoc.Find().All(ctx)
		if err != nil || len(found) != 2 {
			t.Errorf("Find = %d tags, %v; want 2", len(found), err)
		}
	})
}
