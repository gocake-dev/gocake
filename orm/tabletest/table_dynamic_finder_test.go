package tabletest

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// dynamicWhere returns the WHERE clause of sql with identifier quotes
// removed and every placeholder written as ?, so the three dialects
// compare alike.
func dynamicWhere(t *testing.T, sql string) string {
	t.Helper()
	i := strings.Index(sql, " WHERE ")
	if i < 0 {
		t.Fatalf("no WHERE in %s", sql)
		return ""
	}
	w := strings.NewReplacer(`"`, "", "`", "").Replace(sql[i+len(" WHERE "):])
	return regexp.MustCompile(`(:c\d+|\$\d+|\?)`).ReplaceAllString(w, "?")
}

// Ports: ORM/TableTest::testMagicFindDefaultToAll, ORM/TableTest::testMagicFindFirstAnd, ORM/TableTest::testMagicFindFirstOr, ORM/TableTest::testMagicFindAll, ORM/TableTest::testMagicFindAllAnd, ORM/TableTest::testMagicFindAllOr
// A finder named after its fields (findByUsername, findAllByAuthorIdOrPublished)
// is the shortest way to read rows by a few columns; the conditions must be
// qualified by the alias, in the order of the name, AND or OR as named, and
// add no limit or order, or a page built on them would read other rows.
func TestDynamicFinders(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		authors, articles, _ := getTables(t, kind, dsn)
		ctx := context.Background()

		cases := []struct {
			name  string
			sql   func() (string, error)
			where string
			count func() (int, error)
			want  int
		}{
			{"findByName", func() (string, error) { return authors.FindBy("findByName", "garrett").SQL(ctx) },
				"Authors.name = ?", func() (int, error) { return authors.FindBy("findByName", "garrett").Count(ctx) }, 1},
			{"findByNameAndId", func() (string, error) { return authors.FindBy("findByNameAndId", "garrett", 4).SQL(ctx) },
				"(Authors.name = ? AND Authors.id = ?)", func() (int, error) { return authors.FindBy("findByNameAndId", "garrett", 4).Count(ctx) }, 1},
			{"findByNameOrId", func() (string, error) { return authors.FindBy("findByNameOrId", "garrett", 1).SQL(ctx) },
				"(Authors.name = ? OR Authors.id = ?)", func() (int, error) { return authors.FindBy("findByNameOrId", "garrett", 1).Count(ctx) }, 2},
			{"findAllByAuthorId", func() (string, error) { return articles.FindBy("findAllByAuthorId", 1).SQL(ctx) },
				"Articles.author_id = ?", func() (int, error) { return articles.FindBy("findAllByAuthorId", 1).Count(ctx) }, 2},
			{"findAllByAuthorIdAndPublished", func() (string, error) {
				return articles.FindBy("findAllByAuthorIdAndPublished", 1, "Y").SQL(ctx)
			}, "(Articles.author_id = ? AND Articles.published = ?)", func() (int, error) {
				return articles.FindBy("findAllByAuthorIdAndPublished", 1, "Y").Count(ctx)
			}, 2},
			{"findAllByAuthorIdOrPublished", func() (string, error) {
				return articles.FindBy("findAllByAuthorIdOrPublished", 1, "Y").SQL(ctx)
			}, "(Articles.author_id = ? OR Articles.published = ?)", func() (int, error) {
				return articles.FindBy("findAllByAuthorIdOrPublished", 1, "Y").Count(ctx)
			}, 3},
		}
		for _, tc := range cases {
			sql, err := tc.sql()
			if err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			if got := dynamicWhere(t, sql); got != tc.where {
				t.Errorf("%s: WHERE %s; want %s", tc.name, got, tc.where)
			}
			if strings.Contains(sql, " LIMIT ") || strings.Contains(sql, " ORDER BY ") {
				t.Errorf("%s: %s has a limit or an order", tc.name, sql)
			}
			n, err := tc.count()
			if err != nil || n != tc.want {
				t.Errorf("%s: %d rows, %v; want %d", tc.name, n, err, tc.want)
			}
		}

		got, err := authors.FindBy("findByName", "garrett").First(ctx)
		if err != nil || got == nil || got.ID != 4 {
			t.Errorf("findByName garrett = %+v, %v; want author 4", got, err)
		}

		// A finder other than all, named between find and By, is applied.
		calls := 0
		articles.AddFinder("published", func(q *orm.Query[getArticle], _ ...any) (*orm.Query[getArticle], error) {
			calls++
			return q.Where(map[string]any{"Articles.published": "Y"}), nil
		})
		if _, err := articles.UpdateAll(ctx, map[string]any{"published": "N"}, map[string]any{"id": 3}); err != nil {
			t.Fatal(err)
		}
		rows, err := articles.FindBy("findPublishedByAuthorId", 1).All(ctx)
		if err != nil || len(rows) != 1 || rows[0].ID != 1 || calls != 1 {
			t.Errorf("findPublishedByAuthorId = %d rows, %v (%d finder calls); want article 1 through the finder", len(rows), err, calls)
		}
	})
}

// Ports: ORM/TableTest::testMagicFindError, ORM/TableTest::testMagicFindErrorMissingField, ORM/TableTest::testMagicFindErrorMixOfOperators
// A dynamic finder given fewer values than fields, or mixing And with Or,
// must fail rather than read rows with a field left out or grouped in a way
// nobody meant.
func TestDynamicFinderErrors(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		authors, _, _ := getTables(t, kind, dsn)
		ctx := context.Background()
		cases := []struct {
			method string
			args   []any
			msg    string
		}{
			{"findByName", nil, "not enough arguments for magic finder; got 0 required 1"},
			{"findByNameAndId", []any{"garrett"}, "not enough arguments for magic finder; got 1 required 2"},
			{"findByNameAndIdOrPassword", []any{"garrett", 1, "sekret"}, `cannot mix "and" & "or" in a magic finder`},
			{"findName", []any{"garrett"}, "unknown method `findName` called on `Authors`"},
		}
		for _, tc := range cases {
			_, err := authors.FindBy(tc.method, tc.args...).All(ctx)
			if !errors.Is(err, orm.ErrDynamicFinder) || !strings.Contains(err.Error(), tc.msg) {
				t.Errorf("%s(%v): err = %v; want ErrDynamicFinder with %q", tc.method, tc.args, err, tc.msg)
			}
		}
	})
}

// FindBy's method name names columns, so a name holding an operator, another
// table's column or a function call must build no query at all: in PHP the
// name is a source identifier and cannot carry them, but a Go string can
// arrive from anywhere. find('list') and find('threaded') are Query methods
// in gocake, so their magic names are refused rather than failing later as
// an unknown finder.
func TestDynamicFinderRefusesNonColumnNames(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		authors, _, _ := getTables(t, kind, dsn)
		ctx := context.Background()
		cases := []struct {
			method string
			args   []any
			msg    string
		}{
			{"findByRole !=", []any{"x"}, "is not a column name"},
			{"findByUsername LIKE", []any{"%"}, "is not a column name"},
			{"findByAuthors.password", []any{"x"}, "is not a column name"},
			{"findBySleep(1.5)", []any{1}, "is not a column name"},
			{"findByNameOrId = 1 OR 1", []any{1, 2}, "is not a column name"},
			{"findListByName", []any{"mariano"}, "Query.List"},
			{"findThreadedByName", []any{"mariano"}, "Query.Threaded"},
		}
		for _, tc := range cases {
			q := authors.FindBy(tc.method, tc.args...)
			_, err := q.All(ctx)
			if !errors.Is(err, orm.ErrDynamicFinder) || !strings.Contains(err.Error(), tc.msg) {
				t.Errorf("%s: err = %v; want ErrDynamicFinder with %q", tc.method, err, tc.msg)
			}
		}
		// The way the refusal points to still works.
		list, err := authors.FindBy("findByName", "mariano").List(ctx, orm.ListOptions{})
		if err != nil || len(list) != 1 {
			t.Fatalf("FindBy(findByName).List = %v, %v; want one entry", list, err)
		}
	})
}
