package scaffold_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

// policyController is the scaffolded Tickets controller of the policy
// tests. narrow, when set, is what its BeforeScaffold sets scaffoldFields to.
type policyController struct {
	controller.BaseController
	*scaffold.Scaffold[mtTicket]
	narrow []string
}

func (c *policyController) BeforeScaffold(_ context.Context, _ string) (bool, error) {
	if c.narrow != nil {
		c.Set("scaffoldFields", c.narrow)
	}
	return true, nil
}

// policySite serves one shared scaffold of the multi-tenant fixture's
// tickets. The tenant of a request is its X-Org header, which the hooks
// read from the controller: nothing about a request lives on the scaffold.
type policySite struct {
	t       *testing.T
	f       *mtFixture
	sc      *scaffold.Scaffold[mtTicket]
	routes  *routing.RouteCollection
	factory *controller.Factory
	narrow  []string
}

func newPolicySite(t *testing.T, configure func(f *mtFixture, sc *scaffold.Scaffold[mtTicket])) *policySite {
	t.Helper()
	f := setupMTFixture(t)
	p := &policySite{t: t, f: f, sc: scaffold.New(f.tickets), routes: routing.NewRouteCollection()}
	if configure != nil {
		configure(f, p.sc)
	}
	routing.NewRouteBuilder(p.routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	fsys := fstest.MapFS{"layout/default.html": {Data: []byte(`{{fetch "content"}}`)}}
	p.factory = controller.NewFactory().SetTemplates(view.NewTemplates(fsys, false))
	p.factory.Register("Tickets", func() controller.Controller {
		return &policyController{Scaffold: p.sc, narrow: p.narrow}
	})
	return p
}

// orgOf is the tenant of the request ctrl serves (0 without the header).
func orgOf(ctrl controller.Controller) int {
	org, _ := strconv.Atoi(ctrl.(*policyController).Request().HeaderLine("X-Org"))
	return org
}

// tenantScope filters tickets by the request's tenant.
func tenantScope(_ context.Context, ctrl controller.Controller, q *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
	return q.Where(map[string]any{"Tickets.organization_id": orgOf(ctrl)}), nil
}

// stampTenant injects the server-owned fields of a new ticket: its tenant,
// status and, unless a hook before it chose one, requester 2.
func stampTenant(_ context.Context, ctrl controller.Controller, action string, data map[string]any) error {
	if action == "add" {
		org := orgOf(ctrl)
		if org == 0 {
			org = 1
		}
		data["organization_id"] = org
		data["status"] = "open"
		if _, set := data["requester_id"]; !set {
			data["requester_id"] = 2
		}
	}
	return nil
}

// result is a response as the tests compare it: the status, of the
// response or of the error that ended the request, and the body or the
// error's message.
type result struct {
	status int
	body   string
	err    error
}

// request sends method target with body: a url.Values form, a JSON string
// (which also asks for JSON back), or nil. org, when not 0, is the tenant.
func (p *policySite) request(method, target string, body any, org int) result {
	p.t.Helper()
	var hreq *http.Request
	switch b := body.(type) {
	case nil:
		hreq = httptest.NewRequest(method, target, strings.NewReader(""))
	case url.Values:
		hreq = httptest.NewRequest(method, target, strings.NewReader(b.Encode()))
		hreq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	case string:
		hreq = httptest.NewRequest(method, target, strings.NewReader(b))
		hreq.Header.Set("Accept", "application/json")
		if b != "" {
			hreq.Header.Set("Content-Type", "application/json")
		}
	default:
		p.t.Fatalf("request: unsupported body %T", body)
	}
	if org != 0 {
		hreq.Header.Set("X-Org", strconv.Itoa(org))
	}
	req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
	if err != nil {
		p.t.Fatal(err)
	}
	q := cakehttp.NewMiddlewareQueue().Add(
		routing.NewRoutingMiddleware(p.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
	)
	resp, err := cakehttp.NewRunner().Run(q, req, p.factory)
	if err != nil {
		return result{status: status(err), body: err.Error(), err: err}
	}
	return result{status: resp.StatusCode(), body: string(resp.Body())}
}

// ticket reads ticket id with its tags, straight from the table.
func (p *policySite) ticket(id int) *mtTicket {
	p.t.Helper()
	tk, err := p.f.tickets.Find().Where(map[string]any{"Tickets.id": id}).Contain("Tags").FirstOrFail(context.Background())
	if err != nil {
		p.t.Fatalf("ticket %d: %v", id, err)
	}
	return tk
}

func (p *policySite) count() int {
	p.t.Helper()
	n, err := p.f.tickets.Find().Count(context.Background())
	if err != nil {
		p.t.Fatal(err)
	}
	return n
}

// writeAttempts are the ways a client reaches the write actions: every
// alias, the HTML forms and their posts, and the JSON methods.
var writeAttempts = []struct {
	action, method, target string
	body                   any
}{
	{"add", http.MethodGet, "/tickets/add", nil},
	{"add", http.MethodGet, "/tickets/create", nil},
	{"add", http.MethodPost, "/tickets/add", url.Values{"subject": {"Forged"}, "priority": {"low"}}},
	{"add", http.MethodPost, "/tickets/create", url.Values{"subject": {"Forged"}, "priority": {"low"}}},
	{"add", http.MethodPost, "/tickets/add", `{"subject":"Forged","priority":"low"}`},
	{"add", http.MethodPut, "/tickets/add", `{"subject":"Forged","priority":"low"}`},
	{"edit", http.MethodGet, "/tickets/edit/1", nil},
	{"edit", http.MethodGet, "/tickets/update/1", nil},
	{"edit", http.MethodPost, "/tickets/edit/1", url.Values{"subject": {"Forged"}}},
	{"edit", http.MethodPost, "/tickets/update/1", url.Values{"subject": {"Forged"}}},
	{"edit", http.MethodPut, "/tickets/edit/1", `{"subject":"Forged"}`},
	{"edit", http.MethodPatch, "/tickets/update/1", `{"subject":"Forged"}`},
	{"edit", http.MethodGet, "/tickets/edit/999", nil},
	{"delete", http.MethodGet, "/tickets/delete/1", nil},
	{"delete", http.MethodPost, "/tickets/delete/1", nil},
	{"delete", http.MethodPost, "/tickets/delete/1", url.Values{}},
	{"delete", http.MethodDelete, "/tickets/delete/1", ``},
	{"delete", http.MethodDelete, "/tickets/delete/999", ``},
}

func allowAll(context.Context, controller.Controller, string, *mtTicket) error { return nil }

func TestScaffoldWritePolicy(t *testing.T) {
	fields := []string{"subject", "priority"}
	cases := []struct {
		name      string
		configure func(sc *scaffold.Scaffold[mtTicket])
		// allowed are the write actions the configuration serves.
		allowed map[string]bool
	}{
		{"New is read-only", func(*scaffold.Scaffold[mtTicket]) {}, nil},
		{"NewAPI is read-only", func(sc *scaffold.Scaffold[mtTicket]) { sc.JSON = true }, nil},
		{"fields and authorization without Writes", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.FormFields, sc.Authorize, sc.AllowPublicWrites = fields, allowAll, true
		}, nil},
		{"Writes without authorization", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.FormFields = scaffold.AllowAllWrites, fields
		}, nil},
		{"AllowEdit without authorization", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.FormFields = scaffold.AllowEdit, fields
		}, nil},
		{"AllowEdit with Authorize", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.FormFields, sc.Authorize = scaffold.AllowEdit, fields, allowAll
		}, map[string]bool{"edit": true}},
		{"AllowAdd|AllowDelete with Authorize", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.FormFields, sc.Authorize = scaffold.AllowAdd|scaffold.AllowDelete, fields, allowAll
		}, map[string]bool{"add": true, "delete": true}},
		{"AllowAllWrites with Authorize", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.FormFields, sc.Authorize = scaffold.AllowAllWrites, fields, allowAll
		}, map[string]bool{"add": true, "edit": true, "delete": true}},
		{"AllowAllWrites with AllowPublicWrites", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.FormFields, sc.AllowPublicWrites = scaffold.AllowAllWrites, fields, true
		}, map[string]bool{"add": true, "edit": true, "delete": true}},
		{"no field allowlist", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
		}, map[string]bool{"delete": true}},
		{"AddFields only", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.AllowPublicWrites, sc.AddFields = scaffold.AllowAllWrites, true, fields
		}, map[string]bool{"add": true, "delete": true}},
		{"allowlist of excluded fields only", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
			sc.FormFields, sc.ExcludeFields = []string{"priority"}, []string{"priority"}
		}, map[string]bool{"delete": true}},
		{"invalid policy bits", func(sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.FormFields, sc.AllowPublicWrites = scaffold.AllowAllWrites|scaffold.WriteActions(1<<6), fields, true
		}, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
				sc.BeforeMarshal = stampTenant
				sc.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) {
					return []view.Option{{Value: "2", Text: "Bob"}}, nil
				}
				tc.configure(sc)
			})
			// Reads are served whatever the write policy is.
			if got := p.request(http.MethodGet, "/tickets", nil, 0); got.status != http.StatusOK || !strings.Contains(got.body, "Printer broken") {
				t.Fatalf("index = %d %s", got.status, got.body)
			}
			if got := p.request(http.MethodGet, "/tickets/view/1", nil, 0); got.status != http.StatusOK || !strings.Contains(got.body, "Printer broken") {
				t.Fatalf("view = %d %s", got.status, got.body)
			}
			// The pages offer the controls of the served actions only.
			index := p.request(http.MethodGet, "/tickets", nil, 0).body
			viewPage := p.request(http.MethodGet, "/tickets/view/1", nil, 0).body
			for action, link := range map[string]string{"add": "/tickets/add", "edit": "/tickets/edit/1", "delete": "/tickets/delete/1"} {
				for name, page := range map[string]string{"index": index, "view": viewPage} {
					if got := strings.Contains(page, link); got != tc.allowed[action] {
						t.Errorf("%s page offers %s = %v, want %v", name, link, got, tc.allowed[action])
					}
				}
			}
			for _, a := range writeAttempts {
				if tc.allowed[a.action] {
					continue
				}
				before := p.count()
				got := p.request(a.method, a.target, a.body, 0)
				if got.status != http.StatusForbidden {
					t.Errorf("%s %s (%T body) = %d %s, want 403", a.method, a.target, a.body, got.status, got.body)
				}
				if tk := p.ticket(1); p.count() != before || tk.Subject != "Printer broken" {
					t.Fatalf("%s %s wrote to the database: %d rows, ticket 1 = %q", a.method, a.target, p.count(), tk.Subject)
				}
			}
			// The served actions work, and keep their method restrictions.
			if tc.allowed["add"] {
				if got := p.request(http.MethodGet, "/tickets/create", nil, 0); got.status != http.StatusOK || !strings.Contains(got.body, `name="subject"`) {
					t.Errorf("GET create = %d %s", got.status, got.body)
				}
				before := p.count()
				if got := p.request(http.MethodPost, "/tickets/add", `{"subject":"Allowed","priority":"low","requester_id":2}`, 0); got.status != http.StatusCreated && got.status != http.StatusUnprocessableEntity {
					t.Errorf("POST add = %d %s", got.status, got.body)
				} else if got.status == http.StatusCreated && p.count() != before+1 {
					t.Errorf("POST add created %d rows", p.count()-before)
				}
			}
			if tc.allowed["edit"] {
				if got := p.request(http.MethodPost, "/tickets/update/1", url.Values{"subject": {"Edited"}, "priority": {"low"}}, 0); got.status != http.StatusFound || p.ticket(1).Subject != "Edited" {
					t.Errorf("POST update = %d %s", got.status, got.body)
				}
			}
			if tc.allowed["delete"] {
				if got := p.request(http.MethodGet, "/tickets/delete/1", nil, 0); got.status != http.StatusMethodNotAllowed {
					t.Errorf("GET delete = %d, want 405", got.status)
				}
				before := p.count()
				if got := p.request(http.MethodPost, "/tickets/delete/1", nil, 0); got.status != http.StatusFound || p.count() != before-1 {
					t.Errorf("POST delete = %d %s, %d rows deleted", got.status, got.body, before-p.count())
				}
			}
		})
	}
}

// AllowPublicWrites opts out of requiring Authorize; it never silences one
// that is installed, and Authorize's own error is what the client gets.
func TestScaffoldPublicWritesNeverBypassAuthorize(t *testing.T) {
	denied := cakehttp.NewHTTPError(http.StatusUnauthorized, "sign in first")
	p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
		sc.FormFields = []string{"subject", "priority"}
		sc.BeforeMarshal = stampTenant
		sc.Authorize = func(context.Context, controller.Controller, string, *mtTicket) error { return denied }
	})
	for _, target := range []string{"/tickets", "/tickets/view/1"} {
		if got := p.request(http.MethodGet, target, nil, 0); !errors.Is(got.err, denied) {
			t.Errorf("GET %s = %d %v, want Authorize's error", target, got.status, got.err)
		}
	}
	for _, a := range writeAttempts {
		if strings.HasSuffix(a.target, "/999") || (a.action == "delete" && a.method == http.MethodGet) {
			continue
		}
		if a.action == "add" && a.method == http.MethodPut {
			continue
		}
		before := p.count()
		got := p.request(a.method, a.target, a.body, 0)
		if !errors.Is(got.err, denied) {
			t.Errorf("%s %s = %d %s, want Authorize's 401", a.method, a.target, got.status, got.body)
		}
		if tk := p.ticket(1); p.count() != before || tk.Subject != "Printer broken" {
			t.Fatalf("%s %s wrote to the database", a.method, a.target)
		}
	}
}

// BeforeScaffold narrows the writable fields; it cannot add one the
// configured allowlist does not name.
func TestScaffoldBeforeScaffoldCannotWidenWrites(t *testing.T) {
	p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		sc.Writes, sc.AllowPublicWrites = scaffold.AllowEdit, true
		sc.FormFields = []string{"subject", "priority"}
	})
	form := url.Values{"subject": {"Renamed"}, "priority": {"low"}, "status": {"closed"}, "organization_id": {"2"}}

	p.narrow = []string{"subject", "priority", "status", "organization_id"}
	page := p.request(http.MethodGet, "/tickets/edit/1", nil, 0)
	if page.status != http.StatusOK || strings.Contains(page.body, `name="status"`) || strings.Contains(page.body, `name="organization_id"`) {
		t.Fatalf("widened form = %d %s", page.status, page.body)
	}
	if got := p.request(http.MethodPost, "/tickets/edit/1", form, 0); got.status != http.StatusFound {
		t.Fatalf("POST edit = %d %s", got.status, got.body)
	}
	if tk := p.ticket(1); tk.Subject != "Renamed" || tk.Priority != "low" || tk.Status != "open" || tk.OrganizationID != 1 {
		t.Fatalf("widened edit wrote %+v", *tk)
	}

	p.narrow = []string{"subject"}
	form.Set("subject", "Narrowed")
	form.Set("priority", "urgent")
	if got := p.request(http.MethodPost, "/tickets/edit/1", form, 0); got.status != http.StatusFound {
		t.Fatalf("POST narrowed edit = %d %s", got.status, got.body)
	}
	if tk := p.ticket(1); tk.Subject != "Narrowed" || tk.Priority != "low" || tk.Status != "open" {
		t.Fatalf("narrowed edit wrote %+v", *tk)
	}
}

// writableAssociations configures an openly writable scaffold whose
// allowlist names a belongsTo key and a belongsToMany property.
func writableAssociations(sc *scaffold.Scaffold[mtTicket]) {
	sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
	sc.FormFields = []string{"subject", "priority", "assignee_id", "tags"}
	sc.BeforeMarshal = func(ctx context.Context, ctrl controller.Controller, action string, data map[string]any) error {
		if action == "add" {
			data["requester_id"] = 2
		}
		return stampTenant(ctx, ctrl, action, data)
	}
}

// orgOptions offers the agents and tags of organization 1, and the
// requester BeforeMarshal stamps.
func orgOptions(f *mtFixture) func(context.Context, controller.Controller, string) ([]view.Option, error) {
	return func(ctx context.Context, _ controller.Controller, alias string) ([]view.Option, error) {
		switch alias {
		case "Requesters":
			return []view.Option{{Value: "2", Text: "Bob Customer"}}, nil
		case "Assignees":
			rows, err := f.users.Find().Where(map[string]any{"Users.organization_id": 1, "Users.role": "agent"}).List(ctx, orm.ListOptions{})
			return scaffold.OptionsFromList(rows), err
		case "Tags":
			rows, err := f.tags.Find().Where(map[string]any{"Tags.organization_id": 1}).List(ctx, orm.ListOptions{})
			return scaffold.OptionsFromList(rows), err
		}
		return nil, nil
	}
}

// A writable association without AssociationOptions is denied: there is no
// fallback to the target table's unscoped list.
func TestScaffoldAssociationOptionsMissingCallback(t *testing.T) {
	p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) { writableAssociations(sc) })
	before := p.count()
	for _, a := range []struct {
		method, target string
		body           any
	}{
		{http.MethodGet, "/tickets/add", nil},
		{http.MethodGet, "/tickets/add?assignee_id=3", nil},
		{http.MethodPost, "/tickets/add", url.Values{"subject": {"No options"}, "priority": {"low"}}},
		{http.MethodPost, "/tickets/add", `{"subject":"No options","priority":"low","assignee_id":3,"tag_ids":[3]}`},
		{http.MethodGet, "/tickets/edit/1", nil},
		{http.MethodPut, "/tickets/edit/1", `{"assignee_id":3}`},
		{http.MethodPut, "/tickets/edit/1", `{"subject":"No options"}`},
	} {
		got := p.request(a.method, a.target, a.body, 0)
		if got.status != http.StatusForbidden {
			t.Errorf("%s %s = %d %s, want 403", a.method, a.target, got.status, got.body)
		}
		if strings.Contains(got.body, "Eve OtherOrg") || strings.Contains(got.body, "secret-org2") {
			t.Errorf("%s %s listed unscoped choices: %s", a.method, a.target, got.body)
		}
	}
	if tk := p.ticket(1); p.count() != before || tk.Subject != "Printer broken" || tk.AssigneeID == nil || *tk.AssigneeID != 1 {
		t.Fatalf("a denied write reached the database: %+v", *tk)
	}

	// Without a writable association no callback is needed, and a value only
	// BeforeMarshal can set is trusted.
	p.sc.FormFields = []string{"subject", "priority"}
	got := p.request(http.MethodPost, "/tickets/add", `{"subject":"Plain","priority":"low","assignee_id":3,"tag_ids":[3]}`, 0)
	if got.status != http.StatusCreated || p.count() != before+1 {
		t.Fatalf("POST add without associations = %d %s", got.status, got.body)
	}
	created, err := p.f.tickets.Find().Where(map[string]any{"Tickets.subject": "Plain"}).Contain("Tags").FirstOrFail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if created.RequesterID != 2 || created.AssigneeID != nil || len(created.Tags) != 0 {
		t.Fatalf("created = %+v, want the stamped requester and no submitted association", *created)
	}
}

// No options, as (nil, nil) or as an empty list, offers no choice and
// rejects every submitted ID.
func TestScaffoldAssociationOptionsEmpty(t *testing.T) {
	for name, empty := range map[string][]view.Option{"nil": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int64
			p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
				writableAssociations(sc)
				sc.AssociationOptions = func(_ context.Context, _ controller.Controller, alias string) ([]view.Option, error) {
					if alias == "Requesters" {
						return []view.Option{{Value: "2", Text: "Bob Customer"}}, nil
					}
					calls.Add(1)
					return empty, nil
				}
			})
			page := p.request(http.MethodGet, "/tickets/add?assignee_id=1", nil, 0)
			if page.status != http.StatusOK || !strings.Contains(page.body, `name="assignee_id"`) || strings.Contains(page.body, `<option value="1"`) || strings.Contains(page.body, "Alice Agent") || strings.Contains(page.body, "billing") {
				t.Fatalf("add form = %d %s", page.status, page.body)
			}
			// Prefill and the form share one resolution per alias, the
			// empty result included.
			if got := calls.Load(); got != 2 {
				t.Errorf("AssociationOptions ran %d times for one form, want once per alias (2)", got)
			}
			before := p.count()
			for _, body := range []string{
				`{"subject":"Empty","priority":"low","assignee_id":1}`,
				`{"subject":"Empty","priority":"low","tag_ids":[1]}`,
				`{"subject":"Empty","priority":"low","tags":{"_ids":["1"]}}`,
			} {
				got := p.request(http.MethodPost, "/tickets/add", body, 0)
				if got.status != http.StatusUnprocessableEntity || !strings.Contains(got.body, `"inScope"`) || p.count() != before {
					t.Errorf("POST %s = %d %s, want 422 inScope", body, got.status, got.body)
				}
			}
			calls.Store(0)
			html := p.request(http.MethodPost, "/tickets/add", url.Values{"subject": {"Empty"}, "priority": {"low"}, "assignee_id": {"1"}, "tags[_ids][]": {"1"}}, 0)
			if html.status != http.StatusOK || p.count() != before {
				t.Errorf("POST form = %d %s, want the form again", html.status, html.body)
			}
			if got := calls.Load(); got != 2 {
				t.Errorf("AssociationOptions ran %d times for one rejected post, want once per alias (2)", got)
			}
			// Leaving the association out, or clearing it, is still a save.
			if got := p.request(http.MethodPost, "/tickets/add", `{"subject":"Unassigned","priority":"low","assignee_id":null,"tag_ids":[]}`, 0); got.status != http.StatusCreated {
				t.Errorf("POST without choices = %d %s, want 201", got.status, got.body)
			}
		})
	}
}

// An error from AssociationOptions ends the request with that error: on
// the form, on its query-string prefill, and on a write.
func TestScaffoldAssociationOptionsError(t *testing.T) {
	boom := errors.New("options backend down")
	p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		writableAssociations(sc)
		sc.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) {
			return nil, boom
		}
	})
	before := p.count()
	for _, a := range []struct {
		method, target string
		body           any
	}{
		{http.MethodGet, "/tickets/add", nil},
		{http.MethodGet, "/tickets/add?assignee_id=1", nil},
		{http.MethodGet, "/tickets/edit/1", nil},
		{http.MethodPost, "/tickets/add", `{"subject":"Boom","priority":"low","assignee_id":1}`},
		{http.MethodPost, "/tickets/add", `{"subject":"Boom","priority":"low"}`},
		{http.MethodPut, "/tickets/edit/1", `{"tag_ids":[1]}`},
	} {
		if got := p.request(a.method, a.target, a.body, 0); !errors.Is(got.err, boom) {
			t.Errorf("%s %s = %d %s, want the callback's error", a.method, a.target, got.status, got.body)
		}
	}
	if p.count() != before {
		t.Fatal("a failed request created a ticket")
	}
}

// Scoped options are exactly the choices offered, and the only IDs
// accepted: submitted or injected, nested or flat, one bad ID rejects the
// whole field and nothing is saved.
func TestScaffoldAssociationOptionsScoped(t *testing.T) {
	inject := 0
	p := newPolicySite(t, func(f *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		writableAssociations(sc)
		sc.AssociationOptions = orgOptions(f)
		stamp := sc.BeforeMarshal
		sc.BeforeMarshal = func(ctx context.Context, ctrl controller.Controller, action string, data map[string]any) error {
			if inject != 0 {
				data["assignee_id"] = inject
			}
			return stamp(ctx, ctrl, action, data)
		}
	})

	page := p.request(http.MethodGet, "/tickets/add", nil, 0)
	if page.status != http.StatusOK || !strings.Contains(page.body, "Alice Agent") || !strings.Contains(page.body, "urgent-org1") {
		t.Fatalf("add form misses the scoped choices: %d %s", page.status, page.body)
	}
	for _, foreign := range []string{"Bob Customer", "Eve OtherOrg", "secret-org2"} {
		if strings.Contains(page.body, foreign) {
			t.Errorf("add form offers %q", foreign)
		}
	}

	// Query-string prefill: an approved ID is selected, any other is refused.
	if got := p.request(http.MethodGet, "/tickets/add?assignee_id=1", nil, 0); !strings.Contains(got.body, `<option value="1" selected`) {
		t.Errorf("approved prefill not selected: %s", got.body)
	}
	for _, id := range []string{"3", "2", "1%20OR%201=1", "999"} {
		got := p.request(http.MethodGet, "/tickets/add?assignee_id="+id+"&requester_id=3&organization_id=2", nil, 0)
		if got.status != http.StatusOK || strings.Contains(got.body, "selected") || strings.Contains(got.body, "Eve OtherOrg") {
			t.Errorf("prefill assignee_id=%s = %d %s", id, got.status, got.body)
		}
	}

	before := p.count()
	rejected := []struct{ name, body string }{
		{"foreign belongsTo", `{"subject":"X","priority":"low","assignee_id":3}`},
		{"same-tenant non-choice", `{"subject":"X","priority":"low","assignee_id":2}`},
		{"malformed belongsTo", `{"subject":"X","priority":"low","assignee_id":"1 OR 1=1"}`},
		{"object belongsTo", `{"subject":"X","priority":"low","assignee_id":{"id":1}}`},
		{"list belongsTo", `{"subject":"X","priority":"low","assignee_id":[1]}`},
		{"foreign tag", `{"subject":"X","priority":"low","tags":{"_ids":[3]}}`},
		{"mixed tags", `{"subject":"X","priority":"low","tags":{"_ids":[1,3,2]}}`},
		{"flat foreign tag", `{"subject":"X","priority":"low","tag_ids":[3]}`},
		{"flat mixed tags", `{"subject":"X","priority":"low","tag_ids":[1,3]}`},
		{"flat malformed tags", `{"subject":"X","priority":"low","tag_ids":[{"id":1}]}`},
		{"flat nested list", `{"subject":"X","priority":"low","tag_ids":[[1]]}`},
		{"flat object", `{"subject":"X","priority":"low","tag_ids":{"a":{"b":1}}}`},
		{"malformed nested tags", `{"subject":"X","priority":"low","tags":{"_ids":[1,{"id":3}]}}`},
		{"boolean tag", `{"subject":"X","priority":"low","tags":{"_ids":[true]}}`},
		{"unknown tag", `{"subject":"X","priority":"low","tags":{"_ids":["abc"]}}`},
		{"valid key, foreign tags", `{"subject":"X","priority":"low","assignee_id":1,"tag_ids":[3]}`},
	}
	for _, tc := range rejected {
		got := p.request(http.MethodPost, "/tickets/add", tc.body, 0)
		if got.status != http.StatusUnprocessableEntity || !strings.Contains(got.body, `"inScope"`) {
			t.Errorf("add %s = %d %s, want 422 inScope", tc.name, got.status, got.body)
		}
		if p.count() != before {
			t.Fatalf("add %s created a ticket", tc.name)
		}
		// The same submission on edit leaves the ticket as it was, links included.
		got = p.request(http.MethodPut, "/tickets/edit/1", tc.body, 0)
		tk := p.ticket(1)
		if got.status != http.StatusUnprocessableEntity || tk.Subject != "Printer broken" || tk.AssigneeID == nil || *tk.AssigneeID != 1 || len(tk.Tags) != 1 || tk.Tags[0].ID != 1 {
			t.Fatalf("edit %s = %d %s, ticket %+v", tc.name, got.status, got.body, *tk)
		}
	}
	html := p.request(http.MethodPost, "/tickets/add", url.Values{"subject": {"X"}, "priority": {"low"}, "tags[_ids][]": {"1", "3"}}, 0)
	if html.status != http.StatusOK || p.count() != before || strings.Contains(html.body, "secret-org2") {
		t.Fatalf("HTML mixed tags = %d %s", html.status, html.body)
	}

	// The scoped choices are accepted, nested or flat.
	got := p.request(http.MethodPost, "/tickets/add", `{"subject":"Scoped","priority":"low","assignee_id":1,"tag_ids":[1,2]}`, 0)
	if got.status != http.StatusCreated {
		t.Fatalf("scoped add = %d %s", got.status, got.body)
	}
	created, err := p.f.tickets.Find().Where(map[string]any{"Tickets.subject": "Scoped"}).Contain("Tags").FirstOrFail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if created.AssigneeID == nil || *created.AssigneeID != 1 || len(created.Tags) != 2 || created.RequesterID != 2 {
		t.Fatalf("scoped add saved %+v", *created)
	}
	if got := p.request(http.MethodPost, "/tickets/edit/2", url.Values{"subject": {"Invoice question"}, "priority": {"low"}, "assignee_id": {"1"}, "tags[_ids][]": {"2"}}, 0); got.status != http.StatusFound {
		t.Fatalf("scoped HTML edit = %d %s", got.status, got.body)
	}
	if tk := p.ticket(2); tk.AssigneeID == nil || *tk.AssigneeID != 1 || len(tk.Tags) != 1 || tk.Tags[0].ID != 2 {
		t.Fatalf("scoped HTML edit saved %+v", *tk)
	}

	// Clearing a nullable key and an explicit empty list are legitimate.
	for _, body := range []string{`{"assignee_id":null,"tags":{"_ids":[]}}`, `{"assignee_id":"","tag_ids":[]}`} {
		if got := p.request(http.MethodPut, "/tickets/edit/"+strconv.Itoa(created.ID), `{"assignee_id":1,"tag_ids":[1,2]}`, 0); got.status != http.StatusOK {
			t.Fatalf("reset = %d %s", got.status, got.body)
		}
		if got := p.request(http.MethodPut, "/tickets/edit/"+strconv.Itoa(created.ID), body, 0); got.status != http.StatusOK {
			t.Fatalf("clear %s = %d %s", body, got.status, got.body)
		}
		if tk := p.ticket(created.ID); tk.AssigneeID != nil || len(tk.Tags) != 0 {
			t.Fatalf("clear %s left %+v", body, *tk)
		}
	}

	// A value BeforeMarshal injects is validated like a submitted one.
	inject = 3
	if got := p.request(http.MethodPut, "/tickets/edit/1", `{"subject":"Injected"}`, 0); got.status != http.StatusUnprocessableEntity {
		t.Fatalf("injected foreign key = %d %s, want 422", got.status, got.body)
	}
	if tk := p.ticket(1); tk.Subject != "Printer broken" || *tk.AssigneeID != 1 {
		t.Fatalf("injected foreign key saved %+v", *tk)
	}
	inject = 1
	if got := p.request(http.MethodPut, "/tickets/edit/2", `{"subject":"Injected"}`, 0); got.status != http.StatusOK || *p.ticket(2).AssigneeID != 1 {
		t.Fatalf("injected approved key = %d %s", got.status, got.body)
	}
}

// Associations are loaded, shown and linked only when ReadAssociations
// lists their alias, exactly as written.
func TestScaffoldReadAssociations(t *testing.T) {
	configure := func(read ...string) func(*mtFixture, *scaffold.Scaffold[mtTicket]) {
		return func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
			sc.ReadAssociations = read
			sc.ExportCSV = true
		}
	}
	pages := func(p *policySite) map[string]string {
		out := map[string]string{}
		for name, a := range map[string]struct {
			target string
			body   any
		}{
			"index":      {"/tickets", nil},
			"index JSON": {"/tickets", ``},
			"view":       {"/tickets/view/1", nil},
			"view JSON":  {"/tickets/view/1", ``},
			"CSV":        {"/tickets?format=csv", nil},
		} {
			got := p.request(http.MethodGet, a.target, a.body, 0)
			if got.status != http.StatusOK {
				t.Fatalf("%s = %d %s", name, got.status, got.body)
			}
			out[name] = got.body
			if name == "CSV" {
				out[name] = readResponseBodyOf(t, p, a.target)
			}
		}
		return out
	}

	for _, read := range [][]string{nil, {}, {"assignees", "tags", "ASSIGNEES", "Assignee", "assignee"}} {
		for name, body := range pages(newPolicySite(t, configure(read...))) {
			for _, leak := range []string{"Alice Agent", "Bob Customer", "billing", "Related", "/users", "/tags", "secret-hash"} {
				if strings.Contains(body, leak) {
					t.Errorf("ReadAssociations=%v: %s shows %q:\n%s", read, name, leak, body)
				}
			}
		}
	}

	got := pages(newPolicySite(t, configure("Assignees", "Tags")))
	for name, want := range map[string][]string{
		"index":      {"Alice Agent", "/users"},
		"index JSON": {"Alice Agent"},
		"view":       {"Alice Agent", "Related Tags", "billing", "/tags"},
		"view JSON":  {"Alice Agent", "billing"},
		"CSV":        {"Alice Agent"},
	} {
		for _, w := range want {
			if !strings.Contains(got[name], w) {
				t.Errorf("ReadAssociations=[Assignees Tags]: %s misses %q:\n%s", name, w, got[name])
			}
		}
		// Requesters is not listed.
		if strings.Contains(got[name], "Bob Customer") || strings.Contains(got[name], "secret-hash") {
			t.Errorf("ReadAssociations=[Assignees Tags]: %s shows the unlisted requester:\n%s", name, got[name])
		}
	}
}

func readResponseBodyOf(t *testing.T, p *policySite, target string) string {
	t.Helper()
	req, err := cakehttp.ReadServerRequest(httptest.NewRequest(http.MethodGet, target, strings.NewReader("")), cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := routing.NewRoutingMiddleware(p.routes).Process(req, p.factory)
	if err != nil {
		t.Fatal(err)
	}
	return readResponseBody(t, resp)
}

// A form selector is not read exposure: an edit preloads, of a writable
// association that is not readable, only the linked rows among its choices.
func TestScaffoldEditPreloadsAuthorizedChoicesOnly(t *testing.T) {
	p := newPolicySite(t, func(f *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		writableAssociations(sc)
		sc.AssociationOptions = orgOptions(f)
	})
	// Ticket 1 is linked to a tag of the other organization too.
	if _, err := p.f.conn.Execute(context.Background(), `INSERT INTO tags_tickets (ticket_id, tag_id) VALUES (1, 3)`); err != nil {
		t.Fatal(err)
	}
	page := p.request(http.MethodGet, "/tickets/edit/1", nil, 0)
	if page.status != http.StatusOK || !strings.Contains(page.body, `<option value="1" selected`) || strings.Contains(page.body, `<option value="2" selected`) {
		t.Fatalf("edit form does not select the linked choice: %d %s", page.status, page.body)
	}
	if strings.Contains(page.body, "secret-org2") || strings.Contains(page.body, `value="3"`) {
		t.Fatalf("edit form exposes a linked row outside the choices:\n%s", page.body)
	}
	got := p.request(http.MethodPut, "/tickets/edit/1", `{"subject":"Renamed"}`, 0)
	if got.status != http.StatusOK || strings.Contains(got.body, "secret-org2") || strings.Contains(got.body, "Alice Agent") {
		t.Fatalf("edit response exposes unread associations: %d %s", got.status, got.body)
	}
	if view := p.request(http.MethodGet, "/tickets/view/1", ``, 0); strings.Contains(view.body, "billing") || strings.Contains(view.body, "secret-org2") {
		t.Fatalf("view exposes tags without ReadAssociations: %s", view.body)
	}
	// With no choice at all nothing is preloaded.
	p.sc.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) { return nil, nil }
	if page := p.request(http.MethodGet, "/tickets/edit/1", nil, 0); page.status != http.StatusOK || strings.Contains(page.body, "billing") || strings.Contains(page.body, "secret-org2") {
		t.Fatalf("edit form without choices = %d %s", page.status, page.body)
	}
}

// memberAttempts reach one ticket through every member action.
func memberAttempts(id int) []struct {
	method, target string
	body           any
} {
	n := strconv.Itoa(id)
	return []struct {
		method, target string
		body           any
	}{
		{http.MethodGet, "/tickets/view/" + n, nil},
		{http.MethodGet, "/tickets/view/" + n, ``},
		{http.MethodGet, "/tickets/edit/" + n, nil},
		{http.MethodPost, "/tickets/edit/" + n, url.Values{"subject": {"Hijacked"}, "priority": {"low"}}},
		{http.MethodPut, "/tickets/update/" + n, `{"subject":"Hijacked"}`},
		{http.MethodPost, "/tickets/delete/" + n, nil},
		{http.MethodDelete, "/tickets/delete/" + n, ``},
	}
}

// ScopeQuery is the scope of member lookups too: a record of another tenant
// answers exactly as a missing one, while a visible record whose operation
// Authorize denies stays a 403.
func TestScaffoldMemberScope(t *testing.T) {
	p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		sc.Writes = scaffold.AllowAllWrites
		sc.FormFields = []string{"subject", "priority"}
		sc.ScopeQuery = tenantScope
		sc.Authorize = func(_ context.Context, _ controller.Controller, action string, tk *mtTicket) error {
			if tk != nil && tk.Status == "closed" && (action == "edit" || action == "delete") {
				return cakehttp.NewForbiddenError("closed tickets are read-only")
			}
			return nil
		}
	})
	foreign, missing := memberAttempts(3), memberAttempts(999)
	for i := range foreign {
		got, want := p.request(foreign[i].method, foreign[i].target, foreign[i].body, 1), p.request(missing[i].method, missing[i].target, missing[i].body, 1)
		if got.status != http.StatusNotFound || want.status != http.StatusNotFound || got.body != want.body {
			t.Errorf("%s %s = %d %q, want the missing record's %d %q", foreign[i].method, foreign[i].target, got.status, got.body, want.status, want.body)
		}
	}
	if tk := p.ticket(3); tk.Subject != "Other org ticket" {
		t.Fatalf("cross-tenant ticket was written: %+v", *tk)
	}
	// Without a tenant the scope matches nothing: still a 404.
	if got := p.request(http.MethodGet, "/tickets/view/1", nil, 0); got.status != http.StatusNotFound {
		t.Errorf("view without tenant = %d, want 404", got.status)
	}
	// The record's own tenant reaches it.
	if got := p.request(http.MethodGet, "/tickets/view/3", nil, 2); got.status != http.StatusOK || !strings.Contains(got.body, "Other org ticket") {
		t.Errorf("own-tenant view = %d %s", got.status, got.body)
	}
	// Ticket 2 is visible to tenant 1, and closed: viewing works, writing is 403.
	for i, a := range memberAttempts(2) {
		got := p.request(a.method, a.target, a.body, 1)
		want := http.StatusForbidden
		if i < 2 {
			want = http.StatusOK
		}
		if got.status != want {
			t.Errorf("%s %s on a visible closed ticket = %d %s, want %d", a.method, a.target, got.status, got.body, want)
		}
	}
	if tk := p.ticket(2); tk.Subject != "Invoice question" {
		t.Fatalf("forbidden ticket was written: %+v", *tk)
	}

	// LoadAuthorized, the lookup of custom member actions, shares the scope.
	ctrl := &policyController{Scaffold: p.sc}
	hreq := httptest.NewRequest(http.MethodGet, "/tickets/history/3", nil)
	hreq.Header.Set("X-Org", "1")
	ctrl.SetRequest(cakehttp.NewServerRequest(hreq))
	ctx := context.Background()
	_, foreignErr := p.sc.LoadAuthorized(ctx, ctrl, "history", 3)
	_, missingErr := p.sc.LoadAuthorized(ctx, ctrl, "history", 999)
	if _, ok := errors.AsType[*datasource.RecordNotFoundError](foreignErr); !ok || missingErr == nil || foreignErr.Error() != missingErr.Error() {
		t.Errorf("LoadAuthorized(foreign) = %v, want the missing record's %v", foreignErr, missingErr)
	}
	if tk, err := p.sc.LoadAuthorized(ctx, ctrl, "history", 1); err != nil || tk.ID != 1 {
		t.Errorf("LoadAuthorized(own) = %v, %v", tk, err)
	}
	if _, err := p.sc.LoadAuthorized(ctx, ctrl, "edit", 2); status(err) != http.StatusForbidden {
		t.Errorf("LoadAuthorized(visible, forbidden) = %v, want 403", err)
	}
	if _, err := p.sc.LoadAuthorized(ctx, ctrl, "history", nil); err == nil {
		t.Error("LoadAuthorized(nil) = nil error")
	}
}

// ScopeMember replaces ScopeQuery for member lookups and receives the
// action; the collection keeps ScopeQuery.
func TestScaffoldScopeMemberPrecedence(t *testing.T) {
	var collection, member atomic.Int64
	var actions sync.Map
	p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
		sc.FormFields = []string{"subject", "priority"}
		sc.ScopeQuery = func(ctx context.Context, ctrl controller.Controller, q *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
			collection.Add(1)
			return tenantScope(ctx, ctrl, q)
		}
		sc.ScopeMember = func(_ context.Context, ctrl controller.Controller, action string, q *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
			member.Add(1)
			actions.Store(action, true)
			q = q.Where(map[string]any{"Tickets.organization_id": orgOf(ctrl)})
			if action != "view" {
				q = q.Where(map[string]any{"Tickets.status": "open"})
			}
			return q, nil
		}
	})
	if got := p.request(http.MethodGet, "/tickets", nil, 1); got.status != http.StatusOK || collection.Load() != 1 || member.Load() != 0 {
		t.Fatalf("index = %d, ScopeQuery ran %d times, ScopeMember %d", got.status, collection.Load(), member.Load())
	}
	for want, a := range map[int][]struct {
		method, target string
		body           any
	}{
		http.StatusOK:       {{http.MethodGet, "/tickets/view/2", nil}, {http.MethodGet, "/tickets/edit/1", nil}},
		http.StatusNotFound: {{http.MethodGet, "/tickets/edit/2", nil}, {http.MethodPost, "/tickets/update/2", url.Values{"subject": {"X"}}}, {http.MethodPost, "/tickets/delete/2", nil}, {http.MethodGet, "/tickets/view/3", nil}},
	} {
		for _, r := range a {
			if got := p.request(r.method, r.target, r.body, 1); got.status != want {
				t.Errorf("%s %s = %d %s, want %d", r.method, r.target, got.status, got.body, want)
			}
		}
	}
	if collection.Load() != 1 {
		t.Errorf("ScopeQuery ran on member lookups: %d calls", collection.Load())
	}
	for _, action := range []string{"view", "edit", "delete"} {
		if _, ok := actions.Load(action); !ok {
			t.Errorf("ScopeMember never saw the action %q", action)
		}
	}
	if _, ok := actions.Load("update"); ok {
		t.Error("ScopeMember saw the alias, not the canonical action")
	}
}

// A scope that returns a nil query without an error is a configuration
// error: the scaffold fails closed instead of querying unscoped.
func TestScaffoldNilScopeFailsClosed(t *testing.T) {
	nilQuery := func(context.Context, controller.Controller, *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
		return nil, nil
	}
	nilMember := func(context.Context, controller.Controller, string, *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
		return nil, nil
	}
	for name, configure := range map[string]func(sc *scaffold.Scaffold[mtTicket]){
		"ScopeQuery":  func(sc *scaffold.Scaffold[mtTicket]) { sc.ScopeQuery = nilQuery },
		"ScopeMember": func(sc *scaffold.Scaffold[mtTicket]) { sc.ScopeMember = nilMember },
	} {
		t.Run(name, func(t *testing.T) {
			p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
				sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
				sc.FormFields = []string{"subject", "priority"}
				sc.ExportCSV = true
				configure(sc)
			})
			for _, a := range memberAttempts(1) {
				got := p.request(a.method, a.target, a.body, 1)
				if !errors.Is(got.err, scaffold.ErrNilScope) {
					t.Errorf("%s %s = %d %s, want ErrNilScope", a.method, a.target, got.status, got.body)
				}
				if strings.Contains(got.body, "Printer broken") {
					t.Errorf("%s %s served an unscoped record", a.method, a.target)
				}
			}
			if tk := p.ticket(1); tk.Subject != "Printer broken" {
				t.Fatalf("an unscoped write went through: %+v", *tk)
			}
			ctrl := &policyController{Scaffold: p.sc}
			ctrl.SetRequest(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/tickets", nil)))
			if _, err := p.sc.LoadAuthorized(context.Background(), ctrl, "history", 1); !errors.Is(err, scaffold.ErrNilScope) {
				t.Errorf("LoadAuthorized = %v, want ErrNilScope", err)
			}
			if name != "ScopeQuery" {
				return
			}
			for _, target := range []string{"/tickets", "/tickets?format=csv"} {
				if got := p.request(http.MethodGet, target, nil, 1); !errors.Is(got.err, scaffold.ErrNilScope) {
					t.Errorf("GET %s = %d %s, want ErrNilScope", target, got.status, got.body)
				}
			}
			if _, err := p.sc.ScopedFind(context.Background(), ctrl); !errors.Is(err, scaffold.ErrNilScope) {
				t.Errorf("ScopedFind = %v, want ErrNilScope", err)
			}
		})
	}
}

// One scaffold serves the requests of different tenants at once: scopes,
// association choices and the write policy are resolved per request, and
// no request sees another tenant's rows or choices.
func TestScaffoldSharedAcrossConcurrentTenants(t *testing.T) {
	p := newPolicySite(t, func(f *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		sc.Writes = scaffold.AllowAllWrites
		sc.FormFields = []string{"subject", "priority", "assignee_id", "tags"}
		sc.ReadAssociations = []string{"Assignees"}
		sc.ExportCSV = true
		sc.ScopeQuery = tenantScope
		sc.Authorize = func(_ context.Context, ctrl controller.Controller, _ string, tk *mtTicket) error {
			if orgOf(ctrl) == 0 {
				return cakehttp.NewHTTPError(http.StatusUnauthorized, "no tenant")
			}
			if tk != nil && tk.OrganizationID != 0 && tk.OrganizationID != orgOf(ctrl) {
				return cakehttp.NewForbiddenError("cross-tenant")
			}
			return nil
		}
		sc.BeforeMarshal = func(ctx context.Context, ctrl controller.Controller, action string, data map[string]any) error {
			if action == "add" {
				data["requester_id"] = map[int]int{1: 2, 2: 3}[orgOf(ctrl)]
			}
			return stampTenant(ctx, ctrl, action, data)
		}
		sc.AssociationOptions = func(ctx context.Context, ctrl controller.Controller, alias string) ([]view.Option, error) {
			org := orgOf(ctrl)
			switch alias {
			case "Requesters", "Assignees":
				rows, err := f.users.Find().Where(map[string]any{"Users.organization_id": org}).List(ctx, orm.ListOptions{})
				return scaffold.OptionsFromList(rows), err
			case "Tags":
				rows, err := f.tags.Find().Where(map[string]any{"Tags.organization_id": org}).List(ctx, orm.ListOptions{})
				return scaffold.OptionsFromList(rows), err
			}
			return nil, nil
		}
	})
	// What each tenant owns, and what it must never see.
	type tenant struct {
		org, ticket, user, tag int
		own, foreign           []string
	}
	tenants := []tenant{
		{1, 1, 1, 1, []string{"Printer broken", "Alice Agent"}, []string{"Other org ticket", "Eve OtherOrg", "secret-org2"}},
		{2, 3, 3, 3, []string{"Other org ticket", "Eve OtherOrg"}, []string{"Printer broken", "Invoice question", "Alice Agent", "Bob Customer", "billing", "urgent-org1"}},
	}
	const workers, rounds = 8, 6
	var wg sync.WaitGroup
	var created [2]atomic.Int64
	errs := make(chan string, workers*rounds*16)
	for w := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			me, other := tenants[w%2], tenants[(w+1)%2]
			check := func(what string, got result, want int) {
				if got.status != want {
					errs <- fmt.Sprintf("tenant %d %s = %d %s, want %d", me.org, what, got.status, got.body, want)
				}
				for _, leak := range me.foreign {
					if strings.Contains(got.body, leak) {
						errs <- fmt.Sprintf("tenant %d %s shows %q", me.org, what, leak)
					}
				}
			}
			for round := range rounds {
				index := p.request(http.MethodGet, "/tickets", nil, me.org)
				check("index", index, http.StatusOK)
				for _, own := range me.own {
					if !strings.Contains(index.body, own) {
						errs <- fmt.Sprintf("tenant %d index misses %q", me.org, own)
					}
				}
				check("index JSON", p.request(http.MethodGet, "/tickets", ``, me.org), http.StatusOK)
				check("view", p.request(http.MethodGet, "/tickets/view/"+strconv.Itoa(me.ticket), nil, me.org), http.StatusOK)
				check("foreign view", p.request(http.MethodGet, "/tickets/view/"+strconv.Itoa(other.ticket), nil, me.org), http.StatusNotFound)
				check("foreign edit", p.request(http.MethodPut, "/tickets/edit/"+strconv.Itoa(other.ticket), `{"subject":"Hijacked"}`, me.org), http.StatusNotFound)
				check("foreign delete", p.request(http.MethodPost, "/tickets/delete/"+strconv.Itoa(other.ticket), nil, me.org), http.StatusNotFound)
				check("add form", p.request(http.MethodGet, "/tickets/add?assignee_id="+strconv.Itoa(other.user), nil, me.org), http.StatusOK)
				check("edit form", p.request(http.MethodGet, "/tickets/edit/"+strconv.Itoa(me.ticket), nil, me.org), http.StatusOK)
				check("foreign assignee", p.request(http.MethodPost, "/tickets/add", fmt.Sprintf(`{"subject":"Sneaky","priority":"low","assignee_id":%d}`, other.user), me.org), http.StatusUnprocessableEntity)
				check("foreign tag", p.request(http.MethodPost, "/tickets/add", fmt.Sprintf(`{"subject":"Sneaky","priority":"low","tag_ids":[%d,%d]}`, me.tag, other.tag), me.org), http.StatusUnprocessableEntity)
				check("no tenant", p.request(http.MethodGet, "/tickets", nil, 0), http.StatusUnauthorized)
				add := p.request(http.MethodPost, "/tickets/add", fmt.Sprintf(`{"subject":"org%d w%d r%d","priority":"low","assignee_id":%d,"tag_ids":[%d]}`, me.org, w, round, me.user, me.tag), me.org)
				check("add", add, http.StatusCreated)
				if add.status == http.StatusCreated {
					created[me.org-1].Add(1)
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}
	// Every ticket created landed in its creator's tenant, with that
	// tenant's requester, assignee and tag; nothing else was written.
	all, err := p.f.tickets.Find().Contain("Tags").All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var seen [2]int64
	for _, tk := range all {
		if tk.Subject == "Sneaky" || tk.Subject == "Hijacked" {
			t.Errorf("a rejected write was saved: %+v", tk)
		}
		if !strings.HasPrefix(tk.Subject, "org") {
			continue
		}
		me := tenants[tk.OrganizationID-1]
		seen[tk.OrganizationID-1]++
		if !strings.HasPrefix(tk.Subject, fmt.Sprintf("org%d ", me.org)) || tk.AssigneeID == nil || *tk.AssigneeID != me.user || len(tk.Tags) != 1 || tk.Tags[0].ID != me.tag || tk.RequesterID != map[int]int{1: 2, 2: 3}[me.org] {
			t.Errorf("ticket crossed tenants: %+v", tk)
		}
	}
	for i := range seen {
		if seen[i] != created[i].Load() || seen[i] != workers/2*rounds {
			t.Errorf("tenant %d: %d tickets saved, %d created, want %d", i+1, seen[i], created[i].Load(), workers/2*rounds)
		}
	}
}

// A JSON add or edit answers with the saved entity, which holds the targets
// its belongsToMany was marshalled from (and, on edit, those the form's
// selector preloaded). Being allowed to link a row is not being allowed to
// read it: the response leaves out every association ReadAssociations does
// not list, and the saved entity keeps its links.
func TestScaffoldJSONWriteHidesUnreadAssociations(t *testing.T) {
	var saved []int
	p := newPolicySite(t, func(f *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		writableAssociations(sc)
		sc.AssociationOptions = orgOptions(f)
		// AfterSave still gets the entity as it was saved, links included.
		sc.AfterSave = func(_ context.Context, _ controller.Controller, _ string, tk *mtTicket) error {
			saved = append(saved, len(tk.Tags))
			return nil
		}
	})
	leaks := []string{"billing", "urgent-org1", "secret-org2", `"tags"`, "Alice Agent", `"assignee":`}
	check := func(name string, got result, want int) {
		t.Helper()
		if got.status != want {
			t.Fatalf("%s = %d %s, want %d", name, got.status, got.body, want)
		}
		for _, leak := range leaks {
			if strings.Contains(got.body, leak) {
				t.Errorf("%s exposes %q without ReadAssociations: %s", name, leak, got.body)
			}
		}
	}

	check("add", p.request(http.MethodPost, "/tickets/add", `{"subject":"Linked","priority":"low","assignee_id":1,"tags":{"_ids":[1,2]}}`, 0), http.StatusCreated)
	if tk := p.ticket(4); len(tk.Tags) != 2 {
		t.Fatalf("add did not link the tags: %+v", tk.Tags)
	}
	check("flat add", p.request(http.MethodPost, "/tickets/add", `{"subject":"Flat","priority":"low","tag_ids":[2]}`, 0), http.StatusCreated)
	check("edit", p.request(http.MethodPut, "/tickets/edit/1", `{"subject":"Renamed","tags":{"_ids":[2]}}`, 0), http.StatusOK)
	if tk := p.ticket(1); tk.Subject != "Renamed" || len(tk.Tags) != 1 || tk.Tags[0].ID != 2 {
		t.Fatalf("edit did not save: %+v", *tk)
	}
	// An edit that does not touch the tags answers without the preloaded ones.
	check("edit of another field", p.request(http.MethodPatch, "/tickets/edit/1", `{"subject":"Renamed again"}`, 0), http.StatusOK)
	if want := []int{2, 1, 1, 1}; fmt.Sprint(saved) != fmt.Sprint(want) {
		t.Errorf("AfterSave saw %v tags, want %v: the response's projection changed the saved entity", saved, want)
	}

	// Listed in ReadAssociations, the association is part of the response.
	p.sc.ReadAssociations = []string{"Tags"}
	got := p.request(http.MethodPut, "/tickets/edit/1", `{"tags":{"_ids":[1,2]}}`, 0)
	if got.status != http.StatusOK || !strings.Contains(got.body, "billing") || !strings.Contains(got.body, "urgent-org1") {
		t.Errorf("edit with ReadAssociations=[Tags] = %d %s, want its tags", got.status, got.body)
	}
	got = p.request(http.MethodPost, "/tickets/add", `{"subject":"Read","priority":"low","tags":{"_ids":[1]}}`, 0)
	if got.status != http.StatusCreated || !strings.Contains(got.body, "billing") {
		t.Errorf("add with ReadAssociations=[Tags] = %d %s, want its tag", got.status, got.body)
	}
}

// A scope that answers with Limit(0) is the empty scope. The member lookup,
// the paginator and the CSV export set limits of their own; none of them
// brings the scope's rows back.
func TestScaffoldEmptyScopeSurvivesLimits(t *testing.T) {
	ctx := context.Background()
	empty := func(_ context.Context, _ controller.Controller, q *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
		return q.Limit(0), nil
	}
	emptyMember := func(_ context.Context, _ controller.Controller, _ string, q *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
		return q.Limit(0), nil
	}
	members := func(t *testing.T, p *policySite) {
		t.Helper()
		before := p.count()
		for _, a := range memberAttempts(1) {
			got := p.request(a.method, a.target, a.body, 0)
			missing := p.request(a.method, strings.Replace(a.target, "/1", "/999", 1), a.body, 0)
			if got.status != http.StatusNotFound || got.body != missing.body {
				t.Errorf("%s %s = %d %s, want the missing record's 404 %s", a.method, a.target, got.status, got.body, missing.body)
			}
		}
		if tk := p.ticket(1); tk.Subject != "Printer broken" || p.count() != before {
			t.Errorf("a member action wrote through the empty scope: %+v", *tk)
		}
		ctrl := &policyController{Scaffold: p.sc}
		for _, action := range []string{"view", "edit", "delete", "history"} {
			_, err := p.sc.LoadAuthorized(ctx, ctrl, action, 1)
			if _, missing := errors.AsType[*datasource.RecordNotFoundError](err); !missing {
				t.Errorf("LoadAuthorized(%s) = %v, want *datasource.RecordNotFoundError", action, err)
			}
		}
	}

	t.Run("ScopeQuery", func(t *testing.T) {
		p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
			sc.FormFields = []string{"subject", "priority"}
			sc.ExportCSV = true
			sc.ScopeQuery = empty
		})
		members(t, p)
		for _, target := range []string{"/tickets", "/tickets?page=1&limit=50", "/tickets?sort=subject"} {
			if page := p.request(http.MethodGet, target, nil, 0); page.status != http.StatusOK || strings.Contains(page.body, "Printer broken") || strings.Contains(page.body, "Invoice question") {
				t.Errorf("GET %s = %d, lists tickets of an empty scope:\n%s", target, page.status, page.body)
			}
		}
		api := p.request(http.MethodGet, "/tickets", ``, 0)
		if api.status != http.StatusOK || !strings.Contains(api.body, `"tickets":[]`) || !strings.Contains(api.body, `"total_count":0`) {
			t.Errorf("JSON index = %d %s, want no tickets and a count of 0", api.status, api.body)
		}
		csvBody := strings.TrimSpace(readResponseBodyOf(t, p, "/tickets?format=csv"))
		if lines := strings.Split(csvBody, "\r\n"); len(lines) != 1 || strings.Contains(csvBody, "Printer broken") || !strings.Contains(lines[0], "Subject") {
			t.Errorf("CSV export of an empty scope, want the header only:\n%s", csvBody)
		}
		q, err := p.sc.ScopedFind(ctx, &policyController{Scaffold: p.sc})
		if err != nil {
			t.Fatal(err)
		}
		if first, err := q.First(ctx); err != nil || first != nil {
			t.Errorf("ScopedFind().First() = %v, %v, want no ticket", first, err)
		}
	})

	t.Run("ScopeMember", func(t *testing.T) {
		p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
			sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
			sc.FormFields = []string{"subject", "priority"}
			sc.ScopeMember = emptyMember
		})
		members(t, p)
		// The collection has no scope here and is served as before.
		if page := p.request(http.MethodGet, "/tickets", nil, 0); page.status != http.StatusOK || !strings.Contains(page.body, "Printer broken") {
			t.Errorf("index = %d %s", page.status, page.body)
		}
	})
}

type skLabel struct {
	orm.Entity
	Code string `json:"code" orm:"code"`
	Name string `json:"name" orm:"name"`
}

type skNote struct {
	orm.Entity
	ID        int       `json:"id" orm:"id"`
	Title     string    `json:"title" orm:"title"`
	LabelCode *string   `json:"label_code" orm:"label_code"`
	Label     *skLabel  `json:"label,omitempty" orm:"label"`
	Labels    []skLabel `json:"labels,omitzero" orm:"labels"`
}

type skNotesController struct {
	controller.BaseController
	*scaffold.Scaffold[skNote]
}

// The identifier checked against the choices is the identifier the ORM
// marshals. With string keys a trimmed comparison would accept " a" as the
// choice "a" and then link the row whose key is " a", and take a key of
// spaces for the empty one; a scalar _ids names no collection and would be
// read by the ORM as no IDs at all, clearing the links.
func TestScaffoldAssociationIdentifiersAreExact(t *testing.T) {
	ctx := context.Background()
	name := "scaffold_sk_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN("sqlite:///" + t.TempDir() + "/sk.sqlite")
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	for _, stmt := range []string{
		`CREATE TABLE labels (code VARCHAR(20) PRIMARY KEY, name VARCHAR(60) NOT NULL)`,
		`CREATE TABLE notes (id INTEGER PRIMARY KEY AUTOINCREMENT, title VARCHAR(80) NOT NULL, label_code VARCHAR(20) NULL)`,
		`CREATE TABLE labels_notes (note_id INTEGER NOT NULL, label_code VARCHAR(20) NOT NULL, PRIMARY KEY (note_id, label_code))`,
		// Only 'a' is offered; ' a' and '  ' are rows of another tenant, say.
		`INSERT INTO labels (code, name) VALUES ('a', 'Offered'), (' a', 'padded-secret'), ('  ', 'blank-secret')`,
		`INSERT INTO notes (id, title, label_code) VALUES (1, 'First', 'a')`,
		`INSERT INTO labels_notes (note_id, label_code) VALUES (1, 'a')`,
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}
	labels := orm.NewTable[skLabel](orm.TableConfig{Alias: "Labels", Table: "labels", Connection: name, PrimaryKey: []string{"code"}, DisplayField: []string{"name"}})
	notes := orm.NewTable[skNote](orm.TableConfig{Alias: "Notes", Table: "notes", Connection: name, DisplayField: []string{"title"}})
	orm.AddBelongsTo(notes, "Label", labels, orm.BelongsToConfig{ForeignKey: []string{"label_code"}, Property: "label"})
	orm.AddBelongsToMany(notes, "Labels", labels, orm.BelongsToManyConfig{
		JoinTable:        "labels_notes",
		ForeignKey:       "note_id",
		TargetForeignKey: "label_code",
		Property:         "labels",
	})

	sc := scaffold.NewAPI(notes)
	sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
	sc.FormFields = []string{"title", "label_code", "labels"}
	sc.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) {
		return []view.Option{{Value: "a", Text: "Offered"}}, nil
	}
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	factory := controller.NewFactory().Register("Notes", func() controller.Controller {
		return &skNotesController{Scaffold: sc}
	})
	do := func(method, target, body string) result {
		t.Helper()
		hreq := httptest.NewRequest(method, target, strings.NewReader(body))
		hreq.Header.Set("Accept", "application/json")
		hreq.Header.Set("Content-Type", "application/json")
		req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
		if err != nil {
			t.Fatal(err)
		}
		q := cakehttp.NewMiddlewareQueue().Add(
			routing.NewRoutingMiddleware(routes),
			cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		)
		resp, err := cakehttp.NewRunner().Run(q, req, factory)
		if err != nil {
			return result{status: status(err), body: err.Error(), err: err}
		}
		return result{status: resp.StatusCode(), body: string(resp.Body())}
	}
	// note reads a note's label key and linked label keys from the tables.
	note := func(id int) (string, []string) {
		t.Helper()
		n, err := notes.Find().Where(map[string]any{"Notes.id": id}).Contain("Labels").FirstOrFail(ctx)
		if err != nil {
			t.Fatalf("note %d: %v", id, err)
		}
		code := "<nil>"
		if n.LabelCode != nil {
			code = *n.LabelCode
		}
		var linked []string
		for _, l := range n.Labels {
			linked = append(linked, l.Code)
		}
		return code, linked
	}
	count := func() int {
		t.Helper()
		n, err := notes.Find().Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}

	rejected := []struct{ name, body string }{
		{"padded belongsTo", `{"title":"X","label_code":" a"}`},
		{"trailing space belongsTo", `{"title":"X","label_code":"a "}`},
		{"blank belongsTo", `{"title":"X","label_code":"  "}`},
		{"padded _ids", `{"title":"X","labels":{"_ids":[" a"]}}`},
		{"blank _ids", `{"title":"X","labels":{"_ids":["  "]}}`},
		{"choice beside a blank", `{"title":"X","labels":{"_ids":["a","  "]}}`},
		{"flat padded _ids", `{"title":"X","label_ids":["a"," a"]}`},
		{"indexed padded _ids", `{"title":"X","labels":{"_ids":{"0":"a","1":" a"}}}`},
		{"scalar _ids", `{"title":"X","labels":{"_ids":"a"}}`},
		{"scalar blank _ids", `{"title":"X","labels":{"_ids":" "}}`},
		{"numeric scalar _ids", `{"title":"X","labels":{"_ids":1}}`},
		{"boolean scalar _ids", `{"title":"X","labels":{"_ids":false}}`},
		{"flat scalar _ids", `{"title":"X","label_ids":"a"}`},
	}
	before := count()
	for _, tc := range rejected {
		got := do(http.MethodPost, "/notes/add", tc.body)
		if got.status != http.StatusUnprocessableEntity || !strings.Contains(got.body, `"inScope"`) || strings.Contains(got.body, "secret") {
			t.Errorf("add %s = %d %s, want 422 inScope", tc.name, got.status, got.body)
		}
		if count() != before {
			t.Fatalf("add %s created a note", tc.name)
		}
		// On edit the note keeps its key and, a scalar _ids included, its links.
		got = do(http.MethodPut, "/notes/edit/1", tc.body)
		code, linked := note(1)
		if got.status != http.StatusUnprocessableEntity || code != "a" || fmt.Sprint(linked) != "[a]" {
			t.Fatalf("edit %s = %d %s; note 1 has label %q and links %q", tc.name, got.status, got.body, code, linked)
		}
	}

	// The exact choice is accepted, nested or flat.
	if got := do(http.MethodPost, "/notes/add", `{"title":"Second","label_code":"a","labels":{"_ids":["a"]}}`); got.status != http.StatusCreated {
		t.Fatalf("add of the choice = %d %s", got.status, got.body)
	}
	if code, linked := note(2); code != "a" || fmt.Sprint(linked) != "[a]" {
		t.Errorf("note 2 has label %q and links %q", code, linked)
	}
	if got := do(http.MethodPost, "/notes/add", `{"title":"Third","label_ids":["a"]}`); got.status != http.StatusCreated {
		t.Fatalf("flat add of the choice = %d %s", got.status, got.body)
	}
	if _, linked := note(3); fmt.Sprint(linked) != "[a]" {
		t.Errorf("note 3 links %q", linked)
	}

	// Clearing is explicit: an empty list, null, or the lone "" of a
	// multiple select's hidden input; empty entries beside IDs are dropped.
	for i, body := range []string{
		`{"labels":{"_ids":[]}}`,
		`{"labels":{"_ids":null}}`,
		`{"labels":{"_ids":""}}`,
		`{"labels":{"_ids":["",null]}}`,
	} {
		if _, err := conn.Execute(ctx, `DELETE FROM labels_notes WHERE note_id = 1`); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Execute(ctx, `INSERT INTO labels_notes (note_id, label_code) VALUES (1, 'a')`); err != nil {
			t.Fatal(err)
		}
		got := do(http.MethodPut, "/notes/edit/1", body)
		if _, linked := note(1); got.status != http.StatusOK || len(linked) != 0 {
			t.Errorf("clearing %d %s = %d %s; note 1 still links %q", i, body, got.status, got.body, linked)
		}
	}
	if got := do(http.MethodPut, "/notes/edit/1", `{"labels":{"_ids":["","a"]}}`); got.status != http.StatusOK {
		t.Fatalf("edit with an empty entry beside the choice = %d %s", got.status, got.body)
	}
	if _, linked := note(1); fmt.Sprint(linked) != "[a]" {
		t.Errorf("note 1 links %q, want [a]", linked)
	}
}
