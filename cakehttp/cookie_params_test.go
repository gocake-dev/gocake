package cakehttp_test

import (
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func cookieRequest(headers ...string) *cakehttp.ServerRequest {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	for _, h := range headers {
		r.Header.Add("Cookie", h)
	}
	return cakehttp.NewServerRequest(r)
}

// Ports: Http/ServerRequestTest::testGetCookieParams
// Cookies is every request cookie by name, as getCookieParams returns
// $_COOKIE.
func TestCookieParams(t *testing.T) {
	req := cookieRequest("testing=A%20value%20in%20the%20cookie")
	want := map[string]string{"testing": "A value in the cookie"}
	if got := req.Cookies(); !maps.Equal(got, want) {
		t.Errorf("Cookies() = %v, want %v", got, want)
	}
	if _, ok := req.Cookie("not there"); ok {
		t.Error("a missing cookie was found")
	}
}

// A cookie set by JavaScript may hold JSON, quotes or raw UTF-8. PHP keeps
// such values (rawurldecoded, quotes and all); net/http's strict parser
// dropped them, so the application never saw the cookie (REV-50).
func TestCookieValuesKeptAsPHPKeepsThem(t *testing.T) {
	req := cookieRequest(`prefs={"theme":"dark"}; lang=café; t="abc"; b=a\b; e=; n`,
		"second=x%2Cy; prefs=ignored")
	want := map[string]string{
		"prefs":  `{"theme":"dark"}`,
		"lang":   "café",
		"t":      `"abc"`,
		"b":      `a\b`,
		"e":      "",
		"n":      "",
		"second": "x,y",
	}
	if got := req.Cookies(); !maps.Equal(got, want) {
		t.Errorf("Cookies() = %q, want %q", got, want)
	}
	if v, ok := req.Cookie("prefs"); !ok || v != `{"theme":"dark"}` {
		t.Errorf("Cookie(prefs) = %q, %v", v, ok)
	}
}

// Names follow $_COOKIE: not urldecoded, leading whitespace dropped, "."
// and " " turned into "_" before any "[", nameless pairs skipped, the
// first of a name kept.
func TestCookieNamesAsPHP(t *testing.T) {
	req := cookieRequest("a.b=1;  c d=2; %41=3; x[y.z]=4; =5; ;  ; a_b=6; .=7")
	want := map[string]string{
		"a_b":    "1",
		"c_d":    "2",
		"%41":    "3",
		"x[y.z]": "4",
		"_":      "7",
	}
	if got := req.Cookies(); !maps.Equal(got, want) {
		t.Errorf("Cookies() = %q, want %q", got, want)
	}
}

// A name that becomes __Host- or __Secure- only through the "." and " "
// mapping is dropped, as PHP does since the fix for CVE-2022-31629: a
// browser lets a sibling subdomain or a plain-HTTP response set
// "..Host-csrfToken" with any Domain and Path, and read as
// "__Host-csrfToken" it would stand in for the prefixed cookie the browser
// protects (review 400). Names sent with the prefix keep it.
func TestCookiePrefixNotMadeByMangling(t *testing.T) {
	req := cookieRequest("..Host-csrfToken=forged; __Host-csrfToken=real; _.Secure-id=forged; __Secure-x=ok; ._Host-a=forged")
	want := map[string]string{
		"__Host-csrfToken": "real",
		"__Secure-x":       "ok",
	}
	if got := req.Cookies(); !maps.Equal(got, want) {
		t.Errorf("Cookies() = %q, want %q", got, want)
	}
}

// A Cookie header with many pairs reads at most DefaultMaxInputVars of
// them, as PHP's max_input_vars.
func TestCookieCountLimited(t *testing.T) {
	var b strings.Builder
	for i := range cakehttp.DefaultMaxInputVars + 10 {
		if i > 0 {
			b.WriteString("; ")
		}
		b.WriteString("c")
		b.WriteString(strings.Repeat("x", i%7))
		b.WriteString(string(rune('a' + i%26)))
		b.WriteString(strings.Repeat("y", i/182))
		b.WriteString("=v")
	}
	req := cookieRequest(b.String(), "late=1")
	if _, ok := req.Cookie("late"); ok {
		t.Error("a cookie past the limit was read")
	}
}
