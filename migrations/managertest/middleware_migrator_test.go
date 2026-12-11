package managertest

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Middleware/PendingMigrationsMiddlewareTest::testAppMigrationsFail, Migrations/Middleware/PendingMigrationsMiddlewareTest::testAppMigrationsSuccess, Migrations/Middleware/PendingMigrationsMiddlewareTest::testAppAndPluginsMigrationsFail, Migrations/Middleware/PendingMigrationsMiddlewareTest::testAppAndPluginsMigrationsSuccess
func TestPendingMigrationsMiddleware(t *testing.T) {
	ctx := context.Background()
	registerTestConn(t, "mw_db")

	origDebug := core.AppConfig().Read("debug")
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", origDebug) })
	_ = core.AppConfig().Write("debug", true)

	blogSrc := migrations.NewSource().Add(20240601000001, &MigGamma{})
	appSrc := migrations.NewSource().
		Add(20240101000001, &MigAlpha{}).
		AddPlugin("Blog", blogSrc)

	next := cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/articles", nil))

	// App migrations pending -> 503 error.
	mwApp := migrations.NewPendingMigrationsMiddleware(migrations.PendingMigrationsConfig{
		Connection: "mw_db",
		Source:     appSrc,
	})
	_, err := mwApp.Process(req, next)
	var pendErr *migrations.PendingMigrationsError
	if !errors.As(err, &pendErr) || pendErr.StatusCode() != http.StatusServiceUnavailable || !strings.Contains(pendErr.Error(), "bin/cake migrations migrate") {
		t.Fatalf("expected 503 PendingMigrationsError for app, got %v", err)
	}

	// Skip query param bypasses middleware check.
	skipReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/articles?skip-middleware-check=1", nil))
	if resp, err := mwApp.Process(skipReq, next); err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("skip query param failed: (%v, %v)", resp, err)
	}

	// App + plugin both pending -> 503 mentioning both.
	mwBoth := migrations.NewPendingMigrationsMiddleware(migrations.PendingMigrationsConfig{
		Connection: "mw_db",
		Source:     appSrc,
		Plugins:    []string{"Blog"},
	})
	_, err = mwBoth.Process(req, next)
	if !errors.As(err, &pendErr) || !strings.Contains(pendErr.Error(), "app, Blog") || !strings.Contains(pendErr.Error(), "-p Blog") {
		t.Fatalf("expected 503 for app and Blog, got %v", err)
	}

	// Migrate app -> app-only middleware succeeds, app+plugin still fails for Blog.
	fac := migrations.NewMigrations(migrations.Options{"connection": "mw_db"}, appSrc, nil)
	if _, err := fac.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if resp, err := mwApp.Process(req, next); err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("app migrated middleware failed: (%v, %v)", resp, err)
	}
	_, err = mwBoth.Process(req, next)
	if !errors.As(err, &pendErr) || !strings.Contains(pendErr.Error(), "Blog") {
		t.Fatalf("expected 503 for Blog only, got %v", err)
	}

	// Migrate Blog plugin -> app+plugin middleware succeeds.
	if _, err := fac.Migrate(ctx, migrations.Options{"plugin": "Blog"}); err != nil {
		t.Fatal(err)
	}
	if resp, err := mwBoth.Process(req, next); err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("app+plugin migrated middleware failed: (%v, %v)", resp, err)
	}
}

type MigSeedData struct{ migrations.BaseMigration }

func (m *MigSeedData) Change(ctx context.Context) error {
	return m.Table("seeded_tbl", nil).
		AddColumn("name", migrations.TypeString, nil).
		Insert(migrations.Row{"name": "initial"}).
		Create(ctx)
}

type MigExtraTbl struct{ migrations.BaseMigration }

func (m *MigExtraTbl) Change(ctx context.Context) error {
	return m.Table("extra_tbl", nil).AddColumn("val", migrations.TypeString, nil).Create(ctx)
}

func connAdapter(t *testing.T, connName string) migrations.Adapter {
	t.Helper()
	c, err := datasource.Get(connName)
	if err != nil {
		t.Fatal(err)
	}
	a, err := migrations.NewAdapter(c.(*database.Connection), "")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Ports: Migrations/TestSuite/MigratorTest::testMigrateDropTruncate, Migrations/TestSuite/MigratorTest::testMigrateDropNoTruncate, Migrations/TestSuite/MigratorTest::testTruncateAfterMigrations, Migrations/TestSuite/MigratorTest::testMigrateSkipTables, Migrations/TestSuite/MigratorTest::testRunManyDropTruncate, Migrations/TestSuite/MigratorTest::testRunManyMultipleSkip
func TestMigratorRunTruncateSkipAndRunMany(t *testing.T) {
	ctx := context.Background()

	// Run with truncateTables=true drops and truncates seeded rows.
	registerTestConn(t, "migr_1")
	src1 := migrations.NewSource().Add(20240101000001, &MigSeedData{})
	migr1 := migrations.NewMigrator(src1)
	if err := migr1.Run(ctx, migrations.MigratorSet{Connection: "migr_1"}, true); err != nil {
		t.Fatal(err)
	}
	a1 := connAdapter(t, "migr_1")
	rows, err := a1.FetchAll(ctx, "SELECT * FROM seeded_tbl")
	if err != nil || len(rows) != 0 {
		t.Fatalf("truncate=true left rows: (%+v, %v)", rows, err)
	}

	// Run with truncateTables=false keeps seeded rows, then Truncate clears them.
	registerTestConn(t, "migr_2")
	migr2 := migrations.NewMigrator(src1)
	if err := migr2.Run(ctx, migrations.MigratorSet{Connection: "migr_2"}, false); err != nil {
		t.Fatal(err)
	}
	a2 := connAdapter(t, "migr_2")
	rows, err = a2.FetchAll(ctx, "SELECT * FROM seeded_tbl")
	if err != nil || len(rows) != 1 {
		t.Fatalf("truncate=false rows = (%+v, %v), want 1", rows, err)
	}
	if err := migr2.Truncate(ctx, "migr_2", nil); err != nil {
		t.Fatal(err)
	}
	rows, err = a2.FetchAll(ctx, "SELECT * FROM seeded_tbl")
	if err != nil || len(rows) != 0 {
		t.Fatalf("after Truncate rows = (%+v, %v), want 0", rows, err)
	}

	// Skip tables preserves an external table and its rows.
	registerTestConn(t, "migr_skip")
	aSkip := connAdapter(t, "migr_skip")
	if err := migrations.NewTable("keep_me", nil, aSkip).AddColumn("v", migrations.TypeString, nil).Insert(migrations.Row{"v": "stay"}).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewMigrator(src1).Run(ctx, migrations.MigratorSet{Connection: "migr_skip", Skip: []string{"keep_*"}}, true); err != nil {
		t.Fatal(err)
	}
	rows, err = aSkip.FetchAll(ctx, "SELECT * FROM keep_me")
	if err != nil || len(rows) != 1 {
		t.Fatalf("skipped table rows = (%+v, %v), want 1", rows, err)
	}

	// RunMany across two sets with skip patterns.
	registerTestConn(t, "migr_many")
	aMany := connAdapter(t, "migr_many")
	if err := migrations.NewTable("keep_a", nil, aMany).AddColumn("v", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("keep_b", nil, aMany).AddColumn("v", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	plugSrc := migrations.NewSource().Add(20240201000001, &MigExtraTbl{})
	combined := migrations.NewSource().Add(20240101000001, &MigSeedData{}).AddPlugin("Extra", plugSrc)
	if err := migrations.NewMigrator(combined).RunMany(ctx, []migrations.MigratorSet{
		{Connection: "migr_many", Skip: []string{"keep_a"}},
		{Connection: "migr_many", Plugin: "Extra", Skip: []string{"keep_b"}},
	}, true); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"seeded_tbl", "extra_tbl", "keep_a", "keep_b"} {
		if ok, _ := aMany.HasTable(ctx, tbl); !ok {
			t.Fatalf("table %s missing after RunMany", tbl)
		}
	}
}

// Ports: Migrations/TestSuite/MigratorTest::testDropMigrationsIfDownMigrations, Migrations/TestSuite/MigratorTest::testDropMigrationsIfMissingMigrations, Migrations/TestSuite/MigratorTest::testSkipMigrationDroppingIfOnlyUpMigrations, Migrations/TestSuite/MigratorTest::testSkipMigrationDroppingIfOnlyUpMigrationsWithTwoSetsOfMigrations
func TestMigratorDropDecisionLogic(t *testing.T) {
	ctx := context.Background()
	registerTestConn(t, "migr_drop")
	a := connAdapter(t, "migr_drop")

	plugSrc := migrations.NewSource().Add(20240201000001, &MigExtraTbl{})
	src := migrations.NewSource().Add(20240101000001, &MigAlpha{}).AddPlugin("Extra", plugSrc)
	migr := migrations.NewMigrator(src)

	// First run: migrations are down -> drops & applies.
	if err := migr.RunMany(ctx, []migrations.MigratorSet{
		{Connection: "migr_drop"},
		{Connection: "migr_drop", Plugin: "Extra"},
	}, false); err != nil {
		t.Fatal(err)
	}

	// Create a canary table; since all migrations are up (and none missing),
	// running again must NOT drop tables, so canary survives!
	if err := migrations.NewTable("canary", nil, a).AddColumn("v", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migr.RunMany(ctx, []migrations.MigratorSet{
		{Connection: "migr_drop"},
		{Connection: "migr_drop", Plugin: "Extra"},
	}, false); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.HasTable(ctx, "canary"); !ok {
		t.Fatal("canary table was dropped even though all migrations were already up")
	}

	// Insert a missing migration version into phinxlog -> next Run MUST drop canary!
	now := time.Now().UTC()
	if err := a.Migrated(ctx, 20240999000001, "MissingMig", migrations.DirectionUp, now, now); err != nil {
		t.Fatal(err)
	}
	if err := migr.Run(ctx, migrations.MigratorSet{Connection: "migr_drop"}, false); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.HasTable(ctx, "canary"); ok {
		t.Fatal("canary table should have been dropped due to missing migration")
	}
}
