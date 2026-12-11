// Package database talks to SQL databases: drivers for SQLite, MySQL/MariaDB
// and PostgreSQL, and the Connection that runs statements on them. Every
// call that reaches the database takes a context.Context, so cancelling a
// request cancels its queries.
package database

import (
	"context"
	sqldriver "database/sql/driver"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/core"
)

// Driver is one SQL dialect and the way to reach its server.
type Driver interface {
	// Name is the driver's name as configurations spell it: "Sqlite",
	// "Mysql" or "Postgres".
	Name() string
	// Config is the configuration the driver was created with, defaults
	// included.
	Config() DriverConfig
	// Schema is the schema the driver works in (CakePHP's
	// Driver::schema): MySQL's database, PostgreSQL's search_path schema
	// ("public" by default), and for SQLite the "schema" setting, which
	// is empty unless configured.
	Schema() string
	// Connector opens connections to the configured database. It does not
	// connect by itself.
	Connector() (sqldriver.Connector, error)
	// MaxOpenConns limits the connection pool; 0 means no limit.
	MaxOpenConns() int
	// QuoteIdentifier quotes a table or column name.
	QuoteIdentifier(identifier string) string
	// Quote quotes a string value for inclusion in SQL. Prefer placeholders;
	// this is for statements that cannot have them.
	Quote(value string) string
	// Rebind turns the "?" placeholders of a statement into the driver's own.
	Rebind(query string) string
	// MaxAliasLength is the longest alias a query may give a field
	// (Driver::getMaxAliasLength); 0 means no limit. The ORM checks a
	// table's Alias__column names against it.
	MaxAliasLength() int
	// InsertIDReturning reports whether the id of an inserted row is read
	// with INSERT ... RETURNING instead of the driver's last insert id.
	InsertIDReturning() bool
	// SavePointSQL creates the save point name inside a transaction.
	SavePointSQL(name string) string
	// ReleaseSavePointSQL releases the save point name; "" when the
	// database has no such statement.
	ReleaseSavePointSQL(name string) string
	// RollbackSavePointSQL rolls the transaction back to the save point
	// name.
	RollbackSavePointSQL(name string) string
	// DisableForeignKeySQL is the statement that stops the session
	// checking foreign keys; EnableForeignKeySQL starts it again (see
	// Connection.DisableConstraints).
	DisableForeignKeySQL() string
	// EnableForeignKeySQL is the statement that checks foreign keys again.
	EnableForeignKeySQL() string
	// Supports reports whether the database has a feature. version is
	// the server's (Connection.ServerVersion); features that do not
	// depend on it ignore it. Connection.Supports asks with the
	// connection's own server version.
	Supports(feature DriverFeature, version string) bool
	// VersionQuery is the statement that reads the server's version.
	VersionQuery() string
	// NormalizeVersion turns the version the server reports into the one
	// Supports compares.
	NormalizeVersion(raw string) string
	// TranslateExpression rewrites one node of an expression tree, in
	// place, into the driver's dialect (a function's name or syntax). Use
	// Translate, which applies it to a copy of a whole tree.
	TranslateExpression(e Expression)
	// supportsDistinctOn reports whether SELECT DISTINCT ON (fields) is
	// written as it is; otherwise its fields become the GROUP BY clause.
	supportsDistinctOn() bool
	// havingWithoutAliases reports whether select aliases in HAVING are
	// replaced by the expressions they name (PostgresCompiler).
	havingWithoutAliases() bool
}

// standardSavePoints is the save point SQL that SQLite, MySQL and
// PostgreSQL share (CakePHP's Driver::savePointSQL and its siblings). The
// name is a nesting level, so the statements are never built from input.
type standardSavePoints struct{}

// SavePointSQL implements Driver.
func (standardSavePoints) SavePointSQL(name string) string { return "SAVEPOINT LEVEL" + name }

// ReleaseSavePointSQL implements Driver.
func (standardSavePoints) ReleaseSavePointSQL(name string) string {
	return "RELEASE SAVEPOINT LEVEL" + name
}

// RollbackSavePointSQL implements Driver.
func (standardSavePoints) RollbackSavePointSQL(name string) string {
	return "ROLLBACK TO SAVEPOINT LEVEL" + name
}

// DriverConfig is the typed form of a connection configuration's driver
// settings. The zero value of a field means "use the driver's default".
type DriverConfig struct {
	// Name is the name of the connection the driver belongs to.
	Name string
	// Role is the connection role the driver serves (Driver::getRole):
	// RoleWrite unless the connection has separate read settings and this
	// is the read role's driver. It is read from the "_role" key, which
	// NewConnection sets.
	Role       Role
	Host       string
	Port       int
	Username   string
	Password   string
	Database   string
	UnixSocket string
	// Schema is PostgreSQL's search_path.
	Schema string
	// Encoding is the connection character set.
	Encoding string
	// Timezone is the session time zone, "UTC" or an offset such as "+02:00".
	Timezone string
	// Cache and Mode are SQLite's URI parameters, for shared in-memory
	// databases ("shared", "memory").
	Cache string
	Mode  string
	// Init holds statements run on every new server connection, in order,
	// before the pool hands it out (CakePHP's "init"). A failing one fails
	// the connection.
	Init []string
	// Mask is the permission SQLite gives a database file it creates
	// (CakePHP's "mask", 0644 by default); a file that exists is left as
	// it is.
	Mask os.FileMode
	// ForeignKeys controls whether SQLite enforces foreign key constraints
	// (PRAGMA foreign_keys = ON) on every pooled connection. Nil uses the
	// driver default (enabled on SQLite); set to false (or pass
	// "foreign_keys": false / ?foreign_keys=false) to opt out.
	ForeignKeys *bool
	// JournalMode sets SQLite's PRAGMA journal_mode ("WAL", "DELETE",
	// "TRUNCATE", "PERSIST", "MEMORY", "OFF"). Empty defaults to "WAL" on
	// writable file-backed SQLite databases and leaves :memory: untouched.
	JournalMode string
	// BusyTimeout is how long, in milliseconds, SQLite waits on a write
	// lock (PRAGMA busy_timeout). Zero uses the default (5000 ms).
	BusyTimeout int
	// SSL turns on PostgreSQL's SSL settings: SSLMode ("allow" when
	// empty), SSLKey, SSLCert and SSLCA. MySQL uses SSLKey with SSLCert
	// (both or neither) and SSLCA without it.
	SSL     bool
	SSLMode string
	SSLKey  string
	SSLCert string
	SSLCA   string
	// Connection pool settings mapped to (*sql.DB).SetMaxOpenConns,
	// SetMaxIdleConns, SetConnMaxLifetime, and SetConnMaxIdleTime (addition
	// to CakePHP). Zero/nil leaves database/sql's defaults untouched (except
	// private :memory: SQLite, which keeps MaxOpenConns = 1).
	MaxOpenConns    int
	MaxIdleConns    *int
	ConnMaxLifetime time.Duration
	ConnMaxIdleTime time.Duration
}

// ErrMissingDriver is returned for a driver name gocake does not have.
var ErrMissingDriver = errors.New("missing database driver")

// ErrInvalidConfig is returned for a configuration value of the wrong kind.
var ErrInvalidConfig = errors.New("invalid connection configuration")

// DriverFactory creates a driver from a connection configuration map, as
// NewDriver receives it. A custom driver's factory usually calls NewDriver
// with a built-in driver's name and embeds the result (see RegisterDriver).
type DriverFactory func(config map[string]any) (Driver, error)

var (
	driversMu sync.RWMutex
	// drivers maps the names a configuration's "driver" key may hold to
	// their factories (CakePHP resolves the class name with
	// App::className).
	drivers = map[string]DriverFactory{
		"Sqlite": builtinFactory(DriverConfig{Database: ":memory:", Encoding: "utf8", Mask: 0o644}, newSqlite),
		"Mysql":  builtinFactory(DriverConfig{Host: "localhost", Username: "root", Database: "cake", Port: 3306, Encoding: "utf8mb4"}, newMysql),
		"Postgres": builtinFactory(DriverConfig{Host: "localhost", Username: "root", Database: "cake", Schema: "public", Port: 5432, Encoding: "utf8"},
			newPostgres),
	}
)

// builtinFactory reads the settings of a built-in driver over its defaults
// and creates it.
func builtinFactory[D Driver](base DriverConfig, create func(DriverConfig) (D, error)) DriverFactory {
	return func(config map[string]any) (Driver, error) {
		cfg, err := driverConfig(config, base)
		if err != nil {
			connection, _ := config["name"].(string)
			return nil, fmt.Errorf("connection `%s`: %w", connection, err)
		}
		return create(cfg)
	}
}

// RegisterDriver makes a driver available under name, so that a
// configuration's "driver" key can name it, as CakePHP's "driver" option
// takes a driver class name ("TestDriver", "TestPlugin.TestDriver"). Call
// it from an init function. It panics if name is empty or taken, or the
// factory is nil, as database/sql.Register does.
//
// The Driver interface has unexported methods: a custom driver embeds one
// of the built-in drivers (*Sqlite, *Mysql, *Postgres), as a CakePHP driver
// extends one, and overrides what it changes. Its Name is the embedded
// driver's unless it overrides it, and the schema dialect and the migrations
// adapter follow Name.
func RegisterDriver(name string, factory DriverFactory) {
	driversMu.Lock()
	defer driversMu.Unlock()
	if name == "" || factory == nil {
		panic("database: RegisterDriver needs a name and a factory")
	}
	if _, taken := drivers[name]; taken {
		panic("database: RegisterDriver called twice for driver " + name)
	}
	drivers[name] = factory
}

// NewDriver creates the named driver from a connection configuration map as
// ParseDSN and datasource.SetConfig produce it. The name is a built-in
// driver's ("Sqlite", "Mysql", "Postgres") or one given to RegisterDriver.
// Keys the driver does not know are ignored, as CakePHP ignores them.
func NewDriver(name string, config map[string]any) (Driver, error) {
	connection, _ := config["name"].(string)
	if s, _ := config["username"].(string); s == "" {
		if login, _ := config["login"].(string); login != "" {
			return nil, fmt.Errorf("%w: please pass \"username\" instead of \"login\" for connecting to the database", ErrInvalidConfig)
		}
	}
	driversMu.RLock()
	factory := drivers[name]
	driversMu.RUnlock()
	if factory == nil {
		return nil, fmt.Errorf("%w: could not find driver `%s` for connection `%s`", ErrMissingDriver, name, connection)
	}
	return factory(config)
}

// driverConfig reads the driver settings of config over the defaults in base.
func driverConfig(config map[string]any, base DriverConfig) (DriverConfig, error) {
	cfg := base
	cfg.Name, _ = config["name"].(string)
	switch role, _ := config["_role"].(string); Role(role) {
	case "", RoleWrite:
		cfg.Role = RoleWrite
	case RoleRead:
		cfg.Role = RoleRead
	default:
		return cfg, fmt.Errorf("%w: unknown connection role %q", ErrInvalidConfig, role)
	}
	strs := map[string]*string{
		"host": &cfg.Host, "username": &cfg.Username, "password": &cfg.Password,
		"database": &cfg.Database, "unix_socket": &cfg.UnixSocket, "schema": &cfg.Schema,
		"encoding": &cfg.Encoding, "timezone": &cfg.Timezone, "cache": &cfg.Cache, "mode": &cfg.Mode,
		"journal_mode": &cfg.JournalMode,
		"ssl_mode":     &cfg.SSLMode, "ssl_key": &cfg.SSLKey, "ssl_cert": &cfg.SSLCert, "ssl_ca": &cfg.SSLCA,
	}
	for key, dst := range strs {
		v, ok := config[key]
		if !ok {
			continue
		}
		if v == nil {
			// An explicit null unsets the default, as PHP's array merge
			// does ('encoding' => null: no character set is sent).
			*dst = ""
			continue
		}
		s, ok := v.(string)
		if !ok {
			return cfg, fmt.Errorf("%w: %q must be a string, not %T", ErrInvalidConfig, key, v)
		}
		*dst = s
	}
	switch p := config["port"].(type) {
	case nil:
	case int:
		cfg.Port = p
	case string:
		n, err := strconv.Atoi(p)
		if err != nil {
			return cfg, fmt.Errorf("%w: port %q is not a number", ErrInvalidConfig, p)
		}
		cfg.Port = n
	default:
		return cfg, fmt.Errorf("%w: port must be a number, not %T", ErrInvalidConfig, p)
	}
	if cfg.Port < 0 || cfg.Port > 65535 {
		return cfg, fmt.Errorf("%w: port %d is out of range", ErrInvalidConfig, cfg.Port)
	}
	init, err := configStrings("init", config["init"])
	if err != nil {
		return cfg, err
	}
	cfg.Init = init
	switch v := config["ssl"].(type) {
	case nil:
	case bool:
		cfg.SSL = v
	case string:
		cfg.SSL = !core.Empty(v)
	default:
		return cfg, fmt.Errorf("%w: \"ssl\" must be a boolean, not %T", ErrInvalidConfig, v)
	}
	if v, ok := config["foreign_keys"]; ok && v != nil {
		b, err := configBool("foreign_keys", v)
		if err != nil {
			return cfg, err
		}
		cfg.ForeignKeys = &b
	}
	if cfg.JournalMode != "" {
		upper := strings.ToUpper(strings.TrimSpace(cfg.JournalMode))
		switch upper {
		case "DELETE", "TRUNCATE", "PERSIST", "MEMORY", "WAL", "OFF":
			cfg.JournalMode = upper
		default:
			return cfg, fmt.Errorf("%w: unknown sqlite journal_mode %q", ErrInvalidConfig, cfg.JournalMode)
		}
	}
	switch bt := config["busy_timeout"].(type) {
	case nil:
	case int:
		if bt < 0 {
			return cfg, fmt.Errorf("%w: busy_timeout %d must be non-negative", ErrInvalidConfig, bt)
		}
		cfg.BusyTimeout = bt
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(bt))
		if err != nil || n < 0 {
			return cfg, fmt.Errorf("%w: busy_timeout %q must be a non-negative integer", ErrInvalidConfig, bt)
		}
		cfg.BusyTimeout = n
	default:
		return cfg, fmt.Errorf("%w: busy_timeout must be an integer, not %T", ErrInvalidConfig, bt)
	}
	switch m := config["mask"].(type) {
	case nil:
	case int:
		if m < 0 || m > int(os.ModePerm) {
			return cfg, fmt.Errorf("%w: mask %o has more than permission bits", ErrInvalidConfig, m)
		}
		cfg.Mask = os.FileMode(m)
	case os.FileMode:
		cfg.Mask = m
	case string:
		// A DSN's mask=0600 is octal, as PHP's integer literal would be.
		n, err := strconv.ParseUint(m, 8, 32)
		if err != nil {
			return cfg, fmt.Errorf("%w: mask %q is not an octal number", ErrInvalidConfig, m)
		}
		cfg.Mask = os.FileMode(n)
	default:
		return cfg, fmt.Errorf("%w: mask must be a number, not %T", ErrInvalidConfig, m)
	}
	if cfg.Mask&^os.ModePerm != 0 {
		return cfg, fmt.Errorf("%w: mask %o has more than permission bits", ErrInvalidConfig, uint32(cfg.Mask))
	}
	if v, ok := configLookup(config, "max_open_conns", "maxOpenConns"); ok && v != nil {
		n, err := configNonNegInt("max_open_conns", v)
		if err != nil {
			return cfg, err
		}
		cfg.MaxOpenConns = n
	}
	if v, ok := configLookup(config, "max_idle_conns", "maxIdleConns"); ok && v != nil {
		n, err := configNonNegInt("max_idle_conns", v)
		if err != nil {
			return cfg, err
		}
		cfg.MaxIdleConns = &n
	}
	if v, ok := configLookup(config, "conn_max_lifetime", "connMaxLifetime"); ok && v != nil {
		d, err := configNonNegDuration("conn_max_lifetime", v)
		if err != nil {
			return cfg, err
		}
		cfg.ConnMaxLifetime = d
	}
	if v, ok := configLookup(config, "conn_max_idle_time", "connMaxIdleTime"); ok && v != nil {
		d, err := configNonNegDuration("conn_max_idle_time", v)
		if err != nil {
			return cfg, err
		}
		cfg.ConnMaxIdleTime = d
	}
	return cfg, nil
}

// configLookup returns the first present key in config from primary or alias.
func configLookup(config map[string]any, primary, alias string) (any, bool) {
	if v, ok := config[primary]; ok {
		return v, true
	}
	v, ok := config[alias]
	return v, ok
}

// configNonNegInt reads a non-negative integer from an int or decimal string.
func configNonNegInt(key string, v any) (int, error) {
	switch x := v.(type) {
	case int:
		if x < 0 {
			return 0, fmt.Errorf("%w: %s %d must be non-negative", ErrInvalidConfig, key, x)
		}
		return x, nil
	case string:
		n, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil || n < 0 {
			return 0, fmt.Errorf("%w: %s %q must be a non-negative integer", ErrInvalidConfig, key, x)
		}
		return n, nil
	default:
		return 0, fmt.Errorf("%w: %s must be an integer, not %T", ErrInvalidConfig, key, v)
	}
}

// configNonNegDuration reads a non-negative duration from a time.Duration or a
// Go duration string (such as "5m", "30s", or "0").
func configNonNegDuration(key string, v any) (time.Duration, error) {
	switch x := v.(type) {
	case time.Duration:
		if x < 0 {
			return 0, fmt.Errorf("%w: %s %s must be non-negative", ErrInvalidConfig, key, x)
		}
		return x, nil
	case string:
		s := strings.TrimSpace(x)
		if s == "0" {
			return 0, nil
		}
		d, err := time.ParseDuration(s)
		if err != nil || d < 0 {
			return 0, fmt.Errorf("%w: %s %q must be a non-negative duration", ErrInvalidConfig, key, x)
		}
		return d, nil
	default:
		return 0, fmt.Errorf("%w: %s must be a time.Duration or duration string, not %T", ErrInvalidConfig, key, v)
	}
}

// configBool reads a boolean setting from a bool, int (0/1) or string
// ("true", "false", "1", "0", "on", "off").
func configBool(key string, v any) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case int:
		return x != 0, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(x)) {
		case "1", "t", "true", "on", "yes":
			return true, nil
		case "0", "f", "false", "off", "no":
			return false, nil
		}
		return false, fmt.Errorf("%w: %q must be a boolean, got %q", ErrInvalidConfig, key, x)
	}
	return false, fmt.Errorf("%w: %q must be a boolean, not %T", ErrInvalidConfig, key, v)
}

// configStrings reads a setting that is one string or a list of them
// (PHP's (array) cast), as a DSN's init[]=... or a map literal gives it.
func configStrings(key string, v any) ([]string, error) {
	switch x := v.(type) {
	case nil:
		return nil, nil
	case string:
		if x == "" {
			return nil, nil
		}
		return []string{x}, nil
	case []string:
		return slices.Clone(x), nil
	case []any:
		out := make([]string, 0, len(x))
		for _, e := range x {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("%w: %q must hold strings, not %T", ErrInvalidConfig, key, e)
			}
			out = append(out, s)
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w: %q must be a string or a list of strings, not %T", ErrInvalidConfig, key, v)
}

// initConnector runs a driver's init statements on each connection it
// opens (CakePHP runs them after creating the PDO; a Go pool opens many
// connections, so each one gets them).
type initConnector struct {
	sqldriver.Connector
	init []string
}

// withInit wraps c so that its connections run init; without statements
// it is c itself.
func withInit(c sqldriver.Connector, init []string) sqldriver.Connector {
	if len(init) == 0 {
		return c
	}
	return initConnector{Connector: c, init: slices.Clone(init)}
}

// Connect implements driver.Connector.
func (c initConnector) Connect(ctx context.Context) (sqldriver.Conn, error) {
	conn, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, err
	}
	for _, stmt := range c.init {
		if err := execConn(ctx, conn, stmt); err != nil {
			_ = conn.Close()
			return nil, fmt.Errorf("%w: init statement %q failed: %w", ErrMissingConnection, stmt, err)
		}
	}
	return conn, nil
}

// execConn runs one statement without arguments on a driver connection.
// The three drivers gocake uses all execute directly.
func execConn(ctx context.Context, conn sqldriver.Conn, stmt string) error {
	e, ok := conn.(sqldriver.ExecerContext)
	if !ok {
		return fmt.Errorf("the driver connection %T cannot execute statements directly", conn)
	}
	_, err := e.ExecContext(ctx, stmt, nil)
	return err
}

// quoteDoubled quotes a string by doubling single quotes, as SQLite and
// PostgreSQL (with standard_conforming_strings) read string literals.
func quoteDoubled(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

// rebindNumbered rewrites "?" placeholders as $1, $2, ... outside string
// literals, quoted identifiers and comments.
func rebindNumbered(query string) string {
	if !strings.Contains(query, "?") {
		return query
	}
	var b strings.Builder
	n := 0
	splitSQL(query, "'\"", func(code bool, part string) {
		if !code {
			b.WriteString(part)
			return
		}
		for i := 0; i < len(part); i++ {
			if part[i] != '?' {
				b.WriteByte(part[i])
				continue
			}
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		}
	})
	return b.String()
}
