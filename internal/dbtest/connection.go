package dbtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// QueryFailure returns the error of a query a test expects to fail; rows
// it returned anyway are closed, and their error, if any, is returned.
func QueryFailure(rows *database.Statement, err error) error {
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	return rows.Err()
}

// StatementFailure is queryFailure for a SelectQuery's Execute: the rows
// of a statement returned anyway are read, and the error of reading them
// is returned.
func StatementFailure(stmt *database.Statement, err error) error {
	if err != nil {
		return err
	}
	_, err = stmt.FetchAllNum()
	return err
}

// Open connects to a fresh database of each kind.
func Open(t *testing.T, dsn string) *database.Connection {
	t.Helper()
	c, err := database.Open("test", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return c
}

// CountRows returns the number of rows of table t1.
func CountRows(t *testing.T, ctx context.Context, c *database.Connection) int {
	t.Helper()
	rows, err := c.Query(ctx, "SELECT COUNT(*) FROM t1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var n int
	if !rows.Next() {
		t.Fatal("no row")
	}
	if err := rows.Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}
