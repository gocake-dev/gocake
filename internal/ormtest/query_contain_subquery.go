package ormtest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

// SeedCategories makes CakePHP's categories fixture and returns the
// connection name.
func SeedCategories(t *testing.T, kind, dsn string) string {
	t.Helper()
	jt := SeedJoins(t, kind, dsn)
	c, _ := datasource.Get(jt.Name)
	pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
	for _, stmt := range []string{
		"CREATE TABLE categories (id " + pk + ", parent_id INTEGER NOT NULL, name VARCHAR(255))",
		"INSERT INTO categories (parent_id, name) VALUES (0, 'Category 1'), (1, 'Category 1.1'), (1, 'Category 1.2'), " +
			"(0, 'Category 2'), (0, 'Category 3'), (5, 'Category 3.1'), (2, 'Category 1.1.1'), (2, 'Category 1.1.2')",
	} {
		if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return jt.Name
}
