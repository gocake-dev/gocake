package scaffold_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
)

type ScaffoldLead struct {
	orm.Entity
	ID           int             `json:"id" orm:"id"`
	Name         string          `json:"name" orm:"name"`
	CustomFields json.RawMessage `json:"custom_fields" orm:"custom_fields"`
}

type scaffoldLeadController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldLead]
}

func leadFixture(t *testing.T) *orm.Table[ScaffoldLead] {
	t.Helper()
	name := "scaffold_cf_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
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
	if _, err := conn.Execute(context.Background(),
		`CREATE TABLE scaffold_leads (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(120) NOT NULL, custom_fields JSON)`); err != nil {
		t.Fatal(err)
	}
	tbl := orm.NewTable[ScaffoldLead](orm.TableConfig{
		Alias: "ScaffoldLeads", Table: "scaffold_leads", Connection: name,
	})
	tbl.AddBehavior("CustomFields", &orm.CustomFieldsBehavior{
		Fields: []orm.CustomFieldDef{
			{Key: "industry", Label: "Industry", Type: orm.CustomFieldSelect, Required: true, Options: []string{"saas", "retail"}},
			{Key: "seats", Label: "Seats", Type: orm.CustomFieldInt, Default: 10},
			{Key: "vip", Label: "VIP Customer", Type: orm.CustomFieldBool},
		},
	})
	return tbl
}

func TestScaffoldCustomFieldsHTMLAndJSON(t *testing.T) {
	table := leadFixture(t)

	// 1. HTML flow: GET /add -> POST invalid -> POST valid -> GET /view/1.
	htmlSite := newSiteWith(t, nil, func() controller.Controller {
		return &scaffoldLeadController{Scaffold: opened(t, table, scaffold.New(table))}
	})

	resp, _, err := htmlSite.do(t, http.MethodGet, "/scaffold-mock/add", nil)
	if err != nil {
		t.Fatal(err)
	}
	addBody := string(resp.Body())
	for _, want := range []string{
		`name="custom_fields[industry]"`,
		`name="custom_fields[seats]"`,
		`value="10"`,
		`name="custom_fields[vip]"`,
	} {
		if !strings.Contains(addBody, want) {
			t.Errorf("GET /add missing %s:\n%s", want, addBody)
		}
	}

	// Submit invalid custom field -> re-render with validation error and preserved input.
	resp, _, err = htmlSite.do(t, http.MethodPost, "/scaffold-mock/add", url.Values{
		"name":                    {"Beta LLC"},
		"custom_fields[industry]": {"invalid-opt"},
		"custom_fields[seats]":    {"abc"},
	})
	if err != nil {
		t.Fatal(err)
	}
	errBody := string(resp.Body())
	if !strings.Contains(errBody, "is-invalid") || !strings.Contains(errBody, "invalid-feedback") || !strings.Contains(errBody, `value="abc"`) {
		t.Fatalf("expected invalid custom field feedback on re-render:\n%s", errBody)
	}

	// Submit valid HTML form.
	resp, _, err = htmlSite.do(t, http.MethodPost, "/scaffold-mock/add", url.Values{
		"name":                    {"Acme Corp"},
		"custom_fields[industry]": {"saas"},
		"custom_fields[seats]":    {"25"},
		"custom_fields[vip]":      {"0", "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode() != http.StatusFound {
		t.Fatalf("POST /add status = %d, want 302:\n%s", resp.StatusCode(), resp.Body())
	}

	// View page renders labeled custom field values instead of raw JSON.
	resp, _, err = htmlSite.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	viewBody := string(resp.Body())
	for _, want := range []string{
		`<dt class="col-sm-3">Industry</dt>`,
		`saas`,
		`<dt class="col-sm-3">Seats</dt>`,
		`25`,
		`<dt class="col-sm-3">VIP Customer</dt>`,
		`true`,
	} {
		if !strings.Contains(viewBody, want) {
			t.Errorf("GET /view/1 missing %s:\n%s", want, viewBody)
		}
	}

	// 2. JSON API create & update.
	apiSite := newSiteWith(t, nil, func() controller.Controller {
		return &scaffoldLeadController{Scaffold: opened(t, table, scaffold.NewAPI(table))}
	})
	doJSON := func(method, target, payload string) *cakehttp.Response {
		t.Helper()
		hr := httptest.NewRequest(method, target, strings.NewReader(payload))
		hr.Header.Set("Content-Type", "application/json")
		hr.Header.Set("Accept", "application/json")
		req, err := cakehttp.ReadServerRequest(hr, cakehttp.FormLimits{})
		if err != nil {
			t.Fatal(err)
		}
		var out *cakehttp.Response
		out, err = cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return routing.NewRoutingMiddleware(apiSite.routes).Process(r, cakehttp.HandlerFunc(func(r2 *cakehttp.ServerRequest) (*cakehttp.Response, error) {
				return apiSite.factory.Handle(r2)
			}))
		}))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}

	// Invalid JSON create -> 422 with custom_fields.industry error.
	badAPI := doJSON(http.MethodPost, "/scaffold-mock/add", `{"name":"API Bad","custom_fields":{"industry":"nope"}}`)
	if badAPI.StatusCode() != http.StatusUnprocessableEntity {
		t.Fatalf("bad JSON status = %d, want 422: %s", badAPI.StatusCode(), badAPI.Body())
	}
	if !strings.Contains(string(badAPI.Body()), "custom_fields.industry") {
		t.Fatalf("expected custom_fields.industry error in JSON response: %s", badAPI.Body())
	}

	// Valid JSON create -> 201.
	okAPI := doJSON(http.MethodPost, "/scaffold-mock/add", `{"name":"API Good","custom_fields":{"industry":"retail","seats":40,"vip":true}}`)
	if okAPI.StatusCode() != http.StatusCreated {
		t.Fatalf("ok JSON create status = %d, want 201: %s", okAPI.StatusCode(), okAPI.Body())
	}
	if !strings.Contains(string(okAPI.Body()), `"industry":"retail"`) {
		t.Fatalf("unexpected JSON create body: %s", okAPI.Body())
	}

	// Valid JSON update -> 200.
	updAPI := doJSON(http.MethodPatch, "/scaffold-mock/edit/2", `{"name":"API Good v2","custom_fields":{"industry":"saas","seats":99,"vip":false}}`)
	if updAPI.StatusCode() != http.StatusOK {
		t.Fatalf("ok JSON edit status = %d, want 200: %s", updAPI.StatusCode(), updAPI.Body())
	}
	if !strings.Contains(string(updAPI.Body()), `"seats":99`) {
		t.Fatalf("unexpected JSON edit body: %s", updAPI.Body())
	}
}

// leadNarrowController is a leads controller whose BeforeScaffold narrows
// the scaffold's fields to narrow, when set.
type leadNarrowController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldLead]
	narrow []string
}

func (c *leadNarrowController) BeforeScaffold(_ context.Context, _ string) (bool, error) {
	if c.narrow != nil {
		c.Set("scaffoldFields", c.narrow)
	}
	return true, nil
}

// The custom fields are written through their column, so they are writable
// only when the column is in the request's field allowlist: left out of
// FormFields, excluded by ExcludeFields or removed by BeforeScaffold, the
// form shows no custom field controls and submitted custom field values
// are ignored, in HTML and in JSON.
func TestScaffoldCustomFieldsNeedWritableColumn(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name      string
		configure func(sc *scaffold.Scaffold[ScaffoldLead])
		narrow    []string
		writable  bool
	}{
		{"omitted from FormFields", func(sc *scaffold.Scaffold[ScaffoldLead]) {
			sc.FormFields = []string{"name"}
		}, nil, false},
		{"excluded by ExcludeFields", func(sc *scaffold.Scaffold[ScaffoldLead]) {
			sc.FormFields, sc.ExcludeFields = []string{"name", "custom_fields"}, []string{"custom_fields"}
		}, nil, false},
		{"omitted from AddFields and EditFields", func(sc *scaffold.Scaffold[ScaffoldLead]) {
			sc.FormFields = []string{"name", "custom_fields"}
			sc.AddFields, sc.EditFields = []string{"name"}, []string{"name"}
		}, nil, false},
		{"removed by BeforeScaffold", func(sc *scaffold.Scaffold[ScaffoldLead]) {
			sc.FormFields = []string{"name", "custom_fields"}
		}, []string{"id", "name"}, false},
		{"listed in FormFields", func(sc *scaffold.Scaffold[ScaffoldLead]) {
			sc.FormFields = []string{"name", "custom_fields"}
		}, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table := leadFixture(t)
			conn, err := table.Connection()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := conn.Execute(ctx,
				`INSERT INTO scaffold_leads (id, name, custom_fields) VALUES (1, 'Stored', '{"industry":"saas","seats":10}')`); err != nil {
				t.Fatal(err)
			}
			sc := scaffold.New(table)
			sc.Writes, sc.AllowPublicWrites = scaffold.AllowAllWrites, true
			tc.configure(sc)
			s := newSiteWith(t, nil, func() controller.Controller {
				return &leadNarrowController{Scaffold: sc, narrow: tc.narrow}
			})
			doJSON := func(method, target, payload string) (int, string) {
				t.Helper()
				hr := httptest.NewRequest(method, target, strings.NewReader(payload))
				hr.Header.Set("Content-Type", "application/json")
				hr.Header.Set("Accept", "application/json")
				req, err := cakehttp.ReadServerRequest(hr, cakehttp.FormLimits{})
				if err != nil {
					t.Fatal(err)
				}
				q := cakehttp.NewMiddlewareQueue().Add(
					routing.NewRoutingMiddleware(s.routes),
					cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
				)
				resp, err := cakehttp.NewRunner().Run(q, req, s.factory)
				if err != nil {
					return status(err), err.Error()
				}
				return resp.StatusCode(), string(resp.Body())
			}
			// stored are the custom fields of every lead, as the table has them.
			stored := func() string {
				t.Helper()
				rows, err := table.Find().OrderByAsc("ScaffoldLeads.id").All(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var out []string
				for _, r := range rows {
					out = append(out, r.Name+"="+string(r.CustomFields))
				}
				return strings.Join(out, "; ")
			}

			for _, target := range []string{"/scaffold-mock/add", "/scaffold-mock/edit/1"} {
				resp, _, err := s.do(t, http.MethodGet, target, nil)
				if err != nil {
					t.Fatal(err)
				}
				if got := strings.Contains(string(resp.Body()), `name="custom_fields[`); got != tc.writable {
					t.Errorf("GET %s shows custom field controls = %v, want %v:\n%s", target, got, tc.writable, resp.Body())
				}
			}

			// HTML edit, then JSON edit: the name is saved either way.
			if _, _, err := s.do(t, http.MethodPost, "/scaffold-mock/edit/1", url.Values{
				"name":                    {"Renamed"},
				"custom_fields[industry]": {"retail"},
				"custom_fields[seats]":    {"77"},
			}); err != nil {
				t.Fatal(err)
			}
			got := stored()
			if !strings.HasPrefix(got, "Renamed=") {
				t.Fatalf("HTML edit did not save the name: %s", got)
			}
			if wrote := strings.Contains(got, "retail") || strings.Contains(got, "77"); wrote != tc.writable {
				t.Fatalf("HTML edit wrote custom fields = %v, want %v: %s", wrote, tc.writable, got)
			}
			code, body := doJSON(http.MethodPatch, "/scaffold-mock/edit/1", `{"name":"Renamed twice","custom_fields":{"industry":"retail","seats":88}}`)
			got = stored()
			if code != http.StatusOK || !strings.HasPrefix(got, "Renamed twice=") {
				t.Fatalf("JSON edit = %d %s; stored %s", code, body, got)
			}
			if wrote := strings.Contains(got, "88"); wrote != tc.writable {
				t.Fatalf("JSON edit wrote custom fields = %v, want %v: %s", wrote, tc.writable, got)
			}
			// A raw string for the column is no way around it either.
			code, body = doJSON(http.MethodPatch, "/scaffold-mock/edit/1", `{"custom_fields":"{\"industry\":\"retail\",\"seats\":99}"}`)
			if got = stored(); !tc.writable && (strings.Contains(got, "99") || strings.Contains(got, "retail")) {
				t.Fatalf("JSON edit with a raw column value = %d %s; stored %s", code, body, got)
			}

			// On add nothing a client sends reaches the column: the lead is
			// saved without the submitted values, or not at all.
			if _, _, err := s.do(t, http.MethodPost, "/scaffold-mock/add", url.Values{
				"name":                    {"HTML add"},
				"custom_fields[industry]": {"retail"},
				"custom_fields[seats]":    {"55"},
			}); err != nil {
				t.Fatal(err)
			}
			doJSON(http.MethodPost, "/scaffold-mock/add", `{"name":"JSON add","custom_fields":{"industry":"retail","seats":66}}`)
			got = stored()
			if wrote := strings.Contains(got, "55") && strings.Contains(got, "66"); wrote != tc.writable {
				t.Errorf("add wrote custom fields = %v, want %v: %s", wrote, tc.writable, got)
			}
			if !tc.writable && (strings.Contains(got, "55") || strings.Contains(got, "66") || strings.Contains(got, "retail")) {
				t.Errorf("add wrote submitted custom fields: %s", got)
			}
		})
	}
}
