package cache_test

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
)

// The memory cache holds at most its size: a client sending ever new
// identifiers evicts the oldest entry used only once, not memory without
// end; expired entries are not returned.
func TestArrayEngineIsBounded(t *testing.T) {
	ctx := context.Background()
	now := time.Unix(1800000000, 0)
	current := now
	c := cache.NewArrayEngine(3)
	c.SetClock(func() time.Time { return current })
	for i := range 3 {
		if err := c.Set(ctx, fmt.Sprint("k", i), i, time.Duration(10+i)*time.Second); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Set(ctx, "new", 9, time.Minute); err != nil {
		t.Fatal(err)
	}
	if c.Len() != 3 {
		t.Fatalf("len %d, want 3", c.Len())
	}
	if _, ok, _ := c.Get(ctx, "k0"); ok {
		t.Fatal("the entry closest to expiring should have been evicted")
	}
	if v, ok, _ := c.Get(ctx, "k1"); !ok || v != 1 {
		t.Fatalf("k1: %v %v", v, ok)
	}
	current = now.Add(11 * time.Second)
	if _, ok, _ := c.Get(ctx, "k1"); ok {
		t.Fatal("an expired entry should not be returned")
	}
	if v, ok, _ := c.Get(ctx, "new"); !ok || v != 9 {
		t.Fatalf("new: %v %v", v, ok)
	}
}

// Making room in a full cache looks at a few entries, however many it
// holds: a client rotating identifiers must not make every request scan
// the whole cache under its lock.
func TestArrayEngineMakesRoomInConstantTime(t *testing.T) {
	ctx := context.Background()
	for _, size := range []int{10, 100_000} {
		c := cache.NewArrayEngine(size)
		for i := range size {
			if err := c.Set(ctx, fmt.Sprint("k", i), i, time.Hour); err != nil {
				t.Fatal(err)
			}
		}
		const sets = 1000
		for i := range sets {
			if err := c.Set(ctx, fmt.Sprint("new", i), i, time.Hour); err != nil {
				t.Fatal(err)
			}
		}
		if c.Len() != size {
			t.Fatalf("size %d: len %d", size, c.Len())
		}
		if per := c.Examined() / sets; per > 2 {
			t.Fatalf("size %d: %d entries examined per Set, want at most 2", size, per)
		}
	}
}

// ArrayEngine supports basic read/write/delete, TTL expiry, atomic
// increment/decrement, and clearing all entries.
// Ports: Cache/Engine/ArrayEngineTest::testReadAndWriteCache, Cache/Engine/ArrayEngineTest::testExpiry, Cache/Engine/ArrayEngineTest::testDeleteCache, Cache/Engine/ArrayEngineTest::testDecrement, Cache/Engine/ArrayEngineTest::testIncrement, Cache/Engine/ArrayEngineTest::testClear
func TestArrayEngineBasicOperations(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	if err := cache.SetConfig("array_ops", map[string]any{
		"className": "Array",
		"prefix":    "cake_",
		"duration":  1,
	}); err != nil {
		t.Fatal(err)
	}
	pool, err := cache.Pool("array_ops")
	if err != nil {
		t.Fatal(err)
	}
	ae := pool.(*cache.ArrayEngine)
	now := time.Unix(1800000000, 0)
	current := now
	ae.SetClock(func() time.Time { return current })

	if _, ok, err := cache.Read(ctx, "test", "array_ops"); err != nil || ok {
		t.Fatalf("initial read: ok=%v err=%v", ok, err)
	}
	data := "this is a test of the emergency broadcasting system"
	if err := cache.Write(ctx, "test", data, "array_ops"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := cache.Read(ctx, "test", "array_ops"); err != nil || !ok || v != data {
		t.Fatalf("read after write: %v %v %v", v, ok, err)
	}

	// Expiry after configured 1s duration.
	current = now.Add(2 * time.Second)
	if _, ok, err := cache.Read(ctx, "test", "array_ops"); err != nil || ok {
		t.Fatalf("expected expired miss: ok=%v err=%v", ok, err)
	}

	// Delete.
	if err := cache.Write(ctx, "delete_test", data, "array_ops"); err != nil {
		t.Fatal(err)
	}
	if deleted, err := cache.Delete(ctx, "delete_test", "array_ops"); err != nil || !deleted {
		t.Fatalf("delete: %v %v", deleted, err)
	}
	if _, ok, _ := cache.Read(ctx, "delete_test", "array_ops"); ok {
		t.Fatal("deleted key should miss")
	}

	// Decrement.
	if err := cache.Write(ctx, "test_dec", 5, "array_ops"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Decrement(ctx, "test_dec", 1, "array_ops"); err != nil || n != 4 {
		t.Fatalf("decrement 1: %d %v", n, err)
	}
	if n, err := cache.Decrement(ctx, "test_dec", 2, "array_ops"); err != nil || n != 2 {
		t.Fatalf("decrement 2: %d %v", n, err)
	}
	if v, ok, _ := cache.Read(ctx, "test_dec", "array_ops"); !ok || v != int64(2) {
		t.Fatalf("read after decrement: %#v %v", v, ok)
	}

	// Increment.
	if err := cache.Write(ctx, "test_inc", 5, "array_ops"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Increment(ctx, "test_inc", 1, "array_ops"); err != nil || n != 6 {
		t.Fatalf("increment 1: %d %v", n, err)
	}
	if n, err := cache.Increment(ctx, "test_inc", 2, "array_ops"); err != nil || n != 8 {
		t.Fatalf("increment 2: %d %v", n, err)
	}
	if v, ok, _ := cache.Read(ctx, "test_inc", "array_ops"); !ok || v != int64(8) {
		t.Fatalf("read after increment: %#v %v", v, ok)
	}

	// Clear wipes all entries.
	if err := cache.Clear(ctx, "array_ops"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "test_inc", "array_ops"); ok {
		t.Fatal("expected empty cache after Clear")
	}
}

// ArrayEngine supports group tagging, group deletion, group invalidation,
// atomic Add, and writing from an iterator sequence.
// Ports: Cache/Engine/ArrayEngineTest::testGroupsReadWrite, Cache/Engine/ArrayEngineTest::testGroupDelete, Cache/Engine/ArrayEngineTest::testGroupClear, Cache/Engine/ArrayEngineTest::testAdd, Cache/Engine/ArrayEngineTest::testWriteManyTraversable
func TestArrayEngineGroupsAddAndSeq(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	if err := cache.SetConfig("array_groups", map[string]any{
		"engine":   "array",
		"duration": 30,
		"groups":   []string{"group_a", "group_b"},
		"prefix":   "test_",
	}); err != nil {
		t.Fatal(err)
	}

	// Groups read/write/clearGroup.
	if err := cache.Write(ctx, "test_groups", "value", "array_groups"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "test_groups", "array_groups"); !ok || v != "value" {
		t.Fatalf("got %v %v", v, ok)
	}
	if err := cache.ClearGroup(ctx, "group_a", "array_groups"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "test_groups", "array_groups"); ok {
		t.Fatal("clearing group_a should invalidate key")
	}
	if err := cache.Write(ctx, "test_groups", "value2", "array_groups"); err != nil {
		t.Fatal(err)
	}
	if err := cache.ClearGroup(ctx, "group_b", "array_groups"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "test_groups", "array_groups"); ok {
		t.Fatal("clearing group_b should invalidate key")
	}

	// Group delete.
	if err := cache.Write(ctx, "del_g", "v", "array_groups"); err != nil {
		t.Fatal(err)
	}
	if deleted, err := cache.Delete(ctx, "del_g", "array_groups"); err != nil || !deleted {
		t.Fatalf("Delete: %v %v", deleted, err)
	}
	if _, ok, _ := cache.Read(ctx, "del_g", "array_groups"); ok {
		t.Fatal("deleted grouped key should miss")
	}

	// Add succeeds only when absent.
	if added, err := cache.Add(ctx, "add_k", "data1", "array_groups"); err != nil || !added {
		t.Fatalf("first Add: %v %v", added, err)
	}
	if added, err := cache.Add(ctx, "add_k", "data2", "array_groups"); err != nil || added {
		t.Fatalf("second Add: %v %v", added, err)
	}
	if v, ok, _ := cache.Read(ctx, "add_k", "array_groups"); !ok || v != "data1" {
		t.Fatalf("got %v %v, want data1", v, ok)
	}

	// WriteManySeq accepts an iterator sequence (Go's counterpart to Traversable).
	seq := iter.Seq2[string, any](func(yield func(string, any) bool) {
		if !yield("a", 1) {
			return
		}
		yield("b", "foo")
	})
	if err := cache.WriteManySeq(ctx, seq, "array_groups"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "a", "array_groups"); !ok || v != 1 {
		t.Fatalf("a = %v %v", v, ok)
	}
	if v, ok, _ := cache.Read(ctx, "b", "array_groups"); !ok || v != "foo" {
		t.Fatalf("b = %v %v", v, ok)
	}
}

// ParseDuration normalizes nil, integer seconds, ISO 8601 intervals, and
// relative strings into time.Duration values.
// Ports: Cache/Engine/CacheEngineTest::testDuration
func TestParseDuration(t *testing.T) {
	def := 10 * time.Second
	cases := []struct {
		in   any
		want time.Duration
	}{
		{nil, 10 * time.Second},
		{2, 2 * time.Second},
		{"PT1S", 1 * time.Second},
		{"P1D", 86400 * time.Second},
		{"+1 second", 1 * time.Second},
		{"+29 days", 29 * 24 * time.Hour},
	}
	for _, tc := range cases {
		got, err := cache.ParseDuration(tc.in, def)
		if err != nil {
			t.Fatalf("ParseDuration(%v): %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("ParseDuration(%v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}

// NullEngine treats Add as succeeding and ReadMany / GetMultiple as misses
// returning nil or the caller's custom default sentinel.
// Ports: Cache/Engine/NullEngineTest::testAdd, Cache/Engine/NullEngineTest::testReadMany
func TestNullEngineAddAndReadMany(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	if err := cache.SetConfig("null_test", map[string]any{
		"className": "Null",
	}); err != nil {
		t.Fatal(err)
	}

	if added, err := cache.Add(ctx, "test_key", "test_value", "null_test"); err != nil || !added {
		t.Fatalf("NullEngine Add: %v %v", added, err)
	}

	keys := []string{"key1", "key2", "key3"}
	res, err := cache.ReadMany(ctx, keys, "null_test")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if v, ok := res[k]; !ok || v != nil {
			t.Fatalf("ReadMany[%s] = (%v, %v), want (nil, true)", k, v, ok)
		}
	}

	sentinel := errors.New("cache key not found")
	pool, err := cache.Pool("null_test")
	if err != nil {
		t.Fatal(err)
	}
	res2, err := pool.(cache.FullEngine).GetMultiple(ctx, keys, sentinel)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		gotErr, ok := res2[k].(error)
		if !ok || !errors.Is(gotErr, sentinel) {
			t.Fatalf("GetMultiple[%s] = %v, want sentinel", k, res2[k])
		}
	}
}
