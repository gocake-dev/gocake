package scaffold_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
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
)

func readResponseBody(t *testing.T, resp *cakehttp.Response) string {
	t.Helper()
	var buf bytes.Buffer
	if _, err := resp.WriteTo(&buf); err != nil {
		t.Fatalf("WriteTo response: %v", err)
	}
	return buf.String()
}

func TestScaffoldCSVExportOptInFiltersFormattersAndFormulaNeutralization(t *testing.T) {
	name := "scaffold_csv_" + strings.ReplaceAll(t.Name(), "/", "_")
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
	ctx := context.Background()
	for _, stmt := range []string{
		`CREATE TABLE scaffold_mocks (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER, title VARCHAR(255) NOT NULL, body TEXT, published CHAR(1), created DATETIME, updated DATETIME)`,
		`INSERT INTO scaffold_mocks (user_id, title, body, published) VALUES (1, '=SUM(A1:A2)', 'Body 1', 'Y')`,
		`INSERT INTO scaffold_mocks (user_id, title, body, published) VALUES (1, '+cmd|calc', 'Body 2', 'Y')`,
		`INSERT INTO scaffold_mocks (user_id, title, body, published) VALUES (2, 'Normal Title', 'Body 3', 'N')`,
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	table := orm.NewTable[ScaffoldMock](orm.TableConfig{Alias: "ScaffoldMock", Table: "scaffold_mocks", Connection: name})

	// 1. Disabled by default: ?format=csv still serves HTML.
	offSite := newSiteWith(t, nil, func() controller.Controller {
		return &ScaffoldMockController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	respOff, _, err := offSite.do(t, http.MethodGet, "/scaffold-mock?format=csv", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(respOff.Header().Get("Content-Type"), "text/csv") {
		t.Fatalf("expected HTML when ExportCSV is false, got Content-Type=%q", respOff.Header().Get("Content-Type"))
	}

	// 2. Enabled with Authorize, ScopeQuery, Filters, IndexFields, FieldFormatters, and formula neutralization.
	authzDenied := false
	denyErr := errors.New("forbidden csv")
	makeScaffold := func() *scaffold.Scaffold[ScaffoldMock] {
		sc := opened(t, table, scaffold.New(table))
		sc.ExportCSV = true
		sc.ExportCSVMaxRows = 10
		sc.IndexFields = []string{"id", "title", "published"}
		sc.Filters = []scaffold.Filter{{Field: "published", Mode: scaffold.FilterExact}}
		sc.FieldFormatters = map[string]func(any) string{
			"published": func(v any) string {
				if s, ok := v.(string); ok && s == "Y" {
					return "Yes"
				}
				return "No"
			},
		}
		sc.Authorize = func(_ context.Context, _ controller.Controller, action string, _ *ScaffoldMock) error {
			if authzDenied && action == "index" {
				return denyErr
			}
			return nil
		}
		sc.ScopeQuery = func(_ context.Context, _ controller.Controller, q *orm.Query[ScaffoldMock]) (*orm.Query[ScaffoldMock], error) {
			return q.Where(map[string]any{"ScaffoldMock.user_id": 1}), nil
		}
		return sc
	}

	onSite := newSiteWith(t, nil, func() controller.Controller {
		return &ScaffoldMockController{Scaffold: makeScaffold()}
	})

	// HTML index displays Export CSV link.
	htmlResp, _, err := onSite.do(t, http.MethodGet, "/scaffold-mock?published=Y", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(htmlResp.Body()), `Export CSV`) || !strings.Contains(string(htmlResp.Body()), `format=csv`) {
		t.Errorf("HTML index missing Export CSV link:\n%s", htmlResp.Body())
	}

	// Authorize("index") blocks CSV export when denied.
	authzDenied = true
	if _, _, err := onSite.do(t, http.MethodGet, "/scaffold-mock?format=csv", nil); !errors.Is(err, denyErr) {
		t.Fatalf("denied CSV err = %v, want denyErr", err)
	}
	authzDenied = false

	// ?format=csv streams RFC 4180 CSV with ScopeQuery, Filters, FieldFormatters, and formula neutralization.
	csvResp, _, err := onSite.do(t, http.MethodGet, "/scaffold-mock?format=csv&published=Y", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ct := csvResp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("Content-Type = %q, want text/csv", ct)
	}
	if cd := csvResp.Header().Get("Content-Disposition"); cd != `attachment; filename="scaffold_mock.csv"` {
		t.Fatalf("Content-Disposition = %q", cd)
	}
	if ab := csvResp.Header().Get("X-Accel-Buffering"); ab != "no" {
		t.Fatalf("X-Accel-Buffering = %q, want no (streamed response)", ab)
	}
	rows, err := csv.NewReader(strings.NewReader(readResponseBody(t, csvResp))).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	if len(rows) != 3 {
		t.Fatalf("CSV rows = %d (%v), want 3 (header + 2 scoped rows)", len(rows), rows)
	}
	if rows[0][0] != "Id" || rows[0][1] != "Title" || rows[0][2] != "Published" {
		t.Errorf("header = %v", rows[0])
	}
	if rows[1][1] != "'=SUM(A1:A2)" || rows[1][2] != "Yes" {
		t.Errorf("row 1 = %v, want neutralized formula and Yes", rows[1])
	}
	if rows[2][1] != "'+cmd|calc" || rows[2][2] != "Yes" {
		t.Errorf("row 2 = %v, want neutralized formula and Yes", rows[2])
	}

	// Accept: text/csv also triggers CSV export.
	hr := httptest.NewRequest(http.MethodGet, "/scaffold-mock", nil)
	hr.Header.Set("Accept", "text/csv")
	req, err := cakehttp.ReadServerRequest(hr, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	acceptResp, err := routing.NewRoutingMiddleware(onSite.routes).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return onSite.factory.Handle(r)
	}))
	if err != nil {
		t.Fatal(err)
	}
	if ct := acceptResp.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Fatalf("Accept: text/csv Content-Type = %q, want text/csv", ct)
	}
}

func TestScaffoldCSVExportCustomFieldsAndMultiBatchStreaming(t *testing.T) {
	table := leadFixture(t)
	ctx := context.Background()
	conn, err := table.Connection()
	if err != nil {
		t.Fatal(err)
	}
	// Insert 515 rows (> csvStreamBatchSize=500) to exercise multi-batch streaming
	// and verify CustomFields are expanded into individual labeled CSV columns.
	for i := 1; i <= 515; i++ {
		if _, err := conn.Execute(ctx,
			`INSERT INTO scaffold_leads (name, custom_fields) VALUES (?, ?)`,
			fmt.Sprintf("Lead %03d", i),
			fmt.Sprintf(`{"industry":"saas","seats":%d,"vip":%t}`, i, i%2 == 0),
		); err != nil {
			t.Fatal(err)
		}
	}

	site := newSiteWith(t, nil, func() controller.Controller {
		sc := opened(t, table, scaffold.New(table))
		sc.ExportCSV = true
		return &scaffoldLeadController{Scaffold: sc}
	})

	resp, _, err := site.do(t, http.MethodGet, "/scaffold-mock?format=csv", nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(readResponseBody(t, resp))).ReadAll()
	if err != nil {
		t.Fatalf("parse streamed CSV: %v", err)
	}
	if len(rows) != 516 {
		t.Fatalf("streamed CSV rows = %d, want 516 (header + 515 rows)", len(rows))
	}
	wantHeader := []string{"Id", "Name", "Industry", "Seats", "VIP Customer"}
	if strings.Join(rows[0], ",") != strings.Join(wantHeader, ",") {
		t.Fatalf("CSV header = %v, want %v", rows[0], wantHeader)
	}
	if rows[1][1] != "Lead 001" || rows[1][2] != "saas" || rows[1][3] != "1" || rows[1][4] != "false" {
		t.Errorf("first row = %v", rows[1])
	}
	if rows[2][1] != "Lead 002" || rows[2][4] != "true" {
		t.Errorf("second row = %v", rows[2])
	}
	if rows[515][1] != "Lead 515" || rows[515][2] != "saas" || rows[515][3] != "515" || rows[515][4] != "false" {
		t.Errorf("last row = %v", rows[515])
	}
}

type ScaffoldSoftRecord struct {
	orm.Entity
	ID        int        `json:"id" orm:"id"`
	Name      string     `json:"name" orm:"name"`
	DeletedAt *time.Time `json:"deleted_at" orm:"deleted_at"`
}

type scaffoldSoftRecordController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldSoftRecord]
}

func TestScaffoldAutoExcludesSoftDeleteField(t *testing.T) {
	name := "scaffold_sd_" + strings.ReplaceAll(t.Name(), "/", "_")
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
	ctx := context.Background()
	for _, stmt := range []string{
		`CREATE TABLE scaffold_soft_records (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(120) NOT NULL, deleted_at DATETIME NULL)`,
		`INSERT INTO scaffold_soft_records (name, deleted_at) VALUES ('Active', NULL), ('Trashed', '2026-01-01 00:00:00')`,
	} {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	tbl := orm.NewTable[ScaffoldSoftRecord](orm.TableConfig{
		Alias: "ScaffoldSoftRecords", Table: "scaffold_soft_records", Connection: name,
	})
	tbl.AddBehavior("SoftDelete", &orm.SoftDeleteBehavior{})

	site := newSiteWith(t, nil, func() controller.Controller {
		sc := opened(t, tbl, scaffold.New(tbl))
		sc.FormFields = []string{"name"}
		sc.ExportCSV = true
		return &scaffoldSoftRecordController{Scaffold: sc}
	})

	// The add form shows its explicit allowlist, which leaves deleted_at out.
	addResp, _, err := site.do(t, http.MethodGet, "/scaffold-mock/add", nil)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(addResp.Body()), `name="deleted_at"`) {
		t.Errorf("GET /add leaked deleted_at form field:\n%s", addResp.Body())
	}

	// Index must not render Deleted At column and must hide soft-deleted rows.
	idxResp, _, err := site.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	idxBody := string(idxResp.Body())
	if strings.Contains(idxBody, "Deleted At") || strings.Contains(idxBody, "Trashed") || !strings.Contains(idxBody, "Active") {
		t.Errorf("GET /index unexpected output:\n%s", idxBody)
	}

	// CSV export must omit Deleted At column and only export active rows.
	csvResp, _, err := site.do(t, http.MethodGet, "/scaffold-mock?format=csv", nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(strings.NewReader(readResponseBody(t, csvResp))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || strings.Join(rows[0], ",") != "Id,Name" || rows[1][1] != "Active" {
		t.Fatalf("unexpected soft-delete CSV rows: %v", rows)
	}
}
