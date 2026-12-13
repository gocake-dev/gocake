package middlewaretest

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

var base64Re = regexp.MustCompile(`^[A-Za-z0-9+/]+=*$`)

var csrfUnsafeMethods = []string{"OPTIONS", "PATCH", "PUT", "POST", "DELETE", "PURGE", "INVALIDMETHOD"}

// Ports: Http/Middleware/SessionCsrfProtectionMiddlewareTest::testSettingTokenInSession, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testSafeMethodNoCsrfRequired, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testSaltToken, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testRegenerateToken
func TestSessionCsrfTokenLifecycle(t *testing.T) {
	okHandler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})
	m := cakehttp.NewSessionCsrfProtectionMiddleware(cakehttp.SessionCsrfConfig{})

	// testSettingTokenInSession
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)).WithAttribute("webroot", "/dir/")
	var updated *cakehttp.ServerRequest
	resp, err := m.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		updated = r
		return cakehttp.NewResponse(), nil
	}))
	if err != nil || resp == nil {
		t.Fatalf("Process GET: %v", err)
	}
	tok, _ := updated.Session().Read("csrfToken").(string)
	attr, _ := updated.Attribute("csrfToken")
	attrStr, _ := attr.(string)
	if tok == "" || !base64Re.MatchString(tok) || attrStr == tok || len(attrStr) != len(tok)*2 || !base64Re.MatchString(attrStr) {
		t.Fatalf("unexpected token=%q attr=%q", tok, attrStr)
	}

	// testSafeMethodNoCsrfRequired
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		r := httptest.NewRequest(method, "/", nil)
		r.Header.Set("X-CSRF-Token", "nope")
		sr := cakehttp.NewServerRequest(r)
		sr.Session().Write("csrfToken", "testing123")
		if _, err := m.Process(sr, okHandler); err != nil {
			t.Fatalf("safe method %s failed: %v", method, err)
		}
	}

	// testSaltToken
	baseTok := m.CreateToken()
	seen := map[string]bool{}
	for range 10 {
		seen[m.SaltToken(baseTok)] = true
	}
	if len(seen) != 10 {
		t.Fatalf("expected 10 unique salted tokens, got %d", len(seen))
	}

	// testRegenerateToken
	rArt := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/articles/", nil))
	regen := cakehttp.ReplaceSessionCsrfToken(rArt, "")
	if regen == rArt {
		t.Fatal("expected copy")
	}
	sTok, _ := regen.Session().Read("csrfToken").(string)
	aTok, _ := regen.Attribute("csrfToken")
	if sTok == "" || aTok == "" || sTok == aTok {
		t.Fatalf("ReplaceSessionCsrfToken default failed: s=%q a=%v", sTok, aTok)
	}
	regenCustom := cakehttp.ReplaceSessionCsrfToken(rArt, "custom-key")
	if regenCustom == rArt || regenCustom.Session().Read("custom-key") == nil {
		t.Fatal("ReplaceSessionCsrfToken custom key failed")
	}
	if v, ok := regenCustom.Attribute("custom-key"); !ok || v == "" {
		t.Fatal("missing custom-key attribute")
	}
}

// Ports: Http/Middleware/SessionCsrfProtectionMiddlewareTest::testValidTokenInHeaderBackwardsCompat, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testValidTokenInHeader, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testInvalidTokenInHeader, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testValidTokenInRequestDataBackwardsCompat, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testValidTokenInRequestData
func TestSessionCsrfHeaderAndDataValidation(t *testing.T) {
	okHandler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})
	m := cakehttp.NewSessionCsrfProtectionMiddleware(cakehttp.SessionCsrfConfig{})

	for _, method := range csrfUnsafeMethods {
		tok := m.CreateToken()
		salted := m.SaltToken(tok)

		// Unsalted header (backwards compat)
		r := httptest.NewRequest(method, "/", nil)
		r.Header.Set("X-CSRF-Token", tok)
		sr := cakehttp.NewServerRequest(r).WithParsedBody(map[string]any{"a": "b"})
		sr.Session().Write("csrfToken", tok)
		if _, err := m.Process(sr, okHandler); err != nil {
			t.Fatalf("%s unsalted header failed: %v", method, err)
		}

		// Salted header
		r = httptest.NewRequest(method, "/", nil)
		r.Header.Set("X-CSRF-Token", salted)
		sr = cakehttp.NewServerRequest(r).WithParsedBody(map[string]any{"a": "b"})
		sr.Session().Write("csrfToken", tok)
		if _, err := m.Process(sr, okHandler); err != nil {
			t.Fatalf("%s salted header failed: %v", method, err)
		}

		// Invalid header
		r = httptest.NewRequest(method, "/", nil)
		r.Header.Set("X-CSRF-Token", "nope")
		sr = cakehttp.NewServerRequest(r).WithParsedBody(map[string]any{"a": "b"})
		sr.Session().Write("csrfToken", "testing123")
		if _, err := m.Process(sr, okHandler); cakehttp.ErrorStatus(err) != http.StatusForbidden {
			t.Fatalf("%s invalid header: want 403, got %v", method, err)
		}
		if sr.Session().Read("csrfToken") != "testing123" {
			t.Fatal("session token should not change on invalid header")
		}

		// Unsalted request data
		sr = cakehttp.NewServerRequest(httptest.NewRequest(method, "/", nil)).WithParsedBody(map[string]any{"_csrfToken": tok})
		sr.Session().Write("csrfToken", tok)
		_, err := m.Process(sr, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			if req.Data("_csrfToken") != nil {
				t.Errorf("_csrfToken not removed")
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("%s unsalted data failed: %v", method, err)
		}

		// Salted request data
		sr = cakehttp.NewServerRequest(httptest.NewRequest(method, "/", nil)).WithParsedBody(map[string]any{"_csrfToken": salted})
		sr.Session().Write("csrfToken", tok)
		_, err = m.Process(sr, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			if req.Data("_csrfToken") != nil {
				t.Errorf("_csrfToken not removed")
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatalf("%s salted data failed: %v", method, err)
		}
	}
}

// Ports: Http/Middleware/SessionCsrfProtectionMiddlewareTest::testInvalidTokenRequestData, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testInvalidTokenRequestDataMissing, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testInvalidTokenMissingSession, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testConfigurationCookieCreate, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testConfigurationValidate, Http/Middleware/SessionCsrfProtectionMiddlewareTest::testSkippingTokenCheckUsingSkipCheckCallback
func TestSessionCsrfInvalidConfigAndSkip(t *testing.T) {
	okHandler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})
	m := cakehttp.NewSessionCsrfProtectionMiddleware(cakehttp.SessionCsrfConfig{})

	for _, method := range csrfUnsafeMethods {
		tok := m.CreateToken()
		sr := cakehttp.NewServerRequest(httptest.NewRequest(method, "/", nil)).WithParsedBody(map[string]any{"_csrfToken": "nope"})
		sr.Session().Write("csrfToken", tok)
		if _, err := m.Process(sr, okHandler); cakehttp.ErrorStatus(err) != http.StatusForbidden {
			t.Fatalf("%s invalid data: want 403, got %v", method, err)
		}

		// Missing session token: generates a new token in session and fails with 403
		srNoSess := cakehttp.NewServerRequest(httptest.NewRequest(method, "/", nil)).WithParsedBody(map[string]any{"_csrfToken": "could-be-valid"})
		if _, err := m.Process(srNoSess, okHandler); cakehttp.ErrorStatus(err) != http.StatusForbidden {
			t.Fatalf("%s missing session: want 403, got %v", method, err)
		}
		if srNoSess.Session().Read("csrfToken") == nil {
			t.Fatalf("%s expected token created in session on failure", method)
		}
	}

	// testInvalidTokenRequestDataMissing
	srMissing := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/", nil)).WithParsedBody(map[string]any{})
	srMissing.Session().Write("csrfToken", "testing123")
	if _, err := m.Process(srMissing, okHandler); cakehttp.ErrorStatus(err) != http.StatusForbidden {
		t.Fatalf("missing post field: want 403, got %v", err)
	}

	// testConfigurationCookieCreate
	mCustom := cakehttp.NewSessionCsrfProtectionMiddleware(cakehttp.SessionCsrfConfig{Key: "_custom_csrf"})
	srGet := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)).WithAttribute("webroot", "/dir/")
	var customAttrReq *cakehttp.ServerRequest
	if _, err := mCustom.Process(srGet, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		customAttrReq = req
		return cakehttp.NewResponse(), nil
	})); err != nil {
		t.Fatalf("custom key GET: %v", err)
	}
	if srGet.Session().Read("csrfToken") != nil {
		t.Fatal("default csrfToken key should be empty")
	}
	if _, hasDefaultAttr := customAttrReq.Attribute("csrfToken"); hasDefaultAttr {
		t.Fatal("default csrfToken request attribute should not be set when custom Key is configured")
	}
	customTok, _ := srGet.Session().Read("_custom_csrf").(string)
	if customTok == "" || !base64Re.MatchString(customTok) {
		t.Fatalf("custom _custom_csrf key token = %q", customTok)
	}
	customAttr, hasCustomAttr := customAttrReq.Attribute("_custom_csrf")
	customAttrStr, _ := customAttr.(string)
	if !hasCustomAttr || customAttrStr == "" || customAttrStr == customTok {
		t.Fatalf("custom _custom_csrf request attribute = %q (exists=%v)", customAttrStr, hasCustomAttr)
	}
	srPostWithCustomAttr := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/", nil)).
		WithSession(srGet.Session()).
		WithParsedBody(map[string]any{"_csrfToken": customAttrStr})
	if _, err := mCustom.Process(srPostWithCustomAttr, okHandler); err != nil {
		t.Fatalf("POST with custom key salted attribute failed: %v", err)
	}

	// testConfigurationValidate
	mCustomField := cakehttp.NewSessionCsrfProtectionMiddleware(cakehttp.SessionCsrfConfig{Key: "csrf", Field: "token"})
	tok := mCustomField.CreateToken()
	srPost := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/", nil)).WithParsedBody(map[string]any{
		"_csrfToken": "no match",
		"token":      tok,
	})
	srPost.Session().Write("csrf", tok)
	if _, err := mCustomField.Process(srPost, okHandler); err != nil {
		t.Fatalf("custom field validate: %v", err)
	}

	// testSkippingTokenCheckUsingSkipCheckCallback
	mSkip := cakehttp.NewSessionCsrfProtectionMiddleware(cakehttp.SessionCsrfConfig{})
	mSkip.SkipCheckCallback(func(req *cakehttp.ServerRequest) bool {
		return req.Method() == http.MethodPost
	})
	srSkip := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "/", nil)).WithParsedBody(map[string]any{"_csrfToken": "foo"})
	srSkip.Session().Write("csrfToken", "other")
	_, err := mSkip.Process(srSkip, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if len(req.ParsedBody()) != 0 {
			t.Errorf("expected _csrfToken removed on skip, got %#v", req.ParsedBody())
		}
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatalf("skip callback failed: %v", err)
	}
}
