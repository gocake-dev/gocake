package dbtest

import (
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// UnquotedSQL compiles q with named placeholders and removes the
// identifier quotes of every dialect, as CakePHP's assertEqualsSql does,
// so one expected string holds on the three databases.
func UnquotedSQL(t *testing.T, q *database.SelectQuery) string {
	t.Helper()
	sql, err := q.SQL(&database.ValueBinder{})
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	return strings.NewReplacer(`"`, "", "`", "").Replace(sql)
}
