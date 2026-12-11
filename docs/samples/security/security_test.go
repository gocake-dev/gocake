package security

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

func TestLayeredCSRF(t *testing.T) {
	utility.SetSalt("docs-security-sample-salt-long-enough-32b")
	q, err := LayeredCSRF(cakehttp.NewMiddlewareQueue())
	if err != nil {
		t.Fatal(err)
	}
	ok := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().WithStringBody("ok"), nil
	})

	cross := httptest.NewRequest(http.MethodPost, "https://app.example/articles", nil)
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	if _, err := q.Run(cakehttp.NewServerRequest(cross), ok); cakehttp.ErrorStatus(err) != http.StatusForbidden {
		t.Fatalf("cross-site POST: want 403, got %v", err)
	}

	csrf := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HostPrefix: true})
	token, err := csrf.CreateToken()
	if err != nil {
		t.Fatal(err)
	}
	salted, err := csrf.SaltToken(token)
	if err != nil {
		t.Fatal(err)
	}
	same := httptest.NewRequest(http.MethodPost, "https://app.example/articles", nil)
	same.Header.Set("Sec-Fetch-Site", "same-origin")
	same.Header.Set("X-CSRF-Token", salted)
	same.AddCookie(&http.Cookie{Name: "__Host-csrfToken", Value: token})
	if resp, err := q.Run(cakehttp.NewServerRequest(same), ok); err != nil || string(resp.Body()) != "ok" {
		t.Fatalf("same-origin POST: resp=%v err=%v", resp, err)
	}
}

func TestSecurityHeaders(t *testing.T) {
	m := SecurityHeaders()
	ok := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})
	resp, err := m.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), ok)
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Header().Get("X-Frame-Options"); got != cakehttp.FrameSameOrigin {
		t.Fatalf("X-Frame-Options = %q", got)
	}
}
