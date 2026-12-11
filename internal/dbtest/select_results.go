package dbtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// All runs q.All and fails the test on an error.
func All(t *testing.T, q *database.SelectQuery) []map[string]any {
	t.Helper()
	rows, err := q.All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// ProfilesFixture creates CakePHP's profiles fixture with its rows.
func ProfilesFixture(t *testing.T, c *database.Connection) {
	t.Helper()
	for _, stmt := range []string{
		"CREATE TABLE profiles (id INTEGER PRIMARY KEY, user_id INTEGER NOT NULL, first_name VARCHAR(255), last_name VARCHAR(255), is_active BOOLEAN NOT NULL)",
		"INSERT INTO profiles (id, user_id, first_name, last_name, is_active) VALUES " +
			"(1, 1, 'mariano', 'iglesias', FALSE), (2, 2, 'nate', 'abele', FALSE), " +
			"(3, 3, 'larry', 'masters', TRUE), (4, 4, 'garrett', 'woodworth', FALSE)",
	} {
		if _, err := c.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
}
