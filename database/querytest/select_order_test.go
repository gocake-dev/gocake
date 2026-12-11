package querytest

import (
	"context"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// createThings creates the table things (id, name) with rows.
func createThings(t *testing.T, c *database.Connection, rows string) {
	t.Helper()
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TABLE things (id INTEGER PRIMARY KEY, name VARCHAR(20))",
		"INSERT INTO things (id, name) VALUES " + rows,
	} {
		if _, err := c.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
}

// ids runs q, which selects one integer column, and returns the values.
func ids(t *testing.T, ctx context.Context, q *database.SelectQuery) []int {
	t.Helper()
	stmt, err := q.Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := stmt.FetchAllNum()
	if err != nil {
		t.Fatal(err)
	}
	var out []int
	for _, row := range rows {
		var v int
		if err := dbtest.ScanValues(row, &v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

// ORDER BY entries are written in the order they were added, each field
// quoted, after WHERE and before LIMIT (select_builder_test.go ports
// SelectQueryTest's order-by cases themselves).
func TestSelectOrderBySQL(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	got, args, err := c.SelectQuery().Select("id").FromAs("Articles", "articles").
		Where(map[string]any{"Articles.published": true}).
		OrderByDesc("Articles.created").OrderByAsc("Articles.id").Limit(20).Offset(40).Statement()
	want := `SELECT "id" FROM "articles" "Articles" WHERE "Articles"."published" = ? ORDER BY "Articles"."created" DESC, "Articles"."id" ASC LIMIT 20 OFFSET 40`
	if err != nil || got != want || len(args) != 1 {
		t.Errorf("SQL = %s %v, %v\nwant  %s", got, args, err, want)
	}
}

// The rows come back in the requested order on every database.
func TestSelectOrderByExecute(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		createThings(t, c, "(1, 'b'), (2, 'a'), (3, 'b')")
		for _, tc := range []struct {
			name string
			desc bool
			want []int
		}{{"asc", false, []int{2, 1, 3}}, {"desc", true, []int{1, 3, 2}}} {
			q := c.SelectQuery().Select("id").From("things")
			if tc.desc {
				q.OrderByDesc("name")
			} else {
				q.OrderByAsc("name")
			}
			q.OrderByAsc("id")
			if got := ids(t, ctx, q); !slices.Equal(got, tc.want) {
				t.Errorf("%s: ids = %v, want %v", tc.name, got, tc.want)
			}
		}
	})
}

// Count counts every row the conditions match, whatever the limit,
// offset and order; a DISTINCT query is counted as a subquery so that
// duplicates are folded first.
func TestSelectCount(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	got, _, err := c.SelectQuery().Select("id").FromAs("T", "things").Where(map[string]any{"T.name": "b"}).
		OrderByAsc("T.id").Limit(1).Offset(1).CountStatement()
	if want := `SELECT COUNT(*) AS "count" FROM "things" "T" WHERE "T"."name" = ?`; err != nil || got != want {
		t.Errorf("CountSQL = %s, %v\nwant  %s", got, err, want)
	}
	got, _, err = c.SelectQuery().Select("name").From("things").Distinct(true).Limit(5).CountStatement()
	if want := `SELECT COUNT(*) AS "count" FROM (SELECT DISTINCT "name" FROM "things") "count_source"`; err != nil || got != want {
		t.Errorf("distinct CountSQL = %s, %v\nwant  %s", got, err, want)
	}

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		createThings(t, c, "(1, 'b'), (2, 'a'), (3, 'b')")
		n, err := c.SelectQuery().Select("id").From("things").Where(map[string]any{"name": "b"}).Limit(1).Offset(1).Count(ctx)
		if err != nil || n != 2 {
			t.Errorf("Count = %d, %v; want 2", n, err)
		}
		n, err = c.SelectQuery().Select("name").From("things").Distinct(true).Count(ctx)
		if err != nil || n != 2 {
			t.Errorf("distinct Count = %d, %v; want 2", n, err)
		}
		n, err = c.SelectQuery().Select("id").From("things").Where(map[string]any{"name": "none"}).Count(ctx)
		if err != nil || n != 0 {
			t.Errorf("Count of nothing = %d, %v; want 0", n, err)
		}
	})
}
