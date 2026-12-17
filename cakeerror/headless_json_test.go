package cakeerror_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
)

func TestMiddlewareRenderJSONWithoutTemplates(t *testing.T) {
	mw := cakeerror.NewMiddleware(cakeerror.Config{
		RenderJSON: true,
	})
	reqIDMW := cakehttp.NewRequestIDMiddleware(cakehttp.RequestIDConfig{TrustIncoming: true})

	hr := httptest.NewRequest(http.MethodGet, "/api/v1/missing", nil)
	hr.Header.Set("Accept", "*/*")
	hr.Header.Set("X-Request-ID", "req-headless-404")
	req := cakehttp.NewServerRequest(hr)

	resp, err := reqIDMW.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return mw.Process(r, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return nil, cakehttp.NewNotFoundError("Resource not found")
		}))
	}))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.StatusCode() != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", resp.StatusCode())
	}
	if ct := resp.Header().Get("Content-Type"); !strings.Contains(ct, "application/json") {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	if got := resp.Header().Get("X-Request-ID"); got != "req-headless-404" {
		t.Fatalf("X-Request-ID = %q, want req-headless-404", got)
	}
	var payload map[string]any
	if err := json.Unmarshal(resp.Body(), &payload); err != nil {
		t.Fatalf("unmarshal %q: %v", resp.Body(), err)
	}
	if payload["message"] != "Resource not found" || payload["request_id"] != "req-headless-404" {
		t.Fatalf("unexpected payload: %+v", payload)
	}
}
