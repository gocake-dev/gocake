package writetest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

func createArticles(t *testing.T, c *database.Connection) {
	t.Helper()
	q := c.QuoteIdentifier
	stmt := "CREATE TABLE " + q("articles") + " (" + q("id") + " INTEGER, " + q("title") + " VARCHAR(50), " + q("body") + " VARCHAR(50))"
	if _, err := c.Execute(context.Background(), stmt); err != nil {
		t.Fatal(err)
	}
	if _, err := c.InsertQuery("articles").Insert("id", "title", "body").
		Values(map[string]any{"id": 1, "title": "first", "body": "a"}).
		Values(map[string]any{"id": 2, "title": "second", "body": "b"}).Execute(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// Ports: Database/Query/DeleteQueryTest::testDeleteWithFrom, Database/Query/DeleteQueryTest::testDeleteNoFrom
// A delete removes the rows its conditions select, or every row without
// any, and reports how many went; values are bound, never written into
// the SQL.
func TestDeleteQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		createArticles(t, c)
		ctx := context.Background()
		qi := c.QuoteIdentifier
		got, args, err := c.DeleteQuery("articles").Where(map[string]any{"id": 1}).Where(map[string]any{"title !=": "x"}).Statement()
		want := "DELETE FROM " + qi("articles") + " WHERE (" + qi("id") + " = ? AND " + qi("title") + " != ?)"
		if err != nil || got != want || len(args) != 2 {
			t.Errorf("SQL = %s %v %v\nwant %s", got, args, err, want)
		}
		res, err := c.DeleteQuery("articles").Where(map[string]any{"id": 1}).Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Errorf("RowsAffected = %d, want 1", n)
		}
		if got, _, _ := c.DeleteQuery("articles").Statement(); got != "DELETE FROM "+qi("articles") {
			t.Errorf("SQL = %s", got)
		}
		// testDeleteWithFrom: the table given to From instead.
		res, err = c.DeleteQuery("").From("articles").Where("1 = 1").Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 1 {
			t.Errorf("RowsAffected = %d, want the 1 row left", n)
		}
		if _, _, err := c.DeleteQuery("").Statement(); !errors.Is(err, database.ErrEmptyDelete) {
			t.Errorf("no table: %v", err)
		}
		if _, err := c.DeleteQuery("articles").Where(map[string]any{"OR": 1}).Execute(ctx); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("bad condition: %v", err)
		}
	})
}
