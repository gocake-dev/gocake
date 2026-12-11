package authorization_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/cakehttp"
)

func TestDefaultUnauthorizedHandler(t *testing.T) {
	handler := authorization.DefaultUnauthorizedHandler("/login")
	forbiddenErr := &authorization.ForbiddenError{Action: "view", Resource: "ticket"}
	missingErr := &authorization.MissingIdentityError{Attribute: "identity"}
	identity := authentication.NewIdentity(map[string]any{"id": 1}, authentication.IdentityConfig{})

	// 1. /api/ unauthenticated -> 401 JSON
	apiUnauth := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/api/v1/tickets", nil))
	resp, err := handler.Handle(forbiddenErr, apiUnauth)
	if err != nil || resp == nil {
		t.Fatalf("api unauth: resp=%v err=%v", resp, err)
	}
	if resp.StatusCode() != http.StatusUnauthorized || !strings.Contains(resp.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("api unauth: status=%d ct=%q", resp.StatusCode(), resp.Header().Get("Content-Type"))
	}
	var payload map[string]string
	if err := json.Unmarshal(resp.Body(), &payload); err != nil || payload["error"] == "" {
		t.Fatalf("api unauth body = %s", string(resp.Body()))
	}

	// 2. /api/ authenticated forbidden -> 403 JSON
	apiAuth := apiUnauth.WithAttribute("identity", identity)
	resp, err = handler.Handle(forbiddenErr, apiAuth)
	if err != nil || resp == nil || resp.StatusCode() != http.StatusForbidden {
		t.Fatalf("api forbidden: resp=%v err=%v", resp, err)
	}

	// 3. Accept: application/json on web path unauthenticated -> 401 JSON
	jsonWebReq := httptest.NewRequest(http.MethodGet, "/tickets", nil)
	jsonWebReq.Header.Set("Accept", "application/json")
	resp, err = handler.Handle(missingErr, cakehttp.NewServerRequest(jsonWebReq))
	if err != nil || resp == nil || resp.StatusCode() != http.StatusUnauthorized {
		t.Fatalf("accept json unauth: resp=%v err=%v", resp, err)
	}

	// 4. Web unauthenticated GET -> 302 redirect to /login?redirect=%2Ftickets
	webUnauth := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/tickets", nil))
	resp, err = handler.Handle(forbiddenErr, webUnauth)
	if err != nil || resp == nil {
		t.Fatalf("web unauth: resp=%v err=%v", resp, err)
	}
	if resp.StatusCode() != http.StatusFound || !strings.HasPrefix(resp.Header().Get("Location"), "/login") {
		t.Fatalf("web unauth redirect = %d %q", resp.StatusCode(), resp.Header().Get("Location"))
	}

	// 5. Web authenticated forbidden -> returns 403 HTTPError for error middleware
	webAuth := webUnauth.WithAttribute("identity", identity)
	resp, err = handler.Handle(forbiddenErr, webAuth)
	var he *cakehttp.HTTPError
	if resp != nil || !errors.As(err, &he) || he.StatusCode() != http.StatusForbidden {
		t.Fatalf("web forbidden: resp=%v err=%v, want 403 HTTPError", resp, err)
	}
}
