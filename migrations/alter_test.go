package migrations_test

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// Index changes on an existing SQLite table: indexes get names of their
// own per table, and are dropped by columns or by name.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAddIndex, Migrations/Db/Adapter/SqliteAdapterTest::testAddIndexTwoTablesSameIndex, Migrations/Db/Adapter/SqliteAdapterTest::testDropIndex, Migrations/Db/Adapter/SqliteAdapterTest::testDropIndexByName
func TestSqliteAdapterIndexChanges(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	for _, name := range []string{"table1", "table2"} {
		tb := migrations.NewTable(name, nil, a).AddColumn("email", migrations.TypeString, nil)
		mustSave(t, tb)
		ok, err := tb.HasIndex(ctx, "email")
		mustHave(t, false, ok, err, "HasIndex before")
	}
	for _, name := range []string{"table1", "table2"} {
		mustSave(t, migrations.NewTable(name, nil, a).AddIndex([]string{"email"}, nil))
	}
	for _, name := range []string{"table1", "table2"} {
		ok, err := a.HasIndex(ctx, name, "email")
		mustHave(t, true, ok, err, "HasIndex after on "+name)
	}

	for i, tc := range []struct {
		columns []string
		options migrations.Options
	}{
		{[]string{"email"}, nil},
		{[]string{"fname", "lname"}, nil},
		{[]string{"email"}, migrations.Options{"name": "someindexname"}},
		{[]string{"fname", "lname"}, migrations.Options{"name": "multiname"}},
	} {
		tb := migrations.NewTable("drop"+string(rune('a'+i)), nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeString, nil)
		}
		mustSave(t, tb.AddIndex(tc.columns, tc.options))
		ok, err := tb.HasIndex(ctx, tc.columns...)
		mustHave(t, true, ok, err, "HasIndex before drop")
		mustSave(t, tb.RemoveIndex(tc.columns...))
		ok, err = tb.HasIndex(ctx, tc.columns...)
		mustHave(t, false, ok, err, "HasIndex after drop")
	}
	for _, tc := range []struct {
		table, name string
		columns     []string
	}{{"byname1", "myemailindex", []string{"email"}}, {"byname2", "twocolumnindex", []string{"fname", "lname"}}} {
		tb := migrations.NewTable(tc.table, nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeString, nil)
		}
		mustSave(t, tb.AddIndex(tc.columns, migrations.Options{"name": tc.name}))
		mustSave(t, tb.RemoveIndexByName(tc.name))
		ok, err := tb.HasIndex(ctx, tc.columns...)
		mustHave(t, false, ok, err, "HasIndex after drop by name")
	}
}

// The plan runs a table's column updates before its index changes and its
// column removals last, and runs the change of a column renamed in the same
// save after the rename, so one Save can add, index and drop columns.
func TestTableSaveOrdersChangesAsThePlan(t *testing.T) {
	ctx := context.Background()
	for _, a := range []migrations.Adapter{sqliteAdapter(t), mysqlAdapter(t), postgresAdapter(t)} {
		mustSave(t, migrations.NewTable("t", nil, a).AddColumn("old", migrations.TypeString, nil).AddColumn("gone", migrations.TypeString, nil))
		mustSave(t, migrations.NewTable("t", nil, a).
			RemoveColumn("gone").
			AddIndex([]string{"email"}, nil).
			ChangeColumn("renamed", migrations.TypeText, nil).
			RenameColumn("old", "renamed").
			AddColumn("email", migrations.TypeString, nil))
		for column, want := range map[string]bool{"gone": false, "old": false, "renamed": true, "email": true} {
			ok, err := a.HasColumn(ctx, "t", column)
			mustHave(t, want, ok, err, "HasColumn "+column)
		}
		ok, err := a.HasIndex(ctx, "t", "email")
		mustHave(t, true, ok, err, "HasIndex email")
	}
}

// A Change migration that adds a column and an index or renames a column is
// reverted by removing, dropping and renaming back, newest first.
//
// Ports: Migrations/Db/Adapter/RecordingAdapterTest::testRecordingAdapterCanInvertAddColumn, Migrations/Db/Adapter/RecordingAdapterTest::testRecordingAdapterCanInvertAddIndex, Migrations/Db/Adapter/RecordingAdapterTest::testRecordingAdapterCanInvertRenameColumn
func TestRecordingAdapterInvertsColumnAndIndexChanges(t *testing.T) {
	ctx := context.Background()
	for _, real := range []migrations.Adapter{sqliteAdapter(t), mysqlAdapter(t), postgresAdapter(t)} {
		mustSave(t, migrations.NewTable("atable", nil, real).AddColumn("column1", migrations.TypeString, nil))
		recorder := migrations.NewRecordingAdapter(real)
		change := func(a migrations.Adapter) {
			mustSave(t, migrations.NewTable("atable", nil, a).
				AddColumn("column2", migrations.TypeString, nil).
				RenameColumn("column1", "column3").
				AddIndex([]string{"column2"}, nil))
		}
		change(recorder)
		if ok, _ := real.HasColumn(ctx, "atable", "column2"); ok {
			t.Fatal("a recorder must not change the table")
		}
		inverted, err := recorder.InvertedCommands()
		if err != nil {
			t.Fatal(err)
		}
		kinds := []string{}
		for _, c := range inverted {
			kinds = append(kinds, c.Kind)
		}
		// The plan records the column updates first, then the index.
		want := []string{migrations.ActionDropIndex, migrations.ActionRenameColumn, migrations.ActionRemoveColumn}
		if len(kinds) != 3 || kinds[0] != want[0] || kinds[1] != want[1] || kinds[2] != want[2] {
			t.Fatalf("inverted kinds = %v, want %v", kinds, want)
		}
		if r := inverted[1]; r.Column.Name() != "column3" || r.NewName != "column1" {
			t.Fatalf("inverted rename = %s -> %s", r.Column.Name(), r.NewName)
		}

		change(real)
		if err := recorder.ExecuteInvertedCommands(ctx); err != nil {
			t.Fatal(err)
		}
		for column, want := range map[string]bool{"column1": true, "column2": false, "column3": false} {
			ok, err := real.HasColumn(ctx, "atable", column)
			mustHave(t, want, ok, err, "HasColumn "+column)
		}
	}
}
