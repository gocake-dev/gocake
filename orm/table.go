package orm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
)

// TableConfig configures a Table, as the options of CakePHP's
// Table::__construct and initialize do.
type TableConfig struct {
	// Alias is the table's name in queries, CakePHP's alias ("Articles");
	// "" is the table's name.
	Alias string
	// Table is the database table; "" is the alias underscored
	// ("articles").
	Table string
	// Connection is the name of the datasource connection; "" is
	// "default".
	Connection string
	// PrimaryKey is the primary key's columns, in the key's order: one
	// column ([]string{"code"}) or several for a composite key
	// ([]string{"id", "site_id"}); nil is []string{"id"}.
	PrimaryKey []string
	// DisplayField is the column, or the columns, that name a row in
	// lists and links (Table::setDisplayField); nil lets DisplayField
	// guess it from the schema.
	DisplayField []string
	// RegistryAlias is the name the table is kept under in its
	// TableLocator ("TestPlugin.Comments"); "" is the alias. The locator
	// sets it.
	RegistryAlias string
	// Validators are set on the table by name ("default"), the table's
	// `validator` option; the entity must embed Entity (see SetValidator).
	Validators map[string]*validation.Validator
	// EventManager is the table's event manager, the `eventManager`
	// option; nil gives the table a manager of its own.
	EventManager *event.Manager
}

// Table is the gateway to one database table whose rows are entities of
// type E, CakePHP's Table. An application defines its table type by
// embedding *Table[E] in a struct in <name>_table.go:
//
//	type ArticlesTable struct{ *orm.Table[Article] }
//
// The entity E is a struct in <name>_entity.go whose exported fields are
// the table's columns (see Find). A Table is safe for concurrent use.
type Table[E any] struct {
	// Dispatcher is the table's event manager (EventManager), through
	// which Save and Delete dispatch the Model.* events.
	event.Dispatcher

	alias         string
	registryAlias string
	table         string
	connection    string
	primaryKey    []string

	mu sync.RWMutex
	// displayField is the configured or guessed display field.
	displayField []string
	validators   map[string]*validation.Validator
	// validatorsBuilt holds, by validator name, whether
	// Model.buildValidator was dispatched for it.
	validatorsBuilt map[string]*buildState
	rules           *RulesChecker[E]
	// rulesBuilt holds whether Model.buildRules was dispatched.
	rulesBuilt buildState
	behaviors  *BehaviorRegistry
	// associations are kept in the order they were added.
	associations AssociationCollection
	// finders are the table's own finders by lower-cased name (AddFinder).
	finders map[string]TableFinder[E]
	// schema is the table's schema, described on first use or set
	// (Schema, SetSchema).
	schema *schema.TableSchema
	// types are the column types, built from schema on first use
	// (columnTypes).
	types *columnTypes
}

// ErrNoTableName is NewTable's panic for a TableConfig with neither an
// Alias nor a Table, CakePHP's CakeException from getAlias and getTable.
var ErrNoTableName = errors.New("orm: you must specify either the Alias or the Table of a TableConfig")

// NewTable returns the table described by config, then dispatches
// Model.initialize through its event manager (a listener on the global
// manager hears every table made; the application's constructor has not
// set the table up yet). E must be a struct; anything else, or an error
// from a Model.initialize listener, is a programming error and panics.
func NewTable[E any](config TableConfig) *Table[E] {
	if _, err := entityFields[E](); err != nil {
		panic(err)
	}
	if config.Alias == "" && config.Table == "" {
		panic(ErrNoTableName)
	}
	t := &Table[E]{alias: config.Alias, registryAlias: config.RegistryAlias, table: config.Table, connection: config.Connection, primaryKey: slices.Clone(config.PrimaryKey), displayField: slices.Clone(config.DisplayField)}
	if len(t.primaryKey) == 0 {
		t.primaryKey = []string{"id"}
	}
	if slices.Contains(t.primaryKey, "") {
		panic(fmt.Sprintf("orm: the primary key of %s names an empty column: %q", config.Alias, config.PrimaryKey))
	}
	if t.alias == "" {
		t.alias = t.table
	}
	if t.registryAlias == "" {
		t.registryAlias = t.alias
	}
	t.behaviors = newBehaviorRegistry(t)
	if config.EventManager != nil {
		t.SetEventManager(config.EventManager)
	}
	for name, v := range config.Validators {
		t.SetValidator(name, v)
	}
	if t.table == "" {
		t.table = utility.Underscore(config.Alias)
	}
	if t.connection == "" {
		t.connection = "default"
	}
	// NewTable takes no context: the event belongs to setting up, not to
	// a request.
	if _, err := t.dispatch(context.Background(), EventInitialize, nil); err != nil {
		panic(fmt.Sprintf("orm: %s listener for %s: %v", EventInitialize, t.alias, err))
	}
	return t
}

// Alias returns the table's alias ("Articles").
func (t *Table[E]) Alias() string { return t.alias }

// RegistryAlias returns the name the table is kept under in its locator,
// Table::getRegistryAlias: "TestPlugin.Comments" for a plugin table whose
// alias is "Comments"; the alias when no locator built the table.
func (t *Table[E]) RegistryAlias() string { return t.registryAlias }

// TableName returns the database table's name ("articles").
func (t *Table[E]) TableName() string { return t.table }

// TableDebugInfo is a summary of a table for debugging and logging,
// Table::__debugInfo.
type TableDebugInfo struct {
	// RegistryAlias, Table and Alias are the table's names (see
	// RegistryAlias, TableName and Alias).
	RegistryAlias, Table, Alias string
	// EntityType is the Go type of the table's entities, CakePHP's
	// entityClass ("ormtest.Article").
	EntityType string
	// Associations are the associations' names in the order they were
	// added; Behaviors the behaviors' names in load order.
	Associations, Behaviors []string
	// DefaultConnection is the connection name the table was configured
	// with (TableConfig.Connection, "default" when unset);
	// ConnectionName the name of the connection it resolves to, which
	// differs when the name is a datasource alias (datasource.Alias), and
	// is "" when it resolves to no database connection.
	DefaultConnection, ConnectionName string
}

// DebugInfo returns the table's debugging summary, Table::__debugInfo.
// It does not fail: a connection that cannot be resolved leaves
// ConnectionName empty, so a table can be described while its
// datasource is broken.
func (t *Table[E]) DebugInfo() TableDebugInfo {
	info := TableDebugInfo{
		RegistryAlias:     t.registryAlias,
		Table:             t.table,
		Alias:             t.alias,
		EntityType:        reflect.TypeFor[E]().String(),
		Associations:      t.associations.Keys(),
		Behaviors:         t.behaviors.Loaded(),
		DefaultConnection: t.connection,
	}
	if conn, err := t.Connection(); err == nil {
		info.ConnectionName = conn.ConfigName()
	}
	return info
}

// AliasField returns field qualified by the table's alias
// ("Users.email"), Table::aliasField. A field that is already qualified
// is returned as it is.
func (t *Table[E]) AliasField(field string) string {
	if strings.Contains(field, ".") {
		return field
	}
	return t.alias + "." + field
}

// PrimaryKey returns the primary key's columns (["id"]; several for a
// composite key), Table::getPrimaryKey as a list.
func (t *Table[E]) PrimaryKey() []string { return slices.Clone(t.primaryKey) }

// compositeKey reports whether the table's primary key has several
// columns.
func (t *Table[E]) compositeKey() bool { return len(t.primaryKey) > 1 }

// keyConditions returns the conditions matching the row whose key is key
// (one value per key column), each column qualified by qualify.
func (t *Table[E]) keyConditions(key []any, qualify func(string) string) map[string]any {
	c := make(map[string]any, len(t.primaryKey))
	for i, column := range t.primaryKey {
		c[qualify(column)] = key[i]
	}
	return c
}

// entityKey returns the values of e's primary key columns, in the key's
// order, and whether e has a field for each of them.
func (t *Table[E]) keyValues(e *E) ([]any, bool) {
	key := make([]any, len(t.primaryKey))
	for i, column := range t.primaryKey {
		v, ok := ColumnValue(e, column)
		if !ok {
			return nil, false
		}
		key[i] = v
	}
	return key, true
}

// Connection returns the table's database connection from the
// datasource connection manager.
func (t *Table[E]) Connection() (*database.Connection, error) {
	c, err := datasource.Get(t.connection)
	if err != nil {
		return nil, err
	}
	conn, ok := c.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("orm: connection %q of table %s is a %T, not a database connection", t.connection, t.alias, c)
	}
	return conn, nil
}

// Transactional runs fn inside a database transaction on the table's connection,
// propagating nested transaction and savepoint semantics through ctx.
func (t *Table[E]) Transactional(ctx context.Context, fn func(context.Context) error) error {
	conn, err := t.Connection()
	if err != nil {
		return err
	}
	return conn.Transactional(ctx, fn)
}

// GetForUpdate loads the entity with primaryKey inside an active transaction,
// acquiring a dialect-appropriate write lock (SELECT ... FOR UPDATE on
// PostgreSQL and MySQL; relies on SQLite's immediate write transaction lock).
// It bypasses any result cache and returns *datasource.RecordNotFoundError (404)
// when no visible row matches. Calling GetForUpdate outside a transaction
// returns an error.
func (t *Table[E]) GetForUpdate(ctx context.Context, primaryKey any, options ...GetOptions) (*E, error) {
	if len(options) > 1 {
		return nil, fmt.Errorf("orm: GetForUpdate on %s takes GetOptions once, not %d times", t.alias, len(options))
	}
	conn, err := t.Connection()
	if err != nil {
		return nil, err
	}
	if !conn.InTransaction(ctx) {
		return nil, fmt.Errorf("orm: GetForUpdate on %s requires an active transaction", t.alias)
	}
	var o GetOptions
	if len(options) == 1 {
		o = options[0]
	}
	key, err := t.normalizePrimaryKey(primaryKey)
	if err != nil {
		return nil, err
	}
	finder := o.Finder
	if finder == "" {
		finder = "all"
	}
	q := t.query().ApplyOptions(o.Options).Find(finder, o.Args...)
	q = q.Where(t.keyConditions(key, t.AliasField))
	if _, sqlite := conn.Driver().(*database.Sqlite); !sqlite {
		q.ForUpdate()
	}
	return q.FirstOrFail(ctx)
}

func (t *Table[E]) normalizePrimaryKey(primaryKey any) ([]any, error) {
	var key []any
	switch k := primaryKey.(type) {
	case nil:
	case []any:
		key = k
	case []byte:
		key = []any{k}
	default:
		if rv := reflect.ValueOf(primaryKey); rv.Kind() == reflect.Slice {
			key = make([]any, rv.Len())
			for i := range rv.Len() {
				key[i] = rv.Index(i).Interface()
			}
		} else {
			key = []any{k}
		}
	}
	if primaryKey == nil || len(key) != len(t.primaryKey) {
		return nil, &datasource.InvalidPrimaryKeyError{Table: t.table, Key: key}
	}
	return key, nil
}

// Get returns the entity whose primary key is primaryKey, Table::get:
// a *datasource.RecordNotFoundError (404) when there is none, and a
// *datasource.InvalidPrimaryKeyError when primaryKey is nil or does not
// hold one value per key column (a composite key is given as a []any in
// the key's order: Get(ctx, []any{1, 2})).
// GetOptions, given at most once, are get's other arguments: a finder
// with its arguments, the clauses CakePHP's named arguments apply, and a
// result cache.
func (t *Table[E]) Get(ctx context.Context, primaryKey any, options ...GetOptions) (*E, error) {
	if len(options) > 1 {
		return nil, fmt.Errorf("orm: Get on %s takes GetOptions once, not %d times", t.alias, len(options))
	}
	var o GetOptions
	if len(options) == 1 {
		o = options[0]
	}
	var key []any
	switch k := primaryKey.(type) {
	case nil:
	case []any:
		key = k
	case []byte:
		key = []any{k}
	default:
		if rv := reflect.ValueOf(primaryKey); rv.Kind() == reflect.Slice {
			key = make([]any, rv.Len())
			for i := range rv.Len() {
				key[i] = rv.Index(i).Interface()
			}
		} else {
			key = []any{k}
		}
	}
	if primaryKey == nil || len(key) != len(t.primaryKey) {
		return nil, &datasource.InvalidPrimaryKeyError{Table: t.table, Key: key}
	}
	finder := o.Finder
	if finder == "" {
		finder = "all"
	}
	q := t.query().ApplyOptions(o.Options).Find(finder, o.Args...)
	q = q.Where(t.keyConditions(key, t.AliasField))
	if o.Cache != nil {
		cacher := *o.Cache
		if cacher.Key == "" && cacher.KeyFunc == nil {
			k, err := t.getCacheKey(key)
			if err != nil {
				return nil, err
			}
			cacher.Key = k
		}
		q.Cache(&cacher)
	}
	return q.FirstOrFail(ctx)
}

// GetOptions are the arguments of CakePHP's Table::get after the primary
// key.
type GetOptions struct {
	// Finder is the finder the query goes through (Query.Find), "all"
	// when empty; Args are its arguments.
	Finder string
	Args   []any
	// Options are clauses applied before the finder runs, as CakePHP's
	// find applies its named arguments (Query.ApplyOptions).
	Options FindOptions
	// Cache caches the entity (Query.Cache). Without a Key or KeyFunc
	// the key is "get-<connection>-<table>-<the key as JSON>"; as in
	// CakePHP, that default key ignores Finder, Args and Options, so pass
	// an explicit Key or KeyFunc when different get options share a cache.
	Cache *datasource.QueryCacher
}

// getCacheKey is get's default cache key: the connection's name, the
// table and the primary key as a JSON list.
func (t *Table[E]) getCacheKey(key []any) (string, error) {
	conn, err := t.Connection()
	if err != nil {
		return "", err
	}
	encoded, err := json.Marshal(key)
	if err != nil {
		return "", fmt.Errorf("orm: the cache key of %s: %w", t.alias, err)
	}
	return fmt.Sprintf("get-%s-%s-%s", conn.ConfigName(), t.table, encoded), nil
}

// Exists reports whether a row matches conditions (in any form Where
// takes; nil matches any row), Table::exists: selects 1 with LIMIT 1
// unhydrated.
func (t *Table[E]) Exists(ctx context.Context, conditions any) (bool, error) {
	q := t.Find().SelectAs("existing", database.NewQueryExpression("1", nil, "AND")).Limit(1)
	if conditions != nil {
		q.Where(conditions)
	}
	rows, err := q.AllRows(ctx)
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// Find returns a query for all the table's rows, Table::find('all'): the
// query goes through the "all" finder, so a table that replaces it
// (AddFinder("all", ...)) has its finder applied here. A later
// Find("all") on the query does not apply it again.
func (t *Table[E]) Find() *Query[E] { return t.query().Find("all") }

// query returns a bare query on the table, Table::query: no finder has
// run on it.
func (t *Table[E]) query() *Query[E] { return &Query[E]{table: t} }

// Subquery returns a bare query on the table for use inside another
// query, Table::subquery: no finder runs on it and its fields are not
// aliased (DisableAutoAliasing), so Select("author_id") is written as
// "SELECT author_id FROM articles Articles", the column an IN or a
// joined subquery's conditions name.
func (t *Table[E]) Subquery() *Query[E] { return t.query().DisableAutoAliasing() }

// FindAny starts a query through the finder named finder with args,
// Table::find($type, ...$args), seen as an AnyQuery, for code that holds
// the table as an AnyTable (a behavior). An empty finder is "all"; a named
// one replaces it, as in CakePHP.
func (t *Table[E]) FindAny(finder string, args ...any) AnyQuery {
	if finder == "" {
		finder = "all"
	}
	return t.query().Find(finder, args...).Any()
}

// HasField reports whether the entity has a column named field,
// Table::hasField (the entity's columns stand for the schema).
func (t *Table[E]) HasField(field string) bool {
	fields, err := entityFields[E]()
	if err != nil {
		return false
	}
	for _, f := range fields {
		if f.column == field {
			return true
		}
	}
	return false
}

// Query is a query on a table whose results are entities, CakePHP's
// ORM\Query\SelectQuery: conditions, associations, order, a limit and
// a count; behavior finders (Find). A Query is built by one goroutine.
type Query[E any] struct {
	table *Table[E]
	// eager marks a query Contain runs on the target table (the event's
	// primary is false); fired is set once Model.beforeFind was
	// dispatched; result is what a beforeFind listener answered with
	// (SetResult); build adds to the database query (BelongsToMany's
	// junction join) and extra is how many columns it adds after the
	// entity's.
	eager bool
	fired bool
	// noAutoAlias is set by DisableAutoAliasing: selected columns are
	// written as given, without "AS <Alias>__<column>".
	noAutoAlias bool
	// castDisabled is set by DisableResultsCasting: AllRows returns raw
	// driver values without converting through column types, and the
	// underlying database.SelectQuery has casting disabled too.
	castDisabled bool
	// allFound is set once the "all" finder ran on the query (Table.Find),
	// so that Find("all") does not run it again.
	allFound bool
	result   []E
	hasRes   bool
	// buf is the formatted result of the last run and bufExtras its extra
	// columns, kept while buffered (SelectQuery::_results) until a
	// builder method or ClearResult drops them (dirty).
	buf       []E
	bufExtras [][]any
	buffered  bool
	build     func(*database.SelectQuery)
	extra     int
	// hydrate runs on the entities a query read (and their extra
	// columns), in SQL order, after the contained and joined associations
	// and before the formatters: BelongsToMany's junction entities, which
	// CakePHP hydrates into the row before any formatter sees it.
	hydrate  func(ctx context.Context, sources []any, extras [][]any) error
	where    []queryCond
	contain  []containCall
	format   []Formatter[E]
	joins    []assocJoin
	distinct bool
	// distinctOn are the fields of DistinctOn.
	distinctOn []any
	order      []queryOrder
	limit      *int
	offset     int
	epilog     any
	// fields is what Select chose; autoFields adds the entity's columns
	// after them. nil is unset (PHP's null): no columns, but unlike an
	// explicit false a joined row of NULLs is still no entity.
	fields     []selectField
	autoFields *bool
	// group, having, binds and sets are the GROUP BY, HAVING, bound
	// placeholders and UNION/INTERSECT queries (query_count.go); role is
	// the connection role (empty: the write role).
	group  []any
	having []queryCond
	binds  []queryBind
	sets   []querySet
	role   database.Role
	// counter replaces the count query (Counter); count is Count's cached
	// result, dropped by every change to the query (dirty).
	counter func(context.Context, *Query[E]) (int, error)
	count   *int
	// cacher reads and stores the result (Cache); nil: none.
	cacher *datasource.QueryCacher
	// rawJoins are Join's joins; options the custom options ApplyOptions
	// kept (query_options.go).
	rawJoins []QueryJoin
	options  map[string]any
	// ctes and from are With's common table expressions and FromAs's
	// sources (query_with.go).
	ctes []any
	from []queryFrom
	// translate and postLoad are TranslateBehavior hooks applied when building
	// the query and after loading rows/entities.
	translate *translateQuery
	postLoad  []func(ctx context.Context, results []any) error
	// err is a finder's failure, returned when the query runs.
	err error
}

// queryOrder is one ORDER BY entry of a Query: a field with direction
// "ASC" or "DESC" (OrderByAsc, OrderByDesc), or with dir "" what OrderBy
// was given.
type queryOrder struct {
	field any
	dir   string
}

// queryCond is one call's conditions, with the types they bind with.
type queryCond struct {
	conditions any
	types      []map[string]string
}

// dirty drops the cached count and result, SelectQuery::_dirty: every
// method that changes what the query finds calls it.
func (q *Query[E]) dirty() {
	q.count = nil
	q.result, q.hasRes = nil, false
	q.buf, q.bufExtras, q.buffered = nil, nil, false
}

// ClearResult drops the result and the count the query keeps, so that
// the next All, First or Count reads the database again,
// SelectQuery::clearResult: for a query run again after rows changed.
func (q *Query[E]) ClearResult() *Query[E] {
	q.dirty()
	return q
}

// SetResult gives the query its result, SelectQuery::setResult: All (and
// First) return rows, passed through the formatters, instead of reading
// the database, and load no contained associations. It is for a
// Model.beforeFind listener that answers the query itself (a cache);
// Count still counts in the database. A builder method called after it
// drops the result, as it drops one the query read.
func (q *Query[E]) SetResult(rows []E) *Query[E] {
	q.buf, q.bufExtras, q.buffered = nil, nil, false
	q.result, q.hasRes = rows, true
	return q
}

// Clone returns a shallow-independent copy of the query (with cloned clauses
// and cleared result cache) so callers can reuse a base query across paginated
// batches or count/fetch passes without mutating the original.
func (q *Query[E]) Clone() *Query[E] {
	return q.clone()
}

// clone copies the query, its lists too, so that a listener changing the
// copy leaves q as it was. The copy has no result (SelectQuery::__clone):
// it runs when asked.
func (q *Query[E]) clone() *Query[E] {
	c := *q
	c.result, c.hasRes = nil, false
	c.buf, c.bufExtras, c.buffered = nil, nil, false
	c.where = slices.Clone(q.where)
	c.contain = slices.Clone(q.contain)
	c.format = slices.Clone(q.format)
	c.joins = slices.Clone(q.joins)
	c.order = slices.Clone(q.order)
	c.fields = slices.Clone(q.fields)
	c.distinctOn = slices.Clone(q.distinctOn)
	c.group = slices.Clone(q.group)
	c.having = slices.Clone(q.having)
	c.binds = slices.Clone(q.binds)
	c.sets = slices.Clone(q.sets)
	c.rawJoins = slices.Clone(q.rawJoins)
	c.ctes = slices.Clone(q.ctes)
	c.from = slices.Clone(q.from)
	c.postLoad = slices.Clone(q.postLoad)
	c.options = maps.Clone(q.options)
	if q.limit != nil {
		n := *q.limit
		c.limit = &n
	}
	return &c
}

// eagerLoaded marks a query Contain runs for an association.
func (q *Query[E]) eagerLoaded() *Query[E] {
	q.eager = true
	return q
}

// triggerBeforeFind dispatches Model.beforeFind on the query's table the
// first time the query runs, SelectQuery::triggerBeforeFind. fired is
// set before dispatching, so that a listener running the query does not
// dispatch again; a listener's error is kept as the query's (fail), so
// that running it again returns the error instead of reading without
// what the listener would have added. An error the query recorded during
// the dispatch (a listener's q.Find of a failing or unknown finder) stops
// the run the same way, though the listener returned nil. The event's "options" are a copy of
// the query's custom options (Options), as PHP passes new
// ArrayObject($this->_options): a listener reads them, and its changes to
// the copy do not reach the query.
func (q *Query[E]) triggerBeforeFind(ctx context.Context) error {
	if q.fired {
		return q.err
	}
	q.fired = true
	if _, err := q.table.dispatch(ctx, EventBeforeFind, map[string]any{"query": q, "options": q.Options(), "primary": !q.eager}); err != nil {
		q.fail(err)
		return err
	}
	return q.err
}

// Repository returns the table the query reads, Query::getRepository.
func (q *Query[E]) Repository() datasource.Repository { return q.table }

// OrderByAsc orders the entities by field, ascending, after the fields
// ordered by so far, SelectQuery::orderByAsc. Qualify the field with the
// alias (Table.AliasField); it must come from code, never from request
// input (the paginator checks a requested sort against the table's
// columns).
func (q *Query[E]) OrderByAsc(field string) *Query[E] {
	q.dirty()
	q.order = append(q.order, queryOrder{field: field, dir: "ASC"})
	return q
}

// OrderByDesc orders the entities by field, descending,
// SelectQuery::orderByDesc.
func (q *Query[E]) OrderByDesc(field string) *Query[E] {
	q.dirty()
	q.order = append(q.order, queryOrder{field: field, dir: "DESC"})
	return q
}

// Distinct makes the query find each entity once even when a join
// matches it several times (SELECT DISTINCT), SelectQuery::distinct.
func (q *Query[E]) Distinct() *Query[E] {
	q.dirty()
	q.distinct = true
	q.distinctOn = nil
	return q
}

// FormatMode says where FormatResults puts a formatter among those the
// query has, SelectQuery's APPEND, PREPEND and OVERWRITE.
type FormatMode int

const (
	// FormatAppend runs the formatter after the others.
	FormatAppend FormatMode = iota
	// FormatPrepend runs the formatter before the others.
	FormatPrepend
	// FormatOverwrite drops the others; with a nil formatter it only
	// drops them.
	FormatOverwrite
)

// Formatter formats the entities a query found, a callable given to
// SelectQuery::formatResults: it gets them and the query that ran
// (for a contained association joined into another query, that query),
// and returns the entities to give on. A formatter of a joined
// association must return as many entities as it got: they are put back
// into their sources' properties one for one.
type Formatter[E any] func(rows []E, q AnyQuery) []E

// FormatResults adds a formatter, SelectQuery::formatResults: All (and so
// First) passes the entities it found, with their contained associations
// loaded, through each formatter in turn and returns what the last one
// returns. A formatter fills fields the database does not hold (virtual
// fields such as a total of contained rows), or filters and reorders.
// A formatter added to the query of a contained association (its builder,
// or a Model.beforeFind listener on its table) formats that association's
// entities: those its own query read, or, for a belongsTo or hasOne
// joined into the source's query, those the join read, before the
// source's formatters run. Count ignores formatters. A nil formatter with
// another mode than FormatOverwrite is a programming error and panics, as
// CakePHP throws.
func (q *Query[E]) FormatResults(formatter Formatter[E], mode FormatMode) *Query[E] {
	if mode == FormatOverwrite {
		q.format = nil
	}
	if formatter == nil {
		if mode != FormatOverwrite {
			panic("orm: FormatResults: the formatter can be nil only with FormatOverwrite")
		}
		return q
	}
	if mode == FormatPrepend {
		q.format = append([]Formatter[E]{formatter}, q.format...)
		return q
	}
	q.format = append(q.format, formatter)
	return q
}

// Where adds conditions, joined by AND to earlier ones, in every form
// database.SelectQuery.Where takes (a map, SQL text, an Expression, a
// function building one), with types for the values of fields the
// table's columns do not type. Qualify fields with the alias
// (Table.AliasField) when the query may join other tables:
//
//	users.Find().Where(map[string]any{users.AliasField("email"): email}).First(ctx)
//
// Field names and SQL text must come from code; values are bound (Bind
// gives a placeholder in SQL text its value).
func (q *Query[E]) Where(conditions any, types ...map[string]string) *Query[E] {
	q.dirty()
	q.where = append(q.where, queryCond{conditions: conditions, types: types})
	return q
}

// Limit sets the most entities the query returns. Without a call to
// Limit the query has no limit; Limit(0) finds nothing, and a negative
// limit is an error when the query runs (database.SelectQuery.Limit).
func (q *Query[E]) Limit(n int) *Query[E] {
	q.dirty()
	q.limit = &n
	return q
}

// LimitValue returns the limit Limit set, and false when the query has
// none. It only reads the query: a caller that runs the query through
// First, Page or a paginator, which set a limit of their own, can tell
// beforehand that the query was limited to nothing (Limit(0)).
func (q *Query[E]) LimitValue() (n int, ok bool) {
	if q.limit == nil {
		return 0, false
	}
	return *q.limit, true
}

// Offset sets how many rows to skip; it needs a Limit.
func (q *Query[E]) Offset(n int) *Query[E] {
	q.dirty()
	q.offset = n
	return q
}

// Epilog sets SQL written at the end of the SELECT statement (for example
// "FOR UPDATE" or "FOR SHARE" on PostgreSQL/MySQL), SelectQuery::epilog.
// Pass nil to clear an existing epilog.
func (q *Query[E]) Epilog(expr any) *Query[E] {
	q.dirty()
	q.epilog = expr
	return q
}

// ForUpdate appends a "FOR UPDATE" row-locking epilog to the SELECT query.
// Use inside a database transaction (Connection.Transactional) on MySQL or
// PostgreSQL to lock selected rows until commit or rollback.
func (q *Query[E]) ForUpdate() *Query[E] {
	return q.Epilog("FOR UPDATE")
}

// DisableResultsCasting makes AllRows (and the underlying database
// query) return values without converting them through the table's
// column types, SelectQuery::disableResultsCasting. Contained queries
// inherit this setting unless their builder changes it.
func (q *Query[E]) DisableResultsCasting() *Query[E] {
	q.dirty()
	q.castDisabled = true
	return q
}

// EnableResultsCasting turns column-type result casting back on (the
// default), SelectQuery::enableResultsCasting.
func (q *Query[E]) EnableResultsCasting() *Query[E] {
	q.dirty()
	q.castDisabled = false
	return q
}

// ResultsCastingEnabled reports whether result casting is enabled,
// SelectQuery::isResultsCastingEnabled.
func (q *Query[E]) ResultsCastingEnabled() bool { return !q.castDisabled }

// First returns the first entity the query finds, or nil when it finds
// none, SelectQuery::first. On a query that has run (and not been
// changed since) it is the first entity of the kept result and reads
// nothing; otherwise First sets Limit(1) on the query itself, as CakePHP
// does, and runs it, so a later All on the same query finds one entity
// at most. The entity is the one All keeps, not a copy.
func (q *Query[E]) First(ctx context.Context) (*E, error) {
	if !q.buffered && !q.hasRes {
		q.Limit(1)
	}
	rows, err := q.All(ctx)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return &rows[0], nil
}

// FirstOrFail returns the first entity the query finds, or a
// *datasource.RecordNotFoundError when it finds none
// (SelectQuery::firstOrFail); a request that gets the error answers 404.
func (q *Query[E]) FirstOrFail(ctx context.Context) (*E, error) {
	e, err := q.First(ctx)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return nil, &datasource.RecordNotFoundError{Table: q.table.table}
	}
	return e, nil
}

// Count returns how many entities the query finds, ignoring its order,
// limit and offset, SelectQuery::count. A Distinct, grouped or combined
// (Union, Intersect) query, one with HAVING conditions and one selecting
// an expression is counted as a subquery, so that the count is of the
// rows it returns (database.SelectQuery.Count). Model.beforeFind is
// dispatched for a copy of the query (SelectQuery::cleanCopy), unless it
// was for q already; a Counter replaces the count query. The count is
// kept: a second Count runs no query unless the query was changed since
// (any builder method, Bind included).
func (q *Query[E]) Count(ctx context.Context) (int, error) {
	if q.err != nil {
		return 0, q.err
	}
	if q.count != nil {
		return *q.count, nil
	}
	n, err := q.performCount(ctx)
	if err != nil {
		return 0, err
	}
	q.count = &n
	return n, nil
}

// performCount counts in the database, or with the counter,
// SelectQuery::_performCount, on the query's clean copy.
func (q *Query[E]) performCount(ctx context.Context) (int, error) {
	c, err := q.CleanCopy(ctx)
	if err != nil {
		return 0, err
	}
	if q.counter != nil {
		return q.counter(ctx, c)
	}
	sq, _, _, err := c.selectQuery(ctx)
	if err != nil {
		return 0, err
	}
	n, err := sq.Count(ctx)
	return int(n), err
}

// CleanCopy returns a copy of the query after Model.beforeFind (dispatched
// for the copy unless it was for q), without its order, limit, offset,
// formatters, counter, auto fields, cached count and result,
// SelectQuery::cleanCopy: what Count runs, and a start for a subquery
// that keeps q's conditions, contain, joins and bound values. Changing
// the copy leaves q as it was. The error is a finder's or a beforeFind
// listener's.
func (q *Query[E]) CleanCopy(ctx context.Context) (*Query[E], error) {
	if q.err != nil {
		return nil, q.err
	}
	c := q.clone()
	if err := c.triggerBeforeFind(ctx); err != nil {
		return nil, err
	}
	c.order, c.limit, c.offset, c.format, c.postLoad, c.counter, c.count = nil, nil, 0, nil, nil, nil, nil
	c.autoFields = nil
	return c, nil
}

// selectQuery builds the database query: the selection (by default the
// entity's columns qualified by the alias, see Select), the association
// joins (join calls first, then the contained associations it joins),
// conditions, order, limit and offset; it also returns the join state,
// whose contain calls are left to load after it runs (the contained
// associations it did not join, those join builders added, and markers
// for the joined ones) and whose formats are the joined ones' formatters. The
// conditions bind values with the table's column types, by plain and by
// aliased name (SelectQuery::addDefaultTypes), so that a UUID string
// matches a binaryuuid column.
func (q *Query[E]) selectQuery(ctx context.Context) (*database.SelectQuery, []selectTarget, *joinState, error) {
	ctx, err := enterQueryBuild(ctx, q, q.table.alias)
	if err != nil {
		return nil, nil, nil, err
	}
	fields, err := entityFields[E]()
	if err != nil {
		return nil, nil, nil, err
	}
	conn, err := q.table.Connection()
	if err != nil {
		return nil, nil, nil, err
	}
	defaults, build, err := q.table.queryTypes(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	sq := conn.SelectQuery().SetDefaultTypes(defaults).SetTypeBuilder(build).FromAs(q.table.alias, q.fromSource())
	if q.castDisabled {
		sq.DisableResultsCasting()
	}
	q.addFrom(sq)
	var nodes []*joinNode
	for _, j := range q.joins {
		nodes = mergeJoinPath(nodes, j)
	}
	if err := q.addRawJoins(ctx, sq); err != nil {
		return nil, nil, nil, err
	}
	st := newJoinState(len(q.fields) == 0 || q.autoFieldsOn())
	if err := attachJoins(ctx, q.table, sq, q.table.alias, nodes, "", st); err != nil {
		return nil, nil, nil, err
	}
	if err := attachContain(ctx, q.table, sq, q.table.alias, q.contain, "", st); err != nil {
		return nil, nil, nil, err
	}
	for i := 0; i < len(st.pending); i++ {
		if err := st.pending[i](); err != nil {
			return nil, nil, nil, err
		}
	}
	selection, err := q.selection(ctx, fields)
	if err != nil {
		return nil, nil, nil, err
	}
	for _, f := range st.fields {
		if f.alias == "" {
			selection = append(selection, f)
		} else {
			selection = setSelectField(selection, f.alias, f.value)
		}
	}
	targets, err := q.selectTargets(selection, st)
	if err != nil {
		return nil, nil, nil, err
	}
	st.selected = make(map[string]bool, len(selection))
	for _, s := range selection {
		st.selected[s.alias] = true
	}
	for _, s := range selection {
		value := s.value
		if sub, ok := value.(subquerier); ok {
			if value, err = sub.subquery(ctx); err != nil {
				return nil, nil, nil, err
			}
		}
		if s.alias == "" {
			sq.Select(value)
		} else {
			sq.SelectAs(s.alias, value)
		}
	}
	for _, w := range q.where {
		sq.Where(w.conditions, w.types...)
	}
	if err := q.buildClauses(ctx, sq); err != nil {
		return nil, nil, nil, err
	}
	for _, o := range q.order {
		switch o.dir {
		case "ASC":
			sq.OrderByAsc(o.field)
		case "DESC":
			sq.OrderByDesc(o.field)
		default:
			sq.OrderBy(o.field)
		}
	}
	if q.translate != nil {
		if err := q.translate.applyMain(ctx, sq, q.table, q.table.alias, q.fields, q.autoFields, &targets, st); err != nil {
			return nil, nil, nil, err
		}
	}
	if q.build != nil {
		q.build(sq)
	}
	if len(q.distinctOn) > 0 {
		sq.DistinctOn(q.distinctOn...)
	} else {
		sq.Distinct(q.distinct)
	}
	sq.Offset(q.offset)
	if q.limit != nil {
		sq.Limit(*q.limit)
	}
	if q.epilog != nil {
		sq.Epilog(q.epilog)
	}
	return sq, targets, st, nil
}

// All runs the query and returns its rows as entities. Each column the
// entity has a field for is selected, qualified by the alias and quoted.
// Model.beforeFind is dispatched first, the first time the query runs.
// The query keeps the result (SelectQuery::_results): a second All
// returns the same slice without reading the database, until a builder
// method or ClearResult drops it. A query that finds nothing returns an
// empty slice, not nil, so that the result encodes as the JSON list [].
func (q *Query[E]) All(ctx context.Context) ([]E, error) {
	out, _, err := q.run(ctx)
	if err == nil && out == nil {
		out = []E{}
	}
	return out, err
}

// run is All, also returning the values of the q.extra columns build
// added to each row (none for a result set by SetResult).
func (q *Query[E]) run(ctx context.Context) ([]E, [][]any, error) {
	if q.err != nil {
		return nil, nil, q.err
	}
	if q.buffered {
		return q.buf, q.bufExtras, nil
	}
	preSet := q.hasRes
	if !preSet {
		cached, hit, err := fetchCached[[]E](ctx, q)
		if err != nil || hit {
			if hit {
				q.buf, q.bufExtras, q.buffered = cached, nil, true
			}
			return cached, nil, err
		}
		if err := q.triggerBeforeFind(ctx); err != nil {
			return nil, nil, err
		}
	}
	var out []E
	var extras [][]any
	if q.hasRes {
		out = slices.Clone(q.result)
	} else {
		sq, targets, st, err := q.selectQuery(ctx)
		if err != nil {
			return nil, nil, err
		}
		types, err := q.table.columnTypes(ctx)
		if err != nil {
			return nil, nil, err
		}
		rows, err := sq.Execute(ctx)
		if err != nil {
			return nil, nil, err
		}
		if out, extras, err = scanEntities[E](rows, targets, types, q.extra, q.table.alias, q.autoFieldsOff(), st.translateOverlays); err != nil {
			return nil, nil, err
		}
		sources := make([]any, len(out))
		for i := range out {
			sources[i] = &out[i]
		}
		if err := q.table.loadContained(ctx, sources, st.contain, q.containSource(st, sq)); err != nil {
			return nil, nil, err
		}
		// Association::_formatAssociationResults prepends each joined
		// association's formatter, so the deepest runs first.
		for i := len(st.formats) - 1; i >= 0; i-- {
			if err := st.formats[i](ctx, sources, q.Any()); err != nil {
				return nil, nil, err
			}
		}
		for _, fn := range q.postLoad {
			if err := fn(ctx, sources); err != nil {
				return nil, nil, err
			}
		}
		if q.hydrate != nil {
			if err := q.hydrate(ctx, sources, extras); err != nil {
				return nil, nil, err
			}
		}
	}
	for _, f := range q.format {
		out = f(out, q.Any())
	}
	if !preSet {
		storeCached(ctx, q, out)
	}
	q.buf, q.bufExtras, q.buffered = out, extras, true
	return out, extras, nil
}

// Cache makes All (and First, Shaped's All) read the query's result from
// a cache before the database, SelectQuery::cache: with a hit no SQL runs
// and no Model.beforeFind fires; with a miss the result, formatted, is
// stored under the cacher's key. The cached value is the []E All returns
// (a Shaped query's stages run on it after), or AllRows' rows, deeply
// copied on the way in and out, so no two callers share an entity. nil
// turns caching off, as cache(false). The cacher is kept by builder methods and copies; a
// query reading an association's junction columns is not cached. A fixed
// Key ignores Limit, Offset and other query clauses (include them in the
// key or use KeyFunc when caching paginated or varied queries).
//
//	q := articles.Find().Where(...).Cache(&datasource.QueryCacher{Key: "recent", Config: "default"})
func (q *Query[E]) Cache(c *datasource.QueryCacher) *Query[E] {
	q.cacher = c
	return q
}

// fetchCached reads the cached result R of q, which has a cacher: []E
// for All, []map[string]any for AllRows. A query with extra columns (an
// association's junction load) is not cached, its rows would come back
// without them. A cached value of another type is an error.
func fetchCached[R any, E any](ctx context.Context, q *Query[E]) (R, bool, error) {
	var out R
	if q.cacher == nil || q.extra != 0 {
		return out, false, nil
	}
	v, ok, err := q.cacher.Fetch(ctx, q.Any())
	if err != nil || !ok {
		return out, false, err
	}
	out, ok = v.(R)
	if !ok {
		return out, false, fmt.Errorf("orm: the query cache holds a %T for %s, not a %T", v, q.table.alias, out)
	}
	return deepCopy(out), true, nil
}

// GetAny implements AnyTable: loads the row with primary key key as a *E.
func (t *Table[E]) GetAny(ctx context.Context, key any, opts ...GetOptions) (any, error) {
	return t.Get(ctx, key, opts...)
}

// SaveAny implements AnyTable: saves entity (must be a *E) through Save.
func (t *Table[E]) SaveAny(ctx context.Context, entity any, opts ...SaveOption) (bool, error) {
	e, ok := entity.(*E)
	if !ok {
		return false, fmt.Errorf("orm: SaveAny on %s expected *%T, got %T", t.alias, *new(E), entity)
	}
	return t.Save(ctx, e, opts...)
}

// DeleteAny implements AnyTable: deletes entity (must be a *E) through Delete.
func (t *Table[E]) DeleteAny(ctx context.Context, entity any, opts ...DeleteOption) (bool, error) {
	e, ok := entity.(*E)
	if !ok {
		return false, fmt.Errorf("orm: DeleteAny on %s expected *%T, got %T", t.alias, *new(E), entity)
	}
	return t.Delete(ctx, e, opts...)
}

// storeCached stores a deep copy of result, what All or AllRows returns,
// with q's cacher (see fetchCached): the caller and the cache never share
// an entity or a row, and every hit gets a copy of its own. A failed
// write is not the query's failure: the result was read, and PHP ignores
// what QueryCacher::store reports; the next query reads the database.
func storeCached[R any, E any](ctx context.Context, q *Query[E], result R) {
	if q.cacher == nil || q.extra != 0 {
		return
	}
	_ = q.cacher.Store(ctx, q.Any(), deepCopy(result))
}
