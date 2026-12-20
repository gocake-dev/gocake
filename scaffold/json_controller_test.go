package scaffold_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
)

type embeddedJSONEntity struct {
	orm.Entity
	ID   int    `json:"id" orm:"id"`
	Name string `json:"name" orm:"name"`
}

// embeddedJSONController embeds both controller.BaseController and
// *scaffold.Scaffold[E]. BaseController's JSON helpers are named RespondJSON
// and RespondJSONError so they never clash with the Scaffold.JSON field: the
// helpers resolve unambiguously and the JSON field stays reachable, both
// promoted (c.JSON) and through the embedded scaffold (c.Scaffold).
type embeddedJSONController struct {
	controller.BaseController
	*scaffold.Scaffold[embeddedJSONEntity]
}

func (c *embeddedJSONController) Custom(_ context.Context, id string) error {
	if id == "missing" {
		return c.RespondJSONError(http.StatusNotFound, "not found")
	}
	if c.WantsJSON() {
		return c.RespondJSON(http.StatusOK, map[string]any{"id": id, "forced": c.JSON})
	}
	c.DisableAutoRender()
	c.Response().SetBody("html:" + id)
	return nil
}

func TestScaffoldEmbeddedControllerJSONHelpers(t *testing.T) {
	tbl := orm.NewTable[embeddedJSONEntity](orm.TableConfig{
		Alias: "EmbeddedJSONEntities",
		Table: "embedded_json_entities",
	})

	api := scaffold.NewAPI(tbl)
	if !api.JSON {
		t.Fatal("scaffold.NewAPI(tbl).JSON = false, want true")
	}
	// The promoted field (ctrl.JSON) and the explicit embedded scaffold both
	// reach Scaffold.JSON; neither is shadowed by a BaseController method.
	ctrl := &embeddedJSONController{Scaffold: api}
	if embedded := ctrl.Scaffold; !ctrl.JSON || !embedded.JSON {
		t.Fatalf("NewAPI: ctrl.JSON = %v, ctrl.Scaffold JSON = %v, want both true", ctrl.JSON, embedded.JSON)
	}
	ctrl = &embeddedJSONController{Scaffold: scaffold.New(tbl)}
	if embedded := ctrl.Scaffold; ctrl.JSON || embedded.JSON {
		t.Fatalf("New: ctrl.JSON = %v, ctrl.Scaffold JSON = %v, want both false", ctrl.JSON, embedded.JSON)
	}

	f := controller.NewFactory().Register("Items", func() controller.Controller {
		return &embeddedJSONController{Scaffold: scaffold.New(tbl)}
	})

	reqFor := func(accept, ext, id string) *cakehttp.ServerRequest {
		hr := httptest.NewRequest(http.MethodGet, "/items/custom/"+id, nil)
		if accept != "" {
			hr.Header.Set("Accept", accept)
		}
		return cakehttp.NewServerRequest(hr).WithAttribute(routing.ParamsAttribute, &routing.Params{
			Controller: "Items",
			Action:     "custom",
			Ext:        ext,
			Pass:       []string{id},
		})
	}

	cases := []struct {
		name            string
		accept, ext, id string
		wantStatus      int
		wantBody        string
		wantJSON        bool
	}{
		{"Accept: application/json", "application/json", "", "42", http.StatusOK, `{"forced":false,"id":"42"}`, true},
		{".json extension", "text/html", "json", "99", http.StatusOK, `{"forced":false,"id":"99"}`, true},
		{"HTML request", "text/html", "", "42", http.StatusOK, "html:42", false},
		{"RespondJSONError", "application/json", "", "missing", http.StatusNotFound, `{"error":"not found"}`, true},
	}
	for _, c := range cases {
		resp, err := f.Handle(reqFor(c.accept, c.ext, c.id))
		if err != nil {
			t.Fatalf("%s: Handle error = %v", c.name, err)
		}
		if resp.StatusCode() != c.wantStatus || string(resp.Body()) != c.wantBody {
			t.Errorf("%s: response = %d %q, want %d %q", c.name, resp.StatusCode(), resp.Body(), c.wantStatus, c.wantBody)
		}
		if got := resp.Header().Get("Content-Type"); c.wantJSON && got != "application/json; charset=UTF-8" {
			t.Errorf("%s: Content-Type = %q, want application/json; charset=UTF-8", c.name, got)
		}
	}
}
