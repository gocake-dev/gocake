package querytest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// listAuthor is the authors fixture as the list tests read it: Odd is
// filled by a selected expression, Bonus by a formatter.
type listAuthor struct {
	orm.Entity
	ID    int
	Name  string
	Odd   int64  `orm:"odd,virtual"`
	Bonus string `orm:"bonus,virtual"`
}

// listArticle is the articles fixture with its author.
type listArticle struct {
	orm.Entity
	ID        int
	AuthorID  *int
	Title     string
	Body      string
	Published string
	Author    *listAuthor
}

// listTables seeds the join fixtures and returns their authors and
// articles as the list tests' entities, and the connection name.
func listTables(t *testing.T, kind, dsn string) (*orm.Table[listAuthor], *orm.Table[listArticle], string) {
	t.Helper()
	jt := ormtest.SeedJoins(t, kind, dsn)
	authors := orm.NewTable[listAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: jt.Name})
	articles := orm.NewTable[listArticle](orm.TableConfig{Alias: "Articles", Table: "articles", Connection: jt.Name})
	return authors, articles, jt.Name
}

// listPairs returns a list's entries as [key, value] pairs, integer keys
// widened to int64 so that entities, rows and every database compare
// alike.
func listPairs(entries []orm.ListEntry) [][2]any {
	out := [][2]any{}
	for _, e := range entries {
		out = append(out, [2]any{widen(e.Key), e.Value})
	}
	return out
}

// widen returns an integer of any kind as int64, anything else as it is.
func widen(v any) any {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return int64(rv.Uint())
	}
	return v
}

// groupPairs returns grouped list entries as group keys in order and the
// pairs of each.
func groupPairs(groups []orm.ListGroup) ([]any, map[any][][2]any) {
	order := []any{}
	pairs := map[any][][2]any{}
	for _, g := range groups {
		order = append(order, widen(g.Key))
		pairs[widen(g.Key)] = listPairs(g.Entries)
	}
	return order, pairs
}

var (
	authorPairs = [][2]any{{int64(1), "mariano"}, {int64(2), "nate"}, {int64(3), "larry"}, {int64(4), "garrett"}}
	oddOrder    = []any{int64(1), int64(0)}
	oddGroups   = map[any][][2]any{
		int64(1): {{int64(1), "mariano"}, {int64(3), "larry"}},
		int64(0): {{int64(2), "nate"}, {int64(4), "garrett"}},
	}
)

// oddID is the expression the grouped list tests select as "odd".
func oddID() database.Expression { return database.NewQueryExpression("id % 2", nil, "AND") }

// Ports: ORM/TableTest::testFindListHydrated, ORM/TableTest::testFindListArrayOptions
// A select box's options are the key and display value of each entity;
// with a group the options come in groups, in the order the groups first
// appear, whether the query selected its own fields or the list narrowed
// it. (The array-options form is PHP's older spelling of the same call.)
func TestFindListHydrated(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		authors, _, _ := listTables(t, kind, dsn)
		ctx := context.Background()
		got, err := authors.Find().ApplyOptions(orm.FindOptions{Fields: []any{"id", "name"}}).OrderBy("id").List(ctx, orm.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if pairs := listPairs(got); !reflect.DeepEqual(pairs, authorPairs) {
			t.Errorf("list = %v; want %v", pairs, authorPairs)
		}

		groups, err := authors.Find().Select("id", "name").SelectAs("odd", oddID()).OrderBy("id").
			GroupedList(ctx, orm.ListOptions{GroupField: []string{"odd"}})
		if err != nil {
			t.Fatal(err)
		}
		if order, pairs := groupPairs(groups); !reflect.DeepEqual(order, oddOrder) || !reflect.DeepEqual(pairs, oddGroups) {
			t.Errorf("groups %v = %v; want %v %v", order, pairs, oddOrder, oddGroups)
		}
	})
}

// Ports: ORM/TableTest::testFindListNoHydration
// A list read from rows is the list read from entities, and a group
// selected under an alias needs no entity field at all.
func TestFindListNoHydration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, _, name := listTables(t, kind, dsn)
		authors := orm.NewTable[ormtest.JoinAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: name})
		ctx := context.Background()
		for _, q := range []*orm.Query[ormtest.JoinAuthor]{
			authors.Find().OrderBy("id"),
			authors.Find().ApplyOptions(orm.FindOptions{Fields: []any{"id", "name"}}).OrderBy("id"),
		} {
			got, err := q.List(ctx, orm.ListOptions{Rows: true})
			if err != nil {
				t.Fatal(err)
			}
			if pairs := listPairs(got); !reflect.DeepEqual(pairs, authorPairs) {
				t.Errorf("list = %v; want %v", pairs, authorPairs)
			}
		}

		groups, err := authors.Find().Select("id", "name").SelectAs("odd", oddID()).OrderBy("id").
			GroupedList(ctx, orm.ListOptions{GroupField: []string{"odd"}, Rows: true})
		if err != nil {
			t.Fatal(err)
		}
		if order, pairs := groupPairs(groups); !reflect.DeepEqual(order, oddOrder) || !reflect.DeepEqual(pairs, oddGroups) {
			t.Errorf("groups %v = %v; want %v %v", order, pairs, oddOrder, oddGroups)
		}
	})
}

// selectClause returns the SELECT clause of q's SQL, unquoted.
func selectClause[E any](t *testing.T, q *orm.Query[E]) string {
	t.Helper()
	sql, err := q.SQL(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	sql = ormtest.Unquoted(sql)
	return sql[:strings.Index(sql, " FROM ")]
}

// Ports: ORM/TableTest::testFindListSelectedFields
// A list reads only the columns it shows when the query selects nothing
// and every field is a column; fields of several columns are joined with
// the separator. A query that selects its own fields keeps them.
func TestFindListSelectedFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		authors, articles, _ := listTables(t, kind, dsn)
		ctx := context.Background()
		q := authors.Find()
		if _, err := q.List(ctx, orm.ListOptions{}); err != nil {
			t.Fatal(err)
		}
		if got := selectClause(t, q); got != "SELECT Authors.id AS Authors__id, Authors.name AS Authors__name" {
			t.Errorf("list selects %q", got)
		}

		q = authors.Find().SelectAs("odd", oddID()).Select("id", "name")
		if _, err := q.GroupedList(ctx, orm.ListOptions{GroupField: []string{"odd"}}); err != nil {
			t.Fatal(err)
		}
		if got := selectClause(t, q); got != "SELECT (id % 2) AS odd, Authors.id AS Authors__id, Authors.name AS Authors__name" {
			t.Errorf("grouped list with its own fields selects %q", got)
		}

		a := articles.Find()
		if _, err := a.GroupedList(ctx, orm.ListOptions{GroupField: []string{"author_id"}}); err != nil {
			t.Fatal(err)
		}
		if got := selectClause(t, a); got != "SELECT Articles.id AS Articles__id, Articles.title AS Articles__title, Articles.author_id AS Articles__author_id" {
			t.Errorf("grouped list selects %q", got)
		}

		a = articles.Find().OrderBy("id")
		got, err := a.List(ctx, orm.ListOptions{ValueField: []string{"author_id", "title"}})
		if err != nil {
			t.Fatal(err)
		}
		if sel := selectClause(t, a); sel != "SELECT Articles.id AS Articles__id, Articles.author_id AS Articles__author_id, Articles.title AS Articles__title" {
			t.Errorf("list of two value fields selects %q", sel)
		}
		want := [][2]any{{int64(1), "1 First Article"}, {int64(2), "3 Second Article"}, {int64(3), "1 Third Article"}}
		if pairs := listPairs(got); !reflect.DeepEqual(pairs, want) {
			t.Errorf("list = %v; want %v", pairs, want)
		}

		got, err = articles.Find().OrderBy("id").List(ctx, orm.ListOptions{ValueField: []string{"id", "title"}, ValueSeparator: " : "})
		if err != nil {
			t.Fatal(err)
		}
		want = [][2]any{{int64(1), "1 : First Article"}, {int64(2), "2 : Second Article"}, {int64(3), "3 : Third Article"}}
		if pairs := listPairs(got); !reflect.DeepEqual(pairs, want) {
			t.Errorf("list = %v; want %v", pairs, want)
		}
	})
}

// Ports: ORM/TableTest::testFindListWithVirtualField
// A display field no column holds (filled by a formatter, Go's stand-in
// for an accessor) is listed, and the list does not narrow the select,
// which would leave out what the formatter needs.
func TestFindListWithVirtualField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, _, name := listTables(t, kind, dsn)
		authors := orm.NewTable[listAuthor](orm.TableConfig{Alias: "Authors", Table: "authors", Connection: name, DisplayField: []string{"bonus"}})
		ctx := context.Background()
		q := authors.Find().OrderBy("id").FormatResults(func(rows []listAuthor, _ orm.AnyQuery) []listAuthor {
			for i := range rows {
				rows[i].Bonus = "bonus"
			}
			return rows
		}, orm.FormatAppend)
		got, err := q.List(ctx, orm.ListOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if sel := selectClause(t, q); !strings.Contains(sel, "Authors.name AS Authors__name") {
			t.Errorf("the list narrowed the select: %s", sel)
		}
		want := [][2]any{{int64(1), "bonus"}, {int64(2), "bonus"}, {int64(3), "bonus"}, {int64(4), "bonus"}}
		if pairs := listPairs(got); !reflect.DeepEqual(pairs, want) {
			t.Errorf("list = %v; want %v", pairs, want)
		}

		g := authors.Find()
		if _, err := g.GroupedList(ctx, orm.ListOptions{GroupField: []string{"odd"}}); err != nil {
			t.Fatal(err)
		}
		if sel := selectClause(t, g); !strings.Contains(sel, "Authors.name AS Authors__name") {
			t.Errorf("a list grouped by a virtual field narrowed the select: %s", sel)
		}
	})
}

// Ports: ORM/TableTest::testFindListWithAssociatedTable, ORM/TableTest::testFindListWithArray
// A list can show a value of an associated entity (each article by its
// author's name): a path through the association property, read from
// the contained author, as entities and as rows; the select is not
// narrowed, since the path is no column.
func TestFindListWithAssociatedTable(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		authors, articles, _ := listTables(t, kind, dsn)
		orm.AddBelongsTo(articles, "Authors", authors, orm.BelongsToConfig{Property: "author"})
		ctx := context.Background()
		want := [][2]any{{int64(1), "mariano"}, {int64(2), "larry"}, {int64(3), "mariano"}}
		for _, rows := range []bool{false, true} {
			q := articles.Find().Contain("Authors").OrderBy("Articles.id")
			got, err := q.List(ctx, orm.ListOptions{ValueField: []string{"author.name"}, Rows: rows})
			if err != nil {
				t.Fatal(err)
			}
			if sel := selectClause(t, q); !strings.Contains(sel, "Authors.name AS Authors__name") || !strings.Contains(sel, "Articles.body AS Articles__body") {
				t.Errorf("the list narrowed the select: %s", sel)
			}
			if pairs := listPairs(got); !reflect.DeepEqual(pairs, want) {
				t.Errorf("list (rows %v) = %v; want %v", rows, pairs, want)
			}
		}
	})
}

// A key found twice keeps its first place and takes the last value, as a
// PHP array key assigned twice does.
func TestFindListRepeatedKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		_, articles, _ := listTables(t, kind, dsn)
		got, err := articles.Find().OrderBy("id").List(context.Background(), orm.ListOptions{KeyField: []string{"author_id"}, ValueField: []string{"title"}})
		if err != nil {
			t.Fatal(err)
		}
		want := [][2]any{{int64(1), "Third Article"}, {int64(3), "Second Article"}}
		if pairs := listPairs(got); !reflect.DeepEqual(pairs, want) {
			t.Errorf("list = %v; want %v", pairs, want)
		}
	})
}

// A misspelt list field is an error, not a list of nils; a grouped list
// needs a group and a plain list refuses one.
func TestFindListUnknownField(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		authors, _, _ := listTables(t, kind, dsn)
		ctx := context.Background()
		for name, run := range map[string]func() error{
			"unknown": func() error {
				_, err := authors.Find().List(ctx, orm.ListOptions{ValueField: []string{"nam"}})
				return err
			},
			"group on List": func() error {
				_, err := authors.Find().List(ctx, orm.ListOptions{GroupField: []string{"id"}})
				return err
			},
			"no group": func() error {
				_, err := authors.Find().GroupedList(ctx, orm.ListOptions{})
				return err
			},
		} {
			if err := run(); !errors.Is(err, orm.ErrListField) {
				t.Errorf("%s: err = %v; want ErrListField", name, err)
			}
		}
	})
}
