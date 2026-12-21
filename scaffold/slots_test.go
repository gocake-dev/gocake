package scaffold_test

import (
	"context"
	"fmt"
	"html/template"
	"net/http"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

type notesSlotPlugin struct {
	*core.BasePlugin
}

func (p *notesSlotPlugin) Slots(t *view.Templates) {
	t.RegisterSlot("scaffold_flags.view.sidebar", view.SlotContribution{
		Priority: 10,
		Render: func(_ context.Context, _ *view.View, args ...any) (template.HTML, error) {
			if len(args) > 0 {
				if f, ok := args[0].(*ScaffoldFlag); ok && f != nil {
					return template.HTML(fmt.Sprintf(`<div class="card plugin-notes">Notes for %s</div>`, template.HTMLEscapeString(f.Title))), nil
				}
			}
			return `<div class="card plugin-notes">Notes</div>`, nil
		},
	})
	t.RegisterSlot("scaffold.view.after_details", view.SlotContribution{
		Priority: 10,
		Render: func(_ context.Context, _ *view.View, _ ...any) (template.HTML, error) {
			return `<section class="plugin-audit">Audit Trail</section>`, nil
		},
	})
	t.RegisterSlot("scaffold.index.actions", view.SlotContribution{
		Priority: 5,
		Render: func(_ context.Context, _ *view.View, _ ...any) (template.HTML, error) {
			return `<a class="btn btn-outline-info" href="/sync">Sync</a>`, nil
		},
	})
	t.RegisterSlot("scaffold_flags.form.after_fields", view.SlotContribution{
		Priority: 5,
		Render: func(_ context.Context, _ *view.View, _ ...any) (template.HTML, error) {
			return `<div class="plugin-form-hint">Extra plugin fields</div>`, nil
		},
	})
}

func TestScaffoldPluginSlotsZeroTemplateOverride(t *testing.T) {
	table := flagFixture(t)
	s := newSiteWith(t, nil, func() controller.Controller {
		return &scaffoldFlagController{Scaffold: opened(t, table, scaffold.New(table))}
	})

	// Before registering slots, view.html has no sidebar wrapper.
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(resp.Body()), "scaffold-sidebar") {
		t.Fatalf("expected no sidebar wrapper when no sidebar slot is registered:\n%s", resp.Body())
	}

	// Register plugin slots via view.PluginTemplates with zero template overrides.
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(&notesSlotPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "Notes"}),
	}); err != nil {
		t.Fatal(err)
	}
	view.PluginTemplates(plugins, s.templates)

	// View page now renders sidebar + after_details with entity context.
	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	viewBody := string(resp.Body())
	for _, want := range []string{
		`class="col-lg-4 scaffold-sidebar"`,
		`<div class="card plugin-notes">Notes for First</div>`,
		`<section class="plugin-audit">Audit Trail</section>`,
	} {
		if !strings.Contains(viewBody, want) {
			t.Errorf("view.html missing %s:\n%s", want, viewBody)
		}
	}

	// Index page renders index.actions slot.
	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Body()), `<a class="btn btn-outline-info" href="/sync">Sync</a>`) {
		t.Errorf("index.html missing index.actions slot:\n%s", resp.Body())
	}

	// Form page renders form.after_fields slot.
	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock/add", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Body()), `<div class="plugin-form-hint">Extra plugin fields</div>`) {
		t.Errorf("form.html missing form.after_fields slot:\n%s", resp.Body())
	}
}
