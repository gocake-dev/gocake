package belongstomanytest

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/Association/BelongsToManyTest::testSetForeignKey, ORM/Association/BelongsToManyTest::testSetTargetForeignKey, ORM/Association/BelongsToManyTest::testPropertyNoPlugin, ORM/Association/BelongsToManyTest::testSetSaveStrategy, ORM/Association/BelongsToManyTest::testSaveStrategyInOptions
// The junction's keys come from the names when they are not given: the
// source's key from its table name singularized ("articles" ->
// "article_id", without a schema prefix), the target's from its alias
// ("Tags" -> "tag_id"), so that the conventional junction table needs no
// configuration. Either can be chosen. A plugin prefix is not part of the
// property, and the save strategy is replace unless append is asked for.
func TestBelongsToManyDefaultKeys(t *testing.T) {
	articles := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Table: "articles"})
	tags := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Tags"})
	a := orm.AddBelongsToMany(articles, "Tags", tags, orm.BelongsToManyConfig{})
	if c := a.Config(); c.ForeignKey != "article_id" || c.TargetForeignKey != "tag_id" || c.SaveStrategy != orm.SaveReplace {
		t.Errorf("keys %q %q, strategy %q, want article_id tag_id replace", c.ForeignKey, c.TargetForeignKey, c.SaveStrategy)
	}
	if !slices.Equal(a.ForeignKey(), []string{"article_id"}) {
		t.Errorf("ForeignKey() = %q, want article_id", a.ForeignKey())
	}

	prefixed := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Table: "schema.articles"})
	b := orm.AddBelongsToMany(prefixed, "Contacts.Tags", tags, orm.BelongsToManyConfig{SaveStrategy: orm.SaveAppend})
	if c := b.Config(); c.ForeignKey != "article_id" || c.TargetForeignKey != "tag_id" || c.SaveStrategy != orm.SaveAppend {
		t.Errorf("keys %q %q, strategy %q, want article_id tag_id append", c.ForeignKey, c.TargetForeignKey, c.SaveStrategy)
	}
	if b.Name() != "Tags" || b.Property() != "tags" {
		t.Errorf("name %q, property %q, want Tags and tags (no plugin prefix)", b.Name(), b.Property())
	}

	other := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Posts", Table: "articles"})
	c := orm.AddBelongsToMany(other, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "another_key", TargetForeignKey: "foo", SaveStrategy: orm.SaveReplace})
	if cfg := c.Config(); cfg.ForeignKey != "another_key" || cfg.TargetForeignKey != "foo" || cfg.SaveStrategy != orm.SaveReplace {
		t.Errorf("keys %q %q, strategy %q, want another_key foo replace", cfg.ForeignKey, cfg.TargetForeignKey, cfg.SaveStrategy)
	}
}

// Ports: ORM/Association/BelongsToManyTest::testSameSourceTargetJunction
// A belongsToMany from a table to the same table would need one junction
// column for both sides; it is refused when it is added, with CakePHP's
// message, rather than when it is first used.
func TestBelongsToManySameSourceTarget(t *testing.T) {
	articles := orm.NewTable[ormtest.Post](orm.TableConfig{Alias: "Articles"})
	same := orm.NewTable[ormtest.Tag](orm.TableConfig{Alias: "Articles"})
	defer func() {
		r := recover()
		if r == nil || !strings.Contains(fmt.Sprint(r), "the `This` association on `Articles` cannot target the same table.") {
			t.Fatalf("panic %v, want the same-table message", r)
		}
	}()
	orm.AddBelongsToMany(articles, "This", same, orm.BelongsToManyConfig{})
}

// Ports: ORM/Association/BelongsToManyTest::testSetSort, ORM/Association/BelongsToManyTest::testSorting
// The association's Sort orders the contained targets in every form
// OrderBy takes (SQL text, a map, a query function, an order expression),
// and Config returns it as given.
func TestBelongsToManySortForms(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, tags, conn := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		forms := map[string]any{
			"text": conn.QuoteIdentifier("Tags.id") + " DESC",
			"map":  map[string]any{"Tags.id": "DESC"},
			"function": func(*database.QueryExpression, *database.SelectQuery) any {
				return map[string]any{"Tags.id": "DESC"}
			},
			"expression": database.NewOrderClauseExpression("Tags.id", "DESC"),
		}
		for name, sort := range forms {
			t.Run(name, func(t *testing.T) {
				posts.Associations().RemoveAll()
				assoc := orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{ForeignKey: "post_id", Sort: sort})
				if name != "function" && !reflect.DeepEqual(assoc.Config().Sort, sort) {
					t.Fatalf("Config().Sort = %v, want %v", assoc.Config().Sort, sort)
				}
				post, err := posts.Get(context.Background(), 1, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"Tags"}}})
				if err != nil {
					t.Fatal(err)
				}
				var ids []int
				for _, tag := range post.Tags {
					ids = append(ids, tag.ID)
				}
				if !slices.Equal(ids, []int{2, 1}) {
					t.Fatalf("tags %v, want [2 1]", ids)
				}
			})
		}
	})
}

// Ports: ORM/Association/BelongsToManyTest::testCanBeJoined
// A belongsToMany cannot be joined into its source's rows: a contain
// asking for the join strategy reads the targets by a second query, so
// each source is still one entity.
func TestBelongsToManyCannotBeJoined(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		posts, _, _ := ormtest.SeedPostsTags(t, kind, dsn, orm.BelongsToManyConfig{})
		all, err := posts.Find().ContainWithOptions("Tags", orm.ContainOptions{Strategy: orm.StrategyJoin}).
			OrderBy("Posts.id").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 3 {
			t.Fatalf("%d posts, want 3 (one row each, not one per tag)", len(all))
		}
		if got := ormtest.TagIDs(all[0].Tags); !slices.Equal(got, []int{1, 2}) {
			t.Fatalf("post 1's tags %v, want [1 2]", got)
		}
	})
}
