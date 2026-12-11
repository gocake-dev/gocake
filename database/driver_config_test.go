package database_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/Driver/SqliteTest::testConnectionConfigDefault, Database/Driver/MysqlTest::testConnectionConfigDefault, Database/Driver/PostgresTest::testConnectionConfigDefault
//
// A driver built from an empty configuration connects with CakePHP's
// defaults; an application that names only a database relies on them.
func TestDriverConfigDefaults(t *testing.T) {
	want := map[string]database.DriverConfig{
		"Sqlite":   {Role: database.RoleWrite, Database: ":memory:", Encoding: "utf8", Mask: 0o644},
		"Mysql":    {Role: database.RoleWrite, Host: "localhost", Username: "root", Database: "cake", Port: 3306, Encoding: "utf8mb4"},
		"Postgres": {Role: database.RoleWrite, Host: "localhost", Username: "root", Database: "cake", Schema: "public", Port: 5432, Encoding: "utf8"},
	}
	for name, cfg := range want {
		d, err := database.NewDriver(name, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		if got := d.Config(); !reflect.DeepEqual(got, cfg) {
			t.Errorf("%s defaults = %+v, want %+v", name, got, cfg)
		}
	}

	d, _ := database.NewDriver("Mysql", map[string]any{})
	mc, err := database.MysqlConfig(d.(*database.Mysql))
	if err != nil {
		t.Fatal(err)
	}
	// mysql:host=localhost;port=3306;dbname=cake;charset=utf8mb4
	if mc.Net != "tcp" || mc.Addr != "localhost:3306" || mc.DBName != "cake" || mc.User != "root" || mc.Passwd != "" || mc.TLS != nil {
		t.Errorf("mysql defaults: %s %s %s %s tls=%v", mc.Net, mc.Addr, mc.DBName, mc.User, mc.TLS)
	}
	if !strings.Contains(mc.FormatDSN(), "charset=utf8mb4") {
		t.Errorf("mysql default DSN %q has no charset", mc.FormatDSN())
	}

	d, _ = database.NewDriver("Postgres", map[string]any{})
	pc, err := database.PostgresConnConfig(d.(*database.Postgres))
	if err != nil {
		t.Fatal(err)
	}
	// pgsql:host=localhost;port=5432;dbname=cake, then SET NAMES utf8 and
	// SET search_path TO public.
	if pc.Host != "localhost" || pc.Port != 5432 || pc.Database != "cake" || pc.User != "root" {
		t.Errorf("postgres defaults: %s:%d/%s %s", pc.Host, pc.Port, pc.Database, pc.User)
	}
	if pc.RuntimeParams["client_encoding"] != "utf8" || pc.RuntimeParams["search_path"] != `"public"` {
		t.Errorf("postgres runtime params %v", pc.RuntimeParams)
	}
}

// Ports: Database/Driver/SqliteTest::testConnectionConfigCustom
//
// Custom settings replace the defaults; init statements run on every new
// connection, in order, and a database file SQLite creates gets the mask's
// permissions (a shared host relies on it to keep the file private).
func TestSqliteConfigCustom(t *testing.T) {
	init := []any{"CREATE TEMPORARY TABLE init_marker (n INTEGER)", "INSERT INTO init_marker (n) VALUES (1)"}
	d, err := database.NewDriver("Sqlite", map[string]any{
		"persistent": true, "host": "foo", "database": "bar.db", "flags": map[int]bool{1: true, 2: false},
		"encoding": "a-language", "init": init, "mask": 0o666,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := database.DriverConfig{
		Role: database.RoleWrite, Host: "foo", Database: "bar.db", Encoding: "a-language",
		Init: []string{"CREATE TEMPORARY TABLE init_marker (n INTEGER)", "INSERT INTO init_marker (n) VALUES (1)"},
		Mask: 0o666,
	}
	if got := d.Config(); !reflect.DeepEqual(got, want) {
		t.Errorf("Config() = %+v, want %+v", got, want)
	}

	path := filepath.Join(t.TempDir(), "masked.sqlite")
	c := customConnection(t, map[string]any{"driver": "Sqlite", "database": path, "mask": 0o600, "init": init})
	assertInitRan(t, c)
	if info, err := os.Stat(path); err != nil {
		t.Fatal(err)
	} else if info.Mode().Perm() != 0o600 {
		t.Errorf("created file mode = %o, want 600", info.Mode().Perm())
	}

	// A file that exists keeps its mode.
	existing := filepath.Join(t.TempDir(), "existing.sqlite")
	if err := os.WriteFile(existing, nil, 0o640); err != nil {
		t.Fatal(err)
	}
	c = customConnection(t, map[string]any{"driver": "Sqlite", "database": existing, "mask": 0o600})
	if err := c.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(existing); info.Mode().Perm() != 0o640 {
		t.Errorf("existing file mode = %o, want 640", info.Mode().Perm())
	}

	// A DSN spells the mask in octal and init as a list.
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "dsn.sqlite") + "?mask=0600&init[]=SELECT+1")
	if err != nil {
		t.Fatal(err)
	}
	d, err = database.NewDriver("Sqlite", cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got := d.Config(); got.Mask != 0o600 || !slices.Equal(got.Init, []string{"SELECT 1"}) {
		t.Errorf("DSN mask/init = %o %q", got.Mask, got.Init)
	}
}

// Ports: Database/Driver/MysqlTest::testConnectionConfigCustom
//
// Custom MySQL settings reach the server address, credentials and session
// time zone; an explicit null encoding sends no character set, as in
// CakePHP.
func TestMysqlConfigCustom(t *testing.T) {
	d, err := database.NewDriver("Mysql", map[string]any{
		"persistent": false, "host": "foo", "database": "bar", "username": "user", "password": "pass",
		"port": 3440, "flags": map[int]string{1002: "SET NAMES utf8"}, "encoding": nil, "timezone": "Antarctica",
		"init": []string{"Execute this", "this too"}, "log": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := database.DriverConfig{
		Role: database.RoleWrite, Host: "foo", Username: "user", Password: "pass", Database: "bar",
		Port: 3440, Timezone: "Antarctica", Init: []string{"Execute this", "this too"},
	}
	if got := d.Config(); !reflect.DeepEqual(got, want) {
		t.Errorf("Config() = %+v, want %+v", got, want)
	}
	mc, err := database.MysqlConfig(d.(*database.Mysql))
	if err != nil {
		t.Fatal(err)
	}
	// mysql:host=foo;port=3440;dbname=bar and SET time_zone = 'Antarctica'.
	dsn := mc.FormatDSN()
	if mc.Addr != "foo:3440" || mc.DBName != "bar" || mc.User != "user" || mc.Passwd != "pass" {
		t.Errorf("mysql config %s", dsn)
	}
	if strings.Contains(dsn, "charset=") {
		t.Errorf("DSN %q sends a character set for a null encoding", dsn)
	}
	// The time zone is set after init, so it wins over an init statement.
	stmts := database.MysqlConnectStatements(d.(*database.Mysql))
	if want := []string{"Execute this", "this too", "SET time_zone = 'Antarctica'"}; !reflect.DeepEqual(stmts, want) {
		t.Errorf("connect statements = %q, want %q", stmts, want)
	}
}

// Ports: Database/Driver/PostgresTest::testConnectionConfigCustom
//
// Custom PostgreSQL settings, SSL included, reach pgx as PDO's pgsql DSN
// passes them to libpq: the key, certificate and CA are loaded, so a
// wrong path fails when the connection is set up, not silently later.
func TestPostgresConfigCustom(t *testing.T) {
	key, cert, ca := writeCertificates(t)
	d, err := database.NewDriver("Postgres", map[string]any{
		"persistent": false, "host": "foo", "database": "bar", "username": "user", "password": "pass",
		"port": 3440, "flags": map[int]bool{1: true, 2: false}, "encoding": "a-language", "timezone": "Antarctica",
		"schema": "fooblic", "init": []string{"Execute this", "this too"}, "log": false,
		"ssl_key": key, "ssl_cert": cert, "ssl_ca": ca, "ssl": true, "ssl_mode": "verify-ca",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := database.DriverConfig{
		Role: database.RoleWrite, Host: "foo", Username: "user", Password: "pass", Database: "bar",
		Schema: "fooblic", Port: 3440, Encoding: "a-language", Timezone: "Antarctica",
		Init: []string{"Execute this", "this too"},
		SSL:  true, SSLMode: "verify-ca", SSLKey: key, SSLCert: cert, SSLCA: ca,
	}
	if got := d.Config(); !reflect.DeepEqual(got, want) {
		t.Errorf("Config() = %+v, want %+v", got, want)
	}
	pc, err := database.PostgresConnConfig(d.(*database.Postgres))
	if err != nil {
		t.Fatal(err)
	}
	if pc.Host != "foo" || pc.Port != 3440 || pc.Database != "bar" || pc.User != "user" || pc.Password != "pass" {
		t.Errorf("postgres config %s:%d/%s %s", pc.Host, pc.Port, pc.Database, pc.User)
	}
	rp := pc.RuntimeParams
	if rp["client_encoding"] != "a-language" || rp["search_path"] != `"fooblic"` {
		t.Errorf("runtime params %v", rp)
	}
	stmts := database.PostgresConnectStatements(d.(*database.Postgres))
	if want := []string{"Execute this", "this too", "SET timezone = 'Antarctica'"}; !reflect.DeepEqual(stmts, want) {
		t.Errorf("connect statements = %q, want %q", stmts, want)
	}
	if pc.TLSConfig == nil || pc.TLSConfig.RootCAs == nil {
		t.Fatalf("TLS config %+v has not the CA", pc.TLSConfig)
	}
	if len(pc.Fallbacks) != 0 {
		t.Errorf("verify-ca falls back to %d other connections", len(pc.Fallbacks))
	}

	// A missing CA file is refused when the connection is set up.
	d, _ = database.NewDriver("Postgres", map[string]any{"ssl": true, "ssl_mode": "verify-ca", "ssl_ca": filepath.Join(t.TempDir(), "none.pem")})
	if _, err := d.Connector(); !errors.Is(err, database.ErrInvalidConfig) || !strings.Contains(err.Error(), "none.pem") {
		t.Errorf("missing CA: %v", err)
	}
	// The client key is loaded when the connection is set up too (pgx
	// installs it on each connection's own TLS configuration).
	d, _ = database.NewDriver("Postgres", map[string]any{"ssl": true, "ssl_key": filepath.Join(t.TempDir(), "none.key"), "ssl_cert": cert})
	if _, err := d.Connector(); !errors.Is(err, database.ErrInvalidConfig) || !strings.Contains(err.Error(), "none.key") {
		t.Errorf("missing key: %v", err)
	}
	// SSL settings without "ssl" are not used, as in CakePHP.
	d, _ = database.NewDriver("Postgres", map[string]any{"ssl_mode": "verify-full", "ssl_ca": filepath.Join(t.TempDir(), "none.pem")})
	if _, err := d.Connector(); err != nil {
		t.Errorf("ssl settings without ssl: %v", err)
	}
}

// MySQL takes a client certificate only with both its key and its file,
// and verifies the server against ssl_ca when it is given.
func TestMysqlSSLSettings(t *testing.T) {
	key, cert, ca := writeCertificates(t)
	cases := []struct {
		config     map[string]any
		tls, roots bool
		certs      int
	}{
		{map[string]any{}, false, false, 0},
		{map[string]any{"ssl_key": key}, false, false, 0},
		{map[string]any{"ssl_ca": ca}, true, true, 0},
		{map[string]any{"ssl_key": key, "ssl_cert": cert}, true, false, 1},
		{map[string]any{"ssl_key": key, "ssl_cert": cert, "ssl_ca": ca}, true, true, 1},
	}
	for _, tc := range cases {
		d, err := database.NewDriver("Mysql", tc.config)
		if err != nil {
			t.Fatal(err)
		}
		mc, err := database.MysqlConfig(d.(*database.Mysql))
		if err != nil {
			t.Fatal(err)
		}
		if (mc.TLS != nil) != tc.tls {
			t.Errorf("%v: TLS = %v", tc.config, mc.TLS)
			continue
		}
		if mc.TLS != nil && ((mc.TLS.RootCAs != nil) != tc.roots || len(mc.TLS.Certificates) != tc.certs) {
			t.Errorf("%v: roots %v, %d certificates", tc.config, mc.TLS.RootCAs != nil, len(mc.TLS.Certificates))
		}
	}
	d, _ := database.NewDriver("Mysql", map[string]any{"ssl_ca": filepath.Join(t.TempDir(), "none.pem")})
	if _, err := d.Connector(); !errors.Is(err, database.ErrInvalidConfig) {
		t.Errorf("missing CA: %v", err)
	}
}

// Init statements run on each new server connection of the pool, in
// order, on all three databases (a session setting an application needs
// must hold on every connection, not only the first); a failing one fails
// the connection. With "ssl" on and no mode, PostgreSQL connects with
// sslmode=allow, so a server without SSL still accepts it.
func TestConnectionInitStatements(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		cfg["init"] = []string{"CREATE TEMPORARY TABLE init_marker (n INTEGER)", "INSERT INTO init_marker (n) VALUES (1)"}
		if kind == "postgres" {
			cfg["ssl"] = true
		}
		c := customConnection(t, cfg)
		assertInitRan(t, c)

		cfg["init"] = []string{"SELECT * FROM no_such_table"}
		bad := customConnection(t, cfg)
		err = bad.Connect(context.Background())
		if !errors.Is(err, database.ErrMissingConnection) || !strings.Contains(err.Error(), "no_such_table") {
			t.Errorf("failing init: %v", err)
		}
	})
}

// Ports: Database/Driver/SqliteTest::testConnectionSharedCached
//
// Two connections to a shared-cache in-memory database see the same
// tables, and no file named after the URI is created.
func TestSqliteSharedCache(t *testing.T) {
	cfg := map[string]any{"driver": "Sqlite", "database": ":memory:", "cache": "shared"}
	first := customConnection(t, cfg)
	if got := sqliteTables(t, first); len(got) != 0 {
		t.Fatalf("tables = %v", got)
	}
	ctx := context.Background()
	if _, err := first.Execute(ctx, "CREATE TABLE test (test int)"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = first.Execute(ctx, "DROP TABLE test") })
	if got := sqliteTables(t, first); !slices.Equal(got, []string{"test"}) {
		t.Fatalf("tables = %v", got)
	}
	second := customConnection(t, cfg)
	if got := sqliteTables(t, second); !slices.Equal(got, []string{"test"}) {
		t.Errorf("second connection's tables = %v", got)
	}
	for _, name := range []string{"file::memory:?cache=shared", ":memory:"} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("file %q exists (%v)", name, err)
		}
	}
}

// customConnection is a connection from a configuration map, closed when
// the test ends.
func customConnection(t *testing.T, cfg map[string]any) *database.Connection {
	t.Helper()
	cfg["name"] = "custom"
	c, err := database.NewConnection(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// assertInitRan checks that two server connections open at the same time
// each ran the init statements once (the temporary table is per
// connection, and a second run would fail to create it).
func assertInitRan(t *testing.T, c *database.Connection) {
	t.Helper()
	count := func(ctx context.Context) {
		rows, err := c.Query(ctx, "SELECT COUNT(*) FROM init_marker")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var n int
		for rows.Next() {
			if err := rows.Scan(&n); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("init_marker has %d rows, want 1", n)
		}
	}
	err := c.Session(context.Background(), func(ctx context.Context) error {
		count(ctx)
		// A second session while the first holds its connection opens
		// another one.
		return c.Session(context.Background(), func(ctx2 context.Context) error {
			count(ctx2)
			return nil
		})
	})
	if err != nil {
		t.Fatal(err)
	}
}

// sqliteTables lists the tables of a SQLite database.
func sqliteTables(t *testing.T, c *database.Connection) []string {
	t.Helper()
	rows, err := c.Query(context.Background(), "SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out = append(out, name)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

// writeCertificates writes a CA, a client certificate it signed and the
// client's key as PEM files, and returns their paths (key, cert, ca).
func writeCertificates(t *testing.T) (string, string, string) {
	t.Helper()
	dir := t.TempDir()
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	caTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "gocake test CA"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	clientKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	clientTemplate := &x509.Certificate{
		SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: "gocake"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	clientDER, err := x509.CreateCertificate(rand.Reader, clientTemplate, caTemplate, &clientKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(clientKey)
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, kind string, der []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, pem.EncodeToMemory(&pem.Block{Type: kind, Bytes: der}), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	return write("client.key", "PRIVATE KEY", keyDER), write("client.crt", "CERTIFICATE", clientDER), write("ca.crt", "CERTIFICATE", caDER)
}
