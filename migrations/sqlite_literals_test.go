package migrations_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// createSQL returns the CREATE statement SQLite keeps for table.
func createSQL(t *testing.T, a migrations.Adapter, table string) string {
	t.Helper()
	rows := fetchRows(t, a, "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?", table)
	if len(rows) != 1 {
		t.Fatalf("table %s: %d CREATE statements", table, len(rows))
	}
	return rows[0]["sql"].String
}

// Dropping a SQLite primary key edits the table's CREATE statement with
// a pattern for PRIMARY KEY. A column default that says PRIMARY KEY
// before the real clause must survive: the pattern used to cut the words
// out of the default and leave the key in place.
func TestSqliteDropPrimaryKeyIgnoresStringLiterals(t *testing.T) {
	ctx := context.Background()
	a := memAdapter(t)
	mustExec(t, a, `CREATE TABLE t ("note" TEXT DEFAULT 'no PRIMARY KEY here', "id" INTEGER PRIMARY KEY)`)
	mustSave(t, migrations.NewTable("t", nil, a).ChangePrimaryKey())

	sql := createSQL(t, a, "t")
	if !strings.Contains(sql, "'no PRIMARY KEY here'") {
		t.Errorf("the default lost its text: %s", sql)
	}
	ok, err := a.HasPrimaryKey(ctx, "t", nil, "")
	mustHave(t, true, ok, err, "HasPrimaryKey(none) after dropping the key: "+sql)
}

// Removing a SQLite column cuts its definition out of the CREATE
// statement up to the next ", ". A comma and a space inside a default, or
// the column's quoted name inside another column's default, are text, not
// SQL: cutting there used to leave a broken statement or cut the wrong
// column.
func TestSqliteRemoveColumnIgnoresStringLiterals(t *testing.T) {
	ctx := context.Background()
	a := memAdapter(t)
	mustExec(t, a, `CREATE TABLE t ("id" INTEGER PRIMARY KEY, "a" TEXT DEFAULT 'x, y', "c" TEXT DEFAULT 'say "b" twice', "b" TEXT)`)
	mustExec(t, a, `INSERT INTO t ("id", "b") VALUES (1, 'kept')`)

	mustSave(t, migrations.NewTable("t", nil, a).RemoveColumn("a"))
	mustSave(t, migrations.NewTable("t", nil, a).RemoveColumn("b"))

	sql := createSQL(t, a, "t")
	if !strings.Contains(sql, `'say "b" twice'`) {
		t.Errorf("the default of c lost its text: %s", sql)
	}
	for _, gone := range []string{"a", "b"} {
		ok, err := a.HasColumn(ctx, "t", gone)
		mustHave(t, false, ok, err, "HasColumn("+gone+") after removing it: "+sql)
	}
	for _, kept := range []string{"id", "c"} {
		ok, err := a.HasColumn(ctx, "t", kept)
		mustHave(t, true, ok, err, "HasColumn("+kept+"): "+sql)
	}
	if rows := fetchRows(t, a, `SELECT "c" FROM t WHERE "id" = 1`); len(rows) != 1 {
		t.Fatalf("the row was lost: %v", rows)
	}
}

// A schema is looked up among the attached databases, whatever its case,
// and one that is not attached has no tables, without relying on the text
// of SQLite's error for the failing query.
func TestSqliteHasTableSchemaLookup(t *testing.T) {
	ctx := context.Background()
	a := memAdapter(t)
	mustExec(t, a, "ATTACH DATABASE ':memory:' AS etc")
	mustExec(t, a, "CREATE TABLE etc.things (id INTEGER)")
	for name, want := range map[string]bool{
		"etc.things": true, "ETC.Things": true, "main.things": false,
		"other.things": false, `ot"her.things`: false,
	} {
		ok, err := a.HasTable(ctx, name)
		mustHave(t, want, ok, err, "HasTable("+name+")")
	}
	ctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := a.HasTable(ctx, "other.things"); err == nil {
		t.Error("HasTable with a cancelled context: no error")
	}
}
