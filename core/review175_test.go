package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Review 175: a DSN error is logged at startup, so it must not quote the
// password, whatever characters the password holds (generated base64
// passwords hold "/") and whether it is in the user-info or the query.
func TestParseDSNErrorHidesPasswordWithSeparators(t *testing.T) {
	cases := map[string]string{
		"slash in password, bad port":   "mysql://app:s3cr/t@db:70000/blog",
		"query and hash in password":    "mysql://app:a?b#c@db:70000/blog",
		"slash in password, bad escape": "mysql://app:s3cr/t@db/blog?x=%zz",
		"password list in the query":    "mysql://db/blog?password[]=s3cr/t&x=%zz",
		"password key in the query":     "mysql://db/blog?password[k]=s3cr/t&x=%zz",
	}
	for name, dsn := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseDSN(dsn, nil)
			if !errors.Is(err, ErrInvalidDSN) {
				t.Fatalf("ParseDSN(%q) error = %v, want ErrInvalidDSN", dsn, err)
			}
			for _, secret := range []string{"s3cr", "a?b#c"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("error %q quotes the password", err)
				}
			}
			if !strings.Contains(err.Error(), "*****") {
				t.Fatalf("error %q does not mark the hidden password", err)
			}
		})
	}
}

// REV-67: InstanceConfig.Config returns a deep copy and SetConfig/MergeConfig
// deep-copy caller maps so a frozen config cannot be mutated through either.
func TestInstanceConfigFreezeIsolation(t *testing.T) {
	ic := NewInstanceConfig(map[string]any{"a": map[string]any{"k": "v"}})
	callerMap := map[string]any{"inner": "orig"}
	if err := ic.SetConfig("b", callerMap); err != nil {
		t.Fatal(err)
	}
	mergeMap := map[string]any{"c": map[string]any{"nested": "v1"}}
	if err := ic.MergeConfig(mergeMap); err != nil {
		t.Fatal(err)
	}
	ic.Freeze()

	// Mutating caller maps after Freeze must not change ic.
	callerMap["inner"] = "mutated"
	mergeMap["c"].(map[string]any)["nested"] = "mutated"

	// Mutating the map returned by Config() must not change ic.
	got := ic.Config()
	got["a"].(map[string]any)["k"] = "mutated"
	got["extra"] = "injected"

	if ic.GetConfig("a.k") != "v" {
		t.Errorf("a.k = %v, want v", ic.GetConfig("a.k"))
	}
	if ic.GetConfig("b.inner") != "orig" {
		t.Errorf("b.inner = %v, want orig", ic.GetConfig("b.inner"))
	}
	if ic.GetConfig("c.nested") != "v1" {
		t.Errorf("c.nested = %v, want v1", ic.GetConfig("c.nested"))
	}
	if ic.GetConfig("extra") != nil {
		t.Errorf("extra = %v, want nil", ic.GetConfig("extra"))
	}
}

// REV-67: LoadInstallerConfig checks and writes "plugins" atomically under one
// lock so a concurrent Write("plugins.X") is never lost.
func TestLoadInstallerConfigConcurrentWriteNotLost(t *testing.T) {
	dir := t.TempDir()
	installerFile := filepath.Join(dir, "plugins.json")
	if err := os.WriteFile(installerFile, []byte(`{"plugins":{"FromFile":"/tmp/fromfile"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 30 {
		cfg := NewConfigure()
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			if err := LoadInstallerConfig(cfg, installerFile); err != nil {
				t.Errorf("LoadInstallerConfig: %v", err)
			}
		}()
		go func() {
			defer wg.Done()
			if err := cfg.Write("plugins.Manual", "/tmp/manual"); err != nil {
				t.Errorf("Write: %v", err)
			}
		}()
		wg.Wait()
		if got := cfg.Read("plugins.Manual"); got != "/tmp/manual" {
			t.Fatalf("concurrent Write(plugins.Manual) was lost: got %v", got)
		}
	}
}

// REV-67: PluginCollection.Get runs a registered factory at most once for a
// name even under concurrent Get calls.
func TestPluginCollectionGetConcurrentFactoryOnce(t *testing.T) {
	const name = "Rev67ConcurrentOncePlugin"
	var calls atomic.Int32
	RegisterPlugin(name, func(opts PluginOptions) Plugin {
		calls.Add(1)
		time.Sleep(5 * time.Millisecond)
		return NewBasePlugin(opts)
	})

	col := NewPluginCollection(NewConfigure())
	const workers = 16
	var wg sync.WaitGroup
	results := make([]Plugin, workers)
	wg.Add(workers)
	for i := range workers {
		go func(i int) {
			defer wg.Done()
			p, err := col.Get(name)
			if err != nil {
				t.Errorf("Get(%s): %v", name, err)
				return
			}
			results[i] = p
		}(i)
	}
	wg.Wait()
	if got := calls.Load(); got != 1 {
		t.Fatalf("factory ran %d times, want 1", got)
	}
	for i := 1; i < workers; i++ {
		if results[i] != results[0] {
			t.Fatalf("goroutine %d got different plugin instance", i)
		}
	}
}

// REV-67: Hooks() returns a fresh copy; ClassNames with nil Exists and
// PluginCollection.Add(nil) return false/error instead of panicking.
func TestHooksCopyAndNilGuards(t *testing.T) {
	h := Hooks()
	h[0] = "mutated"
	if got := Hooks()[0]; got != HookBootstrap {
		t.Errorf("Hooks()[0] = %q, want %q", got, HookBootstrap)
	}

	cn := ClassNames{Namespace: "App"}
	if got, ok := cn.ClassName("Posts", "Controller", "Controller"); ok || got != "" {
		t.Errorf("ClassNames with nil Exists returned (%q, %v), want (\"\", false)", got, ok)
	}

	col := NewPluginCollection(NewConfigure())
	if err := col.Add(nil); err == nil {
		t.Error("PluginCollection.Add(nil) = nil, want error")
	}
}

// REV-67: ParseDSN parse_str fixes (unclosed [, leading spaces, a[k]=1&a[]=2).
func TestParseDSNParseStrFidelity(t *testing.T) {
	got, err := ParseDSN("cache://?+lead=1&unclosed[x=2&a[k]=1&a[]=2", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got["lead"] != "1" {
		t.Errorf("leading space key: got %#v, want lead=1", got)
	}
	if got["unclosed_x"] != "2" {
		t.Errorf("unclosed [: got %#v, want unclosed_x=2", got)
	}
	wantA := map[string]any{"k": "1", "0": "2"}
	if !reflect.DeepEqual(got["a"], wantA) {
		t.Errorf("a = %#v, want %#v", got["a"], wantA)
	}
}

// REV-67: Env("REMOTE_ADDR") falls back to HTTP_PC_REMOTE_ADDR when both
// REMOTE_ADDR and SERVER_ADDR are unset.
func TestEnvRemoteAddrBothUnsetFallback(t *testing.T) {
	t.Setenv("REMOTE_ADDR", "")
	t.Setenv("SERVER_ADDR", "")
	_ = os.Unsetenv("REMOTE_ADDR")
	_ = os.Unsetenv("SERVER_ADDR")
	t.Setenv("HTTP_PC_REMOTE_ADDR", "203.0.113.5")

	got, ok := Env("REMOTE_ADDR")
	if !ok || got != "203.0.113.5" {
		t.Errorf("Env(REMOTE_ADDR) = (%q, %v), want (203.0.113.5, true)", got, ok)
	}
}

// REV-67: ConfigShallow renumbers existing integer keys and appends new ones
// in numeric order (array_merge); DeleteConfig of a dotted key holding nil
// leaves it (isset).
func TestInstanceConfigShallowAndDeleteNil(t *testing.T) {
	ic := NewInstanceConfig(map[string]any{"5": "a", "10": "b", "k": "orig"})
	if err := ic.ConfigShallow(map[string]any{"2": "c", "10": "d", "k": "new"}); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"0": "a", "1": "b", "2": "c", "3": "d", "k": "new"}
	if got := ic.Config(); !reflect.DeepEqual(got, want) {
		t.Errorf("ConfigShallow = %#v, want %#v", got, want)
	}

	ic2 := NewInstanceConfig(map[string]any{"nested": map[string]any{"x": nil, "y": "keep"}})
	if err := ic2.DeleteConfig("nested.x"); err != nil {
		t.Fatal(err)
	}
	nested := ic2.Config()["nested"].(map[string]any)
	if _, exists := nested["x"]; !exists {
		t.Error("DeleteConfig of dotted key holding nil removed it; PHP isset leaves it")
	}
}

// REV-67: a file-engine key ".foo" reads foo from the engine's dir.
func TestFileEngineLeadingDotKey(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "foo.json"), []byte(`{"ok":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := NewJSONConfig(dir).Read(context.Background(), ".foo")
	if err != nil {
		t.Fatalf("Read(.foo): %v", err)
	}
	if got["ok"] != true {
		t.Errorf("Read(.foo) = %#v, want ok=true", got)
	}
}

// REV-67: IniConfig.Dump rejects section names, keys, and values holding
// newline, ';' or '"' so a value cannot inject sections or comments.
func TestIniConfigDumpRejectsInjectionChars(t *testing.T) {
	engine := NewIniConfig(t.TempDir(), "")
	cases := []struct {
		name string
		data map[string]any
	}{
		{"newline in value", map[string]any{"App": map[string]any{"k": "v\n[Evil]\nadmin = true"}}},
		{"cr in value", map[string]any{"App": map[string]any{"k": "v\r[Evil]"}}},
		{"semicolon in value", map[string]any{"App": map[string]any{"k": "v ; comment"}}},
		{"quote in value", map[string]any{"App": map[string]any{"k": `v"q`}}},
		{"newline in key", map[string]any{"App": map[string]any{"a\nb": "v"}}},
		{"semicolon in key", map[string]any{"App": map[string]any{"a;b": "v"}}},
		{"newline in section", map[string]any{"App]\n[Evil": map[string]any{"k": "v"}}},
		{"quote in section", map[string]any{`App"`: map[string]any{"k": "v"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := engine.Dump(context.Background(), "out", tc.data); !errors.Is(err, ErrConfigFile) {
				t.Errorf("Dump(%s) = %v, want ErrConfigFile", tc.name, err)
			}
		})
	}
}
