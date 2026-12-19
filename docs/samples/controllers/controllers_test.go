package controllers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

func TestControllersSamples(t *testing.T) {
	fsys := fstest.MapFS{
		"layout/default.html": {Data: []byte(`{{fetch "content"}}`)},
		"Greeter/hello.html":  {Data: []byte(`<p>{{.greeting}}</p>`)},
	}
	f := NewFactory().SetTemplates(view.NewTemplates(fsys, false))
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/greeter/hello/Ada", nil)).
		WithAttribute(routing.ParamsAttribute, &routing.Params{
			Controller: "Greeter",
			Action:     "hello",
			Pass:       []string{"Ada"},
		})
	resp, err := f.Handle(req)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Body()), "<p>Hello, Ada</p>") {
		t.Fatalf("body = %q", resp.Body())
	}

	jsonReq := httptest.NewRequest(http.MethodPost, "/greeter/echo", strings.NewReader(`{"message":"hi"}`))
	jsonReq.Header.Set("Content-Type", "application/json")
	jsonReq.Header.Set("Accept", "application/json")
	sr := cakehttp.NewServerRequest(jsonReq).WithAttribute(routing.ParamsAttribute, &routing.Params{
		Controller: "Greeter",
		Action:     "echo",
	})
	jresp, err := f.Handle(sr)
	if err != nil || jresp.StatusCode() != http.StatusOK || !strings.Contains(string(jresp.Body()), `"echo":"hi"`) {
		t.Fatalf("Echo JSON = (%v, %v)", jresp, err)
	}
}
