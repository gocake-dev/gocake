package dbtest

import (
	"testing"

	"github.com/gocake-dev/gocake/database"
)

func NewTuple(t *testing.T, fields, values any, types []string, operator string) *database.TupleComparison {
	t.Helper()
	e, err := database.NewTupleComparison(fields, values, types, operator)
	if err != nil {
		t.Fatalf("NewTupleComparison: %v", err)
	}
	return e
}
