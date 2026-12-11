package entities

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestFirstEntries finds each author's first entry through a common
// table expression and retracts one author's entries, on every database.
func TestFirstEntries(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_firsts_" + kind
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig(name, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		for _, stmt := range []string{
			"CREATE TABLE entries (id INTEGER PRIMARY KEY, author VARCHAR(20), body VARCHAR(50))",
			"INSERT INTO entries VALUES (1, 'ana', 'Great set'), (2, 'bo', 'Too loud'), (3, 'ana', 'Back next year'), (4, 'bo', 'Food was fine')",
		} {
			if _, err := c.(*database.Connection).Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		entries := NewEntriesTable(name)
		firsts, err := FirstEntries(ctx, entries)
		if err != nil {
			t.Fatal(err)
		}
		if len(firsts) != 2 || firsts[0].ID != 1 || firsts[0].Body != "Great set" || firsts[1].ID != 2 || firsts[1].Author != "bo" {
			t.Errorf("first entries %+v; want 1 by ana and 2 by bo", firsts)
		}
		n, err := Retract(ctx, entries, "bo")
		if err != nil || n != 2 {
			t.Fatalf("Retract = %d, %v; want 2", n, err)
		}
		left, err := entries.Find().Where(map[string]any{"body": "(retracted)"}).Count(ctx)
		if err != nil || left != 2 {
			t.Errorf("%d retracted entries (%v), want 2", left, err)
		}
	})
}
