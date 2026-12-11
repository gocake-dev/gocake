package migrations_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/migrations"
)

// fkAdapter returns memAdapter with foreign keys enforced.
func fkAdapter(t *testing.T) *migrations.SqliteAdapter {
	t.Helper()
	a := memAdapter(t)
	mustExec(t, a, "PRAGMA foreign_keys = ON")
	if rows := fetchRows(t, a, "PRAGMA foreign_keys"); rows[0]["foreign_keys"].String != "1" {
		t.Fatalf("foreign_keys = %q", rows[0]["foreign_keys"].String)
	}
	return a
}

// memAdapter returns an adapter on a private in-memory database, whose
// pool holds one connection, so per-connection state (pragmas, temporary
// tables) is seen by every statement.
func memAdapter(t *testing.T) *migrations.SqliteAdapter {
	t.Helper()
	conn, err := database.Open("test", "sqlite:///:memory:")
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

// Changing a column of a parent table copies it and drops the original.
// With foreign keys enforced, dropping a parent deletes its rows first and
// ON DELETE CASCADE would empty every child table: an alter must keep the
// children's rows and their keys pointing at the parent.
func TestSqliteAlterKeepsCascadingChildRows(t *testing.T) {
	for name, alter := range map[string]func(tb *migrations.Table){
		"add": func(tb *migrations.Table) {
			tb.AddColumn("email", migrations.TypeString, migrations.Options{"null": true})
		},
		"change": func(tb *migrations.Table) { tb.ChangeColumn("name", migrations.TypeText, nil) },
		"rename": func(tb *migrations.Table) { tb.RenameColumn("name", "title") },
		"remove": func(tb *migrations.Table) { tb.RemoveColumn("name") },
	} {
		t.Run(name, func(t *testing.T) {
			a := fkAdapter(t)
			mustExec(t, a, "CREATE TABLE parent (id INTEGER PRIMARY KEY, name VARCHAR(20))")
			mustExec(t, a, "CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parent (id) ON DELETE CASCADE)")
			mustExec(t, a, "INSERT INTO parent (id, name) VALUES (1, 'one')")
			mustExec(t, a, "INSERT INTO child (id, parent_id) VALUES (1, 1)")
			tb := migrations.NewTable("parent", nil, a)
			alter(tb)
			mustUpdate(t, tb)
			if n := len(fetchRows(t, a, "SELECT id FROM child")); n != 1 {
				t.Fatalf("child rows = %d, want 1", n)
			}
			if n := len(fetchRows(t, a, "SELECT id FROM parent")); n != 1 {
				t.Fatalf("parent rows = %d, want 1", n)
			}
			keys := fetchRows(t, a, "PRAGMA foreign_key_list(child)")
			if len(keys) != 1 || keys[0]["table"].String != "parent" {
				t.Fatalf("child keys = %v", keys)
			}
			if rows := fetchRows(t, a, "PRAGMA foreign_keys"); rows[0]["foreign_keys"].String != "1" {
				t.Fatal("foreign keys are no longer enforced")
			}
			// The key still cascades from the new parent table.
			mustExec(t, a, "DELETE FROM parent WHERE id = 1")
			if n := len(fetchRows(t, a, "SELECT id FROM child")); n != 0 {
				t.Fatalf("child rows after deleting the parent = %d, want 0", n)
			}
		})
	}
}

// An alter that leaves a child row without its parent fails the check
// that follows the copy, and nothing of it is kept. Here the parent's
// column loses its case-insensitive collation, so the unique index made
// again on it is case-sensitive and the child's 'abc' no longer matches
// the parent's 'ABC'.
func TestSqliteAlterReportsForeignKeyViolation(t *testing.T) {
	ctx := context.Background()
	a := fkAdapter(t)
	mustExec(t, a, "CREATE TABLE parent (id INTEGER PRIMARY KEY, code VARCHAR(10) COLLATE NOCASE NOT NULL)")
	mustExec(t, a, "CREATE UNIQUE INDEX parent_code ON parent (code)")
	mustExec(t, a, "CREATE TABLE child (id INTEGER PRIMARY KEY, parent_code VARCHAR(10) REFERENCES parent (code) ON DELETE CASCADE)")
	mustExec(t, a, "INSERT INTO parent (id, code) VALUES (1, 'ABC')")
	mustExec(t, a, "INSERT INTO child (id, parent_code) VALUES (1, 'abc')")
	tb := migrations.NewTable("parent", nil, a)
	tb.ChangeColumn("code", migrations.TypeString, migrations.Options{"limit": 10, "null": false})
	err := tb.Update(ctx)
	if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY constraint on `child` failed") {
		t.Fatalf("err = %v, want a foreign key violation on child", err)
	}
	if n := len(fetchRows(t, a, "SELECT id FROM child")); n != 1 {
		t.Fatalf("child rows = %d, want 1", n)
	}
	sql := fetchRows(t, a, "SELECT sql FROM sqlite_master WHERE name = 'parent'")[0]["sql"].String
	if !strings.Contains(sql, "NOCASE") {
		t.Fatalf("parent was altered: %s", sql)
	}
	if n := len(fetchRows(t, a, "SELECT name FROM sqlite_master WHERE name LIKE 'tmp_%'")); n != 0 {
		t.Fatal("a tmp table was left behind")
	}
	if rows := fetchRows(t, a, "PRAGMA foreign_keys"); rows[0]["foreign_keys"].String != "1" {
		t.Fatal("foreign keys are no longer enforced after the failed alter")
	}
}

// Inside a caller's transaction SQLite ignores PRAGMA foreign_keys, so
// copying a table that other tables reference would cascade into them:
// the alter is refused and the rows stay. A table nobody references is
// copied as usual.
func TestSqliteAlterInEnforcingTransaction(t *testing.T) {
	ctx := context.Background()
	a := fkAdapter(t)
	mustExec(t, a, "CREATE TABLE parent (id INTEGER PRIMARY KEY, name VARCHAR(20))")
	mustExec(t, a, "CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parent (id) ON DELETE CASCADE)")
	mustExec(t, a, "INSERT INTO parent (id, name) VALUES (1, 'one')")
	mustExec(t, a, "INSERT INTO child (id, parent_id) VALUES (1, 1)")
	err := a.Connection().Transactional(ctx, func(ctx context.Context) error {
		tb := migrations.NewTable("parent", nil, a)
		tb.AddColumn("email", migrations.TypeString, migrations.Options{"null": true})
		return tb.Update(ctx)
	})
	if !errors.Is(err, migrations.ErrForeignKeysEnforced) {
		t.Fatalf("err = %v, want ErrForeignKeysEnforced", err)
	}
	if n := len(fetchRows(t, a, "SELECT id FROM child")); n != 1 {
		t.Fatalf("child rows = %d, want 1", n)
	}
	err = a.Connection().Transactional(ctx, func(ctx context.Context) error {
		tb := migrations.NewTable("child", nil, a)
		tb.AddColumn("email", migrations.TypeString, migrations.Options{"null": true})
		return tb.Update(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := len(fetchRows(t, a, "SELECT id FROM child")); n != 1 {
		t.Fatalf("child rows = %d, want 1", n)
	}
}

// fkMigration changes a column of a referenced table and, when bad is
// set, also inserts a child row without a parent.
type fkMigration struct {
	migrations.BaseMigration
	bad bool
}

func (m *fkMigration) Up(ctx context.Context) error {
	if err := m.Table("parent", nil).AddColumn("email", migrations.TypeString, migrations.Options{"null": true}).Update(ctx); err != nil {
		return err
	}
	if m.bad {
		_, err := m.Execute(ctx, "INSERT INTO child (id, parent_id) VALUES (2, 99)")
		return err
	}
	return nil
}

func (m *fkMigration) Down(context.Context) error { return nil }

// A migration runs in a transaction; the manager starts it with foreign
// keys suspended, so the migration may copy a referenced table, and checks
// every key before commit, so a row the migration left without its
// parent still fails it.
func TestManagerSuspendsForeignKeys(t *testing.T) {
	ctx := context.Background()
	for _, bad := range []bool{false, true} {
		a := fkAdapter(t)
		mustExec(t, a, "CREATE TABLE parent (id INTEGER PRIMARY KEY, name VARCHAR(20))")
		mustExec(t, a, "CREATE TABLE child (id INTEGER PRIMARY KEY, parent_id INTEGER REFERENCES parent (id) ON DELETE CASCADE)")
		mustExec(t, a, "INSERT INTO parent (id, name) VALUES (1, 'one')")
		mustExec(t, a, "INSERT INTO child (id, parent_id) VALUES (1, 1)")
		out := consoletest.NewStubOutput()
		source := migrations.NewSource().Add(20240101000000, &fkMigration{bad: bad})
		m := migrations.NewManager(a, source, console.NewConsoleIo(out, out, consoletest.NewStubInput()))
		err := m.Migrate(ctx, migrations.MigrateOptions{})
		if bad {
			if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY constraint on `child` failed") {
				t.Fatalf("err = %v, want a foreign key violation", err)
			}
			has, herr := migrations.NewTable("parent", nil, a).HasColumn(ctx, "email")
			mustHave(t, false, has, herr, "email after the failed migration")
		} else if err != nil {
			t.Fatal(err)
		}
		if n := len(fetchRows(t, a, "SELECT id FROM child")); n != 1 {
			t.Fatalf("bad=%v: child rows = %d, want 1", bad, n)
		}
		if rows := fetchRows(t, a, "PRAGMA foreign_keys"); rows[0]["foreign_keys"].String != "1" {
			t.Fatalf("bad=%v: foreign keys are no longer enforced", bad)
		}
	}
}
