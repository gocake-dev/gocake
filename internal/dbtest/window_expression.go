package dbtest

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// CheckSQL compiles e and compares its SQL.
func CheckSQL(t *testing.T, e database.Expression, want string) {
	t.Helper()
	if got, _ := SQLOf(t, e); got != want {
		t.Errorf("SQL = %q, want %q", got, want)
	}
}

// CheckInvalid expects e to fail with ErrInvalidExpression.
func CheckInvalid(t *testing.T, what string, e database.Expression) {
	t.Helper()
	if _, err := e.SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
		t.Errorf("%s: err = %v, want ErrInvalidExpression", what, err)
	}
}

func VisitAll(e database.Expression) []database.Expression {
	var visited []database.Expression
	e.Traverse(func(x database.Expression) { visited = append(visited, x) })
	return visited
}

func MustSQL(t *testing.T, e database.Expression) string {
	t.Helper()
	sql, _ := SQLOf(t, e)
	return sql
}
