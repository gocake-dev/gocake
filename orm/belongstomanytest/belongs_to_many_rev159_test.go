package belongstomanytest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Association/BelongsToManyTest::testEagerLoadingRequiresPrimaryKey
// Eager loading a belongsToMany fails with an ORM error naming the target
// table when its schema defines no primary key.
func TestBelongsToManyEagerLoadingRequiresPrimaryKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		posts, tags, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})

		noPK := schema.NewTableSchema("tags",
			schema.Column{Name: "id", Type: "integer"},
			schema.Column{Name: "name", Type: "string"},
		)
		if err := tags.SetSchema(noPK); err != nil {
			t.Fatal(err)
		}
		_, err := posts.Find().Contain("Tags").First(ctx)
		if err == nil || !strings.Contains(err.Error(), "the `tags` table does not define a primary key") {
			t.Fatalf("Contain(Tags) without primary key = %v; want error naming `tags`", err)
		}
	})
}

func TestBelongsToManyInvalidBindingKeyPanicsAtSetup(t *testing.T) {
	posts := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Table: "posts"})
	tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags", Table: "tags"})

	defer func() {
		r := recover()
		if r == nil || !strings.Contains(fmt.Sprint(r), "no_such_col") {
			t.Fatalf("panic = %v; want panic naming missing BindingKey column", r)
		}
	}()
	orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
		BindingKey: "no_such_col",
	})
}

func TestBelongsToManyCheckJunctionAssociationComparesTableAtUse(t *testing.T) {
	type rev159Tag struct {
		orm.Entity
		ID   int
		Name string
	}
	type rev159Post struct {
		orm.Entity
		ID    int
		Title string
		Tags  []rev159Tag
	}
	type rev159Link struct {
		orm.Entity
		PostID int
		TagID  int
		Tag    *rev159Tag
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		_, _, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		name := conn.ConfigName()

		links := orm.NewTable[rev159Link](orm.TableConfig{Alias: "PostsTags", Table: "posts_tags", Connection: name, PrimaryKey: []string{"post_id", "tag_id"}})
		posts := orm.NewTable[rev159Post](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: name})
		tags := orm.NewTable[rev159Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})
		otherTags := orm.NewTable[rev159Tag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name})

		// Add BelongsToMany first (Through has no Tags association yet).
		orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
			ForeignKey: "post_id", TargetForeignKey: "tag_id", Through: links,
		})
		// Now add an incompatible Tags association pointing to a DIFFERENT *Table instance (same table name).
		orm.AddBelongsTo(links, "Tags", otherTags, orm.BelongsToConfig{
			ForeignKey: []string{"tag_id"}, Property: "tag",
		})

		defer func() {
			r := recover()
			if r == nil || !strings.Contains(fmt.Sprint(r), "incompatible") {
				t.Fatalf("panic = %v; want incompatible association panic at use time", r)
			}
		}()
		_, _ = posts.Find().Contain("Tags").All(ctx)
	})
}
