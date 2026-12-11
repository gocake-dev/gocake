package migrations_test

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/migrations"
)

// runCommand runs cmd with argv and returns the exit code and everything
// printed.
func runCommand(t *testing.T, cmd console.Command, argv ...string) (int, string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	code, err := console.RunCommand(context.Background(), cmd, argv, io)
	if err != nil {
		t.Fatal(err)
	}
	return code, out.Output()
}

// statusOf runs `migrations status --format json` and returns each
// version's status.
func statusOf(t *testing.T, source *migrations.Source, conn string) map[int64]string {
	t.Helper()
	code, out := runCommand(t, migrations.NewStatusCommand(source), "-c", conn, "--format", "json")
	if code != console.CodeSuccess {
		t.Fatalf("status exit %d:\n%s", code, out)
	}
	var parsed []map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &parsed); err != nil {
		t.Fatalf("status JSON: %v\n%s", err, out)
	}
	status := map[int64]string{}
	for _, m := range parsed {
		status[int64(m["id"].(float64))] = m["status"].(string)
	}
	return status
}

// The help explains the command and its cleanup option.
//
// Ports: Migrations/Command/StatusCommandTest::testHelp, Migrations/Command/StatusCommandTest::testCleanHelp
func TestStatusHelp(t *testing.T) {
	code, out := runCommand(t, migrations.NewStatusCommand(testSource()), "--help")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d", code)
	}
	mustContain(t, out, "command prints a list of all migrations", "migrations status -c secondary",
		"--cleanup", "Remove MISSING migrations from the phinxlog table")
}

// The text status has a header and a line per migration that starts with
// its status, then its version and name.
//
// Ports: Migrations/Command/StatusCommandTest::testExecuteSimple, Migrations/Command/Phinx/StatusTest::testExecute
func TestStatusText(t *testing.T) {
	conn, _ := migrateEnv(t)
	code, out := runCommand(t, migrations.NewStatusCommand(testSource()), "-c", conn)
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	mustContain(t, out, "Status", "Migration ID", "Migration Name")
	plain := tag.ReplaceAllString(out, "")
	for _, want := range []string{`(?m)^\s+down\s+20150416223600\s+CreateLetters\s*$`, `(?m)^\s+down\s+20150724233100\s+CreateNumbers\s*$`} {
		if !regexp.MustCompile(want).MatchString(plain) {
			t.Errorf("status should match %s:\n%s", want, plain)
		}
	}

	if code, out := runMigrate(t, testSource(), "-c", conn); code != console.CodeSuccess {
		t.Fatalf("migrate exit %d:\n%s", code, out)
	}
	_, out = runCommand(t, migrations.NewStatusCommand(testSource()), "-c", conn)
	if !regexp.MustCompile(`(?m)^\s+up\s+20150416223600\s+CreateLetters`).MatchString(tag.ReplaceAllString(out, "")) {
		t.Errorf("after migrating the migration is up:\n%s", out)
	}
}

// The JSON status is one document, a list with id, status and name.
//
// Ports: Migrations/Command/StatusCommandTest::testExecuteSimpleJson
func TestStatusJSON(t *testing.T) {
	conn, _ := migrateEnv(t)
	status := statusOf(t, testSource(), conn)
	if len(status) != 2 || status[lettersVersion] != "down" || status[numbersVersion] != "down" {
		t.Fatalf("status: %v", status)
	}
}

// With no migrations the status says how to create one.
func TestStatusWithNoMigrations(t *testing.T) {
	conn, _ := migrateEnv(t)
	code, out := runCommand(t, migrations.NewStatusCommand(migrations.NewSource()), "-c", conn)
	if code != console.CodeSuccess {
		t.Fatalf("exit %d", code)
	}
	mustContain(t, out, "There are no available migrations.")
}

// An unknown connection is an error, not an empty status.
//
// Ports: Migrations/Command/StatusCommandTest::testExecuteConnectionDoesNotExist
func TestStatusConnectionDoesNotExist(t *testing.T) {
	code, out := runCommand(t, migrations.NewStatusCommand(testSource()), "-c", "lolnope")
	if code != console.CodeError {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	mustContain(t, out, "lolnope")
}

// --cleanup forgets applied versions whose migration was deleted, so the
// status stops reporting them as missing.
//
// Ports: Migrations/Command/StatusCommandTest::testCleanNoMissingMigrations, Migrations/Command/StatusCommandTest::testCleanWithMissingMigrations
func TestStatusCleanup(t *testing.T) {
	conn, db := migrateEnv(t)
	code, out := runCommand(t, migrations.NewStatusCommand(testSource()), "-c", conn, "--cleanup")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	mustContain(t, out, "No missing migrations to clean up.")

	if _, err := db.Execute(context.Background(),
		"INSERT INTO phinxlog (version, migration_name, start_time, end_time, breakpoint) VALUES (?, ?, ?, ?, ?)",
		int64(99999999999999), "FakeMissingMigration", "2024-01-01 00:00:00", "2024-01-01 00:00:01", false); err != nil {
		t.Fatal(err)
	}
	_, out = runCommand(t, migrations.NewStatusCommand(testSource()), "-c", conn)
	mustContain(t, out, "FakeMissingMigration", "** MISSING **")

	code, out = runCommand(t, migrations.NewStatusCommand(testSource()), "-c", conn, "--cleanup")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	mustContain(t, out, "Removed 1 missing migration(s) from migration log.")
	if n := count(t, db, "SELECT COUNT(*) FROM phinxlog WHERE version = 99999999999999"); n != 0 {
		t.Fatalf("the missing version should be gone, %d rows", n)
	}
}

// Rolling back a migration written as Change undoes it (the table it
// created is dropped) and the status shows it down again.
//
// Ports: Migrations/Command/RollbackCommandTest::testExecuteActuallyWorks
func TestRollbackRevertsAChangeMigration(t *testing.T) {
	conn, db := migrateEnv(t)
	if code, out := runMigrate(t, testSource(), "-c", conn); code != console.CodeSuccess {
		t.Fatalf("migrate exit %d:\n%s", code, out)
	}
	code, out := runCommand(t, migrations.NewRollbackCommand(testSource()), "-c", conn)
	if code != console.CodeSuccess {
		t.Fatalf("rollback exit %d:\n%s", code, out)
	}
	mustContain(t, out, "<info>20150724233100 CreateNumbers:</info> <comment>reverting </comment>",
		"<info>20150724233100 CreateNumbers:</info> <comment>reverted", "All Done")
	if hasTable(t, db, "numbers") || !hasTable(t, db, "letters") {
		t.Fatal("rollback should drop numbers only")
	}

	code, out = runCommand(t, migrations.NewRollbackCommand(testSource()), "-c", conn)
	if code != console.CodeSuccess {
		t.Fatalf("rollback exit %d:\n%s", code, out)
	}
	mustContain(t, out, "<info>20150416223600 CreateLetters:</info> <comment>reverted")
	if hasTable(t, db, "letters") {
		t.Fatal("reverting CreateLetters (a Change) should drop its table")
	}
	if status := statusOf(t, testSource(), conn); status[lettersVersion] != "down" || status[numbersVersion] != "down" {
		t.Fatalf("status after rolling back: %v", status)
	}
}

// --target 0 reverts everything, and migrating again restores it.
func TestRollbackTargetZeroAndMigrateAgain(t *testing.T) {
	conn, db := migrateEnv(t)
	runMigrate(t, testSource(), "-c", conn)
	code, out := runCommand(t, migrations.NewRollbackCommand(testSource()), "-c", conn, "--target", "0")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if hasTable(t, db, "letters") || hasTable(t, db, "numbers") || count(t, db, "SELECT COUNT(*) FROM phinxlog") != 0 {
		t.Fatal("--target 0 should revert every migration")
	}
	_, out = runCommand(t, migrations.NewRollbackCommand(testSource()), "-c", conn)
	mustContain(t, out, "No migrations to rollback", "All Done")

	runMigrate(t, testSource(), "-c", conn)
	if !hasTable(t, db, "letters") || !hasTable(t, db, "numbers") {
		t.Fatal("migrating again should restore every table")
	}
}

// With no migrations, rollback has nothing to do and still succeeds.
//
// Ports: Migrations/Command/RollbackCommandTest::testSourceMissing
func TestRollbackWithNoMigrations(t *testing.T) {
	conn, db := migrateEnv(t)
	code, out := runCommand(t, migrations.NewRollbackCommand(migrations.NewSource()), "-c", conn)
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	mustContain(t, out, "No migrations to rollback", "All Done")
	if n := count(t, db, "SELECT COUNT(*) FROM phinxlog"); n != 0 {
		t.Fatalf("phinxlog has %d rows", n)
	}
}

// --fake forgets the migrations without running their Down: the tables
// stay. (The plugin's test passes a migration name as --target, which its
// command casts to 0; gocake resolves names, so the port says 0.)
//
// Ports: Migrations/Command/RollbackCommandTest::testFakeOption
func TestRollbackFake(t *testing.T) {
	conn, db := migrateEnv(t)
	runMigrate(t, testSource(), "-c", conn)
	code, out := runCommand(t, migrations.NewRollbackCommand(testSource()), "-c", conn, "--target", "0", "--fake")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	mustContain(t, out, "performing fake rollbacks", "CreateNumbers:</info> <comment>reverted")
	if n := count(t, db, "SELECT COUNT(*) FROM phinxlog"); n != 0 {
		t.Fatalf("phinxlog has %d rows", n)
	}
	if !hasTable(t, db, "letters") || !hasTable(t, db, "numbers") {
		t.Fatal("a fake rollback must not drop tables")
	}
}

// --date reverts the migrations created after the date, however short
// the date is written.
//
// Ports: Migrations/Command/RollbackCommandTest::testDateOptionSuccessYear, Migrations/Command/RollbackCommandTest::testDateOptionSuccessYearMonth, Migrations/Command/RollbackCommandTest::testDateOptionSuccessYearMonthDate, Migrations/Command/RollbackCommandTest::testDateOptionSuccessDateYearMonthDateHour
func TestRollbackDate(t *testing.T) {
	for _, date := range []string{"2015", "201506", "20150601", "2015060100"} {
		t.Run(date, func(t *testing.T) {
			conn, db := migrateEnv(t)
			runMigrate(t, testSource(), "-c", conn)
			code, out := runCommand(t, migrations.NewRollbackCommand(testSource()), "-c", conn, "--date", date)
			if code != console.CodeSuccess {
				t.Fatalf("exit %d:\n%s", code, out)
			}
			// 2015 pads to 20150101000000, before both migrations.
			mustContain(t, out, "CreateNumbers:</info> <comment>reverted")
			if date == "2015" {
				mustContain(t, out, "CreateLetters:</info> <comment>reverted")
			} else if !hasTable(t, db, "letters") {
				t.Fatal("CreateLetters (April 2015) is before the date and stays")
			}
		})
	}
}

// Contradictory or invalid options fail with exit code 1 before touching
// the database.
func TestRollbackInvalidOptions(t *testing.T) {
	conn, _ := migrateEnv(t)
	for _, argv := range [][]string{
		{"--count", "0"},
		{"--count", "x"},
		{"--count", "1", "--date", "2015"},
		{"--target", "20150416223600", "--date", "2015"},
		{"--date", "20001"},
		{"--date", "2000-01-01"},
	} {
		code, out := runCommand(t, migrations.NewRollbackCommand(testSource()), append([]string{"-c", conn}, argv...)...)
		if code != console.CodeError || !strings.Contains(out, "<error>") {
			t.Errorf("%v: exit %d:\n%s", argv, code, out)
		}
	}
}
