package view_test

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/view"
)

type testTemplatesPlugin struct {
	*core.BasePlugin
	fsys        fs.FS
	cellsCalled bool
}

func (p *testTemplatesPlugin) Templates() fs.FS { return p.fsys }

func (p *testTemplatesPlugin) Cells(t *view.Templates) {
	p.cellsCalled = true
	t.RegisterCell(p.Name()+".Badge", func() view.CellInterface {
		c := view.NewCell("Badge")
		c.SetAction("display", func(_ context.Context, c *view.Cell, _ []any, _ map[string]any) error {
			c.Set("label", "from-plugin-cell")
			return nil
		})
		return c
	})
}

func TestPluginTemplatesAndAppOverride(t *testing.T) {
	ctx := context.Background()

	pluginFS := fstest.MapFS{
		"Pages/hello.html":        {Data: []byte(`<p>plugin default</p>`)},
		"Pages/overridden.html":   {Data: []byte(`<p>plugin original</p>`)},
		"cell/Badge/display.html": {Data: []byte(`<span>{{.label}}</span>`)},
	}
	appFS := fstest.MapFS{
		"layout/default.html":                  {Data: []byte(`{{fetch "content"}}`)},
		"plugin/Billing/Pages/overridden.html": {Data: []byte(`<p>app override wins</p>`)},
	}

	plugins := core.NewPluginCollection(core.NewConfigure())
	billing := &testTemplatesPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Billing"}),
		fsys:       pluginFS,
	}
	disabled := &testTemplatesPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{
			Name:  "Disabled",
			Hooks: map[core.Hook]bool{core.HookTemplates: false},
		}),
		fsys: fstest.MapFS{"Pages/secret.html": {Data: []byte(`<p>nope</p>`)}},
	}
	if err := plugins.Add(billing); err != nil {
		t.Fatal(err)
	}
	if err := plugins.Add(disabled); err != nil {
		t.Fatal(err)
	}

	tmpls := view.NewTemplates(appFS, false)
	view.PluginTemplates(plugins, tmpls)

	if !billing.cellsCalled {
		t.Fatal("expected CellsPlugin hook to run")
	}
	if disabled.cellsCalled {
		t.Fatal("disabled plugin should not run CellsPlugin hook")
	}
	if tmpls.HasTemplateFor("", "Disabled", "Pages/secret") {
		t.Fatal("disabled plugin templates should not be registered")
	}

	// Render plugin default template.
	v := view.NewBuilder().SetPlugin("Billing").SetTemplatePath("Pages").SetTemplate("hello").Build(tmpls, nil)
	out, err := v.Render(ctx)
	if err != nil {
		t.Fatalf("render plugin default: %v", err)
	}
	if !strings.Contains(out, "<p>plugin default</p>") {
		t.Errorf("got %q, want plugin default", out)
	}

	// App override under templates/plugin/Billing/... must win.
	v2 := view.NewBuilder().SetPlugin("Billing").SetTemplatePath("Pages").SetTemplate("overridden").Build(tmpls, nil)
	out2, err := v2.Render(ctx)
	if err != nil {
		t.Fatalf("render overridden: %v", err)
	}
	if !strings.Contains(out2, "<p>app override wins</p>") {
		t.Errorf("got %q, want app override wins", out2)
	}
}
