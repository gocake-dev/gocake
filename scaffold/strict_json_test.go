package scaffold_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/validation"
)

// strictSite is a policy site whose tickets scaffold is a JSON API with
// writable associations, the options of organization 1 and the tenant
// stamped by BeforeMarshal.
func strictSite(t *testing.T, strict bool) *policySite {
	t.Helper()
	return newPolicySite(t, func(f *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		writableAssociations(sc)
		sc.JSON = true
		sc.StrictJSON = strict
		sc.AssociationOptions = orgOptions(f)
	})
}

// send sends body with the given Content-Type ("" for none).
func (p *policySite) send(method, target, contentType, body string) result {
	p.t.Helper()
	hreq := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		hreq.Header.Set("Content-Type", contentType)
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

// A successful JSON delete answers 200 {"deleted":true} unless
// DeleteNoContent opts into an empty 204; a conflict and a missing record
// answer alike under both.
func TestScaffoldDeleteNoContent(t *testing.T) {
	for _, noContent := range []bool{false, true} {
		p := strictSite(t, false)
		p.sc.DeleteNoContent = noContent
		got := p.request(http.MethodDelete, "/tickets/delete/1", "", 0)
		if noContent {
			if got.status != http.StatusNoContent || got.body != "" {
				t.Errorf("DeleteNoContent: DELETE = %d %q, want an empty 204", got.status, got.body)
			}
		} else if got.status != http.StatusOK || got.body != `{"deleted":true}` {
			t.Errorf("default: DELETE = %d %q, want 200 {\"deleted\":true}", got.status, got.body)
		}
		if got := p.request(http.MethodDelete, "/tickets/delete/1", "", 0); got.status != http.StatusNotFound {
			t.Errorf("noContent=%v: DELETE of a deleted record = %d %s, want 404", noContent, got.status, got.body)
		}
		// Ticket 2 has a comment whose foreign key restricts the delete.
		if got := p.request(http.MethodDelete, "/tickets/delete/2", "", 0); got.status != http.StatusConflict || !strings.Contains(got.body, `"error"`) {
			t.Errorf("noContent=%v: DELETE of a referenced record = %d %s, want 409", noContent, got.status, got.body)
		}
	}
}

// DeleteNoContent leaves the HTML delete as it is: a flash and a redirect.
func TestScaffoldDeleteNoContentKeepsHTML(t *testing.T) {
	p := newPolicySite(t, func(_ *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		writableAssociations(sc)
		sc.DeleteNoContent = true
	})
	got := p.request(http.MethodPost, "/tickets/delete/1", url.Values{}, 0)
	if got.status != http.StatusFound {
		t.Fatalf("HTML POST delete = %d %s, want a 302 redirect", got.status, got.body)
	}
}

// Strict JSON writes refuse a body that is not one JSON object with 400
// and a body that is not JSON with 415, before anything is saved.
func TestScaffoldStrictJSONRejectsBadBodies(t *testing.T) {
	p := strictSite(t, true)
	before := p.count()
	for _, tc := range []struct {
		name, contentType, body string
		want                    int
	}{
		{"plain text", "text/plain", `{"subject":"X","priority":"low"}`, http.StatusUnsupportedMediaType},
		{"form", "application/x-www-form-urlencoded", "subject=X&priority=low", http.StatusUnsupportedMediaType},
		{"no content type", "", `{"subject":"X","priority":"low"}`, http.StatusUnsupportedMediaType},
		{"malformed", "application/json", `{"subject":`, http.StatusBadRequest},
		{"empty", "application/json", ``, http.StatusBadRequest},
		{"blank", "application/json", `  `, http.StatusBadRequest},
		{"null", "application/json", `null`, http.StatusBadRequest},
		{"scalar", "application/json", `"subject"`, http.StatusBadRequest},
		{"number", "application/json", `7`, http.StatusBadRequest},
		{"array", "application/json", `[{"subject":"X","priority":"low"}]`, http.StatusBadRequest},
		{"trailing document", "application/json", `{"subject":"X","priority":"low"} {"subject":"Y"}`, http.StatusBadRequest},
		{"trailing garbage", "application/json; charset=utf-8", `{"subject":"X","priority":"low"} x`, http.StatusBadRequest},
	} {
		for _, target := range []struct{ method, path string }{
			{http.MethodPost, "/tickets/add"},
			{http.MethodPatch, "/tickets/edit/1"},
		} {
			got := p.send(target.method, target.path, tc.contentType, tc.body)
			if got.status != tc.want {
				t.Errorf("%s: %s %s = %d %s, want %d", tc.name, target.method, target.path, got.status, got.body, tc.want)
			}
		}
	}
	if tk := p.ticket(1); p.count() != before || tk.Subject != "Printer broken" {
		t.Fatalf("a refused strict write reached the database: %+v", *tk)
	}
}

// Strict JSON writes name every submitted property they do not accept:
// unknownField for a property the resource does not have, notWritable for
// one it has but the request may not set, invalidAssociation for nested
// association data of the wrong shape. Submitted values are never echoed.
func TestScaffoldStrictJSONRejectsFields(t *testing.T) {
	p := strictSite(t, true)
	before := p.count()
	const secret = "hunter2-do-not-echo"
	for _, tc := range []struct {
		name, body, field, rule string
	}{
		{"unknown", `{"subject":"X","priority":"low","nope":"` + secret + `"}`, "nope", "unknownField"},
		{"unknown nested", `{"subject":"X","priority":"low","meta":{"token":"` + secret + `"}}`, "meta", "unknownField"},
		{"primary key", `{"id":99,"subject":"X","priority":"low"}`, "id", "notWritable"},
		{"tenant", `{"subject":"X","priority":"low","organization_id":2}`, "organization_id", "notWritable"},
		{"owner", `{"subject":"X","priority":"low","requester_id":3}`, "requester_id", "notWritable"},
		{"column outside the allowlist", `{"subject":"X","priority":"low","status":"` + secret + `"}`, "status", "notWritable"},
		{"nested record", `{"subject":"X","priority":"low","requester":{"id":3,"name":"` + secret + `"}}`, "requester", "notWritable"},
		{"nested writable target", `{"subject":"X","priority":"low","assignee":{"id":3}}`, "assignee", "notWritable"},
		{"association list", `{"subject":"X","priority":"low","tags":[1]}`, "tags", "invalidAssociation"},
		{"association records", `{"subject":"X","priority":"low","tags":[{"id":1,"name":"` + secret + `"}]}`, "tags", "invalidAssociation"},
		{"association extra key", `{"subject":"X","priority":"low","tags":{"_ids":[1],"name":"` + secret + `"}}`, "tags", "invalidAssociation"},
		{"association without ids", `{"subject":"X","priority":"low","tags":{}}`, "tags", "invalidAssociation"},
		{"association nested ids", `{"subject":"X","priority":"low","tags":{"_ids":[{"id":1}]}}`, "tags", "invalidAssociation"},
		{"association scalar ids", `{"subject":"X","priority":"low","tags":{"_ids":1}}`, "tags", "invalidAssociation"},
		{"flat ids scalar", `{"subject":"X","priority":"low","tag_ids":"1"}`, "tag_ids", "invalidAssociation"},
		{"flat ids nested", `{"subject":"X","priority":"low","tag_ids":[[1]]}`, "tag_ids", "invalidAssociation"},
		{"foreign key object", `{"subject":"X","priority":"low","assignee_id":{"id":1}}`, "assignee_id", "invalidAssociation"},
	} {
		for _, target := range []struct{ method, path string }{
			{http.MethodPost, "/tickets/add"},
			{http.MethodPut, "/tickets/edit/1"},
		} {
			got := p.send(target.method, target.path, "application/json", tc.body)
			if got.status != http.StatusUnprocessableEntity {
				t.Errorf("%s: %s = %d %s, want 422", tc.name, target.method, got.status, got.body)
				continue
			}
			var payload struct {
				Errors map[string]map[string]string `json:"errors"`
			}
			if err := json.Unmarshal([]byte(got.body), &payload); err != nil {
				t.Errorf("%s: %s body %s: %v", tc.name, target.method, got.body, err)
				continue
			}
			if msg := payload.Errors[tc.field][tc.rule]; msg == "" || len(payload.Errors) != 1 {
				t.Errorf("%s: %s errors = %s, want only %s.%s", tc.name, target.method, got.body, tc.field, tc.rule)
			}
			if strings.Contains(got.body, secret) {
				t.Errorf("%s: %s echoed a submitted value: %s", tc.name, target.method, got.body)
			}
		}
	}
	if tk := p.ticket(1); p.count() != before || tk.Subject != "Printer broken" || tk.Status != "open" {
		t.Fatalf("a refused strict write reached the database: %+v", *tk)
	}
}

// Every refused property is reported at once.
func TestScaffoldStrictJSONReportsAllFields(t *testing.T) {
	p := strictSite(t, true)
	got := p.send(http.MethodPost, "/tickets/add", "application/json", `{"subject":"X","id":4,"nope":1,"tags":[1]}`)
	for _, want := range []string{`"id":{"notWritable":`, `"nope":{"unknownField":`, `"tags":{"invalidAssociation":`} {
		if got.status != http.StatusUnprocessableEntity || !strings.Contains(got.body, want) {
			t.Errorf("POST = %d %s, want 422 with %s", got.status, got.body, want)
		}
	}
}

// A well-formed strict write is served as an ordinary one: association
// IDs outside the options are still inScope, validation still runs, and a
// PATCH leaves the fields it does not name alone.
func TestScaffoldStrictJSONAcceptsWritableFields(t *testing.T) {
	p := strictSite(t, true)
	before := p.count()

	got := p.send(http.MethodPost, "/tickets/add", "application/json; charset=UTF-8", `{"subject":"Strict","priority":"low","assignee_id":1,"tags":{"_ids":[1,2]}}`)
	if got.status != http.StatusCreated || p.count() != before+1 {
		t.Fatalf("strict POST = %d %s, want 201", got.status, got.body)
	}
	got = p.send(http.MethodPost, "/tickets/add", "application/vnd.api+json", `{"subject":"Flat","priority":"low","assignee_id":null,"tag_ids":[1]}`)
	if got.status != http.StatusCreated {
		t.Fatalf("strict POST with flat ids = %d %s, want 201", got.status, got.body)
	}

	for _, body := range []string{
		`{"subject":"X","priority":"low","tags":{"_ids":[3]}}`,
		`{"subject":"X","priority":"low","tag_ids":[3]}`,
		`{"subject":"X","priority":"low","assignee_id":3}`,
	} {
		if got := p.send(http.MethodPost, "/tickets/add", "application/json", body); got.status != http.StatusUnprocessableEntity || !strings.Contains(got.body, `"inScope"`) {
			t.Errorf("POST %s = %d %s, want 422 inScope", body, got.status, got.body)
		}
	}

	// An explicit empty string reaches the validator rather than being
	// treated as omitted.
	got = p.send(http.MethodPatch, "/tickets/edit/1", "application/json", `{"subject":""}`)
	if got.status != http.StatusUnprocessableEntity || !strings.Contains(got.body, `"subject":{`) || !strings.Contains(got.body, "Subject is required") {
		t.Fatalf("PATCH empty subject = %d %s, want the validator's 422", got.status, got.body)
	}

	got = p.send(http.MethodPatch, "/tickets/edit/1", "application/json", `{"priority":"low"}`)
	if got.status != http.StatusOK {
		t.Fatalf("strict PATCH = %d %s, want 200", got.status, got.body)
	}
	tk := p.ticket(1)
	if tk.Priority != "low" || tk.Subject != "Printer broken" || tk.Status != "open" || tk.AssigneeID == nil || *tk.AssigneeID != 1 || len(tk.Tags) != 1 {
		t.Fatalf("PATCH changed fields it did not name: %+v", *tk)
	}

	// An explicit null clears the key; an explicit empty list clears the tags.
	got = p.send(http.MethodPatch, "/tickets/edit/1", "application/json", `{"assignee_id":null,"tags":{"_ids":[]}}`)
	if tk := p.ticket(1); got.status != http.StatusOK || tk.AssigneeID != nil || len(tk.Tags) != 0 {
		t.Fatalf("PATCH null key and empty tags = %d %s: %+v", got.status, got.body, *tk)
	}
}

// BeforeScaffold narrows what a strict write accepts, as it narrows the form.
func TestScaffoldStrictJSONHonorsNarrowedFields(t *testing.T) {
	p := strictSite(t, true)
	p.narrow = []string{"subject"}
	got := p.send(http.MethodPatch, "/tickets/edit/1", "application/json", `{"priority":"low"}`)
	if got.status != http.StatusUnprocessableEntity || !strings.Contains(got.body, `"priority":{"notWritable":`) {
		t.Fatalf("PATCH of a narrowed field = %d %s, want 422 notWritable", got.status, got.body)
	}
}

// Without StrictJSON a JSON write stays permissive: properties the form
// does not hold are dropped, not refused.
func TestScaffoldPermissiveJSONRemains(t *testing.T) {
	p := strictSite(t, false)
	before := p.count()
	got := p.send(http.MethodPost, "/tickets/add", "application/json", `{"subject":"Loose","priority":"low","nope":1,"id":99,"organization_id":2,"status":"closed"}`)
	if got.status != http.StatusCreated || p.count() != before+1 {
		t.Fatalf("permissive POST = %d %s, want 201", got.status, got.body)
	}
	created, err := p.f.tickets.Find().Where(map[string]any{"Tickets.subject": "Loose"}).FirstOrFail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if created.ID == 99 || created.OrganizationID != 1 || created.Status != "open" {
		t.Fatalf("permissive POST wrote a dropped field: %+v", *created)
	}
}

// StrictJSON does not reach HTML forms: a form post with fields the form
// does not hold is served as before.
func TestScaffoldStrictJSONKeepsHTMLForms(t *testing.T) {
	p := newPolicySite(t, func(f *mtFixture, sc *scaffold.Scaffold[mtTicket]) {
		writableAssociations(sc)
		sc.StrictJSON = true
		sc.AssociationOptions = orgOptions(f)
	})
	before := p.count()
	got := p.request(http.MethodPost, "/tickets/add", url.Values{"subject": {"Form"}, "priority": {"low"}, "nope": {"1"}, "id": {"99"}}, 0)
	if got.status != http.StatusFound || p.count() != before+1 {
		t.Fatalf("HTML form POST = %d %s, want a 302 redirect", got.status, got.body)
	}
}

type strictItem struct {
	orm.Entity
	ID    int    `json:"id" orm:"id"`
	Name  string `json:"name" orm:"name"`
	Done  bool   `json:"done" orm:"done"`
	Qty   int    `json:"qty" orm:"qty"`
	Note  string `json:"note" orm:"note"`
	Token string `json:"-" orm:"token"`
}

type strictItemsController struct {
	controller.BaseController
	*scaffold.Scaffold[strictItem]
}

// strictItemsServer serves a strict headless Items API over a real server,
// seeded with one item whose every field is non-zero.
func strictItemsServer(t *testing.T) (*cakehttp.Server, *orm.Table[strictItem]) {
	t.Helper()
	connName := "strict_items_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(connName)
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })
	tbl := orm.NewTable[strictItem](orm.TableConfig{Alias: "Items", Table: "items", Connection: connName})
	v := validation.NewValidator()
	v.NotEmptyString("name", validation.Message("Name is required."))
	tbl.SetValidator(orm.DefaultValidator, v)
	conn, err := tbl.Connection()
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE items (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL, done BOOLEAN NOT NULL DEFAULT 0, qty INTEGER NOT NULL DEFAULT 0, note TEXT NOT NULL DEFAULT '', token TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO items (id, name, done, qty, note, token) VALUES (1, 'Seed', 1, 5, 'keep', 'seed-token')`,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).Scope("/api/v1", nil, func(v1 *routing.RouteBuilder) {
		v1.Resources("Items", routing.ResourceOptions{ID: routing.IDPattern}, nil)
	})
	factory := controller.NewFactory().Register("Items", func() controller.Controller {
		s := scaffold.NewAPI(tbl)
		s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
		s.FormFields = []string{"name", "done", "qty", "note", "token"}
		s.DeleteNoContent = true
		s.StrictJSON = true
		return &strictItemsController{Scaffold: s}
	})
	return cakehttp.NewServer(&headlessApp{routes: routes, controllers: factory}, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler)), tbl
}

func serveJSON(srv http.Handler, method, target, contentType, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

// Explicit false, 0 and "" are values, not omissions: a strict PATCH
// writes them, and leaves alone the fields it does not name.
func TestScaffoldStrictJSONPreservesZeroValues(t *testing.T) {
	srv, tbl := strictItemsServer(t)
	item := func() *strictItem {
		t.Helper()
		it, err := tbl.Get(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		return it
	}

	rec := serveJSON(srv, http.MethodPatch, "/api/v1/items/1", "application/json", `{"done":false}`)
	if it := item(); rec.Code != http.StatusOK || it.Done || it.Qty != 5 || it.Note != "keep" || it.Name != "Seed" {
		t.Fatalf("PATCH done=false = %d %s: %+v", rec.Code, rec.Body.String(), *it)
	}
	rec = serveJSON(srv, http.MethodPatch, "/api/v1/items/1", "application/json", `{"qty":0,"note":""}`)
	if it := item(); rec.Code != http.StatusOK || it.Qty != 0 || it.Note != "" || it.Name != "Seed" {
		t.Fatalf("PATCH qty=0 note=\"\" = %d %s: %+v", rec.Code, rec.Body.String(), *it)
	}
	rec = serveJSON(srv, http.MethodPost, "/api/v1/items", "application/json", `{"name":"Zero","done":false,"qty":0,"note":""}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"done":false`) || !strings.Contains(rec.Body.String(), `"qty":0`) {
		t.Fatalf("POST zero values = %d %s", rec.Code, rec.Body.String())
	}
	rec = serveJSON(srv, http.MethodPost, "/api/v1/items", "application/json", `{"name":""}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `{"errors":{"name":{`) {
		t.Fatalf("POST empty name = %d %s, want the validator's 422", rec.Code, rec.Body.String())
	}
}

// Over a real server the refusals are the documented statuses, a hidden
// field is not writable although the allowlist names it, and the 204 has
// neither a body nor a content type.
func TestScaffoldStrictJSONOverHTTP(t *testing.T) {
	srv, _ := strictItemsServer(t)
	const secret = "s3cr3t-token-value"
	for _, tc := range []struct {
		name, method, target, contentType, body string
		want                                    int
		contains                                string
	}{
		{"not JSON", http.MethodPost, "/api/v1/items", "text/plain", `{"name":"X"}`, http.StatusUnsupportedMediaType, ""},
		{"malformed", http.MethodPost, "/api/v1/items", "application/json", `{"name":`, http.StatusBadRequest, ""},
		{"array", http.MethodPut, "/api/v1/items/1", "application/json", `[]`, http.StatusBadRequest, ""},
		{"unknown", http.MethodPost, "/api/v1/items", "application/json", `{"name":"X","color":"` + secret + `"}`, http.StatusUnprocessableEntity, `{"errors":{"color":{"unknownField":`},
		{"hidden", http.MethodPatch, "/api/v1/items/1", "application/json", `{"token":"` + secret + `"}`, http.StatusUnprocessableEntity, `{"errors":{"token":{"notWritable":`},
		{"primary key", http.MethodPatch, "/api/v1/items/1", "application/json", `{"id":2}`, http.StatusUnprocessableEntity, `{"errors":{"id":{"notWritable":`},
		{"missing", http.MethodPatch, "/api/v1/items/99", "application/json", `{"name":"X"}`, http.StatusNotFound, ""},
	} {
		rec := serveJSON(srv, tc.method, tc.target, tc.contentType, tc.body)
		if rec.Code != tc.want || !strings.Contains(rec.Body.String(), tc.contains) {
			t.Errorf("%s: %s %s = %d %s, want %d containing %q", tc.name, tc.method, tc.target, rec.Code, rec.Body.String(), tc.want, tc.contains)
		}
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("%s: the response echoed a submitted value: %s", tc.name, rec.Body.String())
		}
	}

	rec := serveJSON(srv, http.MethodDelete, "/api/v1/items/1", "", "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 || rec.Header().Get("Content-Type") != "" {
		t.Fatalf("DELETE = %d %q (Content-Type %q), want an empty 204", rec.Code, rec.Body.String(), rec.Header().Get("Content-Type"))
	}
}
