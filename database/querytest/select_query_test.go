package querytest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Every identifier the builder writes is quoted for the dialect, so a
// column named like a reserved word ("order") works on every database.
func TestSelectQuerySQL(t *testing.T) {
	c, err := database.Open("test", "sqlite:///:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	got, _, err := c.SelectQuery().Select("id", "order").SelectAs("t", "Articles.title").FromAs("Articles", "articles").Statement()
	if want := `SELECT "id", "order", "Articles"."title" AS "t" FROM "articles" "Articles"`; err != nil || got != want {
		t.Errorf("SQL = %s, %v\nwant  %s", got, err, want)
	}
	got, _, _ = c.SelectQuery().Select("*").From("a", "b").Statement()
	if want := `SELECT * FROM "a", "b"`; got != want {
		t.Errorf("SQL = %s, want %s", got, want)
	}
	if _, _, err := c.SelectQuery().From("a").Statement(); !errors.Is(err, database.ErrEmptySelect) {
		t.Errorf("no fields: %v", err)
	}
}

// The quoted statement runs on each database and reads the rows back.
func TestSelectQueryExecute(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		for _, stmt := range []string{
			"CREATE TABLE " + c.QuoteIdentifier("things") + " (" + c.QuoteIdentifier("order") + " INTEGER, " + c.QuoteIdentifier("name") + " VARCHAR(20))",
			"INSERT INTO " + c.QuoteIdentifier("things") + " VALUES (1, 'one'), (2, 'two')",
		} {
			if _, err := c.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		rows, err := c.SelectQuery().Select("order", "name").From("things").Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got, err := rows.FetchAllNum()
		if err != nil || len(got) != 2 {
			t.Errorf("rows = %v, %v", got, err)
		}
	})
}
