package cakehttp_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
)

// Ports: Http/Cookie/CookieTest::testToHeaderValue
// A cookie value is sent rawurlencoded, as CakePHP sends it, so that a
// space, a quote, a semicolon or a non-ASCII letter reaches the browser
// and comes back unchanged; net/http alone would quote or drop them.
func TestCookieHeaderValueIsRawURLEncoded(t *testing.T) {
	if got := cakehttp.CookieHeader(&http.Cookie{Name: "cakephp", Value: "cakephp-rocks", Path: "/"}); got != "cakephp=cakephp-rocks; Path=/" {
		t.Errorf("plain cookie: %q", got)
	}
	expires := time.Date(2027, 12, 1, 12, 0, 0, 0, time.UTC)
	got := cakehttp.CookieHeader(&http.Cookie{
		Name: "cakephp", Value: `a b;"c",é+~`, Path: "/", Domain: "cakephp.org", Expires: expires,
		HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode,
	})
	c, err := http.ParseSetCookie(got)
	if err != nil {
		t.Fatalf("%q: %v", got, err)
	}
	if c.Value != "a%20b%3B%22c%22%2C%C3%A9%2B~" || c.Domain != "cakephp.org" || c.Path != "/" ||
		!c.Expires.Equal(expires) || !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteStrictMode {
		t.Errorf("Set-Cookie %q parsed as %+v", got, c)
	}
}

// Ports: Http/ResponseTest::testGetCookies
// The Server writes every cookie encoded, a request reads it back decoded
// (rawurldecode: "+" stays "+"), and a cookie is found whatever the case
// of its name, as in CakePHP's CookieCollection.
func TestCookiesRoundTripThroughTheServer(t *testing.T) {
	var seen string
	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		seen, _ = req.Cookie("x")
		resp := cakehttp.NewResponse()
		if err := resp.SetCookie(&http.Cookie{Name: "testing", Value: "a b"}); err != nil {
			return nil, err
		}
		if err := resp.SetCookie(&http.Cookie{Name: "test2", Value: "b", Path: "/test", Secure: true}); err != nil {
			return nil, err
		}
		return resp, nil
	})
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("Cookie", "x=a%20b+c%2B%zz")
	res := serve(t, cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil), r)
	if seen != "a b+c+%zz" {
		t.Errorf("request cookie = %q", seen)
	}
	cookies := map[string]*http.Cookie{}
	for _, c := range res.Cookies() {
		cookies[c.Name] = c
	}
	if c := cookies["testing"]; c == nil || c.Value != "a%20b" || c.Path != "/" {
		t.Errorf("testing cookie: %+v", c)
	}
	if c := cookies["test2"]; c == nil || c.Value != "b" || c.Path != "/test" || !c.Secure {
		t.Errorf("test2 cookie: %+v", c)
	}

	resp := cakehttp.NewResponse()
	if err := resp.SetCookie(&http.Cookie{Name: "Remember", Value: "1"}); err != nil {
		t.Fatal(err)
	}
	if c := resp.Cookie("remember"); c == nil || c.Value != "1" {
		t.Errorf("Cookie(remember) = %+v", c)
	}
	if resp.Cookie("other") != nil {
		t.Error("an unknown cookie was found")
	}
}

// An empty csrfToken cookie counts as a cookie, as CakePHP compares the
// cookie data with null: a GET does not replace it with a new token.
func TestCsrfEmptyCookieIsPresent(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	c := &capture{}
	resp, err := m.Process(csrfRequest(t, "GET", nil, map[string]string{"csrfToken": ""}, nil), c)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Cookie("csrfToken") != nil {
		t.Error("a GET with an empty token cookie got a new cookie")
	}
	if v, _ := c.req.Attribute(cakehttp.CsrfAttribute); v != nil {
		t.Errorf("token attribute %v from an empty cookie", v)
	}
}

// A token is decoded as PHP's strict base64_decode decodes it
// (utility.Base64Decode; TestBase64DecodeIsPHPStrict). An unpadded cookie is still a
// valid token: it is salted for the forms, and an unsalted copy of it in
// the header matches it (the body and header are compared with the cookie
// as strings, so a salted token unsalts to the padded form, as in PHP).
func TestCsrfTokensDecodeAsPHPBase64(t *testing.T) {
	m := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	token, err := m.CreateToken()
	if err != nil {
		t.Fatal(err)
	}
	unpadded := strings.TrimRight(token, "=")
	if unpadded == token {
		t.Fatalf("token %q has no padding to drop", token)
	}
	c := &capture{}
	if _, err := m.Process(csrfRequest(t, "GET", nil, map[string]string{"csrfToken": unpadded}, nil), c); err != nil {
		t.Fatal(err)
	}
	salted, _ := c.req.Attribute(cakehttp.CsrfAttribute)
	if s, _ := salted.(string); m.UnsaltToken(s) != token {
		t.Errorf("an unpadded cookie was not salted: attribute %v", salted)
	}
	headers := map[string]string{"X-CSRF-Token": unpadded}
	if _, err := m.Process(csrfRequest(t, "POST", url.Values{}, map[string]string{"csrfToken": unpadded}, headers), &capture{}); err != nil {
		t.Errorf("an unpadded cookie is a valid token: %v", err)
	}

}

// Ports: Http/SessionTest::testKeyExploit
// A session name built from request input with Hash's tokens in it must
// not plant a value that reading the same name finds.
func TestSessionKeyExploit(t *testing.T) {
	s := cakehttp.NewSession(t.Context(), cakehttp.SessionConfig{}, "")
	key := "a'] = 1; phpinfo(); $_SESSION['a"
	s.Write(key, "haxored")
	if v := s.Read(key); v != nil {
		t.Errorf("Read(%q) = %v", key, v)
	}
	s.Write("{n}.x", "haxored")
	if v := s.Read("{n}.x"); v != nil {
		t.Errorf("Read({n}.x) = %v", v)
	}
	if !s.Started() {
		t.Error("Write must start the session even when it writes nothing")
	}
}

// SetLifetime is also how long the store keeps the session, as CakePHP
// sets session.gc_maxlifetime with it: a "remember me" session that may
// stay idle for an hour must not be dropped by the store after the
// configured minute.
func TestSessionSetLifetimeKeepsTheStoredData(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	clock := func() time.Time { return now }
	handler := cakehttp.NewMemorySessionHandler()
	cakehttp.SetMemoryHandlerClock(handler, clock)
	config := cakehttp.SessionConfig{Timeout: time.Minute, Handler: handler}

	s := cakehttp.NewSession(t.Context(), config, "")
	cakehttp.SetSessionClock(s, clock)
	if err := s.SetLifetime(time.Hour); err != nil {
		t.Fatal(err)
	}
	s.Write("Auth.id", 7)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	id := s.ID()

	now = now.Add(30 * time.Minute)
	back := cakehttp.NewSession(t.Context(), config, id)
	cakehttp.SetSessionClock(back, clock)
	if err := back.SetLifetime(time.Hour); err != nil {
		t.Fatal(err)
	}
	if back.Read("Auth.id") == nil || back.ID() != id {
		t.Fatalf("the store dropped a session within its lifetime: %v under %q", back.ReadAll(), back.ID())
	}

	// Without SetLifetime the configured timeout holds for the store too.
	short := cakehttp.NewSession(t.Context(), config, "")
	cakehttp.SetSessionClock(short, clock)
	short.Write("a", 1)
	if err := short.Close(); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	if _, found, _ := handler.Read(t.Context(), short.ID()); found {
		t.Error("a session outlived the configured timeout in the store")
	}
}

// truncatedBody ends with io.ErrUnexpectedEOF, as net/http's body does
// when the connection closes before the declared Content-Length.
type truncatedBody struct{ r io.Reader }

func (b *truncatedBody) Read(p []byte) (int, error) {
	n, err := b.r.Read(p)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

// A client that sends less body than it declared made a bad request: a
// 400, not a 500 logged as the server's fault, whichever parser reads it.
func TestTruncatedBodyIsABadRequest(t *testing.T) {
	app := appFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}, cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}))
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	for _, contentType := range []string{"application/x-www-form-urlencoded", "application/json"} {
		r := httptest.NewRequest(http.MethodPost, "/", nil)
		r.Body = io.NopCloser(&truncatedBody{strings.NewReader(`{"a":`)})
		r.ContentLength = 100
		r.Header.Set("Content-Type", contentType)
		if res := serve(t, s, r); res.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: status %d, want 400", contentType, res.StatusCode)
		}
	}
}

// panicStream writes some of the body, then panics.
type panicStream struct{ sent bool }

func (p *panicStream) Read(b []byte) (int, error) {
	if p.sent {
		panic("stream broke")
	}
	p.sent = true
	return copy(b, "partial body"), nil
}

// A panic while the body is being written comes after the status line
// was sent: the Server must not write a second status or append an error
// page to the body, which would make the broken response look whole. It
// aborts the connection instead (http.ErrAbortHandler).
func TestPanicWhileWritingTheBodyAbortsTheResponse(t *testing.T) {
	app := appFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBodyStream(&panicStream{}), nil
	})
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	w := httptest.NewRecorder()
	func() {
		defer func() {
			if p := recover(); p != http.ErrAbortHandler { //nolint:errorlint,err113 // net/http's sentinel panic value is compared as it documents
				t.Errorf("panic value %v, want http.ErrAbortHandler", p)
			}
		}()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	}()
	if w.Code != http.StatusOK || w.Body.String() != "partial body" {
		t.Errorf("status %d, body %q", w.Code, w.Body.String())
	}
}

// The method is upper-cased once, when the request is made, so routing
// (which upper-cases), IsMethod and the CSRF middleware agree on what a
// request line "delete" is (REV-83). Before, IsMethod compared with the
// method as sent while routing upper-cased it: a request line "post"
// reached the POST login action but passed a limiter that asked
// IsMethod("post"). OriginalMethod keeps the method as it was written.
func TestMethodIsUpperCasedOnce(t *testing.T) {
	lower := cakehttp.NewServerRequest(httptest.NewRequest("delete", "/posts/1", nil))
	if lower.Method() != http.MethodDelete || !lower.IsMethod("delete") || !lower.IsMethod("DELETE") {
		t.Errorf("Method() = %q: the method \"delete\" is a DELETE", lower.Method())
	}
	if lower.OriginalMethod() != "delete" {
		t.Errorf("OriginalMethod() = %q, want delete", lower.OriginalMethod())
	}
	if err := lower.AllowMethod("post", "delete"); err != nil {
		t.Errorf("AllowMethod: %v", err)
	}
	if got := lower.WithMethod("patch").Method(); got != http.MethodPatch {
		t.Errorf("WithMethod(patch).Method() = %q", got)
	}
}

// A form posted with the request line "post" and no CSRF token is
// refused: the CSRF middleware sees the same POST that routing does.
func TestCsrfChecksLowerCaseMethod(t *testing.T) {
	r := httptest.NewRequest("post", "/articles/add", strings.NewReader(""))
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	mw := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	_, err = mw.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	if cakehttp.ErrorStatus(err) != http.StatusForbidden {
		t.Errorf("lower-case post without a token: %v, want a 403", err)
	}
}
