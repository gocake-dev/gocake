package cakehttp_test

import (
	"crypto/hmac"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

const testSalt = "a-test-salt-that-is-long-enough-for-hmac"

func init() { utility.SetSalt(testSalt) }

// csrfRequest builds a request with method, form body fields, cookies and
// headers, as the Server would hand it on.
func csrfRequest(t *testing.T, method string, post url.Values, cookies map[string]string, headers map[string]string) *cakehttp.ServerRequest {
	t.Helper()
	var body *strings.Reader
	if post != nil {
		body = strings.NewReader(post.Encode())
	} else {
		body = strings.NewReader("")
	}
	r := httptest.NewRequest(method, "/", body)
	if post != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	for k, v := range cookies {
		r.AddCookie(&http.Cookie{Name: k, Value: v})
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// capture is a handler that remembers the request it got.
type capture struct{ req *cakehttp.ServerRequest }

func (c *capture) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	c.req = req
	return cakehttp.NewResponse(), nil
}

// oldToken is a pre-salting hexadecimal token: 16 random hex characters
// and their HMAC.
func oldToken(t *testing.T) string {
	t.Helper()
	random, err := utility.RandomString(cakehttp.CsrfTokenValueLength)
	if err != nil {
		t.Fatal(err)
	}
	h := hmac.New(sha1.New, []byte(testSalt))
	h.Write([]byte(random))
	return random + hex.EncodeToString(h.Sum(nil))
}

var unsafeMethods = []string{"OPTIONS", "PATCH", "PUT", "POST", "DELETE", "PURGE", "INVALIDMETHOD"}

// mustForbid checks that err is a 403 and returns the headers it sends.
func mustForbid(t *testing.T, err error) http.Header {
	t.Helper()
	he, ok := errors.AsType[*cakehttp.HTTPError](err)
	if !ok || he.Code != http.StatusForbidden {
		t.Fatalf("want a 403 InvalidCsrfToken error, got %v", err)
	}
	return he.Headers
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testSettingCookie
// A first GET must hand out a base64 session cookie scoped to the webroot,
// and the request must carry a salted copy twice as long for the forms.
func TestCsrfSettingCookie(t *testing.T) {
	req := csrfRequest(t, "GET", nil, nil, nil).WithAttribute("webroot", "/dir/")
	h := &capture{}
	resp, err := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}).Process(req, h)
	if err != nil {
		t.Fatal(err)
	}
	c := resp.Cookie("csrfToken")
	if c == nil {
		t.Fatal("should set a token")
	}
	if !regexp.MustCompile(`^[a-zA-Z0-9/+]+={0,2}$`).MatchString(c.Value) {
		t.Errorf("token %q should look like base64", c.Value)
	}
	if !c.Expires.IsZero() || c.MaxAge != 0 || c.Secure || c.HttpOnly || c.Path != "/dir/" {
		t.Errorf("cookie flags: %+v", c)
	}
	attr, _ := h.req.Attribute(cakehttp.CsrfAttribute)
	s, _ := attr.(string)
	if s == c.Value || len(s) != 2*len(c.Value) || !regexp.MustCompile(`^[A-Za-z0-9/+]+=*$`).MatchString(s) {
		t.Errorf("request attribute %q should be a salted copy of %q", s, c.Value)
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testSettingCookieWithCustomOptions, Http/Middleware/CsrfProtectionMiddlewareTest::testConfigurationCookieCreate
// The cookie's name, lifetime and flags are the application's to choose.
func TestCsrfCookieOptions(t *testing.T) {
	req := csrfRequest(t, "GET", nil, nil, nil).WithAttribute("webroot", "/dir/")
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{
		CookieName: "token", Expiry: time.Hour, Secure: true, HTTPOnly: true, SameSite: http.SameSiteStrictMode,
	})
	resp, err := m.Process(req, &capture{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Cookie("csrfToken") != nil {
		t.Error("the default cookie name should not be used")
	}
	c := resp.Cookie("token")
	if c == nil {
		t.Fatal("should set a token")
	}
	if d := time.Until(c.Expires); d < time.Hour-2*time.Second || d > time.Hour {
		t.Errorf("expires in %s, want an hour", d)
	}
	if c.Path != "/dir/" || !c.Secure || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("cookie flags: %+v", c)
	}
	if v := c.String(); !strings.Contains(v, "SameSite=Strict") || !strings.Contains(v, "HttpOnly") {
		t.Errorf("Set-Cookie %q", v)
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testRequestAttributeCompatWithOldToken
// Cookies issued before tokens were salted keep working as they are.
func TestCsrfRequestAttributeCompatWithOldToken(t *testing.T) {
	old := oldToken(t)
	h := &capture{}
	if _, err := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}).Process(
		csrfRequest(t, "GET", nil, map[string]string{"csrfToken": old}, nil), h); err != nil {
		t.Fatal(err)
	}
	if got, _ := h.req.Attribute(cakehttp.CsrfAttribute); got != old {
		t.Errorf("attribute = %v, want the old token %q", got, old)
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testSafeMethodNoCsrfRequired
// Safe methods are never checked, so a bad header on a GET does no harm.
func TestCsrfSafeMethodNoCsrfRequired(t *testing.T) {
	for _, method := range []string{"GET", "HEAD"} {
		req := csrfRequest(t, method, nil, map[string]string{"csrfToken": "testing123"}, map[string]string{"X-CSRF-Token": "nope"})
		if _, err := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}).Process(req, &capture{}); err != nil {
			t.Errorf("%s: %v", method, err)
		}
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testRegenerateTokenOnGetWithInvalidData
// A cookie that is not a token is replaced on the next GET instead of
// locking the visitor out.
func TestCsrfRegenerateTokenOnGetWithInvalidData(t *testing.T) {
	req := csrfRequest(t, "GET", nil, map[string]string{"csrfToken": "*(&"}, nil)
	resp, err := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}).Process(req, &capture{})
	if err != nil {
		t.Fatal(err)
	}
	if c := resp.Cookie("csrfToken"); c == nil || len(c.Value) <= 32 {
		t.Errorf("want a new token cookie, got %+v", c)
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testRedirectResponseCookies, Http/Middleware/CsrfProtectionMiddlewareTest::testDiactorosResponseCookies
// The cookie is set whatever response the application returns, a
// redirect included, and it reaches the client as a Set-Cookie header.
func TestCsrfRedirectResponseCookies(t *testing.T) {
	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetLocation("/"), nil
	}, cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}))
	w := httptest.NewRecorder()
	cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if w.Code != http.StatusFound || !strings.Contains(w.Header().Get("Set-Cookie"), "csrfToken=") {
		t.Errorf("status %d, Set-Cookie %q", w.Code, w.Header().Get("Set-Cookie"))
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testDoubleApplicationFailure
// Applying the middleware twice would issue two tokens; it is refused.
func TestCsrfDoubleApplicationFailure(t *testing.T) {
	req := csrfRequest(t, "GET", nil, nil, nil).WithAttribute(cakehttp.CsrfAttribute, "not-good")
	_, err := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}).Process(req, &capture{})
	if !errors.Is(err, cakehttp.ErrCsrfAppliedTwice) {
		t.Errorf("err = %v", err)
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testValidTokenInHeaderCompat, Http/Middleware/CsrfProtectionMiddlewareTest::testValidTokenInHeader
// JavaScript clients send the token, plain or salted, in X-CSRF-Token.
func TestCsrfValidTokenInHeader(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	for _, method := range unsafeMethods {
		token, err := m.CreateToken()
		if err != nil {
			t.Fatal(err)
		}
		salted, _ := m.SaltToken(token)
		for _, header := range []string{token, salted} {
			req := csrfRequest(t, method, url.Values{"a": {"b"}}, map[string]string{"csrfToken": token}, map[string]string{"X-CSRF-Token": header})
			if _, err := m.Process(req, &capture{}); err != nil {
				t.Errorf("%s: %v", method, err)
			}
		}
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testInvalidTokenInHeader, Http/Middleware/CsrfProtectionMiddlewareTest::testInvalidTokenRequestData
// A cookie that is not a valid token is refused and deleted, so the
// next GET issues a good one.
func TestCsrfInvalidTokenDeletesCookie(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	for _, method := range unsafeMethods {
		for _, req := range []*cakehttp.ServerRequest{
			csrfRequest(t, method, url.Values{"a": {"b"}}, map[string]string{"csrfToken": "testing123"}, map[string]string{"X-CSRF-Token": "nope"}),
			csrfRequest(t, method, url.Values{"_csrfToken": {"nope"}}, map[string]string{"csrfToken": "testing123"}, nil),
		} {
			_, err := m.Process(req, &capture{})
			headers := mustForbid(t, err)
			c, err := http.ParseSetCookie(headers.Get("Set-Cookie"))
			if err != nil || c.Name != "csrfToken" || c.MaxAge >= 0 && !c.Expires.Before(time.Now()) {
				t.Errorf("%s: should delete the cookie, Set-Cookie %q", method, headers.Get("Set-Cookie"))
			}
		}
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testValidTokenRequestDataCompat, Http/Middleware/CsrfProtectionMiddlewareTest::testValidTokenRequestDataSalted
// Forms send the token in _csrfToken; it is checked and then removed, so
// it never reaches an entity.
func TestCsrfValidTokenRequestData(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	for _, method := range unsafeMethods {
		token, _ := m.CreateToken()
		salted, _ := m.SaltToken(token)
		old := oldToken(t)
		for _, pair := range [][2]string{{old, old}, {token, salted}} {
			h := &capture{}
			req := csrfRequest(t, method, url.Values{"_csrfToken": {pair[1]}}, map[string]string{"csrfToken": pair[0]}, nil)
			if _, err := m.Process(req, h); err != nil {
				t.Fatalf("%s: %v", method, err)
			}
			if h.req.Data("_csrfToken") != nil {
				t.Errorf("%s: the token field should be removed", method)
			}
		}
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testInvalidTokenStringCookies, Http/Middleware/CsrfProtectionMiddlewareTest::testInvalidTokenNonStringCookies, Http/Middleware/CsrfProtectionMiddlewareTest::testInvalidTokenEmptyStringCookies
// Hostile token shapes (arrays, non-base64) are refused, never a crash.
// Go cookies are always strings, so the array cases are the form field.
func TestCsrfInvalidTokenShapes(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	for _, body := range []string{"_csrfToken[]=%20%26", "_csrfToken[]=nope", "_csrfToken=*(%26"} {
		r := httptest.NewRequest("POST", "/", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.AddCookie(&http.Cookie{Name: "csrfToken", Value: "*(&"})
		req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.Process(req, &capture{})
		mustForbid(t, err)
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testInvalidTokenIncorrectOrigin, Http/Middleware/CsrfProtectionMiddlewareTest::testInvalidTokenRequestDataMissing
// Matching but forged tokens, and a missing field, are refused: the
// cookie itself must carry a valid HMAC.
func TestCsrfForgedOrMissingToken(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	_, err := m.Process(csrfRequest(t, "POST", url.Values{"_csrfToken": {"this is a match"}}, map[string]string{"csrfToken": "this is a match"}, nil), &capture{})
	mustForbid(t, err)
	token, _ := m.CreateToken()
	_, err = m.Process(csrfRequest(t, "POST", url.Values{}, map[string]string{"csrfToken": token}, nil), &capture{})
	mustForbid(t, err)
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testInvalidTokenMissingCookie
// Without a cookie there is nothing to delete, so no header is sent.
func TestCsrfInvalidTokenMissingCookie(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	for _, method := range unsafeMethods {
		_, err := m.Process(csrfRequest(t, method, url.Values{"_csrfToken": {"could-be-valid"}}, nil, nil), &capture{})
		if headers := mustForbid(t, err); len(headers) != 0 {
			t.Errorf("%s: should not send any header, got %v", method, headers)
		}
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testConfigurationValidate
// A renamed cookie and field are the ones checked.
func TestCsrfConfigurationValidate(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{CookieName: "token", Field: "token", Expiry: 90 * time.Second})
	token, _ := m.CreateToken()
	req := csrfRequest(t, "POST", url.Values{"_csrfToken": {"no match"}, "token": {token}}, map[string]string{"csrfToken": "nope", "token": token}, nil)
	if _, err := m.Process(req, &capture{}); err != nil {
		t.Error(err)
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testSkippingTokenCheckUsingSkipCheckCallback
// An application can exempt requests (an API with its own auth); the
// token field is still removed.
func TestCsrfSkipCheck(t *testing.T) {
	called := false
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{SkipCheck: func(req *cakehttp.ServerRequest) bool {
		called = req.Method() == "POST"
		return true
	}})
	h := &capture{}
	if _, err := m.Process(csrfRequest(t, "POST", url.Values{"_csrfToken": {"foo"}}, nil, nil), h); err != nil {
		t.Fatal(err)
	}
	if !called || len(h.req.ParsedBody()) != 0 {
		t.Errorf("called %v, body %v", called, h.req.ParsedBody())
	}
}

// Ports: Http/Middleware/CsrfProtectionMiddlewareTest::testSaltToken
// Every salting of a token differs, so pages never repeat the secret, and
// unsalting gives the token back.
func TestCsrfSaltToken(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	token, _ := m.CreateToken()
	seen := map[string]bool{}
	for range 10 {
		s, err := m.SaltToken(token)
		if err != nil {
			t.Fatal(err)
		}
		seen[s] = true
		if m.UnsaltToken(s) != token {
			t.Fatalf("UnsaltToken(SaltToken(t)) != t")
		}
	}
	if len(seen) != 10 {
		t.Errorf("%d distinct salted tokens of 10", len(seen))
	}
}

// queueApp is an Application with the given middleware and handler.
type queueApp struct {
	handle     cakehttp.HandlerFunc
	middleware []cakehttp.Middleware
}

func (a queueApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(a.middleware...)
}

func (a queueApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.handle(req)
}

func appFunc(handle cakehttp.HandlerFunc, middleware ...cakehttp.Middleware) cakehttp.Application {
	return queueApp{handle: handle, middleware: middleware}
}

// A handler that returns neither a response nor an error is a programming
// error; the middleware that sets the token cookie on the way out must
// report it, not panic on the missing response.
func TestCsrfNextReturnsNoResponse(t *testing.T) {
	req := csrfRequest(t, "GET", nil, nil, nil)
	none := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) { return nil, nil })
	resp, err := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{}).Process(req, none)
	if resp != nil || !errors.Is(err, cakehttp.ErrNoResponse) {
		t.Fatalf("got %v, %v; want ErrNoResponse", resp, err)
	}
}

// With HostPrefix the cookie is a __Host- cookie: Secure, at "/" (not the
// webroot) and without a Domain, even over plain HTTP, so that browsers
// accept it only from this host over HTTPS and a subdomain cannot plant a
// token. The middleware reads and checks the prefixed cookie.
func TestCsrfHostPrefix(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HostPrefix: true})
	resp, err := m.Process(csrfRequest(t, "GET", nil, nil, nil).WithAttribute("webroot", "/dir/"), &capture{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Cookie("csrfToken") != nil {
		t.Error("the unprefixed cookie should not be set")
	}
	c := resp.Cookie("__Host-csrfToken")
	if c == nil {
		t.Fatal("should set __Host-csrfToken")
	}
	if !c.Secure || c.Path != "/" || c.Domain != "" {
		t.Errorf("cookie flags: %+v, want Secure, Path / and no Domain", c)
	}

	// A name that already has the prefix is not prefixed twice.
	named := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HostPrefix: true, CookieName: "__Host-token"})
	if resp, err = named.Process(csrfRequest(t, "GET", nil, nil, nil), &capture{}); err != nil || resp.Cookie("__Host-token") == nil {
		t.Errorf("CookieName __Host-token: %v, cookies %v", err, resp.Cookies())
	}

	// A __Host- CookieName with HostPrefix false still enforces Secure and Path "/".
	implicitHost := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{CookieName: "__Host-csrf"})
	resp, err = implicitHost.Process(csrfRequest(t, "GET", nil, nil, nil).WithAttribute("webroot", "/sub/"), &capture{})
	if err != nil {
		t.Fatal(err)
	}
	if hc := resp.Cookie("__Host-csrf"); hc == nil || !hc.Secure || hc.Path != "/" || hc.Domain != "" {
		t.Errorf("__Host- with HostPrefix=false: cookie = %+v, want Secure, Path /, no Domain", hc)
	}

	token, err := m.CreateToken()
	if err != nil {
		t.Fatal(err)
	}
	post := url.Values{"_csrfToken": {token}}
	if _, err := m.Process(csrfRequest(t, "POST", post, map[string]string{"__Host-csrfToken": token}, nil), &capture{}); err != nil {
		t.Errorf("POST with the prefixed cookie: %v", err)
	}
	_, err = m.Process(csrfRequest(t, "POST", post, map[string]string{"csrfToken": token}, nil), &capture{})
	mustForbid(t, err)
}

func TestDevCookieSuffixIsolation(t *testing.T) {
	t.Setenv(cakehttp.DevCookieSuffixEnv, "wt-14/branch")

	cfg := cakehttp.DevCsrfConfig(cakehttp.CsrfConfig{HTTPOnly: true})
	if cfg.CookieName != "csrfToken_wt-14_branch" {
		t.Fatalf("DevCsrfConfig CookieName = %q", cfg.CookieName)
	}
	// Calling WithDevCookieSuffix twice with the same suffix is idempotent.
	if again := cfg.WithDevCookieSuffix("wt-14/branch"); again.CookieName != cfg.CookieName {
		t.Fatalf("expected idempotent cookie suffix, got %q", again.CookieName)
	}

	// NewCsrfProtectionMiddleware automatically applies GOCAKE_DEV_COOKIE_SUFFIX when CookieName is empty.
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	resp, err := m.Process(csrfRequest(t, "GET", nil, nil, nil), &capture{})
	if err != nil {
		t.Fatal(err)
	}
	if resp.Cookie("csrfToken_wt-14_branch") == nil {
		t.Fatalf("expected isolated CSRF cookie, got %v", resp.Cookies())
	}

	srvCfg, err := cakehttp.ServerConfigFromEnv(func(k string) (string, bool) {
		if k == cakehttp.DevCookieSuffixEnv {
			return "wt-14/branch", true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	if srvCfg.Session.Cookie != "CAKEPHP_wt-14_branch" {
		t.Fatalf("Session.Cookie = %q", srvCfg.Session.Cookie)
	}

	handler := &capture{}
	baseApp := cakehttp.NewBaseApplication("", nil, handler)
	if baseApp.Handler() != handler {
		t.Fatal("BaseApplication.Handler() did not return configured handler")
	}
}
