package migrations_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

// sqliteAdapter returns a connected SQLite adapter on a fresh database.
func sqliteAdapter(t *testing.T) *migrations.SqliteAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewSqliteAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

// Ports: Migrations/Db/Table/TableTest::testAddColumnWithAnInvalidColumnType
//
// A column type the database cannot store must stop the migration before
// any SQL runs, with a message that names the type.
func TestTableAddColumnWithAnInvalidColumnType(t *testing.T) {
	table := migrations.NewTable("ntable", nil, sqliteAdapter(t))
	table.AddColumnObject(migrations.NewColumn().SetName("email").SetType("badtype"))
	err := table.Err()
	if !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("err = %v, want ErrInvalidArgument", err)
	}
	if !strings.HasPrefix(strings.TrimPrefix(err.Error(), migrations.ErrInvalidArgument.Error()+": "), "an invalid column type ") {
		t.Fatalf("err = %q", err)
	}
	if err := table.Create(context.Background()); !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("Create after an invalid column = %v, want the same error", err)
	}
}

// Ports: Migrations/Db/Table/TableTest::testAddColumnWithColumnObject, Migrations/Db/Table/TableTest::testAddIndexWithIndexObject, Migrations/Db/Table/TableTest::testPendingAfterAddingColumn
//
// Columns and indexes built by hand are kept as they are until the table is
// saved, so every option set on them reaches the adapter.
func TestTableAddObjects(t *testing.T) {
	table := migrations.NewTable("ntable", nil, sqliteAdapter(t))
	if table.HasPendingActions() {
		t.Fatal("a new table has pending actions")
	}
	column := migrations.NewColumn().SetName("email").SetType(migrations.TypeInteger)
	index := migrations.NewIndex().SetType(migrations.IndexPlain).SetColumns("email")
	table.AddColumnObject(column).AddIndexObject(index)
	if table.Err() != nil {
		t.Fatal(table.Err())
	}
	if got := table.Columns(); len(got) != 1 || got[0] != column {
		t.Fatalf("Columns() = %v", got)
	}
	if got := table.Indexes(); len(got) != 1 || got[0] != index {
		t.Fatalf("Indexes() = %v", got)
	}
	if !table.HasPendingActions() {
		t.Fatal("no pending actions after adding a column")
	}
}

// Ports: Migrations/Db/Table/TableTest::testAddColumnWithNoAdapterSpecified
//
// Without an adapter the column type cannot be checked, so adding one is an
// error rather than a table that fails later.
func TestTableAddColumnWithNoAdapter(t *testing.T) {
	table := migrations.NewTable("ntable", nil, nil)
	table.AddColumn("realname", migrations.TypeString, nil)
	if !errors.Is(table.Err(), migrations.ErrNoAdapter) {
		t.Fatalf("err = %v, want ErrNoAdapter", table.Err())
	}
}

// Ports: Migrations/Db/Table/TableTest::testAddComment
//
// Table options are kept for the adapter, which writes the comment.
func TestTableOptionsKept(t *testing.T) {
	table := migrations.NewTable("ntable", migrations.Options{"comment": "test comment"}, sqliteAdapter(t))
	if got := table.Def().Options()["comment"]; got != "test comment" {
		t.Fatalf("comment = %v", got)
	}
}

// Ports: Migrations/Db/Table/TableTest::testAddTimestamps, Migrations/Db/Table/TableTest::testAddTimestampsWithTimezone
//
// The created and updated columns are what the ORM's timestamp behaviour
// fills in; their names, defaults and nullability decide whether an insert
// without them works.
func TestTableAddTimestamps(t *testing.T) {
	adapter := sqliteAdapter(t)
	for _, tc := range []struct{ created, updated, wantCreated, wantUpdated string }{
		{"", "", "created", "updated"},
		{"created_at", "updated_at", "created_at", "updated_at"},
		{"created", "updated", "created", "updated"},
		{"", "amendment_date", "created", "amendment_date"},
		{"insertion_date", "", "insertion_date", "updated"},
	} {
		for _, tz := range []bool{false, true} {
			table := migrations.NewTable("ntable", nil, adapter)
			if tz {
				table.AddTimestampsWithTimezone(tc.created, tc.updated)
			} else {
				table.AddTimestamps(tc.created, tc.updated)
			}
			cols := table.Columns()
			if table.Err() != nil || len(cols) != 2 {
				t.Fatalf("%+v: columns %v, err %v", tc, cols, table.Err())
			}
			c, u := cols[0], cols[1]
			if c.Name() != tc.wantCreated || c.Type() != migrations.TypeTimestamp || c.Default() != "CURRENT_TIMESTAMP" ||
				c.IsTimezone() != tz || c.Update() != "" || c.IsNull() {
				t.Fatalf("%+v tz=%v: created column %+v", tc, tz, c)
			}
			if u.Name() != tc.wantUpdated || u.Type() != migrations.TypeTimestamp || u.IsTimezone() != tz ||
				u.Update() != "CURRENT_TIMESTAMP" || !u.IsNull() || u.Default() != nil {
				t.Fatalf("%+v tz=%v: updated column %+v", tc, tz, u)
			}
		}
	}
}

// Ports: Migrations/Db/Table/TableTest::testAddTimestampsNoUpdated, Migrations/Db/Table/TableTest::testAddTimestampsNoCreated, Migrations/Db/Table/TableTest::testAddTimestampsThrowsOnBothFalse
//
// Either timestamp column can be left out, but not both: that call would
// add nothing and is a mistake.
func TestTableAddTimestampsLeavingOneOut(t *testing.T) {
	adapter := sqliteAdapter(t)

	table := migrations.NewTable("ntable", nil, adapter).AddTimestamps("", migrations.NoTimestamp)
	if cols := table.Columns(); len(cols) != 1 || cols[0].Name() != "created" || cols[0].Default() != "CURRENT_TIMESTAMP" ||
		cols[0].IsTimezone() || cols[0].Update() != "" {
		t.Fatalf("no updated: %v", cols)
	}

	table = migrations.NewTable("ntable", nil, adapter).AddTimestamps(migrations.NoTimestamp, "")
	if cols := table.Columns(); len(cols) != 1 || cols[0].Name() != "updated" || cols[0].Update() != "CURRENT_TIMESTAMP" ||
		!cols[0].IsNull() || cols[0].Default() != nil {
		t.Fatalf("no created: %v", cols)
	}

	table = migrations.NewTable("ntable", nil, adapter).AddTimestamps(migrations.NoTimestamp, migrations.NoTimestamp)
	if err := table.Err(); err == nil || !strings.Contains(err.Error(), "cannot set both created_at and updated_at columns to false") {
		t.Fatalf("both left out: err = %v", err)
	}
}

// A created timestamp defaults to the time of the insert, not to the text
// "CURRENT_TIMESTAMP" (gocake writes the default unquoted on SQLite; see
// specs/migrations.md).
func TestTableTimestampDefaultIsTheCurrentTime(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	if err := migrations.NewTable("things", nil, a).AddColumn("title", migrations.TypeString, nil).
		AddTimestamps("", "").Create(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Connection().Execute(ctx, `INSERT INTO "things" ("title") VALUES (?)`, "x"); err != nil {
		t.Fatal(err)
	}
	rows, err := a.Connection().Query(ctx, `SELECT "created" FROM "things"`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var created string
	if !rows.Next() {
		t.Fatal("no row")
	}
	if err := rows.Scan(&created); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(created, "20") {
		t.Fatalf("created = %q, want the current time", created)
	}
}

// Ports: Migrations/Db/Table/TableTest::testRemoveIndex
//
// Removing an index by its columns queues a drop of exactly that index, so
// a migration can undo an index without knowing its generated name.
func TestTableRemoveIndex(t *testing.T) {
	for _, columns := range [][]string{{"indexA"}, {"indexB", "indexC"}, {"indexD"}} {
		table := migrations.NewTable("table", nil, sqliteAdapter(t)).RemoveIndex(columns...)
		actions := table.Actions()
		if len(actions) != 1 || actions[0].Kind != migrations.ActionDropIndex {
			t.Fatalf("RemoveIndex(%q) queued %v, want one drop index", columns, actions)
		}
		if got := actions[0].Index.Columns(); !slices.Equal(got, columns) {
			t.Errorf("RemoveIndex(%q) drops an index on %q", columns, got)
		}
		if name := actions[0].Index.Name(); name != "" {
			t.Errorf("RemoveIndex(%q) names the index %q", columns, name)
		}
	}
}
