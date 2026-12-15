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
		return &scaffoldLeadController{Scaffold: scaffold.New(table)}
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
		return &scaffoldLeadController{Scaffold: scaffold.NewAPI(table)}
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
