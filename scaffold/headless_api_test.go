package scaffold_test

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
)

type headlessContact struct {
	orm.Entity
	ID        int    `json:"id" orm:"id"`
	FirstName string `json:"first_name" orm:"first_name"`
	LastName  string `json:"last_name" orm:"last_name"`
	Email     string `json:"email" orm:"email"`
}

type headlessContactsController struct {
	controller.BaseController
	*scaffold.Scaffold[headlessContact]
}

type headlessApp struct {
	routes      *routing.RouteCollection
	controllers *controller.Factory
}

func (a *headlessApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(
		routing.NewRoutingMiddleware(a.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
	)
}

func (a *headlessApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}

// TestHeadlessScaffoldMultiDisplayFieldAndResourcesCSVExport verifies GAP-12:
// (1) multi-column DisplayField works cleanly on scaffold.NewAPI;
// (2) ExportCSV works end-to-end through cakehttp.NewServer + routing.Resources ({id}).
func TestHeadlessScaffoldMultiDisplayFieldAndResourcesCSVExport(t *testing.T) {
	connName := "headless_gap12_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(connName)
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })

	tbl := orm.NewTable[headlessContact](orm.TableConfig{
		Alias:        "Contacts",
		Table:        "contacts",
		Connection:   connName,
		DisplayField: []string{"first_name", "last_name"},
	})
	conn, err := tbl.Connection()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Execute(context.Background(), `CREATE TABLE contacts (id INTEGER PRIMARY KEY AUTOINCREMENT, first_name TEXT NOT NULL, last_name TEXT NOT NULL, email TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}

	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).Scope("/api/v1", nil, func(v1 *routing.RouteBuilder) {
		v1.Resources("Contacts", routing.ResourceOptions{ID: routing.IDPattern}, nil)
	})

	factory := controller.NewFactory().Register("Contacts", func() controller.Controller {
		s := opened(t, tbl, scaffold.NewAPI(tbl))
		s.ExportCSV = true
		return &headlessContactsController{Scaffold: s}
	})

	srv := cakehttp.NewServer(&headlessApp{routes: routes, controllers: factory}, cakehttp.ServerConfig{}, slog.New(slog.DiscardHandler))

	// Create contact via scaffold.NewAPI with multi-column DisplayField.
	postReq := httptest.NewRequest(http.MethodPost, "/api/v1/contacts", strings.NewReader(`{"first_name":"Ada","last_name":"Lovelace","email":"ada@example.com"}`))
	postReq.Header.Set("Content-Type", "application/json")
	postRec := httptest.NewRecorder()
	srv.ServeHTTP(postRec, postReq)
	if postRec.Code != http.StatusCreated || !strings.Contains(postRec.Body.String(), `"ada@example.com"`) {
		t.Fatalf("POST /api/v1/contacts = %d %s", postRec.Code, postRec.Body.String())
	}

	// Stream CSV export via cakehttp.NewServer + routing.Resources ({id}).
	csvRec := httptest.NewRecorder()
	srv.ServeHTTP(csvRec, httptest.NewRequest(http.MethodGet, "/api/v1/contacts?format=csv", nil))
	if csvRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/contacts?format=csv = %d %s", csvRec.Code, csvRec.Body.String())
	}
	body := csvRec.Body.String()
	if !strings.Contains(body, "First Name") || !strings.Contains(body, "ada@example.com") {
		t.Fatalf("expected non-empty CSV with headers and data, got %q", body)
	}
}
