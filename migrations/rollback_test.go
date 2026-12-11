package migrations_test

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/migrations"
)

// TestMigration and TestMigration2 are the plugin's ManagerTest migrations;
// they change nothing.
type TestMigration struct{ migrations.BaseMigration }

func (m *TestMigration) Up(context.Context) error   { return nil }
func (m *TestMigration) Down(context.Context) error { return nil }

type TestMigration2 struct{ migrations.BaseMigration }

func (m *TestMigration2) Up(context.Context) error   { return nil }
func (m *TestMigration2) Down(context.Context) error { return nil }

const (
	testMigrationVersion  = 20120111235330
	testMigration2Version = 20120116183504
)

// loggedAdapter is a real SQLite adapter whose version log is given by the
// test, as ManagerTest stubs the environment's getVersionLog.
type loggedAdapter struct {
	migrations.Adapter
	log []migrations.VersionLogEntry
}

func (a *loggedAdapter) VersionLog(context.Context) ([]migrations.VersionLogEntry, error) {
	return a.log, nil
}

func (a *loggedAdapter) Migrated(context.Context, int64, string, string, time.Time, time.Time) error {
	return nil
}

// logEntry is a row of the stubbed version log.
func logEntry(version int64, name string, breakpoint bool) migrations.VersionLogEntry {
	return migrations.VersionLogEntry{Version: version, MigrationName: name, Breakpoint: breakpoint}
}

var tag = regexp.MustCompile(`</?[a-z]+>`)

// stubManager returns a manager of TestMigration and TestMigration2 over
// log, and a function returning its output without style tags.
func stubManager(t *testing.T, log ...migrations.VersionLogEntry) (*migrations.Manager, func() string) {
	t.Helper()
	source := migrations.NewSource().
		Add(testMigrationVersion, &TestMigration{}).
		Add(testMigration2Version, &TestMigration2{})
	out := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
	adapter := &loggedAdapter{Adapter: sqliteAdapter(t), log: log}
	return migrations.NewManager(adapter, source, io), func() string {
		return strings.TrimSpace(tag.ReplaceAllString(out.Output(), ""))
	}
}

// rollbackCase is one row of the plugin's rollback data providers: the
// version log, the target, and the lines expected (nil: "No migrations to
// rollback" is the last line).
type rollbackCase struct {
	name   string
	log    []migrations.VersionLogEntry
	target string
	want   []string
}

func checkRollback(t *testing.T, output string, want []string) {
	t.Helper()
	if want == nil {
		lines := strings.Split(output, "\n")
		if last := lines[len(lines)-1]; last != "No migrations to rollback" {
			t.Fatalf("the last line should be %q, got:\n%s", "No migrations to rollback", output)
		}
		return
	}
	mustContain(t, output, want...)
}

func twoApplied(firstBreak, lastBreak bool) []migrations.VersionLogEntry {
	return []migrations.VersionLogEntry{
		logEntry(testMigrationVersion, "", firstBreak),
		logEntry(testMigration2Version, "", lastBreak),
	}
}

func withMissingFirst(lastBreak bool) []migrations.VersionLogEntry {
	return append([]migrations.VersionLogEntry{logEntry(20111225000000, "", false)}, twoApplied(false, lastBreak)...)
}

// Rolling back to a version reverts what came after it, stops at a
// breakpoint, and refuses a version that is not a migration: rollback
// undoes schema changes, so it must never revert more than asked.
//
// Ports: Migrations/Migration/ManagerTest::testRollbackToVersion
func TestManagerRollbackToVersion(t *testing.T) {
	reverted2 := []string{"== 20120116183504 TestMigration2: reverted"}
	both := []string{"== 20120111235330 TestMigration: reverted", "== 20120116183504 TestMigration2: reverted"}
	notFound := []string{"Target version (20121225000000) not found"}
	missingNotFound := []string{"Target version (20111225000000) not found"}
	breakpoint := []string{"Breakpoint reached. Further rollbacks inhibited."}
	cases := []rollbackCase{
		{"to one of the versions", twoApplied(false, false), "20120111235330", reverted2},
		{"to the latest version", twoApplied(false, false), "20120116183504", nil},
		{"all versions", twoApplied(false, false), "0", both},
		{"last version", twoApplied(false, false), "", reverted2},
		{"to a non-existing version", twoApplied(false, false), "20121225000000", notFound},
		{"to a missing version", withMissingFirst(false), "20111225000000", missingNotFound},
		{"to one of the versions, breakpoint on first", twoApplied(true, false), "20120111235330", reverted2},
		{"to the latest version, breakpoint on first", twoApplied(true, false), "20120116183504", nil},
		{"all versions, breakpoint on first", twoApplied(true, false), "0", reverted2},
		{"last version, breakpoint on first", twoApplied(true, false), "", reverted2},
		{"to a non-existing version, breakpoint on first", twoApplied(true, false), "20121225000000", notFound},
		{"to one of the versions, breakpoint on last", twoApplied(false, true), "20120111235330", breakpoint},
		{"to the latest version, breakpoint on last", twoApplied(false, true), "20120116183504", nil},
		{"all versions, breakpoint on last", twoApplied(false, true), "0", breakpoint},
		{"last version, breakpoint on last", twoApplied(false, true), "", breakpoint},
		{"to a non-existing version, breakpoint on last", twoApplied(false, true), "20121225000000", notFound},
		{"to a missing version, breakpoint on last", withMissingFirst(true), "20111225000000", missingNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, output := stubManager(t, c.log...)
			if err := m.Rollback(context.Background(), c.target, false, true, false); err != nil {
				t.Fatal(err)
			}
			checkRollback(t, output(), c.want)
		})
	}
}

// A breakpoint stops a rollback so that a migration is not reverted by
// accident; force goes past every breakpoint.
func TestManagerRollbackForceIgnoresBreakpoints(t *testing.T) {
	m, output := stubManager(t, twoApplied(true, true)...)
	if err := m.Rollback(context.Background(), "0", true, true, false); err != nil {
		t.Fatal(err)
	}
	mustContain(t, output(), "== 20120111235330 TestMigration: reverted", "== 20120116183504 TestMigration2: reverted")
	if strings.Contains(output(), "Breakpoint") {
		t.Errorf("force should ignore breakpoints:\n%s", output())
	}
}

// Rolling back to a date reverts the migrations newer than it; a date
// after every migration reverts nothing.
//
// Ports: Migrations/Migration/ManagerTest::testRollbackToDate
func TestManagerRollbackToDate(t *testing.T) {
	reverted2 := []string{"== 20120116183504 TestMigration2: reverted"}
	both := []string{"== 20120111235330 TestMigration: reverted", "== 20120116183504 TestMigration2: reverted"}
	breakpoint := []string{"Breakpoint reached. Further rollbacks inhibited."}
	var cases []rollbackCase
	for _, bp := range []struct {
		name        string
		first, last bool
	}{{"no breakpoints", false, false}, {"breakpoint on first", true, false}, {"breakpoint on last", false, true}, {"breakpoint on all", true, true}} {
		log := twoApplied(bp.first, bp.last)
		between, oldest, before := reverted2, reverted2, both
		if bp.first {
			before = breakpoint
		}
		if bp.last {
			between, oldest, before = breakpoint, breakpoint, breakpoint
		}
		betweenDate, beforeDate := "20120115", "20110115"
		if bp.last {
			betweenDate, beforeDate = "20120115000000", "20110115000000"
		}
		cases = append(cases,
			rollbackCase{"later than all migrations, " + bp.name, log, "20130118000000", nil},
			rollbackCase{"the most recent migration, " + bp.name, log, "20120116183504", nil},
			rollbackCase{"between two migrations, " + bp.name, log, betweenDate, between},
			rollbackCase{"the oldest migration, " + bp.name, log, "20120111235330", oldest},
			rollbackCase{"before all migrations, " + bp.name, log, beforeDate, before},
		)
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, output := stubManager(t, c.log...)
			if err := m.Rollback(context.Background(), c.target, false, false, false); err != nil {
				t.Fatal(err)
			}
			checkRollback(t, output(), c.want)
		})
	}
}

// --count reverts that many of the newest migrations, breakpoints
// permitting.
//
// Ports: Migrations/Migration/ManagerTest::testRollbackByCount
func TestManagerRollbackByCount(t *testing.T) {
	named := func(firstBreak, lastBreak bool) []migrations.VersionLogEntry {
		return []migrations.VersionLogEntry{
			logEntry(testMigrationVersion, "TestMigration", firstBreak),
			logEntry(testMigration2Version, "TestMigration2", lastBreak),
		}
	}
	reverted2 := "== 20120116183504 TestMigration2: reverted"
	cases := []struct {
		name  string
		log   []migrations.VersionLogEntry
		count int
		want  []string
	}{
		{"last 1", named(false, false), 1, []string{reverted2}},
		{"last 2", named(false, false), 2, []string{reverted2, "== 20120111235330 TestMigration: reverted"}},
		{"last 1, breakpoint on first", named(true, false), 1, []string{reverted2}},
		{"last 2, breakpoint on first", named(true, false), 2, []string{reverted2, "Breakpoint reached. Further rollbacks inhibited."}},
		{"last 1, breakpoint on last", named(false, true), 1, nil},
		{"last 2, breakpoint on last", named(false, true), 2, nil},
		{"last 1, breakpoint on all", named(true, true), 1, nil},
		{"last 2, breakpoint on all", named(true, true), 2, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, output := stubManager(t, c.log...)
			if err := m.RollbackByCount(context.Background(), c.count, false, false); err != nil {
				t.Fatal(err)
			}
			checkRollback(t, output(), c.want)
		})
	}
}

// With one migration applied, a plain rollback reverts it (there is no
// earlier version to go back to); with two, only the newer one.
//
// Ports: Migrations/Migration/ManagerTest::testRollbackToVersionWithSingleMigrationDoesNotFail, Migrations/Migration/ManagerTest::testRollbackToVersionWithTwoMigrations
func TestManagerRollbackLastOfOneOrTwo(t *testing.T) {
	m, output := stubManager(t, logEntry(testMigrationVersion, "", false))
	if err := m.Rollback(context.Background(), "", false, true, false); err != nil {
		t.Fatal(err)
	}
	mustContain(t, output(), "== 20120111235330 TestMigration: reverting", "== 20120111235330 TestMigration: reverted")
	if strings.Contains(output(), "No migrations to rollback") {
		t.Errorf("one applied migration can be rolled back:\n%s", output())
	}

	m, output = stubManager(t, twoApplied(false, false)...)
	if err := m.Rollback(context.Background(), "", false, true, false); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(output(), "TestMigration: reverting") {
		t.Errorf("only the last migration should be reverted:\n%s", output())
	}
}

// A target may be the name of an applied migration.
func TestManagerRollbackToName(t *testing.T) {
	log := []migrations.VersionLogEntry{
		logEntry(testMigrationVersion, "TestMigration", false),
		logEntry(testMigration2Version, "TestMigration2", false),
	}
	m, output := stubManager(t, log...)
	if err := m.Rollback(context.Background(), "TestMigration", false, true, false); err != nil {
		t.Fatal(err)
	}
	mustContain(t, output(), "== 20120116183504 TestMigration2: reverted")

	m, output = stubManager(t, log...)
	if err := m.Rollback(context.Background(), "Nope", false, true, false); err != nil {
		t.Fatal(err)
	}
	mustContain(t, output(), "No migration found with name (Nope)")
}

// The status lists every migration as up or down, in version order, with
// the applied versions whose migration is gone marked missing; it is how
// an operator sees what a deploy will run.
//
// Ports: Migrations/Migration/ManagerTest::testPrintStatusMethod, Migrations/Migration/ManagerTest::testPrintStatusMethodWithNoMigrations, Migrations/Migration/ManagerTest::testPrintStatusMethodWithMissingMigrations, Migrations/Migration/ManagerTest::testPrintStatusMethodWithDownMigrations, Migrations/Migration/ManagerTest::testPrintStatusMethodWithMissingAndDownMigrations, Migrations/Migration/ManagerTest::testPrintStatusMethodWithMissingLastMigration
func TestManagerStatus(t *testing.T) {
	up1 := migrations.MigrationStatus{Status: "up", ID: testMigrationVersion, Name: "TestMigration"}
	up2 := migrations.MigrationStatus{Status: "up", ID: testMigration2Version, Name: "TestMigration2"}
	down1 := migrations.MigrationStatus{Status: "down", ID: testMigrationVersion, Name: "TestMigration"}
	down2 := migrations.MigrationStatus{Status: "down", ID: testMigration2Version, Name: "TestMigration2"}
	cases := []struct {
		name string
		log  []migrations.VersionLogEntry
		want []migrations.MigrationStatus
	}{
		{"all up", twoApplied(false, false), []migrations.MigrationStatus{up1, up2}},
		{"missing", []migrations.VersionLogEntry{logEntry(20120103083300, "", false), logEntry(20120815145812, "Example", false)}, []migrations.MigrationStatus{
			{Status: "up", ID: 20120103083300, Missing: true}, down1, down2,
			{Status: "up", ID: 20120815145812, Name: "Example", Missing: true},
		}},
		{"missing last", []migrations.VersionLogEntry{logEntry(testMigrationVersion, "", false), logEntry(testMigration2Version, "", false), logEntry(20120120145114, "Example", false)}, []migrations.MigrationStatus{
			up1, up2, {Status: "up", ID: 20120120145114, Name: "Example", Missing: true},
		}},
		{"down", []migrations.VersionLogEntry{logEntry(testMigrationVersion, "", false)}, []migrations.MigrationStatus{up1, down2}},
		{"missing and down", []migrations.VersionLogEntry{logEntry(20120103083300, "", false), logEntry(testMigrationVersion, "", false)}, []migrations.MigrationStatus{
			{Status: "up", ID: 20120103083300, Missing: true}, up1, down2,
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, _ := stubManager(t, c.log...)
			got, err := m.Status(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !equalStatus(got, c.want) {
				t.Fatalf("status:\n got %+v\nwant %+v", got, c.want)
			}
		})
	}

	out := consoletest.NewStubOutput()
	empty := migrations.NewManager(sqliteAdapter(t), migrations.NewSource(), console.NewConsoleIo(out, out, consoletest.NewStubInput()))
	got, err := empty.Status(context.Background())
	if err != nil || len(got) != 0 {
		t.Fatalf("no migrations, no status: %v, %v", got, err)
	}
}

func equalStatus(a, b []migrations.MigrationStatus) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// The JSON status has status, id and name, and no missing marker.
//
// Ports: Migrations/Migration/ManagerTest::testPrintStatusMethodJsonFormat
func TestMigrationStatusJSON(t *testing.T) {
	data, err := json.Marshal([]migrations.MigrationStatus{{Status: "up", ID: testMigrationVersion, Name: "TestMigration", Missing: true}})
	if err != nil {
		t.Fatal(err)
	}
	if want := `[{"status":"up","id":20120111235330,"name":"TestMigration"}]`; string(data) != want {
		t.Fatalf("got %s, want %s", data, want)
	}
}

// A Change migration is reverted by recording what it does and undoing
// it backwards: creating a table is undone by dropping it.
//
// Ports: Migrations/Db/Adapter/RecordingAdapterTest::testRecordingAdapterCanInvertCreateTable
func TestRecordingAdapterInvertsCreateTable(t *testing.T) {
	ctx := context.Background()
	real := sqliteAdapter(t)
	recorder := migrations.NewRecordingAdapter(real)
	if err := migrations.NewTable("atable", nil, recorder).AddColumn("column1", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if exists, _ := real.HasTable(ctx, "atable"); exists {
		t.Fatal("a recorder must not create the table")
	}
	commands, err := recorder.InvertedCommands()
	if err != nil {
		t.Fatal(err)
	}
	if len(commands) != 1 || commands[0].Kind != migrations.ActionDropTable || commands[0].Table.Name() != "atable" {
		t.Fatalf("inverted commands: %+v", commands)
	}

	if err := migrations.NewTable("atable", nil, real).AddColumn("column1", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := recorder.ExecuteInvertedCommands(ctx); err != nil {
		t.Fatal(err)
	}
	if exists, _ := real.HasTable(ctx, "atable"); exists {
		t.Fatal("executing the inverted commands should drop the table")
	}
}

// Dropping a table cannot be undone, so reverting a Change that drops one
// fails before anything runs.
//
// Ports: Migrations/Db/Adapter/RecordingAdapterTest::testGetInvertedCommandsThrowsExceptionForIrreversibleCommand
func TestRecordingAdapterRejectsIrreversibleCommands(t *testing.T) {
	ctx := context.Background()
	recorder := migrations.NewRecordingAdapter(sqliteAdapter(t))
	if err := migrations.NewTable("atable", nil, recorder).Drop(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := recorder.InvertedCommands()
	if !errors.Is(err, migrations.ErrIrreversibleMigration) || !strings.Contains(err.Error(), `cannot reverse a "DropTable" command`) {
		t.Fatalf("got %v", err)
	}
}

// TargetFromDate pads a short date and rejects anything else.
//
// Ports: Migrations/Command/RollbackCommandTest::testDateOptionInvalidFormat, Migrations/Command/RollbackCommandTest::testDateOptionNoMigration
func TestTargetFromDate(t *testing.T) {
	for in, want := range map[string]string{
		"2024":           "20240101000000",
		"202403":         "20240301000000",
		"20240309":       "20240309000000",
		"2024030922":     "20240309220000",
		"202403092236":   "20240309223600",
		"20240309223601": "20240309223601",
		"202313":         "20240101000000",
	} {
		got, err := migrations.TargetFromDate(in)
		if err != nil || got != want {
			t.Errorf("TargetFromDate(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"20001", "2000-01-01", "", "abcd", "2024030", "202403092236011"} {
		if _, err := migrations.TargetFromDate(in); !errors.Is(err, migrations.ErrInvalidArgument) {
			t.Errorf("TargetFromDate(%q) should be invalid, got %v", in, err)
		}
	}
}
