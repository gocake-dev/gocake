package cache_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
)

var memcachedPrefixSeq atomic.Int64

func memcachedTestServer() string {
	if s := os.Getenv("GOCAKE_TEST_MEMCACHED"); s != "" {
		return s
	}
	return "127.0.0.1:11222"
}

func uniqueMemcachedPrefix() string {
	return fmt.Sprintf("gcmc%d_%d_", os.Getpid(), memcachedPrefixSeq.Add(1))
}

func setupMemcachedPool(t *testing.T, name string, extra map[string]any) (*cache.MemcachedEngine, string) {
	t.Helper()
	srv := memcachedTestServer()
	prefix := uniqueMemcachedPrefix()
	cfg := map[string]any{
		"className": "Memcached",
		"servers":   []string{srv},
		"prefix":    prefix,
		"duration":  3600,
	}
	for k, v := range extra {
		cfg[k] = v
	}
	if p, ok := cfg["prefix"].(string); ok {
		prefix = p
	}
	cache.Drop(name)
	if err := cache.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	pool, err := cache.Pool(name)
	if err != nil {
		t.Fatalf("Memcached Pool(%s) failed: %v", name, err)
	}
	me := pool.(*cache.MemcachedEngine)
	if err := me.Ping(context.Background()); err != nil {
		t.Fatalf("Memcached server at %s unreachable: %v", srv, err)
	}
	t.Cleanup(func() {
		_ = me.Clear(context.Background())
		cache.Drop(name)
	})
	return me, prefix
}

// MemcachedEngine exposes normalized defaults, compression/serializer/client
// options, rejects invalid serializers and SASL credentials, detects persistent
// server conflicts, and supports multiple servers and IPv6 addresses.
// Ports: Cache/Engine/MemcachedEngineTest::testConfig, Cache/Engine/MemcachedEngineTest::testCompressionSetting, Cache/Engine/MemcachedEngineTest::testOptionsSetting, Cache/Engine/MemcachedEngineTest::testInvalidSerializerSetting, Cache/Engine/MemcachedEngineTest::testJsonSerializerSetting, Cache/Engine/MemcachedEngineTest::testSaslAuthException
func TestMemcachedEngineConfigAndOptions(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	srv := memcachedTestServer()

	me, prefix := setupMemcachedPool(t, "mc_cfg", nil)
	cfg := me.Config()
	if cfg["prefix"] != prefix || cfg["duration"] != 3600 || cfg["compress"] != false ||
		cfg["persistent"] != false || cfg["serialize"] != "gob" ||
		!slices.Equal(cfg["servers"].([]string), []string{srv}) {
		t.Fatalf("unexpected Memcached config: %#v", cfg)
	}

	// Compression option toggles zlib compression.
	uncomp, err := cache.NewMemcachedEngine(cache.MemcachedOptions{Servers: []string{srv}, Compress: false})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := uncomp.Option("compression"); !ok || v != false {
		t.Fatalf("compression=false option: %v %v", v, ok)
	}
	comp, err := cache.NewMemcachedEngine(cache.MemcachedOptions{Servers: []string{srv}, Compress: true, Prefix: uniqueMemcachedPrefix()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = comp.Clear(ctx) })
	if v, ok := comp.Option("compression"); !ok || v != true {
		t.Fatalf("compression=true option: %v %v", v, ok)
	}
	if err := comp.Set(ctx, "comp_str", "compressed payload value repeated repeated repeated", 0); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := comp.Get(ctx, "comp_str"); err != nil || !ok || v != "compressed payload value repeated repeated repeated" {
		t.Fatalf("compressed round-trip: %v %v %v", v, ok, err)
	}

	// Custom client options (timeout, max_idle_conns).
	optEng, err := cache.NewMemcachedEngine(cache.MemcachedOptions{
		Servers: []string{srv},
		Options: map[string]any{"max_idle_conns": 8, "timeout": 3 * time.Second},
	})
	if err != nil {
		t.Fatal(err)
	}
	if v, ok := optEng.Option("max_idle_conns"); !ok || v != 8 {
		t.Fatalf("max_idle_conns option = %v, %v", v, ok)
	}

	// Invalid serializer rejected with ErrInvalidArgument.
	if _, err := cache.NewMemcachedEngine(cache.MemcachedOptions{
		Servers: []string{srv}, Serialize: "invalid_serializer",
	}); !errors.Is(err, cache.ErrInvalidArgument) {
		t.Fatalf("invalid serializer: got %v, want ErrInvalidArgument", err)
	}

	// JSON serializer works end-to-end.
	jsonEng, err := cache.NewMemcachedEngine(cache.MemcachedOptions{
		Servers: []string{srv}, Serialize: "json", Prefix: uniqueMemcachedPrefix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = jsonEng.Clear(ctx) })
	if v, ok := jsonEng.Option("serializer"); !ok || v != "json" {
		t.Fatalf("serializer option = %v %v", v, ok)
	}
	if err := jsonEng.Set(ctx, "json_k", map[string]any{"a": int64(1), "b": "two"}, 0); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := jsonEng.Get(ctx, "json_k"); err != nil || !ok || v.(map[string]any)["b"] != "two" {
		t.Fatalf("json round-trip: %#v %v %v", v, ok, err)
	}

	// SASL credentials rejected because gomemcache does not support SASL.
	if _, err := cache.NewMemcachedEngine(cache.MemcachedOptions{
		Servers: []string{srv}, Username: "test", Password: "password",
	}); !errors.Is(err, cache.ErrInvalidArgument) {
		t.Fatalf("SASL credentials: got %v, want ErrInvalidArgument", err)
	}
}

// MemcachedEngine parses host:port, non-Latin domains, IPv6 brackets, and Unix
// socket server strings, accepts server pools, and rejects conflicting server
// lists sharing the same persistent ID.
// Ports: Cache/Engine/MemcachedEngineTest::testConfigDifferentPorts, Cache/Engine/MemcachedEngineTest::testMultipleServers, Cache/Engine/MemcachedEngineTest::testConnectIpv6, Cache/Engine/MemcachedEngineTest::testParseServerStringWithU, Cache/Engine/MemcachedEngineTest::testParseServerStringNonLatin, Cache/Engine/MemcachedEngineTest::testParseServerStringUnix
func TestMemcachedEngineServerParsingAndPools(t *testing.T) {
	cleanCache(t)
	cache.ResetPersistentMemcachedRegistry()
	t.Cleanup(cache.ResetPersistentMemcachedRegistry)

	// Persistent ID conflict check across different ports.
	if _, err := cache.NewMemcachedEngine(cache.MemcachedOptions{
		Servers:    []string{"127.0.0.1:11211"},
		Persistent: "123",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.NewMemcachedEngine(cache.MemcachedOptions{
		Servers:    []string{"127.0.0.1:11212"},
		Persistent: "123",
	}); !errors.Is(err, cache.ErrInvalidArgument) {
		t.Fatalf("conflicting persistent servers: got %v, want ErrInvalidArgument", err)
	}

	// Multiple servers list preserved in Config.
	servers := []string{memcachedTestServer(), "127.0.0.1:11223"}
	multi, err := cache.NewMemcachedEngine(cache.MemcachedOptions{Servers: servers})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(multi.Config()["servers"].([]string), servers) {
		t.Fatalf("multiple servers config = %v, want %v", multi.Config()["servers"], servers)
	}

	// IPv6 address configuration initializes cleanly.
	ipv6, err := cache.NewMemcachedEngine(cache.MemcachedOptions{
		Servers:  []string{"[::1]:11222"},
		Duration: 200 * time.Second,
	})
	if err != nil {
		t.Fatalf("IPv6 init failed: %v", err)
	}
	h6, p6 := ipv6.ParseServerString("[::1]:11222")
	if h6 != "[::1]" || p6 != 11222 {
		t.Fatalf("IPv6 ParseServerString = (%q, %d)", h6, p6)
	}

	// Domain starting with 'u' (not confused with unix://).
	if h, p := multi.ParseServerString("udomain.net:13211"); h != "udomain.net" || p != 13211 {
		t.Fatalf("udomain ParseServerString = (%q, %d)", h, p)
	}

	// Non-Latin domains.
	if h, p := multi.ParseServerString("schülervz.net:13211"); h != "schülervz.net" || p != 13211 {
		t.Fatalf("non-Latin 1 = (%q, %d)", h, p)
	}
	if h, p := multi.ParseServerString("sülül:1111"); h != "sülül" || p != 1111 {
		t.Fatalf("non-Latin 2 = (%q, %d)", h, p)
	}

	// Unix socket path parses with port 0.
	if h, p := multi.ParseServerString("unix:///path/to/memcachedd.sock"); h != "/path/to/memcachedd.sock" || p != 0 {
		t.Fatalf("unix socket = (%q, %d)", h, p)
	}
}

// MemcachedEngine supports single and batch read/write/delete, distinguishes
// cached nil from misses with custom defaults, and handles zero duration.
// Ports: Cache/Engine/MemcachedEngineTest::testReadAndWriteCache, Cache/Engine/MemcachedEngineTest::testGetDefaultValue, Cache/Engine/MemcachedEngineTest::testReadMany, Cache/Engine/MemcachedEngineTest::testReadManyTreatNullAsValidCacheValue, Cache/Engine/MemcachedEngineTest::testWriteMany, Cache/Engine/MemcachedEngineTest::testDeleteCache
func TestMemcachedEngineReadWriteManyAndDelete(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	me, _ := setupMemcachedPool(t, "mc_rw", nil)

	// Basic read/write/delete.
	if _, ok, err := cache.Read(ctx, "test", "mc_rw"); err != nil || ok {
		t.Fatalf("initial read: ok=%v err=%v", ok, err)
	}
	data := "this is a test of the emergency broadcasting system"
	if err := cache.Write(ctx, "test", data, "mc_rw"); err != nil {
		t.Fatal(err)
	}
	if v, ok, err := cache.Read(ctx, "test", "mc_rw"); err != nil || !ok || v != data {
		t.Fatalf("read after write: %v %v %v", v, ok, err)
	}
	if deleted, err := cache.Delete(ctx, "test", "mc_rw"); err != nil || !deleted {
		t.Fatalf("delete: %v %v", deleted, err)
	}

	// GetDefault distinguishes misses from cached 0.
	if v, err := me.GetDefault(ctx, "nope", false); err != nil || v != false {
		t.Fatalf("GetDefault false: %v %v", v, err)
	}
	if v, err := me.GetDefault(ctx, "nope", true); err != nil || v != true {
		t.Fatalf("GetDefault true: %v %v", v, err)
	}
	if err := me.Set(ctx, "yep", 0, 0); err != nil {
		t.Fatal(err)
	}
	if v, err := me.GetDefault(ctx, "yep", false); err != nil || v != int64(0) {
		t.Fatalf("GetDefault existing 0: %#v %v", v, err)
	}

	// WriteMany / ReadMany / GetMultiple treating nil as a valid cached value.
	batch := map[string]any{
		"App.falseTest": false,
		"App.trueTest":  true,
		"App.nullTest":  nil,
		"App.zeroTest":  0,
		"App.zeroTest2": "0",
	}
	if err := cache.WriteMany(ctx, batch, "mc_rw"); err != nil {
		t.Fatal(err)
	}
	keys := []string{"App.falseTest", "App.trueTest", "App.nullTest", "App.zeroTest", "App.zeroTest2", "App.doesNotExist"}
	read, err := cache.ReadMany(ctx, keys, "mc_rw")
	if err != nil {
		t.Fatal(err)
	}
	if read["App.falseTest"] != false || read["App.trueTest"] != true || read["App.nullTest"] != nil ||
		read["App.zeroTest"] != int64(0) || read["App.zeroTest2"] != "0" || read["App.doesNotExist"] != nil {
		t.Fatalf("ReadMany mismatch: %#v", read)
	}

	sentinel := errors.New("cache key not found")
	withDefault, err := me.GetMultiple(ctx, keys, sentinel)
	if err != nil {
		t.Fatal(err)
	}
	if withDefault["App.nullTest"] != nil {
		t.Fatalf("cached nil should remain nil, got %#v", withDefault["App.nullTest"])
	}
	if gotErr, ok := withDefault["App.doesNotExist"].(error); !ok || !errors.Is(gotErr, sentinel) {
		t.Fatalf("missing key should get sentinel, got %#v", withDefault["App.doesNotExist"])
	}
}

// MemcachedEngine honors configured and per-call TTLs, isolates pools with
// different durations, supports DeleteMany, Clear (prefix-scoped), and
// zero-duration writes.
// Ports: Cache/Engine/MemcachedEngineTest::testExpiry, Cache/Engine/MemcachedEngineTest::testSetWithTtl, Cache/Engine/MemcachedEngineTest::testDeleteMany, Cache/Engine/MemcachedEngineTest::testConfigurationConflict, Cache/Engine/MemcachedEngineTest::testClear, Cache/Engine/MemcachedEngineTest::testZeroDuration
func TestMemcachedEngineExpiryDeleteManyClearAndZero(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	// DeleteMany removes listed keys and keeps unlisted ones.
	setupMemcachedPool(t, "mc_dm", nil)
	if err := cache.WriteMany(ctx, map[string]any{
		"k1": false, "k2": true, "k3": nil, "k4": 0, "k5": "0", "keep": "keepMe",
	}, "mc_dm"); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.DeleteMany(ctx, []string{"k1", "k2", "k3", "k4", "k5", "missing"}, "mc_dm"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "k1", "mc_dm"); ok {
		t.Fatal("k1 should be deleted")
	}
	if v, ok, _ := cache.Read(ctx, "keep", "mc_dm"); !ok || v != "keepMe" {
		t.Fatalf("keep should remain: %v %v", v, ok)
	}

	// Prefix-isolated Clear does not remove another pool's keys.
	setupMemcachedPool(t, "mc_clr1", nil)
	setupMemcachedPool(t, "mc_clr2", nil)
	if err := cache.Write(ctx, "some_value", "cache1", "mc_clr1"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "some_value", "cache2", "mc_clr2"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Clear(ctx, "mc_clr1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "some_value", "mc_clr1"); ok {
		t.Fatal("mc_clr1 should be cleared")
	}
	if v, ok, _ := cache.Read(ctx, "some_value", "mc_clr2"); !ok || v != "cache2" {
		t.Fatalf("mc_clr2 should survive mc_clr1 Clear: %v %v", v, ok)
	}

	// Zero duration writes without expiry.
	setupMemcachedPool(t, "mc_zero", map[string]any{"duration": 0})
	if err := cache.Write(ctx, "zero_k", "written!", "mc_zero"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "zero_k", "mc_zero"); !ok || v != "written!" {
		t.Fatalf("zero duration read: %v %v", v, ok)
	}

	// Set up expiry, per-call TTL, and different-duration configs concurrently so we only sleep once!
	setupMemcachedPool(t, "mc_exp1", map[string]any{"duration": "+1 second"})
	setupMemcachedPool(t, "mc_exp29", map[string]any{"duration": "+29 days"})
	meTTL, _ := setupMemcachedPool(t, "mc_ttl", map[string]any{"duration": 99})
	setupMemcachedPool(t, "mc_long_cfg", map[string]any{"duration": "+5 seconds"})
	setupMemcachedPool(t, "mc_short_cfg", map[string]any{"duration": "+1 second"})

	if err := cache.Write(ctx, "exp_short", "gone", "mc_exp1"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "exp_long", "stays", "mc_exp29"); err != nil {
		t.Fatal(err)
	}
	if err := meTTL.Set(ctx, "default_ttl", "stays", 0); err != nil {
		t.Fatal(err)
	}
	if err := meTTL.Set(ctx, "short_ttl", "gone", 1*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "long_v", "yay", "mc_long_cfg"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "short_v", "boo", "mc_short_cfg"); err != nil {
		t.Fatal(err)
	}

	time.Sleep(2100 * time.Millisecond)

	if _, ok, _ := cache.Read(ctx, "exp_short", "mc_exp1"); ok {
		t.Fatal("exp_short should have expired")
	}
	if v, ok, _ := cache.Read(ctx, "exp_long", "mc_exp29"); !ok || v != "stays" {
		t.Fatalf("exp_long should stay alive: %v %v", v, ok)
	}
	if _, ok, _ := meTTL.Get(ctx, "short_ttl"); ok {
		t.Fatal("short_ttl should have expired")
	}
	if v, ok, _ := meTTL.Get(ctx, "default_ttl"); !ok || v != "stays" {
		t.Fatalf("default_ttl should stay alive: %v %v", v, ok)
	}
	if _, ok, _ := cache.Read(ctx, "short_v", "mc_short_cfg"); ok {
		t.Fatal("short_v should have expired")
	}
	if v, ok, _ := cache.Read(ctx, "long_v", "mc_long_cfg"); !ok || v != "yay" {
		t.Fatalf("long_v should remain valid: %v %v", v, ok)
	}
}

// MemcachedEngine supports atomic Increment and Decrement on both uncompressed
// and compressed pools while preserving key expiration.
// Ports: Cache/Engine/MemcachedEngineTest::testDecrement, Cache/Engine/MemcachedEngineTest::testDecrementCompressedKeys, Cache/Engine/MemcachedEngineTest::testIncrement, Cache/Engine/MemcachedEngineTest::testIncrementCompressedKeys, Cache/Engine/MemcachedEngineTest::testIncrementDecrementExpiring
func TestMemcachedEngineIncrementDecrement(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	setupMemcachedPool(t, "mc_cnt", nil)
	setupMemcachedPool(t, "mc_cnt_comp", map[string]any{"compress": true, "duration": "+5 seconds"})
	setupMemcachedPool(t, "mc_cnt_exp", map[string]any{"duration": 1})

	// Standard increment and decrement.
	if err := cache.Write(ctx, "dec", 5, "mc_cnt"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Decrement(ctx, "dec", 1, "mc_cnt"); err != nil || n != 4 {
		t.Fatalf("dec 1: %d %v", n, err)
	}
	if n, err := cache.Decrement(ctx, "dec", 2, "mc_cnt"); err != nil || n != 2 {
		t.Fatalf("dec 2: %d %v", n, err)
	}
	if err := cache.Write(ctx, "inc", 5, "mc_cnt"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Increment(ctx, "inc", 1, "mc_cnt"); err != nil || n != 6 {
		t.Fatalf("inc 1: %d %v", n, err)
	}
	if n, err := cache.Increment(ctx, "inc", 2, "mc_cnt"); err != nil || n != 8 {
		t.Fatalf("inc 2: %d %v", n, err)
	}

	// Compressed pool still stores integers uncompressed so incr/decr succeed.
	if err := cache.Write(ctx, "cdec", 5, "mc_cnt_comp"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Decrement(ctx, "cdec", 1, "mc_cnt_comp"); err != nil || n != 4 {
		t.Fatalf("compressed dec: %d %v", n, err)
	}
	if err := cache.Write(ctx, "cinc", 5, "mc_cnt_comp"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Increment(ctx, "cinc", 1, "mc_cnt_comp"); err != nil || n != 6 {
		t.Fatalf("compressed inc: %d %v", n, err)
	}

	// Expiring counters retain TTL after increment/decrement.
	if err := cache.Write(ctx, "einc", 1, "mc_cnt_exp"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "edec", 1, "mc_cnt_exp"); err != nil {
		t.Fatal(err)
	}
	if n, err := cache.Increment(ctx, "einc", 1, "mc_cnt_exp"); err != nil || n != 2 {
		t.Fatalf("exp inc: %d %v", n, err)
	}
	if n, err := cache.Decrement(ctx, "edec", 1, "mc_cnt_exp"); err != nil || n != 0 {
		t.Fatalf("exp dec: %d %v", n, err)
	}
	time.Sleep(2100 * time.Millisecond)
	if _, ok, _ := cache.Read(ctx, "einc", "mc_cnt_exp"); ok {
		t.Fatal("einc should have expired")
	}
	if _, ok, _ := cache.Read(ctx, "edec", "mc_cnt_exp"); ok {
		t.Fatal("edec should have expired")
	}
}

// MemcachedEngine supports group invalidation via Memcached generation
// counters, deleting grouped keys, ClearGroup, and atomic Add.
// Ports: Cache/Engine/MemcachedEngineTest::testGroupReadWrite, Cache/Engine/MemcachedEngineTest::testGroupDelete, Cache/Engine/MemcachedEngineTest::testGroupClear, Cache/Engine/MemcachedEngineTest::testAdd
func TestMemcachedEngineGroupsAndAdd(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	grpPref := uniqueMemcachedPrefix()
	setupMemcachedPool(t, "mc_grp", map[string]any{
		"prefix": grpPref,
		"groups": []string{"group_a", "group_b"},
	})
	setupMemcachedPool(t, "mc_grp_helper", map[string]any{
		"prefix": grpPref,
	})

	// Group read/write invalidated by incrementing group counter via helper pool.
	if err := cache.Write(ctx, "tg", "value", "mc_grp"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "tg", "mc_grp"); !ok || v != "value" {
		t.Fatalf("group read: %v %v", v, ok)
	}
	if _, err := cache.Increment(ctx, "group_a", 1, "mc_grp_helper"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "tg", "mc_grp"); ok {
		t.Fatal("incrementing group_a should invalidate grouped key")
	}
	if err := cache.Write(ctx, "tg", "value2", "mc_grp"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "tg", "mc_grp"); !ok || v != "value2" {
		t.Fatalf("group read 2: %v %v", v, ok)
	}

	// Group delete.
	if deleted, err := cache.Delete(ctx, "tg", "mc_grp"); err != nil || !deleted {
		t.Fatalf("group delete: %v %v", deleted, err)
	}
	if _, ok, _ := cache.Read(ctx, "tg", "mc_grp"); ok {
		t.Fatal("deleted grouped key should miss")
	}

	// ClearGroup invalidates each group independently.
	if err := cache.Write(ctx, "tg2", "v1", "mc_grp"); err != nil {
		t.Fatal(err)
	}
	if err := cache.ClearGroup(ctx, "group_a", "mc_grp"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "tg2", "mc_grp"); ok {
		t.Fatal("ClearGroup(group_a) should invalidate tg2")
	}
	if err := cache.Write(ctx, "tg2", "v2", "mc_grp"); err != nil {
		t.Fatal(err)
	}
	if err := cache.ClearGroup(ctx, "group_b", "mc_grp"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "tg2", "mc_grp"); ok {
		t.Fatal("ClearGroup(group_b) should invalidate tg2")
	}

	// Atomic Add.
	if added, err := cache.Add(ctx, "add_k", "test data", "mc_grp_helper"); err != nil || !added {
		t.Fatalf("first Add: %v %v", added, err)
	}
	if added, err := cache.Add(ctx, "add_k", "test data 2", "mc_grp_helper"); err != nil || added {
		t.Fatalf("second Add: %v %v", added, err)
	}
	if v, ok, _ := cache.Read(ctx, "add_k", "mc_grp_helper"); !ok || v != "test data" {
		t.Fatalf("Add preserved value: %v %v", v, ok)
	}
}
