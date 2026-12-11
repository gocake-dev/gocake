// Package testdb gives tests a fresh database on each of the three servers
// gocake supports: a SQLite file, and a database named gocake_<random> on the
// local MySQL and PostgreSQL servers named by GOCAKE_TEST_MYSQL_URL and
// GOCAKE_TEST_POSTGRES_URL (see scripts/env.sh). Databases are dropped when
// the test ends.
package testdb

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
)

// Kinds are the database kinds every database test runs on.
var Kinds = []string{"sqlite", "mysql", "postgres"}

// Run runs fn as a subtest for each kind with the DSN URL of a new, empty
// database of that kind.
func Run(t *testing.T, fn func(t *testing.T, kind, dsn string)) {
	t.Helper()
	for _, kind := range Kinds {
		t.Run(kind, func(t *testing.T) {
			fn(t, kind, New(t, kind))
		})
	}
}

// New creates an empty database of the given kind and returns its DSN URL.
func New(t testing.TB, kind string) string {
	t.Helper()
	name := "gocake_" + random()
	switch kind {
	case "sqlite":
		return "sqlite:///" + filepath.Join(t.TempDir(), name+".sqlite")
	case "mysql":
		server := serverURL(t, "GOCAKE_TEST_MYSQL_URL")
		admin := mysqlAdmin(t, server)
		create(t, admin, "CREATE DATABASE `"+name+"`", "DROP DATABASE IF EXISTS `"+name+"`")
		return server.String() + "/" + name
	case "postgres":
		server := serverURL(t, "GOCAKE_TEST_POSTGRES_URL")
		admin := postgresAdmin(t, server)
		create(t, admin, `CREATE DATABASE "`+name+`"`, `DROP DATABASE IF EXISTS "`+name+`" WITH (FORCE)`)
		return server.String() + "/" + name
	}
	t.Fatalf("testdb: unknown database kind %q", kind)
	return ""
}

func random() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func serverURL(t testing.TB, env string) *url.URL {
	t.Helper()
	raw := os.Getenv(env)
	if raw == "" {
		t.Fatalf("testdb: %s is not set; source scripts/env.sh", env)
	}
	u, err := url.Parse(strings.TrimRight(raw, "/"))
	if err != nil {
		t.Fatalf("testdb: %s: %v", env, err)
	}
	return u
}

func mysqlAdmin(t testing.TB, server *url.URL) *sql.DB {
	t.Helper()
	c := mysql.NewConfig()
	c.User = server.User.Username()
	c.Passwd, _ = server.User.Password()
	c.Net, c.Addr = "tcp", server.Host
	connector, err := mysql.NewConnector(c)
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	return sql.OpenDB(connector)
}

func postgresAdmin(t testing.TB, server *url.URL) *sql.DB {
	t.Helper()
	cc, err := pgx.ParseConfig(server.String() + "/postgres")
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	return sql.OpenDB(stdlib.GetConnector(*cc))
}

// create runs the CREATE statement on the admin connection and registers the
// DROP statement to run when the test ends.
func create(t testing.TB, admin *sql.DB, createSQL, dropSQL string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := admin.ExecContext(ctx, createSQL); err != nil {
		_ = admin.Close()
		t.Fatalf("testdb: %s: %v", createSQL, err)
	}
	t.Cleanup(func() {
		defer func() { _ = admin.Close() }()
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := drop(ctx, admin, dropSQL); err != nil {
			t.Errorf("testdb: %s: %v", dropSQL, err)
		}
	})
}

// drop runs the DROP statement, retrying while it fails. A server process
// that is not the test's own can hold the new database for a moment: on
// PostgreSQL an autovacuum worker runs as the superuser, and WITH (FORCE)
// may not terminate it for the gocake role (SQLSTATE 42501), nor can a
// plain drop proceed while it is connected (55006). Such a worker leaves on
// its own, so the drop is retried until the context ends.
func drop(ctx context.Context, admin *sql.DB, dropSQL string) error {
	for wait := 50 * time.Millisecond; ; wait = min(2*wait, time.Second) {
		_, err := admin.ExecContext(ctx, dropSQL)
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}
