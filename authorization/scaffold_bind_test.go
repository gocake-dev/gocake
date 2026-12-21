package authorization_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
)

type bindItem struct {
	orm.Entity
	ID      int
	OwnerID int
}

type bindCtrl struct {
	controller.BaseController
}

func TestBindScaffoldAndCheckActionScope(t *testing.T) {
	policy := authorization.NewRolePermissionPolicy(map[string]map[string]string{
		"sales": {"items.index": "own", "items.add": "all", "items.convert": "own"},
	})
	tbl := orm.NewTable[bindItem](orm.TableConfig{Alias: "Items", Table: "items"})
	s := scaffold.NewAPI(tbl)
	var prevCalled bool
	s.BeforeMarshal = func(_ context.Context, _ controller.Controller, _ string, _ map[string]any) error {
		prevCalled = true
		return nil
	}
	authorization.BindScaffold(s, policy, "items", "owner_id")

	ident := authentication.NewIdentity(map[string]any{"id": 42, "role": "sales"}, authentication.IdentityConfig{})
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/items", nil)).WithAttribute("identity", ident)
	ctrl := &bindCtrl{}
	ctrl.SetRequest(req)

	data := map[string]any{"owner_id": 999}
	if err := s.BeforeMarshal(context.Background(), ctrl, "add", data); err != nil {
		t.Fatalf("BeforeMarshal: %v", err)
	}
	if !prevCalled {
		t.Fatal("existing BeforeMarshal hook was not preserved")
	}
	if data["owner_id"] != 42 {
		t.Fatalf("owner_id = %v, want 42", data["owner_id"])
	}

	scope, gotIdent, err := authorization.CheckActionScope(context.Background(), req, policy, "items.convert")
	if err != nil || scope != "own" || gotIdent == nil {
		t.Fatalf("CheckActionScope = (%q, %v, %v), want (own, ident, nil)", scope, gotIdent, err)
	}
	if _, _, err := authorization.CheckActionScope(context.Background(), req, policy, "items.delete"); err == nil {
		t.Fatal("expected ForbiddenError for missing permission")
	}
	unauthReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/items/1/convert", nil))
	if _, _, err := authorization.CheckActionScope(context.Background(), unauthReq, policy, "items.convert"); !errors.Is(err, authentication.ErrUnauthenticated) {
		t.Fatalf("unauth CheckActionScope err = %v, want ErrUnauthenticated", err)
	}

	// RequireAction middleware attaches scope and owner *int onto the request.
	mw := authorization.RequireAction(policy, "items.convert")
	var gotOwner *int
	var gotScope string
	_, err = mw.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		gotScope = authorization.RequestScope(r)
		gotOwner = authorization.RequestOwnerInt(r)
		return cakehttp.NewResponse(), nil
	}))
	if err != nil || gotScope != "own" || gotOwner == nil || *gotOwner != 42 {
		t.Fatalf("RequireAction = (%v, %q, %v), want (nil, own, 42)", err, gotScope, gotOwner)
	}
	if _, err := authorization.RequireAction(policy, "items.delete").Process(req, cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})); err == nil {
		t.Fatal("expected ForbiddenError from RequireAction for denied permission")
	}
}

type bindDoc struct {
	orm.Entity
	ID       int    `json:"id"`
	TenantID int    `json:"tenant_id"`
	OwnerID  int    `json:"owner_id"`
	Title    string `json:"title"`
}

type bindDocsController struct {
	controller.BaseController
	*scaffold.Scaffold[bindDoc]
}

// TestBindScaffoldMemberScope serves a scaffold bound to a role policy on
// top of a tenant scope: the tenant scope survives the binding, a member
// needs the permission of its own action rather than the index permission,
// a member out of sight is the 404 of a missing one, and a member in sight
// that the action's permission does not cover is a 403.
func TestBindScaffoldMemberScope(t *testing.T) {
	name := "bind_scaffold_member_scope"
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "bind.sqlite"))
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
	for _, stmt := range []string{
		`CREATE TABLE docs (id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, owner_id INTEGER NOT NULL, title VARCHAR(80) NOT NULL)`,
		`INSERT INTO docs (id, tenant_id, owner_id, title) VALUES (1, 1, 42, 'Mine'), (2, 1, 7, 'Colleague'), (3, 2, 42, 'Other tenant')`,
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	docs := orm.NewTable[bindDoc](orm.TableConfig{Alias: "Docs", Table: "docs", Connection: name})

	policy := authorization.NewRolePermissionPolicy(map[string]map[string]string{
		// Sees and changes only its own documents.
		"member": {"docs.index": "own", "docs.view": "own", "docs.edit": "own", "docs.delete": "own"},
		// Sees every document, changes only its own.
		"editor": {"docs.index": "all", "docs.view": "all", "docs.edit": "own"},
		// May view a document it is pointed at, without listing them.
		"viewer": {"docs.view": "all"},
	})
	s := scaffold.NewAPI(docs)
	var tenantCalls int
	s.ScopeQuery = func(_ context.Context, ctrl controller.Controller, q *orm.Query[bindDoc]) (*orm.Query[bindDoc], error) {
		tenantCalls++
		return q.Where(map[string]any{"Docs.tenant_id": ctrl.(*bindDocsController).Request().HeaderLine("X-Tenant")}), nil
	}
	authorization.BindScaffold(s, policy, "docs", "owner_id")
	if s.Writes != 0 || s.AllowPublicWrites {
		t.Fatalf("BindScaffold enabled writes: Writes=%v AllowPublicWrites=%v", s.Writes, s.AllowPublicWrites)
	}
	if s.ScopeMember == nil {
		t.Fatal("BindScaffold did not install ScopeMember")
	}
	s.Writes = scaffold.AllowAllWrites
	s.FormFields = []string{"title"}

	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	factory := controller.NewFactory().Register("Docs", func() controller.Controller {
		return &bindDocsController{Scaffold: s}
	})
	// do answers the status and body (or error message) of a request by
	// role ("" for no identity) in tenant 1, as user 42.
	do := func(role, method, target, body string) (int, string) {
		t.Helper()
		hreq := httptest.NewRequest(method, target, strings.NewReader(body))
		hreq.Header.Set("Accept", "application/json")
		hreq.Header.Set("X-Tenant", "1")
		if body != "" {
			hreq.Header.Set("Content-Type", "application/json")
		}
		req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			req = req.WithAttribute("identity", authentication.NewIdentity(map[string]any{"id": 42, "role": role}, authentication.IdentityConfig{}))
		}
		q := cakehttp.NewMiddlewareQueue().Add(
			routing.NewRoutingMiddleware(routes),
			cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		)
		resp, err := cakehttp.NewRunner().Run(q, req, factory)
		if err != nil {
			if sc, ok := errors.AsType[cakehttp.StatusCoder](err); ok {
				return sc.StatusCode(), err.Error()
			}
			return 0, err.Error()
		}
		return resp.StatusCode(), string(resp.Body())
	}
	title := func(id int) string {
		t.Helper()
		doc, err := docs.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return doc.Title
	}

	cases := []struct {
		role, method, target, body string
		want                       int
	}{
		// The tenant scope installed before BindScaffold still applies, for
		// every role and every member action: identical to a missing record.
		{"editor", http.MethodGet, "/docs/view/3", "", http.StatusNotFound},
		{"editor", http.MethodPut, "/docs/edit/3", `{"title":"x"}`, http.StatusNotFound},
		{"member", http.MethodGet, "/docs/view/3", "", http.StatusNotFound},
		{"member", http.MethodPost, "/docs/delete/3", "", http.StatusNotFound},
		{"viewer", http.MethodGet, "/docs/view/3", "", http.StatusNotFound},
		// A member needs its action's permission, not the index permission.
		{"viewer", http.MethodGet, "/docs", "", http.StatusForbidden},
		{"viewer", http.MethodGet, "/docs/view/1", "", http.StatusOK},
		{"viewer", http.MethodGet, "/docs/view/2", "", http.StatusOK},
		{"viewer", http.MethodPut, "/docs/edit/1", `{"title":"x"}`, http.StatusForbidden},
		{"viewer", http.MethodPost, "/docs/delete/1", "", http.StatusForbidden},
		// Own scope without sight of the others: theirs do not exist.
		{"member", http.MethodGet, "/docs/view/1", "", http.StatusOK},
		{"member", http.MethodGet, "/docs/view/2", "", http.StatusNotFound},
		{"member", http.MethodPut, "/docs/edit/2", `{"title":"x"}`, http.StatusNotFound},
		{"member", http.MethodPost, "/docs/delete/2", "", http.StatusNotFound},
		{"member", http.MethodPut, "/docs/edit/1", `{"title":"Mine, edited"}`, http.StatusOK},
		// Sight of every record, own scope on edit: visible but forbidden.
		{"editor", http.MethodGet, "/docs/view/2", "", http.StatusOK},
		{"editor", http.MethodPut, "/docs/edit/2", `{"title":"x"}`, http.StatusForbidden},
		{"editor", http.MethodPost, "/docs/delete/2", "", http.StatusForbidden},
		{"editor", http.MethodPut, "/docs/edit/1", `{"title":"Mine, edited twice"}`, http.StatusOK},
		// No identity is denied before any lookup.
		{"", http.MethodGet, "/docs", "", http.StatusForbidden},
		{"", http.MethodGet, "/docs/view/1", "", http.StatusForbidden},
		{"", http.MethodGet, "/docs/view/999", "", http.StatusForbidden},
	}
	for _, c := range cases {
		got, body := do(c.role, c.method, c.target, c.body)
		if got != c.want {
			t.Errorf("%s %s %s = %d %s, want %d", c.role, c.method, c.target, got, body, c.want)
		}
		if c.want != http.StatusNotFound {
			continue
		}
		missing := c.target[:strings.LastIndex(c.target, "/")+1] + "999"
		if wantCode, wantBody := do(c.role, c.method, missing, c.body); got != wantCode || body != wantBody {
			t.Errorf("%s %s %s = %d %q, want the missing record's %d %q", c.role, c.method, c.target, got, body, wantCode, wantBody)
		}
	}
	if got := title(1); got != "Mine, edited twice" {
		t.Errorf("doc 1 title = %q", got)
	}
	if title(2) != "Colleague" || title(3) != "Other tenant" {
		t.Errorf("a denied request wrote: doc 2 = %q, doc 3 = %q", title(2), title(3))
	}
	if tenantCalls == 0 {
		t.Error("the tenant scope installed before BindScaffold never ran")
	}

	// The index keeps the tenant scope and the index permission's own scope.
	if code, body := do("member", http.MethodGet, "/docs", ""); code != http.StatusOK || !strings.Contains(body, "Mine") || strings.Contains(body, "Colleague") || strings.Contains(body, "Other tenant") {
		t.Errorf("member index = %d %s", code, body)
	}
	if code, body := do("editor", http.MethodGet, "/docs", ""); code != http.StatusOK || !strings.Contains(body, "Colleague") || strings.Contains(body, "Other tenant") {
		t.Errorf("editor index = %d %s", code, body)
	}

	// A ScopeMember installed before BindScaffold is preserved in turn, and
	// a nil query from an earlier scope fails closed.
	custom := scaffold.NewAPI(docs)
	var sawAction string
	custom.ScopeMember = func(_ context.Context, _ controller.Controller, action string, q *orm.Query[bindDoc]) (*orm.Query[bindDoc], error) {
		sawAction = action
		return q.Where(map[string]any{"Docs.tenant_id": 2}), nil
	}
	authorization.BindScaffold(custom, policy, "docs", "owner_id")
	ctrl := &bindDocsController{Scaffold: custom}
	ctrl.SetRequest(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/docs", nil)).
		WithAttribute("identity", authentication.NewIdentity(map[string]any{"id": 42, "role": "editor"}, authentication.IdentityConfig{})))
	if doc, err := custom.LoadAuthorized(ctx, ctrl, "view", 3); err != nil || doc.ID != 3 || sawAction != "view" {
		t.Errorf("LoadAuthorized through the earlier ScopeMember = %v, %v (action %q)", doc, err, sawAction)
	}
	if _, err := custom.LoadAuthorized(ctx, ctrl, "view", 1); err == nil {
		t.Error("the earlier ScopeMember was dropped: a record outside it loaded")
	}
	broken := scaffold.NewAPI(docs)
	broken.ScopeQuery = func(context.Context, controller.Controller, *orm.Query[bindDoc]) (*orm.Query[bindDoc], error) {
		return nil, nil
	}
	authorization.BindScaffold(broken, policy, "docs", "owner_id")
	ctrl = &bindDocsController{Scaffold: broken}
	ctrl.SetRequest(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/docs", nil)).
		WithAttribute("identity", authentication.NewIdentity(map[string]any{"id": 42, "role": "editor"}, authentication.IdentityConfig{})))
	if _, err := broken.ScopedFind(ctx, ctrl); !errors.Is(err, scaffold.ErrNilScope) {
		t.Errorf("ScopedFind over a nil scope = %v, want ErrNilScope", err)
	}
	if _, err := broken.LoadAuthorized(ctx, ctrl, "view", 1); !errors.Is(err, scaffold.ErrNilScope) {
		t.Errorf("LoadAuthorized over a nil scope = %v, want ErrNilScope", err)
	}
}

// Scope "own" needs something to tell the caller's records by. Bound
// without an ownerField, without a custom scope function and on a scaffold
// that had no scope of its own, every action of an "own" role fails closed
// with a 403: the index, the member actions and LoadAuthorized. Nothing is
// read or written, and an "all" role is served as before.
func TestBindScaffoldOwnScopeWithoutOwnerFieldFailsClosed(t *testing.T) {
	ctx := context.Background()
	policy := authorization.NewRolePermissionPolicy(map[string]map[string]string{
		"member": {"docs.index": "own", "docs.view": "own", "docs.edit": "own", "docs.delete": "own", "docs.history": "own"},
		"admin":  {"docs.index": "all", "docs.view": "all", "docs.edit": "all", "docs.delete": "all", "docs.history": "all"},
	})
	// site builds the docs table and a scaffold configure binds, and
	// returns a function sending a JSON request as user 42 with a role,
	// and one calling LoadAuthorized as that user.
	site := func(t *testing.T, configure func(s *scaffold.Scaffold[bindDoc])) (
		docs *orm.Table[bindDoc],
		do func(role, method, target, body string) (int, string),
		load func(role, action string, id int) (*bindDoc, error),
	) {
		t.Helper()
		name := "bind_scaffold_own_" + strings.ReplaceAll(t.Name(), "/", "_")
		cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "bind.sqlite"))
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
			`CREATE TABLE docs (id INTEGER PRIMARY KEY AUTOINCREMENT, tenant_id INTEGER NOT NULL, owner_id INTEGER NOT NULL, title VARCHAR(80) NOT NULL)`,
			`INSERT INTO docs (id, tenant_id, owner_id, title) VALUES (1, 1, 42, 'Mine'), (2, 1, 7, 'Colleague'), (3, 2, 42, 'Other tenant')`,
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		docs = orm.NewTable[bindDoc](orm.TableConfig{Alias: "Docs", Table: "docs", Connection: name})
		s := scaffold.NewAPI(docs)
		configure(s)
		s.Writes = scaffold.AllowAllWrites
		s.FormFields = []string{"title"}

		routes := routing.NewRouteCollection()
		routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
		factory := controller.NewFactory().Register("Docs", func() controller.Controller {
			return &bindDocsController{Scaffold: s}
		})
		identity := func(role string) authentication.Identity {
			return authentication.NewIdentity(map[string]any{"id": 42, "role": role}, authentication.IdentityConfig{})
		}
		do = func(role, method, target, body string) (int, string) {
			t.Helper()
			hreq := httptest.NewRequest(method, target, strings.NewReader(body))
			hreq.Header.Set("Accept", "application/json")
			if body != "" {
				hreq.Header.Set("Content-Type", "application/json")
			}
			req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
			if err != nil {
				t.Fatal(err)
			}
			req = req.WithAttribute("identity", identity(role))
			q := cakehttp.NewMiddlewareQueue().Add(
				routing.NewRoutingMiddleware(routes),
				cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
			)
			resp, err := cakehttp.NewRunner().Run(q, req, factory)
			if err != nil {
				if sc, ok := errors.AsType[cakehttp.StatusCoder](err); ok {
					return sc.StatusCode(), err.Error()
				}
				return 0, err.Error()
			}
			return resp.StatusCode(), string(resp.Body())
		}
		load = func(role, action string, id int) (*bindDoc, error) {
			ctrl := &bindDocsController{Scaffold: s}
			ctrl.SetRequest(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/docs", nil)).WithAttribute("identity", identity(role)))
			return s.LoadAuthorized(ctx, ctrl, action, id)
		}
		return docs, do, load
	}
	titles := func(t *testing.T, docs *orm.Table[bindDoc]) string {
		t.Helper()
		rows, err := docs.Find().OrderByAsc("Docs.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range rows {
			out = append(out, r.Title)
		}
		return strings.Join(out, ",")
	}
	forbidden := func(err error) bool {
		sc, ok := errors.AsType[cakehttp.StatusCoder](err)
		return ok && sc.StatusCode() == http.StatusForbidden
	}

	t.Run("no owner field and no scope", func(t *testing.T) {
		docs, do, load := site(t, func(s *scaffold.Scaffold[bindDoc]) {
			authorization.BindScaffold(s, policy, "docs", "")
		})
		for _, c := range []struct{ method, target, body string }{
			{http.MethodGet, "/docs", ""},
			{http.MethodGet, "/docs/view/1", ""},
			{http.MethodGet, "/docs/view/2", ""},
			{http.MethodGet, "/docs/view/3", ""},
			{http.MethodPut, "/docs/edit/1", `{"title":"Forged"}`},
			{http.MethodPut, "/docs/edit/2", `{"title":"Forged"}`},
			{http.MethodPatch, "/docs/edit/3", `{"title":"Forged"}`},
			{http.MethodPost, "/docs/delete/1", ""},
			{http.MethodDelete, "/docs/delete/2", ""},
			// A missing record is no different: nothing is looked up.
			{http.MethodGet, "/docs/view/999", ""},
		} {
			code, body := do("member", c.method, c.target, c.body)
			if code != http.StatusForbidden {
				t.Errorf("member %s %s = %d %s, want 403", c.method, c.target, code, body)
			}
			if strings.Contains(body, "Mine") || strings.Contains(body, "Colleague") || strings.Contains(body, "Other tenant") {
				t.Errorf("member %s %s exposes a record: %s", c.method, c.target, body)
			}
		}
		for _, action := range []string{"view", "edit", "delete", "history"} {
			for id := 1; id <= 3; id++ {
				if doc, err := load("member", action, id); doc != nil || !forbidden(err) {
					t.Errorf("LoadAuthorized(member, %s, %d) = %v, %v, want a 403", action, id, doc, err)
				}
			}
		}
		if got := titles(t, docs); got != "Mine,Colleague,Other tenant" {
			t.Errorf("a denied request wrote: %s", got)
		}

		// Scope "all" has no ownership to decide and is served.
		if code, body := do("admin", http.MethodGet, "/docs", ""); code != http.StatusOK || !strings.Contains(body, "Colleague") {
			t.Errorf("admin index = %d %s", code, body)
		}
		if code, body := do("admin", http.MethodPut, "/docs/edit/2", `{"title":"By admin"}`); code != http.StatusOK {
			t.Errorf("admin edit = %d %s", code, body)
		}
		if doc, err := load("admin", "history", 3); err != nil || doc == nil || doc.Title != "Other tenant" {
			t.Errorf("LoadAuthorized(admin, history, 3) = %v, %v", doc, err)
		}
	})

	// Even when a tenant-only ScopeQuery or ScopeMember was installed before
	// BindScaffold, scope "own" without an ownerField or WithCustomScope must
	// still fail closed with *authorization.ForbiddenError (403) on every action.
	t.Run("no owner field on top of a tenant scope fails closed", func(t *testing.T) {
		for _, kind := range []string{"ScopeQuery", "ScopeMember"} {
			docs, do, load := site(t, func(s *scaffold.Scaffold[bindDoc]) {
				if kind == "ScopeQuery" {
					s.ScopeQuery = func(_ context.Context, _ controller.Controller, q *orm.Query[bindDoc]) (*orm.Query[bindDoc], error) {
						return q.Where(map[string]any{"Docs.tenant_id": 1}), nil
					}
				} else {
					s.ScopeMember = func(_ context.Context, _ controller.Controller, _ string, q *orm.Query[bindDoc]) (*orm.Query[bindDoc], error) {
						return q.Where(map[string]any{"Docs.tenant_id": 1}), nil
					}
				}
				authorization.BindScaffold(s, policy, "docs", "")
			})
			for _, c := range []struct{ method, target, body string }{
				{http.MethodPost, "/docs/add", `{"title":"Added"}`},
				{http.MethodGet, "/docs/view/1", ""},
				{http.MethodGet, "/docs/view/2", ""},
				{http.MethodPut, "/docs/edit/1", `{"title":"Edited"}`},
				{http.MethodPost, "/docs/delete/1", ""},
			} {
				if code, body := do("member", c.method, c.target, c.body); code != http.StatusForbidden {
					t.Errorf("%s: member %s %s = %d %s, want 403", kind, c.method, c.target, code, body)
				}
			}
			if _, err := load("member", "history", 1); !errors.As(err, new(*authorization.ForbiddenError)) {
				t.Errorf("%s: LoadAuthorized(member, history, 1) = %v, want *authorization.ForbiddenError", kind, err)
			}
			if got := titles(t, docs); got != "Mine,Colleague,Other tenant" {
				t.Errorf("%s: docs were mutated: %s", kind, got)
			}
		}
	})

	// A custom scope function decides ownership in Authorize, after the
	// lookup: a record that is not the caller's is a 403.
	t.Run("no owner field with a custom scope function", func(t *testing.T) {
		docs, do, load := site(t, func(s *scaffold.Scaffold[bindDoc]) {
			authorization.BindScaffold(s, policy, "docs", "", authorization.WithCustomScope(
				func(_ context.Context, ident authentication.Identity, doc *bindDoc) (bool, error) {
					return doc.OwnerID == 42 && doc.TenantID == 1, nil
				}))
		})
		if code, body := do("member", http.MethodGet, "/docs/view/1", ""); code != http.StatusOK || !strings.Contains(body, "Mine") {
			t.Errorf("member view of its own = %d %s", code, body)
		}
		for _, c := range []struct{ method, target, body string }{
			{http.MethodGet, "/docs/view/2", ""},
			{http.MethodPut, "/docs/edit/2", `{"title":"Forged"}`},
			{http.MethodPost, "/docs/delete/3", ""},
		} {
			if code, body := do("member", c.method, c.target, c.body); code != http.StatusForbidden || strings.Contains(body, "Colleague") {
				t.Errorf("member %s %s = %d %s, want 403", c.method, c.target, code, body)
			}
		}
		if _, err := load("member", "history", 2); !forbidden(err) {
			t.Errorf("LoadAuthorized(member, history, 2) = %v, want a 403", err)
		}
		if got := titles(t, docs); got != "Mine,Colleague,Other tenant" {
			t.Errorf("a denied request wrote: %s", got)
		}
	})
}
