package migrations_test

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

// CreateLetters is the first migration of the test source (the plugin's
// test_app has MarkMigratedTest and its sibling).
type CreateLetters struct{ migrations.BaseMigration }

func (m *CreateLetters) Change(ctx context.Context) error {
	return m.Table("letters", nil).
		AddColumn("subject", migrations.TypeString, migrations.Options{"limit": 100, "null": false}).
		AddTimestamps("created", "modified").
		Create(ctx)
}

// CreateNumbers is the second, written as Up and Down.
type CreateNumbers struct{ migrations.BaseMigration }

func (m *CreateNumbers) Up(ctx context.Context) error {
	return m.Table("numbers", nil).AddColumn("value", migrations.TypeInteger, nil).Create(ctx)
}

func (m *CreateNumbers) Down(ctx context.Context) error {
	return m.Table("numbers", nil).Drop(ctx)
}

// ShouldNotExecuteMigration declines to run.
type ShouldNotExecuteMigration struct{ migrations.BaseMigration }

func (m *ShouldNotExecuteMigration) ShouldExecute() bool { return false }

func (m *ShouldNotExecuteMigration) Change(ctx context.Context) error {
	return m.Table("info", nil).Create(ctx)
}

// ShouldExecuteMigration says it runs, and creates the same table.
type ShouldExecuteMigration struct{ migrations.BaseMigration }

func (m *ShouldExecuteMigration) ShouldExecute() bool { return true }

func (m *ShouldExecuteMigration) Change(ctx context.Context) error {
	return m.Table("info", nil).Create(ctx)
}

// BrokenMigration fails half way.
type BrokenMigration struct{ migrations.BaseMigration }

func (m *BrokenMigration) Change(ctx context.Context) error {
	if err := m.Table("half", nil).AddColumn("x", migrations.TypeInteger, nil).Create(ctx); err != nil {
		return err
	}
	_, err := m.Execute(ctx, "INSERT INTO no_such_table VALUES (1)")
	return err
}

const (
	lettersVersion = 20150416223600
	numbersVersion = 20150724233100
)

func testSource() *migrations.Source {
	return migrations.NewSource().
		Add(numbersVersion, &CreateNumbers{}).
		Add(lettersVersion, &CreateLetters{})
}

// migrateEnv configures a datasource connection on a fresh SQLite database
// and returns its name and connection.
func migrateEnv(t *testing.T) (string, *database.Connection) {
	t.Helper()
	return migrateEnvOn(t, testdb.New(t, "sqlite"))
}

// migrateEnvOn configures a datasource connection on the database dsn and
// returns its name and connection.
func migrateEnvOn(t *testing.T, dsn string) (string, *database.Connection) {
	t.Helper()
	name := "migrate_" + strings.ReplaceAll(t.Name(), "/", "_")
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	conn, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	return name, conn.(*database.Connection)
}

// runMigrate runs `migrations migrate` with argv and returns the exit code
// and everything printed.
func runMigrate(t *testing.T, source *migrations.Source, argv ...string) (int, string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := console.RunCommand(context.Background(), migrations.NewMigrateCommand(source), argv, io)
	if err != nil {
		t.Fatal(err)
	}
	return code, out.Output()
}

func count(t *testing.T, conn *database.Connection, query string) int {
	t.Helper()
	rows, err := conn.Query(context.Background(), query)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var n int
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}

func hasTable(t *testing.T, conn *database.Connection, table string) bool {
	t.Helper()
	return count(t, conn, "SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = '"+table+"'") == 1
}

func mustContain(t *testing.T, output string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(output, want) {
			t.Fatalf("output lacks %q:\n%s", want, output)
		}
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateSourceDefault
//
// `migrate` applies every pending migration in version order, prints each,
// and records it, so the application's tables exist afterwards.
func TestMigrateAppliesEveryMigration(t *testing.T) {
	name, conn := migrateEnv(t)
	code, output := runMigrate(t, testSource(), "-c", name)
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output,
		"20150416223600 CreateLetters:</info> <comment>migrating </comment>",
		"CreateLetters:</info> <comment>migrated ",
		"CreateNumbers:</info> <comment>migrated ",
		"<comment>All Done. Took ")
	if strings.Index(output, "CreateLetters") > strings.Index(output, "CreateNumbers") {
		t.Fatalf("migrations ran out of version order:\n%s", output)
	}
	if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog"); n != 2 {
		t.Fatalf("phinxlog has %d rows, want 2", n)
	}
	if !hasTable(t, conn, "letters") || !hasTable(t, conn, "numbers") {
		t.Fatal("the migrations' tables were not created")
	}
	if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog WHERE migration_name = 'CreateLetters' AND start_time IS NOT NULL"); n != 1 {
		t.Fatal("the migration's name and start time were not recorded")
	}
}

// Running `migrate` again changes nothing: applied migrations are never run
// twice, which is what makes deploying with `migrate` safe.
func TestMigrateTwiceIsANoOp(t *testing.T) {
	name, conn := migrateEnv(t)
	if code, output := runMigrate(t, testSource(), "-c", name); code != console.CodeSuccess {
		t.Fatalf("first run, exit %d:\n%s", code, output)
	}
	code, output := runMigrate(t, testSource(), "-c", name)
	if code != console.CodeSuccess || strings.Contains(output, "migrating") {
		t.Fatalf("second run, exit %d:\n%s", code, output)
	}
	mustContain(t, output, "All Done.")
	if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog"); n != 2 {
		t.Fatalf("phinxlog has %d rows, want 2", n)
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateWithSourceMigration
//
// A migration that declines to run is reported as skipped and not
// recorded.
func TestMigrateSkipsAMigrationThatShouldNotExecute(t *testing.T) {
	name, conn := migrateEnv(t)
	source := migrations.NewSource().Add(20150704160200, &ShouldNotExecuteMigration{}).Add(lettersVersion, &CreateLetters{})
	code, output := runMigrate(t, source, "-c", name)
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "ShouldNotExecuteMigration:</info> <comment>skipped </comment>", "All Done.")
	if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog"); n != 1 {
		t.Fatalf("phinxlog has %d rows, want 1", n)
	}
	if hasTable(t, conn, "info") {
		t.Fatal("the skipped migration ran")
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateTarget
//
// --target stops at that version, and a later run with a lower target
// reverts what lies above it.
func TestMigrateTarget(t *testing.T) {
	name, conn := migrateEnv(t)
	code, output := runMigrate(t, testSource(), "-c", name, "--target", fmt.Sprint(lettersVersion))
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	if strings.Contains(output, "CreateNumbers") || count(t, conn, "SELECT COUNT(*) FROM phinxlog") != 1 {
		t.Fatalf("ran past the target:\n%s", output)
	}

	if code, output = runMigrate(t, testSource(), "-c", name); code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	code, output = runMigrate(t, testSource(), "-c", name, "-t", fmt.Sprint(lettersVersion))
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "CreateNumbers:</info> <comment>reverting </comment>", "CreateNumbers:</info> <comment>reverted ")
	if hasTable(t, conn, "numbers") || count(t, conn, "SELECT COUNT(*) FROM phinxlog") != 1 {
		t.Fatal("the migration above the target was not reverted")
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateTargetNotFound
//
// An unknown target is a warning, not an error, and nothing runs.
func TestMigrateTargetNotFound(t *testing.T) {
	name, conn := migrateEnv(t)
	code, output := runMigrate(t, testSource(), "-c", name, "--target", "99")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "<comment>warning</comment> 99 is not a valid version", "All Done.")
	if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog"); n != 0 {
		t.Fatalf("phinxlog has %d rows, want 0", n)
	}
}

// REV-25: without --target, an applied version whose migration is gone
// (deleted, or from another branch) must not stop pending migrations from
// running; the plugin's Manager::migrate checks only a target the user
// gave. Before the fix the run printed "not a valid version" and applied
// nothing, so a deploy left the schema behind silently.
func TestMigratePendingPastMissingAppliedVersion(t *testing.T) {
	name, conn := migrateEnv(t)
	letters := migrations.NewSource().Add(lettersVersion, &CreateLetters{})
	if code, output := runMigrate(t, letters, "-c", name); code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	if _, err := conn.Execute(context.Background(),
		"INSERT INTO phinxlog (version, migration_name, start_time, end_time, breakpoint) VALUES (?, ?, ?, ?, ?)",
		int64(99999999999999), "GoneMigration", "2024-01-01 00:00:00", "2024-01-01 00:00:01", false); err != nil {
		t.Fatal(err)
	}
	code, output := runMigrate(t, testSource(), "-c", name)
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	if strings.Contains(output, "not a valid version") || !hasTable(t, conn, "numbers") {
		t.Fatalf("the pending migration did not run:\n%s", output)
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateFakeAll
//
// --fake records migrations without running them, for a database whose
// tables already exist.
func TestMigrateFake(t *testing.T) {
	name, conn := migrateEnv(t)
	code, output := runMigrate(t, testSource(), "-c", name, "--fake")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "<warning>warning</warning> performing fake migrations",
		"CreateLetters:</info> <comment>migrated ", "CreateNumbers:</info> <comment>migrated ")
	if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog"); n != 2 {
		t.Fatalf("phinxlog has %d rows, want 2", n)
	}
	if hasTable(t, conn, "letters") {
		t.Fatal("a fake migration ran")
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateNoMigrationSource
//
// An application without migrations migrates successfully and records
// nothing.
func TestMigrateWithNoMigrations(t *testing.T) {
	name, conn := migrateEnv(t)
	code, output := runMigrate(t, migrations.NewSource(), "-c", name)
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "All Done.")
	if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog"); n != 0 {
		t.Fatalf("phinxlog has %d rows, want 0", n)
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateInvalidConnection
//
// A connection that is not configured is an error with exit code 1.
func TestMigrateInvalidConnection(t *testing.T) {
	code, output := runMigrate(t, testSource(), "-c", "no_such_connection_"+t.Name())
	if code != console.CodeError {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "<error>", "no_such_connection_")
}

// A migration that fails is rolled back as a whole and not recorded, so
// fixing it and running `migrate` again starts from a clean state.
func TestMigrateFailureRollsBack(t *testing.T) {
	name, conn := migrateEnv(t)
	source := migrations.NewSource().Add(lettersVersion, &CreateLetters{}).Add(20160101000000, &BrokenMigration{})
	code, output := runMigrate(t, source, "-c", name)
	if code != console.CodeError {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "<error>migration 20160101000000_BrokenMigration: ", "no_such_table")
	if hasTable(t, conn, "half") {
		t.Fatal("the failed migration's table was kept")
	}
	if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog"); n != 1 {
		t.Fatalf("phinxlog has %d rows, want 1 (the migration before the broken one)", n)
	}
}

// Ports: Migrations/Migration/ManagerTest::testGetMigrationsWithDuplicateMigrationVersions, Migrations/Migration/ManagerTest::testGetMigrationsWithDuplicateMigrationNames
//
// Two migrations with one version or one name would make the log
// ambiguous; registering them is a programming error.
func TestSourceRejectsDuplicates(t *testing.T) {
	for _, tc := range []struct {
		build func()
		want  string
	}{
		{func() {
			migrations.NewSource().Add(lettersVersion, &CreateLetters{}).Add(lettersVersion, &CreateNumbers{})
		},
			`duplicate migration - "CreateNumbers" has the same version as "CreateLetters"`},
		{func() {
			migrations.NewSource().Add(lettersVersion, &CreateLetters{}).Add(numbersVersion, &CreateLetters{})
		},
			`migration "CreateLetters" has the same name as "CreateLetters"`},
		{func() { migrations.NewSource().Add(2015, &CreateLetters{}) },
			"invalid version `2015`, should be in format `YYYYMMDDHHMMSS` (length of 14)"},
	} {
		func() {
			defer func() {
				r := recover()
				if msg, _ := r.(string); !strings.Contains(msg, tc.want) {
					t.Fatalf("panic %v, want %q", r, tc.want)
				}
			}()
			tc.build()
		}()
	}
}
