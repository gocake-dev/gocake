package settings

import (
	"context"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

func TestLoadPlugins(t *testing.T) {
	dir := t.TempDir()
	config := core.NewConfigure()
	for key, value := range map[string]any{"debug": true, "App.paths.plugins": []any{dir}} {
		if err := config.Write(key, value); err != nil {
			t.Fatal(err)
		}
	}

	// DebugKit is not installed: it is skipped.
	plugins := core.NewPluginCollection(config)
	if err := LoadPlugins(plugins); err != nil {
		t.Fatal(err)
	}
	if got := plugins.Loaded(); !slices.Equal(got, []string{"Audit"}) {
		t.Errorf("Loaded = %v", got)
	}
	audit, err := plugins.Get("Audit")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := audit.(*AuditPlugin); !ok || audit.IsEnabled(core.HookRoutes) || !audit.IsEnabled(core.HookMiddleware) {
		t.Errorf("Audit = %T, routes %v", audit, audit.IsEnabled(core.HookRoutes))
	}

	// Installed, it is a plugin of its directory.
	if err := os.MkdirAll(filepath.Join(dir, "DebugKit", "config"), 0o750); err != nil {
		t.Fatal(err)
	}
	plugins = core.NewPluginCollection(config)
	if err := LoadPlugins(plugins); err != nil {
		t.Fatal(err)
	}
	kit, err := plugins.Get("DebugKit")
	if err != nil || kit.ConfigPath() != filepath.Join(dir, "DebugKit", "config") {
		t.Errorf("DebugKit: %v", err)
	}

	// Not in debug mode, it is not loaded at all.
	if err := config.Write("debug", false); err != nil {
		t.Fatal(err)
	}
	plugins = core.NewPluginCollection(config)
	if err := LoadPlugins(plugins); err != nil || plugins.Has("DebugKit") {
		t.Errorf("without debug: %v, %v", err, plugins.Loaded())
	}
}

func TestAuditPluginHooks(t *testing.T) {
	t.Cleanup(func() {
		if err := core.AppConfig().Delete("Audit"); err != nil {
			t.Error(err)
		}
	})
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := LoadPlugins(plugins); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Bootstrap(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := core.AppConfig().Read("Audit.header"); got != "X-Audited" {
		t.Fatalf("Audit.header = %v after the bootstrap", got)
	}

	queue := cakehttp.PluginMiddleware(plugins, cakehttp.NewMiddlewareQueue())
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "/", nil))
	resp, err := queue.Run(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Header().Get("X-Audited"); got != "yes" {
		t.Errorf("X-Audited = %q, want the plugin's middleware to mark the response", got)
	}
}

func TestPluginReport(t *testing.T) {
	file := filepath.Join(t.TempDir(), core.DefaultInstallerFile)
	if err := os.WriteFile(file, []byte(`{"plugins": {"Audit": "/srv/audit", "Extra": "/srv/extra"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := PluginReport(core.NewConfigure(), file)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Audit: loaded from /srv/audit", "Extra: installed, not loaded", "DebugKit: loaded, not installed"}
	if !slices.Equal(got, want) {
		t.Errorf("PluginReport = %q", got)
	}
}
