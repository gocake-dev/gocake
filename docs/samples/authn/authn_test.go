package authn

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestAuthnSamples(t *testing.T) {
	svc := NewTokenService(map[string]map[string]any{
		"secret-token": {"id": 42, "email": "ada@example.com"},
	})
	raw := httptest.NewRequest(http.MethodGet, "/api/me", nil)
	raw.Header.Set("Authorization", "Bearer secret-token")
	req := cakehttp.NewServerRequest(raw)
	res, err := svc.Authenticate(req)
	if err != nil || !res.IsValid() {
		t.Fatalf("Authenticate: res=%+v err=%v", res, err)
	}
}
