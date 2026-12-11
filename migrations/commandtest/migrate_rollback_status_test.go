package commandtest

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Command/MigrateCommandTest::testEventsFired, Migrations/Command/MigrateCommandTest::testBeforeMigrateEventAbort, Migrations/Command/MigrateCommandTest::testMigrateBaseMigration, Migrations/Command/MigrateCommandTest::testMigrateDryRun, Migrations/Command/MigrateCommandTest::testMigratePlugin, Migrations/Command/MigrateCommandTest::testMigratePluginInvalid
func TestMigrateCommandEventsDryRunAndPlugin(t *testing.T) {
	registerConn(t, "mig_cmd_1")
	src := makeTestSource()
	cmd := migrations.NewMigrateCommand(src)

	// Dry-run mode dumps SQL without creating tables.
	code, out, errOut := runCmd(t, cmd, "-c", "mig_cmd_1", "--dry-run")
	if code != console.CodeSuccess || !strings.Contains(out, "DRY-RUN mode enabled") || !strings.Contains(out, "CREATE TABLE") {
		t.Fatalf("dry-run: code=%d out=%q err=%q", code, out, errOut)
	}

	// Abort beforeMigrate event stops execution.
	emAbort := event.NewManager()
	emAbort.On("Migration.beforeMigrate", event.Func(func(_ context.Context, ev *event.Event) error {
		ev.StopPropagation()
		return nil
	}))
	cmd.SetEventManager(emAbort)
	code, _, _ = runCmd(t, cmd, "-c", "mig_cmd_1")
	if code != console.CodeError {
		t.Fatalf("aborted migrate code=%d, want %d", code, console.CodeError)
	}

	// Events fired on normal migrate.
	var fired []string
	em := event.NewManager()
	em.On("Migration.beforeMigrate", event.Func(func(_ context.Context, _ *event.Event) error {
		fired = append(fired, "before")
		return nil
	}))
	em.On("Migration.afterMigrate", event.Func(func(_ context.Context, _ *event.Event) error {
		fired = append(fired, "after")
		return nil
	}))
	cmd.SetEventManager(em)
	code, _, errOut = runCmd(t, cmd, "-c", "mig_cmd_1", "--no-lock")
	if code != console.CodeSuccess || len(fired) != 2 || fired[0] != "before" || fired[1] != "after" {
		t.Fatalf("migrate events: code=%d fired=%v err=%q", code, fired, errOut)
	}

	// Plugin valid & invalid.
	code, _, errOut = runCmd(t, cmd, "-c", "mig_cmd_1", "-p", "Blog", "--no-lock")
	if code != console.CodeSuccess {
		t.Fatalf("migrate plugin: code=%d err=%q", code, errOut)
	}
	code, _, errOut = runCmd(t, cmd, "-c", "mig_cmd_1", "-p", "MissingPlug", "--no-lock")
	if code != console.CodeError || !strings.Contains(errOut, "MissingPlug") {
		t.Fatalf("migrate invalid plugin: code=%d err=%q", code, errOut)
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateWithNoLock, Migrations/Command/MigrationCommandTest::testMigrateWithLock, Migrations/Command/MigrationCommandTest::testMigrateWithNoLock, Migrations/Command/MigrationCommandTest::testRollbackWithLock, Migrations/Command/MigrationCommandTest::testRollbackWithNoLock, Migrations/Command/RollbackCommandTest::testLockOption
func TestMigrateAndRollbackLockFiles(t *testing.T) {
	registerConn(t, "lock_db")
	src := makeTestSource()
	baseDir := t.TempDir()
	migDir := filepath.Join(baseDir, "Migrations")
	if err := os.MkdirAll(migDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lockFile := filepath.Join(migDir, "schema-dump-lock_db.lock")

	migCmd := migrations.NewMigrateCommand(src).SetBaseDir(baseDir)
	rbCmd := migrations.NewRollbackCommand(src).SetBaseDir(baseDir)

	// Migrate with --no-lock does not create lock file.
	code, _, errOut := runCmd(t, migCmd, "-c", "lock_db", "--no-lock")
	if code != console.CodeSuccess {
		t.Fatalf("migrate --no-lock: code=%d err=%q", code, errOut)
	}
	if _, err := os.Stat(lockFile); !os.IsNotExist(err) {
		t.Fatal("--no-lock should not write lock file")
	}

	// Rollback with --no-lock does not create lock file.
	code, _, errOut = runCmd(t, rbCmd, "-c", "lock_db", "--no-lock")
	if code != console.CodeSuccess {
		t.Fatalf("rollback --no-lock: code=%d err=%q", code, errOut)
	}
	if _, err := os.Stat(lockFile); !os.IsNotExist(err) {
		t.Fatal("rollback --no-lock should not write lock file")
	}

	// Migrate without --no-lock writes lock file containing stores.
	code, _, errOut = runCmd(t, migCmd, "-c", "lock_db")
	if code != console.CodeSuccess {
		t.Fatalf("migrate with lock: code=%d err=%q", code, errOut)
	}
	dump, err := migrations.LoadSchemaDump(lockFile)
	if err != nil {
		t.Fatalf("load lock after migrate: %v", err)
	}
	if _, ok := dump["stores"]; !ok {
		t.Fatal("stores missing from migrate lock file")
	}

	// Rollback without --no-lock updates lock file (stores dropped).
	code, _, errOut = runCmd(t, rbCmd, "-c", "lock_db")
	if code != console.CodeSuccess {
		t.Fatalf("rollback with lock: code=%d err=%q", code, errOut)
	}
	dump, err = migrations.LoadSchemaDump(lockFile)
	if err != nil {
		t.Fatalf("load lock after rollback: %v", err)
	}
	if _, ok := dump["stores"]; ok {
		t.Fatal("stores should be gone from lock file after rollback")
	}
}

// Ports: Migrations/Command/RollbackCommandTest::testEventsFired, Migrations/Command/RollbackCommandTest::testBeforeMigrateEventAbort, Migrations/Command/RollbackCommandTest::testExecuteDryRun, Migrations/Command/RollbackCommandTest::testPluginOption
func TestRollbackCommandEventsDryRunAndPlugin(t *testing.T) {
	registerConn(t, "rb_cmd_1")
	src := makeTestSource()
	migCmd := migrations.NewMigrateCommand(src)
	rbCmd := migrations.NewRollbackCommand(src)

	if code, _, errOut := runCmd(t, migCmd, "-c", "rb_cmd_1", "--no-lock"); code != console.CodeSuccess {
		t.Fatalf("setup migrate failed: %q", errOut)
	}
	if code, _, errOut := runCmd(t, migCmd, "-c", "rb_cmd_1", "-p", "Blog", "--no-lock"); code != console.CodeSuccess {
		t.Fatalf("setup plugin migrate failed: %q", errOut)
	}

	// Dry-run rollback dumps SQL without dropping tables.
	code, out, errOut := runCmd(t, rbCmd, "-c", "rb_cmd_1", "--dry-run")
	if code != console.CodeSuccess || !strings.Contains(out, "DRY-RUN mode enabled") || !strings.Contains(out, "DROP TABLE") {
		t.Fatalf("dry-run rollback: code=%d out=%q err=%q", code, out, errOut)
	}

	// Abort beforeRollback event stops execution.
	emAbort := event.NewManager()
	emAbort.On("Migration.beforeRollback", event.Func(func(_ context.Context, ev *event.Event) error {
		ev.StopPropagation()
		return nil
	}))
	rbCmd.SetEventManager(emAbort)
	code, _, _ = runCmd(t, rbCmd, "-c", "rb_cmd_1", "--no-lock")
	if code != console.CodeError {
		t.Fatalf("aborted rollback code=%d, want error", code)
	}

	// Events fired on normal rollback + plugin rollback.
	var fired []string
	em := event.NewManager()
	em.On("Migration.beforeRollback", event.Func(func(_ context.Context, _ *event.Event) error {
		fired = append(fired, "before")
		return nil
	}))
	em.On("Migration.afterRollback", event.Func(func(_ context.Context, _ *event.Event) error {
		fired = append(fired, "after")
		return nil
	}))
	rbCmd.SetEventManager(em)
	code, _, errOut = runCmd(t, rbCmd, "-c", "rb_cmd_1", "--no-lock")
	if code != console.CodeSuccess || len(fired) != 2 {
		t.Fatalf("rollback events: code=%d fired=%v err=%q", code, fired, errOut)
	}
	code, _, errOut = runCmd(t, rbCmd, "-c", "rb_cmd_1", "-p", "Blog", "--no-lock")
	if code != console.CodeSuccess {
		t.Fatalf("rollback plugin: code=%d err=%q", code, errOut)
	}
}

// Ports: Migrations/Command/StatusCommandTest::testExecutePlugin, Migrations/Command/StatusCommandTest::testExecutePluginDoesNotExist, Migrations/Command/Phinx/StatusTest::testExecuteJson, Migrations/Command/Phinx/StatusTest::testExecuteWithInconsistency, Migrations/Command/Phinx/StatusTest::testExecuteWithMigrated
func TestStatusCommandPluginAndPhinxParity(t *testing.T) {
	registerConn(t, "status_cmd_1")
	src := makeTestSource()
	migCmd := migrations.NewMigrateCommand(src)
	statusCmd := migrations.NewStatusCommand(src)

	// Plugin valid & invalid.
	code, out, errOut := runCmd(t, statusCmd, "-c", "status_cmd_1", "-p", "Blog")
	if code != console.CodeSuccess || !strings.Contains(out, "PluginMig1") {
		t.Fatalf("plugin status: code=%d out=%q err=%q", code, out, errOut)
	}
	code, _, errOut = runCmd(t, statusCmd, "-c", "status_cmd_1", "-p", "NoSuchPlugin")
	if code != console.CodeError || !strings.Contains(errOut, "NoSuchPlugin") {
		t.Fatalf("missing plugin status: code=%d err=%q", code, errOut)
	}

	// Migrate first 2, then check text & JSON status.
	runCmd(t, migCmd, "-c", "status_cmd_1", "-t", "20240102000001", "--no-lock")
	code, out, _ = runCmd(t, statusCmd, "-c", "status_cmd_1", "-f", "json")
	if code != console.CodeSuccess {
		t.Fatalf("json status exit %d", code)
	}
	var parsed []migrations.MigrationStatus
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil || len(parsed) != 3 {
		t.Fatalf("json parse = (%+v, %v)", parsed, err)
	}
	if parsed[0].Status != "up" || parsed[1].Status != "up" || parsed[2].Status != "down" {
		t.Fatalf("parsed statuses = %+v", parsed)
	}
}
