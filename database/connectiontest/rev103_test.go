package connectiontest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// constraintTables makes parents and children, children.parent_id a
// foreign key to parents (deferrable on PostgreSQL, where only such keys
// can be deferred). On SQLite, which enforces keys only when asked, the
// session ctx pins is asked.
func constraintTables(t *testing.T, ctx context.Context, c *database.Connection, kind string) {
	t.Helper()
	deferrable := ""
	if kind != "mysql" {
		deferrable = " DEFERRABLE INITIALLY IMMEDIATE"
	}
	for _, stmt := range []string{
		"CREATE TABLE parents (id INTEGER PRIMARY KEY)",
		"CREATE TABLE children (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL, " +
			"FOREIGN KEY (parent_id) REFERENCES parents (id)" + deferrable + ")",
	} {
		if _, err := c.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if kind == "sqlite" {
		if _, err := c.Execute(ctx, "PRAGMA foreign_keys = ON"); err != nil {
			t.Fatal(err)
		}
	}
}

func countTable(t *testing.T, ctx context.Context, c *database.Connection, table string) int {
	t.Helper()
	rows, err := c.Query(ctx, "SELECT COUNT(*) FROM "+c.QuoteIdentifier(table))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var n int
	if !rows.Next() {
		t.Fatalf("no count: %v", rows.Err())
	}
	if err := rows.Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// DisableConstraints lets a child row be written before the parent it
// references, as fixtures with circular foreign keys need, and switches
// the checks on again afterwards: the same insert outside it is refused.
// The driver statements are CakePHP's.
func TestDisableConstraints(t *testing.T) {
	want := map[string][2]string{
		"sqlite":   {"PRAGMA foreign_keys = OFF", "PRAGMA foreign_keys = ON"},
		"mysql":    {"SET foreign_key_checks = 0", "SET foreign_key_checks = 1"},
		"postgres": {"SET CONSTRAINTS ALL DEFERRED", "SET CONSTRAINTS ALL IMMEDIATE"},
	}
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		d := c.Driver()
		if got := [2]string{d.DisableForeignKeySQL(), d.EnableForeignKeySQL()}; got != want[kind] {
			t.Errorf("driver SQL = %q, want %q", got, want[kind])
		}
		err := c.Session(context.Background(), func(ctx context.Context) error {
			constraintTables(t, ctx, c, kind)
			if _, err := c.Execute(ctx, "INSERT INTO children (id, parent_id) VALUES (1, 1)"); err == nil {
				t.Fatal("a child without its parent was written with the checks on")
			}
			err := c.DisableConstraints(ctx, func(ctx context.Context) error {
				if _, err := c.Execute(ctx, "INSERT INTO children (id, parent_id) VALUES (1, 1)"); err != nil {
					return err
				}
				_, err := c.Execute(ctx, "INSERT INTO parents (id) VALUES (1)")
				return err
			})
			if err != nil {
				t.Fatalf("DisableConstraints: %v", err)
			}
			if n := countTable(t, ctx, c, "children"); n != 1 {
				t.Errorf("children = %d, want 1", n)
			}
			if _, err := c.Execute(ctx, "INSERT INTO children (id, parent_id) VALUES (2, 2)"); err == nil {
				t.Error("the checks were not switched on again")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// A row still lacking its parent when the checks come back: PostgreSQL
// checks what was deferred, so the call fails and its transaction is
// rolled back; MySQL and SQLite do not look back, so the row stays, as it
// does in CakePHP.
func TestDisableConstraintsLeavesAnOrphan(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		err := c.Session(context.Background(), func(ctx context.Context) error {
			constraintTables(t, ctx, c, kind)
			err := c.DisableConstraints(ctx, func(ctx context.Context) error {
				_, err := c.Execute(ctx, "INSERT INTO children (id, parent_id) VALUES (1, 9)")
				return err
			})
			want := 1
			if kind == "postgres" {
				want = 0
				if err == nil {
					t.Error("PostgreSQL accepted an orphan when the checks came back")
				}
			} else if err != nil {
				t.Errorf("DisableConstraints: %v", err)
			}
			if n := countTable(t, ctx, c, "children"); n != want {
				t.Errorf("children = %d, want %d", n, want)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
