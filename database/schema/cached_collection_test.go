package schema

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/database"
)

// useCacheConfig configures the cache name with a fresh ArrayEngine for
// the test and drops it afterwards.
func useCacheConfig(t *testing.T, name string) *cache.ArrayEngine {
	t.Helper()
	engine := cache.NewArrayEngine(0)
	if err := cache.SetConfig(name, engine); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cache.Drop(name) })
	return engine
}

func cached(t *testing.T, engine cache.Engine, key string) (any, bool) {
	t.Helper()
	v, ok, err := engine.Get(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return v, ok
}

// Ports: Database/Schema/CollectionTest::testDescribeCache, Database/SchemaCacheTest::testGetSchemaWithConnectionInstance
//
// With the metadata cache enabled, a table is read from the database once
// and then from the cache, under "<connection>_<table>"; the cached and
// the fresh description are the same. Turning the cache on and off is
// what decides whether the connection's collection is a cached one.
func TestDescribeCache(t *testing.T) {
	ctx := context.Background()
	for name, e := range describeDialects(t) {
		t.Run(name, func(t *testing.T) {
			engine := useCacheConfig(t, database.DefaultMetadataCache)
			e.conn.CacheMetadata(database.DefaultMetadataCache)
			t.Cleanup(func() { e.conn.CacheMetadata("") })
			c, err := CollectionFor(e.conn)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := c.(*CachedCollection); !ok {
				t.Fatalf("CollectionFor = %T, want *CachedCollection", c)
			}
			table, err := c.Describe(ctx, "users")
			if err != nil {
				t.Fatal(err)
			}
			if err := engine.Delete(ctx, "test_users"); err != nil {
				t.Fatal(err)
			}
			c, err = CollectionFor(e.conn)
			if err != nil {
				t.Fatal(err)
			}
			result, err := c.Describe(ctx, "users")
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(table, result) {
				t.Errorf("Describe after clearing = %+v, want %+v", result, table)
			}
			v, ok := cached(t, engine, "test_users")
			if !ok || !reflect.DeepEqual(v, table) {
				t.Errorf("cached test_users = %+v, %v, want %+v", v, ok, table)
			}

			e.conn.CacheMetadata("")
			c, err = CollectionFor(e.conn)
			if err != nil {
				t.Fatal(err)
			}
			if _, ok := c.(*Collection); !ok {
				t.Errorf("CollectionFor with the cache disabled = %T, want *Collection", c)
			}
		})
	}
}

// A caller that changes the TableSchema it was given must not change
// what later callers read from the cache: the ArrayEngine keeps values as
// given, so the collection stores and returns copies.
func TestCachedCollectionReturnsCopies(t *testing.T) {
	ctx := context.Background()
	_, conn := sqliteDialect(t)
	run(t, conn, []string{"CREATE TABLE users (id INTEGER PRIMARY KEY, username VARCHAR(50))"})
	inner, err := NewCollection(conn)
	if err != nil {
		t.Fatal(err)
	}
	c := NewCachedCollection(inner, "test", cache.NewArrayEngine(0))
	first, err := c.Describe(ctx, "users")
	if err != nil {
		t.Fatal(err)
	}
	first.RemoveColumn("username")
	again, err := c.Describe(ctx, "users")
	if err != nil {
		t.Fatal(err)
	}
	if !again.HasColumn("username") {
		t.Errorf("cached description lost a column the first caller removed: %v", again.Columns())
	}
	again.AddColumn(Column{Name: "extra", Type: TypeString})
	third, err := c.Describe(ctx, "users")
	if err != nil {
		t.Fatal(err)
	}
	if third.HasColumn("extra") {
		t.Errorf("cached description gained a column a caller added: %v", third.Columns())
	}
}

// Ports: Database/ConnectionTest::testGetCachedCollection
//
// The cache keys start with the connection's name unless the connection
// names its own prefix, so two connections to different databases do
// not read each other's tables. Building the collection does not connect.
func TestGetCachedCollection(t *testing.T) {
	useCacheConfig(t, database.DefaultMetadataCache)
	for _, c := range []struct {
		config map[string]any
		want   string
	}{
		{map[string]any{"driver": "Sqlite", "database": ":memory:", "name": "default", "cacheMetadata": true}, "default_key"},
		{map[string]any{"driver": "Sqlite", "database": ":memory:", "name": "default", "cacheMetadata": true, "cacheKeyPrefix": "foo"}, "foo_key"},
	} {
		conn, err := database.NewConnection(c.config)
		if err != nil {
			t.Fatal(err)
		}
		d, err := CollectionFor(conn)
		if err != nil {
			t.Fatal(err)
		}
		cc, ok := d.(*CachedCollection)
		if !ok {
			t.Fatalf("CollectionFor = %T, want *CachedCollection", d)
		}
		if got := cc.CacheKey("key"); got != c.want {
			t.Errorf("CacheKey(key) = %q, want %q", got, c.want)
		}
		if conn.IsConnected(context.Background()) {
			t.Error("CollectionFor connected to the database")
		}
		_ = conn.Close()
	}
}

// Ports: Database/ConnectionTest::testGetAndSetCacher
//
// An application can hand the connection its own engine for metadata;
// without one the connection resolves the named cache configuration,
// and a configuration that does not exist is an error, not a panic.
func TestConnectionCacher(t *testing.T) {
	conn, err := database.NewConnection(map[string]any{"driver": "Sqlite", "database": ":memory:", "name": "test"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if conn.MetadataCache() != "" {
		t.Errorf("MetadataCache = %q, want disabled", conn.MetadataCache())
	}
	if _, err := conn.Cacher(); !errors.Is(err, cache.ErrMissingConfig) {
		t.Errorf("Cacher without _cake_model_ = %v, want ErrMissingConfig", err)
	}
	engine := cache.NewArrayEngine(0)
	conn.SetCacher(engine)
	if got, err := conn.Cacher(); err != nil || got != engine {
		t.Errorf("Cacher = %v, %v, want the engine set", got, err)
	}
	named := useCacheConfig(t, "orm_cache")
	conn.CacheMetadata("orm_cache")
	if got, err := conn.Cacher(); err != nil || got != named {
		t.Errorf("Cacher after CacheMetadata(orm_cache) = %v, %v, want the orm_cache engine", got, err)
	}
}

// schemaCacheConnection is SchemaCacheTest's setup: an orm_cache
// configuration and a connection named "test" caching its metadata there.
func schemaCacheConnection(t *testing.T, e struct {
	d    Dialect
	conn *database.Connection
}) *cache.ArrayEngine {
	t.Helper()
	engine := useCacheConfig(t, "orm_cache")
	e.conn.CacheMetadata("orm_cache")
	t.Cleanup(func() { e.conn.CacheMetadata("") })
	return engine
}

// Ports: Database/SchemaCacheTest::testBuildNoArgs, Database/SchemaCacheTest::testBuildNamedModel, Database/SchemaCacheTest::testBuildOverwritesExistingData, Database/SchemaCacheTest::testClearNoArgs, Database/SchemaCacheTest::testClearNamedModel
//
// A deployment builds the metadata cache before traffic arrives and
// clears it after a migration: Build replaces whatever is cached (even a
// stale value of another type) and Clear removes the entries, for one
// table or for all of them.
func TestSchemaCacheBuildAndClear(t *testing.T) {
	ctx := context.Background()
	for name, e := range describeDialects(t) {
		t.Run(name, func(t *testing.T) {
			engine := schemaCacheConnection(t, e)
			sc, err := NewCache(e.conn)
			if err != nil {
				t.Fatal(err)
			}
			tables, err := sc.Build(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(tables, "users") || !slices.Contains(tables, "tags") {
				t.Errorf("Build() = %v", tables)
			}
			if v, ok := cached(t, engine, "test_users"); !ok || v.(*TableSchema).Name() != "users" {
				t.Errorf("after Build(): test_users = %v, %v", v, ok)
			}

			if err := engine.Set(ctx, "test_tags", "dummy data", 0); err != nil {
				t.Fatal(err)
			}
			if tables, err := sc.Build(ctx, "tags"); err != nil || !slices.Equal(tables, []string{"tags"}) {
				t.Errorf("Build(tags) = %v, %v", tables, err)
			}
			if v, _ := cached(t, engine, "test_tags"); v == "dummy data" {
				t.Error("Build(tags) left the dummy data")
			} else if ts, ok := v.(*TableSchema); !ok || ts.Name() != "tags" {
				t.Errorf("after Build(tags): test_tags = %v", v)
			}

			if tables, err := sc.Clear(ctx, "tags"); err != nil || !slices.Equal(tables, []string{"tags"}) {
				t.Errorf("Clear(tags) = %v, %v", tables, err)
			}
			if _, ok := cached(t, engine, "test_tags"); ok {
				t.Error("Clear(tags) left test_tags")
			}
			if _, ok := cached(t, engine, "test_users"); !ok {
				t.Error("Clear(tags) removed test_users")
			}

			if err := engine.Set(ctx, "test_tags", "dummy data", time.Hour); err != nil {
				t.Fatal(err)
			}
			if _, err := sc.Clear(ctx, ""); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"test_users", "test_tags"} {
				if _, ok := cached(t, engine, key); ok {
					t.Errorf("Clear() left %s", key)
				}
			}
		})
	}
}

// Ports: Database/SchemaCacheTest::testBuildEnablesMetadataCache, Database/SchemaCacheTest::testClearEnablesMetadataCache
//
// The cache commands run against a connection that may not have its
// metadata cache turned on; building or clearing turns it on with the
// default configuration, so the application reads what was built.
func TestSchemaCacheEnablesMetadataCache(t *testing.T) {
	ctx := context.Background()
	useCacheConfig(t, database.DefaultMetadataCache)
	for _, op := range []string{"build", "clear"} {
		_, conn := sqliteDialect(t)
		run(t, conn, []string{"CREATE TABLE users (id INTEGER PRIMARY KEY)"})
		sc, err := NewCache(conn)
		if err != nil {
			t.Fatal(err)
		}
		if op == "build" {
			_, err = sc.Build(ctx, "")
		} else {
			_, err = sc.Clear(ctx, "")
		}
		if err != nil {
			t.Fatal(err)
		}
		if conn.MetadataCache() != database.DefaultMetadataCache {
			t.Errorf("%s: MetadataCache = %q, want %q", op, conn.MetadataCache(), database.DefaultMetadataCache)
		}
		if c, err := CollectionFor(conn); err != nil {
			t.Fatal(err)
		} else if _, ok := c.(*CachedCollection); !ok {
			t.Errorf("%s: CollectionFor = %T, want *CachedCollection", op, c)
		}
	}
}
