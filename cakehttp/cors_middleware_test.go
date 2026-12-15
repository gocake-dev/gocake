package cakehttp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestCORSMiddlewareAllowlistPreflightRejectAndPublicPrefixes(t *testing.T) {
	mw := cakehttp.NewCORSMiddleware(cakehttp.CORSConfig{
		AllowedOrigins:         []string{"https://app.example.com", "https://*.partner.example"},
		AllowedMethods:         []string{"GET", "POST", "OPTIONS"},
		AllowedHeaders:         []string{"Authorization", "Content-Type"},
		ExposedHeaders:         []string{"X-Request-ID"},
		AllowCredentials:       true,
		MaxAge:                 600,
		RejectDisallowedOrigin: true,
		PublicPrefixes:         []string{"/public/", "/embed"},
	})

	called := 0
	next := cakehttp.HandlerFunc(func(_ *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		called++
		return cakehttp.NewResponse().SetStatus(http.StatusOK).SetBody("ok"), nil
	})

	// 1. Preflight from allowed origin short-circuits with 204 and Vary: Origin.
	hr := httptest.NewRequest(http.MethodOptions, "https://api.example.com/v1/deals", nil)
	hr.Header.Set("Origin", "https://app.example.com")
	hr.Header.Set("Access-Control-Request-Method", "POST")
	resp, err := mw.Process(cakehttp.NewServerRequest(hr), next)
	if err != nil {
		t.Fatal(err)
	}
	if called != 0 {
		t.Fatalf("preflight should not invoke next handler; called=%d", called)
	}
	if resp.StatusCode() != http.StatusNoContent {
		t.Fatalf("preflight status = %d, want 204", resp.StatusCode())
	}
	if got := resp.Header().Get("Access-Control-Allow-Origin"); got != "https://app.example.com" {
		t.Errorf("ACAO = %q, want https://app.example.com", got)
	}
	if got := resp.Header().Get("Access-Control-Allow-Credentials"); got != "true" {
		t.Errorf("ACAC = %q, want true", got)
	}
	if got := resp.Header().Get("Access-Control-Max-Age"); got != "600" {
		t.Errorf("Max-Age = %q, want 600", got)
	}
	if !strings.Contains(resp.Header().Get("Vary"), "Origin") {
		t.Errorf("Vary = %q, want Origin", resp.Header().Get("Vary"))
	}

	// 2. Normal request from wildcard subdomain origin succeeds with CORS + Vary: Origin.
	hr2 := httptest.NewRequest(http.MethodGet, "https://api.example.com/v1/deals", nil)
	hr2.Header.Set("Origin", "https://acme.partner.example")
	resp2, err := mw.Process(cakehttp.NewServerRequest(hr2), next)
	if err != nil {
		t.Fatal(err)
	}
	if called != 1 || resp2.StatusCode() != http.StatusOK {
		t.Fatalf("called=%d status=%d", called, resp2.StatusCode())
	}
	if got := resp2.Header().Get("Access-Control-Allow-Origin"); got != "https://acme.partner.example" {
		t.Errorf("ACAO = %q", got)
	}
	if got := resp2.Header().Get("Access-Control-Expose-Headers"); got != "X-Request-ID" {
		t.Errorf("ACEH = %q", got)
	}
	if !strings.Contains(resp2.Header().Get("Vary"), "Origin") {
		t.Errorf("Vary = %q, want Origin", resp2.Header().Get("Vary"))
	}

	// 3. Disallowed origin returns 403 when RejectDisallowedOrigin is true.
	hr3 := httptest.NewRequest(http.MethodGet, "https://api.example.com/v1/deals", nil)
	hr3.Header.Set("Origin", "https://evil.example")
	resp3, err := mw.Process(cakehttp.NewServerRequest(hr3), next)
	if err != nil {
		t.Fatal(err)
	}
	if resp3.StatusCode() != http.StatusForbidden {
		t.Fatalf("disallowed origin status = %d, want 403", resp3.StatusCode())
	}
	if called != 1 {
		t.Fatalf("disallowed origin should not call next; called=%d", called)
	}

	// 4. Public prefix allows any origin ("*") without credentials.
	hr4 := httptest.NewRequest(http.MethodGet, "https://api.example.com/public/widget.js", nil)
	hr4.Header.Set("Origin", "https://random-blog.example")
	resp4, err := mw.Process(cakehttp.NewServerRequest(hr4), next)
	if err != nil {
		t.Fatal(err)
	}
	if resp4.StatusCode() != http.StatusOK || called != 2 {
		t.Fatalf("public prefix status=%d called=%d", resp4.StatusCode(), called)
	}
	if got := resp4.Header().Get("Access-Control-Allow-Origin"); got != "*" {
		t.Errorf("public ACAO = %q, want *", got)
	}
	if got := resp4.Header().Get("Access-Control-Allow-Credentials"); got != "" {
		t.Errorf("public prefix must not emit Allow-Credentials, got %q", got)
	}
}
