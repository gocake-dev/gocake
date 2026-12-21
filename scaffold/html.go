package scaffold

import (
	"context"
	"embed"
	"io/fs"

	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"
)

//go:embed templates
var embedded embed.FS

// Templates are the scaffold's own page templates: Scaffolds/index.html,
// Scaffolds/form.html (add and edit) and Scaffolds/view.html. The
// package adds them to the view's core templates when it is imported.
var Templates fs.FS = mustSub(embedded, "templates")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

func init() { view.AddCoreTemplates(Templates) }

// autoRender renders the page when a hook that took over the request
// neither rendered nor redirected, as CakePHP 2's dispatcher rendered a
// controller whose autoRender was still on with the ScaffoldView: the
// controller's own template for the action when it has one (or the one
// the hook chose), otherwise the scaffold's page, the form (of entity,
// or an empty one) for add and edit.
func (s *Scaffold[E]) autoRender(ctx context.Context, r *request, entity *E) error {
	if !r.c.IsAutoRenderEnabled() {
		return nil
	}
	if r.ownTemplate() {
		return r.c.Render(ctx, "")
	}
	switch r.action {
	case "add", "edit":
		if entity == nil {
			entity = new(E)
		}
		return s.form(ctx, r, entity)
	}
	return s.render(ctx, r, r.action)
}

// ownTemplate reports whether the controller has a template of its own
// for the request: one a hook chose, or <TemplatePath>/<action> under the
// action's requested name.
func (r *request) ownTemplate() bool {
	b := r.c.ViewBuilder()
	if b.Template() != "" {
		return true
	}
	templates := r.c.Templates()
	if templates == nil {
		return false
	}
	path := b.TemplatePath()
	if path == "" {
		path = r.c.TemplatePath()
	}
	return templates.HasTemplateFor(b.Theme(), b.Plugin(), path+"/"+r.requested)
}

// scaffoldPageTitle builds a clean page title for a scaffold action:
// "Companies" for index, "View Company" for view, and "<Action> Company"
// for add, edit, delete or alias actions ("Update Scaffold Mock").
func scaffoldPageTitle(requested, action, singularHuman, pluralTitle string) string {
	switch action {
	case "index":
		return pluralTitle
	case "view":
		return "View " + singularHuman
	default:
		return utility.Humanize(requested, "_") + " " + singularHuman
	}
}

// setEntity sets the entity under singularVar and as scaffoldRecord.
func (s *Scaffold[E]) setEntity(r *request, entity *E) error {
	rec, err := s.record(r, entity)
	if err != nil {
		return err
	}
	if r.action == "view" && len(r.customDefs) > 0 {
		expandCustomFieldsOnView(&rec, r.customCol, r.customDefs, entity)
	}
	r.c.Set(utility.Variable(utility.Singularize(s.table.Alias())), entity)
	r.c.Set("scaffoldRecord", rec)
	return nil
}

// render renders the page's template with the HTML view, whatever view
// class the controller chose (CakePHP 2 switched the controller to the
// ScaffoldView): the first of <TemplatePath>/scaffold.<page> and
// Scaffolds/<page> that exists, in the application's templates or the
// core ones, as ScaffoldView::_getViewFileName; the error page falls back
// to Errors/scaffold_error.
func (s *Scaffold[E]) render(ctx context.Context, r *request, page string) error {
	templates := r.c.Templates()
	if templates == nil {
		return view.ErrNoTemplates
	}
	candidates := []string{r.c.TemplatePath() + "/scaffold." + page, "Scaffolds/" + page}
	if page == "error" {
		candidates = append(candidates, "Errors/scaffold_error")
	}
	b := r.c.ViewBuilder()
	theme, plugin := b.Theme(), b.Plugin()
	for _, name := range candidates {
		if templates.HasTemplateFor(theme, plugin, name) {
			b.SetClass(view.HTMLView)
			return r.c.Render(ctx, "/"+name)
		}
	}
	return &view.MissingTemplateError{File: candidates[0] + view.Ext}
}
