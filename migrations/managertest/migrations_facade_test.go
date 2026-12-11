package managertest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

type FacadeMig1 struct{ migrations.BaseMigration }

func (m *FacadeMig1) Change(ctx context.Context) error {
	return m.Table("numbers", nil).AddColumn("value", migrations.TypeInteger, nil).Create(ctx)
}

type FacadeMig2 struct{ migrations.BaseMigration }

func (m *FacadeMig2) Change(ctx context.Context) error {
	return m.Table("numbers", nil).AddColumn("label", migrations.TypeString, nil).Update(ctx)
}

type FacadeMig3 struct{ migrations.BaseMigration }

func (m *FacadeMig3) Change(ctx context.Context) error {
	return m.Table("numbers", nil).AddIndex([]string{"value"}, nil).Update(ctx)
}

type NumbersSeed struct{ migrations.BaseSeed }

func (s *NumbersSeed) Run(ctx context.Context) error {
	return s.Insert(ctx, "numbers", migrations.Row{"value": 10, "label": "ten"})
}

type CallNumbersSeed struct{ migrations.BaseSeed }

func (s *CallNumbersSeed) Run(ctx context.Context) error {
	return s.Call(ctx, "NumbersSeed")
}

func registerTestConn(t *testing.T, name string) {
	t.Helper()
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
}

func facadeSource() *migrations.Source {
	return migrations.NewSource().
		Add(20150704160200, &FacadeMig1{}).
		Add(20150724233100, &FacadeMig2{}).
		Add(20150826191400, &FacadeMig3{})
}

func facadeSeeds() *migrations.SeedSource {
	return migrations.NewSeedSource().Add(&NumbersSeed{}).Add(&CallNumbersSeed{})
}

// Ports: Migrations/MigrationsTest::testStatus, Migrations/MigrationsTest::testMigrateAndRollback, Migrations/MigrationsTest::testMigrateDateOption, Migrations/MigrationsTest::testMigrateErrors, Migrations/MigrationsTest::testRollbackErrors, Migrations/MigrationsTest::testOverrideOptions
func TestMigrationsFacadeMigrateRollbackStatus(t *testing.T) {
	ctx := context.Background()
	registerTestConn(t, "facade_a")
	registerTestConn(t, "facade_b")

	m := migrations.NewMigrations(migrations.Options{"connection": "facade_a"}, facadeSource(), facadeSeeds())

	// Initial status: all down.
	st, err := m.Status(ctx, nil)
	if err != nil || len(st) != 3 || st[0].Status != "down" {
		t.Fatalf("initial status = (%+v, %v)", st, err)
	}

	// Migrate all and verify status up.
	ok, err := m.Migrate(ctx, nil)
	if err != nil || !ok {
		t.Fatalf("Migrate = (%v, %v)", ok, err)
	}
	st, err = m.Status(ctx, nil)
	if err != nil || st[0].Status != "up" || st[2].Status != "up" {
		t.Fatalf("status after migrate = (%+v, %v)", st, err)
	}

	// Rollback last, then all.
	ok, err = m.Rollback(ctx, nil)
	if err != nil || !ok {
		t.Fatalf("Rollback = (%v, %v)", ok, err)
	}
	st, _ = m.Status(ctx, nil)
	if st[2].Status != "down" || st[1].Status != "up" {
		t.Fatalf("status after rollback last = %+v", st)
	}
	if _, err := m.Rollback(ctx, migrations.Options{"target": "0"}); err != nil {
		t.Fatal(err)
	}

	// Migrate with date option.
	if _, err := m.Migrate(ctx, migrations.Options{"date": "2015-07-25"}); err != nil {
		t.Fatal(err)
	}
	st, _ = m.Status(ctx, nil)
	if st[0].Status != "up" || st[1].Status != "up" || st[2].Status != "down" {
		t.Fatalf("status after date migrate = %+v", st)
	}

	// Override default connection in options.
	stB, err := m.Status(ctx, migrations.Options{"connection": "facade_b"})
	if err != nil || stB[0].Status != "down" {
		t.Fatalf("override connection status = (%+v, %v)", stB, err)
	}

	// Error cases.
	if _, err := m.Migrate(ctx, migrations.Options{"connection": "nonexistent_conn"}); err == nil {
		t.Fatal("expected error for invalid migrate connection")
	}
	if _, err := m.Rollback(ctx, migrations.Options{"connection": "nonexistent_conn"}); err == nil {
		t.Fatal("expected error for invalid rollback connection")
	}
}

// Ports: Migrations/MigrationsTest::testMarkMigratedAll, Migrations/MigrationsTest::testMarkMigratedAllAsVersion, Migrations/MigrationsTest::testMarkMigratedVersion, Migrations/MigrationsTest::testMarkMigratedTarget, Migrations/MigrationsTest::testMarkMigratedTargetExclude, Migrations/MigrationsTest::testMarkMigratedTargetOnly
func TestMigrationsFacadeMarkMigrated(t *testing.T) {
	ctx := context.Background()

	// All (no version/target).
	registerTestConn(t, "mm_all")
	m := migrations.NewMigrations(migrations.Options{"connection": "mm_all"}, facadeSource(), nil)
	if ok, err := m.MarkMigrated(ctx, "", nil); err != nil || !ok {
		t.Fatalf("MarkMigrated all = (%v, %v)", ok, err)
	}
	st, _ := m.Status(ctx, nil)
	if st[0].Status != "up" || st[2].Status != "up" {
		t.Fatalf("mm_all status = %+v", st)
	}

	// All as version ("all").
	registerTestConn(t, "mm_all_ver")
	m2 := migrations.NewMigrations(migrations.Options{"connection": "mm_all_ver"}, facadeSource(), nil)
	if ok, err := m2.MarkMigrated(ctx, "all", nil); err != nil || !ok {
		t.Fatalf("MarkMigrated('all') = (%v, %v)", ok, err)
	}
	st, _ = m2.Status(ctx, nil)
	if st[2].Status != "up" {
		t.Fatalf("mm_all_ver status = %+v", st)
	}

	// Single version arg.
	registerTestConn(t, "mm_ver")
	m3 := migrations.NewMigrations(migrations.Options{"connection": "mm_ver"}, facadeSource(), nil)
	if _, err := m3.MarkMigrated(ctx, "20150724233100", nil); err != nil {
		t.Fatal(err)
	}
	st, _ = m3.Status(ctx, nil)
	if st[0].Status != "down" || st[1].Status != "up" || st[2].Status != "down" {
		t.Fatalf("mm_ver status = %+v", st)
	}

	// Target (inclusive), Target + exclude, Target + only.
	registerTestConn(t, "mm_tgt")
	m4 := migrations.NewMigrations(migrations.Options{"connection": "mm_tgt"}, facadeSource(), nil)
	if _, err := m4.MarkMigrated(ctx, "", migrations.Options{"target": "20150724233100"}); err != nil {
		t.Fatal(err)
	}
	st, _ = m4.Status(ctx, nil)
	if st[0].Status != "up" || st[1].Status != "up" || st[2].Status != "down" {
		t.Fatalf("mm_tgt status = %+v", st)
	}

	registerTestConn(t, "mm_exc")
	m5 := migrations.NewMigrations(migrations.Options{"connection": "mm_exc"}, facadeSource(), nil)
	if _, err := m5.MarkMigrated(ctx, "", migrations.Options{"target": "20150724233100", "exclude": true}); err != nil {
		t.Fatal(err)
	}
	st, _ = m5.Status(ctx, nil)
	if st[0].Status != "up" || st[1].Status != "down" || st[2].Status != "down" {
		t.Fatalf("mm_exc status = %+v", st)
	}

	registerTestConn(t, "mm_only")
	m6 := migrations.NewMigrations(migrations.Options{"connection": "mm_only"}, facadeSource(), nil)
	if _, err := m6.MarkMigrated(ctx, "", migrations.Options{"target": "20150826191400", "only": true}); err != nil {
		t.Fatal(err)
	}
	st, _ = m6.Status(ctx, nil)
	if st[0].Status != "down" || st[1].Status != "down" || st[2].Status != "up" {
		t.Fatalf("mm_only status = %+v", st)
	}
}

// Ports: Migrations/MigrationsTest::testMarkMigratedErrors, Migrations/MigrationsTest::testMarkMigratedTargetError, Migrations/MigrationsTest::testMarkMigratedTargetExcludeOnly, Migrations/MigrationsTest::testSeed, Migrations/MigrationsTest::testSeedCallSeeder, Migrations/MigrationsTest::testSeedOneSeeder
func TestMigrationsFacadeMarkErrorsAndSeeds(t *testing.T) {
	ctx := context.Background()
	registerTestConn(t, "mm_err")
	m := migrations.NewMigrations(migrations.Options{"connection": "mm_err"}, facadeSource(), facadeSeeds())

	if _, err := m.MarkMigrated(ctx, "", migrations.Options{"target": "20150704160610"}); err == nil {
		t.Fatal("expected error for unknown target")
	}
	if _, err := m.MarkMigrated(ctx, "", migrations.Options{"target": "20150704160200", "exclude": true, "only": true}); err == nil {
		t.Fatal("expected error for both exclude and only")
	}
	if _, err := m.MarkMigrated(ctx, "", migrations.Options{"only": true}); err == nil {
		t.Fatal("expected error for only without target")
	}

	// Migrate then seed all, seed one, and seed via Call.
	if _, err := m.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.Seed(ctx, nil); err != nil || !ok {
		t.Fatalf("Seed all = (%v, %v)", ok, err)
	}
	if ok, err := m.Seed(ctx, migrations.Options{"seed": "NumbersSeed"}); err != nil || !ok {
		t.Fatalf("Seed one = (%v, %v)", ok, err)
	}
	if ok, err := m.Seed(ctx, migrations.Options{"seed": "CallNumbersSeed"}); err != nil || !ok {
		t.Fatalf("Seed call = (%v, %v)", ok, err)
	}
}

// Ports: Migrations/MigrationsTest::testSeedOneSeederShortName, Migrations/MigrationsTest::testSeedWrongSeed
func TestMigrationsFacadeSeedShortNameAndWrongSeed(t *testing.T) {
	ctx := context.Background()
	registerTestConn(t, "seed_short")
	m := migrations.NewMigrations(migrations.Options{"connection": "seed_short"}, facadeSource(), facadeSeeds())
	if _, err := m.Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if ok, err := m.Seed(ctx, migrations.Options{"seed": "Numbers"}); err != nil || !ok {
		t.Fatalf("Seed short name = (%v, %v)", ok, err)
	}
	if _, err := m.Seed(ctx, migrations.Options{"seed": "DoesNotExist"}); !errors.Is(err, migrations.ErrSeedNotFound) {
		t.Fatalf("Seed wrong name err = %v, want ErrSeedNotFound", err)
	}
}
