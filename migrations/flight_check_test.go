package migrations_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// CreateGadgets creates a table; with leavePending it also queues a column
// on another table and never saves it.
type CreateGadgets struct {
	migrations.BaseMigration
	leavePending bool
}

func (m *CreateGadgets) Change(ctx context.Context) error {
	if err := m.Table("gadgets", nil).AddColumn("name", migrations.TypeString, nil).Create(ctx); err != nil {
		return err
	}
	if m.leavePending {
		m.Table("gadgets", nil).AddColumn("forgotten", migrations.TypeString, nil)
	}
	return nil
}

const createGadgetsVersion = 20240301000000

// A Change migration that queues a change and forgets to save it fails
// when it is reverted too, not only when it is applied: the recorded tables
// are the ones the check looks at. The plugin's Environment::executeMigration
// runs postFlightCheck after the commit, so the revert itself stands (the
// version is no longer applied) and the error reports the unsaved work.
func TestPostFlightCheckOnRevert(t *testing.T) {
	ctx := context.Background()
	mig := &CreateGadgets{}
	m, _ := managerOver(t, migrations.NewSource().Add(createGadgetsVersion, mig))
	if err := m.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	mig.leavePending = true
	err := m.Rollback(ctx, "", false, false, false)
	if err == nil || !strings.Contains(err.Error(), "20240301000000_CreateGadgets has pending actions after execution") {
		t.Fatalf("rollback error = %v, want the pending actions error", err)
	}
	versions, err := m.Versions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 0 {
		t.Fatalf("versions after the revert = %v, want none (the check runs after the commit)", versions)
	}
}

// Applying a migration that leaves pending actions commits it and then
// fails, as the plugin does: the check is after the commit, not inside the
// transaction.
func TestPostFlightCheckRunsAfterCommit(t *testing.T) {
	ctx := context.Background()
	mig := &CreateGadgets{leavePending: true}
	m, _ := managerOver(t, migrations.NewSource().Add(createGadgetsVersion, mig))
	err := m.Migrate(ctx, migrations.MigrateOptions{})
	if err == nil || !strings.Contains(err.Error(), "pending actions after execution") {
		t.Fatalf("migrate error = %v, want the pending actions error", err)
	}
	if !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("migrate error = %v, want ErrInvalidArgument", err)
	}
	versions, err := m.Versions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(versions, []int64{createGadgetsVersion}) {
		t.Fatalf("versions = %v, want the migration recorded", versions)
	}
}

// BothWays has Change and Up/Down; Change wins.
type BothWays struct{ migrations.BaseMigration }

func (m *BothWays) Change(context.Context) error { return nil }
func (m *BothWays) Up(context.Context) error     { return errors.New("Up must not run") }
func (m *BothWays) Down(context.Context) error   { return errors.New("Down must not run") }

// A migration with both Change and Up/Down runs Change and says that Up
// and Down are ignored, so an author who added Up to a Change migration
// learns why it never runs (BaseMigration::preFlightCheck).
func TestPreFlightCheckWarnsAboutChangeAndUpDown(t *testing.T) {
	ctx := context.Background()
	m, output := managerOver(t, migrations.NewSource().Add(20240302000000, &BothWays{}))
	if err := m.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	want := "warning Migration contains both Change and Up/Down methods. Ignoring Up and Down."
	if got := output(); !strings.Contains(got, want) {
		t.Fatalf("output = %q, want it to contain %q", got, want)
	}

	m2, output2 := managerOver(t, migrations.NewSource().Add(20240303000000, &CreateGadgets{}))
	if err := m2.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if got := output2(); strings.Contains(got, "warning") {
		t.Fatalf("a Change-only migration warned: %q", got)
	}
}
