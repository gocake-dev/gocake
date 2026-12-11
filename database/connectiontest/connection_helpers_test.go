package connectiontest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// named turns a query with named placeholders and their typed values into
// the "?" form Query takes, through a ValueBinder.
func named(t *testing.T, c *database.Connection, query string, values map[string]any, types map[string]string) (string, []any) {
	t.Helper()
	var b database.ValueBinder
	for name, v := range values {
		b.Bind(":"+name, v, types[name])
	}
	sql, args, err := b.Positional(query, c.Driver())
	if err != nil {
		t.Fatal(err)
	}
	return sql, args
}

// Ports: Database/ConnectionTest::testExecuteWithArguments, Database/ConnectionTest::testExecuteWithArgumentsAndTypes
//
// Raw SQL takes its parameters typed as the query builder's are: a Typed
// argument is converted by its type (a time.Time as a "date" is the text
// 2012-01-01), positional or, through a ValueBinder, named.
func TestConnectionQueryWithTypedArguments(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		if got := dbtest.RawRows(t, c, "SELECT 1 + ?", database.Typed(1, "integer")); !slices.Equal(got[0], []string{"2"}) || len(got) != 1 {
			t.Fatalf("SELECT 1 + ? = %v, want [[2]]", got)
		}
		got := dbtest.RawRows(t, c, "SELECT 1 + ? + ? AS total", database.Typed(2, "integer"), database.Typed(3, "integer"))
		if len(got) != 1 || got[0][0] != "6" {
			t.Fatalf("positional total = %v, want [[6]]", got)
		}
		sql, args := named(t, c, "SELECT 1 + :one + :two AS total",
			map[string]any{"one": 2, "two": 3}, map[string]string{"one": "integer", "two": "integer"})
		got = dbtest.RawRows(t, c, sql, args...)
		if len(got) != 1 || got[0][0] != "6" {
			t.Fatalf("named total = %v, want [[6]]", got)
		}
		day := time.Date(2012, 1, 1, 0, 0, 0, 0, time.UTC)
		got = dbtest.RawRows(t, c, "SELECT '2012-01-01' = ?", database.Typed(day, "date"))
		if len(got) != 1 || (got[0][0] != "1" && got[0][0] != "true") {
			t.Fatalf("'2012-01-01' = date = %v, want true", got)
		}
	})
}

// Ports: Database/ConnectionTest::testExecuteWithMissingType
//
// A type name nothing is mapped to converts as a string, as TypeFactory
// does, so a value a string cannot hold is refused before the statement
// is sent, not passed to the driver to guess. (PHP's case uses a
// DateTime, which has no string form; Go's time.Time is a fmt.Stringer,
// so a slice stands in for it.)
func TestConnectionTypedArgumentOfUnknownType(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		err := dbtest.QueryFailure(c.Query(ctx, "SELECT ?", database.Typed([]int{2012}, "bar")))
		var qe *database.QueryError
		if !errors.As(err, &qe) {
			t.Fatalf("Query with an unconvertible value: %v, want a *QueryError", err)
		}
		if _, err := c.Execute(ctx, "SELECT ?", database.Typed([]int{2012}, "bar")); err == nil {
			t.Fatal("Execute with an unconvertible value succeeded")
		}
	})
}

// Ports: Database/ConnectionTest::testInsertWithMatchingTypes
//
// Insert writes one row from a map of column to value, each bound with
// the column's type: the string "3" is stored as the integer 3.
func TestConnectionInsert(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.OpenThings(t, dsn)
		ctx := context.Background()
		data := map[string]any{"id": "3", "title": "a title", "body": "a body"}
		if _, err := c.Insert(ctx, "things", data, map[string]string{"id": "integer", "title": "string", "body": "string"}); err != nil {
			t.Fatal(err)
		}
		got := dbtest.RawRows(t, c, "SELECT id, title, body FROM things WHERE id = 3")
		if len(got) != 1 || !slices.Equal(got[0], []string{"3", "a title", "a body"}) {
			t.Fatalf("inserted row = %v", got)
		}
		if _, err := c.Insert(ctx, "things", map[string]any{}, nil); !errors.Is(err, database.ErrEmptyInsert) {
			t.Fatalf("Insert without values: %v, want ErrEmptyInsert", err)
		}
	})
}

// Ports: Database/ConnectionTest::testUpdateWithoutConditionsNorTypes, Database/ConnectionTest::testUpdateWithConditionsNoTypes, Database/ConnectionTest::testUpdateWithConditionsCombinedNoTypes
//
// Update without conditions changes every row; conditions take the forms
// Where takes, a map and SQL text mixed in a list among them.
func TestConnectionUpdate(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		values := map[string]any{"title": "changed the title!", "body": "changed the body!"}
		count := func(c *database.Connection) int {
			t.Helper()
			return len(dbtest.RawRows(t, c, "SELECT * FROM things WHERE title = ? AND body = ?", "changed the title!", "changed the body!"))
		}

		c := dbtest.OpenThings(t, dsn)
		if _, err := c.Update(ctx, "things", values, nil, nil); err != nil {
			t.Fatal(err)
		}
		if n := count(c); n != 2 {
			t.Fatalf("without conditions %d rows changed, want 2", n)
		}

		c = dbtest.OpenThings(t, dsn)
		if _, err := c.Update(ctx, "things", values, map[string]any{"id": 2}, nil); err != nil {
			t.Fatal(err)
		}
		if n := count(c); n != 1 {
			t.Fatalf("with id = 2 %d rows changed, want 1", n)
		}

		c = dbtest.OpenThings(t, dsn)
		if _, err := c.Update(ctx, "things", values, []any{map[string]any{"id": 2}, "body is not null"}, nil); err != nil {
			t.Fatal(err)
		}
		if n := count(c); n != 1 {
			t.Fatalf("with combined conditions %d rows changed, want 1", n)
		}
	})
}

// Ports: Database/ConnectionTest::testUpdateWithTypes, Database/ConnectionTest::testUpdateWithConditionsAndTypes
//
// The types apply to the values and the conditions: a time.Time set as a
// "date" is stored as 2012-01-01, and can be found again the same way.
func TestConnectionUpdateWithTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		day := time.Date(2012, 1, 1, 0, 0, 0, 0, time.UTC)
		values := map[string]any{"title": "changed the title!", "body": day}
		find := func(c *database.Connection) [][]string {
			t.Helper()
			sql, args := named(t, c, "SELECT body FROM things WHERE title = :title AND body = :body", values, map[string]string{"body": "date"})
			return dbtest.RawRows(t, c, sql, args...)
		}

		c := dbtest.OpenThings(t, dsn)
		if _, err := c.Update(ctx, "things", values, nil, map[string]string{"body": "date"}); err != nil {
			t.Fatal(err)
		}
		if got := find(c); len(got) != 2 || got[0][0] != "2012-01-01" || got[1][0] != "2012-01-01" {
			t.Fatalf("without conditions: %v, want two rows of 2012-01-01", got)
		}

		c = dbtest.OpenThings(t, dsn)
		if _, err := c.Update(ctx, "things", values, map[string]any{"id": "1"}, map[string]string{"body": "date", "id": "integer"}); err != nil {
			t.Fatal(err)
		}
		if got := find(c); len(got) != 1 || got[0][0] != "2012-01-01" {
			t.Fatalf("with id = 1: %v, want one row of 2012-01-01", got)
		}
	})
}

// Ports: Database/ConnectionTest::testDeleteNoConditions, Database/ConnectionTest::testDeleteWithConditions
//
// Delete without conditions empties the table; with them, only the
// matching rows go, the condition's value bound with its type.
func TestConnectionDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.OpenThings(t, dsn)
		if _, err := c.Delete(ctx, "things", nil, nil); err != nil {
			t.Fatal(err)
		}
		if n := len(dbtest.RawRows(t, c, "SELECT * FROM things")); n != 0 {
			t.Fatalf("%d rows left, want 0", n)
		}

		c = dbtest.OpenThings(t, dsn)
		for left, id := range []string{"1", "2"} {
			if _, err := c.Delete(ctx, "things", map[string]any{"id": id}, map[string]string{"id": "integer"}); err != nil {
				t.Fatal(err)
			}
			if n := len(dbtest.RawRows(t, c, "SELECT * FROM things")); n != 1-left {
				t.Fatalf("after deleting id %s %d rows left, want %d", id, n, 1-left)
			}
		}
	})
}

// Ports: Database/ConnectionTest::testSelectQuery
//
// A connection builds a SELECT whose rows come back keyed by column.
func TestConnectionSelectQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.OpenThings(t, dsn)
		stmt, err := c.SelectQuery().Select("*").From("things").Execute(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = stmt.Close() }()
		row, err := stmt.FetchAssoc()
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range []string{"title", "body"} {
			if _, ok := row[k]; !ok {
				t.Fatalf("row %v has no %q", row, k)
			}
		}
	})
}
