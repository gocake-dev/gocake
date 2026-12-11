package connectiontest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/ConnectionTest::testRunAndStatementIteration
// Running a query gives a Statement whose rows are read by ranging over
// it, so a caller never handles the driver's cursor. Connection::run is
// SelectQuery.Execute in gocake.
func TestStatementIteration(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery()
		q.SelectAs("field", database.NewQueryExpression("1", nil, ""))
		stmt, err := q.Execute(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		n := 0
		for row, err := range stmt.Rows() {
			if err != nil {
				t.Fatal(err)
			}
			n++
			// PHP compares loosely: MySQL reads the literal as text.
			if len(row) != 1 || fmt.Sprint(row["field"]) != "1" {
				t.Errorf("row = %#v, want field 1", row)
			}
		}
		if n != 1 {
			t.Errorf("%d rows, want 1", n)
		}
	})
}

// Ports: Database/ConnectionTest::testStatementReusing
// A statement can be run again after its cursor is closed, and the rows
// come again from the start: a caller polling a count, or re-reading a
// list, keeps one statement instead of rebuilding it.
func TestStatementReusing(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.OpenThings(t, dsn)
		ctx := context.Background()
		total, err := c.Query(ctx, "SELECT COUNT(*) AS total FROM things")
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			row, err := total.FetchAssoc()
			if err != nil {
				t.Fatal(err)
			}
			if fmt.Sprint(row["total"]) != "2" {
				t.Errorf("total = %#v, want 2", row)
			}
			if err := total.Close(); err != nil {
				t.Fatal(err)
			}
			if err := total.Execute(ctx); err != nil {
				t.Fatal(err)
			}
		}
		if err := total.Close(); err != nil {
			t.Fatal(err)
		}

		result, err := c.Query(ctx, "SELECT title, body  FROM things ORDER BY id")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = result.Close() }()
		want := []map[string]any{
			{"title": "a title", "body": "a body"},
			{"title": "another title", "body": "another body"},
		}
		for _, w := range want {
			row, err := result.FetchAssoc()
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(row, w) {
				t.Errorf("row = %#v, want %#v", row, w)
			}
		}
		if err := result.Close(); err != nil {
			t.Fatal(err)
		}
		if err := result.Execute(ctx); err != nil {
			t.Fatal(err)
		}
		row, err := result.FetchAssoc()
		if err != nil {
			t.Fatal(err)
		}
		if row["title"] != "a title" {
			t.Errorf("after Execute title = %#v, want a title", row["title"])
		}
	})
}

// Execute with arguments replaces the statement's own, converting and
// checking them as Query does; a statement read halfway is closed and
// read again from the start. Inside a transaction it runs on the
// transaction ctx carries, so it sees the transaction's writes.
func TestStatementExecuteArguments(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.OpenThings(t, dsn)
		ctx := context.Background()
		stmt, err := c.Query(ctx, "SELECT title FROM things WHERE id = ?", 1)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = stmt.Close() }()
		if !stmt.Next() {
			t.Fatalf("no row: %v", stmt.Err())
		}
		var title string
		if err := stmt.Scan(&title); err != nil || title != "a title" {
			t.Fatalf("Scan = %q, %v", title, err)
		}
		if err := stmt.Execute(ctx, database.Typed("2", "integer")); err != nil {
			t.Fatal(err)
		}
		if v, ok, err := stmt.FetchColumn(0); err != nil || !ok || v != "another title" {
			t.Errorf("FetchColumn = %#v, %v, %v; want another title", v, ok, err)
		}
		// Without arguments the last ones are sent again.
		if err := stmt.Execute(ctx); err != nil {
			t.Fatal(err)
		}
		if v, _, err := stmt.FetchColumn(0); err != nil || v != "another title" {
			t.Errorf("FetchColumn = %#v, %v; want another title", v, err)
		}
		var invalid *database.InvalidTextError
		if err := stmt.Execute(ctx, "a\x00b"); !errors.As(err, &invalid) {
			t.Errorf("Execute with NUL = %v, want InvalidTextError", err)
		}

		err = c.Transactional(ctx, func(ctx context.Context) error {
			if _, err := c.Execute(ctx, "UPDATE things SET title = ? WHERE id = ?", "changed", 2); err != nil {
				return err
			}
			if err := stmt.Execute(ctx, 2); err != nil {
				return err
			}
			v, _, err := stmt.FetchColumn(0)
			if err != nil {
				return err
			}
			if v != "changed" {
				t.Errorf("inside the transaction title = %#v, want changed", v)
			}
			return stmt.Close()
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// A SelectQuery's statement run again keeps converting its rows through
// the query's types and decorators.
func TestStatementExecuteKeepsTypes(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.OpenThings(t, dsn)
		ctx := context.Background()
		stmt, err := c.SelectQuery().Select("id").From("things").OrderBy("id").
			SetSelectTypeMap(database.NewTypeMap(map[string]string{"id": "integer"})).Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		first, err := stmt.FetchAllNum()
		if err != nil {
			t.Fatal(err)
		}
		if err := stmt.Execute(ctx); err != nil {
			t.Fatal(err)
		}
		again, err := stmt.FetchAllNum()
		if err != nil {
			t.Fatal(err)
		}
		want := [][]any{{int64(1)}, {int64(2)}}
		if !reflect.DeepEqual(first, want) || !reflect.DeepEqual(again, want) {
			t.Errorf("rows = %#v then %#v, want %#v", first, again, want)
		}
	})
}

// Ports: Database/DriverTest::testQueryExceptionStatementExecute
// A statement the server refuses is a QueryError carrying the SQL, so the
// error says which statement failed.
func TestQueryErrorFromStatement(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		_, err := c.Query(context.Background(), "SELECT * FROM :foo", "bar")
		var qe *database.QueryError
		if !errors.As(err, &qe) {
			t.Fatalf("Query = %v, want a QueryError", err)
		}
		if qe.Query.Query != "SELECT * FROM :foo" {
			t.Errorf("QueryError query = %q", qe.Query.Query)
		}
	})
}
