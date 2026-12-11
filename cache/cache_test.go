package cache_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/core"
)

// cleanCache drops any cache configurations added during a test and restores
// enabled state and default registry.
func cleanCache(t *testing.T) {
	t.Helper()
	before := cache.Configured()
	origReg := cache.GetRegistry()
	cache.Enable()
	t.Cleanup(func() {
		cache.Enable()
		cache.SetWarningHandler(nil)
		cache.SetRegistry(origReg)
		for _, name := range cache.Configured() {
			if !slices.Contains(before, name) {
				cache.Drop(name)
			}
		}
	})
}

func writeTempFile(t *testing.T) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "not-a-dir-*")
	if err != nil {
		t.Fatal(err)
	}
	name := f.Name()
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return name
}

type failingInitEngine struct {
	*cache.ArrayEngine
}

func (f *failingInitEngine) Init(_ map[string]any) error {
	return errors.New("intentional init failure")
}

type failingWriteEngine struct {
	*cache.ArrayEngine
}

func (f *failingWriteEngine) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if key == "fail" {
		return errors.New("write refused")
	}
	return f.ArrayEngine.Set(ctx, key, value, ttl)
}

type reentrantEngine struct {
	*cache.ArrayEngine
	target        string
	initCount     *int
	reentrantPool *cache.Engine
}

func (r *reentrantEngine) Init(cfg map[string]any) error {
	*r.initCount++
	target, _ := cfg["reentrantTarget"].(string)
	if target == "" {
		target = r.target
	}
	pool, err := cache.Pool(target)
	if err != nil {
		return err
	}
	*r.reentrantPool = pool
	return r.ArrayEngine.Init(cfg)
}

// A configured cache is found by name until it is dropped, and a name
// cannot be configured twice: code holding the first engine would
// otherwise read a cache nobody writes any more.
func TestConfigPoolDrop(t *testing.T) {
	cleanCache(t)
	engine := cache.NewArrayEngine(0)
	if err := cache.SetConfig("registryTest", engine); err != nil {
		t.Fatal(err)
	}
	if got, err := cache.Pool("registryTest"); err != nil || got != engine {
		t.Fatalf("Pool: %v %v", got, err)
	}
	if !slices.Contains(cache.Configured(), "registryTest") {
		t.Fatalf("Configured: %v", cache.Configured())
	}
	if err := cache.SetConfig("registryTest", cache.NewArrayEngine(0)); !errors.Is(err, core.ErrConfigExists) {
		t.Fatalf("second SetConfig: %v, want ErrConfigExists", err)
	}
	if err := cache.SetConfig("noEngine", nil); err == nil {
		t.Fatal("SetConfig without an engine succeeded")
	}
	if !cache.Drop("registryTest") || cache.Drop("registryTest") {
		t.Fatal("Drop should report the configuration once")
	}
	if _, err := cache.Pool("registryTest"); !errors.Is(err, cache.ErrMissingConfig) {
		t.Fatalf("Pool after Drop: %v, want ErrMissingConfig", err)
	}
}

// Pool falls back to another configured pool when engine initialization fails,
// letting applications degrade gracefully instead of crashing on an unwritable backend.
// Ports: Cache/CacheTest::testCachePoolFallback, Cache/CacheTest::testCachePoolFallbackDisabled, Cache/CacheTest::testCacheEngineFallbackToSelf
func TestCachePoolFallbacks(t *testing.T) {
	cleanCache(t)
	badFile := writeTempFile(t)
	goodDir := t.TempDir()

	var warnings []string
	cache.SetWarningHandler(func(msg string) { warnings = append(warnings, msg) })

	if err := cache.SetConfig("fb_primary", map[string]any{
		"engine":   "File",
		"path":     badFile,
		"prefix":   "test_",
		"fallback": "fb_backup",
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("fb_backup", map[string]any{
		"engine": "File",
		"path":   goodDir,
		"prefix": "test_",
	}); err != nil {
		t.Fatal(err)
	}

	eng, err := cache.Pool("fb_primary")
	if err != nil {
		t.Fatalf("Pool fallback failed: %v", err)
	}
	fe, ok := eng.(*cache.FileEngine)
	if !ok {
		t.Fatalf("expected *FileEngine, got %T", eng)
	}
	wantPath := filepath.Clean(goodDir) + string(filepath.Separator)
	if got := fe.Config()["path"]; got != wantPath {
		t.Fatalf("fallback path = %v, want %v", got, wantPath)
	}
	if len(warnings) == 0 || !strings.Contains(warnings[0], "is not writable") {
		t.Fatalf("expected not writable warning, got %v", warnings)
	}

	// Fallback disabled must return initialization error.
	if err := cache.SetConfig("fb_disabled", map[string]any{
		"engine":   &failingInitEngine{ArrayEngine: cache.NewArrayEngine(0)},
		"fallback": false,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.Pool("fb_disabled"); !errors.Is(err, cache.ErrInitFailed) {
		t.Fatalf("fallback=false: got %v, want ErrInitFailed", err)
	}

	// Self-fallback must return ErrInvalidArgument wrapping the init error.
	if err := cache.SetConfig("fb_self", map[string]any{
		"engine":   "File",
		"path":     badFile,
		"prefix":   "test_",
		"fallback": "fb_self",
	}); err != nil {
		t.Fatal(err)
	}
	_, err = cache.Pool("fb_self")
	if !errors.Is(err, cache.ErrInvalidArgument) || !errors.Is(err, cache.ErrInitFailed) {
		t.Fatalf("self fallback: got %v, want ErrInvalidArgument wrapping ErrInitFailed", err)
	}
	if !strings.Contains(err.Error(), "cannot fallback to itself") {
		t.Fatalf("unexpected self-fallback error: %v", err)
	}
}

// Fallback pools inherit the failing configuration's groups so group-based
// invalidation stays consistent across chained fallbacks.
// Ports: Cache/CacheTest::testCacheFallbackWithGroups, Cache/CacheTest::testCacheFallbackIntegration
func TestCacheFallbackGroupsAndIntegration(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	badFile := writeTempFile(t)
	goodDir := t.TempDir()

	if err := cache.SetConfig("fb_grp_primary", map[string]any{
		"engine":   "File",
		"path":     badFile,
		"prefix":   "test_",
		"fallback": "fb_grp_secondary",
		"groups":   []string{"group1", "group2"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("fb_grp_secondary", map[string]any{
		"engine": "File",
		"path":   goodDir,
		"prefix": "test_",
		"groups": []string{"group3", "group1"},
	}); err != nil {
		t.Fatal(err)
	}

	res, err := cache.GroupConfigs("group1")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res["group1"], []string{"fb_grp_primary", "fb_grp_secondary"}) {
		t.Fatalf("group1 configs = %v", res["group1"])
	}
	res2, err := cache.GroupConfigs("group2")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res2["group2"], []string{"fb_grp_primary"}) {
		t.Fatalf("group2 configs = %v", res2["group2"])
	}

	// Chained fallback integration test.
	chainDir := filepath.Join(t.TempDir(), "cake_test")
	if err := cache.SetConfig("fb_chain_1", map[string]any{
		"engine":   "File",
		"path":     badFile,
		"fallback": "fb_chain_2",
		"groups":   []string{"integration_group", "integration_group_2"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("fb_chain_2", map[string]any{
		"engine":   "File",
		"path":     badFile,
		"fallback": "fb_chain_3",
		"groups":   []string{"integration_group"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("fb_chain_3", map[string]any{
		"engine": "File",
		"path":   chainDir,
		"groups": []string{"integration_group_3"},
	}); err != nil {
		t.Fatal(err)
	}

	if err := cache.Write(ctx, "grouped", "worked", "fb_chain_1"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "grouped_2", "worked", "fb_chain_2"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "grouped_3", "worked", "fb_chain_3"); err != nil {
		t.Fatal(err)
	}

	if err := cache.ClearGroup(ctx, "integration_group", "fb_chain_1"); err != nil {
		t.Fatal(err)
	}

	if _, ok, err := cache.Read(ctx, "grouped", "fb_chain_1"); err != nil || ok {
		t.Fatalf("expected grouped cleared: ok=%v err=%v", ok, err)
	}
	if _, ok, err := cache.Read(ctx, "grouped_2", "fb_chain_2"); err != nil || ok {
		t.Fatalf("expected grouped_2 cleared: ok=%v err=%v", ok, err)
	}
	if v, ok, err := cache.Read(ctx, "grouped_3", "fb_chain_3"); err != nil || !ok || v != "worked" {
		t.Fatalf("expected grouped_3 intact: v=%v ok=%v err=%v", v, ok, err)
	}
}

// Disabling caching causes Pool to return NullEngine and all read/write/delete
// operations to succeed as no-ops without touching the underlying store.
// Ports: Cache/CacheTest::testNonFatalErrorsWithCacheDisable, Cache/CacheTest::testNullEngineWhenCacheDisable, Cache/CacheTest::testCacheDisable, Cache/CacheTest::testEnableDisableEnabled, Cache/CacheTest::testPoolCacheDisabled
func TestCacheDisableEnable(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	dir := t.TempDir()

	cache.Enable()
	if !cache.Enabled() {
		t.Fatal("expected Enabled() == true")
	}
	cache.Disable()
	if cache.Enabled() {
		t.Fatal("expected Enabled() == false")
	}

	if err := cache.SetConfig("dis_test", map[string]any{"engine": "File", "path": dir, "prefix": "test_"}); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "no_save", "Noooo!", "dis_test"); err != nil {
		t.Fatalf("write while disabled failed: %v", err)
	}
	if _, ok, err := cache.Read(ctx, "no_save", "dis_test"); err != nil || ok {
		t.Fatalf("read while disabled should miss: ok=%v err=%v", ok, err)
	}
	if deleted, err := cache.Delete(ctx, "no_save", "dis_test"); err != nil || !deleted {
		t.Fatalf("delete while disabled failed: %v %v", deleted, err)
	}

	pool, err := cache.Pool("dis_test")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pool.(*cache.NullEngine); !ok {
		t.Fatalf("expected *NullEngine when disabled, got %T", pool)
	}

	// Even unconfigured pool returns NullEngine when disabled.
	pool2, err := cache.Pool("not_configured_at_all")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pool2.(*cache.NullEngine); !ok {
		t.Fatalf("expected *NullEngine, got %T", pool2)
	}

	// Toggling enable/disable dynamically takes effect immediately.
	cache.Enable()
	if err := cache.Write(ctx, "key_1", "hello", "dis_test"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "key_1", "dis_test"); !ok || v != "hello" {
		t.Fatalf("got %v %v, want hello", v, ok)
	}
	cache.Disable()
	if err := cache.Write(ctx, "key_2", "hello", "dis_test"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "key_2", "dis_test"); ok {
		t.Fatal("expected miss while disabled")
	}
	cache.Enable()
	if err := cache.Write(ctx, "key_3", "hello", "dis_test"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "key_3", "dis_test"); !ok || v != "hello" {
		t.Fatalf("got %v %v, want hello", v, ok)
	}
}

// Invalid engine types, unknown engine names, failed initialization without
// fallback, and custom/plugin engine registration behave consistently.
// Ports: Cache/CacheTest::testConfigInvalidClassType, Cache/CacheTest::testConfigFailedInit, Cache/CacheTest::testConfigWithLibAndPluginEngines, Cache/CacheTest::testConfigInvalidEngine, Cache/CacheTest::testConfigInvalidObject
func TestConfigEngineResolutionAndFailures(t *testing.T) {
	cleanCache(t)

	// Invalid class type (reflect.Type not implementing Engine).
	if err := cache.SetConfig("invalid_type", map[string]any{
		"className": reflect.TypeFor[struct{}](),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.Pool("invalid_type"); !errors.Is(err, cache.ErrInvalidEngine) {
		t.Fatalf("invalid type: got %v, want ErrInvalidEngine", err)
	}

	// Invalid object value (struct instance not implementing Engine).
	if err := cache.SetConfig("invalid_obj", map[string]any{
		"engine": struct{}{},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.Pool("invalid_obj"); !errors.Is(err, cache.ErrInvalidEngine) {
		t.Fatalf("invalid object: got %v, want ErrInvalidEngine", err)
	}

	// Unknown engine name string.
	if err := cache.SetConfig("imaginary", map[string]any{"engine": "Imaginary"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.Pool("imaginary"); !errors.Is(err, cache.ErrUnknownEngine) {
		t.Fatalf("unknown engine: got %v, want ErrUnknownEngine", err)
	}

	// Failed init without fallback degrades to NullEngine and emits a warning.
	var warned string
	cache.SetWarningHandler(func(msg string) { warned = msg })
	if err := cache.SetConfig("failed_init", map[string]any{
		"engine": &failingInitEngine{ArrayEngine: cache.NewArrayEngine(0)},
	}); err != nil {
		t.Fatal(err)
	}
	eng, err := cache.Pool("failed_init")
	if err != nil {
		t.Fatalf("failed init without fallback should degrade to NullEngine, got err %v", err)
	}
	if _, ok := eng.(*cache.NullEngine); !ok {
		t.Fatalf("expected *NullEngine, got %T", eng)
	}
	if !strings.Contains(warned, "is not properly configured") {
		t.Fatalf("expected warning about engine config, got %q", warned)
	}

	// App and plugin-style dotted custom engine names registered via RegisterEngine.
	cache.RegisterEngine("TestAppCache", func(cfg map[string]any) (cache.Engine, error) {
		e := cache.NewArrayEngine(0)
		return e, e.Init(cfg)
	})
	cache.RegisterEngine("TestPlugin.TestPluginCache", func(cfg map[string]any) (cache.Engine, error) {
		e := cache.NewArrayEngine(0)
		return e, e.Init(cfg)
	})
	t.Cleanup(func() {
		cache.UnregisterEngine("TestAppCache")
		cache.UnregisterEngine("TestPlugin.TestPluginCache")
	})

	if err := cache.SetConfig("libEngine", map[string]any{"engine": "TestAppCache", "prefix": "cake_test_"}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("pluginLibEngine", map[string]any{"engine": "TestPlugin.TestPluginCache", "prefix": "cake_test_"}); err != nil {
		t.Fatal(err)
	}
	if got, err := cache.Pool("libEngine"); err != nil || got == nil {
		t.Fatalf("libEngine pool failed: %v %v", got, err)
	}
	if got, err := cache.Pool("pluginLibEngine"); err != nil || got == nil {
		t.Fatalf("pluginLibEngine pool failed: %v %v", got, err)
	}
}

// Write, Increment, and Decrement validate configuration names and reject
// negative offsets before mutating cache entries.
// Ports: Cache/CacheTest::testWriteNonExistentConfig, Cache/CacheTest::testIncrementNonExistentConfig, Cache/CacheTest::testIncrementSubZero, Cache/CacheTest::testDecrementNonExistentConfig, Cache/CacheTest::testDecrementSubZero
func TestNonExistentConfigAndSubZeroOffsets(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	if err := cache.Write(ctx, "key", "value", "totally_fake"); !errors.Is(err, cache.ErrMissingConfig) {
		t.Fatalf("Write missing config: got %v, want ErrMissingConfig", err)
	}
	if _, err := cache.Increment(ctx, "key", 1, "totally_fake"); !errors.Is(err, cache.ErrMissingConfig) {
		t.Fatalf("Increment missing config: got %v, want ErrMissingConfig", err)
	}
	if _, err := cache.Increment(ctx, "key", -1); !errors.Is(err, cache.ErrInvalidArgument) {
		t.Fatalf("Increment -1: got %v, want ErrInvalidArgument", err)
	}
	if _, err := cache.Decrement(ctx, "key", 1, "totally_fake"); !errors.Is(err, cache.ErrMissingConfig) {
		t.Fatalf("Decrement missing config: got %v, want ErrMissingConfig", err)
	}
	if _, err := cache.Decrement(ctx, "key", -1); !errors.Is(err, cache.ErrInvalidArgument) {
		t.Fatalf("Decrement -1: got %v, want ErrInvalidArgument", err)
	}
}

// SetConfig accepts engine/className maps and direct instances, rejects
// reconfiguring an existing name, normalizes engine to className in GetConfig,
// and preserves dotted and numeric configuration names.
// Ports: Cache/CacheTest::testConfigVariants, Cache/CacheTest::testConfigErrorOnReconfigure, Cache/CacheTest::testConfigRead, Cache/CacheTest::testConfigReadNumeric, Cache/CacheTest::testConfigDottedAlias, Cache/CacheTest::testConfigured
func TestConfigVariantsReadAndNames(t *testing.T) {
	cleanCache(t)
	dir := t.TempDir()

	directFile, err := cache.NewFileEngine(cache.FileOptions{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	variants := []any{
		map[string]any{"engine": "File", "path": dir, "prefix": "cake_test_"},
		map[string]any{"className": "File", "path": dir, "prefix": "cake_test_"},
		directFile,
	}
	for i, cfg := range variants {
		name := "variant_test"
		cache.Drop(name)
		if err := cache.SetConfig(name, cfg); err != nil {
			t.Fatalf("variant %d SetConfig: %v", i, err)
		}
		eng, err := cache.Pool(name)
		if err != nil {
			t.Fatalf("variant %d Pool: %v", i, err)
		}
		if _, ok := eng.(*cache.FileEngine); !ok {
			t.Fatalf("variant %d: got %T, want *FileEngine", i, eng)
		}
		if !slices.Contains(cache.Configured(), name) {
			t.Fatalf("variant %d: %s missing from Configured()", i, name)
		}
	}

	// Reconfiguring an existing name fails with core.ErrConfigExists.
	if err := cache.SetConfig("reconf_test", map[string]any{"engine": "File", "path": dir}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("reconf_test", map[string]any{"engine": "Array"}); !errors.Is(err, core.ErrConfigExists) {
		t.Fatalf("reconfigure: got %v, want core.ErrConfigExists", err)
	}

	// GetConfig normalizes "engine" to "className".
	if err := cache.SetConfig("read_cfg", map[string]any{"engine": "File", "path": dir, "prefix": "cake_"}); err != nil {
		t.Fatal(err)
	}
	gotCfg, ok := cache.GetConfig("read_cfg")
	if !ok || gotCfg["className"] != "File" || gotCfg["path"] != dir || gotCfg["prefix"] != "cake_" {
		t.Fatalf("GetConfig(read_cfg) = %v, %v", gotCfg, ok)
	}
	if _, hasEngine := gotCfg["engine"]; hasEngine {
		t.Fatal("GetConfig should normalize engine to className")
	}

	// Numeric string config name.
	if err := cache.SetConfig("123", map[string]any{"engine": "File", "path": dir, "prefix": "cake_"}); err != nil {
		t.Fatal(err)
	}
	gotNum, ok := cache.GetConfig("123")
	if !ok || gotNum["className"] != "File" {
		t.Fatalf("GetConfig(123) = %v, %v", gotNum, ok)
	}

	// Dotted alias keeps full dotted key in Configured().
	if err := cache.SetConfig("cache.dotted", map[string]any{"className": "File", "path": dir, "prefix": "cache_value_"}); err != nil {
		t.Fatal(err)
	}
	if eng, err := cache.Pool("cache.dotted"); err != nil {
		t.Fatal(err)
	} else if _, ok := eng.(*cache.FileEngine); !ok {
		t.Fatalf("expected *FileEngine, got %T", eng)
	}
	configured := cache.Configured()
	if !slices.Contains(configured, "cache.dotted") || slices.Contains(configured, "dotted") {
		t.Fatalf("Configured() = %v", configured)
	}
	cache.Drop("cache.dotted")
	if slices.Contains(cache.Configured(), "cache.dotted") {
		t.Fatal("dropped config should not appear in Configured()")
	}
}

// GroupConfigs collects group-to-pool mappings across configured maps and
// direct engine instances, rejects unknown groups, and Drop removes entries.
// Ports: Cache/CacheTest::testGroupConfigs, Cache/CacheTest::testGroupConfigsWithCacheInstance, Cache/CacheTest::testGroupConfigsThrowsException, Cache/CacheTest::testGroupConfigsThrowsOldException, Cache/CacheTest::testDropRemovesGroupConfig, Cache/CacheTest::testDrop
func TestGroupConfigsAndDrop(t *testing.T) {
	cleanCache(t)
	dir := t.TempDir()

	if cache.Drop("some_config_that_does_not_exist") {
		t.Fatal("Drop should return false for missing config")
	}

	if err := cache.SetConfig("latest", map[string]any{
		"duration": 300,
		"engine":   "File",
		"path":     dir,
		"groups":   []string{"posts", "comments"},
	}); err != nil {
		t.Fatal(err)
	}

	all, err := cache.GroupConfigs()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(all["posts"], "latest") || !slices.Contains(all["comments"], "latest") {
		t.Fatalf("GroupConfigs() = %v", all)
	}
	posts, err := cache.GroupConfigs("posts")
	if err != nil || !slices.Equal(posts["posts"], []string{"latest"}) {
		t.Fatalf("GroupConfigs(posts) = %v, %v", posts, err)
	}

	if err := cache.SetConfig("page", map[string]any{
		"duration": 86400,
		"engine":   "File",
		"path":     dir,
		"groups":   []string{"posts", "archive"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("archive", map[string]any{
		"duration": 86400 * 30,
		"engine":   "File",
		"path":     dir,
		"groups":   []string{"posts", "archive", "comments"},
	}); err != nil {
		t.Fatal(err)
	}
	arch, err := cache.GroupConfigs("archive")
	if err != nil || !slices.Equal(arch["archive"], []string{"archive", "page"}) {
		t.Fatalf("GroupConfigs(archive) = %v, %v", arch, err)
	}

	// Direct Engine instance with groups configured before SetConfig.
	fe, err := cache.NewFileEngine(cache.FileOptions{
		Path:     dir,
		Duration: 300 * time.Second,
		Groups:   []string{"users", "comments"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("cached_inst", fe); err != nil {
		t.Fatal(err)
	}
	users, err := cache.GroupConfigs("users")
	if err != nil || !slices.Equal(users["users"], []string{"cached_inst"}) {
		t.Fatalf("GroupConfigs(users) = %v, %v", users, err)
	}

	// Unknown group returns ErrInvalidArgument.
	if _, err := cache.GroupConfigs("bogus"); !errors.Is(err, cache.ErrInvalidArgument) {
		t.Fatalf("GroupConfigs(bogus): got %v, want ErrInvalidArgument", err)
	}

	// Drop removes the configuration from group mappings and cleans up empty groups.
	if !cache.Drop("cached_inst") {
		t.Fatal("expected Drop(cached_inst) == true")
	}
	allAfter, err := cache.GroupConfigs()
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := allAfter["users"]; exists {
		t.Fatalf("users group should have been removed after Drop: %v", allAfter)
	}
}

// Empty/falsy values (false, true, nil, 0, "0") round-trip distinctly without
// collapsing into misses, empty keys are rejected, and batch read/write/delete
// report partial failures accurately.
// Ports: Cache/CacheTest::testWriteEmptyValues, Cache/CacheTest::testWriteEmptyKey, Cache/CacheTest::testReadWriteMany, Cache/CacheTest::testDeleteMany, Cache/CacheTest::testDeleteManyPartialFailure, Cache/CacheTest::testWriteTriggerCacheWriteException
func TestFacadeReadWriteDeleteAndErrors(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	dir := t.TempDir()

	if err := cache.SetConfig("facade_tests", map[string]any{
		"engine": "File",
		"path":   dir,
		"prefix": "test_",
	}); err != nil {
		t.Fatal(err)
	}

	// Write and read falsy/empty values.
	for _, tc := range []struct {
		key string
		val any
	}{
		{"App.falseTest", false},
		{"App.trueTest", true},
		{"App.nullTest", nil},
		{"App.zeroTest", 0},
		{"App.zeroTest2", "0"},
	} {
		if err := cache.Write(ctx, tc.key, tc.val, "facade_tests"); err != nil {
			t.Fatalf("Write(%s): %v", tc.key, err)
		}
		got, ok, err := cache.Read(ctx, tc.key, "facade_tests")
		if err != nil || !ok || got != tc.val {
			t.Fatalf("Read(%s) = (%#v, %v, %v), want (%#v, true, nil)", tc.key, got, ok, err, tc.val)
		}
	}

	// Empty key rejected with ErrInvalidArgument.
	if err := cache.Write(ctx, "", "not null", "facade_tests"); !errors.Is(err, cache.ErrInvalidArgument) {
		t.Fatalf("Write empty key: got %v, want ErrInvalidArgument", err)
	}

	// ReadMany / WriteMany / DeleteMany.
	batch := map[string]any{
		"Batch.false": false,
		"Batch.true":  true,
		"Batch.null":  nil,
		"Batch.zero":  0,
		"Batch.zeroS": "0",
		"Batch.keep":  "keepMe",
	}
	if err := cache.WriteMany(ctx, batch, "facade_tests"); err != nil {
		t.Fatal(err)
	}
	gotMany, err := cache.ReadMany(ctx, []string{"Batch.false", "Batch.true", "Batch.null", "Batch.zero", "Batch.zeroS"}, "facade_tests")
	if err != nil {
		t.Fatal(err)
	}
	if gotMany["Batch.false"] != false || gotMany["Batch.true"] != true || gotMany["Batch.null"] != nil ||
		gotMany["Batch.zero"] != 0 || gotMany["Batch.zeroS"] != "0" {
		t.Fatalf("ReadMany mismatch: %#v", gotMany)
	}

	delOK, err := cache.DeleteMany(ctx, []string{"Batch.false", "Batch.true", "Batch.null", "Batch.zero", "Batch.zeroS"}, "facade_tests")
	if err != nil || !delOK {
		t.Fatalf("DeleteMany: ok=%v err=%v", delOK, err)
	}
	afterDel, err := cache.ReadMany(ctx, []string{"Batch.false", "Batch.keep"}, "facade_tests")
	if err != nil {
		t.Fatal(err)
	}
	if afterDel["Batch.false"] != nil || afterDel["Batch.keep"] != "keepMe" {
		t.Fatalf("after DeleteMany: %#v", afterDel)
	}

	// DeleteMany partial failure: still deletes existing keys and returns false.
	if err := cache.WriteMany(ctx, map[string]any{"App.exists": "yes", "App.exists2": "yes"}, "facade_tests"); err != nil {
		t.Fatal(err)
	}
	partial, err := cache.DeleteMany(ctx, []string{"App.exists", "App.noExists", "App.exists2"}, "facade_tests")
	if err != nil || partial {
		t.Fatalf("DeleteMany partial: got (%v, %v), want (false, nil)", partial, err)
	}
	if _, ok, _ := cache.Read(ctx, "App.exists", "facade_tests"); ok {
		t.Fatal("App.exists should have been deleted despite missing key in batch")
	}
	if _, ok, _ := cache.Read(ctx, "App.exists2", "facade_tests"); ok {
		t.Fatal("App.exists2 should have been deleted despite missing key in batch")
	}

	// Write failure wraps ErrCacheWrite.
	if err := cache.SetConfig("fail_write", &failingWriteEngine{ArrayEngine: cache.NewArrayEngine(0)}); err != nil {
		t.Fatal(err)
	}
	err = cache.Write(ctx, "fail", "value", "fail_write")
	if !errors.Is(err, cache.ErrCacheWrite) {
		t.Fatalf("expected ErrCacheWrite, got %v", err)
	}
}

// ClearAll clears every configured pool, Remember computes once and caches,
// Add stores only when absent, and Registry/Pool expose the engine cleanly.
// Ports: Cache/CacheTest::testClearAll, Cache/CacheTest::testRemember, Cache/CacheTest::testAdd, Cache/CacheTest::testGetRegistry, Cache/CacheTest::testSetAndGetRegistry, Cache/CacheTest::testPool
func TestClearAllRememberAddAndRegistry(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	dir1, dir2 := t.TempDir(), t.TempDir()

	if err := cache.SetConfigs(map[string]any{
		"clear_a": map[string]any{"engine": "File", "path": dir1},
		"clear_b": map[string]any{"engine": "File", "path": dir2},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "k1", "hello", "clear_a"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "k2", "world", "clear_b"); err != nil {
		t.Fatal(err)
	}

	statuses, err := cache.ClearAll(ctx)
	if err != nil {
		t.Fatalf("ClearAll: %v", err)
	}
	if statuses["clear_a"] != nil || statuses["clear_b"] != nil {
		t.Fatalf("ClearAll statuses: %v", statuses)
	}
	if _, ok, _ := cache.Read(ctx, "k1", "clear_a"); ok {
		t.Fatal("clear_a should be empty after ClearAll")
	}
	if _, ok, _ := cache.Read(ctx, "k2", "clear_b"); ok {
		t.Fatal("clear_b should be empty after ClearAll")
	}

	// Remember calls callback once and serves subsequent calls from cache.
	calls := 0
	fn := func(_ context.Context) (any, error) {
		calls++
		return "computed-value", nil
	}
	v1, err := cache.Remember(ctx, "rem_key", fn, "clear_a")
	if err != nil || v1 != "computed-value" || calls != 1 {
		t.Fatalf("first Remember: v=%v err=%v calls=%d", v1, err, calls)
	}
	v2, err := cache.Remember(ctx, "rem_key", fn, "clear_a")
	if err != nil || v2 != "computed-value" || calls != 1 {
		t.Fatalf("second Remember: v=%v err=%v calls=%d", v2, err, calls)
	}

	// Add inserts only when absent.
	added, err := cache.Add(ctx, "add_key", "first", "clear_a")
	if err != nil || !added {
		t.Fatalf("first Add: added=%v err=%v", added, err)
	}
	added2, err := cache.Add(ctx, "add_key", "second", "clear_a")
	if err != nil || added2 {
		t.Fatalf("second Add: added=%v err=%v", added2, err)
	}
	if v, ok, _ := cache.Read(ctx, "add_key", "clear_a"); !ok || v != "first" {
		t.Fatalf("Read after Add: %v %v", v, ok)
	}

	// Pool returns a FullEngine, GetRegistry / SetRegistry work cleanly.
	p, err := cache.Pool("clear_a")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := p.(cache.FullEngine); !ok {
		t.Fatalf("expected FullEngine, got %T", p)
	}
	if cache.GetRegistry() == nil {
		t.Fatal("GetRegistry returned nil")
	}
	customReg := cache.NewRegistry()
	cache.SetRegistry(customReg)
	if cache.GetRegistry() != customReg {
		t.Fatal("SetRegistry did not install custom registry")
	}
}

// Reentering Pool while an engine is still initializing degrades to NullEngine
// instead of recursing infinitely, and clears its in-flight guard afterwards so
// the pool can be rebuilt cleanly.
// Ports: Cache/CacheTest::testPoolReentrantBuildDoesNotRecurse, Cache/CacheTest::testPoolIsBuildableAgainAfterReentrantBuild
func TestPoolReentrantBuildGuard(t *testing.T) {
	cleanCache(t)

	initCount := 0
	var reentrantPool cache.Engine
	cache.RegisterEngine("ReentrantTestEngine", func(cfg map[string]any) (cache.Engine, error) {
		e := &reentrantEngine{
			ArrayEngine:   cache.NewArrayEngine(0),
			initCount:     &initCount,
			reentrantPool: &reentrantPool,
		}
		if err := e.Init(cfg); err != nil {
			return nil, err
		}
		return e, nil
	})
	t.Cleanup(func() { cache.UnregisterEngine("ReentrantTestEngine") })

	if err := cache.SetConfig("reentrant", map[string]any{
		"className":       "ReentrantTestEngine",
		"reentrantTarget": "reentrant",
	}); err != nil {
		t.Fatal(err)
	}
	pool, err := cache.Pool("reentrant")
	if err != nil {
		t.Fatal(err)
	}
	if initCount != 1 {
		t.Fatalf("initCount = %d, want 1", initCount)
	}
	if _, ok := pool.(*reentrantEngine); !ok {
		t.Fatalf("pool = %T, want *reentrantEngine", pool)
	}
	if _, ok := reentrantPool.(*cache.NullEngine); !ok {
		t.Fatalf("reentrantPool = %T, want *NullEngine", reentrantPool)
	}

	// Dropping and reconfiguring builds cleanly a second time.
	cache.Drop("reentrant")
	if err := cache.SetConfig("reentrant", map[string]any{
		"className":       "ReentrantTestEngine",
		"reentrantTarget": "reentrant",
	}); err != nil {
		t.Fatal(err)
	}
	pool2, err := cache.Pool("reentrant")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := pool2.(*reentrantEngine); !ok {
		t.Fatalf("pool2 = %T, want *reentrantEngine", pool2)
	}
	if initCount != 2 {
		t.Fatalf("initCount = %d, want 2", initCount)
	}
}
