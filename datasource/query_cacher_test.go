package datasource_test

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/datasource"
)

// queryCache configures the cache "queryCache" on an ArrayEngine, as
// QueryCacherTest's setUp, and drops it after the test.
func queryCache(t *testing.T) cache.Engine {
	t.Helper()
	engine := cache.NewArrayEngine(0)
	if err := cache.SetConfig("queryCache", engine); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cache.Drop("queryCache") })
	if err := engine.Set(context.Background(), "my_key", "A winner", 0); err != nil {
		t.Fatal(err)
	}
	return engine
}

type stubQuery struct{}

// Ports: Datasource/QueryCacherTest::testFetchFunctionKey
// A key function sees the query it builds the key for, so a key can
// depend on the query's conditions.
func TestQueryCacherFetchFunctionKey(t *testing.T) {
	queryCache(t)
	query := &stubQuery{}
	var seen any
	c := &datasource.QueryCacher{KeyFunc: func(q any) string {
		seen = q
		return "my_key"
	}, Config: "queryCache"}
	v, ok, err := c.Fetch(context.Background(), query)
	if err != nil || !ok || v != "A winner" {
		t.Fatalf("Fetch: %v %v %v", v, ok, err)
	}
	if seen != query {
		t.Fatalf("the key function got %v, want the query", seen)
	}
}

// Ports: Datasource/QueryCacherTest::testFetchFunctionKeyNoString
// A key function that gives no usable key is an error, not a read of a
// key nobody chose. PHP checks for a non-string result; a Go key
// function returns a string, so the unusable key is the empty one.
func TestQueryCacherFetchFunctionKeyNoString(t *testing.T) {
	queryCache(t)
	c := &datasource.QueryCacher{KeyFunc: func(any) string { return "" }, Config: "queryCache"}
	if _, _, err := c.Fetch(context.Background(), &stubQuery{}); !errors.Is(err, datasource.ErrCacheKey) {
		t.Fatalf("Fetch: %v, want ErrCacheKey", err)
	}
	if err := c.Store(context.Background(), &stubQuery{}, []string{"row"}); !errors.Is(err, datasource.ErrCacheKey) {
		t.Fatalf("Store: %v, want ErrCacheKey", err)
	}
	if _, _, err := (&datasource.QueryCacher{Config: "queryCache"}).Fetch(context.Background(), nil); !errors.Is(err, datasource.ErrCacheKey) {
		t.Fatalf("Fetch without a key: %v, want ErrCacheKey", err)
	}
}

// Ports: Datasource/QueryCacherTest::testFetchCacheHitStringEngine
// A cache named by its configuration is looked up when the query runs,
// so queries can be cached in an application's configured cache.
func TestQueryCacherFetchCacheHitStringEngine(t *testing.T) {
	queryCache(t)
	c := &datasource.QueryCacher{Key: "my_key", Config: "queryCache"}
	if v, ok, err := c.Fetch(context.Background(), &stubQuery{}); err != nil || !ok || v != "A winner" {
		t.Fatalf("Fetch: %v %v %v", v, ok, err)
	}
	unknown := &datasource.QueryCacher{Key: "my_key", Config: "nope"}
	if _, _, err := unknown.Fetch(context.Background(), &stubQuery{}); !errors.Is(err, cache.ErrMissingConfig) {
		t.Fatalf("Fetch from an unknown cache: %v, want ErrMissingConfig", err)
	}
}

// Ports: Datasource/QueryCacherTest::testFetchCacheHit
// A cache engine given directly is used as is, and what Store writes is
// what Fetch reads back.
func TestQueryCacherFetchCacheHit(t *testing.T) {
	engine := queryCache(t)
	c := &datasource.QueryCacher{Key: "my_key", Engine: engine}
	if v, ok, err := c.Fetch(context.Background(), &stubQuery{}); err != nil || !ok || v != "A winner" {
		t.Fatalf("Fetch: %v %v %v", v, ok, err)
	}
	rows := []string{"first", "second"}
	stored := &datasource.QueryCacher{Key: "rows", Engine: engine}
	if err := stored.Store(context.Background(), &stubQuery{}, rows); err != nil {
		t.Fatal(err)
	}
	v, ok, err := stored.Fetch(context.Background(), &stubQuery{})
	if got, isRows := v.([]string); err != nil || !ok || !isRows || len(got) != 2 || got[1] != "second" {
		t.Fatalf("Fetch after Store: %v %v %v", v, ok, err)
	}
}

// Ports: Datasource/QueryCacherTest::testFetchCacheMiss
// A cached false is a miss, as in CakePHP: the query runs again rather
// than handing a caller false for its results.
func TestQueryCacherFetchCacheMiss(t *testing.T) {
	engine := queryCache(t)
	if err := engine.Set(context.Background(), "my_key", false, 0); err != nil {
		t.Fatal(err)
	}
	c := &datasource.QueryCacher{Key: "my_key", Engine: engine}
	if v, ok, err := c.Fetch(context.Background(), &stubQuery{}); err != nil || ok || v != nil {
		t.Fatalf("Fetch: %v %v %v, want a miss", v, ok, err)
	}
	absent := &datasource.QueryCacher{Key: "absent", Engine: engine}
	if v, ok, err := absent.Fetch(context.Background(), &stubQuery{}); err != nil || ok || v != nil {
		t.Fatalf("Fetch of an absent key: %v %v %v, want a miss", v, ok, err)
	}
}
