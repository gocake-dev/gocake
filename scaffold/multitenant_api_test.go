package scaffold_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

type mtUser struct {
	orm.Entity
	ID             int    `json:"id" orm:"id"`
	OrganizationID int    `json:"organization_id" orm:"organization_id"`
	Name           string `json:"name" orm:"name"`
	Role           string `json:"role" orm:"role"`
	PasswordHash   string `json:"-" orm:"password_hash"`
	APIToken       string `json:"-" orm:"api_token"`
}

type mtTag struct {
	orm.Entity
	ID             int    `json:"id" orm:"id"`
	OrganizationID int    `json:"organization_id" orm:"organization_id"`
	Name           string `json:"name" orm:"name"`
}

type mtTicket struct {
	orm.Entity
	ID             int     `json:"id" orm:"id"`
	OrganizationID int     `json:"organization_id" orm:"organization_id"`
	RequesterID    int     `json:"requester_id" orm:"requester_id"`
	AssigneeID     *int    `json:"assignee_id" orm:"assignee_id"`
	Subject        string  `json:"subject" orm:"subject"`
	Status         string  `json:"status" orm:"status"`
	Priority       string  `json:"priority" orm:"priority"`
	Requester      *mtUser `json:"requester,omitempty" orm:"requester"`
	Assignee       *mtUser `json:"assignee,omitempty" orm:"assignee"`
	Tags           []mtTag `json:"tags,omitzero" orm:"tags"`
}

// Accessible intentionally omits organization_id and requester_id to prove
// BeforeMarshal can still inject server-owned fields safely.
func (mtTicket) Accessible() map[string]bool {
	return map[string]bool{
		"subject":     true,
		"status":      true,
		"priority":    true,
		"assignee_id": true,
	}
}

type mtTicketsController struct {
	controller.BaseController
	*scaffold.Scaffold[mtTicket]
}

type mtFixture struct {
	users   *orm.Table[mtUser]
	tags    *orm.Table[mtTag]
	tickets *orm.Table[mtTicket]
	conn    *database.Connection
}

func setupMTFixture(t *testing.T) *mtFixture {
	t.Helper()
	name := "scaffold_mt_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "mt.sqlite"))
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
	stmts := []string{
		`PRAGMA foreign_keys = ON`,
		`CREATE TABLE users (id INTEGER PRIMARY KEY AUTOINCREMENT, organization_id INTEGER NOT NULL, name VARCHAR(100) NOT NULL, role VARCHAR(30) NOT NULL, password_hash VARCHAR(255) NOT NULL, api_token VARCHAR(255) NOT NULL)`,
		`CREATE TABLE tags (id INTEGER PRIMARY KEY AUTOINCREMENT, organization_id INTEGER NOT NULL, name VARCHAR(60) NOT NULL)`,
		`CREATE TABLE tickets (id INTEGER PRIMARY KEY AUTOINCREMENT, organization_id INTEGER NOT NULL, requester_id INTEGER NOT NULL, assignee_id INTEGER NULL, subject VARCHAR(160) NOT NULL, status VARCHAR(30) NOT NULL, priority VARCHAR(30) NOT NULL)`,
		`CREATE TABLE tags_tickets (ticket_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (ticket_id, tag_id))`,
		`CREATE TABLE comments (id INTEGER PRIMARY KEY AUTOINCREMENT, ticket_id INTEGER NOT NULL REFERENCES tickets(id) ON DELETE RESTRICT, body TEXT NOT NULL)`,
		`INSERT INTO users (id, organization_id, name, role, password_hash, api_token) VALUES
			(1, 1, 'Alice Agent', 'agent', 'secret-hash-1', 'secret-token-1'),
			(2, 1, 'Bob Customer', 'customer', 'secret-hash-2', 'secret-token-2'),
			(3, 2, 'Eve OtherOrg', 'agent', 'secret-hash-3', 'secret-token-3')`,
		`INSERT INTO tags (id, organization_id, name) VALUES
			(1, 1, 'billing'),
			(2, 1, 'urgent-org1'),
			(3, 2, 'secret-org2')`,
		`INSERT INTO tickets (id, organization_id, requester_id, assignee_id, subject, status, priority) VALUES
			(1, 1, 2, 1, 'Printer broken', 'open', 'high'),
			(2, 1, 2, NULL, 'Invoice question', 'closed', 'low'),
			(3, 2, 3, 3, 'Other org ticket', 'open', 'urgent')`,
		`INSERT INTO tags_tickets (ticket_id, tag_id) VALUES (1, 1)`,
		`INSERT INTO comments (ticket_id, body) VALUES (2, 'Cannot delete me via FK')`,
	}
	for _, stmt := range stmts {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatalf("exec %q: %v", stmt, err)
		}
	}

	users := orm.NewTable[mtUser](orm.TableConfig{Alias: "Users", Table: "users", Connection: name, DisplayField: []string{"name"}})
	tags := orm.NewTable[mtTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: name, DisplayField: []string{"name"}})
	tickets := orm.NewTable[mtTicket](orm.TableConfig{Alias: "Tickets", Table: "tickets", Connection: name, DisplayField: []string{"subject"}})
	v := validation.NewValidator()
	v.NotEmptyString("subject", validation.Message("Subject is required")).
		InList("priority", []any{"low", "normal", "high", "urgent"}, validation.Message("Invalid priority")).
		InList("status", []any{"open", "closed"}, validation.Message("Invalid status"))
	tickets.SetValidator(orm.DefaultValidator, v)
	orm.AddBelongsTo(tickets, "Requesters", users, orm.BelongsToConfig{ForeignKey: []string{"requester_id"}, Property: "requester"})
	orm.AddBelongsTo(tickets, "Assignees", users, orm.BelongsToConfig{ForeignKey: []string{"assignee_id"}, Property: "assignee"})
	orm.AddBelongsToMany(tickets, "Tags", tags, orm.BelongsToManyConfig{
		JoinTable:        "tags_tickets",
		ForeignKey:       "ticket_id",
		TargetForeignKey: "tag_id",
		Property:         "tags",
	})

	return &mtFixture{users: users, tags: tags, tickets: tickets, conn: conn}
}

func TestScaffoldMultiTenantHooksFieldsFiltersAndScopedAssociations(t *testing.T) {
	f := setupMTFixture(t)
	ctx := context.Background()

	activeOrg := 1
	activeUser := 2
	var afterSaved []struct {
		action string
		id     int
	}

	sc := opened(t, f.tickets, scaffold.New(f.tickets))
	sc.Paginate = paging.Settings{Order: []paging.Order{{Field: "Tickets.id", Direction: paging.Asc}}}
	sc.IndexFields = []string{"subject", "status", "priority", "assignee_id"}
	sc.AddFields = []string{"subject", "priority", "tags"}
	sc.EditFields = []string{"subject", "status", "priority", "assignee_id", "tags"}
	sc.ScopeQuery = func(_ context.Context, _ controller.Controller, q *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
		return q.Where(map[string]any{"Tickets.organization_id": activeOrg}), nil
	}
	sc.Authorize = func(_ context.Context, _ controller.Controller, _ string, entity *mtTicket) error {
		if entity != nil && entity.OrganizationID != 0 && entity.OrganizationID != activeOrg {
			return cakehttp.NewForbiddenError("cross-tenant denied")
		}
		return nil
	}
	sc.BeforeMarshal = func(_ context.Context, _ controller.Controller, action string, data map[string]any) error {
		if action == "add" {
			data["organization_id"] = activeOrg
			data["requester_id"] = activeUser
			data["status"] = "open"
		}
		return nil
	}
	sc.AfterSave = func(_ context.Context, _ controller.Controller, action string, entity *mtTicket) error {
		afterSaved = append(afterSaved, struct {
			action string
			id     int
		}{action: action, id: entity.ID})
		return nil
	}
	sc.AssociationOptions = func(ctx context.Context, _ controller.Controller, assoc string) ([]view.Option, error) {
		switch assoc {
		case "Requesters":
			// BeforeMarshal stamps requester_id; an injected association
			// value is validated like a submitted one.
			return []view.Option{{Value: strconv.Itoa(activeUser), Text: "self"}}, nil
		case "Assignees":
			entries, err := f.users.Find().
				Where(map[string]any{"Users.organization_id": activeOrg, "Users.role": "agent"}).
				List(ctx, orm.ListOptions{})
			return scaffold.OptionsFromList(entries), err
		case "Tags":
			entries, err := f.tags.Find().
				Where(map[string]any{"Tags.organization_id": activeOrg}).
				List(ctx, orm.ListOptions{})
			return scaffold.OptionsFromList(entries), err
		}
		return nil, nil
	}
	sc.Filters = []scaffold.Filter{
		{
			Field: "status",
			Options: []view.Option{
				{Value: "open", Text: "Open"},
				{Value: "closed", Text: "Closed"},
			},
		},
		{
			Field: "priority",
			Options: []view.Option{
				{Value: "low", Text: "Low"},
				{Value: "normal", Text: "Normal"},
				{Value: "high", Text: "High"},
				{Value: "urgent", Text: "Urgent"},
			},
		},
		{
			Field: "subject",
			Mode:  scaffold.FilterSearch,
			Param: "q",
			Label: "Search Subject",
		},
	}

	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	fsys := fstest.MapFS{"layout/default.html": {Data: []byte(`{{fetch "content"}}`)}}
	factory := controller.NewFactory().SetTemplates(view.NewTemplates(fsys, false))
	factory.Register("Tickets", func() controller.Controller {
		return &mtTicketsController{Scaffold: sc}
	})

	do := func(method, target string, form url.Values, headers map[string]string) (*cakehttp.Response, error) {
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
		for k, v := range headers {
			hreq.Header.Set(k, v)
		}
		req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
		if err != nil {
			t.Fatal(err)
		}
		return routing.NewRoutingMiddleware(routes).Process(req, factory)
	}

	// 1. Index renders filter bar and filters by status + search q.
	resp, err := do(http.MethodGet, "/tickets?status=open&q=Printer", nil, nil)
	if err != nil {
		t.Fatalf("GET /tickets filtered: %v", err)
	}
	html := string(resp.Body())
	if !strings.Contains(html, "Printer broken") || strings.Contains(html, "Invoice question") || strings.Contains(html, "Other org ticket") {
		t.Fatalf("filtered index mismatch:\n%s", html)
	}
	if !strings.Contains(html, `name="status"`) || !strings.Contains(html, `name="q"`) || !strings.Contains(html, "Reset") {
		t.Fatalf("expected filter bar with Reset link:\n%s", html)
	}

	// 2. AddFields vs EditFields + scoped association dropdowns.
	addResp, err := do(http.MethodGet, "/tickets/add", nil, nil)
	if err != nil {
		t.Fatalf("GET /tickets/add: %v", err)
	}
	addHTML := string(addResp.Body())
	if !strings.Contains(addHTML, `name="subject"`) || !strings.Contains(addHTML, `name="tags[_ids][]"`) {
		t.Fatalf("add form missing AddFields:\n%s", addHTML)
	}
	if strings.Contains(addHTML, `name="assignee_id"`) || strings.Contains(addHTML, `name="status"`) || strings.Contains(addHTML, `name="organization_id"`) {
		t.Fatalf("add form leaked edit/server-only fields:\n%s", addHTML)
	}
	if !strings.Contains(addHTML, "billing") || strings.Contains(addHTML, "secret-org2") {
		t.Fatalf("add form tags not tenant-scoped:\n%s", addHTML)
	}

	editResp, err := do(http.MethodGet, "/tickets/edit/1", nil, nil)
	if err != nil {
		t.Fatalf("GET /tickets/edit/1: %v", err)
	}
	editHTML := string(editResp.Body())
	if !strings.Contains(editHTML, `name="assignee_id"`) || !strings.Contains(editHTML, `name="status"`) {
		t.Fatalf("edit form missing EditFields:\n%s", editHTML)
	}
	if !strings.Contains(editHTML, "Alice Agent") || strings.Contains(editHTML, "Bob Customer") || strings.Contains(editHTML, "Eve OtherOrg") {
		t.Fatalf("edit form assignees not tenant/role-scoped:\n%s", editHTML)
	}

	// 3. POST /tickets/add injects organization_id/requester_id/status via BeforeMarshal
	// even if caller attempts to forge organization_id=2, and invokes AfterSave.
	postResp, err := do(http.MethodPost, "/tickets/add", url.Values{
		"organization_id": {"2"},
		"status":          {"closed"},
		"subject":         {"VPN down"},
		"priority":        {"urgent"},
		"tags[_ids][]":    {"1", "2"},
	}, nil)
	if err != nil {
		t.Fatalf("POST /tickets/add: %v", err)
	}
	if postResp.StatusCode() != http.StatusFound {
		t.Fatalf("POST /tickets/add status = %d, want 302:\n%s", postResp.StatusCode(), string(postResp.Body()))
	}
	if len(afterSaved) != 1 || afterSaved[0].action != "add" || afterSaved[0].id <= 3 {
		t.Fatalf("AfterSave = %+v, want 1 add callback with new ID", afterSaved)
	}
	created, err := f.tickets.Find().Where(map[string]any{"Tickets.id": afterSaved[0].id}).Contain("Tags").FirstOrFail(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if created.OrganizationID != 1 || created.RequesterID != 2 || created.Status != "open" || len(created.Tags) != 2 {
		t.Fatalf("created ticket = %+v, want org=1 requester=2 status=open 2 tags", *created)
	}

	// 4. Cross-tenant tag ID and cross-tenant assignee_id are rejected and never written!
	badTagResp, err := do(http.MethodPost, "/tickets/add", url.Values{
		"subject":      {"Sneaky tag"},
		"priority":     {"normal"},
		"tags[_ids][]": {"3"},
	}, nil)
	if err != nil {
		t.Fatalf("POST cross-tenant tag: %v", err)
	}
	if badTagResp.StatusCode() == http.StatusFound {
		t.Fatalf("cross-tenant tag should NOT redirect/save")
	}
	if count, _ := f.tickets.Find().Where(map[string]any{"subject": "Sneaky tag"}).Count(ctx); count != 0 {
		t.Fatalf("cross-tenant tag ticket was persisted!")
	}

	badAssigneeResp, err := do(http.MethodPost, "/tickets/edit/1", url.Values{
		"subject":     {"Printer broken"},
		"status":      {"open"},
		"priority":    {"high"},
		"assignee_id": {"3"},
	}, nil)
	if err != nil {
		t.Fatalf("POST cross-tenant assignee: %v", err)
	}
	if badAssigneeResp.StatusCode() == http.StatusFound {
		t.Fatalf("cross-tenant assignee should NOT redirect/save")
	}
	t1, _ := f.tickets.Get(ctx, 1)
	if t1.AssigneeID == nil || *t1.AssigneeID != 1 {
		t.Fatalf("ticket 1 assignee was modified: %+v", t1.AssigneeID)
	}

	// 5. Auto-negotiated JSON via Accept: application/json on the same web Scaffold!
	jsonResp, err := do(http.MethodGet, "/tickets?status=open", nil, map[string]string{"Accept": "application/json"})
	if err != nil {
		t.Fatalf("GET /tickets Accept: application/json: %v", err)
	}
	if jsonResp.StatusCode() != http.StatusOK || !strings.Contains(jsonResp.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("status=%d ct=%q", jsonResp.StatusCode(), jsonResp.Header().Get("Content-Type"))
	}
	var idxPayload struct {
		Tickets []mtTicket `json:"tickets"`
		Paging  struct {
			Page       int `json:"page"`
			TotalCount int `json:"total_count"`
		} `json:"paging"`
	}
	if err := json.Unmarshal(jsonResp.Body(), &idxPayload); err != nil {
		t.Fatalf("invalid JSON: %v\n%s", err, string(jsonResp.Body()))
	}
	if idxPayload.Paging.TotalCount != 2 || len(idxPayload.Tickets) != 2 {
		t.Fatalf("JSON index got %d tickets (total %d), want 2", len(idxPayload.Tickets), idxPayload.Paging.TotalCount)
	}
	if strings.Contains(string(jsonResp.Body()), "secret-hash") || strings.Contains(string(jsonResp.Body()), "secret-token") {
		t.Fatalf("JSON response leaked json:\"-\" hidden fields:\n%s", string(jsonResp.Body()))
	}
}

func TestScaffoldJSONAPIModeFullCRUD(t *testing.T) {
	f := setupMTFixture(t)
	ctx := context.Background()

	activeOrg := 1
	activeUser := 1
	var afterSaveCount int

	sc := opened(t, f.tickets, scaffold.NewAPI(f.tickets))
	sc.Paginate = paging.Settings{Limit: 10, Order: []paging.Order{{Field: "Tickets.id", Direction: paging.Asc}}}
	sc.AddFields = []string{"subject", "priority", "tags"}
	sc.EditFields = []string{"subject", "status", "priority", "assignee_id", "tags"}
	sc.ScopeQuery = func(_ context.Context, _ controller.Controller, q *orm.Query[mtTicket]) (*orm.Query[mtTicket], error) {
		return q.Contain("Tags").Where(map[string]any{"Tickets.organization_id": activeOrg}), nil
	}
	sc.Authorize = func(_ context.Context, _ controller.Controller, _ string, entity *mtTicket) error {
		if entity != nil && entity.OrganizationID != 0 && entity.OrganizationID != activeOrg {
			return cakehttp.NewForbiddenError("cross-tenant denied")
		}
		return nil
	}
	sc.BeforeMarshal = func(_ context.Context, _ controller.Controller, action string, data map[string]any) error {
		if action == "add" {
			data["organization_id"] = activeOrg
			data["requester_id"] = activeUser
			data["status"] = "open"
			if data["priority"] == nil || data["priority"] == "" {
				data["priority"] = "normal"
			}
		}
		return nil
	}
	sc.AfterSave = func(_ context.Context, _ controller.Controller, _ string, _ *mtTicket) error {
		afterSaveCount++
		return nil
	}
	sc.AssociationOptions = func(ctx context.Context, _ controller.Controller, assoc string) ([]view.Option, error) {
		switch assoc {
		case "Requesters":
			// BeforeMarshal stamps requester_id; an injected association
			// value is validated like a submitted one.
			return []view.Option{{Value: strconv.Itoa(activeUser), Text: "self"}}, nil
		case "Assignees":
			entries, err := f.users.Find().Where(map[string]any{"Users.organization_id": activeOrg, "Users.role": "agent"}).List(ctx, orm.ListOptions{})
			return scaffold.OptionsFromList(entries), err
		case "Tags":
			entries, err := f.tags.Find().Where(map[string]any{"Tags.organization_id": activeOrg}).List(ctx, orm.ListOptions{})
			return scaffold.OptionsFromList(entries), err
		}
		return nil, nil
	}
	sc.Filters = []scaffold.Filter{
		{Field: "status", Options: []view.Option{{Value: "open", Text: "Open"}, {Value: "closed", Text: "Closed"}}},
	}

	routes := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(routes, "/", nil)
	b.SetRouteClass(routing.DashedRouteClass)
	b.Prefix("Api", nil, func(b *routing.RouteBuilder) {
		b.Prefix("V1", nil, func(b *routing.RouteBuilder) {
			b.Resources("Tickets", routing.ResourceOptions{}, nil)
		})
	})

	// Intentionally NO templates set on factory to prove NewAPI needs zero templates!
	factory := controller.NewFactory()
	factory.Register("Api/V1/Tickets", func() controller.Controller {
		return &mtTicketsController{Scaffold: sc}
	})

	doJSON := func(method, target, body string) (*cakehttp.Response, error) {
		hreq := httptest.NewRequest(method, target, strings.NewReader(body))
		if body != "" {
			hreq.Header.Set("Content-Type", "application/json")
		}
		req, err := cakehttp.ReadServerRequest(hreq, cakehttp.FormLimits{})
		if err != nil {
			t.Fatal(err)
		}
		q := cakehttp.NewMiddlewareQueue().Add(
			routing.NewRoutingMiddleware(routes),
			cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		)
		return cakehttp.NewRunner().Run(q, req, factory)
	}

	// 1. GET /api/v1/tickets?status=open -> 200 {"tickets": [...], "paging": {...}}
	resp, err := doJSON(http.MethodGet, "/api/v1/tickets?status=open", "")
	if err != nil {
		t.Fatalf("GET index: %v", err)
	}
	if resp.StatusCode() != http.StatusOK {
		t.Fatalf("GET index status = %d", resp.StatusCode())
	}
	var idx struct {
		Tickets []mtTicket `json:"tickets"`
		Paging  struct {
			TotalCount int `json:"total_count"`
		} `json:"paging"`
	}
	if err := json.Unmarshal(resp.Body(), &idx); err != nil {
		t.Fatal(err)
	}
	if len(idx.Tickets) != 1 || idx.Paging.TotalCount != 1 || idx.Tickets[0].Subject != "Printer broken" {
		t.Fatalf("unexpected index payload: %+v", idx)
	}

	// 2. GET /api/v1/tickets/1 -> 200 {"ticket": {...}}, and /999 -> 404 JSON
	resp, err = doJSON(http.MethodGet, "/api/v1/tickets/1", "")
	if err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("GET /1: status=%d err=%v", resp.StatusCode(), err)
	}
	if strings.Contains(string(resp.Body()), "secret-hash") || strings.Contains(string(resp.Body()), "secret-token") {
		t.Fatalf("GET /1 leaked hidden fields: %s", string(resp.Body()))
	}
	resp, err = doJSON(http.MethodGet, "/api/v1/tickets/999", "")
	if err != nil || resp.StatusCode() != http.StatusNotFound || !strings.Contains(resp.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("GET /999: status=%d ct=%q err=%v body=%s", resp.StatusCode(), resp.Header().Get("Content-Type"), err, string(resp.Body()))
	}

	// 3. POST /api/v1/tickets -> 201 {"ticket": {...}} with flat tag_ids support!
	resp, err = doJSON(http.MethodPost, "/api/v1/tickets", `{"subject":"API created","tag_ids":[1,2]}`)
	if err != nil || resp.StatusCode() != http.StatusCreated {
		t.Fatalf("POST create: status=%d err=%v body=%s", resp.StatusCode(), err, string(resp.Body()))
	}
	var created struct {
		Ticket mtTicket `json:"ticket"`
	}
	if err := json.Unmarshal(resp.Body(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Ticket.ID <= 3 || created.Ticket.OrganizationID != 1 || created.Ticket.Status != "open" || created.Ticket.Priority != "normal" || len(created.Ticket.Tags) != 2 {
		t.Fatalf("created ticket = %+v", created.Ticket)
	}
	if afterSaveCount != 1 {
		t.Fatalf("afterSaveCount = %d, want 1", afterSaveCount)
	}

	// 4. POST invalid payload -> 422 {"errors": {...}}
	resp, err = doJSON(http.MethodPost, "/api/v1/tickets", `{"subject":"","priority":"invalid"}`)
	if err != nil || resp.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("POST invalid: status=%d err=%v body=%s", resp.StatusCode(), err, string(resp.Body()))
	}
	var errPayload map[string]any
	if err := json.Unmarshal(resp.Body(), &errPayload); err != nil || errPayload["errors"] == nil {
		t.Fatalf("expected errors JSON, got: %s", string(resp.Body()))
	}

	// 5. POST cross-tenant tag_ids -> 422 {"errors": {"tags": ...}}
	resp, err = doJSON(http.MethodPost, "/api/v1/tickets", `{"subject":"Cross tag","tag_ids":[3]}`)
	if err != nil || resp.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("POST cross-tenant tag: status=%d err=%v body=%s", resp.StatusCode(), err, string(resp.Body()))
	}

	// 6. PATCH /api/v1/tickets/{id} -> 200 {"ticket": {...}}
	resp, err = doJSON(http.MethodPatch, "/api/v1/tickets/1", `{"status":"closed","assignee_id":1}`)
	if err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("PATCH /1: status=%d err=%v body=%s", resp.StatusCode(), err, string(resp.Body()))
	}
	reloaded, _ := f.tickets.Get(ctx, 1)
	if reloaded.Status != "closed" {
		t.Fatalf("PATCH /1 did not persist status: %+v", reloaded)
	}

	// 7. DELETE /api/v1/tickets/2 (has FK comment) -> 409 JSON conflict!
	resp, err = doJSON(http.MethodDelete, "/api/v1/tickets/2", "")
	if err != nil || resp.StatusCode() != http.StatusConflict {
		t.Fatalf("DELETE /2 FK conflict: status=%d err=%v body=%s", resp.StatusCode(), err, string(resp.Body()))
	}

	// 8. DELETE /api/v1/tickets/{created.ID} -> 200 {"deleted": true}
	resp, err = doJSON(http.MethodDelete, "/api/v1/tickets/"+strings.TrimSpace(jsonNumber(created.Ticket.ID)), "")
	if err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("DELETE created: status=%d err=%v body=%s", resp.StatusCode(), err, string(resp.Body()))
	}
	var delResp map[string]any
	if err := json.Unmarshal(resp.Body(), &delResp); err != nil || delResp["deleted"] != true {
		t.Fatalf("DELETE body = %s, want {\"deleted\":true}", string(resp.Body()))
	}
}

func jsonNumber(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
