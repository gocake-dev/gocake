---
title: "Connections and Datasources"
linkTitle: "Connections"
group: "Database"
weight: 10
description: "Named connections configured from a DSN, aliases that point the application at a test database, query results kept in a cache, and the errors of package datasource."
---

Package `github.com/gocake-dev/gocake/datasource` sits between the ORM
and the storage behind it. It keeps the application's connections under
names, builds each one the first time it is asked for, and holds the
types every repository shares: the locator of tables, the query cacher
and the errors a lookup returns. The SQL connection itself is
`*database.Connection` in `github.com/gocake-dev/gocake/database`,
which registers itself with the manager when the package is imported.

| CakePHP | gocake |
|---|---|
| `ConnectionManager::setConfig('default', [...])` | `datasource.SetConfig("default", config)` |
| `ConnectionManager::parseDsn($url)` | `datasource.ParseDSN(url)` |
| `ConnectionManager::get('default')` | `datasource.Get("default")` |
| `ConnectionManager::alias('test', 'default')` | `datasource.Alias("test", "default")` |
| `ConnectionManager::drop()`, `configured()` | `datasource.Drop`, `datasource.Configured` |
| `ConnectionRegistry` and a `className` | `datasource.RegisterClass(name, factory)` |
| `QueryCacher`, `$query->cache()` | `datasource.QueryCacher` |
| `RecordNotFoundException` | `*datasource.RecordNotFoundError` (404) |
| `InvalidPrimaryKeyException` | `*datasource.InvalidPrimaryKeyError` |
| `MissingDatasourceConfigException` | `datasource.ErrMissingConfig` |
| `MissingDatasourceException` | `datasource.ErrMissingDatasource` |

The rest of the package has pages of its own: [Table
Locator](/table-locator/) for `Locator`, `ModelAware` and the factory
locators, [Pagination](/pagination/) for `datasource/paging`, and
[Application Rules](/application-rules/) for the rules checker.

## Configuring a connection

A connection is configured from a map, usually built from a DSN such as
`sqlite:///tmp/app.sqlite`, `mysql://user:pass@host/db` or
`postgres://user:pass@host:5432/db`. The scheme picks the driver, the
path the database, and query-string parameters become further keys. A
map with a `url` key is parsed the same way, and keys written beside
`url` win over the DSN's:

```go
// Configure configures the connection "default" from a DSN such as
// DATABASE_URL. Keys set beside "url" win over the DSN's own: here the
// session time zone is UTC whatever the DSN's query string says. Nothing
// is opened until the first Get.
func Configure(dsn string) error {
	return datasource.SetConfig("default", map[string]any{
		"url":      dsn,
		"timezone": "UTC",
	})
}
```

A name can be configured once; configuring it again is an error wrapping
`core.ErrConfigExists` until `datasource.Drop` removes it (and closes the
connection, if one was built). `datasource.Get` builds the connection on
first use and returns the same one afterwards, so its pool is shared by
every table that names it. A name nobody configured is
`datasource.ErrMissingConfig`. `SetConnection` stores a connection that
already exists, and `SetFactory` a function that creates one.

`Get` returns the `datasource.Connection` interface, which a SQL
connection and any other kind of store implement. Code that runs SQL
asserts the concrete type:

```go
// Default returns the SQL connection configured as "default", following
// aliases.
func Default() (*database.Connection, error) {
	c, err := datasource.Get("default")
	if err != nil {
		return nil, err
	}
	conn, ok := c.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("the default connection is a %T, not a database connection", c)
	}
	return conn, nil
}
```

## Statements on every connection, file modes and SSL

A connection is a pool, and the pool opens server connections as it needs
them. The `init` key lists statements that each new server connection runs,
in order, before it is used; one that fails makes the connection fail:

```go
// ConfigureStrictMySQL configures the connection "default" so that every
// server connection its pool opens runs the init statements first: here
// MySQL's strict mode, which refuses a truncated value instead of storing
// it with a warning.
func ConfigureStrictMySQL(dsn string) error {
	return datasource.SetConfig("default", map[string]any{
		"url":  dsn,
		"init": []string{"SET SESSION sql_mode = 'STRICT_ALL_TABLES'"},
	})
}
```

In a DSN, `init[]=...` may be repeated. On MySQL and PostgreSQL the
`timezone` setting is applied after the init statements, so it wins over
an init statement that sets the session time zone too. Other driver
settings:

| Key | Driver | Effect |
|---|---|---|
| `mask` | SQLite | Permissions of a database file the connection creates (default `0644`; octal in a DSN). An existing file keeps its own. |
| `foreign_keys` | SQLite | Enforce `PRAGMA foreign_keys = ON` on every pooled connection (default `true`; pass `false` or `?foreign_keys=false` to opt out). |
| `journal_mode` | SQLite | Sets `PRAGMA journal_mode` (`WAL`, `DELETE`, `TRUNCATE`, `PERSIST`, `MEMORY`, `OFF`). Defaults to `WAL` on writable file-backed databases and leaves `:memory:` untouched. |
| `busy_timeout` | SQLite | Wait time in milliseconds on write lock contention (`PRAGMA busy_timeout`; default `5000`). |
| `ssl_key`, `ssl_cert` | MySQL | A client certificate; both are needed. |
| `ssl_ca` | MySQL | Use TLS and verify the server against this CA file. |
| `ssl` | PostgreSQL | Turn on the `ssl_*` keys below; without it they are ignored. |
| `ssl_mode` | PostgreSQL | libpq's `sslmode` (`allow` when `ssl` is on and no mode is set). |
| `ssl_key`, `ssl_cert`, `ssl_ca` | PostgreSQL | libpq's `sslkey`, `sslcert` and `sslrootcert`. |
| `max_open_conns` | All (addition to CakePHP) | Maps to `(*sql.DB).SetMaxOpenConns`. Zero leaves `database/sql`'s default untouched; private `:memory:` SQLite stays at `1`. |
| `max_idle_conns` | All (addition to CakePHP) | Maps to `(*sql.DB).SetMaxIdleConns`. Unset leaves `database/sql`'s default (`2`); `0` retains no idle connections. |
| `conn_max_lifetime` | All (addition to CakePHP) | Maps to `(*sql.DB).SetConnMaxLifetime` (`time.Duration` or Go duration string such as `"5m"`). |
| `conn_max_idle_time` | All (addition to CakePHP) | Maps to `(*sql.DB).SetConnMaxIdleTime` (`time.Duration` or Go duration string such as `"1m"`). |

The four pool keys (`max_open_conns`, `max_idle_conns`, `conn_max_lifetime`,
`conn_max_idle_time`, also accepted in camelCase) are a Go-specific addition to
CakePHP that configure each role's `database/sql` pool for MySQL, PostgreSQL,
and file-backed or shared-memory SQLite. Key and certificate files are read when the pool is set up, so a wrong
path is an error wrapping `database.ErrInvalidConfig` at the first
query rather than a failed handshake later. A key set to `nil` removes the
driver's default: `"encoding": nil` sends no character set. CakePHP's
`persistent` and `flags` are PDO settings and have no effect: the pool
keeps connections open, and the Go drivers take no PDO attributes.

## Read replicas

A connection can send reads to one database and writes to another. The
`read` and `write` keys hold the settings that differ for each role, and
every other key is shared by both. With either key present, each role gets
its own driver and its own pool of server connections:

```go
// ConfigureReplica configures the connection "default" on a primary
// database, with reads that ask for it sent to a replica: the "read" key
// holds only what differs for the read role, and the rest is shared.
func ConfigureReplica(primaryDSN, replicaHost string) error {
	return datasource.SetConfig("default", map[string]any{
		"url":  primaryDSN,
		"read": map[string]any{"host": replicaHost},
	})
}
```

Queries use the write role unless they ask for the read role, and only a
select query can ask. Raw `Execute` and `Query` always use the write role:

```go
// RecentTitles reads the latest article titles from the read role's
// database. Inside a transaction of the connection it reads the
// transaction's own server connection instead, so it sees its writes.
func RecentTitles(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	return conn.SelectQuery().UseReadRole().
		Select("title").From("articles").OrderByDesc("id").Limit(10).
		All(ctx)
}
```

`UseWriteRole` moves a query back to the write role, and
`ConnectionRole` reports a query's role. `RoleDriver(database.RoleRead)`
returns the read role's driver. Inside a `Transactional` or `Session`
function, every query runs on that function's server connection, whatever
its role. CakePHP sends those reads to the replica, which may not have the
transaction's writes yet. A connection registered under a name ending in
`:read` reports `RoleRead` from `Role()`.

## Pointing the application at a test database

An alias makes `Get` of one name return the connection configured under
another. Tests configure a `test` connection and alias it as `default`, so
every table that uses the default connection runs against the test
database without being told:

```go
// UseTestConnection makes every Get("default") return the connection
// configured as "test", and returns the function that undoes it.
func UseTestConnection() (restore func()) {
	datasource.Alias("test", "default")
	return func() { datasource.DropAlias("default") }
}
```

`datasource.GetWithoutAlias` skips the aliases, for code that must reach
the real connection.

## Other kinds of connection

A configuration's `className` names the factory that builds it; a DSN
selects `datasource.DatabaseConnection`, which package `database`
registers. A store of another kind registers its own factory once, from an
`init` function, with `datasource.RegisterClass("Feeds", factory)`, and its
configurations set `"className": "Feeds"`. A name that no factory was
registered under is `datasource.ErrMissingDatasource`.

## Drivers of your own

A configuration's `"driver"` is a name: `Sqlite`, `Mysql` and `Postgres`
are built in, and an application or a plugin adds its own with
`database.RegisterDriver(name, factory)` from an `init` function. The
factory receives the connection's settings. A driver of your own embeds
one of the built-in drivers and changes what it needs to; the SQL dialect,
the schema reader and migrations follow the driver it embeds. Registering
a name twice panics when the program starts.

```go
// StrictSqlite is SQLite with foreign keys enforced on every connection
// the pool opens. It embeds the built-in driver and so behaves like it in
// everything else.
type StrictSqlite struct{ *database.Sqlite }

func init() {
	database.RegisterDriver("StrictSqlite", func(config map[string]any) (database.Driver, error) {
		settings := maps.Clone(config)
		settings["init"] = []string{"PRAGMA foreign_keys = ON"}
		d, err := database.NewDriver("Sqlite", settings)
		if err != nil {
			return nil, err
		}
		return StrictSqlite{d.(*database.Sqlite)}, nil
	})
}
```

A configuration with `"driver": "StrictSqlite"` then gets it.

## Caching query results

A `datasource.QueryCacher` reads a query's results from a cache and stores
them there. Its key is `Key`, or what `KeyFunc` builds from the query; its
cache is `Engine`, or the cache configured under the name `Config` (see
`cache.SetConfig`):

```go
// NoteCount counts the notes of a user. The count is kept in the cache
// configured as "queries" under a key built from the user's id, so the
// database is asked once per user until the cache forgets the key.
func NoteCount(ctx context.Context, conn *database.Connection, userID int) (int, error) {
	cacher := &datasource.QueryCacher{
		KeyFunc: func(query any) string { return fmt.Sprintf("note_count_%d", query) },
		Config:  "queries",
	}
	if cached, ok, err := cacher.Fetch(ctx, userID); err != nil {
		return 0, err
	} else if ok {
		return cached.(int), nil
	}
	var count int
	rows, err := conn.Query(ctx, "SELECT COUNT(*) FROM notes WHERE user_id = ?", userID)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }() // rows.Err reports a failed read
	for rows.Next() {
		if err := rows.Scan(&count); err != nil {
			return 0, err
		}
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	return count, cacher.Store(ctx, userID, count)
}
```

```go
// ConfigureCache configures the "queries" cache NoteCount reads.
func ConfigureCache() error {
	return cache.SetConfig("queries", cache.NewArrayEngine(1000))
}
```

As in CakePHP, an empty cached value (nil, `false`, `""`, `0`, an empty
slice or map) counts as a miss, so a count of zero is asked of the
database every time. A cacher with no key, or a `KeyFunc` that returns
`""`, is `datasource.ErrCacheKey`.

## Logging queries

A connection can write every statement it runs to a `*slog.Logger`.
`SetLogger` installs one and turns logging on; the configuration key
`log` does the same when the connection is created (`true` for
`slog.Default()`, or a `*slog.Logger`). Each statement is one debug
record whose message names the connection and role, gives the duration
in milliseconds and the rows changed, and ends with the SQL with its
values written in:

```go
// LogQueries writes every statement conn runs to w as text, at the debug
// level, with the values bound to it written in. It returns a function
// that stops the logging.
func LogQueries(conn *database.Connection, w io.Writer) (stop func()) {
	handler := slog.NewTextHandler(w, &slog.HandlerOptions{Level: slog.LevelDebug})
	conn.SetLogger(slog.New(handler))
	return conn.DisableQueryLogging
}
```

The record carries two attributes: `scope` (`queriesLog` and
`cake.database.queries`) and `query`, the `*database.LoggedQuery` with the
SQL, the bound values, the duration and the error of a failed statement.
Failed statements are logged too. A transaction logs `BEGIN`, `COMMIT`
or `ROLLBACK`, and its save points as the statements they are. The rows
of a select are not read when it is logged, so its count is 0.

The log holds the values that were bound, so passwords and tokens reach
it unless `database.SetLoggedQueryRedactor` replaces them first. The
redactor rewrites the SQL and the values; the error text of a failed
statement (in the log and in a `*database.QueryError`) passes through it
too, and wherever the text quotes a value the redactor replaced, as
MySQL's "Duplicate entry" does, the replacement is written instead. A
value made with `database.Typed` reaches the redactor as the value it
wraps. Leave query logging off in production, or set a redactor.

## Transactions and work after commit

`Transactional(ctx, fn)` runs fn in a transaction that travels in the
context fn receives: statements run through that context take part in it.
It commits when fn returns nil and rolls back on an error or a panic. A
nested `Transactional` joins the outer transaction (or a save point, with
`EnableSavePoints(true)`).

Work that must wait until the data is durable, such as sending a mail
about it, is registered with `AfterCommit`. It runs after the outermost
commit, in the order registered, and is dropped if the transaction rolls
back. Outside a transaction it runs at once:

```go
// AddNote inserts a note in a transaction and calls notify with its body
// once the transaction has committed: if the insert or anything after it
// in the transaction fails, notify is never called.
func AddNote(ctx context.Context, conn *database.Connection, body string, notify func(string)) error {
	return conn.Transactional(ctx, func(ctx context.Context) error {
		if _, err := conn.Execute(ctx, "INSERT INTO notes (body) VALUES (?)", body); err != nil {
			return err
		}
		return conn.AfterCommit(ctx, func(context.Context) error {
			notify(body)
			return nil
		})
	})
}
```

After the callbacks, the connection dispatches the event
`database.EventAfterCommit` (`Connection.afterCommit`) on its own event
manager (`conn.EventManager()`), with the connection as subject, once per
outermost commit. A callback or listener that returns an error stops the
rest; the data is committed by then, so `Transactional` returns that
error wrapping `database.ErrAfterCommit`.

## Writing rows with foreign key checks off

Fixtures and imports often write a row before the row it references.
`DisableConstraints(ctx, fn)` runs fn with the foreign key checks off and
switches them on again when fn returns or panics:

```go
// LoadRows writes rows in the order given with foreign key checks off, so
// a row may come before the row it references and two tables may
// reference each other, as fixtures often do.
func LoadRows(ctx context.Context, conn *database.Connection, rows []Row) error {
	return conn.DisableConstraints(ctx, func(ctx context.Context) error {
		for _, r := range rows {
			if _, err := conn.Insert(ctx, r.Table, r.Values, nil); err != nil {
				return fmt.Errorf("load %s: %w", r.Table, err)
			}
		}
		return nil
	})
}
```

The setting belongs to one server connection, so fn runs on one (see
`Session`), and the statements it runs must use the context it receives.
Each database does it its own way, through the driver's
`DisableForeignKeySQL` and `EnableForeignKeySQL`:

- MySQL sets `foreign_key_checks` to 0, and SQLite `PRAGMA foreign_keys`
  to off. Neither looks back at the rows written meanwhile when the checks
  come on again. SQLite ignores the pragma inside a transaction, so
  inside one its keys stay enforced.
- PostgreSQL defers the checks to the end of a transaction, so fn runs in
  one, and only keys declared `DEFERRABLE` are deferred. When the checks
  come back, a row still lacking its referenced row fails the call and the
  transaction rolls back.

`DisableForeignKeys` and `EnableForeignKeys` run the two statements on
their own, for a context that already pins a connection or a transaction.

## Quick writes and typed values

For a one-off write there is no need to build a query: `Insert(ctx,
table, values, types)`, `Update(ctx, table, values, conditions, types)`
and `Delete(ctx, table, conditions, types)` build and run it. Values are
a map of column to value, conditions take what a query's `Where` takes
(nil means every row), and types name the database type a column's value
is bound with:

```go
// ArchiveBefore marks the posts published before day as archived and
// returns how many it changed. The types bind true as a boolean and day
// as a date, so only its calendar day reaches the database.
func ArchiveBefore(ctx context.Context, conn *database.Connection, day time.Time) (int64, error) {
	res, err := conn.Update(ctx, "posts",
		map[string]any{"archived": true},
		map[string]any{"published <": day},
		map[string]string{"archived": "boolean", "published": "date"})
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
```

Hand-written SQL passed to `Execute` or `Query` takes the same types:
wrap an argument in `database.Typed(value, typeName)` and it is converted
by that type before it is sent:

```go
// CountPublishedOn counts the posts published on day, binding it as a date
// in hand-written SQL.
func CountPublishedOn(ctx context.Context, conn *database.Connection, day time.Time) (int, error) {
	rows, err := conn.Query(ctx, "SELECT COUNT(*) FROM posts WHERE published = ?", database.Typed(day, "date"))
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	n := 0
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			return 0, err
		}
	}
	return n, rows.Err()
}
```

A type name nothing is mapped to converts the value as a string; a value
that has no string form is refused before the statement is sent.

## What the server supports

Some SQL depends on the server: MySQL has `INTERSECT` and `EXCEPT` only
from 8.0.31, SQLite has no `INTERSECT ALL`, PostgreSQL has no
`GROUP_CONCAT`. `conn.Supports(ctx, feature)` answers for the
connection's server, one of the `database.Feature...` constants (common
table expressions, window functions, JSON, `STRING_AGG`, the set
operations and more). The first call reads the server's version, which
`conn.ServerVersion(ctx)` returns; a MariaDB server's version keeps its
`-MariaDB` suffix, and `(*database.Mysql).IsMariadb` tells the two
apart. `database.CompareVersions` compares versions as the checks do.

```go
// UnarchivedIDs returns the ids of the posts that are not archived. It
// writes EXCEPT when the server has it, and NOT IN on MySQL before 8.0.31.
func UnarchivedIDs(ctx context.Context, conn *database.Connection) ([]int, error) {
	query := "SELECT id FROM posts WHERE id NOT IN (SELECT id FROM posts WHERE archived = ?) ORDER BY id"
	except, err := conn.Supports(ctx, database.FeatureExcept)
	if err != nil {
		return nil, err
	}
	if except {
		query = "SELECT id FROM posts EXCEPT SELECT id FROM posts WHERE archived = ? ORDER BY id"
	}
	rows, err := conn.Query(ctx, query, database.Typed(true, "boolean"))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int
	for rows.Next() {
		var id int
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}
```

## Lost connections and retries

A server can drop a connection while it sits in the pool: a restart, a
timeout for idle clients, a proxy. A statement run outside a
transaction that fails because its connection was lost is sent once
more on a working one, and the query log shows `connection=<name>
[RECONNECT]`. Only a plain read (`SELECT`, `SHOW`, `DESCRIBE`,
`VALUES`) is sent again once it reached the server: an `INSERT` whose
connection broke may already have run, so its error is returned rather
than risk a second row. Inside a transaction or a `Session` nothing is
sent again: the work or the settings that went with the connection are
gone, and the error is returned.

For errors that pass by themselves, such as a deadlock, run the work
through `core.NewCommandRetry` with a `database.NewErrorCodeWaitStrategy`:
it retries when the error carries one of the codes, after a pause.
`database.DriverErrorCode(err)` gives a database error's code (MySQL's
error number, PostgreSQL's SQLSTATE, SQLite's extended result code).

```go
// lostRace are the error codes of a transaction that lost a race with
// another writer: MySQL's deadlock and lock wait timeout, PostgreSQL's
// serialization failure and deadlock, SQLite's busy database.
var lostRace = []string{"1213", "1205", "40001", "40P01", "5"}

// ArchiveRetrying archives as ArchiveBefore does, in a transaction that is
// run again, up to three more times and a tenth of a second apart, when it
// loses a race.
func ArchiveRetrying(ctx context.Context, conn *database.Connection, day time.Time) (int64, error) {
	var n int64
	retry := core.NewCommandRetry(database.NewErrorCodeWaitStrategy(lostRace, 100*time.Millisecond), 3)
	err := retry.Run(ctx, func() error {
		return conn.Transactional(ctx, func(ctx context.Context) error {
			var err error
			n, err = ArchiveBefore(ctx, conn, day)
			return err
		})
	})
	return n, err
}
```

## Reading rows of hand-written SQL

`conn.Query` returns a `*database.Statement`, the same type a select
query's `Execute` returns. Read it as with database/sql, using `Next`, `Scan`
into typed variables and `Err`, or with the fetch methods (`FetchAssoc`,
`FetchNum`, `FetchColumn`, `Rows` and the `FetchAll` pair), which return
text as strings. Nothing converts the values of hand-written SQL through
types. Close the statement unless you read it to the end.
`stmt.Execute(ctx)` runs it again, closing the old cursor first, so you
can build the statement once and run it as often as you need. Passing
arguments to `Execute` replaces the old ones. Like every statement, it
runs in the transaction `ctx` carries.

```go
// PollQueue counts the pending jobs every time tick fires, until ctx ends
// or tick is closed, reporting each count. The statement is built once and
// run again each time; FetchColumn reads the count and Close frees the
// connection between polls.
func PollQueue(ctx context.Context, conn *database.Connection, tick <-chan time.Time, report func(int64)) error {
	stmt, err := conn.Query(ctx, "SELECT COUNT(*) FROM jobs WHERE done = ?", false)
	if err != nil {
		return err
	}
	defer func() { _ = stmt.Close() }()
	for {
		var pending int64
		if !stmt.Next() {
			return fmt.Errorf("no count: %w", stmt.Err())
		}
		if err := stmt.Scan(&pending); err != nil {
			return err
		}
		report(pending)
		if err := stmt.Close(); err != nil {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case _, ok := <-tick:
			if !ok {
				return nil
			}
		}
		if err := stmt.Execute(ctx); err != nil {
			return err
		}
	}
}
```

## Checking and dropping the connection

`conn.IsConnected(ctx)` reports whether the pool is open and the server
answers `SELECT 1`; it never opens a pool itself, so a connection that
has run nothing yet reports false. `conn.Disconnect()` closes the pool
and forgets the server version, but the connection stays usable: the
next statement, transaction or `Connect` opens a new pool. `Close` is
final, and when a transaction is still running it logs a warning first.

```go
// CheckHealth makes sure conn's server answers, for a readiness probe: a
// pool that does not answer is dropped and a fresh one opened.
func CheckHealth(ctx context.Context, conn *database.Connection) error {
	if conn.IsConnected(ctx) {
		return nil
	}
	if err := conn.Disconnect(); err != nil {
		return err
	}
	return conn.Connect(ctx)
}
```

## Literals in schema statements

Statements that change a table's structure take no placeholders, so a
value in them, such as a column default, is written as a literal.
`database.SchemaValue(driver, value)` writes one the way the connection's
database reads it: `nil` as `NULL`, booleans as `TRUE` and `FALSE`,
numbers bare (floats with at most 14 significant digits), and text quoted
by the driver. A numeric string is written bare only when it reads back
as the same text, so `"012"` and `"1e5"` stay quoted. An expression is
compiled in place, and a value with no literal form (a map, a slice) is
an error. `conn.Driver().Schema()` names the schema the connection works
in: the database on MySQL, the search path's schema on PostgreSQL.

```go
// CreateSettings creates a settings table whose value column defaults to
// fallback, written as a literal because DDL takes no placeholders. Text
// is quoted by the driver; numbers and booleans are written bare.
func CreateSettings(ctx context.Context, conn *database.Connection, fallback any) error {
	literal, err := database.SchemaValue(conn.Driver(), fallback)
	if err != nil {
		return err
	}
	_, err = conn.Execute(ctx, "CREATE TABLE settings (name VARCHAR(50) NOT NULL, value VARCHAR(100) DEFAULT "+literal+")")
	return err
}
```

## Creating tables from a schema

`schema.TableSchema` (package `github.com/gocake-dev/gocake/database/schema`)
describes a table: its columns, its primary, unique and foreign keys, its
check constraints and indexes, and options such as MySQL's engine.
`CreateSQL(conn)` writes the statements that create it in the dialect of
the connection's database, ready to run in order: SQLite and PostgreSQL get
a `CREATE TABLE` followed by one `CREATE INDEX` per index (and, on
PostgreSQL, a `COMMENT ON COLUMN` per commented column), while MySQL
declares everything in one statement. An integer `id` that alone is the
primary key auto-increments without being told: `AUTOINCREMENT` on
SQLite, `AUTO_INCREMENT` on MySQL, an identity column on PostgreSQL.

`DropSQL` and `TruncateSQL` write the statements that drop or empty the
table; truncating also restarts its numbering. `AddConstraintSQL` and
`DropConstraintSQL` write the `ALTER TABLE` statements that add or drop
its foreign keys on a table that already exists, so that tables referring
to each other can be created first; SQLite cannot alter constraints, so
there they write nothing. Each dialect's `ColumnSQL`, `ConstraintSQL` and
`IndexSQL` write the individual lines, through `schema.NewDialect(conn)`.

`Column`, `Index` and `Constraint` return copies. To change a column or a
key, pass the changed copy back to `AddColumn`, `AddIndex` or
`AddConstraint`, which replace the one of that name and check it again (an
unknown foreign key action is an error there). A column shows only the
fields its type carries: after `SetColumnType("id", schema.TypeString)` an
integer id no longer auto-increments, and it does again if it is retyped
back to an integer.

```go
// CreateComments creates a comments table from a schema.TableSchema: an
// auto-incrementing id, a post_id indexed and checked against posts, and
// the body. CreateSQL writes the statements in the connection's dialect;
// they are run in order.
func CreateComments(ctx context.Context, conn *database.Connection) error {
	comments := schema.NewTableSchema("comments",
		schema.Column{Name: "id", Type: schema.TypeInteger, Null: new(false)},
		schema.Column{Name: "post_id", Type: schema.TypeInteger, Null: new(false)},
		schema.Column{Name: "body", Type: schema.TypeText, Comment: "Markdown"})
	if err := comments.AddConstraint(&schema.Index{Name: "primary", Type: schema.ConstraintPrimary, Columns: []string{"id"}}); err != nil {
		return err
	}
	if err := comments.AddConstraint(&schema.ForeignKey{Name: "comments_post_fk", Columns: []string{"post_id"},
		ReferencedTable: "posts", ReferencedColumns: []string{"id"}, Delete: schema.ActionCascade}); err != nil {
		return err
	}
	if err := comments.AddIndex(schema.Index{Name: "comments_post_idx", Type: schema.IndexIndex, Columns: []string{"post_id"}}); err != nil {
		return err
	}
	statements, err := comments.CreateSQL(conn)
	if err != nil {
		return err
	}
	for _, sql := range statements {
		if _, err := conn.Execute(ctx, sql); err != nil {
			return err
		}
	}
	return nil
}
```

## Column types that declare their own columns

A column type of the application's own (mapped with `database.MapType`)
can decide how its columns are declared and how they read back, by also
implementing `schema.ColumnSchemaAware`. `ColumnSQL` writes the column's
line of a `CREATE TABLE`; `ConvertColumnDefinition` turns a column the
database describes with a type of that name into a `schema.Column`. Either
answers `false` to leave the column to the dialect. Only a mapped name is
consulted, so unmapped and built-in types are written as usual.

```go
// EmailType stores e-mail addresses as strings. It declares its own
// columns: VARCHAR(254), the longest address there is, whatever length the
// schema gives. A described column is left to the dialect.
type EmailType struct {
	*database.StringType
}

// ColumnSQL writes the column as VARCHAR(254), NOT NULL when the schema
// says so.
func (EmailType) ColumnSQL(t *schema.TableSchema, column string, driver database.Driver) (string, bool, error) {
	c, err := t.Column(column)
	if err != nil {
		return "", false, err
	}
	sql := driver.QuoteIdentifier(column) + " VARCHAR(254)"
	if c.Null != nil && !*c.Null {
		sql += " NOT NULL"
	}
	return sql, true, nil
}

// ConvertColumnDefinition leaves described columns to the dialect.
func (EmailType) ConvertColumnDefinition(schema.Column, database.Driver) (schema.Column, bool) {
	return schema.Column{}, false
}

// MapEmailType maps the column type "email" to EmailType, so that a
// TableSchema column of type "email" is declared by it.
func MapEmailType() {
	database.MapType("email", func(name string) database.Type {
		return EmailType{database.NewStringType(name)}
	})
}
```

## Reading a table's structure

`schema.NewCollection(conn)` reads the structure of the tables that already
exist. `ListTables` and `ListTablesWithoutViews` name them; `Describe`
returns a table's `TableSchema` as the database reports it: columns with
their types, lengths, defaults and nullability, the primary key, unique and
foreign keys, check constraints, indexes, and on MySQL the engine and
collation as options. A name may be qualified (`"other_db.posts"` on MySQL,
`"reporting.posts"` on PostgreSQL). Describing a table that does not exist
is an error wrapping `schema.ErrSchema`.

The dialect of `schema.NewDialect(conn)` answers narrower questions without
building the whole schema: `HasTable`, `HasColumn`, `HasIndex` (by columns
in order, by name, or both) and `HasForeignKey`. A missing table answers
false on every database.

```go
// DescribePosts reads the posts table back from the database: its columns
// in order and its primary key. A table that does not exist is an error
// wrapping schema.ErrSchema.
func DescribePosts(ctx context.Context, conn *database.Connection) (columns, primaryKey []string, err error) {
	collection, err := schema.NewCollection(conn)
	if err != nil {
		return nil, nil, err
	}
	posts, err := collection.Describe(ctx, "posts")
	if err != nil {
		return nil, nil, err
	}
	return posts.Columns(), posts.PrimaryKey(), nil
}
```

## Caching table descriptions

Describing a table asks the database several questions. A connection can
keep the answers in a cache instead: set `"cacheMetadata"` in its
configuration (true for the cache configuration named
`database.DefaultMetadataCache`, `_cake_model_`, or the name of another), or
call `conn.CacheMetadata(name)`; `""` turns it off. `schema.CollectionFor(conn)`
then returns a `*schema.CachedCollection`, which describes a table once and
afterwards reads it from the cache under `<prefix>_<table>`. The prefix is the
connection's name unless `"cacheKeyPrefix"` sets another, so two connections
can share one cache. `conn.SetCacher(engine)` hands the connection an engine
directly, without a named configuration. The cache keeps its own copy of
each description: changing the `TableSchema` you were given does not change
what the next caller reads.

`schema.NewCache(conn)` builds or clears the cached descriptions ahead of
time, for one table or (with `""`) every table: run `Build` after deploying
or migrating, so that requests do not all describe the same tables at once,
and `Clear` to make the next request read the database again. It turns the
connection's metadata cache on if it was off.

```go
// WarmMetadataCache keeps the descriptions of conn's tables in the engine
// configured as "_cake_model_" and describes every table now, so that the
// first requests after a deployment read the cache instead of the
// database. It returns the tables it described.
func WarmMetadataCache(ctx context.Context, conn *database.Connection) ([]string, error) {
	if err := cache.SetConfig(database.DefaultMetadataCache, cache.NewArrayEngine(0)); err != nil {
		return nil, err
	}
	conn.CacheMetadata(database.DefaultMetadataCache)
	metadata, err := schema.NewCache(conn)
	if err != nil {
		return nil, err
	}
	return metadata.Build(ctx, "")
}
```

## Errors

`*datasource.RecordNotFoundError` is what a lookup that must find a
record returns when it finds none. It answers a request with 404, so an
action can return it as it is. `*datasource.InvalidPrimaryKeyError` is a
primary key value that does not fit the table's key (nil, or the wrong
number of values); it is a programming error and answers with 500.
