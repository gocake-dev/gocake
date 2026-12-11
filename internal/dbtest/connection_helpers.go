package dbtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// OpenThings connects to a fresh database holding ConnectionTest's things
// fixture: (1, "a title", "a body") and (2, "another title", "another
// body"), replacing the table if an earlier call made it.
func OpenThings(t *testing.T, dsn string) *database.Connection {
	t.Helper()
	c := Open(t, dsn)
	ctx := context.Background()
	for _, stmt := range []string{
		"DROP TABLE IF EXISTS things",
		"CREATE TABLE things (id INTEGER NOT NULL PRIMARY KEY, title VARCHAR(20), body VARCHAR(50))",
		"INSERT INTO things (id, title, body) VALUES (1, 'a title', 'a body'), (2, 'another title', 'another body')",
	} {
		if _, err := c.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// RawRows runs query on c and returns every row's columns as text ("NULL"
// for NULL).
func RawRows(t *testing.T, c *database.Connection, query string, args ...any) [][]string {
	t.Helper()
	rows, err := c.Query(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	cols := rows.Columns()
	var out [][]string
	for rows.Next() {
		cells := make([]*string, len(cols))
		dest := make([]any, len(cols))
		for i := range cells {
			dest[i] = &cells[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		row := make([]string, len(cols))
		for i, cell := range cells {
			row[i] = "NULL"
			if cell != nil {
				row[i] = *cell
			}
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}
