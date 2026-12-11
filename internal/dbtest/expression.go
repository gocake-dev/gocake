package dbtest

import (
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// SQLOf compiles e with a new binder and fails the test on an error.
func SQLOf(t *testing.T, e database.Expression) (string, *database.ValueBinder) {
	t.Helper()
	var b database.ValueBinder
	sql, err := e.SQL(&b)
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	return sql, &b
}
