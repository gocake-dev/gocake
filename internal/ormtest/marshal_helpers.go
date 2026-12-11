package ormtest

import (
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

// MustNewEntity is Table.NewEntity that fails the test on an error.
func MustNewEntity[E any](t testing.TB, table *orm.Table[E], data map[string]any) *E {
	t.Helper()
	e, err := table.NewEntity(t.Context(), data)
	if err != nil {
		t.Fatalf("NewEntity: %v", err)
	}
	return e
}

// MustPatchEntity is Table.PatchEntity that fails the test on an error.
func MustPatchEntity[E any](t testing.TB, table *orm.Table[E], e *E, data map[string]any) {
	t.Helper()
	if err := table.PatchEntity(t.Context(), e, data); err != nil {
		t.Fatalf("PatchEntity: %v", err)
	}
}
