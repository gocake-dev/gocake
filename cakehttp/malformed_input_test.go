package cakehttp_test

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// The malformed inputs below are those of the blog's acceptance test
// TestMalformedRequestsNeverCauseServerErrors, fed to each parser of this
// package on its own, so that a parser that would panic or fail with a
// server error is found here and not by a client.

var malformedLong = strings.Repeat("a", 5000)

var malformedQueries = []string{
	"page=abc", "page=-1", "page=99999999999999999999999", "page[]=1", "limit=-5",
	"sort=title%3BDROP%20TABLE%20articles", "sort[]=title", "sort=", "direction=sideways",
	"sort=title&direction=" + malformedLong, "%zz=1", "a=%", "=&&&=", "&", "=", "%", "a=1;b=2",
	"a=%ff%fe", "a=%00", "a[=1", "b]=2", strings.Repeat("c=1&", 3000),
}

var malformedHeaders = []map[string]string{
	{"Cookie": "=; ;;; =x; a; csrfToken"},
	{"Cookie": "csrfToken=" + malformedLong + malformedLong},
	{"Cookie": strings.Repeat("c=1; ", 3000)},
	{"Cookie": "csrfToken=\"unterminated"},
	{"Cookie": "csrfToken=%zz"},
	{"Accept": malformedLong}, {"Accept": ";;;,,,q=x"}, {"Accept": "q=;q=;,;"}, {"Accept-Language": malformedLong},
	{"Accept-Language": ";;;,,,q=x"},
	{"X-Forwarded-Proto": "gopher"}, {"X-Forwarded-For": malformedLong}, {"X-Forwarded-Host": "evil.example"},
	{"X-HTTP-Method-Override": "BREW"}, {"X-HTTP-Method-Override": "get"}, {"Content-Length": "0"},
	{"Range": "bytes=9-1,5-,-" + malformedLong}, {"If-Modified-Since": "not a date"},
	{"Authorization": "Basic %%%"}, {"Authorization": "Bearer " + malformedLong},
}

const formType = "application/x-www-form-urlencoded"

var malformedBodies = []struct{ contentType, body string }{
	{"multipart/form-data", "no boundary"},
	{"multipart/form-data; boundary=", "x"},
	{"multipart/form-data; boundary=b", "--b\r\nContent-Disposition: form-data; name=\r\n\r\n"},
	{formType, "%zz=%&=&&a[=1&b]=2&c[[]]=3&[]=4"},
	{formType + "; charset=klingon", "title=x"},
	{formType + ";;;", "_method[]=PUT&title=x"},
	{formType, "_method=BREW&title=x"},
	{formType, "_method=&title=x"},
	{"application/json", "{"}, {"application/json", "\xff\xfe"}, {"application/json", "null"},
	{"application/json", `"just a string"`}, {"application/json", "[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[["},
	{"application/json", `{"title":{"nested":["not","a","string"]},"body":7,"tag_string":[]}`},
	{"APPLICATION/JSON; charset=klingon", `{"a":`}, {"text/json", "\x00"},
	{"application/xml", "<a><b></a>"}, {"text/plain", malformedLong}, {";;;", "x"}, {"", "title=x"},
}

var malformedMethods = []string{"PUT", "PATCH", "DELETE", "OPTIONS", "HEAD", "TRACE", "PROPFIND", "BREW"}

// wantClientError fails unless err is nil or answers with a 4xx status.
func wantClientError(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		return
	}
	if status := cakehttp.ErrorStatus(err); status < 400 || status > 499 {
		t.Errorf("%s: %v answers %d, want a 4xx", what, err, status)
	}
}

// Malformed query strings are read pair by pair: a broken escape is kept
// as sent (PHP's urldecode), never an error, and no more than MaxInputVars
// pairs are kept, so a flood of pairs does not reach the application.
func TestQueryMalformed(t *testing.T) {
	for _, raw := range malformedQueries {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.URL.RawQuery = raw
		req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{MaxInputVars: 100})
		if err != nil {
			t.Errorf("%.40q: %v", raw, err)
			continue
		}
		n := 0
		for _, values := range req.Query() {
			n += len(values)
		}
		if n > 100 {
			t.Errorf("%.40q: %d query values, over the limit of 100", raw, n)
		}
	}
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.URL.RawQuery = "%zz=1&a=%&ok=1"
	if q := cakehttp.NewServerRequest(r).Query(); len(q) != 3 || q.Get("%zz") != "1" || q.Get("a") != "%" || q.Get("ok") != "1" {
		t.Errorf("malformed escapes should be kept as sent, as PHP's urldecode keeps them: %v", q)
	}
}

// A Cookie header that does not parse yields no cookie rather than an
// error, and an oversized cookie is read as it is.
func TestCookieMalformed(t *testing.T) {
	for _, h := range malformedHeaders {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		req := cakehttp.NewServerRequest(r)
		v, ok := req.Cookie("csrfToken")
		if !ok && v != "" {
			t.Errorf("%.40v: a missing cookie has the value %.20q", h, v)
		}
	}
}

// Malformed Accept and Accept-Language headers negotiate nothing they do
// not name: the preferred type is one of the choices or none.
func TestAcceptMalformed(t *testing.T) {
	for _, h := range malformedHeaders {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		req := cakehttp.NewServerRequest(r)
		choices := []string{"text/html", "application/json"}
		if got := cakehttp.PreferredType(req, choices...); got != "" && !slices.Contains(choices, got) {
			t.Errorf("%.40v: PreferredType = %.40q", h, got)
		}
		_ = cakehttp.ParseAcceptHeader(req)
		_ = cakehttp.AcceptedLanguages(req)
		_ = cakehttp.AcceptLanguage(req, "en")
	}
}

// Reading the request, its form body and its method override never fails
// on malformed input: an override that is not a method the body may carry
// empties the body, and a body that is not a form is left for the body
// parser.
func TestReadServerRequestMalformed(t *testing.T) {
	for _, method := range append([]string{http.MethodPost}, malformedMethods...) {
		for _, c := range malformedBodies {
			r := httptest.NewRequest(method, "/", strings.NewReader(c.body))
			r.Header.Set("Content-Type", c.contentType)
			req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
			if err != nil {
				t.Errorf("%s %q %.20q: %v", method, c.contentType, c.body, err)
				continue
			}
			if _, present := req.ParsedBody()["_method"]; present {
				t.Errorf("%s %q: _method stays in the body", method, c.contentType)
			}
		}
		for _, h := range malformedHeaders {
			r := httptest.NewRequest(method, "/", nil)
			for k, v := range h {
				r.Header.Set(k, v)
			}
			if _, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{}); err != nil {
				t.Errorf("%s %.40v: %v", method, h, err)
			}
		}
	}
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader("_method=BREW&title=x"))
	r.Header.Set("Content-Type", formType)
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil || req.Method() != "BREW" || len(req.ParsedBody()) != 0 {
		t.Errorf("an override to BREW: method %q body %v err %v", req.Method(), req.ParsedBody(), err)
	}
}

// The body parser refuses a body it cannot parse with a 400 and leaves
// alone the content types it has no parser for.
func TestBodyParserMalformed(t *testing.T) {
	m := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{})
	for _, method := range append([]string{http.MethodPost}, malformedMethods...) {
		for _, c := range malformedBodies {
			_, err := parseBody(t, m, method, c.contentType, c.body)
			wantClientError(t, method+" "+c.contentType+" "+c.body, err)
		}
	}
	for _, body := range []string{"{", "\xff\xfe", `{"a":`, "\x00", "[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[[["} {
		if _, err := parseBody(t, m, http.MethodPost, "application/json", body); cakehttp.ErrorStatus(err) != http.StatusBadRequest {
			t.Errorf("%q: %v, want a 400", body, err)
		}
	}
}

// Whatever the cookie and the method, the CSRF middleware answers with a
// response or a 403, never with a server error: a GET with a broken token
// cookie gets a new one, a POST with it is refused.
func TestCsrfMalformedCookies(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	for _, method := range append([]string{http.MethodGet, http.MethodPost}, malformedMethods...) {
		for _, h := range malformedHeaders {
			r := httptest.NewRequest(method, "/", strings.NewReader("title=x"))
			r.Header.Set("Content-Type", formType)
			for k, v := range h {
				r.Header.Set(k, v)
			}
			r.Header.Set("X-CSRF-Token", malformedLong)
			req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.Process(req, &capture{})
			wantClientError(t, method+" "+h["Cookie"], err)
			if req.Method() == http.MethodPost && err == nil {
				t.Errorf("POST %.40v with a forged token was let through", h)
			}
		}
	}
}

// csrfApp is an application with the body parser and the CSRF middleware
// in front of a handler that reads what a controller would read.
type csrfApp struct{}

func (csrfApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}),
	)
}

func (csrfApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	_ = req.DataString("title")
	_ = req.Query().Get("page")
	_ = cakehttp.PreferredType(req, "text/html", "application/json")
	req.Session().Write("seen", true)
	return cakehttp.NewResponse(), nil
}

// The server as a whole, with its session, the body parser and the CSRF
// middleware, answers every malformed request with a status below 500
// and without recovering from a panic.
func TestServerMalformedRequests(t *testing.T) {
	var logs bytes.Buffer
	s := cakehttp.NewServer(csrfApp{}, cakehttp.ServerConfig{}, slog.New(slog.NewTextHandler(&logs, nil)))
	check := func(r *http.Request) {
		t.Helper()
		resp := serve(t, s, r)
		if resp.StatusCode >= 500 {
			t.Errorf("%s %.60s: %d", r.Method, r.URL.RawQuery, resp.StatusCode)
		}
	}
	for _, raw := range malformedQueries {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.URL.RawQuery = raw
		check(r)
	}
	for _, h := range malformedHeaders {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		for k, v := range h {
			r.Header.Set(k, v)
		}
		check(r)
	}
	for _, method := range append([]string{http.MethodPost}, malformedMethods...) {
		for _, c := range malformedBodies {
			r := httptest.NewRequest(method, "/", strings.NewReader(c.body))
			r.Header.Set("Content-Type", c.contentType)
			r.Header.Set("X-CSRF-Token", "not a token")
			check(r)
		}
	}
	if strings.Contains(logs.String(), "panic") {
		t.Errorf("the server recovered from a panic:\n%.2000s", logs.String())
	}
}
