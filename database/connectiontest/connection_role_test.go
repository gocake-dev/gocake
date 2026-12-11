package connectiontest

import (
	"context"
	"errors"
	"maps"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// roleConfig returns the configuration of the database at dsn, named
// "test", with extra keys added.
func roleConfig(t *testing.T, dsn string, extra map[string]any) map[string]any {
	t.Helper()
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	config["name"] = "test"
	maps.Copy(config, extra)
	return config
}

// newRoleConnection creates a connection from config, closed when the
// test ends.
func newRoleConnection(t *testing.T, config map[string]any) *database.Connection {
	t.Helper()
	c, err := database.NewConnection(config)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// Ports: Database/ConnectionTest::testDifferentReadDriver, Database/ConnectionTest::testDifferentWriteDriver, Database/ConnectionTest::testSameReadWriteConfig, Database/ConnectionTest::testEmptyReadWriteConfig, Database/ConnectionTest::testSingleEmptyReadWriteConfig
//
// A "read" or "write" key, even an empty one or one equal to the other,
// gives each role its own driver (and pool), each knowing its role; an
// application configures a replica this way and must be able to tell the
// two apart. Without either key both roles share the write driver.
func TestConnectionRoleDrivers(t *testing.T) {
	dsn := testdb.New(t, "sqlite")
	cases := map[string]map[string]any{
		"different read":   {"read": map[string]any{"database": "read_test.db"}},
		"different write":  {"write": map[string]any{"database": "read_test.db"}},
		"same read/write":  {"read": map[string]any{"database": "read_test.db"}, "write": map[string]any{"database": "read_test.db"}},
		"empty read/write": {"read": map[string]any{}, "write": map[string]any{}},
		"single empty":     {"read": map[string]any{}},
	}
	for name, extra := range cases {
		t.Run(name, func(t *testing.T) {
			c := newRoleConnection(t, roleConfig(t, dsn, extra))
			read, write := c.RoleDriver(database.RoleRead), c.RoleDriver(database.RoleWrite)
			if read == write {
				t.Fatal("the read and write roles share a driver")
			}
			if got := read.Config().Role; got != database.RoleRead {
				t.Errorf("read driver's role = %q", got)
			}
			if got := write.Config().Role; got != database.RoleWrite {
				t.Errorf("write driver's role = %q", got)
			}
			if c.Driver() != write {
				t.Error("Driver() is not the write role's driver")
			}
		})
	}
	t.Run("no role keys", func(t *testing.T) {
		c := newRoleConnection(t, roleConfig(t, dsn, nil))
		if c.RoleDriver(database.RoleRead) != c.RoleDriver(database.RoleWrite) {
			t.Error("without read/write keys the roles have different drivers")
		}
		if got := c.Driver().Config().Role; got != database.RoleWrite {
			t.Errorf("the shared driver's role = %q, want write", got)
		}
	})
}

// Ports: Database/ConnectionTest::testRoleSpecificOverrides, Database/ConnectionTest::testRoleConfigInheritance
//
// A role's settings override the shared ones and inherit the rest, so a
// replica needs only what differs (its host or user) in its own key.
// CakePHP's override case uses the "log" setting, which gocake's drivers
// do not have; the time zone stands in for it.
func TestConnectionRoleConfigInheritance(t *testing.T) {
	c := newRoleConnection(t, map[string]any{
		"driver":   "Sqlite",
		"name":     "test",
		"database": ":memory:",
		"username": "default-user",
		"password": "default-pass",
		"timezone": "UTC",
		"read":     map[string]any{"username": "read-user"},
		"write":    map[string]any{"database": "write.db", "timezone": "+02:00"},
	})
	read := c.RoleDriver(database.RoleRead).Config()
	if read.Username != "read-user" || read.Database != ":memory:" || read.Password != "default-pass" || read.Timezone != "UTC" {
		t.Errorf("read config = %+v, want read-user on :memory: with the shared password and time zone", read)
	}
	write := c.RoleDriver(database.RoleWrite).Config()
	if write.Database != "write.db" || write.Username != "default-user" || write.Timezone != "+02:00" {
		t.Errorf("write config = %+v, want write.db as default-user at +02:00", write)
	}
	if got := c.Config()["read"]; got == nil {
		t.Error("Config() lost the read key")
	}
}

// Role settings that are not a map are refused when the connection is
// created, not ignored: a mistyped replica configuration would otherwise
// silently send reads to the primary.
func TestConnectionRoleConfigMustBeAMap(t *testing.T) {
	_, err := database.NewConnection(map[string]any{"driver": "Sqlite", "name": "test", "read": "replica"})
	if !errors.Is(err, database.ErrInvalidConfig) {
		t.Fatalf("error = %v, want ErrInvalidConfig", err)
	}
}

// Ports: Database/ConnectionTest::testRole
//
// A connection registered as "<name>:read" is a read connection; the
// connection manager's naming is how CakePHP picks a replica.
func TestConnectionRole(t *testing.T) {
	dsn := testdb.New(t, "sqlite")
	extra := map[string]any{"read": map[string]any{}, "write": map[string]any{}}
	if got := newRoleConnection(t, roleConfig(t, dsn, extra)).Role(); got != database.RoleWrite {
		t.Errorf("Role() = %q, want write", got)
	}
	config := roleConfig(t, dsn, extra)
	config["name"] = "test:read"
	if got := newRoleConnection(t, config).Role(); got != database.RoleRead {
		t.Errorf("Role() of test:read = %q, want read", got)
	}
}

// Ports: Database/QueryTest::testConnectionRoles
//
// Queries run with the write role by default; only a SelectQuery can be
// moved to the read role, and back. An unknown role is an error of the
// query rather than a silent write.
func TestQueryConnectionRoles(t *testing.T) {
	c := newRoleConnection(t, roleConfig(t, testdb.New(t, "sqlite"), nil))
	if got := c.InsertQuery("articles").ConnectionRole(); got != database.RoleWrite {
		t.Errorf("insert role = %q", got)
	}
	if got := c.UpdateQuery("articles").ConnectionRole(); got != database.RoleWrite {
		t.Errorf("update role = %q", got)
	}
	if got := c.DeleteQuery("articles").ConnectionRole(); got != database.RoleWrite {
		t.Errorf("delete role = %q", got)
	}
	q := c.SelectQuery()
	if got := q.ConnectionRole(); got != database.RoleWrite {
		t.Errorf("select role = %q, want write", got)
	}
	if got := q.SetConnectionRole(database.RoleRead).ConnectionRole(); got != database.RoleRead {
		t.Errorf("after SetConnectionRole(read) = %q", got)
	}
	if got := q.UseWriteRole().ConnectionRole(); got != database.RoleWrite {
		t.Errorf("after UseWriteRole = %q", got)
	}
	if got := q.UseReadRole().ConnectionRole(); got != database.RoleRead {
		t.Errorf("after UseReadRole = %q", got)
	}
	if got := q.Clone().(*database.SelectQuery).ConnectionRole(); got != database.RoleRead {
		t.Errorf("a clone's role = %q, want read", got)
	}
	bad := c.SelectQuery().Select("1").SetConnectionRole("replica")
	if _, _, err := bad.Statement(); err == nil {
		t.Error("an unknown role is accepted")
	}
}

// A read-role SelectQuery runs on the read role's database and the others
// on the write role's, while a transaction keeps every query on its own
// server connection so that a read sees the transaction's writes. This is
// what a replica configuration is for: without separate pools the role
// would change nothing.
func TestConnectionRolesChooseThePool(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		readDSN := testdb.New(t, kind)
		readConfig, err := datasource.ParseDSN(readDSN)
		if err != nil {
			t.Fatal(err)
		}
		c := newRoleConnection(t, roleConfig(t, dsn, map[string]any{"read": map[string]any{"database": readConfig["database"]}}))
		if err := c.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		reader := dbtest.Open(t, readDSN)
		for db, label := range map[*database.Connection]string{c: "primary", reader: "replica"} {
			if _, err := db.Execute(ctx, "CREATE TABLE things (label VARCHAR(20))"); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Execute(ctx, "INSERT INTO things (label) VALUES (?)", label); err != nil {
				t.Fatal(err)
			}
		}
		label := func(ctx context.Context, q *database.SelectQuery) string {
			t.Helper()
			rows, err := q.Select("label").From("things").All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 {
				t.Fatalf("rows = %v", rows)
			}
			return rows[0]["label"].(string)
		}
		if got := label(ctx, c.SelectQuery()); got != "primary" {
			t.Errorf("write-role select read %q", got)
		}
		if got := label(ctx, c.SelectQuery().UseReadRole()); got != "replica" {
			t.Errorf("read-role select read %q", got)
		}
		n, err := c.SelectQuery().UseReadRole().From("things").Where(map[string]any{"label": "replica"}).Count(ctx)
		if err != nil || n != 1 {
			t.Errorf("read-role count = %d, %v; want 1", n, err)
		}
		rows, err := c.SelectQuery().UseReadRole().Select("label").From("things").Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var got any
		for row, err := range rows.Rows() {
			if err != nil {
				t.Fatal(err)
			}
			got = row["label"]
		}
		if got != "replica" {
			t.Errorf("read-role Execute read %q", got)
		}
		err = c.Transactional(ctx, func(ctx context.Context) error {
			if _, err := c.InsertQuery("things").Insert("label").Values(map[string]any{"label": "new"}).Execute(ctx); err != nil {
				return err
			}
			n, err := c.SelectQuery().UseReadRole().From("things").Count(ctx)
			if err != nil {
				return err
			}
			if n != 2 {
				t.Errorf("read-role count inside the transaction = %d, want 2 (the primary with its new row)", n)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
