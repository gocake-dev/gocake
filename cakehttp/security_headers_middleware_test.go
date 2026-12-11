package cakehttp_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// The headers stop content sniffing, framing (clickjacking) and leaking
// URLs in Referer; every response must carry them.
//
// Ports: Http/Middleware/SecurityHeadersMiddlewareTest::testAddingSecurityHeaders
func TestAddingSecurityHeaders(t *testing.T) {
	m := cakehttp.NewSecurityHeadersMiddleware().
		SetCrossDomainPolicy("").
		SetReferrerPolicy("").
		SetXFrameOptions("", "").
		SetXSSProtection("").
		NoOpen().
		NoSniff().
		SetPermissionsPolicy("camera=(), geolocation=(), microphone=()")
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	resp, err := m.Process(req, &capture{})
	if err != nil {
		t.Fatal(err)
	}
	want := http.Header{
		"Content-Type":                      {"text/html; charset=UTF-8"},
		"X-Permitted-Cross-Domain-Policies": {"all"},
		"X-Xss-Protection":                  {"1; mode=block"},
		"Referrer-Policy":                   {"same-origin"},
		"X-Frame-Options":                   {"sameorigin"},
		"X-Download-Options":                {"noopen"},
		"X-Content-Type-Options":            {"nosniff"},
		"Permissions-Policy":                {"camera=(), geolocation=(), microphone=()"},
	}
	if got := resp.Header(); !reflect.DeepEqual(got, want) {
		t.Errorf("headers = %v\nwant %v", got, want)
	}
}

// expectPanic runs f and returns the error it panicked with.
func expectPanic(t *testing.T, f func()) (err error) {
	t.Helper()
	defer func() {
		r := recover()
		e, ok := r.(error)
		if !ok {
			t.Fatalf("want a panic with an error, got %v", r)
		}
		err = e
	}()
	f()
	return nil
}

// A misspelt option must stop the application at start-up rather than
// send a header browsers ignore.
//
// Ports: Http/Middleware/SecurityHeadersMiddlewareTest::testInvalidArgumentExceptionForsetXFrameOptionsUrl, Http/Middleware/SecurityHeadersMiddlewareTest::testCheckValues
func TestSecurityHeadersInvalidArguments(t *testing.T) {
	err := expectPanic(t, func() { cakehttp.NewSecurityHeadersMiddleware().SetXFrameOptions(cakehttp.FrameAllowFrom, "") })
	if want := "cakehttp: the 2nd arg $url can not be empty when `allow-from` is used"; err.Error() != want {
		t.Errorf("got %q", err)
	}
	err = expectPanic(t, func() { cakehttp.NewSecurityHeadersMiddleware().SetCrossDomainPolicy("INVALID-VALUE!") })
	if want := "cakehttp: invalid arg `INVALID-VALUE!`, use one of these: `all`, `none`, `master-only`, `by-content-type`, `by-ftp-filename`"; err.Error() != want {
		t.Errorf("got %q", err)
	}
	m := cakehttp.NewSecurityHeadersMiddleware().SetXFrameOptions(cakehttp.FrameAllowFrom, "https://example.com")
	resp, err := m.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), &capture{})
	if err != nil || resp.Header().Get("X-Frame-Options") != "allow-from https://example.com" {
		t.Errorf("allow-from: %v, %v", resp.Header(), err)
	}
}

type erroringHandler struct{ err error }

func (f erroringHandler) Handle(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return nil, f.err
}

// An error passes through unchanged, for the error handling to render.
func TestSecurityHeadersPassErrorsThrough(t *testing.T) {
	boom := errors.New("boom")
	resp, err := cakehttp.NewSecurityHeadersMiddleware().NoSniff().
		Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), erroringHandler{boom})
	if resp != nil || !errors.Is(err, boom) {
		t.Errorf("got %v, %v", resp, err)
	}
}

// A strict policy is what makes injected inline script harmless; the
// default look must work under it, so the policy string is pinned here
// and every page of the blog is served with it.
func TestSecurityHeadersContentSecurityPolicy(t *testing.T) {
	if want := "default-src 'self'; img-src 'self' data:"; cakehttp.ContentSecurityPolicySelf != want {
		t.Errorf("ContentSecurityPolicySelf = %q, want %q", cakehttp.ContentSecurityPolicySelf, want)
	}
	m := cakehttp.NewSecurityHeadersMiddleware().SetContentSecurityPolicy(cakehttp.ContentSecurityPolicySelf)
	resp, err := m.Process(cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), &capture{})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Header().Values("Content-Security-Policy"); !reflect.DeepEqual(got, []string{cakehttp.ContentSecurityPolicySelf}) {
		t.Errorf("Content-Security-Policy = %q", got)
	}
	err = expectPanic(t, func() {
		cakehttp.NewSecurityHeadersMiddleware().SetContentSecurityPolicy("default-src 'self'\r\nSet-Cookie: x=1")
	})
	if err == nil {
		t.Error("a policy with a line break was accepted")
	}
}
