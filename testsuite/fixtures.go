package testsuite

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
)

// Fixture is a database test fixture that inserts and truncates rows for a
// single table on a named connection, porting CakePHP's FixtureInterface.
type Fixture interface {
	// Connection returns the configured datasource connection name (e.g. "test").
	Connection() string
	// SourceName returns the database table name.
	SourceName() string
	// TableSchema returns the reflected table schema, if available.
	TableSchema() *schema.TableSchema
	// Insert inserts the fixture's records into conn.
	Insert(ctx context.Context, conn *database.Connection) error
	// Truncate removes all rows from the fixture's table on conn.
	Truncate(ctx context.Context, conn *database.Connection) error
}

// InitializableFixture is an optional interface implemented by fixtures that
// require context-aware initialization (such as schema reflection) before use.
type InitializableFixture interface {
	Init(ctx context.Context) error
}

// FixtureFactory creates a new Fixture instance for FixtureHelper.
type FixtureFactory func() Fixture

var (
	globalFixtureMu       sync.RWMutex
	globalFixtureRegistry = map[string]FixtureFactory{}
)

// RegisterFixture registers a named fixture factory in the package-level
// registry so FixtureHelper and strategies can resolve it by name (e.g.
// "core.Articles", "app.Posts", "plugin.TestPlugin.Comments").
func RegisterFixture(name string, factory FixtureFactory) {
	globalFixtureMu.Lock()
	defer globalFixtureMu.Unlock()
	globalFixtureRegistry[name] = factory
}

// UnregisterFixture removes name from the package-level fixture registry.
func UnregisterFixture(name string) {
	globalFixtureMu.Lock()
	defer globalFixtureMu.Unlock()
	delete(globalFixtureRegistry, name)
}

// ClearFixtures clears the package-level fixture registry.
func ClearFixtures() {
	globalFixtureMu.Lock()
	defer globalFixtureMu.Unlock()
	clear(globalFixtureRegistry)
}

// TestFixture is a concrete table fixture porting CakePHP 5's
// TestSuite\Fixture\TestFixture.
type TestFixture struct {
	// Name is an optional fixture identifier (such as "ArticlesFixture") used
	// to derive TableAlias when both Table and TableAlias are empty.
	Name string
	// Plugin is an optional plugin name prefixed to TableAlias when derived from Name.
	Plugin string
	// ConnectionName is the datasource connection name; defaults to "test" and
	// must start with "test".
	ConnectionName string
	// Table is the database table name. Mutually exclusive with TableAlias
	// before Init runs.
	Table string
	// TableAlias is the ORM table alias (e.g. "Articles" or "Plugin.Articles").
	// Mutually exclusive with Table before Init runs.
	TableAlias string
	// Records holds the rows to insert.
	Records []map[string]any
	// StrictFields makes Insert return an error if any record contains a field
	// not present in the reflected schema.
	StrictFields bool
	// TableLocator overrides orm.Tables() during schema reflection when non-nil.
	TableLocator *orm.TableLocator
	// Plugins overrides core.AppPlugins() when checking plugin prefixes.
	Plugins *core.PluginCollection

	schema *schema.TableSchema
}

// Connection returns the fixture's datasource connection name (defaulting to "test").
func (f *TestFixture) Connection() string {
	if f.ConnectionName == "" {
		return "test"
	}
	return f.ConnectionName
}

// SourceName returns the resolved database table name.
func (f *TestFixture) SourceName() string {
	return f.Table
}

// TableSchema returns the reflected *schema.TableSchema.
func (f *TestFixture) TableSchema() *schema.TableSchema {
	return f.schema
}

// Init validates the fixture configuration, inflects TableAlias and Table, and
// reflects the table schema from the database connection without polluting
// orm.Tables().
func (f *TestFixture) Init(ctx context.Context) error {
	connName := f.Connection()
	if !strings.HasPrefix(connName, "test") {
		return fmt.Errorf("%w: invalid datasource name `%s` for `%s` fixture: fixture datasource names must begin with `test`",
			ErrInvalidFixture, connName, f.Name)
	}
	f.ConnectionName = connName

	if f.Table != "" && f.TableAlias != "" {
		return fmt.Errorf("%w: cannot configure both database table and Cake table alias", ErrInvalidFixture)
	}

	if f.Table != "" {
		f.TableAlias = utility.Camelize(f.Table, "_")
	} else if f.TableAlias == "" {
		f.TableAlias = f.aliasFromName()
	}

	if err := f.schemaFromReflection(ctx); err != nil {
		return err
	}
	return nil
}

func (f *TestFixture) aliasFromName() string {
	name := strings.TrimSuffix(f.Name, "Fixture")
	if name == "" {
		return ""
	}
	alias := utility.Camelize(utility.Tableize(name), "_")
	if f.Plugin != "" {
		plugins := f.Plugins
		if plugins == nil {
			plugins = core.AppPlugins()
		}
		if plugins.Has(f.Plugin) {
			return f.Plugin + "." + alias
		}
	}
	return alias
}

type schemaTable interface {
	TableName() string
	Schema(ctx context.Context) (*schema.TableSchema, error)
}

func (f *TestFixture) schemaFromReflection(ctx context.Context) error {
	conn, err := getDatabaseConnection(f.Connection())
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSchema, err)
	}

	locator := f.TableLocator
	if locator == nil {
		locator = orm.Tables()
	}

	// If an ORM table is already present or registered under TableAlias, read
	// its table name and schema (which preserves dynamic column type overrides),
	// then restore locator cleanliness so fixtures do not pollute orm.Tables().
	if f.TableAlias != "" && (locator.Exists(f.TableAlias) || locator.Registered(f.TableAlias)) {
		wasPresent := locator.Exists(f.TableAlias)
		var existingKeys map[string]bool
		if !wasPresent {
			existingKeys = map[string]bool{}
			for k := range locator.GenericInstances() {
				existingKeys[k] = true
			}
		}
		repo, getErr := locator.GetWith(f.TableAlias, orm.TableOptions{
			TableConfig: orm.TableConfig{Connection: f.Connection()},
		})
		if getErr == nil {
			if st, ok := repo.(schemaTable); ok {
				if f.Table == "" {
					f.Table = st.TableName()
				}
				ts, serr := st.Schema(ctx)
				if !wasPresent {
					locator.Remove(f.TableAlias)
					for k := range locator.GenericInstances() {
						if !existingKeys[k] {
							locator.Remove(k)
						}
					}
				}
				if serr != nil {
					return fmt.Errorf("%w: cannot describe schema for table `%s` for fixture `%s`: the table does not exist: %w",
						ErrInvalidSchema, f.Table, f.Name, serr)
				}
				f.schema = ts
				return nil
			}
		}
		if !wasPresent {
			locator.Remove(f.TableAlias)
		}
	}

	if f.Table == "" {
		bare := f.TableAlias
		if idx := strings.LastIndex(bare, "."); idx >= 0 {
			bare = bare[idx+1:]
		}
		f.Table = utility.Tableize(bare)
	}

	col, err := schema.NewCollection(conn)
	if err != nil {
		return fmt.Errorf("%w: cannot describe schema for table `%s` for fixture `%s`: %w",
			ErrInvalidSchema, f.Table, f.Name, err)
	}
	ts, err := col.Describe(ctx, f.Table)
	if err != nil {
		return fmt.Errorf("%w: cannot describe schema for table `%s` for fixture `%s`: the table does not exist: %w",
			ErrInvalidSchema, f.Table, f.Name, err)
	}
	f.schema = ts
	return nil
}

// Insert inserts all fixture records into conn using a typed InsertQuery.
func (f *TestFixture) Insert(ctx context.Context, conn *database.Connection) error {
	if len(f.Records) == 0 {
		return nil
	}
	if f.schema == nil {
		if err := f.Init(ctx); err != nil {
			return err
		}
	}
	fields, rows, types, err := f.getRecords()
	if err != nil {
		return err
	}
	if len(fields) == 0 {
		return nil
	}
	cols := make([]any, len(fields))
	for i, field := range fields {
		cols[i] = field
	}
	q := conn.InsertQuery(f.SourceName()).Insert(cols...).Types(types)
	for _, row := range rows {
		q.Values(row)
	}
	_, err = q.Execute(ctx)
	return err
}

func (f *TestFixture) getRecords() ([]string, []map[string]any, map[string]string, error) {
	colSet := map[string]bool{}
	for _, col := range f.schema.Columns() {
		colSet[col] = true
	}

	fieldSet := map[string]bool{}
	var fields []string
	for idx, rec := range f.Records {
		var invalid []string
		for k := range rec {
			if !colSet[k] {
				if f.StrictFields {
					invalid = append(invalid, k)
				}
				continue
			}
			if !fieldSet[k] {
				fieldSet[k] = true
				fields = append(fields, k)
			}
		}
		if len(invalid) > 0 {
			sort.Strings(invalid)
			encoded, _ := json.Marshal(invalid)
			return nil, nil, nil, fmt.Errorf("%w: Record #%d in fixture has additional fields that do not exist in the schema. Remove the following fields: %s",
				ErrInvalidFixture, idx, string(encoded))
		}
	}
	sort.Strings(fields)

	types := make(map[string]string, len(fields))
	for _, field := range fields {
		if col, err := f.schema.Column(field); err == nil && col.Type != "" {
			types[field] = col.Type
		}
	}

	rows := make([]map[string]any, 0, len(f.Records))
	for _, rec := range f.Records {
		row := make(map[string]any, len(fields))
		for _, field := range fields {
			if val, ok := rec[field]; ok {
				row[field] = val
			} else {
				row[field] = nil
			}
		}
		rows = append(rows, row)
	}
	return fields, rows, types, nil
}

// Truncate empties the fixture's table on conn.
func (f *TestFixture) Truncate(ctx context.Context, conn *database.Connection) error {
	if f.schema == nil {
		if err := f.Init(ctx); err != nil {
			return err
		}
	}
	stmts, err := f.schema.TruncateSQL(ctx, conn)
	if err != nil {
		return err
	}
	for _, sqlStr := range stmts {
		if _, err := conn.Execute(ctx, sqlStr); err != nil {
			return err
		}
	}
	return nil
}

// FixtureHelper loads, orders, inserts, and truncates database fixtures,
// porting CakePHP 5's TestSuite\Fixture\FixtureHelper.
type FixtureHelper struct {
	mu       sync.RWMutex
	registry map[string]FixtureFactory
	connHelp *ConnectionHelper
}

// NewFixtureHelper returns a new FixtureHelper.
func NewFixtureHelper() *FixtureHelper {
	return &FixtureHelper{
		registry: map[string]FixtureFactory{},
		connHelp: NewConnectionHelper(),
	}
}

// Register adds a local fixture factory to h, overriding any global fixture
// registered under the same name.
func (h *FixtureHelper) Register(name string, factory FixtureFactory) *FixtureHelper {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.registry[name] = factory
	return h
}

func (h *FixtureHelper) lookupFactory(name string) (FixtureFactory, bool) {
	h.mu.RLock()
	f, ok := h.registry[name]
	h.mu.RUnlock()
	if ok {
		return f, true
	}
	globalFixtureMu.RLock()
	f, ok = globalFixtureRegistry[name]
	globalFixtureMu.RUnlock()
	return f, ok
}

// LoadFixtures resolves and initializes the named fixtures, returning
// ErrDuplicateFixture on duplicates and ErrFixtureNotFound on unknown names.
func (h *FixtureHelper) LoadFixtures(ctx context.Context, fixtureNames ...string) ([]Fixture, error) {
	seen := map[string]bool{}
	out := make([]Fixture, 0, len(fixtureNames))
	for _, name := range fixtureNames {
		if seen[name] {
			return nil, fmt.Errorf("%w: found duplicate fixture `%s`", ErrDuplicateFixture, name)
		}
		seen[name] = true
		factory, ok := h.lookupFactory(name)
		if !ok {
			return nil, fmt.Errorf("%w: could not find fixture `%s`", ErrFixtureNotFound, name)
		}
		fix := factory()
		if initFix, ok := fix.(InitializableFixture); ok {
			if err := initFix.Init(ctx); err != nil {
				return nil, err
			}
		}
		out = append(out, fix)
	}
	return out, nil
}

// RunPerConnection groups fixtures by their Connection() name and invokes fn
// once per connection in first-seen order.
func (h *FixtureHelper) RunPerConnection(ctx context.Context, fixtures []Fixture, fn func(context.Context, *database.Connection, []Fixture) error) error {
	var order []string
	groups := map[string][]Fixture{}
	for _, fix := range fixtures {
		name := fix.Connection()
		if _, ok := groups[name]; !ok {
			order = append(order, name)
		}
		groups[name] = append(groups[name], fix)
	}
	for _, name := range order {
		conn, err := getDatabaseConnection(name)
		if err != nil {
			return err
		}
		if err := fn(ctx, conn, groups[name]); err != nil {
			return err
		}
	}
	return nil
}

// Insert inserts all fixtures grouped by connection. When foreign-key
// dependencies can be ordered cleanly (unconstrained before constrained with no
// constrained-to-constrained edges), fixtures are inserted in that order;
// otherwise insertion runs inside ConnectionHelper.RunWithoutConstraints.
func (h *FixtureHelper) Insert(ctx context.Context, fixtures []Fixture) error {
	return h.RunPerConnection(ctx, fixtures, func(ctx context.Context, conn *database.Connection, group []Fixture) error {
		sorted, err := h.sortByConstraint(ctx, conn, group)
		if err != nil {
			return err
		}
		insertAll := func(ctx context.Context, c *database.Connection, list []Fixture) error {
			for _, fix := range list {
				if err := fix.Insert(ctx, c); err != nil {
					return fmt.Errorf("%w: Unable to insert rows for table `%s`. Fixture records might have invalid data or unknown constraints.\n%w",
						ErrTestSuite, fix.SourceName(), err)
				}
			}
			return nil
		}
		if sorted != nil {
			return insertAll(ctx, conn, sorted)
		}
		return h.connHelp.RunWithoutConstraints(ctx, conn, func(ctx context.Context, c *database.Connection) error {
			return insertAll(ctx, c, group)
		})
	})
}

// Truncate empties all fixtures grouped by connection. When the driver
// supports FeatureTruncateWithConstraints and fixtures can be ordered cleanly,
// fixtures are truncated in reverse dependency order; otherwise truncation runs
// inside ConnectionHelper.RunWithoutConstraints.
func (h *FixtureHelper) Truncate(ctx context.Context, fixtures []Fixture) error {
	return h.RunPerConnection(ctx, fixtures, func(ctx context.Context, conn *database.Connection, group []Fixture) error {
		truncateAll := func(ctx context.Context, c *database.Connection, list []Fixture) error {
			for _, fix := range list {
				if err := fix.Truncate(ctx, c); err != nil {
					return fmt.Errorf("%w: Unable to truncate table `%s`.\n%w", ErrTestSuite, fix.SourceName(), err)
				}
			}
			return nil
		}

		canTruncateWithFK, err := conn.Supports(ctx, database.FeatureTruncateWithConstraints)
		if err == nil && canTruncateWithFK {
			sorted, serr := h.sortByConstraint(ctx, conn, group)
			if serr != nil {
				return serr
			}
			if sorted != nil {
				reversed := slices.Clone(sorted)
				slices.Reverse(reversed)
				return truncateAll(ctx, conn, reversed)
			}
		}
		return h.connHelp.RunWithoutConstraints(ctx, conn, func(ctx context.Context, c *database.Connection) error {
			return truncateAll(ctx, c, group)
		})
	})
}

func (h *FixtureHelper) sortByConstraint(ctx context.Context, conn *database.Connection, fixtures []Fixture) ([]Fixture, error) {
	col, err := schema.NewCollection(conn)
	if err != nil {
		return nil, err
	}
	var unconstrained []Fixture
	constrained := map[string]Fixture{}
	constrainedOrder := []string{}
	fkTargets := map[string][]string{}

	for _, fix := range fixtures {
		ts := fix.TableSchema()
		if ts == nil && fix.SourceName() != "" {
			if described, derr := col.Describe(ctx, fix.SourceName()); derr == nil {
				ts = described
			}
		}
		var refs []string
		if ts != nil {
			for _, name := range ts.Constraints() {
				c, cerr := ts.Constraint(name)
				if cerr != nil {
					continue
				}
				if fk, isFK := c.(*schema.ForeignKey); isFK && fk.ReferencedTable != "" {
					refs = append(refs, fk.ReferencedTable)
				}
			}
		}
		if len(refs) == 0 {
			unconstrained = append(unconstrained, fix)
		} else {
			src := fix.SourceName()
			constrained[src] = fix
			constrainedOrder = append(constrainedOrder, src)
			fkTargets[src] = refs
		}
	}

	for _, src := range constrainedOrder {
		for _, target := range fkTargets[src] {
			if _, isConstrained := constrained[target]; isConstrained {
				return nil, nil
			}
		}
	}

	out := make([]Fixture, 0, len(fixtures))
	out = append(out, unconstrained...)
	for _, src := range constrainedOrder {
		out = append(out, constrained[src])
	}
	return out, nil
}

// FixtureStrategy defines how fixtures are set up before a test and cleaned up
// afterward, porting CakePHP 5's FixtureStrategyInterface.
type FixtureStrategy interface {
	SetupTest(ctx context.Context, fixtureNames ...string) error
	TeardownTest(ctx context.Context) error
}

// TruncateStrategy inserts fixtures on SetupTest and truncates them on
// TeardownTest, porting CakePHP 5's TestSuite\Fixture\TruncateStrategy.
type TruncateStrategy struct {
	helper   *FixtureHelper
	fixtures []Fixture
}

// NewTruncateStrategy creates a TruncateStrategy backed by helper (or a new
// FixtureHelper when nil).
func NewTruncateStrategy(helper ...*FixtureHelper) *TruncateStrategy {
	var h *FixtureHelper
	if len(helper) > 0 && helper[0] != nil {
		h = helper[0]
	} else {
		h = NewFixtureHelper()
	}
	return &TruncateStrategy{helper: h}
}

// SetupTest loads and inserts the named fixtures.
func (s *TruncateStrategy) SetupTest(ctx context.Context, fixtureNames ...string) error {
	if len(fixtureNames) == 0 {
		s.fixtures = nil
		return nil
	}
	fixtures, err := s.helper.LoadFixtures(ctx, fixtureNames...)
	if err != nil {
		return err
	}
	s.fixtures = fixtures
	return s.helper.Insert(ctx, s.fixtures)
}

// TeardownTest truncates the fixtures loaded during SetupTest.
func (s *TruncateStrategy) TeardownTest(ctx context.Context) error {
	if len(s.fixtures) == 0 {
		return nil
	}
	err := s.helper.Truncate(ctx, s.fixtures)
	s.fixtures = nil
	return err
}

var errFixtureRollback = errors.New("fixture transaction rollback")

type openTx struct {
	release  chan struct{}
	finished chan error
}

// TransactionStrategy wraps each test's fixture inserts and queries in an open
// database transaction (with savepoints enabled) and rolls it back on
// TeardownTest, porting CakePHP 5's TestSuite\Fixture\TransactionStrategy.
//
// Because gocake's database.Connection scopes transactions via context.Context,
// callers retrieve the active transaction context via Context() (or
// SetupTestContext) and pass it to queries performed during the test.
type TransactionStrategy struct {
	helper   *FixtureHelper
	fixtures []Fixture
	txCtx    context.Context
	open     []*openTx
}

// NewTransactionStrategy creates a TransactionStrategy backed by helper (or a
// new FixtureHelper when nil).
func NewTransactionStrategy(helper ...*FixtureHelper) *TransactionStrategy {
	var h *FixtureHelper
	if len(helper) > 0 && helper[0] != nil {
		h = helper[0]
	} else {
		h = NewFixtureHelper()
	}
	return &TransactionStrategy{helper: h}
}

// Context returns the context carrying the open fixture transaction(s), or
// context.Background() if no transaction is active.
func (s *TransactionStrategy) Context() context.Context {
	if s.txCtx == nil {
		return context.Background()
	}
	return s.txCtx
}

// SetupTest begins a transaction with savepoints on each fixture connection,
// inserts the fixtures within it, and stores the active context for Context().
func (s *TransactionStrategy) SetupTest(ctx context.Context, fixtureNames ...string) error {
	_, err := s.SetupTestContext(ctx, fixtureNames...)
	return err
}

// SetupTestContext performs SetupTest and returns the context carrying the
// open transaction(s) for use by the test body.
func (s *TransactionStrategy) SetupTestContext(ctx context.Context, fixtureNames ...string) (context.Context, error) {
	if len(fixtureNames) == 0 {
		s.fixtures = nil
		s.txCtx = ctx
		return ctx, nil
	}
	fixtures, err := s.helper.LoadFixtures(ctx, fixtureNames...)
	if err != nil {
		return nil, err
	}
	s.fixtures = fixtures

	curCtx := ctx
	var opened []*openTx
	rollbackOpened := func() error {
		var rerrs []error
		for i := len(opened) - 1; i >= 0; i-- {
			close(opened[i].release)
			if rerr := <-opened[i].finished; rerr != nil {
				rerrs = append(rerrs, rerr)
			}
		}
		return errors.Join(rerrs...)
	}

	err = s.helper.RunPerConnection(curCtx, fixtures, func(_ context.Context, conn *database.Connection, _ []Fixture) error {
		if conn.InTransaction(curCtx) {
			return fmt.Errorf("%w: connection %q is already in a transaction", ErrTestSuite, conn.ConfigName())
		}
		conn.EnableSavePoints(true)
		if !conn.SavePointsEnabled() {
			return fmt.Errorf("%w: connection %q does not support savepoints", ErrTestSuite, conn.ConfigName())
		}

		ready := make(chan context.Context, 1)
		release := make(chan struct{})
		finished := make(chan error, 1)
		parentCtx := curCtx

		go func() {
			txErr := conn.Transactional(parentCtx, func(txCtx context.Context) error {
				ready <- txCtx
				<-release
				return errFixtureRollback
			})
			if errors.Is(txErr, errFixtureRollback) {
				txErr = nil
			}
			finished <- txErr
		}()

		select {
		case txCtx := <-ready:
			curCtx = txCtx
			opened = append(opened, &openTx{release: release, finished: finished})
			return nil
		case txErr := <-finished:
			if txErr == nil {
				txErr = fmt.Errorf("%w: transaction exited before starting", ErrTestSuite)
			}
			return txErr
		}
	})
	if err != nil {
		err = errors.Join(err, rollbackOpened())
		s.fixtures = nil
		return nil, err
	}

	s.open = opened
	s.txCtx = curCtx

	if err := s.helper.Insert(curCtx, s.fixtures); err != nil {
		_ = s.TeardownTest(ctx)
		return nil, err
	}
	return curCtx, nil
}

// TeardownTest rolls back all open fixture transactions and waits for them to
// complete.
func (s *TransactionStrategy) TeardownTest(_ context.Context) error {
	var errs []error
	for i := len(s.open) - 1; i >= 0; i-- {
		close(s.open[i].release)
		if err := <-s.open[i].finished; err != nil {
			errs = append(errs, err)
		}
	}
	s.open = nil
	s.fixtures = nil
	s.txCtx = nil
	return errors.Join(errs...)
}

// FixtureManager coordinates fixture setup and teardown using a configurable
// FixtureStrategy (defaulting to TruncateStrategy).
type FixtureManager struct {
	strategy FixtureStrategy
}

// NewFixtureManager returns a FixtureManager using strategy (or a
// TruncateStrategy when nil).
func NewFixtureManager(strategy FixtureStrategy) *FixtureManager {
	if strategy == nil {
		strategy = NewTruncateStrategy()
	}
	return &FixtureManager{strategy: strategy}
}

// Strategy returns the underlying FixtureStrategy.
func (m *FixtureManager) Strategy() FixtureStrategy {
	return m.strategy
}

// SetupTest sets up the named fixtures using the configured strategy.
func (m *FixtureManager) SetupTest(ctx context.Context, fixtureNames ...string) error {
	return m.strategy.SetupTest(ctx, fixtureNames...)
}

// TeardownTest tears down the active fixtures using the configured strategy.
func (m *FixtureManager) TeardownTest(ctx context.Context) error {
	return m.strategy.TeardownTest(ctx)
}

// SchemaLoadOption configures SchemaLoader operations.
type SchemaLoadOption func(*schemaLoadConfig)

type schemaLoadConfig struct {
	dropTables     bool
	truncateTables bool
}

// WithDropTables controls whether existing tables are dropped before loading
// schema files (default true).
func WithDropTables(drop bool) SchemaLoadOption {
	return func(c *schemaLoadConfig) { c.dropTables = drop }
}

// WithTruncateTables controls whether tables are truncated after loading SQL
// files (default false).
func WithTruncateTables(truncate bool) SchemaLoadOption {
	return func(c *schemaLoadConfig) { c.truncateTables = truncate }
}

// SchemaLoader loads test database schemas from SQL files or *schema.TableSchema
// definitions, porting CakePHP 5's TestSuite\Fixture\SchemaLoader.
type SchemaLoader struct {
	connHelp *ConnectionHelper
}

// NewSchemaLoader returns a SchemaLoader.
func NewSchemaLoader() *SchemaLoader {
	return &SchemaLoader{connHelp: NewConnectionHelper()}
}

// LoadSQLFiles executes one or more SQL files against connectionName,
// optionally dropping tables before and truncating tables after.
func (l *SchemaLoader) LoadSQLFiles(ctx context.Context, paths []string, connectionName string, opts ...SchemaLoadOption) error {
	if connectionName == "" {
		connectionName = "test"
	}
	cfg := schemaLoadConfig{dropTables: true}
	for _, opt := range opts {
		opt(&cfg)
	}
	conn, err := getDatabaseConnection(connectionName)
	if err != nil {
		return err
	}
	if cfg.dropTables {
		if err := l.connHelp.DropTables(ctx, connectionName); err != nil {
			return err
		}
	}
	for _, path := range paths {
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("%w: unable to load SQL file `%s`", ErrMissingFile, path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return fmt.Errorf("%w: unable to read SQL file `%s`: %w", ErrTestSuite, path, err)
		}
		sqlText := strings.TrimSpace(string(data))
		if sqlText == "" {
			continue
		}
		if _, err := conn.Execute(ctx, sqlText); err != nil {
			return fmt.Errorf("%w: executing SQL file `%s`: %w", ErrInvalidSchema, path, err)
		}
	}
	if cfg.truncateTables {
		if err := l.connHelp.TruncateTables(ctx, connectionName); err != nil {
			return err
		}
	}
	return nil
}

// LoadTableSchemas drops existing tables on connectionName (unless disabled)
// and creates each TableSchema inside ConnectionHelper.RunWithoutConstraints,
// Go's typed equivalent of SchemaLoader::loadInternalFile.
func (l *SchemaLoader) LoadTableSchemas(ctx context.Context, tables []*schema.TableSchema, connectionName string, opts ...SchemaLoadOption) error {
	if connectionName == "" {
		connectionName = "test"
	}
	cfg := schemaLoadConfig{dropTables: true}
	for _, opt := range opts {
		opt(&cfg)
	}
	conn, err := getDatabaseConnection(connectionName)
	if err != nil {
		return err
	}
	if cfg.dropTables {
		if err := l.connHelp.DropTables(ctx, connectionName); err != nil {
			return err
		}
	}
	return l.connHelp.RunWithoutConstraints(ctx, conn, func(ctx context.Context, c *database.Connection) error {
		for _, ts := range tables {
			if ts == nil || ts.Name() == "" {
				return fmt.Errorf("%w: table schema must have a non-empty name", ErrInvalidSchema)
			}
			stmts, err := ts.CreateSQL(c)
			if err != nil {
				return err
			}
			for _, sqlStr := range stmts {
				if _, err := c.Execute(ctx, sqlStr); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
