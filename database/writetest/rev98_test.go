package writetest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// smuggledColumns are column names that carry SQL after or instead of a
// name. The quoter recognises a leading "things.title" and copies the rest
// as it is, so each would run as SQL if it reached the statement.
var smuggledColumns = []string{
	"things.title = (SELECT body FROM things WHERE id = 2), title",
	"title) SELECT 9, 'x', 'y' --",
	"(x",
	"title, body",
	"title = 'x'",
	"things.title --",
	"title /* x */",
	"",
	"title; DROP TABLE things",
}

// The columns of Insert and Update are written into the statement, so an
// application that passes a decoded form or JSON map as the values must
// not be able to send SQL in a key: such a column is refused before any
// SQL is sent and the table is unchanged (REV-98).
func TestWriteQueriesRefuseColumnsThatAreNotNames(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.OpenThings(t, dsn)
		ctx := context.Background()
		want := [][]string{{"1", "a title", "a body"}, {"2", "another title", "another body"}}
		unchanged := func(what string) {
			t.Helper()
			if got := dbtest.RawRows(t, c, "SELECT id, title, body FROM things ORDER BY id"); !slices.EqualFunc(got, want, slices.Equal) {
				t.Fatalf("%s changed the table: %v", what, got)
			}
		}
		for _, col := range smuggledColumns {
			if _, err := c.Update(ctx, "things", map[string]any{col: "x"}, map[string]any{"id": 1}, nil); !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("Connection.Update with column %q: err %v, want ErrInvalidQuery", col, err)
			}
			unchanged("Connection.Update " + col)
			if _, err := c.UpdateQuery("things").Set(col, "x").Where(map[string]any{"id": 1}).Execute(ctx); !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("UpdateQuery.Set with column %q: err %v, want ErrInvalidQuery", col, err)
			}
			unchanged("UpdateQuery.Set " + col)
			if _, err := c.UpdateQuery("things").SetValues(map[string]any{"body": "b", col: "x"}).Where(map[string]any{"id": 1}).Execute(ctx); !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("UpdateQuery.SetValues with column %q: err %v, want ErrInvalidQuery", col, err)
			}
			unchanged("UpdateQuery.SetValues " + col)
			if _, err := c.Insert(ctx, "things", map[string]any{"id": 3, col: "x"}, nil); !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("Connection.Insert with column %q: err %v, want ErrInvalidQuery", col, err)
			}
			unchanged("Connection.Insert " + col)
			if _, err := c.InsertQuery("things").Insert("id", col).Values(map[string]any{"id": 3, col: "x"}).Execute(ctx); !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("InsertQuery.Insert with column %q: err %v, want ErrInvalidQuery", col, err)
			}
			unchanged("InsertQuery.Insert " + col)
		}
	})
}

// Names CakePHP quotes still work as write columns: plain names, a table
// prefix, a quoted name, and names with spaces or hyphens.
func TestWriteQueriesTakeColumnNames(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		for _, stmt := range []string{
			"DROP TABLE IF EXISTS odd_names",
			"CREATE TABLE odd_names (id INTEGER NOT NULL PRIMARY KEY, " + c.QuoteIdentifier("long name") + " VARCHAR(20), " + c.QuoteIdentifier("with-hyphen") + " VARCHAR(20))",
		} {
			if _, err := c.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := c.Insert(ctx, "odd_names", map[string]any{"id": 1, "long name": "a", "with-hyphen": "b"}, nil); err != nil {
			t.Fatalf("Insert: %v", err)
		}
		if _, err := c.InsertQuery("odd_names").Insert("id", c.QuoteIdentifier("long name")).Values(map[string]any{"id": 2, "long name": "q"}).Execute(ctx); err != nil {
			t.Fatalf("InsertQuery with a quoted name: %v", err)
		}
		if _, err := c.Update(ctx, "odd_names", map[string]any{"long name": "c", "with-hyphen": "d"}, map[string]any{"id": 1}, nil); err != nil {
			t.Fatalf("Update: %v", err)
		}
		if _, err := c.UpdateQuery("odd_names").Set("id", 3).Where(map[string]any{"id": 2}).Execute(ctx); err != nil {
			t.Fatalf("UpdateQuery.Set: %v", err)
		}
		got := dbtest.RawRows(t, c, "SELECT id, "+c.QuoteIdentifier("long name")+", "+c.QuoteIdentifier("with-hyphen")+" FROM odd_names ORDER BY id")
		want := [][]string{{"1", "c", "d"}, {"3", "q", "NULL"}}
		if !slices.EqualFunc(got, want, slices.Equal) {
			t.Fatalf("rows = %v, want %v", got, want)
		}
	})
}
