package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
)

func init() {
	datasource.RegisterClass(datasource.DatabaseConnection, func(config map[string]any) (datasource.Connection, error) {
		return NewConnection(config)
	})
}

// ErrMissingConnection is returned when the database server cannot be reached.
var ErrMissingConnection = errors.New("missing database connection")

// Connection is a named connection to one database: a driver and a pool of
// server connections that is opened on first use and safe for concurrent use.
type Connection struct {
	// Dispatcher is the connection's event manager: it dispatches
	// "Connection.afterCommit" (EventAfterCommit) after each outermost
	// commit, with the connection as subject.
	event.Dispatcher

	config map[string]any
	driver Driver // the write role's driver
	// readDriver is the read role's driver: driver itself unless the
	// configuration has a "read" or "write" key.
	readDriver Driver

	mu     sync.Mutex
	db     *sql.DB // the write role's pool
	readDB *sql.DB // the read role's pool, when readDriver is not driver
	closed bool

	savePoints atomic.Bool

	// logger receives the statements run while logQueries is on.
	logger     atomic.Pointer[slog.Logger]
	logQueries atomic.Bool

	// version is the write role's server version, read on first use.
	version atomic.Pointer[string]

	// activeTx counts the outermost Transactional calls running now.
	activeTx atomic.Int64

	// metaMu guards metaCache (the metadata cache configuration, "" when
	// disabled) and cacher (the engine it resolved to, or SetCacher's).
	metaMu    sync.Mutex
	metaCache string
	cacher    cache.Engine
}

// EnableSavePoints sets whether a nested Transactional runs in a save
// point (Connection::enableSavePoints). Every gocake driver supports save
// points, so SavePointsEnabled reports what was set. The setting is read
// when a nested Transactional starts; set it when the connection is
// configured, not while transactions run.
func (c *Connection) EnableSavePoints(enable bool) { c.savePoints.Store(enable) }

// SavePointsEnabled reports whether nested transactions use save points
// (Connection::isSavePointsEnabled).
func (c *Connection) SavePointsEnabled() bool { return c.savePoints.Load() }

// Role is the connection role a query runs with: RoleWrite (the default)
// or RoleRead, CakePHP's Connection::ROLE_WRITE and ROLE_READ.
type Role string

// The connection roles.
const (
	RoleRead  Role = "read"
	RoleWrite Role = "write"
)

// NewConnection creates a connection from a configuration map, as
// datasource.ParseDSN produces it: "driver" names the driver ("Sqlite",
// "Mysql" or "Postgres") and "name" the connection. Nothing is opened yet.
//
// Optional "read" and "write" keys hold settings (maps) for the read and
// the write role, over the shared ones: with either key present, each role
// has its own driver and pool of server connections, even when their
// settings are the same; without them both roles share one. Queries run
// with the write role unless a SelectQuery asks for the read one.
func NewConnection(config map[string]any) (*Connection, error) {
	name, _ := config["driver"].(string)
	connection, _ := config["name"].(string)
	shared := maps.Clone(config)
	for _, k := range []string{"className", "driver", "cacheMetaData", "cacheKeyPrefix", "read", "write", "log"} {
		delete(shared, k)
	}
	roleConfig := func(role Role) (map[string]any, error) {
		out := maps.Clone(shared)
		switch own := config[string(role)].(type) {
		case nil:
		case map[string]any:
			maps.Copy(out, own)
		default:
			return nil, fmt.Errorf("%w: connection `%s`: %q must be a map of settings, not %T", ErrInvalidConfig, connection, role, own)
		}
		out["_role"] = string(role)
		return out, nil
	}
	writeConfig, err := roleConfig(RoleWrite)
	if err != nil {
		return nil, err
	}
	write, err := NewDriver(name, writeConfig)
	if err != nil {
		return nil, err
	}
	logger, err := configLogger(connection, config["log"])
	if err != nil {
		return nil, err
	}
	c := &Connection{config: maps.Clone(config), driver: write, readDriver: write,
		metaCache: metadataCacheConfig(config["cacheMetadata"])}
	c.SetLogger(logger)
	_, hasRead := config["read"]
	_, hasWrite := config["write"]
	if hasRead || hasWrite {
		readConfig, err := roleConfig(RoleRead)
		if err != nil {
			return nil, err
		}
		if c.readDriver, err = NewDriver(name, readConfig); err != nil {
			return nil, err
		}
	}
	return c, nil
}

// Open creates a connection from a DSN URL such as DATABASE_URL.
func Open(name, dsn string) (*Connection, error) {
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		return nil, err
	}
	config["name"] = name
	return NewConnection(config)
}

// ConfigName implements datasource.Connection.
func (c *Connection) ConfigName() string {
	name, _ := c.config["name"].(string)
	return name
}

// Config returns a copy of the configuration the connection was created from.
func (c *Connection) Config() map[string]any { return maps.Clone(c.config) }

// Driver returns the connection's driver: the write role's
// (Connection::getDriver()).
func (c *Connection) Driver() Driver { return c.driver }

// RoleDriver returns the driver of a role (Connection::getDriver($role)):
// the read role's is the write role's unless the configuration has a
// "read" or "write" key. A role other than RoleRead is the write role.
func (c *Connection) RoleDriver(role Role) Driver {
	if role == RoleRead {
		return c.readDriver
	}
	return c.driver
}

// Role reports the role a connection manager name gives the connection
// (Connection::role): RoleRead when it ends in ":read", RoleWrite
// otherwise.
func (c *Connection) Role() Role {
	if strings.HasSuffix(c.ConfigName(), ":read") {
		return RoleRead
	}
	return RoleWrite
}

// pool returns the write role's connection pool, creating it on first use.
func (c *Connection) pool() (*sql.DB, error) { return c.rolePool(RoleWrite) }

// rolePool returns the connection pool of a role, creating it on first
// use. Without separate role settings both roles share the write pool.
func (c *Connection) rolePool(role Role) (*sql.DB, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil, fmt.Errorf("%w: connection `%s` is closed", ErrMissingConnection, c.ConfigName())
	}
	d, dst := c.driver, &c.db
	if role == RoleRead && c.readDriver != c.driver {
		d, dst = c.readDriver, &c.readDB
	}
	if *dst != nil {
		return *dst, nil
	}
	c.mu.Unlock()
	connector, err := d.Connector()
	c.mu.Lock()
	if err != nil {
		return nil, fmt.Errorf("%w: connection to %s could not be established: %w", ErrMissingConnection, d.Name(), err)
	}
	if c.closed {
		return nil, fmt.Errorf("%w: connection closed", ErrMissingConnection)
	}
	if *dst != nil {
		return *dst, nil
	}
	db := sql.OpenDB(connector)
	cfg := d.Config()
	if n := d.MaxOpenConns(); n > 0 {
		db.SetMaxOpenConns(n)
	}
	if cfg.MaxIdleConns != nil {
		db.SetMaxIdleConns(*cfg.MaxIdleConns)
	}
	if cfg.ConnMaxLifetime > 0 {
		db.SetConnMaxLifetime(cfg.ConnMaxLifetime)
	}
	if cfg.ConnMaxIdleTime > 0 {
		db.SetConnMaxIdleTime(cfg.ConnMaxIdleTime)
	}
	*dst = db
	return db, nil
}

// Connect makes sure the server can be reached: the write role's, and the
// read role's when it has its own settings.
func (c *Connection) Connect(ctx context.Context) error {
	roles := []Role{RoleWrite}
	if c.readDriver != c.driver {
		roles = append(roles, RoleRead)
	}
	for _, role := range roles {
		db, err := c.rolePool(role)
		if err != nil {
			return err
		}
		if err := db.PingContext(ctx); err != nil {
			return fmt.Errorf("%w: connection to %s could not be established: %w", ErrMissingConnection, c.RoleDriver(role).Name(), err)
		}
	}
	return nil
}

// QueryError is a statement the database refused (CakePHP's
// QueryException): the statement as a LoggedQuery (its SQL, bound values
// and the driver that ran it) and the driver's error. Its message is
// "[connection] error\nQuery: interpolated SQL", values included; the
// driver's error text and the SQL both pass through the LoggedQuery
// redactor first. It is for logs, not for responses.
type QueryError struct {
	// Query is the statement that failed. A QueryError built from bare
	// SQL has a LoggedQuery with only Query set.
	Query *LoggedQuery
	// Err is the error the driver returned.
	Err error
}

// newQueryError is the QueryError for a statement driver d ran with args.
func newQueryError(d Driver, query string, args []any, err error) *QueryError {
	return &QueryError{Query: &LoggedQuery{Driver: d, Query: query, Params: loggedArgs(args)}, Err: err}
}

func (e *QueryError) Error() string {
	message := fmt.Sprint(e.Err)
	query := e.Query
	if query == nil {
		query = &LoggedQuery{}
	}
	if redacted, err := query.redactText(message); err != nil {
		message = "[error not shown: " + err.Error() + "]"
	} else {
		message = redacted
	}
	if name := e.ConnectionName(); name != "" {
		message = "[" + name + "] " + message
	}
	return message + "\nQuery: " + e.QueryString()
}

// Unwrap returns the driver's error.
func (e *QueryError) Unwrap() error { return e.Err }

// ConnectionName is the name of the connection that ran the statement, ""
// when the error does not know the driver.
func (e *QueryError) ConnectionName() string {
	if e.Query == nil {
		return ""
	}
	return e.Query.ConnectionName()
}

// QueryString is the statement with its values interpolated (LoggedQuery's
// String), "" when there is none.
func (e *QueryError) QueryString() string {
	if e.Query == nil {
		return ""
	}
	return e.Query.String()
}

// querier is what Execute and Query run statements on: the pool, or the
// transaction that ctx carries.
type querier interface {
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// txKey is the context key of a connection's transaction.
type txKey struct{ c *Connection }

// levelKey is the context key of the nesting level of a connection's
// transaction: 0 (absent) in the outermost Transactional, 1 in the first
// nested one, and so on. It names the save points.
type levelKey struct{ c *Connection }

// txState is the transaction a context carries: the *sql.Tx and whether a
// nested Transactional failed, which makes the outermost commit impossible
// (CakePHP's nestedTransactionRollbackException).
type txState struct {
	tx             *sql.Tx
	nestedRollback atomic.Bool

	// afterCommit holds the AfterCommit callbacks, run after the commit
	// and dropped by a rollback.
	mu          sync.Mutex
	afterCommit []func(ctx context.Context) error
	finished    bool
}

// ErrNestedTransactionRollback is wrapped by the error of an outermost
// Transactional whose function returned nil after a nested Transactional
// of the same transaction failed: the transaction is rolled back instead
// of committed. CakePHP's NestedTransactionRollbackException.
var ErrNestedTransactionRollback = errors.New("cannot commit transaction: a nested transaction was rolled back")

// txFrom returns the transaction ctx carries for c, or nil.
func (c *Connection) txFrom(ctx context.Context) *txState {
	st, _ := ctx.Value(txKey{c}).(*txState)
	return st
}

// sessionKey is the context key of the server connection Session pinned.
type sessionKey struct{ c *Connection }

// sessionFrom returns the server connection ctx pins for c, or nil.
func (c *Connection) sessionFrom(ctx context.Context) *sql.Conn {
	conn, _ := ctx.Value(sessionKey{c}).(*sql.Conn)
	return conn
}

// querier returns the transaction ctx carries for this connection, the
// server connection it pins, or the role's pool. A transaction or session
// is on the write role's pool and wins over the role, so a read inside a
// transaction sees the transaction's writes (CakePHP would send it to the
// read driver).
func (c *Connection) querier(ctx context.Context, role Role) (querier, error) {
	if st := c.txFrom(ctx); st != nil {
		return st.tx, nil
	}
	if conn := c.sessionFrom(ctx); conn != nil {
		return conn, nil
	}
	return c.rolePool(role)
}

// Session runs fn on one server connection of the pool: statements and
// transactions run through the context fn receives all use it, so
// per-connection settings (SQLite's PRAGMA foreign_keys, say) made in fn
// hold for everything fn does. A CakePHP Connection is a single PDO
// connection, so it needs no such thing; a Go Connection is a pool. Inside
// a transaction or another Session of this connection, fn runs in that
// one. The server connection goes back to the pool when fn returns, with
// whatever settings fn left on it.
func (c *Connection) Session(ctx context.Context, fn func(ctx context.Context) error) error {
	if c.txFrom(ctx) != nil || c.sessionFrom(ctx) != nil {
		return fn(ctx)
	}
	db, err := c.pool()
	if err != nil {
		return err
	}
	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("pin a connection: %w", err)
	}
	defer func() { _ = conn.Close() }()
	return fn(context.WithValue(ctx, sessionKey{c}, conn))
}

// ErrNoSession is returned by DiscardSession when ctx pins no server
// connection of the Connection.
var ErrNoSession = errors.New("the context pins no server connection")

// DiscardSession closes the server connection ctx pins (see Session)
// instead of letting it go back to the pool, for when fn changed a
// per-connection setting and could not change it back. Statements run
// through ctx afterwards fail; the pool opens a fresh connection for the
// next caller.
func (c *Connection) DiscardSession(ctx context.Context) error {
	conn := c.sessionFrom(ctx)
	if conn == nil {
		return ErrNoSession
	}
	err := conn.Raw(func(any) error { return driver.ErrBadConn })
	if errors.Is(err, driver.ErrBadConn) {
		return nil
	}
	return err
}

// InTransaction reports whether ctx carries a transaction of this
// connection.
func (c *Connection) InTransaction(ctx context.Context) bool {
	return c.txFrom(ctx) != nil
}

// Transactional runs fn in a transaction: statements run through the
// context fn receives take part in it. The transaction is committed when fn
// returns nil and rolled back when it returns an error or panics (the panic
// continues).
//
// Inside a transaction of the same connection, fn runs in that
// transaction. Without save points (the default) its error is returned and
// marks the transaction rollback-only, so the outermost call rolls back
// and returns an error wrapping ErrNestedTransactionRollback even if its
// own fn returns nil, Connection::transactional with a nested rollback. A
// caller that ignores a nested failure therefore cannot commit half of its
// work. With EnableSavePoints, fn runs in a save point instead: its
// failure rolls back only what fn did, and the outer transaction carries
// on (on PostgreSQL this also clears the abort a failed statement causes).
// A save point that cannot be created, released or rolled back still
// marks the transaction rollback-only.
//
// Nested calls must run one after another: save points are named after
// the nesting level, so goroutines sharing a transaction's context must
// not start nested transactions concurrently.
//
// A Go Connection is a pool shared by concurrent requests, so the
// transaction travels in the context instead of being state of the
// Connection, as it is in CakePHP.
func (c *Connection) Transactional(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	if st := c.txFrom(ctx); st != nil {
		level, _ := ctx.Value(levelKey{c}).(int)
		ctx = context.WithValue(ctx, levelKey{c}, level+1)
		if c.savePoints.Load() {
			return c.savePoint(ctx, st, strconv.Itoa(level+1), fn)
		}
		return st.nested(ctx, fn)
	}
	var tx *sql.Tx
	c.logStatement(ctx, "BEGIN")
	if conn := c.sessionFrom(ctx); conn != nil {
		tx, err = conn.BeginTx(ctx, nil)
	} else {
		// BEGIN changes nothing, so it is always safe to send again.
		tx, err = retrying(ctx, c, true, c.pool, func(db *sql.DB) (*sql.Tx, error) {
			return db.BeginTx(ctx, nil)
		})
	}
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	c.activeTx.Add(1)
	defer c.activeTx.Add(-1)
	committed := false
	defer func() {
		if !committed {
			c.logStatement(context.WithoutCancel(ctx), "ROLLBACK")
			_ = tx.Rollback()
		}
	}()
	st := &txState{tx: tx}
	defer func() { st.mu.Lock(); st.finished = true; st.mu.Unlock() }()
	if err := fn(context.WithValue(ctx, txKey{c}, st)); err != nil {
		return err
	}
	if st.nestedRollback.Load() {
		return fmt.Errorf("commit transaction: %w", ErrNestedTransactionRollback)
	}
	committed = true
	c.logStatement(ctx, "COMMIT")
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	st.mu.Lock()
	st.finished = true
	st.mu.Unlock()
	return c.afterCommitted(ctx, st)
}

// EventAfterCommit is the event a Connection dispatches after the
// outermost transaction commits (Connection.afterCommit), once its
// AfterCommit callbacks have run.
const EventAfterCommit = "Connection.afterCommit"

// ErrAfterCommit is wrapped by the error of a Transactional whose
// transaction committed but an AfterCommit callback or an
// EventAfterCommit listener then failed: the writes are kept.
var ErrAfterCommit = errors.New("after commit")

// AfterCommit registers fn to run after the outermost transaction ctx
// carries commits (Connection::afterCommit). Callbacks run in the order
// they were registered, with the context of the outermost Transactional
// (which no longer carries the transaction); a rollback of the whole
// transaction discards them. A callback registered in a save point that
// is rolled back still runs, as in CakePHP. The first callback that
// returns an error stops the rest and the event, and the outermost
// Transactional returns that error wrapping ErrAfterCommit. Outside a
// transaction fn runs at once and its error is returned.
func (c *Connection) AfterCommit(ctx context.Context, fn func(ctx context.Context) error) error {
	st := c.txFrom(ctx)
	if st == nil {
		return fn(ctx)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.finished {
		return fmt.Errorf("%w: transaction already finished", ErrAfterCommit)
	}
	st.afterCommit = append(st.afterCommit, fn)
	return nil
}

// afterCommitted runs the AfterCommit callbacks of the committed
// transaction st, then dispatches EventAfterCommit.
func (c *Connection) afterCommitted(ctx context.Context, st *txState) error {
	st.mu.Lock()
	callbacks := st.afterCommit
	st.afterCommit = nil
	st.mu.Unlock()
	for _, fn := range callbacks {
		if err := fn(ctx); err != nil {
			return fmt.Errorf("%w: %w", ErrAfterCommit, err)
		}
	}
	if _, err := c.DispatchEvent(ctx, EventAfterCommit, nil, c); err != nil {
		return fmt.Errorf("%w: %w", ErrAfterCommit, err)
	}
	return nil
}

// nested runs fn inside the transaction st, marking st rollback-only when
// fn returns an error or panics.
func (st *txState) nested(ctx context.Context, fn func(ctx context.Context) error) (err error) {
	ok := false
	defer func() {
		if !ok {
			st.nestedRollback.Store(true)
		}
	}()
	err = fn(ctx)
	ok = err == nil
	return err
}

// savePoint runs fn in the save point name of the transaction st
// (Connection::begin, commit and rollback with save points enabled): fn's
// error or panic rolls back to the save point and reaches the caller; its
// success releases the save point. A rolled-back save point is released as
// well: ROLLBACK TO keeps it, and PostgreSQL and SQLite stack save points
// of the same name, so every failed nested call would otherwise leave one
// behind until the outer transaction ends. A save point that cannot be
// created, released or rolled back marks st rollback-only.
func (c *Connection) savePoint(ctx context.Context, st *txState, name string, fn func(ctx context.Context) error) (err error) {
	if _, err := c.exec(ctx, st.tx, c.driver, c.driver.SavePointSQL(name), nil); err != nil {
		st.nestedRollback.Store(true)
		return fmt.Errorf("create save point: %w", err)
	}
	release := c.driver.ReleaseSavePointSQL(name)
	done := false
	defer func() {
		if done {
			return
		}
		// The caller's context may be cancelled already (often the reason
		// fn failed); the level is undone regardless.
		bg := context.WithoutCancel(ctx)
		var uerr error
		if _, rerr := c.exec(bg, st.tx, c.driver, c.driver.RollbackSavePointSQL(name), nil); rerr != nil {
			uerr = fmt.Errorf("roll back save point: %w", rerr)
		} else if release != "" {
			if _, rerr := c.exec(bg, st.tx, c.driver, release, nil); rerr != nil {
				uerr = fmt.Errorf("release save point: %w", rerr)
			}
		}
		if uerr != nil {
			st.nestedRollback.Store(true)
			if err != nil {
				err = errors.Join(err, uerr)
			}
		}
	}()
	if err := fn(ctx); err != nil {
		return err
	}
	if release != "" {
		if _, err := c.exec(ctx, st.tx, c.driver, release, nil); err != nil {
			st.nestedRollback.Store(true)
			return fmt.Errorf("release save point: %w", err)
		}
	}
	done = true
	return nil
}

// Execute runs a statement that returns no rows. Placeholders are written
// "?" whatever the driver; an argument made with Typed is converted by its
// type first. It runs in the transaction ctx carries, if any. Outside a
// transaction or Session, a statement that failed because the server
// connection was lost is sent once more (ReconnectStrategy) if it is a
// plain read or never reached the server; Query does the same.
// A string argument that is not valid text is refused before the statement
// is sent (InvalidTextError).
func (c *Connection) Execute(ctx context.Context, query string, args ...any) (sql.Result, error) {
	cast, err := castArgs(args, c.driver)
	if err != nil {
		return nil, newQueryError(c.driver, query, args, err)
	}
	args, err = resolveValuers(cast)
	if err != nil {
		return nil, newQueryError(c.driver, query, cast, err)
	}
	if err := checkText(args); err != nil {
		return nil, newQueryError(c.driver, query, args, err)
	}
	prepare := func() (querier, error) { return c.querier(ctx, RoleWrite) }
	return retrying(ctx, c, resendable(query), prepare, func(db querier) (sql.Result, error) {
		res, err := c.exec(ctx, db, c.driver, query, args)
		if err != nil {
			return nil, newQueryError(c.driver, query, args, err)
		}
		return res, nil
	})
}

// Query runs a statement that returns rows and returns them as a
// Statement (Connection::execute of a statement with a result): read them
// with Next and Scan into typed variables, or with the fetch methods as
// maps and lists; nothing converts them through types. Placeholders are
// written "?" whatever the driver; Typed arguments are converted as
// Execute's are. The caller closes the statement, or reads it to the end.
// It runs in the transaction ctx carries, if any. String arguments are
// checked as Execute's are.
//
// The statement holds a connection until it is closed. On a private
// ":memory:" SQLite database the pool has one connection, so another
// statement while one is open, or one run inside Transactional on a
// context that does not carry the transaction, waits forever.
func (c *Connection) Query(ctx context.Context, query string, args ...any) (*Statement, error) {
	run := c.rerun(RoleWrite, query)
	rows, err := run(ctx, args)
	if err != nil {
		return nil, err
	}
	return newStatement(rows, run, query, args, nil, false, c.driver, nil)
}

// rerun returns the function a Statement runs query with on role's pool
// (or ctx's transaction or session), for the first time and again.
func (c *Connection) rerun(role Role, query string) func(context.Context, []any) (*sql.Rows, error) {
	return func(ctx context.Context, args []any) (*sql.Rows, error) {
		return c.roleQuery(ctx, role, query, args...)
	}
}

// roleQuery runs on the role, using the transaction or session in ctx first.
func (c *Connection) roleQuery(ctx context.Context, role Role, query string, args ...any) (*sql.Rows, error) {
	cast, err := castArgs(args, c.RoleDriver(role))
	if err != nil {
		return nil, newQueryError(c.RoleDriver(role), query, args, err)
	}
	args, err = resolveValuers(cast)
	if err != nil {
		return nil, newQueryError(c.RoleDriver(role), query, cast, err)
	}
	if err := checkText(args); err != nil {
		return nil, newQueryError(c.RoleDriver(role), query, args, err)
	}
	prepare := func() (querier, error) { return c.querier(ctx, role) }
	return retrying(ctx, c, resendable(query), prepare, func(db querier) (*sql.Rows, error) {
		rows, err := c.query(ctx, db, c.RoleDriver(role), query, args)
		if err != nil {
			return nil, newQueryError(c.RoleDriver(role), query, args, err)
		}
		return rows, nil
	})
}

// ServerVersion returns the version of the write role's server as its
// driver normalizes it (Driver::version): asked on the first call, then
// remembered. A failed query is not remembered.
func (c *Connection) ServerVersion(ctx context.Context) (string, error) {
	if v := c.version.Load(); v != nil {
		return *v, nil
	}
	var raw string
	rows, err := c.Query(ctx, c.driver.VersionQuery())
	if err != nil {
		return "", err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return "", err
		}
		return "", fmt.Errorf("%s: %q returned no row", c.driver.Name(), c.driver.VersionQuery())
	}
	if err := rows.Scan(&raw); err != nil {
		return "", err
	}
	v := c.driver.NormalizeVersion(raw)
	c.version.Store(&v)
	return v, nil
}

// Supports reports whether the write role's database has a feature
// (Driver::supports), reading the server version when the answer depends
// on it.
func (c *Connection) Supports(ctx context.Context, feature DriverFeature) (bool, error) {
	version, err := c.ServerVersion(ctx)
	if err != nil {
		return false, err
	}
	return c.driver.Supports(feature, version), nil
}

// QuoteIdentifier quotes a table or column name for this connection's driver.
func (c *Connection) QuoteIdentifier(identifier string) string {
	return c.driver.QuoteIdentifier(identifier)
}

// IsConnected reports whether the write role's pool is open and its server
// answers `SELECT 1` (Driver::isConnected). It does not open a pool: a
// connection that has run nothing yet, or was disconnected, reports false.
func (c *Connection) IsConnected(ctx context.Context) bool {
	c.mu.Lock()
	db := c.db
	c.mu.Unlock()
	if db == nil {
		return false
	}
	var one int
	return db.QueryRowContext(ctx, "SELECT 1").Scan(&one) == nil
}

// Disconnect closes the pools and forgets the server version
// (Driver::disconnect). Unlike Close the connection stays usable: the next
// statement opens a new pool. A transaction or Session running meanwhile
// keeps its server connection until it ends. Disconnect must not run
// concurrently with statements acquiring a pool: a pool acquired just before
// Disconnect may close before the statement starts.
func (c *Connection) Disconnect() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.version.Store(nil)
	return c.closePools()
}

// ActiveTransactionWarning is the message Close logs, at warning level,
// when an outermost Transactional is still running
// (Connection::__destruct).
const ActiveTransactionWarning = "The connection is going to be closed but there is an active transaction."

// Close closes the pools. The connection cannot be used afterwards. When a
// transaction is still running, Close first logs ActiveTransactionWarning
// to the connection's logger (slog.Default() without one, whether query
// logging is on or not).
func (c *Connection) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.activeTx.Load() > 0 {
		logger := c.logger.Load()
		if logger == nil {
			logger = slog.Default()
		}
		logger.LogAttrs(context.Background(), slog.LevelWarn, ActiveTransactionWarning,
			slog.String("connection", c.ConfigName()))
	}
	c.closed = true
	c.version.Store(nil)
	return c.closePools()
}

// closePools closes and forgets both pools; c.mu is held.
func (c *Connection) closePools() error {
	var errs []error
	for _, db := range []**sql.DB{&c.db, &c.readDB} {
		if *db != nil {
			errs = append(errs, (*db).Close())
			*db = nil
		}
	}
	return errors.Join(errs...)
}
