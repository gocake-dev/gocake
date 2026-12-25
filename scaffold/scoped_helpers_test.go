package scaffold_test

import (
	"context"
	"encoding/json"
	"errors"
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

type scopedItem struct {
	orm.Entity
	ID      int    `json:"id" orm:"id"`
	OwnerID int    `json:"owner_id" orm:"owner_id"`
	Name    string `json:"name" orm:"name"`
}

type scopedItemsController struct {
	controller.BaseController
	*scaffold.Scaffold[scopedItem]
	callerID int
	// denyAction is an action Authorize denies on every record.
	denyAction string
}

func TestScopedFindAndLoadAuthorized(t *testing.T) {
	// Nil scaffold returns ErrNilScaffold.
	var nilScaffold *scaffold.Scaffold[scopedItem]
	if _, err := nilScaffold.ScopedFind(context.Background(), nil); !errors.Is(err, scaffold.ErrNilScaffold) {
		t.Fatalf("nil ScopedFind err = %v, want ErrNilScaffold", err)
	}
	if _, err := nilScaffold.LoadAuthorized(context.Background(), nil, "view", 1); !errors.Is(err, scaffold.ErrNilScaffold) {
		t.Fatalf("nil LoadAuthorized err = %v, want ErrNilScaffold", err)
	}

	connName := "scaffold_scoped_" + strings.ReplaceAll(t.Name(), "/", "_")
	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(connName)
	if err := datasource.SetConfig(connName, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })

	tbl := orm.NewTable[scopedItem](orm.TableConfig{
		Alias:      "ScopedItems",
		Table:      "scoped_items",
		Connection: connName,
	})
	conn, err := tbl.Connection()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Execute(context.Background(), `CREATE TABLE scoped_items (id INTEGER PRIMARY KEY AUTOINCREMENT, owner_id INTEGER NOT NULL, name TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	item1 := &scopedItem{OwnerID: 10, Name: "Alice Item"}
	item2 := &scopedItem{OwnerID: 20, Name: "Bob Item"}
	if err := tbl.SaveOrFail(ctx, item1); err != nil {
		t.Fatal(err)
	}
	if err := tbl.SaveOrFail(ctx, item2); err != nil {
		t.Fatal(err)
	}

	s := opened(t, tbl, scaffold.NewAPI(tbl))
	ctrl := &scopedItemsController{Scaffold: s, callerID: 10}
	ctrl.SetRequest(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/items", nil)))

	// Unscoped ScopedFind returns all rows.
	q, err := ctrl.ScopedFind(ctx, ctrl)
	if err != nil {
		t.Fatalf("unscoped ScopedFind: %v", err)
	}
	all, err := q.All(ctx)
	if err != nil || len(all) != 2 {
		t.Fatalf("unscoped rows = %d, err = %v; want 2", len(all), err)
	}

	// Configured ScopeQuery filters to caller's rows.
	s.ScopeQuery = func(_ context.Context, c controller.Controller, q *orm.Query[scopedItem]) (*orm.Query[scopedItem], error) {
		sc := c.(*scopedItemsController)
		if sc.callerID < 0 {
			return nil, cakehttp.NewForbiddenError("denied scope")
		}
		return q.Where(map[string]any{"ScopedItems.owner_id": sc.callerID}), nil
	}
	s.Authorize = func(_ context.Context, c controller.Controller, action string, e *scopedItem) error {
		sc := c.(*scopedItemsController)
		if e.OwnerID != sc.callerID || action == sc.denyAction {
			return cakehttp.NewForbiddenError("not your item")
		}
		return nil
	}

	q, err = ctrl.ScopedFind(ctx, ctrl)
	if err != nil {
		t.Fatalf("scoped ScopedFind: %v", err)
	}
	mine, err := q.All(ctx)
	if err != nil || len(mine) != 1 || mine[0].ID != item1.ID {
		t.Fatalf("scoped rows = %+v, err = %v; want only item1", mine, err)
	}

	// ScopeQuery error propagates cleanly.
	ctrl.callerID = -1
	if _, err := ctrl.ScopedFind(ctx, ctrl); err == nil {
		t.Fatal("expected ScopeQuery error to propagate")
	}

	// LoadAuthorized returns the owned item; another owner's item is outside
	// the member scope and is the same RecordNotFoundError as a missing ID.
	ctrl.callerID = 10
	got, err := ctrl.LoadAuthorized(ctx, ctrl, "view", item1.ID)
	if err != nil || got.ID != item1.ID {
		t.Fatalf("LoadAuthorized(own) = (%+v, %v), want item1", got, err)
	}
	if _, err := ctrl.LoadAuthorized(ctx, ctrl, "view", item2.ID); err == nil {
		t.Fatal("expected RecordNotFoundError for the out-of-scope item2")
	} else {
		var notFound *datasource.RecordNotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("err = %v, want RecordNotFoundError", err)
		}
	}
	// A record inside the scope that Authorize denies stays a 403.
	ctrl.denyAction = "reset"
	if _, err := ctrl.LoadAuthorized(ctx, ctrl, "reset", item1.ID); err == nil {
		t.Fatal("expected forbidden error for a visible item")
	} else {
		var httpErr *cakehttp.HTTPError
		if !errors.As(err, &httpErr) || httpErr.StatusCode() != http.StatusForbidden {
			t.Fatalf("err = %v, want 403 HTTPError", err)
		}
	}
	if _, err := ctrl.LoadAuthorized(ctx, ctrl, "view", 999999); err == nil {
		t.Fatal("expected RecordNotFoundError for missing ID")
	} else {
		var notFound *datasource.RecordNotFoundError
		if !errors.As(err, &notFound) {
			t.Fatalf("err = %v, want RecordNotFoundError", err)
		}
	}
}

func TestLoadAuthorizedFailClosedOnWritePolicyAndMissingAuthorization(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName := "scaffold_load_auth_failclosed_" + kind + "_" + strings.ReplaceAll(t.Name(), "/", "_")
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		datasource.Drop(connName)
		if err := datasource.SetConfig(connName, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })

		tbl := orm.NewTable[scopedItem](orm.TableConfig{
			Alias:      "ScopedItems",
			Table:      "scoped_items",
			Connection: connName,
		})
		conn, err := tbl.Connection()
		if err != nil {
			t.Fatal(err)
		}
		pk := map[string]string{
			"sqlite":   "INTEGER PRIMARY KEY AUTOINCREMENT",
			"mysql":    "INTEGER AUTO_INCREMENT PRIMARY KEY",
			"postgres": "SERIAL PRIMARY KEY",
		}[kind]
		if _, err := conn.Execute(ctx, "CREATE TABLE scoped_items (id "+pk+", owner_id INTEGER NOT NULL, name VARCHAR(80) NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		item := &scopedItem{OwnerID: 1, Name: "Oak"}
		if err := tbl.SaveOrFail(ctx, item); err != nil {
			t.Fatal(err)
		}

		// 1. Default read-only scaffold without Authorize: read actions work,
		// canonical writes and custom mutations fail closed with 403 BEFORE lookup.
		lookups := 0
		ro := scaffold.NewAPI(tbl)
		ro.ScopeQuery = func(_ context.Context, _ controller.Controller, q *orm.Query[scopedItem]) (*orm.Query[scopedItem], error) {
			lookups++
			return q, nil
		}
		ctrl := &scopedItemsController{Scaffold: ro}
		ctrl.SetRequest(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/items/1/give-back", nil)))

		for _, action := range []string{"add", "edit", "delete", "giveBack", "archive", "close"} {
			_, err := ctrl.LoadAuthorized(ctx, ctrl, action, item.ID)
			var httpErr *cakehttp.HTTPError
			if !errors.As(err, &httpErr) || httpErr.StatusCode() != http.StatusForbidden {
				t.Fatalf("LoadAuthorized(%q) on read-only unauthorized scaffold = %v, want 403", action, err)
			}
			if !strings.HasPrefix(httpErr.Error(), "The "+action+" action is not available:") {
				t.Fatalf("LoadAuthorized(%q) message = %q", action, httpErr.Error())
			}
		}
		if lookups != 0 {
			t.Fatalf("expected 0 DB lookups when rejected by static policy, got %d", lookups)
		}

		// Read actions ("view", "index") still pass on a read-only scaffold without Authorize.
		for _, readAction := range []string{"view", "index"} {
			got, err := ctrl.LoadAuthorized(ctx, ctrl, readAction, item.ID)
			if err != nil || got.ID != item.ID {
				t.Fatalf("LoadAuthorized(%q) = (%+v, %v), want item", readAction, got, err)
			}
		}

		// 2. Scaffold with Authorize set, but s.Writes == 0 (read-only):
		// canonical write actions ("add", "edit", "delete") still fail closed
		// before lookup, while custom actions with Authorize run Authorize.
		lookups = 0
		ro.Authorize = func(_ context.Context, _ controller.Controller, action string, e *scopedItem) error {
			if action == "archive" && e.OwnerID == 1 {
				return nil
			}
			return cakehttp.NewForbiddenError("denied by Authorize")
		}
		for _, writeAct := range []string{"add", "edit", "delete", "Add", "Edit", "DELETE", " edit "} {
			_, err := ctrl.LoadAuthorized(ctx, ctrl, writeAct, item.ID)
			var httpErr *cakehttp.HTTPError
			if !errors.As(err, &httpErr) || httpErr.StatusCode() != http.StatusForbidden {
				t.Fatalf("LoadAuthorized(%q) with Writes=0 = %v, want 403", writeAct, err)
			}
		}
		if lookups != 0 {
			t.Fatalf("expected 0 DB lookups for disabled Writes=0 actions, got %d", lookups)
		}
		if got, err := ctrl.LoadAuthorized(ctx, ctrl, "archive", item.ID); err != nil || got.ID != item.ID {
			t.Fatalf("LoadAuthorized(archive) with Authorize = (%+v, %v), want item", got, err)
		}
		if _, err := ctrl.LoadAuthorized(ctx, ctrl, "close", item.ID); err == nil {
			t.Fatal("LoadAuthorized(close) expected Authorize denial")
		}

		// 3. Enabling Writes + FormFields allows LoadAuthorized("edit") when Authorize permits.
		ro.Writes = scaffold.AllowEdit
		ro.FormFields = []string{"name"}
		ro.Authorize = func(context.Context, controller.Controller, string, *scopedItem) error { return nil }
		if got, err := ctrl.LoadAuthorized(ctx, ctrl, "edit", item.ID); err != nil || got.ID != item.ID {
			t.Fatalf("LoadAuthorized(edit) when enabled = (%+v, %v), want item", got, err)
		}
		if _, err := ctrl.LoadAuthorized(ctx, ctrl, "delete", item.ID); err == nil {
			t.Fatal("LoadAuthorized(delete) when only AllowEdit is set must fail with 403")
		}
	})
}

func TestFilterSearchCaseInsensitive3DB(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName := "scaffold_filter_search_ci_" + kind + "_" + strings.ReplaceAll(t.Name(), "/", "_")
		cfg, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		datasource.Drop(connName)
		if err := datasource.SetConfig(connName, cfg); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })

		tbl := orm.NewTable[scopedItem](orm.TableConfig{
			Alias:      "ScopedItems",
			Table:      "scoped_items",
			Connection: connName,
		})
		conn, err := tbl.Connection()
		if err != nil {
			t.Fatal(err)
		}
		pk := map[string]string{
			"sqlite":   "INTEGER PRIMARY KEY AUTOINCREMENT",
			"mysql":    "INTEGER AUTO_INCREMENT PRIMARY KEY",
			"postgres": "SERIAL PRIMARY KEY",
		}[kind]
		if _, err := conn.Execute(ctx, "CREATE TABLE scoped_items (id "+pk+", owner_id INTEGER NOT NULL, name VARCHAR(80) NOT NULL)"); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"Oak Boardroom", "elm STUDIO", "Birch Pod", "École Centrale"} {
			if err := tbl.SaveOrFail(ctx, &scopedItem{OwnerID: 1, Name: name}); err != nil {
				t.Fatal(err)
			}
		}

		s := scaffold.NewAPI(tbl)
		s.Filters = []scaffold.Filter{{Field: "name", Param: "q", Mode: scaffold.FilterSearch}}

		routes := routing.NewRouteCollection()
		routing.NewRouteBuilder(routes, "/", nil).Resources("ScopedItems", routing.ResourceOptions{ID: routing.IDPattern}, nil)
		factory := controller.NewFactory().Register("ScopedItems", func() controller.Controller {
			return &scopedItemsController{Scaffold: s}
		})
		mw := routing.NewRoutingMiddleware(routes)

		search := func(q string) []map[string]any {
			t.Helper()
			req := httptest.NewRequest(http.MethodGet, "/scoped-items", nil)
			if q != "" {
				vals := req.URL.Query()
				vals.Set("q", q)
				req.URL.RawQuery = vals.Encode()
			}
			resp, err := mw.Process(cakehttp.NewServerRequest(req), factory)
			if err != nil || resp.StatusCode() != http.StatusOK {
				t.Fatalf("GET ?q=%q = (%v, %v)", q, resp, err)
			}
			var payload struct {
				Items []map[string]any `json:"scopedItems"`
			}
			if err := json.Unmarshal(resp.Body(), &payload); err != nil {
				t.Fatalf("unmarshal %s: %v", string(resp.Body()), err)
			}
			return payload.Items
		}

		for query, wantName := range map[string]string{
			"oak":       "Oak Boardroom",
			"OAK":       "Oak Boardroom",
			"Board":     "Oak Boardroom",
			"boardroom": "Oak Boardroom",
			"ELM":       "elm STUDIO",
			"studio":    "elm STUDIO",
			"StUdIo":    "elm STUDIO",
			"pOd":       "Birch Pod",
			"École":     "École Centrale",
			"CENTRALE":  "École Centrale",
			"centrale":  "École Centrale",
		} {
			got := search(query)
			if len(got) != 1 || got[0]["name"] != wantName {
				t.Errorf("[%s] ?q=%q returned %v, want [%q]", kind, query, got, wantName)
			}
		}
		if got := search("' OR 1=1 --"); len(got) != 0 {
			t.Errorf("[%s] SQL metacharacters matched rows: %v", kind, got)
		}
	})
}
