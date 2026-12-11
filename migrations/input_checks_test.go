package migrations_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// A negative or zero count given to RollbackByCount by a program (the
// command already refuses it) must be an error, not an index past the
// version log: a panic in a deploy script leaves no message to act on.
func TestRollbackByCountRefusesACountBelowOne(t *testing.T) {
	ctx := context.Background()
	manager, _ := managerOver(t, sourceOf(2))
	if err := manager.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, count := range []int{-1, 0} {
		err := manager.RollbackByCount(ctx, count, false, false)
		if !errors.Is(err, migrations.ErrInvalidArgument) {
			t.Errorf("RollbackByCount(%d) = %v, want ErrInvalidArgument", count, err)
		}
	}
}

// Adding a column to a table that does not exist on SQLite must fail and
// name the table; a migration that reports success while changing nothing
// leaves the schema behind the migration log.
func TestSqliteAddColumnToAMissingTable(t *testing.T) {
	table := migrations.NewTable("ghosts", nil, sqliteAdapter(t))
	table.AddColumn("name", migrations.TypeString, nil)
	err := table.Update(context.Background())
	if !errors.Is(err, migrations.ErrInvalidArgument) ||
		!strings.Contains(err.Error(), `table "ghosts" does not exist`) {
		t.Fatalf("Update() = %v, want ErrInvalidArgument naming the table", err)
	}
}

// Index directions, character sets, collations and identity modes are
// written into DDL as words, so a value that is not one is refused before
// any SQL is built: a typo or a value from outside cannot change the
// statement.
func TestColumnAndIndexWordsAreValidated(t *testing.T) {
	bad := []struct {
		name string
		add  func(*migrations.Table)
	}{
		{"order option", func(tb *migrations.Table) {
			tb.AddIndex([]string{"a"}, migrations.Options{"order": map[string]string{"a": "DESC; DROP TABLE x"}})
		}},
		{"SetOrder", func(tb *migrations.Table) {
			tb.AddIndexObject(migrations.NewIndex().SetColumns("a").SetOrder(map[string]string{"a": "ASC NULLS"}))
		}},
		{"encoding option", func(tb *migrations.Table) {
			tb.AddColumn("b", migrations.TypeString, migrations.Options{"encoding": "utf8 COLLATE x"})
		}},
		{"collation option", func(tb *migrations.Table) {
			tb.AddColumn("b", migrations.TypeString, migrations.Options{"collation": "x NOT NULL"})
		}},
		{"SetCollation", func(tb *migrations.Table) {
			tb.AddColumnObject(migrations.NewColumn().SetName("b").SetType(migrations.TypeString).SetCollation("a'b"))
		}},
		{"generated option", func(tb *migrations.Table) {
			tb.AddColumn("b", migrations.TypeInteger, migrations.Options{"identity": true, "generated": "NEVER"})
		}},
		{"ChangeColumnObject", func(tb *migrations.Table) {
			tb.ChangeColumnObject("b", migrations.NewColumn().SetType(migrations.TypeString).SetEncoding("utf8mb4,x"))
		}},
	}
	adapter := sqliteAdapter(t)
	for _, c := range bad {
		table := migrations.NewTable("t", nil, adapter)
		c.add(table)
		if err := table.Err(); !errors.Is(err, migrations.ErrInvalidArgument) {
			t.Errorf("%s: Err() = %v, want ErrInvalidArgument", c.name, err)
		}
	}

	good := migrations.NewTable("t", nil, adapter)
	good.AddColumn("b", migrations.TypeString, migrations.Options{"encoding": "utf8mb4", "collation": "en_US.utf8"})
	good.AddColumn("c", migrations.TypeString, migrations.Options{"collation": "und-x-icu"})
	good.AddColumn("d", migrations.TypeInteger, migrations.Options{"identity": true, "generated": "ALWAYS"})
	good.AddColumn("e", migrations.TypeInteger, migrations.Options{"identity": true, "generated": nil})
	good.AddIndex([]string{"b", "c"}, migrations.Options{"order": map[string]string{"b": "desc", "c": "ASC"}})
	good.AddIndex([]string{"b", "d"}, migrations.Options{"order": map[string]string{"b": "ASC NULLS FIRST", "d": "nulls last"}})
	if err := good.Err(); err != nil {
		t.Fatalf("valid words refused: %v", err)
	}
}
