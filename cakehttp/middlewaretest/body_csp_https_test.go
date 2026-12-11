package middlewaretest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

func boolPtr(b bool) *bool { return &b }

// Ports: Http/Middleware/BodyParserMiddlewareTest::testConstructorXmlOption, Http/Middleware/BodyParserMiddlewareTest::testInvokeXml, Http/Middleware/BodyParserMiddlewareTest::testInvokeXmlCdata, Http/Middleware/BodyParserMiddlewareTest::testInvokeXmlInternalEntities
func TestBodyParserXML(t *testing.T) {
	bp := cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{XML: true})
	wantTypes := []string{"application/json", "application/xml", "text/json", "text/xml"}
	if !reflect.DeepEqual(bp.ParserTypes(), wantTypes) {
		t.Fatalf("ParserTypes() = %#v, want %#v", bp.ParserTypes(), wantTypes)
	}

	// testInvokeXml
	xmlBody := `<?xml version="1.0" encoding="utf-8"?><article><title>yay</title></article>`
	r := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(xmlBody))
	r.Header.Set("Content-Type", "application/xml")
	var got map[string]any
	_, err := bp.Process(cakehttp.NewServerRequest(r), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		got = req.ParsedBody()
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatalf("Process XML: %v", err)
	}
	want := map[string]any{"article": map[string]any{"title": "yay"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}

	// testInvokeXmlCdata
	cdataBody := `<?xml version="1.0" encoding="utf-8"?><article><id>1</id><title><![CDATA[first]]></title></article>`
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(cdataBody))
	r.Header.Set("Content-Type", "application/xml")
	_, err = bp.Process(cakehttp.NewServerRequest(r), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		got = req.ParsedBody()
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatalf("Process CDATA XML: %v", err)
	}
	wantCdata := map[string]any{"article": map[string]any{"id": "1", "title": "first"}}
	if !reflect.DeepEqual(got, wantCdata) {
		t.Fatalf("CDATA got %#v, want %#v", got, wantCdata)
	}

	// testInvokeXmlInternalEntities
	entityBomb := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE item [
  <!ENTITY item "item">
  <!ENTITY item1 "&item;&item;&item;&item;&item;&item;">
  <!ENTITY item2 "&item1;&item1;&item1;&item1;&item1;&item1;&item1;&item1;&item1;">
]>
<item><description>&item2;</description></item>`
	r = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(entityBomb))
	r.Header.Set("Content-Type", "application/xml")
	_, err = bp.Process(cakehttp.NewServerRequest(r), cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		got = req.ParsedBody()
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatalf("Process internal entity XML: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty parsed body for internal entities, got %#v", got)
	}
}

// Ports: Http/Middleware/CspMiddlewareTest::testProcessAddHeaders, Http/Middleware/CspMiddlewareTest::testProcessAddNonceAttributes, Http/Middleware/CspMiddlewareTest::testPassingACSPBuilderInstance
func TestCspMiddleware(t *testing.T) {
	okHandler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))

	// testProcessAddHeaders
	m := cakehttp.NewCspMiddlewareFromPolicy(map[string]cakehttp.CSPDirective{
		"script-src": {
			Allow: []string{"https://www.google-analytics.com"},
			Self:  true,
		},
	}, cakehttp.CspConfig{})
	resp, err := m.Process(req, okHandler)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	policy := resp.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "script-src 'self' https://www.google-analytics.com") || strings.Contains(policy, "nonce-") {
		t.Fatalf("unexpected policy: %q", policy)
	}

	// testProcessAddNonceAttributes
	mNonce := cakehttp.NewCspMiddlewareFromPolicy(map[string]cakehttp.CSPDirective{
		"script-src": {Self: true},
		"style-src":  {Self: true},
	}, cakehttp.CspConfig{ScriptNonce: true, StyleNonce: true})
	var scriptNonce, styleNonce string
	resp, err = mNonce.Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if v, ok := r.Attribute("cspScriptNonce"); ok {
			scriptNonce, _ = v.(string)
		}
		if v, ok := r.Attribute("cspStyleNonce"); ok {
			styleNonce, _ = v.(string)
		}
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatalf("Process nonce: %v", err)
	}
	if scriptNonce == "" || styleNonce == "" {
		t.Fatalf("expected non-empty nonces, got script=%q style=%q", scriptNonce, styleNonce)
	}
	policy = resp.Header().Get("Content-Security-Policy")
	if !strings.Contains(policy, "script-src 'self' 'nonce-"+scriptNonce+"'") ||
		!strings.Contains(policy, "style-src 'self' 'nonce-"+styleNonce+"'") {
		t.Fatalf("policy missing nonces: %q", policy)
	}

	// testPassingACSPBuilderInstance
	builder := cakehttp.NewCSPBuilder(map[string]cakehttp.CSPDirective{
		"script-src": {
			Allow: []string{"https://www.google-analytics.com"},
			Self:  true,
		},
	})
	mBuilder := cakehttp.NewCspMiddleware(builder, cakehttp.CspConfig{})
	resp, err = mBuilder.Process(req, okHandler)
	if err != nil {
		t.Fatalf("Process builder: %v", err)
	}
	if !strings.Contains(resp.Header().Get("Content-Security-Policy"), "script-src 'self' https://www.google-analytics.com") {
		t.Fatalf("builder policy = %q", resp.Header().Get("Content-Security-Policy"))
	}
}

// Ports: Http/Middleware/HttpsEnforcerMiddlewareTest::testForRequestWithHttps, Http/Middleware/HttpsEnforcerMiddlewareTest::testHstsResponse, Http/Middleware/HttpsEnforcerMiddlewareTest::testHstsResponseWithDirectives, Http/Middleware/HttpsEnforcerMiddlewareTest::testHstsResponseInvalidConfig, Http/Middleware/HttpsEnforcerMiddlewareTest::testNoCheckWithDebugOn
func TestHttpsEnforcerHTTPSAndHSTS(t *testing.T) {
	prev := core.AppConfig().Read("debug")
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", prev) })
	_ = core.AppConfig().Write("debug", false)

	handler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBody("success"), nil
	})
	httpsReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "https://localhost/foo", nil))

	resp, err := cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{}).Process(httpsReq, handler)
	if err != nil || string(resp.Body()) != "success" {
		t.Fatalf("HTTPS request failed: resp=%v err=%v", resp, err)
	}

	resp, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{
		HSTS: cakehttp.HSTSConfig{MaxAge: 63072000},
	}).Process(httpsReq, handler)
	if err != nil || resp.Header().Get("Strict-Transport-Security") != "max-age=63072000" {
		t.Fatalf("HSTS header = %q err=%v", resp.Header().Get("Strict-Transport-Security"), err)
	}

	resp, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{
		HSTS: cakehttp.HSTSConfig{MaxAge: 63072000, IncludeSubDomains: true, Preload: true},
	}).Process(httpsReq, handler)
	if err != nil || resp.Header().Get("Strict-Transport-Security") != "max-age=63072000; includeSubDomains; preload" {
		t.Fatalf("HSTS directives = %q err=%v", resp.Header().Get("Strict-Transport-Security"), err)
	}

	_, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{
		HSTS: true,
	}).Process(httpsReq, handler)
	if !errors.Is(err, cakehttp.ErrInvalidHSTSConfig) {
		t.Fatalf("expected ErrInvalidHSTSConfig, got %v", err)
	}

	// testNoCheckWithDebugOn
	_ = core.AppConfig().Write("debug", true)
	httpReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://localhost/foo", nil))
	resp, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{}).Process(httpReq, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBody("skipped"), nil
	}))
	if err != nil || string(resp.Body()) != "skipped" {
		t.Fatalf("debug bypass failed: resp=%v err=%v", resp, err)
	}
}

// Ports: Http/Middleware/HttpsEnforcerMiddlewareTest::testRedirect, Http/Middleware/HttpsEnforcerMiddlewareTest::testRedirectBasePath, Http/Middleware/HttpsEnforcerMiddlewareTest::testNoRedirectException, Http/Middleware/HttpsEnforcerMiddlewareTest::testExceptionForNonGetRequest, Http/Middleware/HttpsEnforcerMiddlewareTest::testTrustedProxies
func TestHttpsEnforcerRedirectsAndErrors(t *testing.T) {
	prev := core.AppConfig().Read("debug")
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", prev) })
	_ = core.AppConfig().Write("debug", false)

	okHandler := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	})
	httpReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://localhost/foo", nil))

	resp, err := cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{}).Process(httpReq, okHandler)
	if err != nil || resp.StatusCode() != http.StatusMovedPermanently || resp.Header().Get("Location") != "https://localhost/foo" {
		t.Fatalf("redirect default failed: status=%d loc=%q err=%v", resp.StatusCode(), resp.Header().Get("Location"), err)
	}

	resp, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{
		StatusCode: http.StatusFound,
		Headers:    http.Header{"X-Foo": {"bar"}},
	}).Process(httpReq, okHandler)
	if err != nil || resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "https://localhost/foo" || resp.Header().Get("X-Foo") != "bar" {
		t.Fatalf("redirect custom failed: status=%d hdr=%v err=%v", resp.StatusCode(), resp.Header(), err)
	}

	// testRedirectBasePath
	baseReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://localhost/articles", nil)).WithAttribute("base", "/base")
	resp, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{}).Process(baseReq, okHandler)
	if err != nil || resp.StatusCode() != http.StatusMovedPermanently || resp.Header().Get("Location") != "https://localhost/base/articles" {
		t.Fatalf("redirect basePath failed: loc=%q err=%v", resp.Header().Get("Location"), err)
	}

	// testNoRedirectException
	_, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{Redirect: boolPtr(false)}).Process(httpReq, okHandler)
	if cakehttp.ErrorStatus(err) != http.StatusBadRequest {
		t.Fatalf("expected 400 when redirect=false, got %v", err)
	}

	// testExceptionForNonGetRequest
	postReq := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodPost, "http://localhost/foo", nil))
	_, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{Redirect: boolPtr(true)}).Process(postReq, okHandler)
	if cakehttp.ErrorStatus(err) != http.StatusBadRequest {
		t.Fatalf("expected 400 for POST, got %v", err)
	}

	// testTrustedProxies
	rProxy := httptest.NewRequest(http.MethodGet, "http://localhost/posts/add", nil)
	rProxy.RemoteAddr = "8.8.8.8:12345"
	rProxy.Header.Set("X-Forwarded-Proto", "https")
	proxyReq := cakehttp.NewServerRequest(rProxy)

	resp, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{}).Process(proxyReq, okHandler)
	if err != nil || resp.Header().Get("Location") != "https://localhost/posts/add" {
		t.Fatalf("untrusted proxy should redirect: %v %v", resp, err)
	}
	resp, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{TrustedProxies: []string{"10.1.0.1"}}).Process(proxyReq, okHandler)
	if err != nil || resp.Header().Get("Location") != "https://localhost/posts/add" {
		t.Fatalf("mismatched trusted proxy should redirect: %v %v", resp, err)
	}
	resp, err = cakehttp.NewHttpsEnforcerMiddleware(cakehttp.HttpsEnforcerConfig{TrustedProxies: []string{"8.8.8.8"}}).Process(proxyReq, okHandler)
	if err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("matched trusted proxy should allow: status=%d err=%v", resp.StatusCode(), err)
	}
}
