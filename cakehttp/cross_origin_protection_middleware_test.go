package cakehttp_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestCrossOriginProtectionMiddleware(t *testing.T) {
	okNext := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().WithStringBody("ok"), nil
	})

	m, err := cakehttp.NewCrossOriginProtectionMiddleware(cakehttp.CrossOriginProtectionConfig{
		TrustedOrigins:         []string{"https://partner.example"},
		InsecureBypassPatterns: []string{"/webhooks/"},
	})
	if err != nil {
		t.Fatalf("NewCrossOriginProtectionMiddleware: %v", err)
	}
	if m.Protection() == nil {
		t.Fatal("Protection() returned nil")
	}

	cases := []struct {
		name    string
		method  string
		target  string
		headers map[string]string
		want403 bool
	}{
		{
			name:   "safe GET cross-site allowed",
			method: http.MethodGet,
			target: "https://app.example/articles",
			headers: map[string]string{
				"Sec-Fetch-Site": "cross-site",
				"Origin":         "https://evil.example",
			},
		},
		{
			name:   "safe HEAD cross-site allowed",
			method: http.MethodHead,
			target: "https://app.example/articles",
			headers: map[string]string{
				"Sec-Fetch-Site": "cross-site",
			},
		},
		{
			name:   "safe OPTIONS cross-site allowed",
			method: http.MethodOptions,
			target: "https://app.example/articles",
			headers: map[string]string{
				"Sec-Fetch-Site": "cross-site",
			},
		},
		{
			name:   "same-origin POST via Sec-Fetch-Site allowed",
			method: http.MethodPost,
			target: "https://app.example/articles",
			headers: map[string]string{
				"Sec-Fetch-Site": "same-origin",
				"Origin":         "https://app.example",
			},
		},
		{
			name:   "direct navigation POST via Sec-Fetch-Site none allowed",
			method: http.MethodPost,
			target: "https://app.example/articles",
			headers: map[string]string{
				"Sec-Fetch-Site": "none",
			},
		},
		{
			name:   "non-browser POST without Sec-Fetch-Site or Origin allowed",
			method: http.MethodPost,
			target: "https://app.example/articles",
		},
		{
			name:    "cross-site POST via Sec-Fetch-Site rejected",
			method:  http.MethodPost,
			target:  "https://app.example/articles",
			headers: map[string]string{"Sec-Fetch-Site": "cross-site"},
			want403: true,
		},
		{
			name:    "same-site subdomain POST via Sec-Fetch-Site rejected",
			method:  http.MethodPost,
			target:  "https://app.example/articles",
			headers: map[string]string{"Sec-Fetch-Site": "same-site"},
			want403: true,
		},
		{
			name:   "same-origin POST via Origin fallback allowed",
			method: http.MethodPost,
			target: "https://app.example/articles",
			headers: map[string]string{
				"Origin": "https://app.example",
			},
		},
		{
			name:    "cross-origin POST via Origin fallback rejected",
			method:  http.MethodPost,
			target:  "https://app.example/articles",
			headers: map[string]string{"Origin": "https://evil.example"},
			want403: true,
		},
		{
			name:   "trusted cross-origin POST allowed",
			method: http.MethodPost,
			target: "https://app.example/articles",
			headers: map[string]string{
				"Sec-Fetch-Site": "cross-site",
				"Origin":         "https://partner.example",
			},
		},
		{
			name:   "bypass pattern allows cross-site webhook POST",
			method: http.MethodPost,
			target: "https://app.example/webhooks/stripe",
			headers: map[string]string{
				"Sec-Fetch-Site": "cross-site",
				"Origin":         "https://hooks.stripe.com",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.target, nil)
			for k, v := range tc.headers {
				r.Header.Set(k, v)
			}
			resp, err := m.Process(cakehttp.NewServerRequest(r), okNext)
			if tc.want403 {
				if err == nil {
					t.Fatalf("expected 403 error, got response %v", resp)
				}
				if got := cakehttp.ErrorStatus(err); got != http.StatusForbidden {
					t.Fatalf("ErrorStatus = %d, want 403 (%v)", got, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp == nil || string(resp.Body()) != "ok" {
				t.Fatalf("unexpected response: %v", resp)
			}
		})
	}
}

func TestCrossOriginProtectionConfigAndOverrides(t *testing.T) {
	okNext := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().WithStringBody("ok"), nil
	})

	t.Run("invalid trusted origin returns error", func(t *testing.T) {
		_, err := cakehttp.NewCrossOriginProtectionMiddleware(cakehttp.CrossOriginProtectionConfig{
			TrustedOrigins: []string{"not-an-origin"},
		})
		if err == nil {
			t.Fatal("expected error for invalid trusted origin")
		}
	})

	t.Run("SkipCheck bypasses cross-origin check", func(t *testing.T) {
		m, err := cakehttp.NewCrossOriginProtectionMiddleware(cakehttp.CrossOriginProtectionConfig{
			SkipCheck: func(req *cakehttp.ServerRequest) bool {
				return req.Path() == "/api/public"
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "https://app.example/api/public", nil)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		if _, err := m.Process(cakehttp.NewServerRequest(r), okNext); err != nil {
			t.Fatalf("SkipCheck should allow request, got: %v", err)
		}
	})

	t.Run("honours trusted X-Forwarded-Host for Origin comparison", func(t *testing.T) {
		m, err := cakehttp.NewCrossOriginProtectionMiddleware(cakehttp.CrossOriginProtectionConfig{})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:8765/articles", nil)
		r.Header.Set("Origin", "https://blog.example")
		r.Header.Set("X-Forwarded-Host", "blog.example")

		// Without trusting proxy, Host is 127.0.0.1:8765 so Origin mismatches -> 403.
		if _, err := m.Process(cakehttp.NewServerRequest(r), okNext); cakehttp.ErrorStatus(err) != http.StatusForbidden {
			t.Fatalf("untrusted proxy: want 403, got %v", err)
		}
		// With trusted proxy, Host is blog.example matching Origin -> allowed.
		if _, err := m.Process(cakehttp.NewServerRequest(r).WithTrustProxy(true), okNext); err != nil {
			t.Fatalf("trusted proxy: unexpected error %v", err)
		}
	})

	t.Run("honours ServerRequest method override", func(t *testing.T) {
		m, err := cakehttp.NewCrossOriginProtectionMiddleware(cakehttp.CrossOriginProtectionConfig{})
		if err != nil {
			t.Fatal(err)
		}
		r := httptest.NewRequest(http.MethodGet, "https://app.example/articles", nil)
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		req := cakehttp.NewServerRequest(r).WithMethod(http.MethodDelete)
		if _, err := m.Process(req, okNext); cakehttp.ErrorStatus(err) != http.StatusForbidden {
			t.Fatalf("overridden DELETE: want 403, got %v", err)
		}
	})
}

func TestCrossOriginProtectionLayeredWithCsrf(t *testing.T) {
	cop, err := cakehttp.NewCrossOriginProtectionMiddleware(cakehttp.CrossOriginProtectionConfig{})
	if err != nil {
		t.Fatal(err)
	}
	csrf := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	token, err := csrf.CreateToken()
	if err != nil {
		t.Fatal(err)
	}
	salted, err := csrf.SaltToken(token)
	if err != nil {
		t.Fatal(err)
	}

	queue := cakehttp.NewMiddlewareQueue().Add(cop).Add(csrf)
	okNext := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().WithStringBody("saved"), nil
	})

	// Even with a valid CSRF cookie and token, a cross-site request is blocked by CrossOriginProtectionMiddleware.
	cross := httptest.NewRequest(http.MethodPost, "https://app.example/articles", strings.NewReader("_csrfToken="+salted))
	cross.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	cross.Header.Set("Origin", "https://evil.example")
	cross.AddCookie(&http.Cookie{Name: "csrfToken", Value: token})
	crossReq, err := cakehttp.ReadServerRequest(cross, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := queue.Run(crossReq, okNext); cakehttp.ErrorStatus(err) != http.StatusForbidden {
		t.Fatalf("cross-site POST with valid CSRF token: want 403, got %v", err)
	}

	// Same-origin POST with valid CSRF cookie and token passes both layers.
	same := httptest.NewRequest(http.MethodPost, "https://app.example/articles", nil)
	same.Header.Set("Sec-Fetch-Site", "same-origin")
	same.Header.Set("Origin", "https://app.example")
	same.Header.Set("X-CSRF-Token", salted)
	same.AddCookie(&http.Cookie{Name: "csrfToken", Value: token})
	sameReq := cakehttp.NewServerRequest(same)
	resp, err := queue.Run(sameReq, okNext)
	if err != nil {
		t.Fatalf("same-origin POST with valid CSRF token: %v", err)
	}
	if string(resp.Body()) != "saved" {
		t.Fatalf("body = %q, want saved", string(resp.Body()))
	}
}
