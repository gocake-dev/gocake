package scaffold_test

import (
	"context"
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
