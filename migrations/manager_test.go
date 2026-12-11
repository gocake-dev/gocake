package migrations_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

// TestMigration3 is a third migration that changes nothing.
type TestMigration3 struct{ migrations.BaseMigration }

func (m *TestMigration3) Up(context.Context) error   { return nil }
func (m *TestMigration3) Down(context.Context) error { return nil }

// sourceOf returns a source of the first n of TestMigration,
// TestMigration2 and TestMigration3.
func sourceOf(n int) *migrations.Source {
	all := []struct {
		version int64
		mig     migrations.Migration
	}{
		{testMigrationVersion, &TestMigration{}},
		{testMigration2Version, &TestMigration2{}},
		{20200101120000, &TestMigration3{}},
	}
	source := migrations.NewSource()
	for _, m := range all[:n] {
		source.Add(m.version, m.mig)
	}
	return source
}

// managerOver returns a manager of source over a real SQLite adapter with
// nothing applied, and a function returning its output without style tags.
func managerOver(t *testing.T, source *migrations.Source) (*migrations.Manager, func() string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	return migrations.NewManager(sqliteAdapter(t), source, io), func() string {
		return strings.TrimSpace(tag.ReplaceAllString(out.Output(), ""))
	}
}

// Ports: Migrations/Migration/ManagerTest::testMigrationsByDate
//
// Migrating to a date applies the migrations written before it and none
// after: a deploy pinned to a date must not pick up later schema changes.
func TestManagerMigrateToDate(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		date      time.Time
		want, not string
	}{
		{time.Date(2012, 1, 18, 0, 0, 0, 0, time.UTC), "Migrating to version 20120116183504", ""},
		{time.Date(2012, 1, 15, 0, 0, 0, 0, time.UTC), "Migrating to version 20120111235330", "20120116183504"},
		{time.Date(2012, 1, 11, 23, 53, 30, 0, time.UTC), "No migrations to run", "migrating"},
	} {
		m, output := managerOver(t, sourceOf(2))
		if err := m.MigrateToDate(ctx, tc.date, false); err != nil {
			t.Fatal(err)
		}
		out := output()
		mustContain(t, out, tc.want)
		if tc.not != "" && strings.Contains(out, tc.not) {
			t.Fatalf("migrating to %s ran %s:\n%s", tc.date, tc.not, out)
		}
	}
}

// Ports: Migrations/Migration/ManagerTest::testMigrationsByCount
//
// A count applies that many pending migrations, oldest first, so a
// migration can be rolled out one step at a time.
func TestManagerMigrateByCount(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		available, count int
		want, not        string
	}{
		{0, 1, "", ""},
		{1, 1, "20120111235330", ""},
		{2, 1, "20120111235330", "20120116183504"},
		{2, 2, "20120116183504", ""},
		{3, 2, "20120116183504", "20200101120000"},
	} {
		m, output := managerOver(t, sourceOf(tc.available))
		if err := m.Migrate(ctx, migrations.MigrateOptions{Count: tc.count}); err != nil {
			t.Fatal(err)
		}
		out := output()
		if tc.want == "" {
			if out != "" {
				t.Fatalf("nothing should run without migrations:\n%s", out)
			}
			continue
		}
		mustContain(t, out, tc.want+" ")
		if tc.not != "" && strings.Contains(out, tc.not) {
			t.Fatalf("count %d ran %s:\n%s", tc.count, tc.not, out)
		}
	}
}

// Ports: Migrations/Command/MigrateCommandTest::testMigrateDate, Migrations/Command/MigrateCommandTest::testMigrateDateNotFound
//
// `migrate --date` applies what was written before the date and reports
// a date before every migration as nothing to run, successfully.
func TestMigrateDate(t *testing.T) {
	name, conn := migrateEnv(t)
	code, output := runMigrate(t, testSource(), "-c", name, "--date", "2000-01-01")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "No migrations to run", "All Done")
	if strings.Contains(output, "CreateLetters") || count(t, conn, "SELECT COUNT(*) FROM phinxlog") != 0 {
		t.Fatalf("a migration ran:\n%s", output)
	}

	code, output = runMigrate(t, testSource(), "-c", name, "--date", "2015-05-01")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, output)
	}
	mustContain(t, output, "Migrating to version 20150416223600", "CreateLetters:</info> <comment>migrated", "All Done")
	if strings.Contains(output, "CreateNumbers") || count(t, conn, "SELECT COUNT(*) FROM phinxlog") != 1 {
		t.Fatalf("ran past the date:\n%s", output)
	}
}

// `migrate --count` applies that many pending migrations per run.
func TestMigrateCount(t *testing.T) {
	name, conn := migrateEnv(t)
	for i, want := range []string{"CreateLetters", "CreateNumbers"} {
		code, output := runMigrate(t, testSource(), "-c", name, "-k", "1")
		if code != console.CodeSuccess {
			t.Fatalf("exit %d:\n%s", code, output)
		}
		mustContain(t, output, want+":</info> <comment>migrated")
		if n := count(t, conn, "SELECT COUNT(*) FROM phinxlog"); n != i+1 {
			t.Fatalf("run %d: phinxlog has %d rows:\n%s", i+1, n, output)
		}
	}
}

// Contradictory or malformed options are refused before anything runs.
func TestMigrateInvalidOptions(t *testing.T) {
	name, conn := migrateEnv(t)
	for _, tc := range []struct {
		argv []string
		want string
	}{
		{[]string{"--count", "0"}, "count must be > 0"},
		{[]string{"--count", "two"}, "count must be > 0"},
		{[]string{"--count", "1", "--date", "2020-01-01"}, "one of `--count` or `--date`"},
		{[]string{"--target", fmt.Sprint(lettersVersion), "--date", "2020-01-01"}, "one of `--target` or `--date`"},
		{[]string{"--date", "yesterday"}, `invalid date "yesterday"`},
		// The plugin casts with (int), so "latest" would mean 0; refusing it
		// is a declared difference (specs/migrations.md).
		{[]string{"--target", "latest"}, `the target "latest" is not a version`},
	} {
		code, output := runMigrate(t, testSource(), append([]string{"-c", name}, tc.argv...)...)
		if code != console.CodeError {
			t.Fatalf("%v: exit %d:\n%s", tc.argv, code, output)
		}
		mustContain(t, output, "<error>", tc.want)
	}
	if n := count(t, conn, "SELECT COUNT(*) FROM sqlite_master WHERE name = 'phinxlog'"); n != 0 {
		t.Fatal("a refused command connected and created the schema table")
	}
}

// The date forms `migrate --date` reads.
func TestParseMigrateDate(t *testing.T) {
	for in, want := range map[string]string{
		"2020-01-01":                "20200101000000",
		"2020-01-01 13:45":          "20200101134500",
		"2020-01-01 13:45:10":       "20200101134510",
		"2020-01-01T13:45:10":       "20200101134510",
		"2020-01-01T13:45:10+02:00": "20200101134510",
		"20200101":                  "20200101000000",
		"2020":                      "20200101000000",
		"20200101134510":            "20200101134510",
	} {
		got, err := migrations.ParseMigrateDate(in)
		if err != nil || got.Format("20060102150405") != want {
			t.Errorf("ParseMigrateDate(%q) = %s, %v; want %s", in, got.Format("20060102150405"), err, want)
		}
	}
	for _, in := range []string{"", "2020-13-45", "01/02/2020", "202"} {
		if _, err := migrations.ParseMigrateDate(in); err == nil {
			t.Errorf("ParseMigrateDate(%q) accepted", in)
		}
	}
}

// Ports: Migrations/Migration/ManagerTest::testMigrationWillNotBeExecuted
//
// A migration whose ShouldExecute says no is skipped on every database,
// and one that says yes runs: the switch must not depend on the driver.
func TestManagerShouldExecuteOnEveryDatabase(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		adapter := insertAdapter(t, dsn)
		source := migrations.NewSource().
			Add(20201207205056, &ShouldNotExecuteMigration{}).
			Add(20201207205057, &ShouldExecuteMigration{})
		out := consoletest.NewStubOutput()
		m := migrations.NewManager(adapter, source, console.NewConsoleIo(out, out, consoletest.NewStubInput()))

		first, second := int64(20201207205056), int64(20201207205057)
		if err := m.Migrate(ctx, migrations.MigrateOptions{Target: &first}); err != nil {
			t.Fatal(err)
		}
		if has, err := adapter.HasTable(ctx, "info"); err != nil || has {
			t.Fatalf("the declined migration ran (%v)", err)
		}
		if err := m.Migrate(ctx, migrations.MigrateOptions{Target: &second}); err != nil {
			t.Fatal(err)
		}
		if has, err := adapter.HasTable(ctx, "info"); err != nil || !has {
			t.Fatalf("the migration that should execute did not run (%v):\n%s", err, out.Output())
		}
	})
}

// The whole command cycle (migrate, status, rollback, migrate again) on
// each database: the blog and the depot deploy on all three, and the
// phinxlog bookkeeping (times, names, breakpoints) differs per driver.
func TestMigrateStatusRollbackOnEveryDatabase(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name, _ := migrateEnvOn(t, dsn)
		adapter := insertAdapter(t, dsn)
		tables := func() string {
			var got []string
			for _, table := range []string{"letters", "numbers"} {
				has, err := adapter.HasTable(ctx, table)
				if err != nil {
					t.Fatal(err)
				}
				if has {
					got = append(got, table)
				}
			}
			return strings.Join(got, ",")
		}
		run := func(cmd console.Command, argv ...string) string {
			t.Helper()
			code, output := runCommand(t, cmd, append([]string{"-c", name}, argv...)...)
			if code != console.CodeSuccess {
				t.Fatalf("exit %d:\n%s", code, output)
			}
			return output
		}
		wantStatus := func(letters, numbers string) {
			t.Helper()
			got := statusOf(t, testSource(), name)
			if got[lettersVersion] != letters || got[numbersVersion] != numbers {
				t.Fatalf("status %v, want letters %s and numbers %s", got, letters, numbers)
			}
		}

		wantStatus("down", "down")
		run(migrations.NewMigrateCommand(testSource()))
		if got := tables(); got != "letters,numbers" {
			t.Fatalf("after migrate: tables %q", got)
		}
		wantStatus("up", "up")
		if out := run(migrations.NewMigrateCommand(testSource())); strings.Contains(out, "migrating") {
			t.Fatalf("a second migrate ran something:\n%s", out)
		}

		run(migrations.NewRollbackCommand(testSource()))
		if got := tables(); got != "letters" {
			t.Fatalf("after rollback: tables %q", got)
		}
		wantStatus("up", "down")

		run(migrations.NewRollbackCommand(testSource()), "--target", "0")
		if got := tables(); got != "" {
			t.Fatalf("after rollback --target 0: tables %q", got)
		}
		wantStatus("down", "down")

		run(migrations.NewMigrateCommand(testSource()))
		if got := tables(); got != "letters,numbers" {
			t.Fatalf("after migrating again: tables %q", got)
		}
	})
}

// Ports: Migrations/Command/MigrateCommandTest::testHelp, Migrations/Command/RollbackCommandTest::testHelp
//
// The help says what each command does and lists its options. (The
// plugin's RollbackCommandTest::testHelp asks for the migrate help, so
// both cases check it; the rollback help is checked here as well.)
func TestMigrateAndRollbackHelp(t *testing.T) {
	code, out := runCommand(t, migrations.NewMigrateCommand(testSource()), "--help")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	mustContain(t, out, "Apply migrations to a SQL datasource", "--target", "--date", "--count", "--fake")
	code, out = runCommand(t, migrations.NewRollbackCommand(testSource()), "--help")
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	mustContain(t, out, "Rollback migrations to a specific migration", "--target", "--date", "--count", "--force")
}
