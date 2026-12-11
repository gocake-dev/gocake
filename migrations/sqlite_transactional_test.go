package migrations_test

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/migrations"
)

// A migration body that panics (and whose panic a caller recovers) must
// not leave the pooled server connection with foreign keys off: every
// later statement on it would skip enforcement silently. The adapter's
// pool holds one connection, so the PRAGMA read afterwards runs on the
// connection the panicking transaction used. When switching enforcement
// on again fails, the connection is discarded instead (database's
// TestConnectionDiscardSession covers DiscardSession).
func TestSqliteTransactionalEnforcesForeignKeysAfterPanic(t *testing.T) {
	a := fkAdapter(t)
	func() {
		defer func() {
			if r := recover(); r != "boom" {
				t.Fatalf("recovered %v, want the migration's panic", r)
			}
		}()
		_ = a.Transactional(context.Background(), func(ctx context.Context) error {
			if rows := fetchRowsCtx(ctx, t, a, "PRAGMA foreign_keys"); rows[0]["foreign_keys"].String != "0" {
				t.Errorf("foreign_keys inside the migration = %q, want 0", rows[0]["foreign_keys"].String)
			}
			panic("boom")
		})
	}()
	if rows := fetchRows(t, a, "PRAGMA foreign_keys"); rows[0]["foreign_keys"].String != "1" {
		t.Fatalf("foreign_keys after the panic = %q, want 1", rows[0]["foreign_keys"].String)
	}
}

// fkProbe records whether foreign keys were enforced while it ran.
type fkProbe struct {
	migrations.BaseMigration
	t        *testing.T
	enforced string
}

func (m *fkProbe) Up(ctx context.Context) error {
	m.enforced = fetchRowsCtx(ctx, m.t, m.Adapter(), "PRAGMA foreign_keys")[0]["foreign_keys"].String
	return nil
}

func (m *fkProbe) Down(context.Context) error { return nil }

// An adapter wrapped by embedding (as RecordingAdapter and test doubles
// do) still suspends foreign keys around a migration: Transactional is
// part of Adapter and forwarded by the embedded value, so the Manager
// does not depend on finding the concrete SqliteAdapter.
func TestSqliteForeignKeysSuspendedThroughWrappedAdapter(t *testing.T) {
	inner := fkAdapter(t)
	wrapped := struct{ migrations.Adapter }{inner}
	probe := &fkProbe{t: t}
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	m := migrations.NewManager(wrapped, migrations.NewSource().Add(20240101000000, probe), io)
	if err := m.Migrate(context.Background(), migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if probe.enforced != "0" {
		t.Fatalf("foreign_keys during the migration = %q, want 0 (suspended)", probe.enforced)
	}
	if rows := fetchRows(t, inner, "PRAGMA foreign_keys"); rows[0]["foreign_keys"].String != "1" {
		t.Fatalf("foreign_keys after the migration = %q, want 1", rows[0]["foreign_keys"].String)
	}
}
