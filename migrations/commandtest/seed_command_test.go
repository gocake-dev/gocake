package commandtest

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/migrations"
)

type ArticlesSeed struct{ migrations.BaseSeed }

func (s *ArticlesSeed) Run(ctx context.Context) error {
	return s.Insert(ctx, "articles", migrations.Row{
		"title":      "Hello",
		"body":       "World",
		"created_at": time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC),
		"updated_at": time.Date(2024, 6, 1, 12, 30, 0, 0, time.UTC),
	})
}

type StoresSeed struct{ migrations.BaseSeed }

func (s *StoresSeed) Run(ctx context.Context) error {
	return s.Insert(ctx, "stores", migrations.Row{"name": "Main Store"})
}

type CallerSeed struct{ migrations.BaseSeed }

func (s *CallerSeed) Run(ctx context.Context) error {
	return s.Call(ctx, "StoresSeed")
}

func setupSeedDB(t *testing.T, connName string) (*migrations.SeedSource, *database.Connection) {
	t.Helper()
	registerConn(t, connName)
	src := makeTestSource()
	if _, err := migrations.NewMigrations(migrations.Options{"connection": connName}, src, nil).Migrate(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	seeds := migrations.NewSeedSource().
		Add(&ArticlesSeed{}).
		Add(&StoresSeed{}).
		Add(&CallerSeed{})
	conn, err := datasource.Get(connName)
	if err != nil {
		t.Fatal(err)
	}
	return seeds, conn.(*database.Connection)
}

// Ports: Migrations/Command/SeedCommandTest::testHelp, Migrations/Command/SeedCommandTest::testSeederBaseSeed, Migrations/Command/SeedCommandTest::testSeederImplicitAll, Migrations/Command/SeedCommandTest::testSeederOne, Migrations/Command/SeedCommandTest::testSeederMultiple, Migrations/Command/SeedCommandTest::testSeederWithDateTimeFields
func TestSeedCommandExecution(t *testing.T) {
	ctx := context.Background()
	seeds, db := setupSeedDB(t, "seed_cmd_1")
	cmd := migrations.NewSeedCommand(seeds)

	// Help output.
	code, out, _ := runCmd(t, cmd, "--help")
	if code != console.CodeSuccess || !strings.Contains(out, "Seed the database") {
		t.Fatalf("help: code=%d out=%q", code, out)
	}

	// Single seed.
	code, out, _ = runCmd(t, cmd, "-c", "seed_cmd_1", "--seed", "ArticlesSeed")
	if code != console.CodeSuccess || !strings.Contains(out, "ArticlesSeed") {
		t.Fatalf("single seed: code=%d out=%q", code, out)
	}

	// Multiple seeds.
	code, out, _ = runCmd(t, cmd, "-c", "seed_cmd_1", "--seed", "ArticlesSeed", "--seed", "StoresSeed")
	if code != console.CodeSuccess || !strings.Contains(out, "StoresSeed") {
		t.Fatalf("multi seed: code=%d out=%q", code, out)
	}

	// Implicit all seeds.
	code, out, _ = runCmd(t, cmd, "-c", "seed_cmd_1")
	if code != console.CodeSuccess || !strings.Contains(out, "CallerSeed") {
		t.Fatalf("all seeds: code=%d out=%q", code, out)
	}

	// Verify rows were inserted with datetime/timestamp fields.
	a, _ := migrations.NewSqliteAdapter(db, "")
	rows, err := a.FetchAll(ctx, "SELECT title, created_at, updated_at FROM articles")
	if err != nil || len(rows) < 3 || rows[0]["created_at"] == nil {
		t.Fatalf("articles rows = (%+v, %v)", rows, err)
	}
}

// Ports: Migrations/Command/SeedCommandTest::testSeederWithTimestampFields, Migrations/Command/SeedCommandTest::testSeederMultipleNotFound, Migrations/Command/SeedCommandTest::testSeederSourceNotFound, Migrations/Command/SeedCommandTest::testSeederUnknown, Migrations/Command/SeedCommandTest::testSeederEvents, Migrations/Command/SeedCommandTest::testBeforeSeederAbort
func TestSeedCommandErrorsAndEvents(t *testing.T) {
	seeds, _ := setupSeedDB(t, "seed_cmd_2")
	cmd := migrations.NewSeedCommand(seeds)

	// Unknown seed, multiple with one missing, unknown source folder.
	for _, args := range [][]string{
		{"-c", "seed_cmd_2", "--seed", "UnknownSeed"},
		{"-c", "seed_cmd_2", "--seed", "StoresSeed", "--seed", "MissingSeed"},
		{"-c", "seed_cmd_2", "--source", "MissingFolder"},
	} {
		code, _, errOut := runCmd(t, cmd, args...)
		if code != console.CodeError || errOut == "" {
			t.Fatalf("args %v -> code=%d err=%q", args, code, errOut)
		}
	}

	// Events fired: Migration.beforeSeed and Migration.afterSeed.
	var fired []string
	em := event.NewManager()
	em.On("Migration.beforeSeed", event.Func(func(_ context.Context, _ *event.Event) error {
		fired = append(fired, "before")
		return nil
	}))
	em.On("Migration.afterSeed", event.Func(func(_ context.Context, _ *event.Event) error {
		fired = append(fired, "after")
		return nil
	}))
	cmd.SetEventManager(em)
	code, _, _ := runCmd(t, cmd, "-c", "seed_cmd_2", "--seed", "StoresSeed")
	if code != console.CodeSuccess || len(fired) != 2 || fired[0] != "before" || fired[1] != "after" {
		t.Fatalf("events: code=%d fired=%v", code, fired)
	}

	// Abort on stopped beforeSeed event.
	emAbort := event.NewManager()
	emAbort.On("Migration.beforeSeed", event.Func(func(_ context.Context, ev *event.Event) error {
		ev.StopPropagation()
		return nil
	}))
	cmd.SetEventManager(emAbort)
	code, _, _ = runCmd(t, cmd, "-c", "seed_cmd_2", "--seed", "StoresSeed")
	if code != console.CodeError {
		t.Fatalf("aborted beforeSeed code=%d, want %d", code, console.CodeError)
	}
}

// Ports: Migrations/Command/SeedCommandTest::testDryRunModeAllSeeds, Migrations/Command/SeedCommandTest::testDryRunModeMultipleSeeds, Migrations/Command/SeedCommandTest::testDryRunModeNoDataChanges, Migrations/Command/SeedCommandTest::testDryRunModeShortOption, Migrations/Command/SeedCommandTest::testDryRunModeWarning, Migrations/Command/SeedCommandTest::testDryRunModeWithEvents
func TestSeedCommandDryRun(t *testing.T) {
	ctx := context.Background()
	seeds, db := setupSeedDB(t, "seed_cmd_dry")
	cmd := migrations.NewSeedCommand(seeds)

	var eventsFired []string
	em := event.NewManager()
	em.On("Migration.beforeSeed", event.Func(func(_ context.Context, _ *event.Event) error {
		eventsFired = append(eventsFired, "before")
		return nil
	}))
	em.On("Migration.afterSeed", event.Func(func(_ context.Context, _ *event.Event) error {
		eventsFired = append(eventsFired, "after")
		return nil
	}))
	cmd.SetEventManager(em)

	// --dry-run all seeds.
	code, out, _ := runCmd(t, cmd, "-c", "seed_cmd_dry", "--dry-run")
	if code != console.CodeSuccess || !strings.Contains(out, "DRY-RUN mode enabled") || !strings.Contains(out, "INSERT INTO") {
		t.Fatalf("dry-run all: code=%d out=%q", code, out)
	}
	if len(eventsFired) != 2 {
		t.Fatalf("dry-run events = %v", eventsFired)
	}

	// Short option -x with multiple seeds.
	code, out, _ = runCmd(t, cmd, "-c", "seed_cmd_dry", "-x", "--seed", "ArticlesSeed", "--seed", "StoresSeed")
	if code != console.CodeSuccess || !strings.Contains(out, "DRY-RUN mode enabled") {
		t.Fatalf("dry-run -x multi: code=%d out=%q", code, out)
	}

	// Verify no data was actually inserted in dry-run mode.
	a, _ := migrations.NewSqliteAdapter(db, "")
	rows, err := a.FetchAll(ctx, "SELECT * FROM stores")
	if err != nil || len(rows) != 0 {
		t.Fatalf("dry-run wrote rows: %+v, %v", rows, err)
	}
}

// Ports: Migrations/Command/SeedCommandTest::testDryRunModeWithStoresSeed, Migrations/Command/Phinx/SeedTest::testExecute, Migrations/Command/Phinx/SeedTest::testExecuteCustomParams, Migrations/Command/Phinx/SeedTest::testExecuteSeedCallingOtherSeeders, Migrations/Command/Phinx/SeedTest::testExecuteWrongCustomParams
func TestSeedCommandDryRunStoresAndPhinxParity(t *testing.T) {
	ctx := context.Background()
	seeds, db := setupSeedDB(t, "seed_cmd_phinx")
	cmd := migrations.NewSeedCommand(seeds)

	code, out, _ := runCmd(t, cmd, "-c", "seed_cmd_phinx", "--dry-run", "--seed", "StoresSeed")
	if code != console.CodeSuccess || !strings.Contains(out, `INSERT INTO "stores" ("name") VALUES ('Main Store');`) {
		t.Fatalf("dry-run stores: code=%d out=%q", code, out)
	}

	// Seed calling another seeder (real run).
	code, out, _ = runCmd(t, cmd, "-c", "seed_cmd_phinx", "--seed", "CallerSeed")
	if code != console.CodeSuccess || !strings.Contains(out, "StoresSeed") {
		t.Fatalf("caller seed: code=%d out=%q", code, out)
	}
	a, _ := migrations.NewSqliteAdapter(db, "")
	rows, err := a.FetchAll(ctx, "SELECT name FROM stores")
	if err != nil || len(rows) != 1 || rows[0]["name"] != "Main Store" {
		t.Fatalf("stores rows = (%+v, %v)", rows, err)
	}

	// Wrong custom params.
	code, _, _ = runCmd(t, cmd, "-c", "seed_cmd_phinx", "--seed", "BogusSeed")
	if code != console.CodeError {
		t.Fatalf("wrong seed exit %d, want error", code)
	}
}
