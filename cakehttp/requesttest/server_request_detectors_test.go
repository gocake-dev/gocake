package requesttest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

func mustReq(t *testing.T, cfg cakehttp.ServerRequestConfig) *cakehttp.ServerRequest {
	t.Helper()
	r, err := cakehttp.NewServerRequestFromConfig(cfg)
	if err != nil {
		t.Fatalf("NewServerRequestFromConfig: %v", err)
	}
	return r
}

// Ports: Http/ServerRequestTest::testCustomArgsDetector, Http/ServerRequestTest::testHeaderDetector, Http/ServerRequestTest::testExtensionDetector, Http/ServerRequestTest::testAcceptHeaderDetector, Http/ServerRequestTest::testAddDetector
func TestServerRequestDetectors(t *testing.T) {
	t.Cleanup(cakehttp.ResetDetectors)

	// testCustomArgsDetector
	cakehttp.AddDetector("controller", func(r *cakehttp.ServerRequest, args ...any) bool {
		return len(args) > 0 && r.Param("controller") == args[0]
	})
	req := mustReq(t, cakehttp.ServerRequestConfig{}).WithParam("controller", "cake")
	if ok, err := req.Is("controller", "cake"); err != nil || !ok {
		t.Fatalf("custom args true failed: %v %v", ok, err)
	}
	if ok, err := req.Is("controller", "other"); err != nil || ok {
		t.Fatalf("custom args false failed: %v %v", ok, err)
	}

	// testHeaderDetector
	cakehttp.AddDetector("host", cakehttp.DetectorConfig{Header: map[string]any{"host": "cakephp.org"}})
	reqH := mustReq(t, cakehttp.ServerRequestConfig{}).WithEnv("HTTP_HOST", "cakephp.org")
	if ok, _ := reqH.Is("host"); !ok {
		t.Fatal("header detector match failed")
	}
	if ok, _ := reqH.WithEnv("HTTP_HOST", "php.net").Is("host"); ok {
		t.Fatal("header detector mismatch failed")
	}

	// testExtensionDetector
	if ok, _ := mustReq(t, cakehttp.ServerRequestConfig{}).WithParam("_ext", "json").Is("json"); !ok {
		t.Fatal("ext json failed")
	}
	if ok, _ := mustReq(t, cakehttp.ServerRequestConfig{}).WithParam("_ext", "xml").Is("json"); ok {
		t.Fatal("ext xml should not match json")
	}

	// testAcceptHeaderDetector
	if ok, _ := mustReq(t, cakehttp.ServerRequestConfig{}).WithEnv("HTTP_ACCEPT", "application/json, text/plain, */*").Is("json"); !ok {
		t.Fatal("accept json failed")
	}
	if ok, _ := mustReq(t, cakehttp.ServerRequestConfig{}).WithEnv("HTTP_ACCEPT", "text/plain, */*").Is("json"); ok {
		t.Fatal("accept text/plain should not match json")
	}
	browserAccept := mustReq(t, cakehttp.ServerRequestConfig{}).WithEnv("HTTP_ACCEPT", "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,*/*;q=0.8")
	if ok, _ := browserAccept.Is("xml"); ok {
		t.Fatal("browser Accept header should exclude xml")
	}

	// testAddDetector (closure, env value, case-insensitive, pattern, options, param)
	cakehttp.AddDetector("compareCamelCase", cakehttp.DetectorConfig{Env: "TEST_VAR", Value: "foo"})
	rEnv := mustReq(t, cakehttp.ServerRequestConfig{}).WithEnv("TEST_VAR", "foo")
	if ok, _ := rEnv.Is("COMPARECAMELCASE"); !ok {
		t.Fatal("case-insensitive detector failed")
	}
	cakehttp.AddDetector("banana", cakehttp.DetectorConfig{Env: "TEST_VAR", Pattern: "/^ban.*$/"})
	if ok, _ := rEnv.WithEnv("TEST_VAR", "banana").Is("banana"); !ok {
		t.Fatal("pattern detector failed")
	}
	cakehttp.AddDetector("mobile", cakehttp.DetectorConfig{Env: "HTTP_USER_AGENT", Options: []string{"Imagination"}})
	if ok, _ := rEnv.WithEnv("HTTP_USER_AGENT", "Imagination land").Is("mobile"); !ok {
		t.Fatal("options detector failed")
	}
	cakehttp.AddDetector("extension", cakehttp.DetectorConfig{Param: "_ext", Options: []string{"pdf", "png", "txt"}})
	if ok, _ := rEnv.WithParam("_ext", "pdf").Is("extension"); !ok {
		t.Fatal("param options detector failed")
	}
	if ok, _ := rEnv.WithParam("_ext", "exe").Is("extension"); ok {
		t.Fatal("param options negative failed")
	}
}

// Ports: Http/ServerRequestTest::testIsHttpMethods, Http/ServerRequestTest::testExceptionForInvalidType, Http/ServerRequestTest::testIsJsonAndXml, Http/ServerRequestTest::testIsMultiple, Http/ServerRequestTest::testIsAll, Http/ServerRequestTest::testIsAjax
func TestServerRequestBuiltInDetectors(t *testing.T) {
	req := mustReq(t, cakehttp.ServerRequestConfig{})
	if ok, _ := req.WithEnv("REQUEST_METHOD", "GET").Is("get"); !ok {
		t.Fatal("is get")
	}
	if ok, _ := req.WithEnv("REQUEST_METHOD", "POST").Is("POST"); !ok {
		t.Fatal("is POST")
	}
	if ok, _ := req.WithEnv("REQUEST_METHOD", "PUT").Is("put"); !ok {
		t.Fatal("is put")
	}
	if ok, _ := req.WithEnv("REQUEST_METHOD", "delete").Is("delete"); ok {
		t.Fatal("lowercase REQUEST_METHOD should not match uppercase env detector")
	}

	if _, err := req.Is("nonexistent"); !errors.Is(err, cakehttp.ErrUnknownDetector) {
		t.Fatalf("expected ErrUnknownDetector, got %v", err)
	}

	if ok, _ := req.WithEnv("HTTP_ACCEPT", "application/json, text/plain, */*").Is("json"); !ok {
		t.Fatal("is json")
	}
	if ok, _ := req.WithEnv("HTTP_ACCEPT", "application/xml, text/plain, */*").Is("xml"); !ok {
		t.Fatal("is xml")
	}
	if ok, _ := req.WithEnv("HTTP_ACCEPT", "text/xml, */*").Is("xml"); !ok {
		t.Fatal("is text/xml")
	}

	if ok, _ := req.WithEnv("REQUEST_METHOD", "POST").IsAny("get", "post"); !ok {
		t.Fatal("IsAny failed")
	}
	if ok, _ := req.WithEnv("REQUEST_METHOD", "PUT").IsAny("get", "post"); ok {
		t.Fatal("IsAny negative failed")
	}

	rAjax := req.WithEnv("HTTP_X_REQUESTED_WITH", "XMLHttpRequest").WithEnv("REQUEST_METHOD", "GET")
	if ok, _ := rAjax.IsAll("ajax", "get"); !ok {
		t.Fatal("IsAll failed")
	}
	if ok, _ := rAjax.IsAll("ajax", "post"); ok {
		t.Fatal("IsAll negative failed")
	}
	if ok, _ := req.WithEnv("HTTP_X_REQUESTED_WITH", "XMLHTTPREQUEST").Is("ajax"); ok {
		t.Fatal("ajax should be case sensitive")
	}
}

// Ports: Http/ServerRequestTest::testIsSsl, Http/ServerRequestTest::testDomain, Http/ServerRequestTest::testDomainWithPortOrIpAddress, Http/ServerRequestTest::testSubdomain, Http/ServerRequestTest::testSubdomainWithPortOrIpAddress
func TestServerRequestSSLAndDomains(t *testing.T) {
	req := mustReq(t, cakehttp.ServerRequestConfig{})
	if ok, _ := req.WithEnv("HTTPS", "on").Is("https"); !ok {
		t.Fatal("HTTPS=on")
	}
	if ok, _ := req.WithEnv("HTTPS", "1").Is("https"); !ok {
		t.Fatal("HTTPS=1")
	}
	for _, v := range []string{"I am not empty", "off", ""} {
		if ok, _ := req.WithEnv("HTTPS", v).Is("https"); ok {
			t.Fatalf("HTTPS=%q should be false", v)
		}
	}

	// testDomain & testDomainWithPortOrIpAddress
	if got := req.WithEnv("HTTP_HOST", "something.example.com").Domain(); got != "example.com" {
		t.Fatalf("Domain = %q", got)
	}
	if got := req.WithEnv("HTTP_HOST", "something.example.co.uk").Domain(2); got != "example.co.uk" {
		t.Fatalf("Domain(2) = %q", got)
	}
	if got := req.WithEnv("HTTP_HOST", "something.example.com:8765").Domain(); got != "example.com" {
		t.Fatalf("Domain port = %q", got)
	}
	if got := req.WithEnv("HTTP_HOST", "127.0.0.1:8765").Domain(); got != "127.0.0.1" {
		t.Fatalf("Domain IPv4 = %q", got)
	}
	if got := req.WithEnv("HTTP_HOST", "[::1]:8765").Domain(); got != "[::1]" {
		t.Fatalf("Domain IPv6 = %q", got)
	}

	// testSubdomain & testSubdomainWithPortOrIpAddress
	if got := req.WithEnv("HTTP_HOST", "www.something.example.com").Subdomains(); !reflect.DeepEqual(got, []string{"www", "something"}) {
		t.Fatalf("Subdomains = %#v", got)
	}
	if got := req.WithEnv("HTTP_HOST", "www.something.example.co.uk").Subdomains(2); !reflect.DeepEqual(got, []string{"www", "something"}) {
		t.Fatalf("Subdomains(2) = %#v", got)
	}
	if got := req.WithEnv("HTTP_HOST", "example.co.uk").Subdomains(2); len(got) != 0 {
		t.Fatalf("Subdomains empty = %#v", got)
	}
	if got := req.WithEnv("HTTP_HOST", "www.something.example.com:8765").Subdomains(); !reflect.DeepEqual(got, []string{"www", "something"}) {
		t.Fatalf("Subdomains port = %#v", got)
	}
	if got := req.WithEnv("HTTP_HOST", "127.0.0.1:8765").Subdomains(); len(got) != 0 {
		t.Fatalf("Subdomains IPv4 = %#v", got)
	}
	if got := req.WithEnv("HTTP_HOST", "[2001:db8::1]:8765").Subdomains(); len(got) != 0 {
		t.Fatalf("Subdomains IPv6 = %#v", got)
	}
}

// Ports: Http/ServerRequestTest::testReferer, Http/ServerRequestTest::testRefererBasePath, Http/ServerRequestTest::testAccepts, Http/ServerRequestTest::testAcceptWithWhitespace, Http/ServerRequestTest::testAcceptWithQvalueSorting, Http/ServerRequestTest::testAcceptLanguage
func TestServerRequestRefererAndAccepts(t *testing.T) {
	prev := core.AppConfig().Read("App.fullBaseUrl")
	t.Cleanup(func() { _ = core.AppConfig().Write("App.fullBaseUrl", prev) })
	_ = core.AppConfig().Write("App.fullBaseUrl", "http://localhost")

	req := mustReq(t, cakehttp.ServerRequestConfig{Webroot: "/"})
	if got := req.WithEnv("HTTP_REFERER", "http://cakephp.org").Referer(false); got != "http://cakephp.org" {
		t.Fatalf("external referer = %q", got)
	}
	if got := req.WithEnv("HTTP_REFERER", "").Referer(true); got != "" {
		t.Fatalf("empty referer = %q", got)
	}
	if got := req.WithEnv("HTTP_REFERER", "http://localhost/some/path").Referer(); got != "/some/path" {
		t.Fatalf("local referer = %q", got)
	}
	if got := req.WithEnv("HTTP_REFERER", "http://localhost///cakephp.org/").Referer(); got != "/" {
		t.Fatalf("scheme-relative referer = %q", got)
	}
	if got := req.WithEnv("HTTP_REFERER", "http://localhost/0").Referer(); got != "/0" {
		t.Fatalf("/0 referer = %q", got)
	}

	reqBase := mustReq(t, cakehttp.ServerRequestConfig{URL: "/waves/users/login", Webroot: "/waves/", Base: "/waves"})
	if got := reqBase.WithEnv("HTTP_REFERER", "http://localhost/waves/waves/add").Referer(); got != "/waves/add" {
		t.Fatalf("RefererBasePath = %q", got)
	}

	// Accepts & sorting & whitespace
	rAcc := mustReq(t, cakehttp.ServerRequestConfig{}).WithEnv("HTTP_ACCEPT", "text/xml,application/xml,application/xhtml+xml,text/html;q=0.9,text/plain;q=0.8,image/png,*/*;q=0.5")
	if !rAcc.AcceptsType("text/html") || rAcc.AcceptsType("application/json") {
		t.Fatal("AcceptsType failed")
	}
	rWS := mustReq(t, cakehttp.ServerRequestConfig{}).WithEnv("HTTP_ACCEPT", "text/html, application/xhtml+xml, */*; q=0.8")
	if !reflect.DeepEqual(rWS.AcceptedTypes(), []string{"text/html", "application/xhtml+xml", "*/*"}) {
		t.Fatalf("AcceptWithWhitespace = %#v", rWS.AcceptedTypes())
	}
	rQ := mustReq(t, cakehttp.ServerRequestConfig{}).WithEnv("HTTP_ACCEPT", "text/html;q=0.5,application/json;q=0.9,text/plain;q=0.7")
	if !reflect.DeepEqual(rQ.AcceptedTypes(), []string{"application/json", "text/plain", "text/html"}) {
		t.Fatalf("AcceptWithQvalueSorting = %#v", rQ.AcceptedTypes())
	}

	// AcceptLanguage
	rLang := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)).WithHeader("Accept-Language", "es-es, en-us;q=0.8, en;q=0.5")
	if !rLang.AcceptLanguage("es-es") || !rLang.AcceptLanguage("en-us") || rLang.AcceptLanguage("fr") {
		t.Fatal("AcceptLanguage failed")
	}
	if !reflect.DeepEqual(rLang.AcceptedLanguages(), []string{"es-es", "en-us", "en"}) {
		t.Fatalf("AcceptedLanguages = %#v", rLang.AcceptedLanguages())
	}
}
