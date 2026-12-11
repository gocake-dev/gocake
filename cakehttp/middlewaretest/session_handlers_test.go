package middlewaretest

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp"
)

// Ports: Http/Session/CacheSessionTest::testOpen, Http/Session/CacheSessionTest::testWrite, Http/Session/CacheSessionTest::testRead, Http/Session/CacheSessionTest::testDestroy, Http/Session/CacheSessionTest::testMissingConfig
func TestCacheSessionHandler(t *testing.T) {
	ctx := context.Background()
	const cfgName = "http_session_test"
	if err := cache.SetConfig(cfgName, map[string]any{"engine": "Array"}); err != nil {
		t.Fatalf("cache.SetConfig: %v", err)
	}
	t.Cleanup(func() {
		_ = cache.Clear(ctx, cfgName)
		cache.Drop(cfgName)
	})

	if _, err := cakehttp.NewCacheSessionHandler(cakehttp.CacheSessionConfig{}); !errors.Is(err, cakehttp.ErrMissingCacheConfig) {
		t.Fatalf("expected ErrMissingCacheConfig, got %v", err)
	}

	h, err := cakehttp.NewCacheSessionHandler(cakehttp.CacheSessionConfig{Config: cfgName})
	if err != nil {
		t.Fatalf("NewCacheSessionHandler: %v", err)
	}
	if !h.Open("", "") {
		t.Fatal("Open() should return true")
	}

	if err := h.Write(ctx, "abc", []byte("Some value"), cakehttp.SessionWrite{}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	if v, ok, err := cache.Read(ctx, "abc", cfgName); err != nil || !ok || v != "Some value" {
		t.Fatalf("cache.Read = %v, %v, %v", v, ok, err)
	}

	if err := h.Write(ctx, "test_one", []byte("Some other value"), cakehttp.SessionWrite{}); err != nil {
		t.Fatalf("Write test_one: %v", err)
	}
	got, found, err := h.Read(ctx, "test_one")
	if err != nil || !found || string(got) != "Some other value" {
		t.Fatalf("Read = %q, %v, %v", got, found, err)
	}

	if err := h.Destroy(ctx, "test_one"); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if v, ok, _ := cache.Read(ctx, "test_one", cfgName); ok || v != nil {
		t.Fatalf("expected destroyed key gone, got %v %v", v, ok)
	}
}

type sessionRow struct {
	data    []byte
	expires int64
}

type fakeSessionTable struct {
	mu    sync.Mutex
	alias string
	table string
	pk    string
	rows  map[string]sessionRow
}

func newFakeSessionTable() *fakeSessionTable {
	return &fakeSessionTable{
		alias: "Sessions",
		table: "sessions",
		pk:    "id",
		rows:  map[string]sessionRow{},
	}
}

func (f *fakeSessionTable) Alias() string      { return f.alias }
func (f *fakeSessionTable) Table() string      { return f.table }
func (f *fakeSessionTable) PrimaryKey() string { return f.pk }

func (f *fakeSessionTable) FindSession(_ context.Context, id string) ([]byte, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	r, ok := f.rows[id]
	if !ok {
		return nil, false, nil
	}
	return append([]byte(nil), r.data...), true, nil
}

func (f *fakeSessionTable) SaveSession(_ context.Context, id string, data []byte, expires int64, loaded bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if loaded {
		if _, ok := f.rows[id]; !ok {
			return nil
		}
	}
	f.rows[id] = sessionRow{data: append([]byte(nil), data...), expires: expires}
	return nil
}

func (f *fakeSessionTable) DeleteSession(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.rows, id)
	return nil
}

func (f *fakeSessionTable) DeleteExpired(_ context.Context, beforeUnix int64) (int, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k, r := range f.rows {
		if r.expires < beforeUnix {
			delete(f.rows, k)
			n++
		}
	}
	return n, nil
}

// Ports: Http/Session/DatabaseSessionTest::testConstructionSettings, Http/Session/DatabaseSessionTest::testOpen, Http/Session/DatabaseSessionTest::testWrite, Http/Session/DatabaseSessionTest::testWriteEmptySessionId
func TestDatabaseSessionHandlerConstructionAndWrite(t *testing.T) {
	ctx := context.Background()
	tbl := newFakeSessionTable()
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	h, err := cakehttp.NewDatabaseSessionHandler(cakehttp.DatabaseSessionConfig{
		TableBackend: tbl,
		Now:          func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewDatabaseSessionHandler: %v", err)
	}
	if h.Table() != "sessions" || h.TableBackend().Alias() != "Sessions" {
		t.Fatalf("unexpected defaults: table=%q alias=%q", h.Table(), h.TableBackend().Alias())
	}
	if !h.Open("", "") {
		t.Fatal("Open() should return true")
	}

	if err := h.Write(ctx, "foo", []byte("Some value"), cakehttp.SessionWrite{}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	wantExp := now.Unix() + int64(cakehttp.DefaultSessionTimeout/time.Second)
	if gotExp := tbl.rows["foo"].expires; gotExp != wantExp {
		t.Fatalf("expires = %d, want %d", gotExp, wantExp)
	}

	if err := h.Write(ctx, "", []byte("This is a Test"), cakehttp.SessionWrite{}); !errors.Is(err, cakehttp.ErrEmptySessionID) {
		t.Fatalf("expected ErrEmptySessionID, got %v", err)
	}
}

// Ports: Http/Session/DatabaseSessionTest::testRead, Http/Session/DatabaseSessionTest::testDestroy, Http/Session/DatabaseSessionTest::testGc, Http/Session/DatabaseSessionTest::testSerializeEntity
func TestDatabaseSessionHandlerReadDestroyGCAndSerialize(t *testing.T) {
	ctx := context.Background()
	tbl := newFakeSessionTable()
	clock := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)

	h, err := cakehttp.NewDatabaseSessionHandler(cakehttp.DatabaseSessionConfig{
		TableBackend: tbl,
		Now:          func() time.Time { return clock },
	})
	if err != nil {
		t.Fatalf("NewDatabaseSessionHandler: %v", err)
	}

	// testRead
	if err := h.Write(ctx, "foo", []byte("Some value"), cakehttp.SessionWrite{}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	data, found, err := h.Read(ctx, "foo")
	if err != nil || !found || string(data) != "Some value" {
		t.Fatalf("Read(foo) = %q, %v, %v", data, found, err)
	}
	data, found, err = h.Read(ctx, "made up value")
	if err != nil || found || len(data) != 0 {
		t.Fatalf("Read(missing) = %q, %v, %v", data, found, err)
	}

	// testDestroy
	if err := h.Destroy(ctx, "foo"); err != nil {
		t.Fatalf("Destroy: %v", err)
	}
	if _, found, _ := h.Read(ctx, "foo"); found {
		t.Fatal("destroyed session still present")
	}
	if err := h.Destroy(ctx, "foo"); err != nil {
		t.Fatalf("second Destroy should succeed: %v", err)
	}

	// testGc
	h.SetTimeout(0)
	if err := h.Write(ctx, "gc_key", []byte("Some value"), cakehttp.SessionWrite{}); err != nil {
		t.Fatalf("Write gc_key: %v", err)
	}
	clock = clock.Add(2 * time.Second)
	if _, err := h.GC(ctx, 0); err != nil {
		t.Fatalf("GC: %v", err)
	}
	if _, found, _ := h.Read(ctx, "gc_key"); found {
		t.Fatal("expired session survived GC")
	}

	// testSerializeEntity
	h.SetTimeout(cakehttp.DefaultSessionTimeout)
	payload, _ := json.Marshal(map[string]any{"value": "something"})
	if err := h.Write(ctx, "key", payload, cakehttp.SessionWrite{}); err != nil {
		t.Fatalf("Write entity: %v", err)
	}
	got, found, err := h.Read(ctx, "key")
	if err != nil || !found || string(got) != string(payload) {
		t.Fatalf("Read entity = %q, %v, %v", got, found, err)
	}
}
