package connectiontest

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

// appDriver is an application's own driver: it embeds a built-in one, as
// CakePHP's TestApp\Database\Driver\TestDriver extends Sqlite.
type appDriver struct{ *database.Sqlite }

// pluginDriver is a plugin's driver, registered under a plugin-qualified
// name (TestPlugin\Database\Driver\TestDriver).
type pluginDriver struct{ *database.Sqlite }

// pgDriver embeds the PostgreSQL driver: it must compile PostgreSQL's SQL.
type pgDriver struct{ *database.Postgres }

// embedding returns a factory for a driver that wraps the built-in driver
// base.
func embedding[B database.Driver](base string, wrap func(B) database.Driver) database.DriverFactory {
	return func(config map[string]any) (database.Driver, error) {
		d, err := database.NewDriver(base, config)
		if err != nil {
			return nil, err
		}
		return wrap(d.(B)), nil
	}
}

func init() {
	database.RegisterDriver("TestDriver", embedding("Sqlite", func(d *database.Sqlite) database.Driver { return appDriver{d} }))
	database.RegisterDriver("TestPlugin.TestDriver", embedding("Sqlite", func(d *database.Sqlite) database.Driver { return pluginDriver{d} }))
	database.RegisterDriver("TestPgDriver", embedding("Postgres", func(d *database.Postgres) database.Driver { return pgDriver{d} }))
}

// A configuration names its driver, and an application or a plugin can
// provide its own under a name of its choosing; the built-in drivers are
// found under their short names. Without this an application could not
// adjust a driver (its init statements, a feature check) and keep using
// every connection API.
//
// Ports: Database/ConnectionTest::testDriverOptionClassNameSupport
func TestDriverOptionNamesRegisteredDriver(t *testing.T) {
	c, err := database.NewConnection(map[string]any{"driver": "TestDriver", "name": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Driver().(appDriver); !ok {
		t.Errorf("TestDriver gave %T", c.Driver())
	}
	c, err = database.NewConnection(map[string]any{"driver": "TestPlugin.TestDriver", "name": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Driver().(pluginDriver); !ok {
		t.Errorf("TestPlugin.TestDriver gave %T", c.Driver())
	}
	for name, want := range map[string]string{"Sqlite": "*database.Sqlite", "Mysql": "*database.Mysql", "Postgres": "*database.Postgres"} {
		if got := typeName(offlineConn(t, name).Driver()); got != want {
			t.Errorf("%s gave %s", name, got)
		}
	}
}

func typeName(v any) string { return fmt.Sprintf("%T", v) }

// A registered driver reads the connection settings as the driver it embeds
// does, and works as a connection: it queries the database.
func TestRegisteredDriverRunsQueries(t *testing.T) {
	c, err := database.NewConnection(map[string]any{"driver": "TestDriver", "name": "test", "database": ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if got := c.Driver().Config().Encoding; got != "utf8" {
		t.Errorf("encoding default = %q, want SQLite's utf8", got)
	}
	if got := c.Driver().Name(); got != "Sqlite" {
		t.Errorf("Name = %q, want the embedded driver's", got)
	}
	stmt, err := c.Query(context.Background(), "SELECT 1 + 1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stmt.Close() }()
	var n int
	if !stmt.Next() || stmt.Scan(&n) != nil || n != 2 {
		t.Fatalf("SELECT 1 + 1 = %d, %v", n, stmt.Err())
	}
	_, err = database.NewConnection(map[string]any{"driver": "TestDriver", "name": "test", "port": "x"})
	if !errors.Is(err, database.ErrInvalidConfig) {
		t.Errorf("bad port: %v, want ErrInvalidConfig", err)
	}
}

// The PostgreSQL dialect follows a driver that embeds the PostgreSQL
// driver: aliases are replaced in HAVING and an insert returns its row.
func TestRegisteredDriverKeepsEmbeddedDialect(t *testing.T) {
	q := offlineConn(t, "TestPgDriver").SelectQuery()
	q.Select("author_id").SelectAs("n", q.Func().Count("id")).From("posts").GroupBy("author_id").
		Having(database.NewQueryExpression(nil, nil, "").Gte("n", 2, "integer"))
	if got, _ := dbtest.SQLOf(t, q); !strings.HasSuffix(got, "HAVING COUNT(id) >= :c0") {
		t.Errorf("having: %s", got)
	}
	sql, err := offlineConn(t, "TestPgDriver").InsertQuery("posts").Insert("title").Values(map[string]any{"title": "a"}).SQL(nil)
	if err != nil || !strings.HasSuffix(sql, " RETURNING *") {
		t.Errorf("insert: %s, %v", sql, err)
	}
}

// Registering a name twice, an empty name or a nil factory is a
// programming error, reported when the program starts.
func TestRegisterDriverPanics(t *testing.T) {
	sqlite := embedding("Sqlite", func(d *database.Sqlite) database.Driver { return appDriver{d} })
	for name, register := range map[string]func(){
		"taken":       func() { database.RegisterDriver("Sqlite", sqlite) },
		"registered":  func() { database.RegisterDriver("TestDriver", sqlite) },
		"empty name":  func() { database.RegisterDriver("", sqlite) },
		"nil factory": func() { database.RegisterDriver("Other", nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s: no panic", name)
				}
			}()
			register()
		}()
	}
}
