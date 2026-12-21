package scaffold_test

import (
	"context"
	"database/sql"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"
)

type authzTeam struct {
	orm.Entity
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// authzMember is a tenant's member. Its Accessible closes the tenant and
// the role to request data, whatever a scaffold's allowlist names.
type authzMember struct {
	orm.Entity
	ID           int        `json:"id"`
	WorkspaceID  int        `json:"workspace_id"`
	TeamID       *int       `json:"team_id"`
	Name         string     `json:"name"`
	Qty          int        `json:"qty"`
	Role         string     `json:"role"`
	PasswordHash string     `json:"-"`
	Team         *authzTeam `json:"team,omitempty"`
}

func (authzMember) Accessible() map[string]bool {
	return map[string]bool{"*": true, "workspace_id": false, "role": false}
}

type authzMembersController struct {
	controller.BaseController
	*scaffold.Scaffold[authzMember]
}

// authzSite is a strict headless Members API over a real server. The caller
// is its X-Role header: none is anonymous (401), "viewer" may not write
// (403), "editor" may. The tenant is the X-Workspace header, which
// BeforeMarshal stamps.
type authzSite struct {
	t       *testing.T
	srv     *cakehttp.Server
	members *orm.Table[authzMember]

	mu sync.Mutex
	// authorized are the entities Authorize was asked about, per request.
	authorized []authzMember
}

func newAuthzSite(t *testing.T) *authzSite {
	return newAuthzSiteWith(t, nil)
}

func newAuthzSiteWith(t *testing.T, configure func(*scaffold.Scaffold[authzMember])) *authzSite {
	t.Helper()
	connName := "strict_authz_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(connName)
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })
	teams := orm.NewTable[authzTeam](orm.TableConfig{Alias: "Teams", Table: "teams", Connection: connName})
	members := orm.NewTable[authzMember](orm.TableConfig{Alias: "Members", Table: "members", Connection: connName})
	orm.AddBelongsTo(members, "Teams", teams, orm.BelongsToConfig{ForeignKey: []string{"team_id"}, Property: "team"})
	conn, err := members.Connection()
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		`CREATE TABLE teams (id INTEGER PRIMARY KEY AUTOINCREMENT, name TEXT NOT NULL)`,
		`CREATE TABLE members (id INTEGER PRIMARY KEY AUTOINCREMENT, workspace_id INTEGER NOT NULL, team_id INTEGER NULL, name TEXT NOT NULL, qty INTEGER NOT NULL DEFAULT 0, role TEXT NOT NULL DEFAULT 'member', password_hash TEXT NOT NULL DEFAULT '')`,
		`INSERT INTO teams (id, name) VALUES (1, 'Core'), (2, 'Other')`,
		`INSERT INTO members (id, workspace_id, team_id, name, qty, role, password_hash) VALUES (1, 1, 1, 'Seed', 5, 'member', 'seed-hash')`,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}

	site := &authzSite{t: t, members: members}
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).Scope("/api/v1", nil, func(v1 *routing.RouteBuilder) {
		v1.Resources("Members", routing.ResourceOptions{ID: routing.IDPattern}, nil)
	})
	factory := controller.NewFactory().Register("Members", func() controller.Controller {
		s := scaffold.NewAPI(members)
		s.Writes = scaffold.AllowAllWrites
		s.StrictJSON = true
		s.FormFields = []string{"name", "qty", "team_id", "role", "password_hash"}
		s.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) {
			return []view.Option{{Value: "1", Text: "Core"}}, nil
		}
		s.BeforeMarshal = func(_ context.Context, ctrl controller.Controller, action string, data map[string]any) error {
			if action == "add" {
				data["workspace_id"] = ctrl.(*authzMembersController).Request().HeaderLine("X-Workspace")
			}
			return nil
		}
		s.Authorize = func(_ context.Context, ctrl controller.Controller, action string, m *authzMember) error {
			if action == "add" && m != nil && ctrl.(*authzMembersController).Request().IsMethod("post") {
				site.mu.Lock()
				site.authorized = append(site.authorized, *m)
				site.mu.Unlock()
			}
			switch ctrl.(*authzMembersController).Request().HeaderLine("X-Role") {
			case "":
				return cakehttp.NewHTTPError(http.StatusUnauthorized, "authentication required")
			case "editor":
				return nil
			}
			if action == "index" || action == "view" {
				return nil
			}
			return cakehttp.NewForbiddenError("writes are not allowed")
		}
		if configure != nil {
			configure(s)
		}
		return &authzMembersController{Scaffold: s}
	})
	site.srv = cakehttp.NewServer(&headlessApp{routes: routes, controllers: factory}, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler))
	return site
}

func (s *authzSite) send(method, target, role, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Workspace", "1")
	if role != "" {
		req.Header.Set("X-Role", role)
	}
	rec := httptest.NewRecorder()
	s.srv.ServeHTTP(rec, req)
	return rec
}

// rows is every member as the database holds it.
func (s *authzSite) rows() []authzMember {
	s.t.Helper()
	all, err := s.members.Find().OrderByAsc("Members.id").All(context.Background())
	if err != nil {
		s.t.Fatal(err)
	}
	out := make([]authzMember, len(all))
	for i, m := range all {
		out[i] = authzMember{ID: m.ID, WorkspaceID: m.WorkspaceID, TeamID: m.TeamID, Name: m.Name, Qty: m.Qty, Role: m.Role, PasswordHash: m.PasswordHash}
	}
	return out
}

func sameMembers(a, b []authzMember) bool {
	return slices.EqualFunc(a, b, func(x, y authzMember) bool {
		sameTeam := x.TeamID == nil && y.TeamID == nil || x.TeamID != nil && y.TeamID != nil && *x.TeamID == *y.TeamID
		return sameTeam && x.ID == y.ID && x.WorkspaceID == y.WorkspaceID && x.Name == y.Name && x.Qty == y.Qty && x.Role == y.Role && x.PasswordHash == y.PasswordHash
	})
}

// A strict add says nothing about the resource's fields to a caller
// Authorize denies: an anonymous caller gets 401 and a denied role 403,
// never the 422 that names what the body may not set, and nothing is
// written. The authorized caller gets that 422, and still nothing is
// written.
func TestScaffoldStrictJSONAuthorizesBeforeFieldErrors(t *testing.T) {
	site := newAuthzSite(t)
	before := site.rows()
	const secret = "s3cr3t-do-not-echo"
	cases := []struct {
		name, body, field, rule string
	}{
		{"tenant injection", `{"name":"X","workspace_id":2}`, "workspace_id", "notWritable"},
		{"hidden field", `{"name":"X","password_hash":"` + secret + `"}`, "password_hash", "notWritable"},
		{"field the entity closes", `{"name":"X","role":"admin"}`, "role", "notWritable"},
		{"primary key", `{"name":"X","id":1}`, "id", "notWritable"},
		{"nonexistent field", `{"name":"X","nope":"` + secret + `"}`, "nope", "unknownField"},
		{"invalid association", `{"name":"X","team_id":{"id":1}}`, "team_id", "invalidAssociation"},
		{"nested record", `{"name":"X","team":{"id":1,"name":"` + secret + `"}}`, "team", "notWritable"},
		{"container for a scalar", `{"name":"X","qty":{}}`, "qty", "invalidType"},
	}
	leaks := []string{`"errors"`, "notWritable", "unknownField", "invalidAssociation", "invalidType", "inScope", secret}
	for _, tc := range cases {
		for _, caller := range []struct {
			role string
			want int
		}{
			{"", http.StatusUnauthorized},
			{"viewer", http.StatusForbidden},
		} {
			rec := site.send(http.MethodPost, "/api/v1/members", caller.role, tc.body)
			if rec.Code != caller.want {
				t.Errorf("%s: POST as %q = %d %s, want %d", tc.name, caller.role, rec.Code, rec.Body.String(), caller.want)
			}
			for _, leak := range append(leaks, tc.field) {
				if strings.Contains(rec.Body.String(), leak) {
					t.Errorf("%s: the %d of %q names %q: %s", tc.name, rec.Code, caller.role, leak, rec.Body.String())
				}
			}
			// The edit authorizes the loaded member before it reads the body.
			rec = site.send(http.MethodPatch, "/api/v1/members/1", caller.role, tc.body)
			if rec.Code != caller.want || strings.Contains(rec.Body.String(), tc.rule) {
				t.Errorf("%s: PATCH as %q = %d %s, want %d", tc.name, caller.role, rec.Code, rec.Body.String(), caller.want)
			}
		}

		for _, target := range []struct{ method, path string }{
			{http.MethodPost, "/api/v1/members"},
			{http.MethodPatch, "/api/v1/members/1"},
		} {
			rec := site.send(target.method, target.path, "editor", tc.body)
			want := `{"errors":{"` + tc.field + `":{"` + tc.rule + `":`
			if rec.Code != http.StatusUnprocessableEntity || !strings.HasPrefix(rec.Body.String(), want) {
				t.Errorf("%s: %s as editor = %d %s, want 422 %s", tc.name, target.method, rec.Code, rec.Body.String(), want)
			}
			if strings.Contains(rec.Body.String(), secret) {
				t.Errorf("%s: the 422 echoed a submitted value: %s", tc.name, rec.Body.String())
			}
		}
	}
	if after := site.rows(); !sameMembers(before, after) {
		t.Fatalf("a refused strict write reached the database:\n before %+v\n after  %+v", before, after)
	}

	// Authorize ran once per add, on the entity built from the accepted
	// properties and the server's own: the tenant is the caller's, never
	// the submitted one, and a refused property is not on it.
	site.mu.Lock()
	seen := slices.Clone(site.authorized)
	site.mu.Unlock()
	if want := len(cases) * 3; len(seen) != want {
		t.Fatalf("Authorize judged %d adds, want %d: one per request", len(seen), want)
	}
	for _, m := range seen {
		if m.Name != "X" || m.WorkspaceID != 1 || m.Role != "" || m.PasswordHash != "" || m.Qty != 0 || m.TeamID != nil || m.ID != 0 {
			t.Errorf("Authorize judged %+v, want the accepted properties and the caller's tenant", m)
		}
	}
}

// The refusals come together with the errors the accepted properties
// already have, and a well-formed strict add is still served.
func TestScaffoldStrictJSONAuthorizedAdd(t *testing.T) {
	site := newAuthzSite(t)
	before := site.rows()

	// An association ID outside the options is reported beside the refusal.
	rec := site.send(http.MethodPost, "/api/v1/members", "editor", `{"name":"X","team_id":2,"nope":1}`)
	body := rec.Body.String()
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(body, `"nope":{"unknownField":`) || !strings.Contains(body, `"team_id":{"inScope":`) {
		t.Errorf("POST = %d %s, want 422 with nope.unknownField and team_id.inScope", rec.Code, body)
	}
	// The same body tells a denied caller neither.
	rec = site.send(http.MethodPost, "/api/v1/members", "viewer", `{"name":"X","team_id":2,"nope":1}`)
	if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "inScope") || strings.Contains(rec.Body.String(), "nope") {
		t.Errorf("POST as viewer = %d %s, want a bare 403", rec.Code, rec.Body.String())
	}
	if after := site.rows(); !sameMembers(before, after) {
		t.Fatalf("a refused strict write reached the database: %+v", after)
	}

	rec = site.send(http.MethodPost, "/api/v1/members", "editor", `{"name":"Made","qty":3,"team_id":1}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST = %d %s, want 201", rec.Code, rec.Body.String())
	}
	after := site.rows()
	if len(after) != len(before)+1 {
		t.Fatalf("the add saved %d rows", len(after)-len(before))
	}
	made := after[len(after)-1]
	// The tenant BeforeMarshal stamps is saved although Accessible closes it
	// to request data; the role keeps the column's default.
	if made.Name != "Made" || made.Qty != 3 || made.WorkspaceID != 1 || made.TeamID == nil || *made.TeamID != 1 || made.Role != "member" {
		t.Errorf("saved %+v", made)
	}
	// Transport errors say nothing about the resource and stay as early as
	// they were.
	for _, tc := range []struct {
		contentType, body string
		want              int
	}{
		{"text/plain", `{"name":"X"}`, http.StatusUnsupportedMediaType},
		{"foo+json", `{"name":"X"}`, http.StatusUnsupportedMediaType},
		{"application/json", `{"name":`, http.StatusBadRequest},
		{"application/json", `[]`, http.StatusBadRequest},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/members", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", tc.contentType)
		rec := httptest.NewRecorder()
		site.srv.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("POST %s %s = %d %s, want %d", tc.contentType, tc.body, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

// A field the entity's Accessible closes is not writable, although the
// allowlist names it: strict JSON refuses it and the metadata does not
// advertise it. What the scaffold itself opens stays writable.
func TestScaffoldAccessibleLimitsWritableFields(t *testing.T) {
	site := newAuthzSite(t)
	rec := site.send(http.MethodPatch, "/api/v1/members/1", "editor", `{"role":"admin"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `{"errors":{"role":{"notWritable":`) {
		t.Errorf("PATCH role = %d %s, want 422 role.notWritable", rec.Code, rec.Body.String())
	}
	if got := site.rows()[0]; got.Role != "member" {
		t.Errorf("the closed field was written: %+v", got)
	}

	s := scaffold.NewAPI(site.members)
	s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
	s.FormFields = []string{"name", "qty", "team_id", "role", "workspace_id", "password_hash"}
	s.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) { return nil, nil }
	meta, _ := s.ScaffoldMetadata()
	want := []string{"name", "qty", "team_id"}
	if !slices.Equal(meta.EffectiveAddFields, want) || !slices.Equal(meta.EffectiveEditFields, want) {
		t.Errorf("effective fields = %v / %v, want %v", meta.EffectiveAddFields, meta.EffectiveEditFields, want)
	}
	for _, name := range []string{"Role", "WorkspaceID", "PasswordHash"} {
		if f := metaField(t, meta.Fields, name); f.Writable {
			t.Errorf("%s is advertised as writable", name)
		}
	}
	if f := metaField(t, meta.Fields, "Name"); !f.Writable {
		t.Error("an accessible field is not writable")
	}

	// An allowlist of closed fields alone serves no add or edit.
	s.FormFields = []string{"role", "workspace_id"}
	meta, _ = s.ScaffoldMetadata()
	if !slices.Equal(meta.WritableActions, []string{"delete"}) || len(meta.EffectiveAddFields) != 0 {
		t.Errorf("writable actions = %v, add fields = %v", meta.WritableActions, meta.EffectiveAddFields)
	}
}

// A strict write refuses an object or an array for a scalar field rather
// than let the ORM marshal it to the zero value.
func TestScaffoldStrictJSONRejectsContainersForScalars(t *testing.T) {
	srv, tbl := strictItemsServer(t)
	for _, tc := range []struct{ body, field string }{
		{`{"qty":{}}`, "qty"},
		{`{"qty":[1]}`, "qty"},
		{`{"name":[]}`, "name"},
		{`{"name":{"first":"A"}}`, "name"},
		{`{"done":[true]}`, "done"},
		{`{"note":{}}`, "note"},
	} {
		for _, target := range []struct{ method, path string }{
			{http.MethodPatch, "/api/v1/items/1"},
			{http.MethodPut, "/api/v1/items/1"},
			{http.MethodPost, "/api/v1/items"},
		} {
			rec := serveJSON(srv, target.method, target.path, "application/json", tc.body)
			want := `{"errors":{"` + tc.field + `":{"invalidType":`
			if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s %s = %d %s, want 422 %s", target.method, tc.body, rec.Code, rec.Body.String(), want)
			}
		}
	}
	it, err := tbl.Get(context.Background(), 1)
	if err != nil {
		t.Fatal(err)
	}
	if it.Name != "Seed" || !it.Done || it.Qty != 5 || it.Note != "keep" {
		t.Errorf("a refused container was written: %+v", *it)
	}
	if n, err := tbl.Find().Count(context.Background()); err != nil || n != 1 {
		t.Errorf("a refused container added a row: %d rows (err %v)", n, err)
	}
	// Scalars, null included, are the validator's and the ORM's to judge.
	rec := serveJSON(srv, http.MethodPatch, "/api/v1/items/1", "application/json", `{"qty":7,"name":"Renamed"}`)
	if rec.Code != http.StatusOK {
		t.Errorf("PATCH scalars = %d %s, want 200", rec.Code, rec.Body.String())
	}
}

// TestScaffoldStrictJSONEditInstanceAccessible verifies that strict edits
// evaluate instance-specific entity access rules (such as SetAccess called
// inside Authorize on the loaded record) rather than silently discarding fields.
func TestScaffoldStrictJSONEditInstanceAccessible(t *testing.T) {
	site := newAuthzSiteWith(t, func(s *scaffold.Scaffold[authzMember]) {
		s.Authorize = func(_ context.Context, _ controller.Controller, action string, entity *authzMember) error {
			if action == "edit" && entity != nil {
				entity.SetAccess(false, "name")
			}
			return nil
		}
	})
	rec := site.send(http.MethodPatch, "/api/v1/members/1", "editor", `{"name":"Blocked"}`)
	if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), `"name":{"notWritable":`) {
		t.Fatalf("PATCH locked instance field = %d %s, want 422 name.notWritable", rec.Code, rec.Body.String())
	}
	if got := site.rows()[0]; got.Name != "Seed" {
		t.Errorf("locked instance field mutated: %+v", got)
	}
}

// TestScaffoldWritePolicyRejectsNoEffectiveFields verifies that runtime write
// policy enforcement agrees with static metadata when the configured allowlist
// leaves zero effective writable fields (e.g. primary key only).
func TestScaffoldWritePolicyRejectsNoEffectiveFields(t *testing.T) {
	site := newAuthzSiteWith(t, func(s *scaffold.Scaffold[authzMember]) {
		s.FormFields = []string{"id"}
		s.AllowPublicWrites = true
		s.Authorize = nil
	})
	rec := site.send(http.MethodPost, "/api/v1/members", "", `{}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("POST with primary-key-only allowlist = %d %s, want 403", rec.Code, rec.Body.String())
	}
}

type virtualFlatTag struct {
	orm.Entity
	ID   int    `json:"id"`
	Name string `json:"name"`
}

type virtualFlatPost struct {
	orm.Entity
	ID     int              `json:"id"`
	Title  string           `json:"title"`
	TagIDs []int            `json:"-" orm:"tag_ids,virtual"`
	Tags   []virtualFlatTag `json:"tags,omitempty"`
}

// TestScaffoldFlatAssociationKeyAllowedWithVirtualField verifies that a virtual
// ORM field named "tag_ids" does not suppress the belongsToMany flat IDs key
// in static metadata (only a mapped database column collides with it).
func TestScaffoldFlatAssociationKeyAllowedWithVirtualField(t *testing.T) {
	posts := orm.NewTable[virtualFlatPost](orm.TableConfig{Alias: "Posts", Table: "posts", Connection: "virtual_unused"})
	tags := orm.NewTable[virtualFlatTag](orm.TableConfig{Alias: "Tags", Table: "tags", Connection: "virtual_unused"})
	orm.AddBelongsToMany(posts, "Tags", tags, orm.BelongsToManyConfig{
		JoinTable: "posts_tags", ForeignKey: "post_id", TargetForeignKey: "tag_id", Property: "tags",
	})
	s := scaffold.NewAPI(posts)
	s.Writes, s.AllowPublicWrites = scaffold.AllowAllWrites, true
	s.FormFields = []string{"title", "tags"}
	s.AssociationOptions = func(context.Context, controller.Controller, string) ([]view.Option, error) {
		return []view.Option{{Value: "1", Text: "Go"}}, nil
	}
	meta, ok := s.ScaffoldMetadata()
	if !ok || len(meta.Associations) != 1 || meta.Associations[0].FlatIDsKey != "tag_ids" {
		t.Fatalf("expected FlatIDsKey=\"tag_ids\" despite virtual field, got %+v", meta.Associations)
	}
}

type strictTemporalEntity struct {
	orm.Entity
	ID        int                `json:"id"`
	ExpiresAt *time.Time         `json:"expires_at"`
	CheckedAt sql.NullTime       `json:"checked_at"`
	ShiftAt   database.TimeOfDay `json:"shift_at"`
}

type strictTemporalController struct {
	controller.BaseController
	*scaffold.Scaffold[strictTemporalEntity]
}

// TestScaffoldStrictJSONPreservesStoredTemporalAndNullFields verifies that
// rejected container payloads against *time.Time, sql.NullTime, and
// database.TimeOfDay return 422 invalidType and preserve the stored DB values.
func TestScaffoldStrictJSONPreservesStoredTemporalAndNullFields(t *testing.T) {
	connName := "strict_temporal_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(connName)
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })
	tbl := orm.NewTable[strictTemporalEntity](orm.TableConfig{Alias: "Schedules", Table: "schedules", Connection: connName})
	conn, err := tbl.Connection()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Execute(context.Background(), `CREATE TABLE schedules (id INTEGER PRIMARY KEY AUTOINCREMENT, expires_at DATETIME NULL, checked_at DATETIME NULL, shift_at TIME NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Execute(context.Background(), `INSERT INTO schedules (id, expires_at, checked_at, shift_at) VALUES (1, '2026-06-01 12:00:00', '2026-06-02 15:30:00', '09:15:00')`); err != nil {
		t.Fatal(err)
	}
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).Scope("/api/v1", nil, func(v1 *routing.RouteBuilder) {
		v1.Resources("Schedules", routing.ResourceOptions{ID: routing.IDPattern}, nil)
	})
	factory := controller.NewFactory().Register("Schedules", func() controller.Controller {
		s := scaffold.NewAPI(tbl)
		s.Writes = scaffold.AllowAllWrites
		s.AllowPublicWrites = true
		s.StrictJSON = true
		s.FormFields = []string{"expires_at", "checked_at", "shift_at"}
		return &strictTemporalController{Scaffold: s}
	})
	srv := cakehttp.NewServer(&headlessApp{routes: routes, controllers: factory}, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler))

	wantExpires := time.Date(2026, time.June, 1, 12, 0, 0, 0, time.UTC)
	wantChecked := time.Date(2026, time.June, 2, 15, 30, 0, 0, time.UTC)
	wantShift := database.NewTimeOfDay(9, 15, 0, 0)

	for _, tc := range []struct{ body, field string }{
		{`{"expires_at":{}}`, "expires_at"},
		{`{"checked_at":{"year":2026,"month":5,"day":1}}`, "checked_at"},
		{`{"checked_at":{}}`, "checked_at"},
		{`{"shift_at":{"hour":10}}`, "shift_at"},
		{`{"shift_at":["10:00"]}`, "shift_at"},
	} {
		rec := serveJSON(srv, http.MethodPatch, "/api/v1/schedules/1", "application/json", tc.body)
		want := `{"errors":{"` + tc.field + `":{"invalidType":`
		if rec.Code != http.StatusUnprocessableEntity || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("PATCH %s = %d %s, want 422 %s", tc.body, rec.Code, rec.Body.String(), want)
		}
		got, err := tbl.Get(context.Background(), 1)
		if err != nil {
			t.Fatal(err)
		}
		if got.ExpiresAt == nil || !got.ExpiresAt.Equal(wantExpires) {
			t.Errorf("after PATCH %s: expires_at = %v, want %v", tc.body, got.ExpiresAt, wantExpires)
		}
		if !got.CheckedAt.Valid || !got.CheckedAt.Time.Equal(wantChecked) {
			t.Errorf("after PATCH %s: checked_at = %+v, want %v", tc.body, got.CheckedAt, wantChecked)
		}
		if got.ShiftAt != wantShift {
			t.Errorf("after PATCH %s: shift_at = %+v, want %+v", tc.body, got.ShiftAt, wantShift)
		}
	}
}
