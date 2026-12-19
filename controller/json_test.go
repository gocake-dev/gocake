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

func TestWantsJSON_RFC9110AndExtensions(t *testing.T) {
	cases := []struct {
		name   string
		accept string
		ext    string
		want   bool
	}{
		{name: "json accept", accept: "application/json", want: true},
		{name: "case-insensitive json", accept: "Application/JSON", want: true},
		{name: "html preferred", accept: "text/html, application/json;q=0.8", want: false},
		{name: "json preferred over html", accept: "text/html;q=0.5, application/json;q=0.9", want: true},
		{name: "q=0 refuses json", accept: "application/json;q=0, text/html;q=0.1", want: false},
		{name: "q=0.000 refuses json", accept: "application/json;q=0.000", want: false},
		{name: "seq param not q", accept: "application/json;seq=0, text/html;q=0.5", want: true},
		{name: "xhtml preferred over lower json", accept: "application/xhtml+xml, application/json;q=0.5", want: false},
		{name: "ext json overrides html accept", accept: "text/html", ext: "json", want: true},
		{name: "ext html overrides json accept", accept: "application/json", ext: "html", want: false},
		{name: "ext xml overrides json accept", accept: "application/json", ext: "xml", want: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hr := httptest.NewRequest(http.MethodGet, "/items", nil)
			if tc.accept != "" {
				hr.Header.Set("Accept", tc.accept)
			}
			req := cakehttp.NewServerRequest(hr)
			if tc.ext != "" {
				req = req.WithAttribute(routing.ParamsAttribute, &routing.Params{
					Controller: "Items",
					Action:     "index",
					Ext:        tc.ext,
				})
			}
			var c controller.BaseController
			c.SetRequest(req)
			if got := c.WantsJSON(); got != tc.want {
				t.Fatalf("WantsJSON() = %v, want %v (accept=%q ext=%q)", got, tc.want, tc.accept, tc.ext)
			}
		})
	}
}

func TestRespondJSONError_RequestIDAndDefaultText(t *testing.T) {
	hr := httptest.NewRequest(http.MethodGet, "/items", nil)
	req := cakehttp.NewServerRequest(hr)
	req = req.WithContext(cakehttp.WithRequestID(req.Context(), "req-err-42"))
	var c controller.BaseController
	c.SetRequest(req)

	if err := c.RespondJSONError(http.StatusNotFound, ""); err != nil {
		t.Fatalf("RespondJSONError: %v", err)
	}
	if c.Response().StatusCode() != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", c.Response().StatusCode())
	}
	var body map[string]any
	if err := json.Unmarshal(c.Response().Body(), &body); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if body["error"] != "Not Found" || body["request_id"] != "req-err-42" {
		t.Fatalf("unexpected error payload: %+v", body)
	}
}
