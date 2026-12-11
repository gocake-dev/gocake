package cache_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
)

// FileEngine reads, writes, overwrites consecutively, checks presence,
// returns caller defaults on misses, and deletes files cleanly.
// Ports: Cache/Engine/FileEngineTest::testGetDefaultValue, Cache/Engine/FileEngineTest::testReadAndWriteCacheExpired, Cache/Engine/FileEngineTest::testReadAndWrite, Cache/Engine/FileEngineTest::testConsecutiveReadWrite, Cache/Engine/FileEngineTest::testHas, Cache/Engine/FileEngineTest::testDeleteCache
func TestFileEngineReadWriteHasDelete(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	dir := t.TempDir()

	if err := cache.SetConfig("file_basic", map[string]any{
		"className": "File",
		"path":      dir,
	}); err != nil {
		t.Fatal(err)
	}

	pool, err := cache.Pool("file_basic")
	if err != nil {
		t.Fatal(err)
	}
	fe := pool.(*cache.FileEngine)

	// GetDefault on misses and zero value.
	if v, err := fe.GetDefault(ctx, "nope", false); err != nil || v != false {
		t.Fatalf("GetDefault false: %v %v", v, err)
	}
	if v, err := fe.GetDefault(ctx, "nope", nil); err != nil || v != nil {
		t.Fatalf("GetDefault nil: %v %v", v, err)
	}
	if v, err := fe.GetDefault(ctx, "nope", true); err != nil || v != true {
		t.Fatalf("GetDefault true: %v %v", v, err)
	}
	if v, err := fe.GetDefault(ctx, "nope", 0); err != nil || v != 0 {
		t.Fatalf("GetDefault 0: %v %v", v, err)
	}
	if err := fe.Set(ctx, "yep", 0, 0); err != nil {
		t.Fatal(err)
	}
	if v, err := fe.GetDefault(ctx, "yep", false); err != nil || v != 0 {
		t.Fatalf("GetDefault existing 0: %v %v", v, err)
	}

	// Read/write creates expected file and returns exact data.
	if _, ok, err := cache.Read(ctx, "test", "file_basic"); err != nil || ok {
		t.Fatalf("missing key read: ok=%v err=%v", ok, err)
	}
	data := "this is a test of the emergency broadcasting system"
	if err := cache.Write(ctx, "test", data, "file_basic"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cake_test")); err != nil {
		t.Fatalf("expected file cake_test on disk: %v", err)
	}
	if v, ok, err := cache.Read(ctx, "test", "file_basic"); err != nil || !ok || v != data {
		t.Fatalf("Read(test): %v %v %v", v, ok, err)
	}

	// Consecutive read/write rewinds and truncates cleanly.
	if err := cache.Write(ctx, "rw", "first write", "file_basic"); err != nil {
		t.Fatal(err)
	}
	r1, _, _ := cache.Read(ctx, "rw", "file_basic")
	if err := cache.Write(ctx, "rw", "second write", "file_basic"); err != nil {
		t.Fatal(err)
	}
	r2, _, _ := cache.Read(ctx, "rw", "file_basic")
	if r1 != "first write" || r2 != "second write" {
		t.Fatalf("consecutive read/write: r1=%v r2=%v", r1, r2)
	}

	// Has reports presence accurately.
	if has, err := fe.Has(ctx, "not_present"); err != nil || has {
		t.Fatalf("Has missing: %v %v", has, err)
	}
	if err := fe.Set(ctx, "present", 1, 0); err != nil {
		t.Fatal(err)
	}
	if has, err := fe.Has(ctx, "present"); err != nil || !has {
		t.Fatalf("Has present: %v %v", has, err)
	}

	// Delete removes the file and returns false on second delete.
	if deleted, err := cache.Delete(ctx, "test", "file_basic"); err != nil || !deleted {
		t.Fatalf("first Delete: %v %v", deleted, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cake_test")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("expected file deleted, stat err=%v", err)
	}
	if deleted, err := cache.Delete(ctx, "test", "file_basic"); err != nil || deleted {
		t.Fatalf("second Delete should return false: %v %v", deleted, err)
	}
}

// FileEngine honors configured integer and relative string durations, per-call
// TTL overrides on Set and SetMultiple, and garbage-collects expired files.
// Ports: Cache/Engine/FileEngineTest::testExpiry, Cache/Engine/FileEngineTest::testSetWithTtl
func TestFileEngineExpiryAndTTL(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	dir := t.TempDir()

	now := time.Unix(1800000000, 0)
	current := now

	if err := cache.SetConfig("file_exp", map[string]any{
		"className": "File",
		"path":      dir,
		"duration":  "+1 second",
	}); err != nil {
		t.Fatal(err)
	}
	pool, err := cache.Pool("file_exp")
	if err != nil {
		t.Fatal(err)
	}
	fe := pool.(*cache.FileEngine)
	fe.SetClock(func() time.Time { return current })

	data := "this is a test of the emergency broadcasting system"
	if err := cache.Write(ctx, "other_test", data, "file_exp"); err != nil {
		t.Fatal(err)
	}
	current = now.Add(2 * time.Second)
	if _, ok, err := cache.Read(ctx, "other_test", "file_exp"); err != nil || ok {
		t.Fatalf("expected expired miss: ok=%v err=%v", ok, err)
	}
	if v, err := fe.GetDefault(ctx, "other_test", 0); err != nil || v != 0 {
		t.Fatalf("expired GetDefault: %v %v", v, err)
	}

	// GC removes expired files while preserving live ones.
	if err := fe.Set(ctx, "live_key", "alive", 10*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := fe.GC(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "cake_other_test")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("GC should remove expired file, stat=%v", err)
	}
	if v, ok, _ := fe.Get(ctx, "live_key"); !ok || v != "alive" {
		t.Fatalf("GC should keep live key: %v %v", v, ok)
	}

	// Set with explicit TTL and SetMultiple with TTL override default duration.
	feLong, err := cache.NewFileEngine(cache.FileOptions{Path: t.TempDir(), Duration: 99 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	current = now
	feLong.SetClock(func() time.Time { return current })

	if err := feLong.Set(ctx, "default_ttl", data, 0); err != nil {
		t.Fatal(err)
	}
	if err := feLong.Set(ctx, "short_ttl", data, 1*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := feLong.SetMultiple(ctx, map[string]any{"multi": data}, 1*time.Second); err != nil {
		t.Fatal(err)
	}

	current = now.Add(2 * time.Second)
	if _, ok, _ := feLong.Get(ctx, "short_ttl"); ok {
		t.Fatal("short_ttl should have expired")
	}
	if _, ok, _ := feLong.Get(ctx, "multi"); ok {
		t.Fatal("multi should have expired")
	}
	if v, ok, _ := feLong.Get(ctx, "default_ttl"); !ok || v != data {
		t.Fatalf("default_ttl should remain valid: %v %v", v, ok)
	}
}

// FileEngine supports toggling serialization, percent-encodes unsafe key
// characters safely against path traversal, preserves Windows backslashes and
// quotes, auto-creates missing directories, and enforces file permission masks.
// Ports: Cache/Engine/FileEngineTest::testSerialize, Cache/Engine/FileEngineTest::testKeyPath, Cache/Engine/FileEngineTest::testRemoveWindowsSlashesFromCache, Cache/Engine/FileEngineTest::testWriteQuotedString, Cache/Engine/FileEngineTest::testPathDoesNotExist, Cache/Engine/FileEngineTest::testPathDoesNotExistDebugOff
func TestFileEngineSerializePathsAndAutoCreate(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	dir := t.TempDir()

	// Serialize true -> write, serialize false -> reads raw serialized payload.
	if err := cache.SetConfig("file_ser", map[string]any{
		"className": "File",
		"path":      dir,
		"serialize": true,
	}); err != nil {
		t.Fatal(err)
	}
	data := "this is a test of the emergency broadcasting system"
	if err := cache.Write(ctx, "serialize_test", data, "file_ser"); err != nil {
		t.Fatal(err)
	}
	cache.Drop("file_ser")
	if err := cache.SetConfig("file_ser", map[string]any{
		"className": "File",
		"path":      dir,
		"serialize": false,
	}); err != nil {
		t.Fatal(err)
	}
	raw, ok, err := cache.Read(ctx, "serialize_test", "file_ser")
	if err != nil || !ok {
		t.Fatalf("raw read failed: %v %v", ok, err)
	}
	rawStr, isStr := raw.(string)
	if !isStr || !strings.HasPrefix(rawStr, "gc:v1:gob:") {
		t.Fatalf("expected serialized envelope string, got %#v", raw)
	}

	// Key path encoding (dots kept, special chars RFC 3986 encoded, path traversal neutralized).
	kpDir := t.TempDir()
	if err := cache.SetConfig("file_kp", map[string]any{"className": "File", "path": kpDir}); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "views.countries.something", "here", "file_kp"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(kpDir, "cake_views.countries.something")); err != nil {
		t.Fatalf("expected dot-preserving key file: %v", err)
	}
	specialKey := `colon:quote"slash/brackets[]`
	if err := cache.Write(ctx, specialKey, "here", "file_kp"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(kpDir, "cake_colon%3Aquote%22slash%2Fbrackets%5B%5D")); err != nil {
		t.Fatalf("expected percent-encoded key file: %v", err)
	}
	if v, ok, _ := cache.Read(ctx, specialKey, "file_kp"); !ok || v != "here" {
		t.Fatalf("read special key: %v %v", v, ok)
	}
	// Traversal attempt must stay safely inside kpDir.
	traversalKey := "../../outside_escape"
	if err := cache.Write(ctx, traversalKey, "safe", "file_kp"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(kpDir), "outside_escape")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("path traversal escaped cache directory")
	}

	// Windows backslashes round-trip intact.
	winDir := t.TempDir()
	if err := cache.SetConfig("win_test", map[string]any{"engine": "File", "prefix": nil, "path": winDir}); err != nil {
		t.Fatal(err)
	}
	winMap := map[string][]string{
		`C:\dev\prj2\sites\cake\libs`: {
			`C:\dev\prj2\sites\cake\libs`,
			`C:\dev\prj2\sites\cake\libs\view\layouts\email\html`,
		},
		`C:\dev\prj2\sites\vendors`: {
			`C:\dev\prj2\sites\vendors\simpletest\docs\en`,
		},
	}
	if err := cache.Write(ctx, "test_dir_map", winMap, "win_test"); err != nil {
		t.Fatal(err)
	}
	gotWin, ok, err := cache.Read(ctx, "test_dir_map", "win_test")
	if err != nil || !ok || !reflect.DeepEqual(gotWin, winMap) {
		t.Fatalf("Windows backslash map mismatch: %#v (ok=%v err=%v)", gotWin, ok, err)
	}

	// Quoted strings round-trip intact.
	if err := cache.Write(ctx, "double_q", `"this is a quoted string"`, "file_kp"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "single_q", `'this is a quoted string'`, "file_kp"); err != nil {
		t.Fatal(err)
	}
	if v, _, _ := cache.Read(ctx, "double_q", "file_kp"); v != `"this is a quoted string"` {
		t.Fatalf("double quote mismatch: %q", v)
	}
	if v, _, _ := cache.Read(ctx, "single_q", "file_kp"); v != `'this is a quoted string'` {
		t.Fatalf("single quote mismatch: %q", v)
	}

	// Auto-create non-existent directory regardless of debug mode.
	autoDir := filepath.Join(t.TempDir(), "nested", "autocreate")
	if err := cache.SetConfig("file_auto", map[string]any{"engine": "File", "path": autoDir}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := cache.Read(ctx, "Test", "file_auto"); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(autoDir); err != nil || !info.IsDir() {
		t.Fatalf("expected autoDir to be created: %v", err)
	}
}

// FileEngine applies the configured permission mask to newly created cache
// files, Clear deletes only files matching its prefix inside its configured
// path, and Add/Increment/Decrement match CakePHP semantics.
// Ports: Cache/Engine/FileEngineTest::testMaskSetting, Cache/Engine/FileEngineTest::testClear, Cache/Engine/FileEngineTest::testClearWithPrefixes, Cache/Engine/FileEngineTest::testClearWithGroups, Cache/Engine/FileEngineTest::testClearWithNoKeys, Cache/Engine/FileEngineTest::testClearIsRestrictedToConfiguredPath
func TestFileEngineMaskAndClear(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()

	// Mask setting (POSIX permissions).
	if runtime.GOOS != "windows" {
		for _, tc := range []struct {
			mask     int
			wantPerm os.FileMode
		}{
			{0, 0o664},
			{0o666, 0o666},
			{0o644, 0o644},
			{0o640, 0o640},
		} {
			d := t.TempDir()
			cfg := map[string]any{"engine": "File", "path": d}
			if tc.mask != 0 {
				cfg["mask"] = tc.mask
			}
			cache.Drop("mask_test")
			if err := cache.SetConfig("mask_test", cfg); err != nil {
				t.Fatal(err)
			}
			if err := cache.Write(ctx, "masking_test", "content", "mask_test"); err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(filepath.Join(d, "cake_masking_test"))
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != tc.wantPerm {
				t.Fatalf("mask %#o: got perm %#o, want %#o", tc.mask, got, tc.wantPerm)
			}
		}
	}

	// Clear with duration=0 removes all engine files.
	clearDir := t.TempDir()
	if err := cache.SetConfig("file_clear", map[string]any{"className": "File", "path": clearDir, "duration": 0}); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"s1", "s2", "s3"} {
		if err := cache.Write(ctx, k, "data", "file_clear"); err != nil {
			t.Fatal(err)
		}
	}
	if err := cache.Clear(ctx, "file_clear"); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"s1", "s2", "s3"} {
		if _, err := os.Stat(filepath.Join(clearDir, "cake_"+k)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("file %s should be removed by Clear", k)
		}
	}

	// Clear respects prefix isolation.
	sharedDir := t.TempDir()
	f1, err := cache.NewFileEngine(cache.FileOptions{Path: sharedDir, Prefix: "prefix_one_"})
	if err != nil {
		t.Fatal(err)
	}
	f2, err := cache.NewFileEngine(cache.FileOptions{Path: sharedDir, Prefix: "prefix_two_"})
	if err != nil {
		t.Fatal(err)
	}
	if err := f1.Set(ctx, "k1", "one", 0); err != nil {
		t.Fatal(err)
	}
	if err := f2.Set(ctx, "k2", "two", 0); err != nil {
		t.Fatal(err)
	}
	if err := f1.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := f2.Get(ctx, "k2"); !ok || v != "two" {
		t.Fatalf("prefix_two should remain intact after clearing prefix_one: %v %v", v, ok)
	}

	// Clear with groups and clear with no keys.
	fg, err := cache.NewFileEngine(cache.FileOptions{Path: t.TempDir(), Prefix: "cake_test_", Groups: []string{"short", "round"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := fg.Clear(ctx); err != nil {
		t.Fatalf("Clear with no keys failed: %v", err)
	}
	if err := fg.Set(ctx, "k", "it works", 0); err != nil {
		t.Fatal(err)
	}
	if err := fg.Clear(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := fg.Get(ctx, "k"); ok {
		t.Fatal("grouped key should be removed by Clear")
	}

	// Clear is strictly restricted to the configured path (parent files untouched).
	parent := t.TempDir()
	unrelated := filepath.Join(parent, "unrelated_file")
	if err := os.WriteFile(unrelated, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(parent, "tests")
	if err := cache.SetConfig("file_restricted", map[string]any{"className": "File", "path": sub, "prefix": ""}); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "key", "data", "file_restricted"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Clear(ctx, "file_restricted"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(sub, "key")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("cache file should be removed")
	}
	if _, err := os.Stat(unrelated); err != nil {
		t.Fatalf("unrelated parent file must remain untouched: %v", err)
	}
}

// FileEngine isolates grouped files in subdirectories, supports group delete
// and prefix-scoped ClearGroup (including empty prefix), handles repeat writes
// after clears, supports atomic Add, and rejects Increment/Decrement.
// Ports: Cache/Engine/FileEngineTest::testGroupsReadWrite, Cache/Engine/FileEngineTest::testClearingWithRepeatWrites, Cache/Engine/FileEngineTest::testGroupDelete, Cache/Engine/FileEngineTest::testGroupClear, Cache/Engine/FileEngineTest::testGroupClearNoPrefix, Cache/Engine/FileEngineTest::testAdd
func TestFileEngineGroupsAndAdd(t *testing.T) {
	cleanCache(t)
	ctx := context.Background()
	dir := t.TempDir()

	if err := cache.SetConfig("fg1", map[string]any{
		"engine":   "File",
		"path":     dir,
		"duration": 3600,
		"groups":   []string{"group_a", "group_b"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("fg2", map[string]any{
		"engine":   "File",
		"path":     dir,
		"duration": 3600,
		"groups":   []string{"group_b"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.SetConfig("fg3", map[string]any{
		"engine":   "File",
		"path":     dir,
		"duration": 3600,
		"groups":   []string{"group_b"},
		"prefix":   "leading_",
	}); err != nil {
		t.Fatal(err)
	}

	// Groups read/write.
	if err := cache.Write(ctx, "k1", "value", "fg1"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "k1", "fg1"); !ok || v != "value" {
		t.Fatalf("fg1 read: %v %v", v, ok)
	}

	// Group delete.
	if deleted, err := cache.Delete(ctx, "k1", "fg1"); err != nil || !deleted {
		t.Fatalf("fg1 delete: %v %v", deleted, err)
	}
	if _, ok, _ := cache.Read(ctx, "k1", "fg1"); ok {
		t.Fatal("deleted grouped key should miss")
	}

	// Prefix-scoped ClearGroup: fg1 and fg2 share default prefix "cake_", fg3 has "leading_".
	if err := cache.Write(ctx, "k1", "v1", "fg1"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "k2", "v2", "fg2"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "k3", "v3", "fg3"); err != nil {
		t.Fatal(err)
	}
	if err := cache.ClearGroup(ctx, "group_b", "fg1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "k1", "fg1"); ok {
		t.Fatal("fg1 should be cleared")
	}
	if _, ok, _ := cache.Read(ctx, "k2", "fg2"); ok {
		t.Fatal("fg2 should be cleared")
	}
	if v, ok, _ := cache.Read(ctx, "k3", "fg3"); !ok || v != "v3" {
		t.Fatalf("fg3 (different prefix) should survive: %v %v", v, ok)
	}

	// Repeat writes after delete and clearGroup.
	if err := cache.Write(ctx, "user", "rchavik", "fg1"); err != nil {
		t.Fatal(err)
	}
	if _, err := cache.Delete(ctx, "user", "fg1"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "user", "ADmad", "fg1"); err != nil {
		t.Fatal(err)
	}
	if err := cache.ClearGroup(ctx, "group_a", "fg1"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "user", "fg1"); ok {
		t.Fatal("user should be cleared after ClearGroup")
	}
	if err := cache.Write(ctx, "user", "markstory", "fg1"); err != nil {
		t.Fatal(err)
	}
	if v, ok, _ := cache.Read(ctx, "user", "fg1"); !ok || v != "markstory" {
		t.Fatalf("repeat write after ClearGroup: %v %v", v, ok)
	}

	// ClearGroup with empty prefix.
	noPrefDir := t.TempDir()
	if err := cache.SetConfig("fg_noprefix", map[string]any{
		"className": "File",
		"path":      noPrefDir,
		"prefix":    "",
		"groups":    []string{"group_a", "group_b"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "key_1", "value", "fg_noprefix"); err != nil {
		t.Fatal(err)
	}
	if err := cache.Write(ctx, "key_2", "value", "fg_noprefix"); err != nil {
		t.Fatal(err)
	}
	if err := cache.ClearGroup(ctx, "group_a", "fg_noprefix"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := cache.Read(ctx, "key_1", "fg_noprefix"); ok {
		t.Fatal("key_1 should be cleared with empty prefix")
	}
	if _, ok, _ := cache.Read(ctx, "key_2", "fg_noprefix"); ok {
		t.Fatal("key_2 should be cleared with empty prefix")
	}

	// Add inserts only if absent.
	if added, err := cache.Add(ctx, "test_add_key", "test data", "fg1"); err != nil || !added {
		t.Fatalf("first Add: %v %v", added, err)
	}
	if added, err := cache.Add(ctx, "test_add_key", "test data 2", "fg1"); err != nil || added {
		t.Fatalf("second Add: %v %v", added, err)
	}
	if v, ok, _ := cache.Read(ctx, "test_add_key", "fg1"); !ok || v != "test data" {
		t.Fatalf("Add preserved value: %v %v", v, ok)
	}

	// Increment and Decrement are unsupported on FileEngine.
	if _, err := cache.Increment(ctx, "counter", 1, "fg1"); !errors.Is(err, cache.ErrUnsupported) {
		t.Fatalf("FileEngine Increment: got %v, want ErrUnsupported", err)
	}
	if _, err := cache.Decrement(ctx, "counter", 1, "fg1"); !errors.Is(err, cache.ErrUnsupported) {
		t.Fatalf("FileEngine Decrement: got %v, want ErrUnsupported", err)
	}
}
