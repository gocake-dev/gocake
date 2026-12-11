package dbtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

func NewDriver(t *testing.T, name string) database.Driver {
	t.Helper()
	d, err := database.NewDriver(name, map[string]any{"database": "test", "name": "test"})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Scalar runs SELECT <e> FROM table and returns the one value as text.
func Scalar(t *testing.T, c *database.Connection, e database.Expression, table string) string {
	t.Helper()
	var b database.ValueBinder
	sql, err := e.SQL(&b)
	if err != nil {
		t.Fatal(err)
	}
	return QueryOne(t, c, &b, "SELECT "+sql+" FROM "+table)
}

func QueryOne(t *testing.T, c *database.Connection, b *database.ValueBinder, sql string) string {
	t.Helper()
	query, args, err := b.Positional(sql, c.Driver())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := c.Query(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got string
	if rows.Next() {
		if err := rows.Scan(&got); err != nil {
			t.Fatal(err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}
