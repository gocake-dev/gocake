package ormtest

import (
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

// SeedTalesTable returns a second table on the tales of like, with a
// manager of its own.
func SeedTalesTable(t *testing.T, like *orm.Table[Tale]) *orm.Table[Tale] {
	t.Helper()
	conn, err := like.Connection()
	if err != nil {
		t.Fatal(err)
	}
	return orm.NewTable[Tale](orm.TableConfig{Alias: "Tales", Connection: conn.ConfigName()})
}
