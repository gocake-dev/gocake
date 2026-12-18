package cakeerror_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/validation"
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

func TestMiddlewareRenderJSONListsValidationErrors(t *testing.T) {
	mw := cakeerror.NewMiddleware(cakeerror.Config{RenderJSON: true})
	render := func(err error) (int, map[string]any) {
		t.Helper()
		req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/api/v1/things", nil))
		resp, perr := mw.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return nil, err
		}))
		if perr != nil {
			t.Fatalf("unexpected error: %v", perr)
		}
		var payload map[string]any
		if jerr := json.Unmarshal(resp.Body(), &payload); jerr != nil {
			t.Fatalf("unmarshal %q: %v", resp.Body(), jerr)
		}
		return resp.StatusCode(), payload
	}

	code, payload := render(fmt.Errorf("submit: %w", validation.NewFieldError("email", "email", "must be an email address")))
	fields, _ := payload["errors"].(map[string]any)
	rules, _ := fields["email"].(map[string]any)
	if code != http.StatusUnprocessableEntity || rules["email"] != "must be an email address" || payload["message"] != "Unprocessable Entity" {
		t.Fatalf("status %d, payload %+v", code, payload)
	}

	// No field errors: no "errors" key, and a server error never lists any.
	if code, payload = render(validation.NewFailedError(nil)); code != http.StatusUnprocessableEntity || payload["errors"] != nil {
		t.Fatalf("empty FailedError: status %d, payload %+v", code, payload)
	}
	if code, payload = render(serverErrorWithFields{}); code != http.StatusInternalServerError || payload["errors"] != nil {
		t.Fatalf("5xx carrier: status %d, payload %+v", code, payload)
	}
}

type serverErrorWithFields struct{}

func (serverErrorWithFields) Error() string { return "boom" }

func (serverErrorWithFields) ValidationErrors() validation.Errors {
	return validation.Errors{"secret": {{Rule: "x", Message: "internal detail"}}}
}
