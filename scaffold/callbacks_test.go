package scaffold_test

import (
	"context"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

// hooks is what a HookedController's hooks answer, and the calls they
// saw ("before:edit", "afterSave:edit", ...).
type hooks struct {
	deny        bool     // BeforeScaffold answers false
	fields      []string // BeforeScaffold sets scaffoldFields to these
	handleError bool     // ScaffoldError answers true
	refuseSave  bool     // AfterScaffoldSave answers false
	redirect    string   // AfterScaffoldSaveError redirects here
	calls       []string
}

// HookedController is scaffolded and implements every scaffold hook,
// CakePHP 2's ScaffoldMockControllerWithFields and
// ScaffoldMockControllerWithError in one.
type HookedController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldMock]
	h *hooks
}

func (c *HookedController) BeforeScaffold(_ context.Context, action string) (bool, error) {
	c.h.calls = append(c.h.calls, "before:"+action)
	if c.h.fields != nil {
		c.Set("scaffoldFields", c.h.fields)
	}
	return !c.h.deny, nil
}

func (c *HookedController) ScaffoldError(_ context.Context, action string) (bool, error) {
	c.h.calls = append(c.h.calls, "error:"+action)
	return c.h.handleError, nil
}

func (c *HookedController) AfterScaffoldSave(_ context.Context, action string) (bool, error) {
	c.h.calls = append(c.h.calls, "afterSave:"+action)
	return !c.h.refuseSave, nil
}

func (c *HookedController) AfterScaffoldSaveError(_ context.Context, action string) error {
	c.h.calls = append(c.h.calls, "afterSaveError:"+action)
	if c.h.redirect != "" {
		return c.Redirect(c.h.redirect)
	}
	return nil
}

// newHookedSite is newSite with the scaffolded controller registered as
// "ScaffoldMock" with the hooks h.
func newHookedSite(t *testing.T, table *orm.Table[ScaffoldMock], h *hooks, extra fstest.MapFS) *site {
	t.Helper()
	return newSiteWith(t, extra, func() controller.Controller {
		return &HookedController{Scaffold: opened(t, table, scaffold.New(table)), h: h}
	})
}

// A controller whose BeforeScaffold denies the action gets the
// scaffold's error page instead, and nothing is saved: the hook is how an
// application guards scaffolded pages.
//
// Ports: Scaffold/Controller/ScaffoldTest::testScaffoldError
func TestScaffoldError(t *testing.T) {
	table := fixture(t)
	h := &hooks{deny: true}
	s := newHookedSite(t, table, h, nil)
	resp, _, err := s.do(t, http.MethodPost, "/scaffold-mock/update/1", url.Values{"title": {"Denied"}})
	if err != nil {
		t.Fatal(err)
	}
	if body := string(resp.Body()); resp.StatusCode() != http.StatusOK || !strings.Contains(body, "<h1>Scaffold Error</h1>") {
		t.Fatalf("status %d, body:\n%s", resp.StatusCode(), body)
	}
	if want := []string{"before:edit", "error:edit"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls = %v, want %v", h.calls, want)
	}
	if got, _ := table.Get(context.Background(), 1); got.Title != "First Article" {
		t.Errorf("a denied edit saved %q", got.Title)
	}
	// Delete asks BeforeScaffold before it checks the method.
	h.calls = nil
	if _, _, err := s.do(t, http.MethodGet, "/scaffold-mock/delete/1", nil); err != nil {
		t.Errorf("a denied delete shows the error page, got %v", err)
	}
	if want := []string{"before:delete", "error:delete"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls = %v, want %v", h.calls, want)
	}
}

// The error page can be replaced by the application, and a ScaffoldError
// that handles the denied action leaves the page to the controller: its
// own template for the action is rendered.
func TestScaffoldErrorHandledByController(t *testing.T) {
	table := fixture(t)
	s := newHookedSite(t, table, &hooks{deny: true}, fstest.MapFS{
		"Errors/scaffold_error.html": {Data: []byte(`app error page for {{.scaffoldAction}}`)},
	})
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil || !strings.HasSuffix(string(resp.Body()), "app error page for view") {
		t.Fatalf("got %q, %v", resp.Body(), err)
	}

	s = newHookedSite(t, table, &hooks{deny: true, handleError: true}, fstest.MapFS{
		"ScaffoldMock/view.html": {Data: []byte(`own view page`)},
	})
	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil || !strings.Contains(string(resp.Body()), "own view page") {
		t.Fatalf("got %q, %v", resp.Body(), err)
	}
}

// When AfterScaffoldSave refuses, the saved entity is not announced:
// AfterScaffoldSaveError decides what the user sees, here a redirect of
// its own, and without one the action's own template.
func TestScaffoldAfterSaveHooks(t *testing.T) {
	table := fixture(t)
	h := &hooks{}
	s := newHookedSite(t, table, h, nil)
	resp, req, err := s.do(t, http.MethodPost, "/scaffold-mock/add", url.Values{"title": {"Third"}})
	if err != nil || resp.Header().Get("Location") != "/scaffold-mock" {
		t.Fatalf("add: %v, %v", resp, err)
	}
	if m := req.Flash().Consume("flash"); len(m) != 1 || m[0].Message != "The Scaffold Mock has been saved" {
		t.Errorf("flash = %+v", m)
	}
	if want := []string{"before:add", "afterSave:add"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls = %v, want %v", h.calls, want)
	}

	h = &hooks{refuseSave: true, redirect: "/elsewhere"}
	s = newHookedSite(t, table, h, nil)
	resp, req, err = s.do(t, http.MethodPost, "/scaffold-mock/update/1", url.Values{"title": {"Changed"}})
	if err != nil || resp.Header().Get("Location") != "/elsewhere" {
		t.Fatalf("update: %v, %v", resp, err)
	}
	if m := req.Flash().Consume("flash"); len(m) != 0 {
		t.Errorf("no flash after a refused save, got %+v", m)
	}
	if want := []string{"before:edit", "afterSave:edit", "afterSaveError:edit"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls = %v, want %v", h.calls, want)
	}
	if got, _ := table.Get(context.Background(), 1); got.Title != "Changed" {
		t.Errorf("the entity is saved before the hook runs, got %q", got.Title)
	}

	s = newHookedSite(t, table, &hooks{refuseSave: true}, fstest.MapFS{
		"ScaffoldMock/update.html": {Data: []byte(`own update page`)},
	})
	resp, _, err = s.do(t, http.MethodPost, "/scaffold-mock/update/1", url.Values{"title": {"Again"}})
	if err != nil || !strings.Contains(string(resp.Body()), "own update page") {
		t.Fatalf("got %q, %v", resp.Body(), err)
	}
}

// BeforeScaffold chooses the columns the pages show by setting
// scaffoldFields: the form then has only those controls, including
// explicitly selected association properties, and the index only those columns.
//
// Ports: Scaffold/Controller/ScaffoldTest::testEditScaffoldWithScaffoldFields
func TestScaffoldFieldsChosenByController(t *testing.T) {
	s := newHookedSite(t, associatedFixture(t), &hooks{fields: []string{"title", "tags"}}, nil)
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/update/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	if strings.Contains(body, `name="body"`) || strings.Contains(body, `name="user_id"`) {
		t.Errorf("the form should have only the chosen fields:\n%s", body)
	}
	for _, want := range []string{`name="title"`, `name="tags[_ids][]"`} {
		if !strings.Contains(body, want) {
			t.Errorf("the form should contain %q:\n%s", want, body)
		}
	}
	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	body = string(resp.Body())
	if strings.Contains(body, "First Article Body") || strings.Contains(body, "mariano") || !strings.Contains(body, "<td>First Article</td>") {
		t.Errorf("the index should show only the title column:\n%s", body)
	}
}

// The scaffold serves the action the request names without rewriting the
// request's routing parameters, and the title names it as requested.
//
// Ports: Scaffold/Controller/ScaffoldTest::testScaffoldParams
func TestScaffoldParams(t *testing.T) {
	s := newSite(t, fixture(t), nil)
	resp, req, err := s.do(t, http.MethodGet, "/scaffold-mock/update/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, ok := routing.RequestParams(req)
	if !ok || p.Action != "update" || !slices.Equal(p.Pass, []string{"1"}) {
		t.Errorf("params = %+v", p)
	}
	if !strings.Contains(string(resp.Body()), "<title>Update Scaffold Mock</title>") {
		t.Errorf("body:\n%s", resp.Body())
	}
}

// JSONController is scaffolded but renders JSON for its own actions.
type JSONController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldMock]
}

func (c *JSONController) BeforeFilter(context.Context) error {
	c.ViewBuilder().SetClass(view.JSONView)
	return nil
}

// Scaffolded pages are HTML pages even when the controller chose another
// view class, as CakePHP 2's scaffold replaced the controller's viewClass.
//
// Ports: Scaffold/Controller/ScaffoldTest::testScaffoldChangingViewProperty
func TestScaffoldChangingViewClass(t *testing.T) {
	table := fixture(t)
	s := newSiteWith(t, nil, func() controller.Controller {
		return &JSONController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ct := resp.Type(); ct != "" && !strings.HasPrefix(ct, "text/html") {
		t.Errorf("content type %q", ct)
	}
	if !strings.Contains(string(resp.Body()), `<h1 class="mb-0">Scaffold Mock</h1>`) {
		t.Errorf("body:\n%s", resp.Body())
	}
}

// The hooks are framework methods: a request cannot call them as
// actions.
func TestScaffoldHooksAreNotActions(t *testing.T) {
	h := &hooks{}
	s := newHookedSite(t, fixture(t), h, nil)
	for _, target := range []string{"/scaffold-mock/before-scaffold/x", "/scaffold-mock/after-scaffold-save-error/x", "/scaffold-mock/scaffold-error/x"} {
		_, _, err := s.do(t, http.MethodGet, target, nil)
		if status(err) != http.StatusNotFound {
			t.Errorf("%s: %v, want 404", target, err)
		}
	}
	if len(h.calls) != 0 {
		t.Errorf("no hook should have run, got %v", h.calls)
	}
}

// A hook that takes over the request and renders nothing leaves the page
// to the scaffold when the controller has no template of its own, as
// CakePHP 2 rendered it through the ScaffoldView: the form for add and
// edit, rather than a missing-template error for <Controller>/<action>.
func TestScaffoldHookFallsBackToScaffoldPage(t *testing.T) {
	table := fixture(t)
	s := newHookedSite(t, table, &hooks{refuseSave: true}, nil)
	resp, _, err := s.do(t, http.MethodPost, "/scaffold-mock/update/1", url.Values{"title": {"Refused"}})
	if err != nil {
		t.Fatalf("refused save: %v", err)
	}
	if body := string(resp.Body()); !strings.Contains(body, `<form`) || !strings.Contains(body, `value="Refused"`) {
		t.Errorf("a refused save shows the form with the saved values:\n%s", body)
	}

	h := &hooks{deny: true, handleError: true}
	s = newHookedSite(t, table, h, nil)
	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock/add", nil)
	if err != nil {
		t.Fatalf("handled denied add: %v", err)
	}
	if body := string(resp.Body()); !strings.Contains(body, `<form`) || !strings.Contains(body, `name="title"`) {
		t.Errorf("a handled denied add shows the empty form:\n%s", body)
	}
	if want := []string{"before:add", "error:add"}; !slices.Equal(h.calls, want) {
		t.Errorf("calls = %v, want %v", h.calls, want)
	}
}
