package view_test

import (
	"context"
	"fmt"
	"html/template"
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/view"
)

type slotDemoPlugin struct {
	*core.BasePlugin
	fsys fs.FS
}

func (p *slotDemoPlugin) Templates() fs.FS { return p.fsys }

func (p *slotDemoPlugin) Cells(t *view.Templates) {
	t.RegisterCell("Demo.Widget", func() view.CellInterface {
		c := view.NewCell("Widget")
		c.SetAction("display", func(_ context.Context, c *view.Cell, args []any, _ map[string]any) error {
			label := "default"
			if len(args) > 0 {
				label = fmt.Sprint(args[0])
			}
			c.Set("label", label)
			return nil
		})
		c.SetAction("compact", func(_ context.Context, c *view.Cell, args []any, _ map[string]any) error {
			label := "compact"
			if len(args) > 0 {
				label = fmt.Sprint(args[0])
			}
			c.Set("label", "compact:"+label)
			return nil
		})
		return c
	})
}

func (p *slotDemoPlugin) Slots(t *view.Templates) {
	t.RegisterSlot("page.sidebar", view.SlotContribution{
		Priority: 20,
		Cell:     "Demo.Widget",
	})
	t.RegisterSlot("page.sidebar", view.SlotContribution{
		Priority: 10,
		Render: func(_ context.Context, _ *view.View, args ...any) (template.HTML, error) {
			return template.HTML(fmt.Sprintf("<div class=\"inline\">first:%v</div>", args[0])), nil
		},
	})
	t.RegisterSlot("page.sidebar", view.SlotContribution{
		Priority: 10,
		Cell:     "Demo.Widget",
		Action:   "compact",
	})
}

func TestSlotsPriorityCellInlineAndEmpty(t *testing.T) {
	ctx := context.Background()

	pluginFS := fstest.MapFS{
		"cell/Widget/display.html": {Data: []byte(`<div class="cell">{{.label}}</div>`)},
		"cell/Widget/compact.html": {Data: []byte(`<div class="cell-compact">{{.label}}</div>`)},
	}
	appFS := fstest.MapFS{
		"layout/default.html": {Data: []byte(`{{fetch "content"}}`)},
		"Pages/show.html": {Data: []byte(`
{{- if hasSlot "empty.slot"}}<aside class="should-not-render">{{slot "empty.slot"}}</aside>{{end -}}
<div class="empty-inline">{{slot "empty.slot" "ignored"}}</div>
{{- if hasSlot "page.sidebar"}}<aside class="sidebar">{{slot "page.sidebar" .subject}}</aside>{{end -}}
`)},
	}

	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(&slotDemoPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Demo"}),
		fsys:       pluginFS,
	}); err != nil {
		t.Fatal(err)
	}

	tmpls := view.NewTemplates(appFS, false)
	view.PluginTemplates(plugins, tmpls)

	v := view.NewBuilder().
		SetTemplatePath("Pages").
		SetTemplate("show").
		SetVar("subject", "deal-42").
		Build(tmpls, nil)

	out, err := v.Render(ctx)
	if err != nil {
		t.Fatalf("Render: %v", err)
	}

	if strings.Contains(out, "should-not-render") {
		t.Errorf("empty slot wrapper rendered unexpectedly:\n%s", out)
	}
	if !strings.Contains(out, `<div class="empty-inline"></div>`) {
		t.Errorf("empty slot should render empty HTML:\n%s", out)
	}

	// Verify exact priority + tie-break order:
	// Priority 10 (inline) -> Priority 10 (compact cell, registered second) -> Priority 20 (display cell).
	wantSidebar := `<aside class="sidebar"><div class="inline">first:deal-42</div><div class="cell-compact">compact:deal-42</div><div class="cell">deal-42</div></aside>`
	if !strings.Contains(out, wantSidebar) {
		t.Errorf("sidebar mismatch:\ngot:  %s\nwant: %s", out, wantSidebar)
	}
}
