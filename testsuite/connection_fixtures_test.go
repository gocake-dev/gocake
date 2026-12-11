package testsuite_test

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/testsuite"
)

type queryCaptureHandler struct {
	mu      sync.Mutex
	queries []string
}

func (h *queryCaptureHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *queryCaptureHandler) WithAttrs([]slog.Attr) slog.Handler       { return h }
func (h *queryCaptureHandler) WithGroup(string) slog.Handler            { return h }
func (h *queryCaptureHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "query" {
			h.queries = append(h.queries, a.Value.String())
		}
		return true
	})
	return nil
}

func (h *queryCaptureHandler) list() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.queries)
}

type txRequiredDriver struct {
	database.Driver
}

func (d txRequiredDriver) Supports(f database.DriverFeature, version string) bool {
	if f == database.FeatureDisableConstraintWithoutTransaction {
		return false
	}
	return d.Driver.Supports(f, version)
}

var registerTxDriverOnce sync.Once

func ensureTxRequiredDriver() {
	registerTxDriverOnce.Do(func() {
		database.RegisterDriver("TestSuiteTxRequired", func(cfg map[string]any) (database.Driver, error) {
			base, err := database.NewDriver("Sqlite", cfg)
			if err != nil {
				return nil, err
			}
			return txRequiredDriver{Driver: base}, nil
		})
	})
}

func openTempSQLite(t *testing.T, name string) *database.Connection {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".sqlite")
	conn, err := database.Open(name, "sqlite:///"+path)
	if err != nil {
		t.Fatalf("database.Open(%s): %v", name, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func registerTestConn(t *testing.T, name string) *database.Connection {
	t.Helper()
	conn := openTempSQLite(t, name)
	datasource.Drop(name)
	if err := datasource.SetConnection(name, conn); err != nil {
		t.Fatalf("SetConnection(%s): %v", name, err)
	}
	t.Cleanup(func() {
		datasource.Drop(name)
		datasource.DropAlias(name)
	})
	return conn
}

func countRows(t *testing.T, ctx context.Context, conn *database.Connection, table string) int {
	t.Helper()
	stmt, err := conn.Query(ctx, "SELECT COUNT(*) FROM "+conn.QuoteIdentifier(table))
	if err != nil {
		t.Fatalf("countRows(%s): %v", table, err)
	}
	defer func() { _ = stmt.Close() }()
	var n int
	if stmt.Next() {
		if err := stmt.Scan(&n); err != nil {
			t.Fatalf("scan count: %v", err)
		}
	}
	return n
}

// TestConnectionHelperAliases verifies test connection aliasing for default and non-default connections.
// Ports: TestSuite/ConnectionHelperTest::testAliasConnections, TestSuite/ConnectionHelperTest::testAliasNonDefaultConnections, TestSuite/ConnectionHelperTest::testAliasNoTestClass, TestSuite/ConnectionHelperTest::testAliasNonDefaultConnectionWithTestConnection
func TestConnectionHelperAliases(t *testing.T) {
	ch := testsuite.NewConnectionHelper()

	testConn := registerTestConn(t, "test")
	t.Cleanup(func() {
		datasource.DropAlias("default")
		datasource.DropAlias("something")
		datasource.DropAlias("only_prod")
	})

	datasource.DropAlias("default")
	ch.AddTestAliases()
	defGot, err := datasource.Get("default")
	if err != nil || defGot != testConn {
		t.Fatalf("expected default to alias test, got %v err=%v", defGot, err)
	}

	// Non-default test_something aliases to something.
	testSomething := registerTestConn(t, "test_something")
	ch.AddTestAliases()
	gotSomething, err := datasource.Get("something")
	if err != nil || gotSomething != testSomething {
		t.Fatalf("expected something to alias test_something, got %v err=%v", gotSomething, err)
	}

	// Non-default connection with no test_ counterpart fails when resolved.
	_ = registerTestConn(t, "only_prod")
	ch.AddTestAliases()
	if _, err := datasource.Get("only_prod"); !errors.Is(err, datasource.ErrMissingConfig) {
		t.Fatalf("expected ErrMissingConfig when test_only_prod is absent, got %v", err)
	}

	// Both something and test_something configured -> both resolve to test_something.
	_ = registerTestConn(t, "both")
	testBoth := registerTestConn(t, "test_both")
	t.Cleanup(func() { datasource.DropAlias("both") })
	ch.AddTestAliases()
	gotBoth, err := datasource.Get("both")
	if err != nil || gotBoth != testBoth {
		t.Fatalf("expected both to resolve to test_both, got %v err=%v", gotBoth, err)
	}
}

// TestConnectionHelperQueryLoggingAndConstraints verifies query logging activation and driver-aware constraint deferral.
// Ports: TestSuite/ConnectionHelperTest::testEnableQueryLogging, TestSuite/ConnectionHelperTest::testRunWithoutConstraintsSkipsTransactionWhenDriverSupportsIt, TestSuite/ConnectionHelperTest::testRunWithoutConstraintsWrapsInTransactionWhenDriverRequiresIt
func TestConnectionHelperQueryLoggingAndConstraints(t *testing.T) {
	ctx := context.Background()
	ch := testsuite.NewConnectionHelper()

	// EnableQueryLogging attaches a logger and enables query logging.
	qConn := registerTestConn(t, "test_qlog")
	if qConn.QueryLoggingEnabled() {
		t.Fatal("expected query logging initially disabled")
	}
	ch.EnableQueryLogging("test_qlog")
	if !qConn.QueryLoggingEnabled() || qConn.Logger() == nil {
		t.Fatal("expected EnableQueryLogging to attach logger and enable logging")
	}

	// SQLite supports disabling constraints without a transaction.
	capture := &queryCaptureHandler{}
	qConn.SetLogger(database.NewQueryLogger(capture, "test_qlog"))
	qConn.EnableQueryLogging()
	ran := false
	err := ch.RunWithoutConstraints(ctx, qConn, func(ctx context.Context, c *database.Connection) error {
		ran = true
		if c.InTransaction(ctx) {
			t.Error("expected SQLite RunWithoutConstraints NOT to start a transaction")
		}
		return nil
	})
	if err != nil || !ran {
		t.Fatalf("RunWithoutConstraints sqlite failed: ran=%v err=%v", ran, err)
	}
	logged := capture.list()
	if !slices.Contains(logged, qConn.Driver().DisableForeignKeySQL()) || !slices.Contains(logged, qConn.Driver().EnableForeignKeySQL()) {
		t.Fatalf("expected disable/enable FK SQL in logs, got %v", logged)
	}

	// Driver requiring transaction wraps callback in a transaction.
	ensureTxRequiredDriver()
	txPath := filepath.Join(t.TempDir(), "txreq.sqlite")
	txConn, err := database.NewConnection(map[string]any{
		"name":     "test_txreq",
		"driver":   "TestSuiteTxRequired",
		"database": txPath,
	})
	if err != nil {
		t.Fatalf("NewConnection txreq: %v", err)
	}
	t.Cleanup(func() { _ = txConn.Close() })
	ran = false
	err = ch.RunWithoutConstraints(ctx, txConn, func(ctx context.Context, c *database.Connection) error {
		ran = true
		if !c.InTransaction(ctx) {
			t.Error("expected tx-required driver to wrap RunWithoutConstraints in a transaction")
		}
		return nil
	})
	if err != nil || !ran {
		t.Fatalf("RunWithoutConstraints txreq failed: ran=%v err=%v", ran, err)
	}
}

type failingFixture struct {
	connName string
	table    string
	failIns  bool
	failTr   bool
}

func (f *failingFixture) Connection() string               { return f.connName }
func (f *failingFixture) SourceName() string               { return f.table }
func (f *failingFixture) TableSchema() *schema.TableSchema { return nil }
func (f *failingFixture) Insert(context.Context, *database.Connection) error {
	if f.failIns {
		return errors.New("boom insert")
	}
	return nil
}
func (f *failingFixture) Truncate(context.Context, *database.Connection) error {
	if f.failTr {
		return errors.New("boom truncate")
	}
	return nil
}

// TestFixtureHelperLoadAndErrors verifies fixture loading, duplicate/missing errors, and TableLocator isolation.
// Ports: TestSuite/Fixture/FixtureHelperTest::testLoadFixtures, TestSuite/Fixture/FixtureHelperTest::testLoadFixturesDoesNotPolluteTheTableLocator, TestSuite/Fixture/FixtureHelperTest::testLoadMissingFixtures, TestSuite/Fixture/FixtureHelperTest::testLoadDulicateFixtures, TestSuite/Fixture/FixtureHelperTest::testPerConnection
func TestFixtureHelperLoadAndErrors(t *testing.T) {
	ctx := context.Background()
	conn1 := registerTestConn(t, "test")
	conn2 := registerTestConn(t, "test_secondary")

	for _, c := range []*database.Connection{conn1, conn2} {
		if _, err := c.Execute(ctx, `CREATE TABLE articles (id INTEGER PRIMARY KEY, title TEXT)`); err != nil {
			t.Fatalf("create articles: %v", err)
		}
		if _, err := c.Execute(ctx, `CREATE TABLE comments (id INTEGER PRIMARY KEY, body TEXT)`); err != nil {
			t.Fatalf("create comments: %v", err)
		}
	}

	orm.Tables().Clear()
	t.Cleanup(func() { orm.Tables().Clear() })

	helper := testsuite.NewFixtureHelper()
	helper.Register("core.Articles", func() testsuite.Fixture {
		return &testsuite.TestFixture{Name: "ArticlesFixture", ConnectionName: "test", Table: "articles"}
	})
	helper.Register("plugin.TestPlugin.Comments", func() testsuite.Fixture {
		return &testsuite.TestFixture{Name: "CommentsFixture", ConnectionName: "test_secondary", Table: "comments"}
	})

	loaded, err := helper.LoadFixtures(ctx, "core.Articles", "plugin.TestPlugin.Comments")
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("expected 2 loaded fixtures, got %d", len(loaded))
	}
	if orm.Tables().Exists("Articles") || orm.Tables().Exists("Comments") {
		t.Fatal("LoadFixtures polluted global orm.Tables()")
	}

	// Missing fixture error.
	if _, err := helper.LoadFixtures(ctx, "core.ThisIsMissing"); !errors.Is(err, testsuite.ErrFixtureNotFound) || !strings.Contains(err.Error(), "could not find fixture `core.ThisIsMissing`") {
		t.Fatalf("expected ErrFixtureNotFound, got %v", err)
	}

	// Duplicate fixture error.
	if _, err := helper.LoadFixtures(ctx, "core.Articles", "core.Articles"); !errors.Is(err, testsuite.ErrDuplicateFixture) || !strings.Contains(err.Error(), "found duplicate fixture `core.Articles`") {
		t.Fatalf("expected ErrDuplicateFixture, got %v", err)
	}

	// RunPerConnection invokes callback once per distinct connection.
	calls := 0
	err = helper.RunPerConnection(ctx, loaded, func(_ context.Context, _ *database.Connection, _ []testsuite.Fixture) error {
		calls++
		return nil
	})
	if err != nil || calls != 2 {
		t.Fatalf("expected 2 RunPerConnection callbacks, got %d err=%v", calls, err)
	}
}

// TestFixtureHelperInsertAndTruncate verifies fixture insertion, truncation, and wrapped error reporting.
// Ports: TestSuite/Fixture/FixtureHelperTest::testInsertFixtures, TestSuite/Fixture/FixtureHelperTest::testInsertFixturesException, TestSuite/Fixture/FixtureHelperTest::testTruncateFixtures, TestSuite/Fixture/FixtureHelperTest::testTruncateFixturesException
func TestFixtureHelperInsertAndTruncate(t *testing.T) {
	ctx := context.Background()
	conn := registerTestConn(t, "test")
	if _, err := conn.Execute(ctx, `CREATE TABLE articles (id INTEGER PRIMARY KEY, title TEXT)`); err != nil {
		t.Fatalf("create articles: %v", err)
	}

	helper := testsuite.NewFixtureHelper()
	helper.Register("core.Articles", func() testsuite.Fixture {
		return &testsuite.TestFixture{
			Table:          "articles",
			ConnectionName: "test",
			Records: []map[string]any{
				{"id": 1, "title": "First"},
				{"id": 2, "title": "Second"},
			},
		}
	})

	loaded, err := helper.LoadFixtures(ctx, "core.Articles")
	if err != nil {
		t.Fatalf("LoadFixtures: %v", err)
	}
	if err := helper.Insert(ctx, loaded); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if got := countRows(t, ctx, conn, "articles"); got != 2 {
		t.Fatalf("expected 2 inserted rows, got %d", got)
	}

	if err := helper.Truncate(ctx, loaded); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	if got := countRows(t, ctx, conn, "articles"); got != 0 {
		t.Fatalf("expected 0 rows after Truncate, got %d", got)
	}

	// Insert and Truncate errors are wrapped with table name.
	if err := helper.Insert(ctx, []testsuite.Fixture{&failingFixture{connName: "test", table: "articles", failIns: true}}); err == nil || !strings.Contains(err.Error(), "Unable to insert rows for table `articles`") {
		t.Fatalf("expected wrapped insert error, got %v", err)
	}
	if err := helper.Truncate(ctx, []testsuite.Fixture{&failingFixture{connName: "test", table: "articles", failTr: true}}); err == nil || !strings.Contains(err.Error(), "Unable to truncate table `articles`") {
		t.Fatalf("expected wrapped truncate error, got %v", err)
	}
}

// TestFixtureStrategies verifies TransactionStrategy rollback and TruncateStrategy cleanup.
// Ports: TestSuite/Fixture/TransactionStrategyTest::testStrategy, TestSuite/Fixture/TruncateStrategyTest::testStrategy
func TestFixtureStrategies(t *testing.T) {
	ctx := context.Background()
	conn := registerTestConn(t, "test")
	if _, err := conn.Execute(ctx, `CREATE TABLE articles (id INTEGER PRIMARY KEY, title TEXT)`); err != nil {
		t.Fatalf("create articles: %v", err)
	}

	helper := testsuite.NewFixtureHelper()
	helper.Register("core.Articles", func() testsuite.Fixture {
		return &testsuite.TestFixture{
			Table:          "articles",
			ConnectionName: "test",
			Records: []map[string]any{
				{"id": 1, "title": "One"},
				{"id": 2, "title": "Two"},
			},
		}
	})

	// TruncateStrategy via FixtureManager.
	truncStrat := testsuite.NewTruncateStrategy(helper)
	mgr := testsuite.NewFixtureManager(truncStrat)
	if err := mgr.SetupTest(ctx, "core.Articles"); err != nil {
		t.Fatalf("TruncateStrategy.SetupTest: %v", err)
	}
	if got := countRows(t, ctx, conn, "articles"); got != 2 {
		t.Fatalf("expected 2 rows after TruncateStrategy setup, got %d", got)
	}
	if err := mgr.TeardownTest(ctx); err != nil {
		t.Fatalf("TruncateStrategy.TeardownTest: %v", err)
	}
	if got := countRows(t, ctx, conn, "articles"); got != 0 {
		t.Fatalf("expected 0 rows after TruncateStrategy teardown, got %d", got)
	}

	// TransactionStrategy rolls back inserted fixtures on teardown.
	txStrat := testsuite.NewTransactionStrategy(helper)
	txCtx, err := txStrat.SetupTestContext(ctx, "core.Articles")
	if err != nil {
		t.Fatalf("TransactionStrategy.SetupTestContext: %v", err)
	}
	if !conn.InTransaction(txCtx) {
		t.Fatal("expected txCtx to carry an active transaction")
	}
	if got := countRows(t, txCtx, conn, "articles"); got != 2 {
		t.Fatalf("expected 2 rows inside transaction, got %d", got)
	}
	if err := txStrat.TeardownTest(ctx); err != nil {
		t.Fatalf("TransactionStrategy.TeardownTest: %v", err)
	}
	if got := countRows(t, ctx, conn, "articles"); got != 0 {
		t.Fatalf("expected 0 rows after transaction rollback, got %d", got)
	}
}

// TestSchemaLoader verifies SQL file loading, missing file errors, drop/truncate options, and typed TableSchema creation without constraints.
// Ports: TestSuite/Fixture/SchemaLoaderTest::testLoadSqlFiles, TestSuite/Fixture/SchemaLoaderTest::testLoadMissingFile, TestSuite/Fixture/SchemaLoaderTest::testDropTruncateTables, TestSuite/Fixture/SchemaLoaderTest::testLoadInternalFileDisablesConstraintsViaConnectionHelper, TestSuite/Fixture/SchemaLoaderTest::testLoadInternalFiles
func TestSchemaLoader(t *testing.T) {
	ctx := context.Background()
	conn := registerTestConn(t, "test")
	loader := testsuite.NewSchemaLoader()

	dir := t.TempDir()
	sql1 := filepath.Join(dir, "01_schema.sql")
	sql2 := filepath.Join(dir, "02_data.sql")
	sql3 := filepath.Join(dir, "03_other.sql")
	_ = os.WriteFile(sql1, []byte(`CREATE TABLE items (id INTEGER PRIMARY KEY, name TEXT);`), 0o600)
	_ = os.WriteFile(sql2, []byte(`INSERT INTO items (id, name) VALUES (1, 'alpha');`), 0o600)
	_ = os.WriteFile(sql3, []byte(`CREATE TABLE widgets (id INTEGER PRIMARY KEY, label TEXT); INSERT INTO widgets (id, label) VALUES (1, 'w');`), 0o600)

	// Missing file returns ErrMissingFile.
	if err := loader.LoadSQLFiles(ctx, []string{filepath.Join(dir, "nope.sql")}, "test"); !errors.Is(err, testsuite.ErrMissingFile) {
		t.Fatalf("expected ErrMissingFile, got %v", err)
	}

	// Load multiple SQL files.
	if err := loader.LoadSQLFiles(ctx, []string{sql1, sql2}, "test"); err != nil {
		t.Fatalf("LoadSQLFiles: %v", err)
	}
	if got := countRows(t, ctx, conn, "items"); got != 1 {
		t.Fatalf("expected 1 row in items, got %d", got)
	}

	// Drop and truncate options replace tables and empty rows.
	if err := loader.LoadSQLFiles(ctx, []string{sql3}, "test", testsuite.WithDropTables(true), testsuite.WithTruncateTables(true)); err != nil {
		t.Fatalf("LoadSQLFiles drop+truncate: %v", err)
	}
	col, _ := schema.NewCollection(conn)
	tables, _ := col.ListTablesWithoutViews(ctx)
	if slices.Contains(tables, "items") || !slices.Contains(tables, "widgets") {
		t.Fatalf("expected only widgets table after drop, got %v", tables)
	}
	if got := countRows(t, ctx, conn, "widgets"); got != 0 {
		t.Fatalf("expected widgets truncated to 0 rows, got %d", got)
	}

	// LoadTableSchemas creates tables with FK and check constraints inside RunWithoutConstraints.
	capture := &queryCaptureHandler{}
	conn.SetLogger(database.NewQueryLogger(capture, "test"))
	conn.EnableQueryLogging()

	notNull := false
	parents := schema.NewTableSchema("parents",
		schema.Column{Name: "id", Type: schema.TypeInteger, Null: &notNull},
	)
	_ = parents.AddConstraint(&schema.Index{Name: "primary", Type: schema.ConstraintPrimary, Columns: []string{"id"}})

	children := schema.NewTableSchema("children",
		schema.Column{Name: "id", Type: schema.TypeInteger, Null: &notNull},
		schema.Column{Name: "parent_id", Type: schema.TypeInteger, Null: &notNull},
	)
	_ = children.AddConstraint(&schema.Index{Name: "primary", Type: schema.ConstraintPrimary, Columns: []string{"id"}})
	_ = children.AddConstraint(&schema.ForeignKey{
		Name:              "parent_fk",
		Columns:           []string{"parent_id"},
		ReferencedTable:   "parents",
		ReferencedColumns: []string{"id"},
	})
	_ = children.AddConstraint(&schema.CheckConstraint{
		Name:       "checked_parent_id",
		Expression: "parent_id > 0",
	})

	if err := loader.LoadTableSchemas(ctx, []*schema.TableSchema{parents, children}, "test"); err != nil {
		t.Fatalf("LoadTableSchemas: %v", err)
	}
	logged := capture.list()
	if !slices.Contains(logged, conn.Driver().DisableForeignKeySQL()) || !slices.Contains(logged, conn.Driver().EnableForeignKeySQL()) {
		t.Fatalf("expected LoadTableSchemas to disable/enable foreign keys via ConnectionHelper, got %v", logged)
	}
	described, err := col.Describe(ctx, "children")
	if err != nil {
		t.Fatalf("Describe children: %v", err)
	}
	if !described.HasColumn("parent_id") {
		t.Fatal("expected parent_id column on children")
	}
}

type sampleEntity struct {
	ID    int
	Title string
}

// TestFixtureInitAndInflection verifies TestFixture alias inflection, uninflected rules, plugin prefixes, and custom aliases.
// Ports: TestSuite/Fixture/TestFixtureTest::testAliasFromClassWithPlugin, TestSuite/TestFixtureTest::testInitStaticFixture, TestSuite/TestFixtureTest::testCustomTableAlias, TestSuite/TestFixtureTest::testAliasPlural, TestSuite/TestFixtureTest::testAliasRespectsUninflectedRules, TestSuite/TestFixtureTest::testInitInitializeUsesRegistry
func TestFixtureInitAndInflection(t *testing.T) {
	ctx := context.Background()
	conn := registerTestConn(t, "test")
	for _, ddl := range []string{
		`CREATE TABLE articles (id INTEGER PRIMARY KEY, title TEXT)`,
		`CREATE TABLE special_pks (id INTEGER PRIMARY KEY, name TEXT)`,
		`CREATE TABLE equipment (id INTEGER PRIMARY KEY, name TEXT)`,
		`CREATE TABLE testable_articles (id INTEGER PRIMARY KEY, title TEXT)`,
	} {
		if _, err := conn.Execute(ctx, ddl); err != nil {
			t.Fatalf("create table: %v", err)
		}
	}

	fStatic := &testsuite.TestFixture{Name: "ArticlesFixture", Table: "articles"}
	if err := fStatic.Init(ctx); err != nil {
		t.Fatalf("Init static: %v", err)
	}
	if fStatic.SourceName() != "articles" || fStatic.TableSchema() == nil {
		t.Fatalf("unexpected static fixture state: table=%q schema=%v", fStatic.SourceName(), fStatic.TableSchema())
	}

	fAlias := &testsuite.TestFixture{TableAlias: "Articles"}
	if err := fAlias.Init(ctx); err != nil {
		t.Fatalf("Init custom alias: %v", err)
	}
	if fAlias.SourceName() != "articles" {
		t.Fatalf("expected table articles, got %q", fAlias.SourceName())
	}

	fPlural := &testsuite.TestFixture{Name: "SpecialPkFixture"}
	if err := fPlural.Init(ctx); err != nil {
		t.Fatalf("Init plural: %v", err)
	}
	if fPlural.SourceName() != "special_pks" || fPlural.TableAlias != "SpecialPks" {
		t.Fatalf("expected special_pks / SpecialPks, got %q / %q", fPlural.SourceName(), fPlural.TableAlias)
	}

	fUninflected := &testsuite.TestFixture{Name: "EquipmentFixture"}
	if err := fUninflected.Init(ctx); err != nil {
		t.Fatalf("Init uninflected: %v", err)
	}
	if fUninflected.SourceName() != "equipment" || fUninflected.TableAlias != "Equipment" {
		t.Fatalf("expected equipment / Equipment, got %q / %q", fUninflected.SourceName(), fUninflected.TableAlias)
	}

	// Plugin prefix when plugin is loaded.
	plugins := core.NewPluginCollection(core.NewConfigure())
	_ = plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "TestPlugin"}))
	fPlugin := &testsuite.TestFixture{Name: "TestableArticlesFixture", Plugin: "TestPlugin", Plugins: plugins}
	if err := fPlugin.Init(ctx); err != nil {
		t.Fatalf("Init plugin fixture: %v", err)
	}
	if fPlugin.TableAlias != "TestPlugin.TestableArticles" {
		t.Fatalf("expected TestPlugin.TestableArticles, got %q", fPlugin.TableAlias)
	}

	// TableLocator registry use during Init does not conflict or pollute.
	loc := orm.NewTableLocator()
	loc.Register("Articles", func(_ *orm.TableLocator, cfg orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[sampleEntity](cfg), nil
	})
	fReg := &testsuite.TestFixture{TableAlias: "Articles", TableLocator: loc}
	if err := fReg.Init(ctx); err != nil {
		t.Fatalf("Init with registry: %v", err)
	}
	if loc.Exists("Articles") {
		t.Fatal("expected Init to clean temporary registry entry")
	}
}

// TestFixtureReflectionStrictInsertAndTruncate verifies schema reflection, missing table errors, dynamic column types, strict fields, insert, and truncate.
// Ports: TestSuite/Fixture/TestFixtureTest::testStrictFields, TestSuite/TestFixtureTest::testReflection, TestSuite/TestFixtureTest::testReflectionMissingTable, TestSuite/TestFixtureTest::testReflectionWithDynamicTypes, TestSuite/TestFixtureTest::testInsert, TestSuite/TestFixtureTest::testTruncate
func TestFixtureReflectionStrictInsertAndTruncate(t *testing.T) {
	ctx := context.Background()
	conn := registerTestConn(t, "test")

	// Missing table error.
	fMissing := &testsuite.TestFixture{Name: "LettersFixture", Table: "letters"}
	if err := fMissing.Init(ctx); !errors.Is(err, testsuite.ErrInvalidSchema) || !strings.Contains(err.Error(), "cannot describe schema for table `letters`") {
		t.Fatalf("expected missing table error, got %v", err)
	}

	// Create table and reflect columns.
	if _, err := conn.Execute(ctx, `CREATE TABLE letters (id INTEGER PRIMARY KEY, letter TEXT)`); err != nil {
		t.Fatalf("create letters: %v", err)
	}
	fRef := &testsuite.TestFixture{Table: "letters"}
	if err := fRef.Init(ctx); err != nil {
		t.Fatalf("Init reflection: %v", err)
	}
	if !slices.Equal(fRef.TableSchema().Columns(), []string{"id", "letter"}) {
		t.Fatalf("expected columns [id letter], got %v", fRef.TableSchema().Columns())
	}

	// Reflection with dynamic column types on an ORM table.
	loc := orm.NewTableLocator()
	tbl := orm.NewTable[sampleEntity](orm.TableConfig{Alias: "Letters", Table: "letters", Connection: "test"})
	ts, err := tbl.Schema(ctx)
	if err != nil {
		t.Fatalf("tbl.Schema: %v", err)
	}
	if err := ts.SetColumnType("letter", schema.TypeJSON); err != nil {
		t.Fatalf("SetColumnType: %v", err)
	}
	if err := tbl.SetSchema(ts); err != nil {
		t.Fatalf("SetSchema: %v", err)
	}
	loc.Set("Letters", tbl)
	fDyn := &testsuite.TestFixture{TableAlias: "Letters", TableLocator: loc}
	if err := fDyn.Init(ctx); err != nil {
		t.Fatalf("Init dynamic: %v", err)
	}
	if gotType := fDyn.TableSchema().ColumnType("letter"); gotType != schema.TypeJSON {
		t.Fatalf("expected dynamic json column type, got %q", gotType)
	}

	// StrictFields rejects extra record keys with CakePHP's exact message.
	fStrict := &testsuite.TestFixture{
		Table:        "letters",
		StrictFields: true,
		Records: []map[string]any{
			{"id": 1, "letter": "a", "non_existent_field": "bad"},
		},
	}
	if err := fStrict.Init(ctx); err != nil {
		t.Fatalf("Init strict: %v", err)
	}
	if err := fStrict.Insert(ctx, conn); !errors.Is(err, testsuite.ErrInvalidFixture) || !strings.Contains(err.Error(), `["non_existent_field"]`) {
		t.Fatalf("expected strict fields error listing non_existent_field, got %v", err)
	}

	// Insert and Truncate.
	fData := &testsuite.TestFixture{
		Table: "letters",
		Records: []map[string]any{
			{"id": 1, "letter": "a"},
			{"id": 2, "letter": "b"},
			{"id": 3},
		},
	}
	if err := fData.Init(ctx); err != nil {
		t.Fatalf("Init data: %v", err)
	}
	if err := fData.Insert(ctx, conn); err != nil {
		t.Fatalf("Insert: %v", err)
	}
	if got := countRows(t, ctx, conn, "letters"); got != 3 {
		t.Fatalf("expected 3 rows after Insert, got %d", got)
	}
	if err := fData.Truncate(ctx, conn); err != nil {
		t.Fatalf("Truncate: %v", err)
	}
	if got := countRows(t, ctx, conn, "letters"); got != 0 {
		t.Fatalf("expected 0 rows after Truncate, got %d", got)
	}
}
