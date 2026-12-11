package querytest

import (
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

// A condition key ending in IS [NOT] DISTINCT FROM is a null-safe
// comparison: portable SQL on PostgreSQL and SQLite, and the <=> operator
// once a MySQL connection compiles the query, because MySQL and MariaDB
// lack the standard form. Getting this wrong makes a "value changed"
// filter silently skip rows holding NULL. A compiled query quotes its
// names (gocake always quotes), hence the backticks on MySQL.
//
// Ports: Database/NullSafeComparisonTest::testNullSafeComparisonSql
func TestNullSafeComparisonSql(t *testing.T) {
	cases := []struct {
		driver                string
		distinct, notDistinct string
	}{
		{"Postgres", "col IS DISTINCT FROM :c0", "col IS NOT DISTINCT FROM :c0"},
		{"Sqlite", "col IS DISTINCT FROM :c0", "col IS NOT DISTINCT FROM :c0"},
		{"Mysql", "NOT (`col` <=> :c0)", "`col` <=> :c0"},
	}
	for _, c := range cases {
		for key, want := range map[string]string{"col IS DISTINCT FROM": c.distinct, "col IS NOT DISTINCT FROM": c.notDistinct} {
			expr := database.NewQueryExpression(map[string]any{key: "val"}, nil, "")
			if c.driver != "Mysql" {
				if got, _ := dbtest.SQLOf(t, expr); got != want {
					t.Errorf("%s %s: %q, want %q", c.driver, key, got, want)
				}
				continue
			}
			conn, err := database.NewConnection(map[string]any{"driver": c.driver, "name": "test", "database": "test"})
			if err != nil {
				t.Fatal(err)
			}
			var b database.ValueBinder
			sql, err := conn.SelectQuery().Select("id").From("t").Where(expr).SQL(&b)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(sql, want) {
				t.Errorf("%s %s: %q does not contain %q", c.driver, key, sql, want)
			}
		}
	}
}
