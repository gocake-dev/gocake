package scaffold_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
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

type tenantTicket struct {
	orm.Entity
	ID       int    `json:"id" orm:"id"`
	TenantID int    `json:"tenant_id" orm:"tenant_id"`
	Subject  string `json:"subject" orm:"subject"`
}

func (tenantTicket) Accessible() map[string]bool {
	return map[string]bool{"tenant_id": true, "subject": true}
}

type tenantTicketsController struct {
	controller.BaseController
	*scaffold.Scaffold[tenantTicket]
}

func TestScaffoldScopeQueryAndAuthorizeHooks(t *testing.T) {
	name := "scaffold_authz_" + t.Name()
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "authz.sqlite"))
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
	ctx := context.Background()
	if _, err := conn.Execute(ctx, `CREATE TABLE tickets (id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, subject VARCHAR(120) NOT NULL)`); err != nil {
		t.Fatal(err)
	}

	tickets := orm.NewTable[tenantTicket](orm.TableConfig{
		Alias: "Tickets", Table: "tickets", Connection: name,
	})
	t1 := &tenantTicket{TenantID: 1, Subject: "Alpha Printer"}
	t2 := &tenantTicket{TenantID: 2, Subject: "Beta Secret"}
	if _, err := tickets.Save(ctx, t1); err != nil {
		t.Fatal(err)
	}
	if _, err := tickets.Save(ctx, t2); err != nil {
		t.Fatal(err)
	}

	activeTenant := 1
	allowAdd := true
	sc := opened(t, tickets, scaffold.New(tickets))
	sc.ScopeQuery = func(_ context.Context, _ controller.Controller, q *orm.Query[tenantTicket]) (*orm.Query[tenantTicket], error) {
		return q.Where(map[string]any{"Tickets.tenant_id": activeTenant}), nil
	}
	sc.Authorize = func(_ context.Context, _ controller.Controller, action string, entity *tenantTicket) error {
		if action == "add" {
			if !allowAdd {
				return cakehttp.NewForbiddenError("cannot add tickets")
			}
			return nil
		}
		if entity != nil && entity.TenantID != activeTenant {
			return cakehttp.NewForbiddenError("cross-tenant access denied")
		}
		return nil
	}

	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	fsys := fstest.MapFS{"layout/default.html": {Data: []byte(`{{fetch "content"}}`)}}
	factory := controller.NewFactory().SetTemplates(view.NewTemplates(fsys, false))
	factory.Register("Tickets", func() controller.Controller {
		return &tenantTicketsController{Scaffold: sc}
	})

	do := func(method, target string, form url.Values) (*cakehttp.Response, error) {
		var body *strings.Reader
		if form != nil {
			body = strings.NewReader(form.Encode())
		} else {
			body = strings.NewReader("")
		}
		hreq := httptest.NewRequest(method, target, body)
		if form != nil {
			hreq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
		req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
		if err != nil {
			t.Fatal(err)
		}
		mw := routing.NewRoutingMiddleware(routes)
		return mw.Process(req, factory)
	}

	// 1. Index scopes to tenant 1 only.
	resp, err := do(http.MethodGet, "/tickets", nil)
	if err != nil {
		t.Fatalf("GET /tickets: %v", err)
	}
	html := string(resp.Body())
	if !strings.Contains(html, "Alpha Printer") || strings.Contains(html, "Beta Secret") {
		t.Fatalf("index did not scope to tenant 1:\n%s", html)
	}

	// 2. View own tenant record succeeds; a cross-tenant record is outside
	// the member scope and answers 404, exactly as a missing one.
	resp, err = do(http.MethodGet, "/tickets/view/1", nil)
	if err != nil {
		t.Fatalf("GET /tickets/view/1: %v", err)
	}
	if !strings.Contains(string(resp.Body()), "Alpha Printer") {
		t.Fatalf("GET /tickets/view/1 body=%s", string(resp.Body()))
	}
	var forbidden *cakehttp.HTTPError
	sameAsMissing := func(method, action string, form url.Values) {
		t.Helper()
		_, missing := do(method, "/tickets/"+action+"/999", form)
		_, foreign := do(method, "/tickets/"+action+"/2", form)
		var httpErr *cakehttp.HTTPError
		if !errors.As(foreign, &httpErr) || httpErr.StatusCode() != http.StatusNotFound || missing == nil || foreign.Error() != missing.Error() {
			t.Fatalf("%s /tickets/%s/2: err=%v, want the 404 of a missing record (%v)", method, action, foreign, missing)
		}
	}
	sameAsMissing(http.MethodGet, "view", nil)

	// 3. Edit and delete on a cross-tenant record answer 404 and do not mutate DB.
	sameAsMissing(http.MethodGet, "edit", nil)
	sameAsMissing(http.MethodPost, "edit", url.Values{"subject": {"Hijacked"}})
	sameAsMissing(http.MethodPost, "delete", nil)
	stillThere, err := tickets.Get(ctx, t2.ID)
	if err != nil || stillThere.Subject != "Beta Secret" {
		t.Fatalf("cross-tenant ticket was modified/deleted: %+v, %v", stillThere, err)
	}

	// 4. Add respects Authorize on both GET and POST.
	allowAdd = false
	if _, err := do(http.MethodGet, "/tickets/add", nil); !errors.As(err, &forbidden) || forbidden.StatusCode() != http.StatusForbidden {
		t.Fatalf("GET /tickets/add denied: err=%v, want 403", err)
	}
	if _, err := do(http.MethodPost, "/tickets/add", url.Values{"tenant_id": {"1"}, "subject": {"Blocked"}}); !errors.As(err, &forbidden) || forbidden.StatusCode() != http.StatusForbidden {
		t.Fatalf("POST /tickets/add denied: err=%v, want 403", err)
	}
}
