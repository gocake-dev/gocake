package connectiontest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/Query/SelectQueryTest::testFetchAssoc, Database/Query/SelectQueryTest::testFetchAssocWithEmptyResult
// Execute's statement converts a row through the select type map, so code
// reading one row gets Go values (an integer, a boolean) on every database,
// and a query with no rows gives an empty row rather than an error.
func TestStatementFetchAssoc(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ProfilesFixture(t, c)
		ctx := context.Background()
		stmt, err := c.SelectQuery().Select("id", "user_id", "is_active").From("profiles").
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"id": "integer", "user_id": "integer", "is_active": "boolean"})).
			OrderBy("id").Limit(1).Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		row, err := stmt.FetchAssoc()
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]any{"id": int64(1), "user_id": int64(1), "is_active": false}
		if !reflect.DeepEqual(row, want) {
			t.Errorf("FetchAssoc = %#v, want %#v", row, want)
		}
		if err := stmt.Close(); err != nil {
			t.Fatal(err)
		}

		stmt, err = c.SelectQuery().Select("id").From("profiles").Where(map[string]any{"id": -1}).Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		row, err = stmt.FetchAssoc()
		if err != nil || row == nil || len(row) != 0 {
			t.Errorf("FetchAssoc of no rows = %#v, %v; want an empty map", row, err)
		}
		// Past the end the cursor is closed; reading again still gives an
		// empty row.
		if row, err := stmt.FetchAssoc(); err != nil || len(row) != 0 {
			t.Errorf("second FetchAssoc = %#v, %v", row, err)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testFetchColumn, Database/Query/SelectQueryTest::testFetchColumnReturnsFalse
// FetchColumn reads one value of the next row, converted by its column's
// type; a position past the last column is reported as absent, which a
// converted boolean false is not (CakePHP returns false for both).
func TestStatementFetchColumn(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ProfilesFixture(t, c)
		q := c.SelectQuery().Select("id", "user_id", "is_active").From("profiles").
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"id": "integer", "user_id": "integer", "is_active": "boolean"})).
			Where(map[string]any{"id": 2}).Limit(1)
		for _, tc := range []struct {
			position int
			want     any
			ok       bool
		}{
			{0, int64(2), true},
			{1, int64(2), true},
			{2, false, true},
			{3, nil, false},
			{-1, nil, false},
		} {
			stmt, err := q.Execute(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			got, ok, err := stmt.FetchColumn(tc.position)
			if err != nil || ok != tc.ok || got != tc.want {
				t.Errorf("FetchColumn(%d) = %#v, %v, %v; want %#v, %v", tc.position, got, ok, err, tc.want, tc.ok)
			}
			if err := stmt.Close(); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testGetIterator
// Ranging over a statement passes every row through the decorators, as
// All does; All keeps its rows (CakePHP's buffered results) while each
// Execute runs the query again (disableBufferedResults), so rows deleted
// in between are gone from the statement and not from All.
func TestStatementRows(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		ctx := context.Background()
		q := c.SelectQuery().Select("id", "title").From("articles").
			DecorateResults(func(row map[string]any) (map[string]any, error) {
				row["generated"] = "test"
				return row, nil
			}, false)
		count := func() int {
			t.Helper()
			stmt, err := q.Execute(ctx)
			if err != nil {
				t.Fatal(err)
			}
			n := 0
			for row, err := range stmt.Rows() {
				if err != nil {
					t.Fatal(err)
				}
				if row["generated"] != "test" {
					t.Errorf("row %v not decorated", row)
				}
				n++
			}
			return n
		}
		if n := count(); n != 3 {
			t.Errorf("iterated %d rows, want 3", n)
		}
		if rows := dbtest.All(t, q); len(rows) != 3 {
			t.Fatalf("All = %d rows, want 3", len(rows))
		}
		if _, err := c.Execute(ctx, "DELETE FROM articles WHERE author_id = 3"); err != nil {
			t.Fatal(err)
		}
		if n := count(); n != 2 {
			t.Errorf("after the delete, iterated %d rows, want 2", n)
		}
		if rows := dbtest.All(t, q); len(rows) != 3 {
			t.Errorf("All after the delete = %d rows, want the 3 it kept", len(rows))
		}
	})
}

// A decorator's error stops the iteration and is yielded once, and
// stopping a range early closes the cursor, so a statement that is not
// read to the end does not hold its connection.
func TestStatementRowsErrorsAndEarlyStop(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ProfilesFixture(t, c)
		ctx := context.Background()
		boom := errors.New("boom")
		stmt, err := c.SelectQuery().Select("id").From("profiles").
			DecorateResults(func(map[string]any) (map[string]any, error) { return nil, boom }, false).
			Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := stmt.FetchAllAssoc(); !errors.Is(err, boom) {
			t.Errorf("FetchAllAssoc error = %v, want the decorator's", err)
		}
		// Decorators work on maps; FetchNum does not apply them.
		stmt, err = c.SelectQuery().Select("id").From("profiles").OrderBy("id").
			DecorateResults(func(map[string]any) (map[string]any, error) { return nil, boom }, false).
			Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		rows, err := stmt.FetchAllNum()
		if err != nil || len(rows) != 4 {
			t.Errorf("FetchAllNum = %v, %v; want 4 rows", rows, err)
		}

		// Stopping early closes the cursor: the statements leave no open
		// rows behind (sql.DB would otherwise keep a connection each).
		for range 3 {
			stmt, err := c.SelectQuery().Select("id").From("profiles").Execute(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, err := range stmt.Rows() {
				if err != nil {
					t.Fatal(err)
				}
				break
			}
		}
		if n, err := c.SelectQuery().From("profiles").Count(ctx); err != nil || n != 4 {
			t.Errorf("Count after early stops = %d, %v", n, err)
		}
	})
}

// FetchNum and FetchAllNum keep the column order and convert typed
// columns by name, and the statement tells its columns and SQL.
func TestStatementFetchNum(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ProfilesFixture(t, c)
		stmt, err := c.SelectQuery().Select("is_active", "first_name").From("profiles").
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"is_active": "boolean"})).
			Where(map[string]any{"id IN": []int{2, 3}}).OrderBy("id").Execute(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if got := stmt.Columns(); !reflect.DeepEqual(got, []string{"is_active", "first_name"}) || stmt.ColumnCount() != 2 {
			t.Errorf("Columns = %v (%d)", got, stmt.ColumnCount())
		}
		if stmt.QueryString() == "" {
			t.Error("QueryString is empty")
		}
		rows, err := stmt.FetchAllNum()
		want := [][]any{{false, "nate"}, {true, "larry"}}
		if err != nil || !reflect.DeepEqual(rows, want) {
			t.Errorf("FetchAllNum = %#v, %v; want %#v", rows, err, want)
		}
		if row, err := stmt.FetchNum(); err != nil || row != nil {
			t.Errorf("FetchNum past the end = %v, %v; want nil", row, err)
		}
	})
}
