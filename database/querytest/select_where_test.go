package querytest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// titles runs q and returns the first column of each row.
func titles(t *testing.T, q *database.SelectQuery) []string {
	t.Helper()
	stmt, err := q.Execute(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := stmt.FetchAllNum()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, row := range rows {
		var v string
		if err := dbtest.ScanValues(row, &v); err != nil {
			t.Fatal(err)
		}
		out = append(out, v)
	}
	return out
}

// Ports: Database/Query/SelectQueryTest::testSelectWhereOperatorMoreThan, Database/Query/SelectQueryTest::testSelectWhereOperatorLessThanEqual, Database/Query/SelectQueryTest::testSelectWhereOperatorNotEqual, Database/Query/SelectQueryTest::testSelectWhereOperatorLike
// Conditions with operators select the right rows on every database, with
// the values bound rather than written into the SQL.
func TestSelectWhereOperators(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		for _, tc := range []struct {
			cond map[string]any
			want int
		}{
			{map[string]any{"id >": 1}, 2},
			{map[string]any{"id <=": 2}, 2},
			{map[string]any{"id !=": 2}, 2},
			{map[string]any{"title LIKE": "First Article"}, 1},
			{map[string]any{"title not like": "First%"}, 2},
			{map[string]any{"id": 3}, 1},
		} {
			got := titles(t, c.SelectQuery().Select("title").From("articles").Where(tc.cond))
			if len(got) != tc.want {
				t.Errorf("%v: %v rows, want %d", tc.cond, got, tc.want)
			}
		}
		got := titles(t, c.SelectQuery().Select("title").From("articles").Where(map[string]any{"title LIKE": "First Article"}))
		if len(got) != 1 || got[0] != "First Article" {
			t.Errorf("LIKE: %v", got)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testWhereInArray, Database/Query/SelectQueryTest::testSelectWhereArrayTypeEmpty
// IN takes a list of bound values; an empty list cannot make SQL and is
// an error, never a query that matches everything.
func TestSelectWhereIn(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		q := c.SelectQuery().Select("id").From("articles").Where(map[string]any{"id IN": []int{2, 3}})
		sql, args, err := q.Statement()
		if err != nil || len(args) != 2 {
			t.Fatalf("SQL = %s %v %v", sql, args, err)
		}
		if got := titles(t, q); len(got) != 2 {
			t.Errorf("IN (2, 3): %v", got)
		}
		_, _, err = c.SelectQuery().Select("id").From("articles").Where(map[string]any{"id IN": []int{}}).Statement()
		if !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("empty IN: %v", err)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectLimit
// LIMIT caps the rows; OFFSET skips rows on every dialect.
func TestSelectLimit(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		for _, n := range []int{1, 2} {
			if got := titles(t, c.SelectQuery().Select("title").From("articles").Limit(n)); len(got) != n {
				t.Errorf("limit %d: %v", n, got)
			}
		}
		got := titles(t, c.SelectQuery().Select("title").From("articles").Where(map[string]any{"id >": 0}).Limit(1).Offset(2))
		if len(got) != 1 {
			t.Errorf("offset: %v", got)
		}
		if _, _, err := c.SelectQuery().Select("title").From("articles").Offset(1).Statement(); !errors.Is(err, database.ErrInvalidQuery) {
			t.Errorf("offset without limit: %v", err)
		}
	})
}

// LIMIT 0 is a limit like any other: it is written and finds no rows, so
// a computed limit of 0 (an empty page, a used-up quota) never reads the
// whole table. A query without Limit has no LIMIT clause; a negative
// limit or offset is refused rather than left to each dialect (SQLite
// reads a negative LIMIT as no limit, MySQL and PostgreSQL fail).
func TestSelectLimitZeroAndNegative(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		sql, _, err := c.SelectQuery().Select("title").From("articles").Limit(0).Statement()
		if err != nil || !strings.HasSuffix(sql, " LIMIT 0") {
			t.Errorf("Limit(0) SQL = %s, %v", sql, err)
		}
		if got := titles(t, c.SelectQuery().Select("title").From("articles").Limit(0)); len(got) != 0 {
			t.Errorf("Limit(0) rows = %v", got)
		}
		sql, _, err = c.SelectQuery().Select("title").From("articles").Statement()
		if err != nil || strings.Contains(sql, "LIMIT") {
			t.Errorf("no Limit SQL = %s, %v", sql, err)
		}
		if got := titles(t, c.SelectQuery().Select("title").From("articles")); len(got) != 3 {
			t.Errorf("no Limit rows = %v", got)
		}
		for name, q := range map[string]*database.SelectQuery{
			"negative limit":  c.SelectQuery().Select("title").From("articles").Limit(-1),
			"negative offset": c.SelectQuery().Select("title").From("articles").Limit(1).Offset(-1),
		} {
			if _, _, err := q.Statement(); !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
}

// Conditions compile to quoted, deterministic SQL: nested OR/NOT groups,
// IS NULL, and an error for anything that is not a known operator, so a
// condition key cannot carry SQL of its own.
func TestSelectWhereSQL(t *testing.T) {
	c, err := database.Open("test", "sqlite:///:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	q := c.SelectQuery().Select("id").FromAs("Users", "users").
		Where(map[string]any{"OR": map[string]any{"Users.email": "a", "Users.username": "a"}, "deleted IS": nil}).
		Where(map[string]any{"NOT": map[string]any{"id": 1}})
	got, args, err := q.Statement()
	// Every condition joins one AND list, as CakePHP's where() does; IS NULL
	// writes its operand in parentheses, as CakePHP's UnaryExpression.
	want := `SELECT "id" FROM "users" "Users" WHERE (("Users"."email" = ? OR "Users"."username" = ?) AND ("deleted") IS NULL AND NOT ("id" = ?))`
	if err != nil || got != want || len(args) != 3 {
		t.Errorf("SQL = %s %v %v\nwant  %s", got, args, err, want)
	}
	for _, bad := range []map[string]any{
		{"id = 1 OR 1": 1},
		{"id; DROP": 1},
		{"id": nil},
		{"id": []int{1, 2}},
		{"OR": 1},
		{" ": 1},
	} {
		if _, _, err := c.SelectQuery().Select("id").From("users").Where(bad).Statement(); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("%v: err = %v, want ErrInvalidExpression", bad, err)
		}
	}
}

// A condition key with the driver's quote inside it is not a field name,
// so it is refused before any SQL is written (id"or(1=1)or"id would
// otherwise close its quotes and select every row). The quoter's own
// doubling of such a quote is tested in quoter_test.go.
func TestSelectWhereQuoteInFieldName(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		q := map[string]string{"mysql": "`"}[kind]
		if q == "" {
			q = `"`
		}
		field := "id" + q + "or(1=1)or" + q + "id"
		_, _, err := c.SelectQuery().Select("title").From("articles").Where(map[string]any{field: 1}).Statement()
		if !errors.Is(err, database.ErrInvalidExpression) {
			t.Fatalf("err = %v, want ErrInvalidExpression", err)
		}
		if err := dbtest.StatementFailure(c.SelectQuery().Select("title").From("articles").Where(map[string]any{field: 1}).Execute(context.Background())); !errors.Is(err, database.ErrInvalidExpression) {
			t.Fatalf("Execute err = %v, want ErrInvalidExpression", err)
		}
	})
}
