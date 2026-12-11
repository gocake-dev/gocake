package datasource

import (
	"errors"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/core"
)

// fakeConnection plays TestApp\Datasource\FakeConnection: it keeps the
// configuration it was built from.
type fakeConnection struct {
	config map[string]any
	closed bool
}

func (f *fakeConnection) ConfigName() string {
	name, _ := f.config["name"].(string)
	return name
}

func (f *fakeConnection) Close() error {
	f.closed = true
	return nil
}

func init() {
	factory := func(config map[string]any) (Connection, error) {
		return &fakeConnection{config: config}, nil
	}
	RegisterClass("FakeConnection", factory)
	RegisterClass("TestPlugin.TestSource", factory)
}

// reset drops what a test configured, as ConnectionManagerTest::tearDown does.
func reset(t *testing.T) {
	t.Cleanup(func() {
		Drop("test_variant")
		DropAlias("other_name")
		DropAlias("test2")
	})
}

// Ports: Datasource/ConnectionManagerTest::testConfigVariants, Datasource/ConnectionManagerTest::testConfigured
//
// A connection can be configured from a class name or as a ready instance,
// and either way shows up among the configured names.
func TestConfigVariants(t *testing.T) {
	reset(t)
	if slices.Contains(Configured(), "test_variant") {
		t.Fatal("test_variant should not be configured yet")
	}
	if err := SetConfig("test_variant", map[string]any{"className": "FakeConnection", "database": ":memory:"}); err != nil {
		t.Fatal(err)
	}
	c, err := Get("test_variant")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.(*fakeConnection); !ok {
		t.Fatalf("Get returned %T, want *fakeConnection", c)
	}
	if !slices.Contains(Configured(), "test_variant") {
		t.Fatal("test_variant should be configured")
	}
	Drop("test_variant")

	if err := SetConnection("test_variant", &fakeConnection{}); err != nil {
		t.Fatal(err)
	}
	if c, err := Get("test_variant"); err != nil || c == nil {
		t.Fatalf("Get after SetConnection = %v, %v", c, err)
	}
}

// Ports: Datasource/ConnectionManagerTest::testConfigInvalidOptions
//
// A class name nobody registered is an error at Get, not a nil connection.
func TestConfigInvalidOptions(t *testing.T) {
	reset(t)
	if err := SetConfig("test_variant", map[string]any{"className": `Herp\Derp`}); err != nil {
		t.Fatal(err)
	}
	_, err := Get("test_variant")
	if !errors.Is(err, ErrMissingDatasource) {
		t.Fatalf("Get error = %v, want ErrMissingDatasource", err)
	}
}

// Ports: Datasource/ConnectionManagerTest::testConfigDuplicateConfig
//
// Reconfiguring a name would silently swap the database under running code,
// so it is refused.
func TestConfigDuplicateConfig(t *testing.T) {
	reset(t)
	settings := map[string]any{"className": "FakeConnection", "database": ":memory:"}
	if err := SetConfig("test_variant", settings); err != nil {
		t.Fatal(err)
	}
	err := SetConfig("test_variant", settings)
	if !errors.Is(err, core.ErrConfigExists) || err.Error() != "cannot reconfigure existing key `test_variant`" {
		t.Fatalf("second SetConfig error = %v", err)
	}
}

// Ports: Datasource/ConnectionManagerTest::testGetFailOnMissingConfig
//
// Asking for an unknown connection names it in the error.
func TestGetFailOnMissingConfig(t *testing.T) {
	_, err := Get("test_variant")
	if !errors.Is(err, ErrMissingConfig) {
		t.Fatalf("error = %v, want ErrMissingConfig", err)
	}
	want := "datasource configuration not found: the datasource configuration `test_variant` was not found"
	if err.Error() != want {
		t.Fatalf("error = %q, want %q", err, want)
	}
}

// Ports: Datasource/ConnectionManagerTest::testGet, Datasource/ConnectionManagerTest::testSetConfigName
//
// A connection is built once and shared, and knows the name it was
// configured under.
func TestGetReturnsTheSameNamedConnection(t *testing.T) {
	reset(t)
	if err := SetConfig("test_variant", map[string]any{"className": "FakeConnection", "database": ":memory:"}); err != nil {
		t.Fatal(err)
	}
	a, err := Get("test_variant")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Get("test_variant")
	if a != b {
		t.Fatal("Get should return the same connection every time")
	}
	if a.ConfigName() != "test_variant" {
		t.Fatalf("ConfigName() = %q", a.ConfigName())
	}
}

// Ports: Datasource/ConnectionManagerTest::testGetNoAlias
//
// GetWithoutAlias ignores aliases, so a test can reach the real connection.
func TestGetNoAlias(t *testing.T) {
	reset(t)
	if err := SetConfig("test_variant", map[string]any{"className": "FakeConnection"}); err != nil {
		t.Fatal(err)
	}
	Alias("test_variant", "other_name")
	_, err := GetWithoutAlias("other_name")
	if !errors.Is(err, ErrMissingConfig) {
		t.Fatalf("error = %v, want ErrMissingConfig", err)
	}
}

// Ports: Datasource/ConnectionManagerTest::testGetPluginDataSource
//
// The factory receives the configuration without className and with the
// connection's name, which is how a plugin's datasource reads its settings.
func TestGetPluginDataSource(t *testing.T) {
	reset(t)
	if err := SetConfig("test_variant", map[string]any{"className": "TestPlugin.TestSource", "foo": "bar"}); err != nil {
		t.Fatal(err)
	}
	c, err := Get("test_variant")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"foo": "bar", "name": "test_variant"}
	if got := c.(*fakeConnection).config; !reflect.DeepEqual(got, want) {
		t.Fatalf("config = %v, want %v", got, want)
	}
}

// Ports: Datasource/ConnectionManagerTest::testDrop
//
// Dropping a configuration removes it (and closes what was built from it);
// dropping an unknown name reports false.
func TestDrop(t *testing.T) {
	reset(t)
	if err := SetConfig("test_variant", map[string]any{"className": "FakeConnection"}); err != nil {
		t.Fatal(err)
	}
	c, err := Get("test_variant")
	if err != nil {
		t.Fatal(err)
	}
	if !Drop("test_variant") {
		t.Fatal("Drop should report true for a configured name")
	}
	if slices.Contains(Configured(), "test_variant") {
		t.Fatal("test_variant is still configured")
	}
	if !c.(*fakeConnection).closed {
		t.Fatal("Drop should close the connection")
	}
	if Drop("probably_does_not_exist") {
		t.Fatal("Drop should report false for an unknown name")
	}
}

// Ports: Datasource/ConnectionManagerTest::testAliases, Datasource/ConnectionManagerTest::testAlias
//
// An alias resolves to the same connection as its source, and can be listed
// and removed.
func TestAliases(t *testing.T) {
	reset(t)
	before := Aliases()
	Alias("test", "test2")
	got := Aliases()
	if got["test2"] != "test" || len(got) != len(before)+1 {
		t.Fatalf("Aliases() = %v", got)
	}
	DropAlias("test2")
	if !reflect.DeepEqual(Aliases(), before) {
		t.Fatalf("Aliases() after DropAlias = %v, want %v", Aliases(), before)
	}

	if err := SetConfig("test_variant", map[string]any{"className": "FakeConnection"}); err != nil {
		t.Fatal(err)
	}
	Alias("test_variant", "other_name")
	a, err := Get("test_variant")
	if err != nil {
		t.Fatal(err)
	}
	b, err := Get("other_name")
	if err != nil || a != b {
		t.Fatalf("Get(alias) = %v, %v; want the source connection", b, err)
	}
}

// Ports: Datasource/ConnectionManagerTest::testConfigWithObject, Datasource/ConnectionManagerTest::testConfigWithCallable
//
// A ready connection is handed out as is, and a factory function receives
// the configuration's name and is called once.
func TestConfigWithObjectAndFactory(t *testing.T) {
	reset(t)
	conn := &fakeConnection{}
	if err := SetConnection("test_variant", conn); err != nil {
		t.Fatal(err)
	}
	if c, _ := Get("test_variant"); c != conn {
		t.Fatal("Get should return the configured instance")
	}
	Drop("test_variant")

	calls := 0
	err := SetFactory("test_variant", func(name string) (Connection, error) {
		calls++
		if name != "test_variant" {
			t.Errorf("factory called with %q", name)
		}
		return conn, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if c, _ := Get("test_variant"); c != conn {
			t.Fatal("Get should return what the factory made")
		}
	}
	if calls != 1 {
		t.Fatalf("factory called %d times, want 1", calls)
	}
}

// Ports: Datasource/ConnectionManagerTest::testParseDsn
//
// DATABASE_URL is a DSN: every form an application may be given must turn
// into the driver, host, port, credentials and database it names, including
// passwords full of URL punctuation.
func TestParseDSN(t *testing.T) {
	cases := map[string]struct {
		dsn  string
		want map[string]any
	}{
		"no user": {"mysql://localhost:3306/database", map[string]any{
			"className": "Connection", "driver": "Mysql", "host": "localhost", "database": "database", "port": 3306, "scheme": "mysql",
		}},
		"subdomain host": {"mysql://my.host-name.com:3306/database", map[string]any{
			"className": "Connection", "driver": "Mysql", "host": "my.host-name.com", "database": "database", "port": 3306, "scheme": "mysql",
		}},
		"user & pass": {"mysql://root:secret@localhost:3306/database?log=1", map[string]any{
			"scheme": "mysql", "className": "Connection", "driver": "Mysql", "host": "localhost", "username": "root",
			"password": "secret", "port": 3306, "database": "database", "log": "1",
		}},
		"no password": {"mysql://user@localhost:3306/database", map[string]any{
			"className": "Connection", "driver": "Mysql", "host": "localhost", "database": "database", "port": 3306,
			"scheme": "mysql", "username": "user",
		}},
		"empty password": {"mysql://user:@localhost:3306/database", map[string]any{
			"className": "Connection", "driver": "Mysql", "host": "localhost", "database": "database", "port": 3306,
			"scheme": "mysql", "username": "user", "password": "",
		}},
		"sqlite memory": {"sqlite:///:memory:", map[string]any{
			"className": "Connection", "driver": "Sqlite", "database": ":memory:", "scheme": "sqlite",
		}},
		"sqlite path": {"sqlite:////absolute/path", map[string]any{
			"className": "Connection", "driver": "Sqlite", "database": "/absolute/path", "scheme": "sqlite",
		}},
		"sqlite database query": {"sqlite:///?database=:memory:", map[string]any{
			"className": "Connection", "driver": "Sqlite", "database": ":memory:", "scheme": "sqlite",
		}},
		"sqlserver": {`sqlserver://sa:Password12!@.\SQL2012SP1/cakephp?MultipleActiveResultSets=false`, map[string]any{
			"className": "Connection", "driver": "Sqlserver", "host": `.\SQL2012SP1`, "MultipleActiveResultSets": false,
			"password": "Password12!", "database": "cakephp", "scheme": "sqlserver", "username": "sa",
		}},
		"sqllocaldb": {`sqlserver://username:password@(localdb)\.\DeptSharedLocalDB/database`, map[string]any{
			"className": "Connection", "driver": "Sqlserver", "host": `(localdb)\.\DeptSharedLocalDB`,
			"password": "password", "database": "database", "scheme": "sqlserver", "username": "username",
		}},
		"classname query arg": {`mysql://localhost/database?className=Custom\Driver`, map[string]any{
			"className": "Connection", "database": "database", "driver": `Custom\Driver`, "host": "localhost", "scheme": "mysql",
		}},
		"classname and port": {`mysql://localhost:3306/database?className=Custom\Driver`, map[string]any{
			"className": "Connection", "database": "database", "driver": `Custom\Driver`, "host": "localhost",
			"scheme": "mysql", "port": 3306,
		}},
		"custom connection class": {"Connection://localhost:3306/database?driver=Mysql", map[string]any{
			"className": "Connection", "database": "database", "driver": "Mysql", "host": "localhost",
			"scheme": "Connection", "port": 3306,
		}},
		// Deviation (REV-88): user-info is percent-decoded with url.PathUnescape
		// (%20 -> space), where CakePHP leaves user-info raw.
		"complex password": {"mysql://user:/?#][{}$%20@!@localhost:3306/database?log=1&quoteIdentifiers=1", map[string]any{
			"className": "Connection", "database": "database", "driver": "Mysql", "host": "localhost",
			"password": "/?#][{}$ @!", "port": 3306, "scheme": "mysql", "username": "user",
			"log": "1", "quoteIdentifiers": "1",
		}},
		"percent-encoded credentials": {"postgres://user%40example:p%40ss@localhost:5432/database", map[string]any{
			"className": "Connection", "database": "database", "driver": "Postgres", "host": "localhost",
			"password": "p@ss", "port": 5432, "scheme": "postgres", "username": "user@example",
		}},
	}
	for name, c := range cases {
		got, err := ParseDSN(c.dsn)
		if err != nil {
			t.Errorf("%s: ParseDSN(%q): %v", name, c.dsn, err)
			continue
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: ParseDSN(%q)\n got %#v\nwant %#v", name, c.dsn, got, c.want)
		}
	}
}

// Ports: Datasource/ConnectionManagerTest::testParseDsnInvalid
//
// A string that is not a DSN is an error naming it.
func TestParseDSNInvalid(t *testing.T) {
	_, err := ParseDSN("bagof:nope")
	if err == nil || err.Error() != "invalid DSN: the DSN string `bagof:nope` could not be parsed" {
		t.Fatalf("error = %v", err)
	}
}

// SetConfig expands a "url" key, letting explicitly set keys win, as
// StaticConfigTrait::setConfig does.
func TestSetConfigExpandsURL(t *testing.T) {
	reset(t)
	err := SetConfig("test_variant", map[string]any{"url": "mysql://u:p@db:3307/app", "database": "other"})
	if err != nil {
		t.Fatal(err)
	}
	got := Config("test_variant")
	want := map[string]any{
		"className": "Connection", "driver": "Mysql", "scheme": "mysql", "host": "db", "port": 3307,
		"username": "u", "password": "p", "database": "other", "name": "test_variant",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Config = %#v, want %#v", got, want)
	}
}

// A factory may look up another connection while its own is being built
// (a read replica built from the primary's settings, say): the manager
// does not hold its lock while a factory runs, so the nested Get returns
// instead of deadlocking. Goroutines that build the same connection at
// once all get the one that was stored, and the spares are closed.
func TestGetFromFactory(t *testing.T) {
	if err := SetConfig("nested_primary", map[string]any{"className": "FakeConnection"}); err != nil {
		t.Fatal(err)
	}
	err := SetFactory("nested_replica", func(name string) (Connection, error) {
		primary, err := Get("nested_primary")
		if err != nil {
			return nil, err
		}
		return &fakeConnection{config: map[string]any{"name": name, "of": primary.ConfigName()}}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		c, err := Get("nested_replica")
		if err == nil && c.(*fakeConnection).config["of"] != "nested_primary" {
			err = errors.New("the replica was not built from the primary")
		}
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		// No cleanup: Drop would wait for the lock the deadlock holds.
		t.Fatal("Get from inside a factory deadlocked")
	}
	t.Cleanup(func() {
		Drop("nested_primary")
		Drop("nested_replica")
		Drop("concurrent")
	})

	var mu sync.Mutex
	var built []*fakeConnection
	if err := SetFactory("concurrent", func(name string) (Connection, error) {
		c := &fakeConnection{config: map[string]any{"name": name}}
		mu.Lock()
		built = append(built, c)
		mu.Unlock()
		return c, nil
	}); err != nil {
		t.Fatal(err)
	}
	const n = 8
	got := make([]Connection, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			c, err := Get("concurrent")
			if err != nil {
				t.Error(err)
			}
			got[i] = c
		})
	}
	wg.Wait()
	for _, c := range got[1:] {
		if c != got[0] {
			t.Fatal("concurrent Gets returned different connections")
		}
	}
	for _, c := range built {
		if c.closed == (c == got[0]) {
			t.Errorf("connection %p closed %v; only spares are closed", c, c.closed)
		}
	}
}
