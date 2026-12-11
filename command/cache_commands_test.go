package command_test

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

type cacheApp struct{}

func (cacheApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("cache list", &command.CacheListCommand{}).
		Add("cache clear", &command.CacheClearCommand{}).
		Add("cache clear_all", &command.CacheClearallCommand{}).
		Add("cache clear_group", &command.CacheClearGroupCommand{})
}

func setupTestCaches(t *testing.T) {
	t.Helper()
	names := []string{"test", "test2", "_cake_translations_", "_cake_model_"}
	for _, n := range names {
		cache.Drop(n)
	}
	dir := t.TempDir()
	for _, cfg := range []struct {
		name   string
		prefix string
		groups []string
	}{
		{"test", "test_", []string{"test_group"}},
		{"test2", "test2_", []string{"test_group"}},
		{"_cake_translations_", "trans_", nil},
		{"_cake_model_", "model_", nil},
	} {
		if err := cache.SetConfig(cfg.name, map[string]any{
			"engine": "File",
			"path":   dir,
			"prefix": cfg.prefix,
			"groups": cfg.groups,
		}); err != nil {
			t.Fatalf("SetConfig(%s): %v", cfg.name, err)
		}
	}
	t.Cleanup(func() {
		for _, n := range names {
			cache.Drop(n)
		}
	})
}

func execCache(t *testing.T, argv ...string) (int, string, string) {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())
	code, err := console.NewCommandRunner(cacheApp{}, "cake").Run(context.Background(), append([]string{"cake"}, argv...), io)
	if err != nil {
		t.Fatalf("Run(%v): %v", argv, err)
	}
	return code, out.Output(), errOut.Output()
}

// Ports: Command/CacheCommandsTest::testClearHelp, Command/CacheCommandsTest::testClearAllHelp, Command/CacheCommandsTest::testListHelp, Command/CacheCommandsTest::testList
func TestCacheCommandsListAndHelp(t *testing.T) {
	setupTestCaches(t)

	code, out, _ := execCache(t, "cache", "clear", "-h")
	if code != console.CodeSuccess || !strings.Contains(out, "engine to clear") {
		t.Fatalf("cache clear -h = %d, out=%q", code, out)
	}

	code, out, _ = execCache(t, "cache", "clear_all", "-h")
	if code != console.CodeSuccess || !strings.Contains(out, "Clear all") {
		t.Fatalf("cache clear_all -h = %d, out=%q", code, out)
	}

	code, out, _ = execCache(t, "cache", "list", "-h")
	if code != console.CodeSuccess || !strings.Contains(out, "Show a list") {
		t.Fatalf("cache list -h = %d, out=%q", code, out)
	}

	code, out, _ = execCache(t, "cache", "list")
	if code != console.CodeSuccess {
		t.Fatalf("cache list = %d", code)
	}
	for _, want := range []string{"- test", "- _cake_translations_", "- _cake_model_"} {
		if !strings.Contains(out, want) {
			t.Errorf("cache list missing %q:\n%s", want, out)
		}
	}
}

// Ports: Command/CacheCommandsTest::testClearInvalidPrefix, Command/CacheCommandsTest::testClearValidPrefix, Command/CacheCommandsTest::testClearIgnoresOtherCaches, Command/CacheCommandsTest::testClearAll
func TestCacheCommandsClear(t *testing.T) {
	setupTestCaches(t)
	ctx := context.Background()

	// Invalid prefix
	code, _, errOut := execCache(t, "cache", "clear", "foo")
	if code != console.CodeError || !strings.Contains(errOut, "the `foo` cache configuration does not exist") {
		t.Fatalf("clear foo = %d, err=%q", code, errOut)
	}

	// Valid prefix
	if _, err := cache.Add(ctx, "key", "value", "test"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	code, _, _ = execCache(t, "cache", "clear", "test")
	if code != console.CodeSuccess {
		t.Fatalf("clear test = %d", code)
	}
	if _, ok, _ := cache.Read(ctx, "key", "test"); ok {
		t.Fatal("expected key to be cleared from test cache")
	}

	// Ignores other caches
	if _, err := cache.Add(ctx, "key", "value", "test"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	code, _, _ = execCache(t, "cache", "clear", "_cake_translations_")
	if code != console.CodeSuccess {
		t.Fatalf("clear _cake_translations_ = %d", code)
	}
	if val, ok, _ := cache.Read(ctx, "key", "test"); !ok || val != "value" {
		t.Fatalf("test cache affected: val=%v ok=%v", val, ok)
	}

	// Clear all
	if _, err := cache.Add(ctx, "key", "value3", "_cake_translations_"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	code, _, _ = execCache(t, "cache", "clear_all")
	if code != console.CodeSuccess {
		t.Fatalf("clear_all = %d", code)
	}
	if _, ok, _ := cache.Read(ctx, "key", "test"); ok {
		t.Fatal("expected test cache to be cleared")
	}
	if _, ok, _ := cache.Read(ctx, "key", "_cake_translations_"); ok {
		t.Fatal("expected _cake_translations_ cache to be cleared")
	}
}

// Ports: Command/CacheCommandsTest::testClearGroup, Command/CacheCommandsTest::testClearGroupWithConfig, Command/CacheCommandsTest::testClearGroupInvalidConfig, Command/CacheCommandsTest::testClearInvalidGroup
func TestCacheCommandsClearGroup(t *testing.T) {
	setupTestCaches(t)
	ctx := context.Background()

	// Clear group across all configs
	_, _ = cache.Add(ctx, "key", "value1", "test")
	_, _ = cache.Add(ctx, "key", "value1", "test2")
	code, _, errOut := execCache(t, "cache", "clear_group", "test_group")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("clear_group = %d, err=%q", code, errOut)
	}
	if _, ok, _ := cache.Read(ctx, "key", "test"); ok {
		t.Fatal("expected test cache key to be cleared by group")
	}
	if _, ok, _ := cache.Read(ctx, "key", "test2"); ok {
		t.Fatal("expected test2 cache key to be cleared by group")
	}

	// Clear group with specific config
	_, _ = cache.Add(ctx, "key", "value1", "test")
	code, _, errOut = execCache(t, "cache", "clear_group", "test_group", "test")
	if code != console.CodeSuccess || errOut != "" {
		t.Fatalf("clear_group test = %d, err=%q", code, errOut)
	}
	if _, ok, _ := cache.Read(ctx, "key", "test"); ok {
		t.Fatal("expected test cache key to be cleared")
	}

	// Invalid config
	code, _, errOut = execCache(t, "cache", "clear_group", "test_group", "does_not_exist")
	if code != console.CodeError || !strings.Contains(errOut, `Cache config "does_not_exist" not found`) {
		t.Fatalf("clear_group invalid config = %d, err=%q", code, errOut)
	}

	// Invalid group
	code, _, errOut = execCache(t, "cache", "clear_group", "does_not_exist")
	if code != console.CodeError || !strings.Contains(errOut, `Cache group "does_not_exist" not found`) {
		t.Fatalf("clear_group invalid group = %d, err=%q", code, errOut)
	}
}
