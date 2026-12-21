package scaffold_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

type crmCompany struct {
	orm.Entity
	ID    int       `orm:"id"`
	Name  string    `orm:"name"`
	Deals []crmDeal `orm:"deals"`
}

func (crmCompany) Accessible() map[string]bool {
	return map[string]bool{"name": true}
}

type crmDeal struct {
	orm.Entity
	ID            int         `orm:"id"`
	CompanyID     int         `orm:"company_id"`
	Title         string      `orm:"title"`
	Value         string      `orm:"value"`
	Stage         string      `orm:"stage"`
	ExpectedClose *time.Time  `orm:"expected_close"`
	Notes         *string     `orm:"notes"`
	Created       *time.Time  `orm:"created"`
	Company       *crmCompany `orm:"company"`
}

func (crmDeal) Accessible() map[string]bool {
	return map[string]bool{"company_id": true, "title": true, "value": true, "stage": true, "expected_close": true, "notes": true}
}

type crmCompaniesController struct {
	controller.BaseController
	*scaffold.Scaffold[crmCompany]
}

type crmDealsController struct {
	controller.BaseController
	*scaffold.Scaffold[crmDeal]
}

type crmHarness struct {
	routes    *routing.RouteCollection
	factory   *controller.Factory
	companies *orm.Table[crmCompany]
	deals     *orm.Table[crmDeal]
}

func newCRMHarness(t *testing.T, rootAlias bool, customize func(*scaffold.Scaffold[crmCompany], *scaffold.Scaffold[crmDeal])) *crmHarness {
	t.Helper()
	ctx := context.Background()
	connName := "crm_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "crm.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })
	raw, err := datasource.Get(connName)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	for _, stmt := range []string{
		"CREATE TABLE companies (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(100) NOT NULL)",
		"CREATE TABLE deals (id INTEGER PRIMARY KEY AUTOINCREMENT, company_id INTEGER NOT NULL REFERENCES companies(id) ON DELETE RESTRICT, title VARCHAR(120) NOT NULL, value DECIMAL(12, 2) NOT NULL DEFAULT 0, stage VARCHAR(30) NOT NULL DEFAULT 'lead', expected_close DATE NULL, notes TEXT NULL, created DATETIME NULL)",
		"INSERT INTO companies (name) VALUES ('Acme Corp')",
		"INSERT INTO companies (name) VALUES ('Globex')",
		"INSERT INTO deals (company_id, title, value, stage, expected_close, notes) VALUES (1, 'Annual Plan', 4800, 'proposal', '2027-01-20', 'Secret note')",
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}

	companies := orm.NewTable[crmCompany](orm.TableConfig{Alias: "Companies", Table: "companies", Connection: connName})
	deals := orm.NewTable[crmDeal](orm.TableConfig{Alias: "Deals", Table: "deals", Connection: connName})
	orm.AddHasMany(companies, "Deals", deals, orm.HasManyConfig{ForeignKey: []string{"company_id"}})
	orm.AddBelongsTo(deals, "Companies", companies, orm.BelongsToConfig{ForeignKey: []string{"company_id"}})

	cv := validation.NewValidator().RequirePresence("name", validation.On(validation.OnCreate)).NotEmptyString("name")
	companies.SetValidator(orm.DefaultValidator, cv)
	dv := validation.NewValidator().
		RequirePresence("company_id", validation.On(validation.OnCreate)).NotEmptyString("company_id").
		RequirePresence("title", validation.On(validation.OnCreate)).NotEmptyString("title").
		Date("expected_close", nil).AllowEmptyString("expected_close")
	deals.SetValidator(orm.DefaultValidator, dv)

	routes := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(routes, "/", nil)
	b.SetRouteClass(routing.DashedRouteClass)
	if rootAlias {
		b.Connect("/", map[string]string{"controller": "Companies", "action": "index"}, routing.RouteOptions{})
	}
	for _, name := range []string{"Companies", "Deals"} {
		b.Scope("/"+strings.ToLower(name), map[string]string{"controller": name}, func(b *routing.RouteBuilder) {
			b.Connect("/", map[string]string{"action": "index"}, routing.RouteOptions{})
			b.Connect("/{action}/*", nil, routing.RouteOptions{})
		})
	}

	templates := view.NewTemplates(fstest.MapFS{
		"layout/default.html": {Data: []byte(`<title>{{fetch "title"}}</title>{{(flash).Render "flash"}}{{fetch "content"}}`)},
	}, false).UseTemplateSet(view.TemplateSetBootstrap)

	factory := controller.NewFactory().SetTemplates(templates).
		Register("Companies", func() controller.Controller {
			cs := opened(t, companies, scaffold.New(companies))
			ds := opened(t, deals, scaffold.New(deals))
			if customize != nil {
				customize(cs, ds)
			}
			return &crmCompaniesController{Scaffold: cs}
		}).
		Register("Deals", func() controller.Controller {
			cs := opened(t, companies, scaffold.New(companies))
			ds := opened(t, deals, scaffold.New(deals))
			if customize != nil {
				customize(cs, ds)
			}
			return &crmDealsController{Scaffold: ds}
		})

	return &crmHarness{routes: routes, factory: factory, companies: companies, deals: deals}
}

func (h *crmHarness) do(t *testing.T, method, target string, data url.Values) (*cakehttp.Response, *cakehttp.ServerRequest, error) {
	t.Helper()
	var body string
	if data != nil {
		body = data.Encode()
	}
	hr := httptest.NewRequest(method, target, strings.NewReader(body))
	if data != nil {
		hr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req, err := cakehttp.ReadServerRequest(hr, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	var handled *cakehttp.ServerRequest
	resp, err := routing.NewRoutingMiddleware(h.routes).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		handled = r
		return h.factory.Handle(r)
	}))
	return resp, handled, err
}

// Root alias route ("/" -> Companies/index) must not cause scaffold to emit
// scheme-relative href="//add".
func TestScaffoldRootAliasNewLink(t *testing.T) {
	h := newCRMHarness(t, true, nil)
	for _, target := range []string{"/companies", "/companies/view/1"} {
		resp, _, err := h.do(t, http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		body := string(resp.Body())
		if strings.Contains(body, `href="//add"`) {
			t.Errorf("%s emitted scheme-relative href=\"//add\":\n%s", target, body)
		}
		if !strings.Contains(body, `href="/companies/add"`) {
			t.Errorf("%s lacks href=\"/companies/add\":\n%s", target, body)
		}
	}
}

// DATE columns preserve calendar dates across positive and negative UTC
// offsets on index, view, related hasMany tables, and edit forms, and
// clearing a nullable date input persists NULL.
func TestScaffoldDateColumnRoundTripAcrossTimezones(t *testing.T) {
	origLocal := time.Local
	t.Cleanup(func() { time.Local = origLocal })

	for _, z := range []struct {
		name string
		loc  *time.Location
	}{
		{"UTC+2", time.FixedZone("EET", 2*3600)},
		{"UTC-5", time.FixedZone("EST", -5*3600)},
	} {
		t.Run(z.name, func(t *testing.T) {
			time.Local = z.loc
			h := newCRMHarness(t, false, nil)

			// Index renders 2027-01-20 (not a timestamp).
			resp, _, err := h.do(t, http.MethodGet, "/deals", nil)
			if err != nil {
				t.Fatal(err)
			}
			body := string(resp.Body())
			if !strings.Contains(body, "<td>2027-01-20</td>") {
				t.Errorf("deals index did not format date as 2027-01-20:\n%s", body)
			}

			// Company view's related Deals table also formats as 2027-01-20.
			resp, _, err = h.do(t, http.MethodGet, "/companies/view/1", nil)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(resp.Body()), "<td>2027-01-20</td>") {
				t.Errorf("company view related table did not format date as 2027-01-20:\n%s", resp.Body())
			}

			// Deal edit form emits valid HTML date input value="2027-01-20".
			resp, _, err = h.do(t, http.MethodGet, "/deals/edit/1", nil)
			if err != nil {
				t.Fatal(err)
			}
			input := regexp.MustCompile(`<input[^>]*name="expected_close"[^>]*>`).FindString(string(resp.Body()))
			if !strings.Contains(input, `value="2027-01-20"`) {
				t.Errorf("edit form date input = %q, want value=\"2027-01-20\"", input)
			}

			// Clearing expected_close to "" persists NULL.
			resp, _, err = h.do(t, http.MethodPost, "/deals/edit/1", url.Values{
				"company_id": {"1"}, "title": {"Annual Plan"}, "stage": {"proposal"}, "expected_close": {""},
			})
			if err != nil || resp.StatusCode() != http.StatusFound {
				t.Fatalf("clear date edit: %d %v\n%s", resp.StatusCode(), err, resp.Body())
			}
			got, err := h.deals.Get(context.Background(), 1)
			if err != nil {
				t.Fatal(err)
			}
			if got.ExpectedClose != nil {
				t.Fatalf("ExpectedClose after clearing = %v, want nil", got.ExpectedClose)
			}
		})
	}
}

// Scaffold delete surfaces AddDelete application rule messages in flash/error
// and handles database foreign key violations gracefully with a 302 redirect.
func TestScaffoldDeleteSurfacesRuleAndForeignKeyErrors(t *testing.T) {
	t.Run("delete_rule_message", func(t *testing.T) {
		h := newCRMHarness(t, false, nil)
		h.companies.Rules().AddDelete(orm.RuleInvoker[crmCompany]{
			Name:       "noDeals",
			ErrorField: "deals",
			Message:    "Delete this company's contacts and deals first.",
			Rule: func(ctx context.Context, c *crmCompany) (bool, error) {
				n, err := h.deals.Find().Where(map[string]any{"company_id": c.ID}).Count(ctx)
				return n == 0, err
			},
		})
		resp, req, err := h.do(t, http.MethodPost, "/companies/delete/1", nil)
		if err != nil {
			t.Fatalf("delete: %v", err)
		}
		if resp.StatusCode() != http.StatusFound {
			t.Fatalf("delete status: %d", resp.StatusCode())
		}
		msgs := req.Flash().Consume("flash")
		if len(msgs) != 1 || msgs[0].Element != "flash/error" || msgs[0].Message != "Delete this company's contacts and deals first." {
			t.Fatalf("flash = %+v", msgs)
		}
	})

	t.Run("sqlite_fk_violation_graceful_redirect", func(t *testing.T) {
		h := newCRMHarness(t, false, nil)
		resp, req, err := h.do(t, http.MethodPost, "/companies/delete/1", nil)
		if err != nil {
			t.Fatalf("delete with FK restriction returned error (%T): %v", err, err)
		}
		if resp.StatusCode() != http.StatusFound {
			t.Fatalf("delete with FK restriction status: %d", resp.StatusCode())
		}
		msgs := req.Flash().Consume("flash")
		if len(msgs) != 1 || msgs[0].Element != "flash/error" || !strings.Contains(msgs[0].Message, "cannot be deleted") {
			t.Fatalf("flash = %+v", msgs)
		}
		got, err := h.companies.Find().Where(map[string]any{"Companies.id": 1}).First(context.Background())
		if err != nil || got == nil {
			t.Fatalf("company 1 was deleted despite ON DELETE RESTRICT: %v, %v", got, err)
		}
	})
}

// Scaffold UI polish and customization hooks: clean titles, alert-danger error
// flash, parent FK omission & query prefill on related tables, IndexFields /
// ExcludeFields, and FieldOptions.
func TestScaffoldPolishAndCustomization(t *testing.T) {
	h := newCRMHarness(t, false, func(_ *scaffold.Scaffold[crmCompany], ds *scaffold.Scaffold[crmDeal]) {
		ds.IndexFields = []string{"title", "stage", "expected_close"}
		ds.ExcludeFields = []string{"notes"}
		ds.FieldOptions = map[string][]any{
			"stage": {"options", []view.Option{
				{Value: "lead", Text: "Lead"},
				{Value: "proposal", Text: "Proposal"},
				{Value: "won", Text: "Won"},
			}},
		}
	})

	// Clean titles & IndexFields.
	resp, _, err := h.do(t, http.MethodGet, "/deals", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	if !strings.Contains(body, "<title>Deals</title>") {
		t.Errorf("index title not clean:\n%s", body)
	}
	if strings.Contains(body, "Secret note") || strings.Contains(body, ">Id<") {
		t.Errorf("IndexFields did not limit index columns:\n%s", body)
	}

	// Edit page title, ExcludeFields, and FieldOptions select override.
	resp, _, err = h.do(t, http.MethodGet, "/deals/edit/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body = string(resp.Body())
	if !strings.Contains(body, "<title>Edit Deal</title>") {
		t.Errorf("edit title not clean:\n%s", body)
	}
	if strings.Contains(body, `name="notes"`) {
		t.Errorf("ExcludeFields did not omit notes:\n%s", body)
	}
	if !strings.Contains(body, `<select name="stage"`) || !strings.Contains(body, `<option value="proposal" selected="selected">Proposal</option>`) {
		t.Errorf("FieldOptions did not render stage as select:\n%s", body)
	}

	// Validation error flash uses Bootstrap alert-danger (flash/error).
	resp, _, err = h.do(t, http.MethodPost, "/deals/add", url.Values{"title": {""}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Body()), `class="alert alert-danger"`) {
		t.Errorf("validation error flash did not use alert-danger:\n%s", resp.Body())
	}

	// Related table omits redundant Company Id column and links New Deal with ?company_id=1.
	resp, _, err = h.do(t, http.MethodGet, "/companies/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body = string(resp.Body())
	if strings.Contains(body, `<th scope="col">Company Id</th>`) {
		t.Errorf("related table should omit redundant parent FK column Company Id:\n%s", body)
	}
	if !strings.Contains(body, `href="/deals/add?company_id=1">New Deal</a>`) {
		t.Errorf("related New Deal button should pass ?company_id=1:\n%s", body)
	}

	// GET /deals/add?company_id=2 pre-selects Globex (id 2).
	resp, _, err = h.do(t, http.MethodGet, "/deals/add?company_id=2", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Body()), `<option value="2" selected="selected">Globex</option>`) {
		t.Errorf("GET /deals/add?company_id=2 did not pre-select company 2:\n%s", resp.Body())
	}
}

// Round-2 evaluation gaps (CRM-06, CRM-07, CRM-08):
//   - FieldOptions step override produces a single step="0.01" (no duplicate step="any")
//   - Edit form Delete button carries data-confirm-message
//   - Add form pre-populates schema DEFAULT values (0 and "lead")
//   - Form controls emit HTML5 required and maxlength from schema
//   - View top Actions bar carries ?<fk>=<id>; Related tables filter out timestamps and support RelatedFields
//   - DECIMAL(12, 2) preserves scale (4800.00) on display, with FieldFormatters override
func TestScaffoldRound2Gaps(t *testing.T) {
	h := newCRMHarness(t, false, func(cs *scaffold.Scaffold[crmCompany], ds *scaffold.Scaffold[crmDeal]) {
		cs.RelatedFields = map[string][]string{
			"Deals": {"title", "value", "stage"},
		}
		ds.FieldOptions = map[string][]any{
			"value": {"step", "0.01", "min", "0"},
			"stage": {"options", []view.Option{
				{Value: "lead", Text: "Lead"},
				{Value: "proposal", Text: "Proposal"},
			}},
		}
	})

	// 1. Single step="0.01" + 2. Edit Delete button has confirm.
	resp, _, err := h.do(t, http.MethodGet, "/deals/edit/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	valInput := regexp.MustCompile(`<input[^>]*name="value"[^>]*>`).FindString(body)
	if strings.Count(valInput, `step=`) != 1 || !strings.Contains(valInput, `step="0.01"`) {
		t.Errorf("expected single step=\"0.01\", got %s", valInput)
	}
	if !strings.Contains(valInput, `value="4800.00"`) {
		t.Errorf("expected DECIMAL(12, 2) edit input to preserve scale value=\"4800.00\", got %s", valInput)
	}
	editStage := regexp.MustCompile(`<select[^>]*name="stage"[^>]*>`).FindString(body)
	if strings.Contains(editStage, `maxlength=`) {
		t.Errorf("<select> must not emit maxlength attribute, got %s", editStage)
	}
	delForm := regexp.MustCompile(`<form[^>]*action="/deals/delete/1"[^>]*>.*?</form>`).FindString(body)
	if !strings.Contains(delForm, `data-confirm-message="Are you sure you want to delete # 1?"`) {
		t.Errorf("edit Delete button missing confirm: %s", delForm)
	}

	// 3. Schema defaults + 4. HTML5 required and maxlength on GET /deals/add.
	resp, _, err = h.do(t, http.MethodGet, "/deals/add", nil)
	if err != nil {
		t.Fatal(err)
	}
	body = string(resp.Body())
	addVal := regexp.MustCompile(`<input[^>]*name="value"[^>]*>`).FindString(body)
	if !strings.Contains(addVal, `value="0.00"`) {
		t.Errorf("expected schema default value=\"0.00\" (DECIMAL scale 2), got %s", addVal)
	}
	stageSelect := regexp.MustCompile(`<select[^>]*name="stage"[^>]*>.*?</select>`).FindString(body)
	if !strings.Contains(stageSelect, `value="lead" selected="selected"`) {
		t.Errorf("expected schema default stage=\"lead\" selected, got %s", stageSelect)
	}
	if strings.Contains(stageSelect, `maxlength=`) {
		t.Errorf("add form <select> must not emit maxlength attribute, got %s", stageSelect)
	}
	titleInput := regexp.MustCompile(`<input[^>]*name="title"[^>]*>`).FindString(body)
	if !strings.Contains(titleInput, `required`) || !strings.Contains(titleInput, `maxlength="120"`) {
		t.Errorf("expected required and maxlength=\"120\" on title, got %s", titleInput)
	}

	// 5. View top Actions bar carries ?company_id=1 and RelatedFields filters columns.
	resp, _, err = h.do(t, http.MethodGet, "/companies/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body = string(resp.Body())
	topActions, _, _ := strings.Cut(body, `<div class="related`)
	if !strings.Contains(topActions, `href="/deals/add?company_id=1"`) {
		t.Errorf("top Actions bar missing ?company_id=1 on New Deal:\n%s", topActions)
	}
	relatedDeals := regexp.MustCompile(`(?s)<h2 class="h4">Related Deals</h2>.*?</table>`).FindString(body)
	if strings.Contains(relatedDeals, `<th scope="col">Created</th>`) || strings.Contains(relatedDeals, `<th scope="col">Notes</th>`) {
		t.Errorf("RelatedFields did not filter related table columns:\n%s", relatedDeals)
	}
	if !strings.Contains(relatedDeals, `<td>4800.00</td>`) {
		t.Errorf("Related Deals did not preserve DECIMAL(12, 2) scale:\n%s", relatedDeals)
	}

	// 6. Index preserves DECIMAL(12, 2) scale 4800.00; FieldFormatters overrides it.
	resp, _, err = h.do(t, http.MethodGet, "/deals", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Body()), `<td>4800.00</td>`) {
		t.Errorf("deals index did not format DECIMAL(12,2) as 4800.00:\n%s", resp.Body())
	}

	t.Run("field_formatters", func(t *testing.T) {
		hFmt := newCRMHarness(t, false, func(_ *scaffold.Scaffold[crmCompany], ds *scaffold.Scaffold[crmDeal]) {
			ds.FieldFormatters = map[string]func(any) string{
				"value": func(v any) string { return "$" + strings.TrimSpace(v.(string)) },
			}
		})
		resp, _, err := hFmt.do(t, http.MethodGet, "/deals", nil)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(resp.Body()), `<td>$4800</td>`) {
			t.Errorf("FieldFormatters did not override display:\n%s", resp.Body())
		}
	})
}
