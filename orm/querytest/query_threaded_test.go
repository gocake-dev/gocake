package querytest

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// threadCategory is the categories fixture with a children property for
// find('threaded') to fill.
type threadCategory struct {
	orm.Entity
	ID       int
	ParentID int
	Name     string
	Children []threadCategory
}

// threadNames writes trees of entities as "name(child child)".
func threadNames(cs []threadCategory) string {
	out := ""
	for i, c := range cs {
		if i > 0 {
			out += " "
		}
		out += c.Name
		if len(c.Children) > 0 {
			out += "(" + threadNames(c.Children) + ")"
		}
	}
	return out
}

// threadRows writes trees of rows as threadNames writes entities, with
// the given name key.
func threadRows(rows []map[string]any, name string) string {
	out := ""
	for i, r := range rows {
		if i > 0 {
			out += " "
		}
		out += fmt.Sprint(r[name])
		if kids, _ := r["children"].([]map[string]any); len(kids) > 0 {
			out += "(" + threadRows(kids, name) + ")"
		}
	}
	return out
}

// Ports: ORM/TableTest::testFindThreadedHydrated, ORM/TableTest::testFindThreadedNoHydration
// A table whose rows point at their parent reads back as the trees a
// menu or a comment thread is drawn from: roots (parent 0) in order,
// each with its children nested, as entities or as rows.
func TestFindThreaded(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.SeedCategories(t, kind, dsn)
		ctx := context.Background()
		categories := orm.NewTable[threadCategory](orm.TableConfig{Alias: "Categories", Table: "categories", Connection: name})
		const want = "Category 1(Category 1.1(Category 1.1.1 Category 1.1.2) Category 1.2) Category 2 Category 3(Category 3.1)"

		roots, err := categories.Find().Select("id", "parent_id", "name").OrderByAsc("id").Threaded(ctx, orm.ThreadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := threadNames(roots); got != want {
			t.Errorf("entities %q, want %q", got, want)
		}
		if roots[0].ID != 1 {
			t.Errorf("first root %d, want 1", roots[0].ID)
		}
		leaf := roots[0].Children[0].Children[1]
		if leaf.ID != 8 || leaf.ParentID != 2 || leaf.Name != "Category 1.1.2" || len(leaf.Children) != 0 {
			t.Errorf("leaf %+v, want 8, 2, Category 1.1.2 without children", leaf)
		}

		rows, err := categories.Find().Select("id", "parent_id", "name").OrderByAsc("id").ThreadedRows(ctx, orm.ThreadOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := threadRows(rows, "name"); got != want {
			t.Errorf("rows %q, want %q", got, want)
		}
		if kids, ok := rows[1]["children"].([]map[string]any); !ok || len(kids) != 0 {
			t.Errorf("a row without children has %#v, want an empty list", rows[1]["children"])
		}
	})
}

// Ports: ORM/Query/CompositeKeysTest::testFindThreadedCompositeKeys
// Rows keyed by two columns nest by both: a parent of the same id at
// another site is not the parent, and the row becomes a root.
func TestFindThreadedCompositeKeys(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		jt := ormtest.SeedJoins(t, kind, dsn)
		c, _ := datasource.Get(jt.Name)
		for _, stmt := range []string{
			"CREATE TABLE site_authors (id INTEGER NOT NULL, name VARCHAR(50), site_id INTEGER NOT NULL, parent_id INTEGER NULL, PRIMARY KEY (id, site_id))",
			"INSERT INTO site_authors (id, name, site_id, parent_id) VALUES (1, 'a1', 1, NULL), (2, 'a2', 2, NULL), (3, 'a3', 1, 1), " +
				"(4, 'a4', 2, 2), (5, 'a5', 2, 4), (6, 'a6', 1, 2), (7, 'a7', 1, 3), (8, 'a8', 2, 4)",
		} {
			if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
				t.Fatal(err)
			}
		}
		type siteAuthor struct {
			orm.Entity
			ID       int
			Name     string
			SiteID   int
			ParentID *int
		}
		authors := orm.NewTable[siteAuthor](orm.TableConfig{Alias: "SiteAuthors", Table: "site_authors", Connection: jt.Name})
		rows, err := authors.Find().OrderByAsc("id").ThreadedRows(context.Background(), orm.ThreadOptions{
			KeyField: []string{"id", "site_id"}, ParentField: []string{"parent_id", "site_id"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := threadRows(rows, "name"), "a1(a3(a7)) a2(a4(a5 a8)) a6"; got != want {
			t.Errorf("trees %q, want %q", got, want)
		}
	})
}

// A NestingKey the entity has no []E property for, and a key field it
// lacks, are errors rather than trees without children.
func TestFindThreadedFieldErrors(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.SeedCategories(t, kind, dsn)
		ctx := context.Background()
		categories := orm.NewTable[threadCategory](orm.TableConfig{Alias: "Categories", Table: "categories", Connection: name})
		for _, options := range []orm.ThreadOptions{
			{NestingKey: "replies"},
			{ParentField: []string{"owner_id"}},
		} {
			if _, err := categories.Find().Threaded(ctx, options); !errors.Is(err, orm.ErrListField) {
				t.Errorf("%+v: error %v, want ErrListField", options, err)
			}
		}
		roots, err := categories.Find().OrderByAsc("id").Threaded(ctx, orm.ThreadOptions{KeyField: []string{"id"}, NestingKey: "children"})
		if err != nil || len(roots) != 3 {
			t.Errorf("explicit defaults: %d roots, %v", len(roots), err)
		}
	})
}
