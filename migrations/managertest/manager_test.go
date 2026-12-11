package managertest

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

func newTestIO() (*console.ConsoleIo, *bytes.Buffer, *bytes.Buffer) {
	var out, errBuf bytes.Buffer
	io := console.NewConsoleIo(console.NewConsoleOutput(&out), console.NewConsoleOutput(&errBuf), nil)
	return io, &out, &errBuf
}

func newSqliteAdapter(t *testing.T) *migrations.SqliteAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewSqliteAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

func newMysqlAdapter(t *testing.T) *migrations.MysqlAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "mysql"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewMysqlAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

func newPostgresAdapter(t *testing.T) *migrations.PostgresAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "postgres"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewPostgresAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

// --- Test migrations ---

type MigAlpha struct{ migrations.BaseMigration }

func (m *MigAlpha) Change(ctx context.Context) error {
	return m.Table("alpha_tbl", nil).AddColumn("name", migrations.TypeString, nil).Create(ctx)
}

type MigBeta struct{ migrations.BaseMigration }

func (m *MigBeta) Change(ctx context.Context) error {
	return m.Table("beta_tbl", nil).AddColumn("title", migrations.TypeString, nil).Create(ctx)
}

type MigGamma struct{ migrations.BaseMigration }

func (m *MigGamma) Change(ctx context.Context) error {
	return m.Table("gamma_tbl", nil).AddColumn("body", migrations.TypeText, nil).Create(ctx)
}

type MigInitAndTx struct {
	migrations.BaseMigration
	initCalled bool
	upCalled   bool
	downCalled bool
	inTx       bool
	useTx      bool
}

func (m *MigInitAndTx) UseTransactions() bool { return m.useTx }
func (m *MigInitAndTx) Init(context.Context) error {
	m.initCalled = true
	return nil
}
func (m *MigInitAndTx) Up(ctx context.Context) error {
	m.upCalled = true
	m.inTx = m.Adapter().Connection().InTransaction(ctx)
	return m.Table("init_tx_tbl", nil).AddColumn("v", migrations.TypeString, nil).Create(ctx)
}
func (m *MigInitAndTx) Down(ctx context.Context) error {
	m.downCalled = true
	return m.Table("init_tx_tbl", nil).Drop(ctx)
}

// --- Test seeds ---

type UserSeeder struct {
	migrations.BaseSeed
	initCalled bool
	order      *[]string
}

func (s *UserSeeder) Init(context.Context) error {
	s.initCalled = true
	return nil
}
func (s *UserSeeder) Run(context.Context) error {
	if s.order != nil {
		*s.order = append(*s.order, "UserSeeder")
	}
	return nil
}

type GSeeder struct {
	migrations.BaseSeed
	order *[]string
}

func (s *GSeeder) Dependencies() []string { return []string{"UserSeeder"} }
func (s *GSeeder) Run(context.Context) error {
	if s.order != nil {
		*s.order = append(*s.order, "GSeeder")
	}
	return nil
}

type PostSeeder struct {
	migrations.BaseSeed
	order *[]string
}

func (s *PostSeeder) Dependencies() []string { return []string{"GSeeder"} }
func (s *PostSeeder) Run(context.Context) error {
	if s.order != nil {
		*s.order = append(*s.order, "PostSeeder")
	}
	return nil
}

type UserSeederNotExecuted struct {
	migrations.BaseSeed
	ran bool
}

func (s *UserSeederNotExecuted) ShouldExecute() bool { return false }
func (s *UserSeederNotExecuted) Run(context.Context) error {
	s.ran = true
	return nil
}

// Ports: Migrations/Migration/ManagerTest::testBreakpointsTogglingOperateAsExpected, Migrations/Migration/ManagerTest::testBreakpointWithInvalidVersion, Migrations/Migration/ManagerTest::testInvalidVersionBreakpoint, Migrations/Migration/ManagerTest::testPrintStatusMethodWithBreakpointSet, Migrations/Migration/ManagerTest::testPrintStatusMethodWithMissingMigrationsAndBreakpointSet
func TestManagerBreakpointsAndStatus(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	io, out, _ := newTestIO()

	src := migrations.NewSource().
		Add(20240101000001, &MigAlpha{}).
		Add(20240101000002, &MigBeta{})
	mgr := migrations.NewManager(a, src, io)
	if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}

	// Toggle breakpoint on latest (nil version).
	out.Reset()
	if err := mgr.ToggleBreakpoint(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Breakpoint set for") {
		t.Fatalf("toggle set output = %q", out.String())
	}

	// Status reports Breakpoint=true.
	statuses, err := mgr.Status(ctx)
	if err != nil || len(statuses) != 2 || !statuses[1].Breakpoint {
		t.Fatalf("statuses = (%+v, %v)", statuses, err)
	}

	// Rollback is inhibited by breakpoint unless force=true.
	out.Reset()
	if err := mgr.Rollback(ctx, "0", false, true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Breakpoint reached") {
		t.Fatalf("expected breakpoint warning, got %q", out.String())
	}

	// Invalid version prints warning.
	bad := int64(20990101000000)
	out.Reset()
	if err := mgr.SetBreakpoint(ctx, &bad); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "is not a valid version") {
		t.Fatalf("invalid version output = %q", out.String())
	}

	// Toggle clears it, Set sets it again, RemoveBreakpoints clears all.
	v2 := int64(20240101000002)
	if err := mgr.ToggleBreakpoint(ctx, &v2); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetBreakpoint(ctx, &v2); err != nil {
		t.Fatal(err)
	}
	if err := mgr.UnsetBreakpoint(ctx, &v2); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SetBreakpoint(ctx, &v2); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if err := mgr.RemoveBreakpoints(ctx); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "1 breakpoints cleared.") {
		t.Fatalf("remove breakpoints output = %q", out.String())
	}

	// Missing migration with breakpoint set appears in Status.
	now := time.Now().UTC()
	if err := a.Migrated(ctx, 20240101000099, "GhostMig", migrations.DirectionUp, now, now); err != nil {
		t.Fatal(err)
	}
	if err := a.SetBreakpoint(ctx, 20240101000099); err != nil {
		t.Fatal(err)
	}
	statuses, err = mgr.Status(ctx)
	if err != nil || len(statuses) != 3 || !statuses[2].Missing || !statuses[2].Breakpoint {
		t.Fatalf("missing+breakpoint status = (%+v, %v)", statuses, err)
	}
}

// Ports: Migrations/Migration/ManagerTest::testExecuteSeedWorksAsExpected, Migrations/Migration/ManagerTest::testExecuteASingleSeedWorksAsExpected, Migrations/Migration/ManagerTest::testExecuteANonExistentSeedWorksAsExpected, Migrations/Migration/ManagerTest::testOrderSeeds, Migrations/Migration/ManagerTest::testSeedWillNotBeExecuted, Migrations/Migration/EnvironmentTest::testExecuteSeedInit
func TestManagerSeedsAndDependencyOrder(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	io, out, _ := newTestIO()

	var order []string
	u := &UserSeeder{order: &order}
	g := &GSeeder{order: &order}
	p := &PostSeeder{order: &order}
	skip := &UserSeederNotExecuted{}

	seeds := migrations.NewSeedSource().Add(p).Add(g).Add(u).Add(skip)
	mgr := migrations.NewManager(a, nil, io).SetSeeds(seeds)

	// Dependency ordering puts UserSeeder -> GSeeder -> PostSeeder.
	ordered := mgr.Seeds()
	names := make([]string, len(ordered))
	for i, s := range ordered {
		names[i] = s.Name()
	}
	if names[0] != "UserSeeder" || names[1] != "GSeeder" || names[2] != "PostSeeder" {
		t.Fatalf("ordered seeds = %v, want UserSeeder, GSeeder, PostSeeder first", names)
	}

	// Run all seeds.
	if err := mgr.Seed(ctx, ""); err != nil {
		t.Fatal(err)
	}
	if !u.initCalled {
		t.Fatal("UserSeeder.Init was not called")
	}
	if skip.ran {
		t.Fatal("UserSeederNotExecuted should have been skipped")
	}
	if !strings.Contains(out.String(), "UserSeeder") || !strings.Contains(out.String(), "GSeeder") || !strings.Contains(out.String(), "PostSeeder") || !strings.Contains(out.String(), "skipped") {
		t.Fatalf("seed output = %q", out.String())
	}

	// Single seed.
	out.Reset()
	if err := mgr.Seed(ctx, "UserSeeder"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "UserSeeder") {
		t.Fatalf("single seed output = %q", out.String())
	}

	// Non-existent seed returns ErrSeedNotFound.
	if err := mgr.Seed(ctx, "NonExistentSeeder"); !errors.Is(err, migrations.ErrSeedNotFound) {
		t.Fatalf("missing seed err = %v, want ErrSeedNotFound", err)
	}
}

// Ports: Migrations/Migration/ManagerTest::testRollbackLast, Migrations/Migration/ManagerTest::testRollbackToDateByExecutionTime, Migrations/Migration/ManagerTest::testRollbackToVersionByExecutionTime, Migrations/Migration/ManagerTest::testRollbackToVersionByName
func TestManagerRollbackExecutionOrderAndName(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	io, _, _ := newTestIO()

	src := migrations.NewSource().
		Add(20240101000001, &MigAlpha{}).
		Add(20240101000002, &MigBeta{}).
		Add(20240101000003, &MigGamma{})

	// Apply migrations in non-creation execution order: Beta (Jan 2), Alpha (Jan 3), Gamma (Jan 4).
	a.SetOptions(migrations.Options{"version_order": migrations.VersionOrderExecution})
	cfg := migrations.NewConfig(map[string]any{"version_order": migrations.VersionOrderExecution})
	mgr := migrations.NewManager(a, src, io).SetConfig(cfg)

	t1 := time.Date(2024, 1, 2, 12, 0, 0, 0, time.UTC)
	t2 := time.Date(2024, 1, 3, 12, 0, 0, 0, time.UTC)
	t3 := time.Date(2024, 1, 4, 12, 0, 0, 0, time.UTC)
	if err := a.Migrated(ctx, 20240101000002, "MigBeta", migrations.DirectionUp, t1, t1); err != nil {
		t.Fatal(err)
	}
	if err := a.Migrated(ctx, 20240101000001, "MigAlpha", migrations.DirectionUp, t2, t2); err != nil {
		t.Fatal(err)
	}
	if err := a.Migrated(ctx, 20240101000003, "MigGamma", migrations.DirectionUp, t3, t3); err != nil {
		t.Fatal(err)
	}

	// Rollback last (fake) reverts Gamma (last executed).
	if err := mgr.Rollback(ctx, "", false, true, true); err != nil {
		t.Fatal(err)
	}
	vs, _ := mgr.Versions(ctx)
	if len(vs) != 2 || vs[0] != 20240101000002 || vs[1] != 20240101000001 {
		t.Fatalf("after rollback last = %v", vs)
	}

	// Re-add Gamma, then rollback by date (execution time <= 2024-01-03 00:00:00 keeps only Beta).
	if err := a.Migrated(ctx, 20240101000003, "MigGamma", migrations.DirectionUp, t3, t3); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Rollback(ctx, "20240103000000", false, false, true); err != nil {
		t.Fatal(err)
	}
	vs, _ = mgr.Versions(ctx)
	if len(vs) != 1 || vs[0] != 20240101000002 {
		t.Fatalf("after rollback by exec date = %v, want [20240101000002]", vs)
	}

	// Re-add Alpha + Gamma, rollback by name "MigBeta" keeps only Beta.
	if err := a.Migrated(ctx, 20240101000001, "MigAlpha", migrations.DirectionUp, t2, t2); err != nil {
		t.Fatal(err)
	}
	if err := a.Migrated(ctx, 20240101000003, "MigGamma", migrations.DirectionUp, t3, t3); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Rollback(ctx, "MigBeta", false, true, true); err != nil {
		t.Fatal(err)
	}
	vs, _ = mgr.Versions(ctx)
	if len(vs) != 1 || vs[0] != 20240101000002 {
		t.Fatalf("after rollback by name = %v, want [20240101000002]", vs)
	}
}

// --- Reversible & Postgres migrations for ManagerTest ---

type RevUsers struct{ migrations.BaseMigration }

func (m *RevUsers) Change(ctx context.Context) error {
	if err := m.Table("rev_users", nil).AddColumn("name", migrations.TypeString, nil).Create(ctx); err != nil {
		return err
	}
	return m.Table("rev_logins", nil).
		AddColumn("user_id", migrations.TypeInteger, migrations.Options{"null": false}).
		AddIndex([]string{"user_id"}, nil).
		AddForeignKey([]string{"user_id"}, "rev_users", []string{"id"}, nil).
		Create(ctx)
}

type RevRenameAndAddCol struct{ migrations.BaseMigration }

func (m *RevRenameAndAddCol) Change(ctx context.Context) error {
	if err := m.Table("rev_users", nil).AddColumn("bio", migrations.TypeText, nil).Update(ctx); err != nil {
		return err
	}
	return m.Table("rev_logins", nil).Rename("rev_just_logins").Update(ctx)
}

type RevIndexConflict struct{ migrations.BaseMigration }

func (m *RevIndexConflict) Change(ctx context.Context) error {
	return m.Table("idx_conf_tbl", nil).
		AddColumn("code", migrations.TypeString, nil).
		AddIndex([]string{"code"}, nil).
		Create(ctx)
}

type RevDropColFkIdx struct{ migrations.BaseMigration }

func (m *RevDropColFkIdx) Up(ctx context.Context) error {
	if err := m.Table("t_parent", nil).AddColumn("name", migrations.TypeString, nil).Create(ctx); err != nil {
		return err
	}
	if err := m.Table("t_child", nil).
		AddColumn("parent_id", migrations.TypeInteger, nil).
		AddIndex([]string{"parent_id"}, nil).
		AddForeignKey([]string{"parent_id"}, "t_parent", []string{"id"}, nil).
		Create(ctx); err != nil {
		return err
	}
	return m.Table("t_child", nil).
		DropForeignKey("parent_id").
		RemoveIndex("parent_id").
		RemoveColumn("parent_id").
		Update(ctx)
}
func (m *RevDropColFkIdx) Down(ctx context.Context) error {
	if err := m.Table("t_child", nil).Drop(ctx); err != nil {
		return err
	}
	return m.Table("t_parent", nil).Drop(ctx)
}

type PgFullMig struct{ migrations.BaseMigration }

func (m *PgFullMig) Change(ctx context.Context) error {
	return m.Table("pg_events", nil).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 100}).
		AddColumn("happened_at", migrations.TypeTimestamp, migrations.Options{"timezone": true}).
		AddIndex([]string{"title"}, nil).
		Create(ctx)
}

// Ports: Migrations/Migration/ManagerTest::testReversibleMigrationsWorkAsExpected, Migrations/Migration/ManagerTest::testReversibleMigrationWithIndexConflict, Migrations/Migration/ManagerTest::testReversibleMigrationWithFKConflictOnTableDrop, Migrations/Migration/ManagerTest::testMigrationWithDropColumnAndForeignKeyAndIndex, Migrations/Migration/ManagerTest::testPostgresFullMigration, Migrations/Migration/ManagerTest::testPostgresTimestamptimezone
func TestManagerReversibleAndPostgresMigrations(t *testing.T) {
	ctx := context.Background()
	my := newMysqlAdapter(t)
	io, _, _ := newTestIO()

	src := migrations.NewSource().
		Add(20240201000001, &RevUsers{}).
		Add(20240201000002, &RevRenameAndAddCol{}).
		Add(20240201000003, &RevIndexConflict{}).
		Add(20240201000004, &RevDropColFkIdx{})
	mgr := migrations.NewManager(my, src, io)

	if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := my.HasTable(ctx, "rev_just_logins"); !ok {
		t.Fatal("rev_just_logins missing after migrate")
	}
	if ok, _ := my.HasColumn(ctx, "t_child", "parent_id"); ok {
		t.Fatal("parent_id should have been dropped")
	}
	// Roll back everything cleanly (verifies FK, index, and rename reversals).
	if err := mgr.Rollback(ctx, "0", false, true, false); err != nil {
		t.Fatal(err)
	}
	for _, tbl := range []string{"rev_users", "rev_logins", "rev_just_logins", "idx_conf_tbl", "t_parent", "t_child"} {
		if ok, _ := my.HasTable(ctx, tbl); ok {
			t.Fatalf("table %s still exists after rollback", tbl)
		}
	}

	// PostgreSQL full migration + timestamptimezone.
	pg := newPostgresAdapter(t)
	pgSrc := migrations.NewSource().Add(20240202000001, &PgFullMig{})
	pgMgr := migrations.NewManager(pg, pgSrc, io)
	if err := pgMgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	cols, err := pg.Columns(ctx, "pg_events")
	if err != nil || len(cols) != 3 || !cols[2].IsTimezone() {
		t.Fatalf("pg_events cols = (%+v, %v)", cols, err)
	}
	if err := pgMgr.Rollback(ctx, "0", false, true, false); err != nil {
		t.Fatal(err)
	}
	if ok, _ := pg.HasTable(ctx, "pg_events"); ok {
		t.Fatal("pg_events still exists after rollback")
	}
}

// Ports: Migrations/Migration/EnvironmentTest::testCurrentVersion, Migrations/Migration/EnvironmentTest::testExecutingAMigrationUp, Migrations/Migration/EnvironmentTest::testExecutingAMigrationDown, Migrations/Migration/EnvironmentTest::testExecutingAMigrationWithTransactions, Migrations/Migration/EnvironmentTest::testExecutingAMigrationWithUseTransactions, Migrations/Migration/EnvironmentTest::testExecuteMigrationCallsInit
func TestEnvironmentExecutionAndTransactions(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	io, _, _ := newTestIO()

	mTx := &MigInitAndTx{useTx: true}
	src := migrations.NewSource().Add(20240301000001, mTx)
	mgr := migrations.NewManager(a, src, io)

	cur, err := mgr.CurrentVersion(ctx)
	if err != nil || cur != 0 {
		t.Fatalf("initial CurrentVersion = (%d, %v), want 0", cur, err)
	}
	if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if !mTx.initCalled || !mTx.upCalled || !mTx.inTx {
		t.Fatalf("mTx state = init:%v up:%v inTx:%v", mTx.initCalled, mTx.upCalled, mTx.inTx)
	}
	cur, err = mgr.CurrentVersion(ctx)
	if err != nil || cur != 20240301000001 {
		t.Fatalf("CurrentVersion = (%d, %v)", cur, err)
	}
	if err := mgr.Rollback(ctx, "0", false, true, false); err != nil {
		t.Fatal(err)
	}
	if !mTx.downCalled {
		t.Fatal("Down was not called")
	}

	// Without transactions.
	mNoTx := &MigInitAndTx{useTx: false}
	src2 := migrations.NewSource().Add(20240301000002, mNoTx)
	mgr2 := migrations.NewManager(a, src2, io)
	if err := mgr2.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if mNoTx.inTx {
		t.Fatal("expected InTransaction=false when UseTransactions returns false")
	}
}

// Ports: Migrations/Migration/EnvironmentTest::testExecutingAChangeMigrationUp, Migrations/Migration/EnvironmentTest::testExecutingAChangeMigrationDown, Migrations/Migration/EnvironmentTest::testExecutingAFakeMigration, Migrations/Migration/EnvironmentTest::testSchemaName, Migrations/Migration/EnvironmentTest::testGetAdapter, Migrations/Migration/EnvironmentTest::testGetAdapterWithBadConnectionName
func TestEnvironmentChangeFakeAndAdapterLookup(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	io, _, _ := newTestIO()

	// Change migration up & down + fake migration.
	src := migrations.NewSource().Add(20240302000001, &MigAlpha{})
	mgr := migrations.NewManager(a, src, io)
	if err := mgr.Migrate(ctx, migrations.MigrateOptions{Fake: true}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.HasTable(ctx, "alpha_tbl"); ok {
		t.Fatal("fake migration should not create table")
	}
	if err := mgr.Rollback(ctx, "0", false, true, true); err != nil {
		t.Fatal(err)
	}
	if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.HasTable(ctx, "alpha_tbl"); !ok {
		t.Fatal("change migration up should create table")
	}
	if err := mgr.Rollback(ctx, "0", false, true, false); err != nil {
		t.Fatal(err)
	}
	if ok, _ := a.HasTable(ctx, "alpha_tbl"); ok {
		t.Fatal("change migration down should drop table")
	}

	// SchemaTableName change.
	a.SetSchemaTableName("changelog")
	if a.SchemaTableName() != "changelog" {
		t.Fatalf("SchemaTableName = %q", a.SchemaTableName())
	}

	// Bad connection name via ManagerFactory.
	f := migrations.NewManagerFactory(migrations.Options{"connection": "lolnope"})
	if _, err := f.CreateManager(ctx, io, nil, nil); err == nil {
		t.Fatal("expected error for unknown connection")
	}
}

// Ports: Migrations/Migration/ManagerFactoryTest::testConnection, Migrations/Migration/ManagerFactoryTest::testDsnConnection
func TestManagerFactoryConnectionAndDSN(t *testing.T) {
	ctx := context.Background()
	io, _, _ := newTestIO()

	dsn := testdb.New(t, "sqlite")
	name := "mgr_factory_test"
	cfg, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })

	f := migrations.NewManagerFactory(migrations.Options{"connection": name})
	mgr, err := f.CreateManager(ctx, io, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mgr.Config().Connection() != name {
		t.Fatalf("Connection = %q, want %q", mgr.Config().Connection(), name)
	}

	// DSN connection registers "tmp".
	t.Cleanup(func() { datasource.Drop("tmp") })
	f2 := migrations.NewManagerFactory(migrations.Options{"connection": testdb.New(t, "sqlite")})
	mgr2, err := f2.CreateManager(ctx, io, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if mgr2.Config().Connection() != "tmp" {
		t.Fatalf("DSN connection name = %q, want tmp", mgr2.Config().Connection())
	}
}
