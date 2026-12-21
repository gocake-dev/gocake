package scaffold_test

import (
	"context"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
)

// OpenMock is a scaffold_mocks row whose entity has no Accessible map,
// so every field is mass assignable (CakePHP's ['*' => true]).
type OpenMock struct {
	orm.Entity
	ID      int
	UserID  *int
	Title   string
	Body    *string
	Created *time.Time
	Updated *time.Time
}

type OpenMockController struct {
	controller.BaseController
	*scaffold.Scaffold[OpenMock]
}

// The scaffold's forms have no control for the primary key or the
// timestamps, so it ignores them in the request data: otherwise, with an
// entity that accepts every field, a posted id would turn an add into an
// update of another row (Table.Save's existing-key check) and let an
// edit write to a row other than the one in the URL.
func TestScaffoldIgnoresPrimaryKeyInRequestData(t *testing.T) {
	fixture(t)
	table := orm.NewTable[OpenMock](orm.TableConfig{Alias: "ScaffoldMock", Table: "scaffold_mocks", Connection: "scaffold_" + t.Name()})
	s := newSiteWith(t, nil, func() controller.Controller {
		return &OpenMockController{Scaffold: opened(t, table, scaffold.New(table))}
	})
	ctx := context.Background()

	resp, _, err := s.do(t, http.MethodPost, "/scaffold-mock/add", url.Values{"id": {"1"}, "title": {"Added"}, "created": {"2000-01-01 00:00:00"}})
	if err != nil || resp.StatusCode() != http.StatusFound {
		t.Fatalf("add: %v, %v", resp, err)
	}
	if n, _ := table.Find().Count(ctx); n != 3 {
		t.Errorf("the add should insert a third row, have %d", n)
	}
	first, err := table.Get(ctx, 1)
	if err != nil || first.Title != "First Article" {
		t.Fatalf("row 1 should be unchanged, is %+v, %v", first, err)
	}
	added, err := table.Find().Where(map[string]any{"title": "Added"}).First(ctx)
	if err != nil || added == nil || added.ID == 1 || added.Created != nil {
		t.Fatalf("added = %+v, %v; want a new id and no created from the request", added, err)
	}

	resp, _, err = s.do(t, http.MethodPost, "/scaffold-mock/edit/1", url.Values{"id": {"2"}, "title": {"Edited"}})
	if err != nil || resp.StatusCode() != http.StatusFound {
		t.Fatalf("edit: %v, %v", resp, err)
	}
	if first, err = table.Get(ctx, 1); err != nil || first.Title != "Edited" {
		t.Errorf("the edit should change row 1, which is %+v, %v", first, err)
	}
	if second, err := table.Get(ctx, 2); err != nil || second.Title != "Second <b>Article</b>" {
		t.Errorf("row 2 should be unchanged, is %+v, %v", second, err)
	}
}
