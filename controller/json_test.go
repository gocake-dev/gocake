package controller_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
)

type appBaseController struct {
	controller.BaseController
}

type sampleEntity struct {
	orm.Entity
	ID   int    `json:"id" orm:"id"`
	Name string `json:"name" orm:"name"`
}

// Verifies zero selector collision even under depth-2 AppController{BaseController}
// embedding alongside *scaffold.Scaffold[E] (which preserves JSON bool directly).
type nestedScaffoldController struct {
	appBaseController
	*scaffold.Scaffold[sampleEntity]
}

func (c *nestedScaffoldController) Ping(_ context.Context) error {
	if c.WantsJSON() {
		return c.RespondJSON(http.StatusOK, map[string]any{"ok": true, "forced": c.JSON})
	}
	return c.RespondJSONError(http.StatusNotAcceptable, "json required")
}

func TestRespondJSON_AndSourceCompatibility(t *testing.T) {
	tbl := orm.NewTable[sampleEntity](orm.TableConfig{Alias: "Samples", Table: "samples"})
	s := scaffold.NewAPI(tbl)
	ctrl := &nestedScaffoldController{Scaffold: s}
	// Source compatibility: direct ctrl.JSON bool field still resolves cleanly!
	if !ctrl.JSON {
		t.Fatal("expected ctrl.JSON to remain bool true")
	}

	f := controller.NewFactory().Register("Samples", func() controller.Controller {
		return &nestedScaffoldController{Scaffold: scaffold.NewAPI(tbl)}
	})

	hr := httptest.NewRequest(http.MethodGet, "/samples/ping", nil)
	hr.Header.Set("Accept", "Application/JSON")
	req := cakehttp.NewServerRequest(hr).WithAttribute(routing.ParamsAttribute, &routing.Params{
		Controller: "Samples",
		Action:     "ping",
	})
	req = req.WithContext(cakehttp.WithRequestID(req.Context(), "req-ctrl-1"))
	resp, err := f.Handle(req)
	if err != nil {
		t.Fatalf("Handle error = %v", err)
	}
	if resp.StatusCode() != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode())
	}
	var body map[string]any
	if err := json.Unmarshal(resp.Body(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body["ok"] != true || body["forced"] != true {
		t.Fatalf("unexpected body: %+v", body)
	}
}

func TestRespondJSON_StatusValidationAndNoContent(t *testing.T) {
	var c controller.BaseController
	if err := c.RespondJSON(99, map[string]string{"bad": "status"}); err == nil {
		t.Fatal("expected error for status 99")
	}
	if err := c.RespondJSON(http.StatusContinue, map[string]string{"bad": "1xx"}); err == nil {
		t.Fatal("expected error for 1xx informational status")
	}
	if err := c.RespondJSONError(http.StatusOK, "not an error"); err == nil {
		t.Fatal("expected error for RespondJSONError(200)")
	}
	if err := c.RespondJSONError(http.StatusNoContent, "no body"); err == nil {
		t.Fatal("expected error for RespondJSONError(204)")
	}
	for _, status := range []int{http.StatusNoContent, http.StatusResetContent, http.StatusNotModified} {
		var nc controller.BaseController
		if err := nc.RespondJSON(status, map[string]string{"ignored": "yes"}); err != nil {
			t.Fatalf("RespondJSON(%d) error = %v", status, err)
		}
		if len(nc.Response().Body()) != 0 {
			t.Errorf("status %d: expected empty body, got %q", status, nc.Response().Body())
		}
		if ct := nc.Response().Header().Get("Content-Type"); ct != "" {
			t.Errorf("status %d: expected empty Content-Type, got %q", status, ct)
		}
	}
}
