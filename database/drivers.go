package database

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	sqldriver "database/sql/driver"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
	"modernc.org/sqlite"
)

// sqliteBusyTimeout is how long, in milliseconds, a SQLite connection waits
// for another connection's write lock before failing with "database is
// locked". Concurrent requests share one database file.
const sqliteBusyTimeout = 5000

// Sqlite is the driver for SQLite databases, files or in memory.
type Sqlite struct {
	standardSavePoints
	cfg    DriverConfig
	quoter *IdentifierQuoter
	// version is the SQLite version the dialect is written for: the
	// linked library's (tests set an older one).
	version string
}

func newSqlite(cfg DriverConfig) (*Sqlite, error) {
	if cfg.Database == "" {
		return nil, fmt.Errorf("%w: the `database` key for the `%s` SQLite connection needs to be a non-empty string", ErrInvalidConfig, cfg.Name)
	}
	if strings.ContainsAny(cfg.Database, "?#") {
		return nil, fmt.Errorf("%w: the SQLite database path %q may not contain ? or #", ErrInvalidConfig, cfg.Database)
	}
	return &Sqlite{cfg: cfg, quoter: NewIdentifierQuoter(`"`, `"`), version: sqliteVersion}, nil
}

// Name implements Driver.
func (d *Sqlite) Name() string { return "Sqlite" }

// Config implements Driver.
func (d *Sqlite) Config() DriverConfig { return d.cfg }

// Schema implements Driver.
func (d *Sqlite) Schema() string { return d.cfg.Schema }

// Connector implements Driver.
func (d *Sqlite) Connector() (sqldriver.Connector, error) {
	params := url.Values{}
	if d.cfg.Cache != "" {
		params.Set("cache", d.cfg.Cache)
	}
	if d.cfg.Mode != "" {
		params.Set("mode", d.cfg.Mode)
	}
	dsn := d.cfg.Database
	if len(params) > 0 {
		dsn = "file:" + dsn
	}
	busyTimeout := d.cfg.BusyTimeout
	if busyTimeout == 0 {
		busyTimeout = sqliteBusyTimeout
	}
	params.Add("_pragma", "busy_timeout("+strconv.Itoa(busyTimeout)+")")
	if d.cfg.ForeignKeys == nil || *d.cfg.ForeignKeys {
		params.Add("_pragma", "foreign_keys(1)")
	}
	isMemory := d.cfg.Database == ":memory:" || d.cfg.Mode == "memory"
	journalMode := d.cfg.JournalMode
	if journalMode == "" && !isMemory && d.cfg.Mode != "ro" {
		journalMode = "WAL"
	}
	if journalMode != "" {
		params.Add("_pragma", "journal_mode("+journalMode+")")
	}
	// A deferred transaction that has read cannot wait for the write lock:
	// SQLite fails its first write at once with SQLITE_BUSY while another
	// connection reads. BEGIN IMMEDIATE takes the write lock up front, so
	// concurrent read-then-write transactions queue on busy_timeout.
	params.Set("_txlock", "immediate")
	c, err := sqlite.NewConnector(dsn + "?" + params.Encode())
	if err != nil {
		return nil, err
	}
	if isMemory {
		return withInit(c, d.cfg.Init), nil
	}
	return withInit(&maskConnector{Connector: c, path: d.cfg.Database, mask: d.cfg.Mask}, d.cfg.Init), nil
}

// maskConnector gives a SQLite database file the configured permissions
// when a connection creates it (CakePHP chmods the file it found missing
// before connecting). A file that existed keeps its mode.
type maskConnector struct {
	sqldriver.Connector
	path string
	mask os.FileMode
}

// Connect implements driver.Connector.
func (c *maskConnector) Connect(ctx context.Context) (sqldriver.Conn, error) {
	_, statErr := os.Stat(c.path)
	missing := errors.Is(statErr, fs.ErrNotExist)
	conn, err := c.Connector.Connect(ctx)
	if err != nil || !missing {
		return conn, err
	}
	if err := os.Chmod(c.path, c.mask); err != nil && !errors.Is(err, fs.ErrNotExist) {
		_ = conn.Close()
		return nil, fmt.Errorf("%w: setting the mode of %s: %w", ErrMissingConnection, c.path, err)
	}
	return conn, nil
}

// MaxOpenConns implements Driver. A private in-memory database exists once
// per connection, so the pool may hold only one.
func (d *Sqlite) MaxOpenConns() int {
	if d.cfg.Database == ":memory:" && d.cfg.Cache != "shared" {
		return 1
	}
	return d.cfg.MaxOpenConns
}

// QuoteIdentifier implements Driver.
func (d *Sqlite) QuoteIdentifier(identifier string) string {
	return d.quoter.QuoteIdentifier(identifier)
}

// Quote implements Driver.
func (d *Sqlite) Quote(value string) string { return quoteDoubled(value) }

// Rebind implements Driver; SQLite reads "?" itself.
func (d *Sqlite) Rebind(query string) string { return query }

// MaxAliasLength implements Driver: SQLite has no limit on alias length.
func (d *Sqlite) MaxAliasLength() int { return 0 }

// InsertIDReturning implements Driver: database/sql reports SQLite's
// last insert id.
func (d *Sqlite) InsertIDReturning() bool { return false }

// DisableForeignKeySQL implements Driver (Sqlite::disableForeignKeySQL): SQLite ignores it inside a transaction.
func (d *Sqlite) DisableForeignKeySQL() string { return "PRAGMA foreign_keys = OFF" }

// EnableForeignKeySQL implements Driver.
func (d *Sqlite) EnableForeignKeySQL() string { return "PRAGMA foreign_keys = ON" }

// Mysql is the driver for MySQL and MariaDB.
type Mysql struct {
	standardSavePoints
	cfg    DriverConfig
	quoter *IdentifierQuoter
}

func newMysql(cfg DriverConfig) (*Mysql, error) {
	if cfg.Timezone == "UTC" {
		cfg.Timezone = "+0:00"
	}
	if strings.ContainsAny(cfg.Timezone, `'\`) {
		return nil, fmt.Errorf("%w: timezone %q", ErrInvalidConfig, cfg.Timezone)
	}
	return &Mysql{cfg: cfg, quoter: NewIdentifierQuoter("`", "`")}, nil
}

// Name implements Driver.
func (d *Mysql) Name() string { return "Mysql" }

// Config implements Driver.
func (d *Mysql) Config() DriverConfig { return d.cfg }

// Schema implements Driver.
func (d *Mysql) Schema() string { return d.cfg.Database }

// Connector implements Driver.
func (d *Mysql) Connector() (sqldriver.Connector, error) {
	c, err := d.mysqlConfig()
	if err != nil {
		return nil, err
	}
	connector, err := mysql.NewConnector(c)
	if err != nil {
		return nil, err
	}
	return withInit(connector, d.connectStatements()), nil
}

// connectStatements are the statements run on each new connection: init,
// then the session time zone, so that the time zone setting wins over an
// init statement that sets it too (CakePHP appends it to init).
func (d *Mysql) connectStatements() []string {
	if d.cfg.Timezone == "" {
		return d.cfg.Init
	}
	return append(slices.Clone(d.cfg.Init), "SET time_zone = '"+d.cfg.Timezone+"'")
}

// mysqlConfig is the go-sql-driver configuration of the driver's settings.
func (d *Mysql) mysqlConfig() (*mysql.Config, error) {
	c := mysql.NewConfig()
	c.User = d.cfg.Username
	c.Passwd = d.cfg.Password
	c.DBName = d.cfg.Database
	if d.cfg.UnixSocket != "" {
		c.Net, c.Addr = "unix", d.cfg.UnixSocket
	} else {
		c.Net, c.Addr = "tcp", net.JoinHostPort(d.cfg.Host, strconv.Itoa(d.cfg.Port))
	}
	if d.cfg.Encoding != "" {
		if err := c.Apply(mysql.Charset(d.cfg.Encoding, "")); err != nil {
			return nil, fmt.Errorf("%w: encoding %q: %w", ErrInvalidConfig, d.cfg.Encoding, err)
		}
	}
	tc, err := mysqlTLS(d.cfg)
	if err != nil {
		return nil, err
	}
	c.TLS = tc
	return c, nil
}

// mysqlTLS is the TLS configuration of a MySQL connection: a client
// certificate when SSLKey and SSLCert are both set, and the server
// verified against SSLCA when it is set (the system's roots otherwise).
// Without either it is nil: no TLS, as CakePHP sets no SSL flags.
func mysqlTLS(cfg DriverConfig) (*tls.Config, error) {
	withCert := cfg.SSLKey != "" && cfg.SSLCert != ""
	if !withCert && cfg.SSLCA == "" {
		return nil, nil
	}
	tc := &tls.Config{ServerName: cfg.Host, MinVersion: tls.VersionTLS12}
	if withCert {
		pair, err := tls.LoadX509KeyPair(cfg.SSLCert, cfg.SSLKey)
		if err != nil {
			return nil, fmt.Errorf("%w: ssl_cert/ssl_key: %w", ErrInvalidConfig, err)
		}
		tc.Certificates = []tls.Certificate{pair}
	}
	if cfg.SSLCA != "" {
		pem, err := os.ReadFile(cfg.SSLCA)
		if err != nil {
			return nil, fmt.Errorf("%w: ssl_ca: %w", ErrInvalidConfig, err)
		}
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(pem) {
			return nil, fmt.Errorf("%w: ssl_ca %s holds no PEM certificate", ErrInvalidConfig, cfg.SSLCA)
		}
		tc.RootCAs = pool
	}
	return tc, nil
}

// MaxOpenConns implements Driver.
func (d *Mysql) MaxOpenConns() int { return d.cfg.MaxOpenConns }

// QuoteIdentifier implements Driver.
func (d *Mysql) QuoteIdentifier(identifier string) string {
	return d.quoter.QuoteIdentifier(identifier)
}

// Quote implements Driver. MySQL reads backslash escapes in string
// literals, so a backslash and the control characters are escaped as
// mysql_real_escape_string does; a quote is doubled rather than escaped,
// so that it cannot end the literal on a server in NO_BACKSLASH_ESCAPES
// mode either (there a backslash in the value reads back doubled, which
// alters the value but never the statement). The value is copied byte by
// byte: bytes that are not UTF-8 are kept, not replaced.
func (d *Mysql) Quote(value string) string {
	var b strings.Builder
	b.WriteByte('\'')
	for i := 0; i < len(value); i++ {
		switch c := value[i]; c {
		case 0:
			b.WriteString(`\0`)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		case '\'':
			b.WriteString("''")
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(c)
		case '\x1a':
			b.WriteString(`\Z`)
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('\'')
	return b.String()
}

// quoteLiteral is Quote for a value that becomes part of the statement
// itself (GROUP_CONCAT's SEPARATOR). Quote escapes byte by byte, which is
// safe only in a character set where no multi-byte character has a
// backslash or a quote as its trailing byte: UTF-8, the driver's default.
// On a connection in another encoding (GBK, Big5, SJIS hide "\" in a
// trailing byte), a value with a backslash or a byte of 0x80 or more is
// refused rather than written.
func (d *Mysql) quoteLiteral(value string) (string, error) {
	switch strings.ToLower(d.cfg.Encoding) {
	case "", "utf8", "utf8mb3", "utf8mb4":
		return d.Quote(value), nil
	}
	for i := 0; i < len(value); i++ {
		if value[i] == '\\' || value[i] >= 0x80 {
			return "", fmt.Errorf("%w: a separator with a backslash or a non-ASCII byte cannot be written into the statement on a %q connection", ErrInvalidExpression, d.cfg.Encoding)
		}
	}
	return d.Quote(value), nil
}

// Rebind implements Driver; MySQL reads "?" itself.
func (d *Mysql) Rebind(query string) string { return query }

// MaxAliasLength implements Driver: MySQL's limit (Mysql::MAX_ALIAS_LENGTH).
func (d *Mysql) MaxAliasLength() int { return 256 }

// InsertIDReturning implements Driver: the MySQL protocol reports the
// last insert id (MySQL has no INSERT ... RETURNING).
func (d *Mysql) InsertIDReturning() bool { return false }

// DisableForeignKeySQL implements Driver (Mysql::disableForeignKeySQL): rows written while it is off are not checked when it is set again.
func (d *Mysql) DisableForeignKeySQL() string { return "SET foreign_key_checks = 0" }

// EnableForeignKeySQL implements Driver.
func (d *Mysql) EnableForeignKeySQL() string { return "SET foreign_key_checks = 1" }

// Postgres is the driver for PostgreSQL.
type Postgres struct {
	standardSavePoints
	cfg    DriverConfig
	quoter *IdentifierQuoter
}

func newPostgres(cfg DriverConfig) (*Postgres, error) {
	return &Postgres{cfg: cfg, quoter: NewIdentifierQuoter(`"`, `"`)}, nil
}

// Name implements Driver.
func (d *Postgres) Name() string { return "Postgres" }

// Config implements Driver.
func (d *Postgres) Config() DriverConfig { return d.cfg }

// Schema implements Driver.
func (d *Postgres) Schema() string { return d.cfg.Schema }

// Connector implements Driver.
func (d *Postgres) Connector() (sqldriver.Connector, error) {
	cc, err := d.connConfig()
	if err != nil {
		return nil, err
	}
	connector := stdlib.GetConnector(*cc, stdlib.OptionAfterConnect(func(_ context.Context, conn *pgx.Conn) error {
		m := conn.TypeMap()
		m.TryWrapEncodePlanFuncs = append(m.TryWrapEncodePlanFuncs, wrapScalarAsText)
		return nil
	}))
	return withInit(connector, d.connectStatements()), nil
}

// connectStatements are the statements run on each new connection: init,
// then the session time zone, so that the time zone setting wins over an
// init statement that sets it too (CakePHP appends it to init).
func (d *Postgres) connectStatements() []string {
	if d.cfg.Timezone == "" {
		return d.cfg.Init
	}
	return append(slices.Clone(d.cfg.Init), "SET timezone = "+quoteDoubled(postgresTimezone(d.cfg.Timezone)))
}

// connConfig is the pgx configuration of the driver's settings.
func (d *Postgres) connConfig() (*pgx.ConnConfig, error) {
	u := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(d.cfg.Username, d.cfg.Password),
		Host:   net.JoinHostPort(d.cfg.Host, strconv.Itoa(d.cfg.Port)),
		Path:   "/" + d.cfg.Database,
	}
	query := url.Values{}
	if d.cfg.UnixSocket != "" {
		u.Host = ""
		query.Set("host", d.cfg.UnixSocket)
	}
	if d.cfg.SSL {
		// libpq's settings, which pgx reads as PDO's pgsql DSN passes them.
		mode := d.cfg.SSLMode
		if mode == "" {
			mode = "allow"
		}
		query.Set("sslmode", mode)
		for key, v := range map[string]string{"sslkey": d.cfg.SSLKey, "sslcert": d.cfg.SSLCert, "sslrootcert": d.cfg.SSLCA} {
			if v != "" {
				query.Set(key, v)
			}
		}
	}
	u.RawQuery = query.Encode()
	cc, err := pgx.ParseConfig(u.String())
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidConfig, err)
	}
	if d.cfg.Encoding != "" {
		cc.RuntimeParams["client_encoding"] = d.cfg.Encoding
	}
	if d.cfg.Schema != "" {
		// One schema name, as CakePHP's SET search_path TO '<schema>':
		// quoted whole so that a dot or comma stays part of the name.
		cc.RuntimeParams["search_path"] = `"` + strings.ReplaceAll(d.cfg.Schema, `"`, `""`) + `"`
	}
	return cc, nil
}

// wrapScalarAsText lets pgx send a Go integer as its decimal text, and a
// Go bool as "t" or "f", where nothing else can encode it: a placeholder
// PostgreSQL types as text because its context gives no type (CASE WHEN
// ... THEN $1, CASE $1 WHEN $2). PDO sends every parameter as text (a
// boolean as "t" or "f"), so CakePHP's queries rely on this; pgx alone
// refuses an int64 or a bool for a text parameter. It runs after pgx's
// own wrappers, so integer, numeric and boolean parameters are unaffected.
func wrapScalarAsText(value any) (pgtype.WrappedEncodePlanNextSetter, any, bool) {
	if _, ok := scalarText(value); !ok {
		return nil, nil, false
	}
	return &scalarTextPlan{}, pgtype.Text{}, true
}

// scalarText is the decimal text of a Go integer of any size, or "t" or
// "f" for a bool.
func scalarText(value any) (string, bool) {
	switch v := value.(type) {
	case bool:
		if v {
			return "t", true
		}
		return "f", true
	case int:
		return strconv.Itoa(v), true
	case int8:
		return strconv.FormatInt(int64(v), 10), true
	case int16:
		return strconv.FormatInt(int64(v), 10), true
	case int32:
		return strconv.FormatInt(int64(v), 10), true
	case int64:
		return strconv.FormatInt(v, 10), true
	case uint:
		return strconv.FormatUint(uint64(v), 10), true
	case uint8:
		return strconv.FormatUint(uint64(v), 10), true
	case uint16:
		return strconv.FormatUint(uint64(v), 10), true
	case uint32:
		return strconv.FormatUint(uint64(v), 10), true
	case uint64:
		return strconv.FormatUint(v, 10), true
	}
	return "", false
}

// scalarTextPlan encodes an integer or a bool as pgtype.Text through the
// next plan. pgx caches a plan per Go type, so Encode formats the value it
// is given.
type scalarTextPlan struct {
	next pgtype.EncodePlan
}

func (p *scalarTextPlan) SetNext(next pgtype.EncodePlan) { p.next = next }

func (p *scalarTextPlan) Encode(value any, buf []byte) ([]byte, error) {
	s, ok := scalarText(value)
	if !ok {
		return nil, fmt.Errorf("database: cannot encode %T as text", value)
	}
	return p.next.Encode(pgtype.Text{String: s, Valid: true}, buf)
}

// MaxOpenConns implements Driver.
func (d *Postgres) MaxOpenConns() int { return d.cfg.MaxOpenConns }

// QuoteIdentifier implements Driver.
func (d *Postgres) QuoteIdentifier(identifier string) string {
	return d.quoter.QuoteIdentifier(identifier)
}

// Quote implements Driver.
func (d *Postgres) Quote(value string) string { return quoteDoubled(value) }

// Rebind implements Driver: PostgreSQL numbers its placeholders.
func (d *Postgres) Rebind(query string) string { return rebindNumbered(query) }

// MaxAliasLength implements Driver: PostgreSQL's identifier limit (NAMEDATALEN - 1).
func (d *Postgres) MaxAliasLength() int { return 63 }

// InsertIDReturning implements Driver: PostgreSQL has no last insert id
// in its protocol, so the id is read with RETURNING.
func (d *Postgres) InsertIDReturning() bool { return true }

// DisableForeignKeySQL implements Driver (Postgres::disableForeignKeySQL): it defers only DEFERRABLE constraints, and only inside a transaction; IMMEDIATE checks what was deferred.
func (d *Postgres) DisableForeignKeySQL() string { return "SET CONSTRAINTS ALL DEFERRED" }

// EnableForeignKeySQL implements Driver.
func (d *Postgres) EnableForeignKeySQL() string { return "SET CONSTRAINTS ALL IMMEDIATE" }

// postgresTimezone writes a session time zone for PostgreSQL. A UTC
// offset such as "+05:30" means east of Greenwich, as in ISO 8601 and on
// MySQL, but PostgreSQL reads a bare offset as a POSIX zone, where the
// sign is reversed; so an offset is written as the POSIX zone that means
// it ("<+0530>-05:30"). Names ("UTC", "Europe/Paris") pass as they are.
func postgresTimezone(tz string) string {
	m := timezoneOffset.FindStringSubmatch(tz)
	if m == nil {
		return tz
	}
	mins := m[3]
	if mins == "" {
		mins = "00"
	}
	hours := m[2]
	if len(hours) == 1 {
		hours = "0" + hours
	}
	posix := "-"
	if m[1] == "-" {
		posix = "+"
	}
	return "<" + m[1] + hours + mins + ">" + posix + hours + ":" + mins
}
