package scaffold_test

import (
	"net/http"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

// The default index is a sortable table of the records with their
// belongsTo keys linked to the related record, and an actions menu with
// the add link and the list and add links of every associated
// controller, so that a scaffolded application is navigable at once.
//
// Ports: Scaffold/View/ScaffoldViewTest::testIndexScaffold
func TestIndexScaffold(t *testing.T) {
	s := newSite(t, associatedFixture(t), nil)
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		`<h1 class="mb-0">Scaffold Mock</h1>`, `<table class="table`,
		`<a href="/scaffold-users/view/1">mariano</a>`,
		`href="/scaffold-mock/add">New Scaffold Mock</a>`,
		`href="/scaffold-users">List Scaffold Users</a>`,
		`href="/scaffold-comments/add">New Scaffold Comment</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index should contain %q:\n%s", want, body)
		}
	}
}

// The default edit form posts to the action it was requested by, with a
// control per column chosen by its type: a select of the related users
// for the belongsTo key, a text input for a string, a textarea for text,
// and a delete button in a POST form of its own. gocake leaves the primary key out of the form (the
// URL carries it; specs/scaffold.md).
//
// Ports: Scaffold/View/ScaffoldViewTest::testEditScaffold
func TestEditScaffold(t *testing.T) {
	s := newSite(t, associatedFixture(t), nil)
	// The mock controller has its own Edit; update is the scaffold's.
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/update/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		`action="/scaffold-mock/update/1"`,
		"Edit Scaffold Mock</legend>",
		`<select name="user_id" id="user-id"><option value="1" selected="selected">mariano</option>`,
		`name="title"`, `value="First Article"`,
		`<textarea name="body"`, "First Article Body</textarea>",
		`name="published"`, `value="Y"`,
		`action="/scaffold-mock/delete/1"><button type="submit" class="btn btn-outline-danger" data-confirm-message="Are you sure you want to delete # 1?"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form should contain %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, `name="id"`) {
		t.Errorf("the form leaves the primary key out:\n%s", body)
	}
}

// A controller connected under several routing prefixes is scaffolded
// under the one the request came through: its links stay in that
// section.
//
// Ports: Scaffold/View/ScaffoldViewTest::testMultiplePrefixScaffold
func TestMultiplePrefixScaffold(t *testing.T) {
	table := fixture(t)
	s := newSite(t, table, nil)
	s.routes = routing.NewRouteCollection()
	b := routing.NewRouteBuilder(s.routes, "/", nil)
	for _, prefix := range []string{"Admin", "Member"} {
		b.Prefix(prefix, nil, func(b *routing.RouteBuilder) {
			b.SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
		})
		s.factory.Register(prefix+"/ScaffoldMock", func() controller.Controller {
			return &ScaffoldMockController{Scaffold: opened(t, table, scaffold.New(table))}
		})
	}
	resp, _, err := s.do(t, http.MethodGet, "/member/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{`<h1 class="mb-0">Scaffold Mock</h1>`, `<table class="table`, `<a class="btn btn-primary" href="/member/scaffold-mock/add">New Scaffold Mock</a>`} {
		if !strings.Contains(body, want) {
			t.Errorf("the member index should contain %q:\n%s", want, body)
		}
	}
	if strings.Contains(body, "/admin/") {
		t.Errorf("the member index links into the admin section:\n%s", body)
	}
}

// Each page's template is looked up as ScaffoldView::_getViewFileName
// does: <TemplatePath>/scaffold.<page>, then Scaffolds/<page>, then the
// framework's; add and edit share the form, the error page falls back to
// Errors/scaffold_error, and under a prefix the controller's templates
// are in the prefixed path. (Plugins' templates wait for plugins.)
//
// Ports: Scaffold/View/ScaffoldViewTest::testGetViewFilename
func TestGetViewFilename(t *testing.T) {
	table := fixture(t)
	pages := fstest.MapFS{
		"Admin/ScaffoldMock/scaffold.form.html": {Data: []byte(`admin form {{.scaffoldAction}}`)},
	}
	s := newSite(t, table, pages)
	for target, want := range map[string]string{
		"/scaffold-mock":          `<h1 class="mb-0">Scaffold Mock</h1>`,
		"/scaffold-mock/add":      "Add Scaffold Mock</legend>",
		"/scaffold-mock/update/1": "Edit Scaffold Mock</legend>",
		"/scaffold-mock/view/1":   "<h1>View Scaffold Mock</h1>",
	} {
		resp, _, err := s.do(t, http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if !strings.Contains(string(resp.Body()), want) {
			t.Errorf("%s should render the framework's page with %q:\n%s", target, want, resp.Body())
		}
	}

	denied := newHookedSite(t, table, &hooks{deny: true}, nil)
	resp, _, err := denied.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil || !strings.Contains(string(resp.Body()), "<h1>Scaffold Error</h1>") {
		t.Errorf("the error page falls back to Errors/scaffold_error: %q, %v", resp.Body(), err)
	}

	s = newSite(t, table, pages)
	s.routes = routing.NewRouteCollection()
	routing.NewRouteBuilder(s.routes, "/", nil).Prefix("Admin", nil, func(b *routing.RouteBuilder) {
		b.SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	})
	s.factory.Register("Admin/ScaffoldMock", func() controller.Controller {
		return &ScaffoldMockController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	for target, want := range map[string]string{
		"/admin/scaffold-mock/update/1": "admin form edit",
		"/admin/scaffold-mock/add":      "admin form add",
	} {
		resp, _, err := s.do(t, http.MethodGet, target, nil)
		if err != nil || !strings.Contains(string(resp.Body()), want) {
			t.Errorf("%s: %q, %v, want %q", target, resp.Body(), err, want)
		}
	}
}

// Themed scaffold templates take precedence over application and core
// scaffold templates when the controller sets a theme on its ViewBuilder.
//
// Ports: Scaffold/View/ScaffoldViewTest::testGetViewFileNameWithTheme
func TestGetViewFileNameWithTheme(t *testing.T) {
	table := fixture(t)
	appPages := fstest.MapFS{
		"layout/default.html":              {Data: []byte(`{{fetch "content"}}`)},
		"ScaffoldMock/scaffold.index.html": {Data: []byte(`app scaffold index`)},
	}
	themePages := fstest.MapFS{
		"ScaffoldMock/scaffold.index.html": {Data: []byte(`themed scaffold index {{.pluralHumanName}}`)},
		"Scaffolds/view.html":              {Data: []byte(`themed generic scaffold view`)},
	}

	s := newSite(t, table, appPages)
	// Attach theme templates to the site's Templates and register a controller
	// whose BeforeFilter sets the theme.
	templates := view.NewTemplates(appPages, false).AddPluginTemplates("TestTheme", themePages)
	s.factory = controller.NewFactory().SetTemplates(templates)
	s.factory.Register("ScaffoldMock", func() controller.Controller {
		return &themedScaffoldController{Scaffold: opened(t, table, scaffold.New(table)), theme: "TestTheme"}
	})

	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil {
		t.Fatalf("themed index: %v", err)
	}
	if got := string(resp.Body()); !strings.Contains(got, "themed scaffold index Scaffold Mock") {
		t.Errorf("themed index = %q, want themed scaffold index", got)
	}

	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil {
		t.Fatalf("themed view: %v", err)
	}
	if got := string(resp.Body()); !strings.Contains(got, "themed generic scaffold view") {
		t.Errorf("themed view = %q, want themed generic scaffold view", got)
	}
}

type themedScaffoldController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldMock]
	theme string
}

func (c *themedScaffoldController) Initialize() error {
	c.ViewBuilder().SetTheme(c.theme)
	return nil
}
