package dbtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// QueryInt runs query and returns its single value.
func QueryInt(t *testing.T, ctx context.Context, c *database.Connection, query string) int64 {
	t.Helper()
	rows, err := c.Query(ctx, query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var v int64
	if !rows.Next() {
		t.Fatalf("%s returned no row: %v", query, rows.Err())
	}
	if err := rows.Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}
