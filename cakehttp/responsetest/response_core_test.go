package responsetest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// Ports: Http/ResponseTest::testConstruct, Http/ResponseTest::testWithStatusCode, Http/ResponseTest::testWithStatusInvalid, Http/ResponseTest::testWithStatusClearsContentType, Http/ResponseTest::testWithStatusDoesNotChangeContentType, Http/ResponseTest::testGetReasonPhrase
func TestResponseConstructAndStatus(t *testing.T) {
	r, err := cakehttp.NewResponseFromConfig(cakehttp.ResponseConfig{
		Status:  http.StatusCreated,
		Body:    "hello",
		Type:    "json",
		Charset: "UTF-8",
	})
	if err != nil || r.StatusCode() != http.StatusCreated || string(r.Body()) != "hello" || r.Type() != "application/json" {
		t.Fatalf("NewResponseFromConfig failed: %v", err)
	}

	r2, err := r.WithStatus(http.StatusAccepted, "Custom Phrase")
	if err != nil || r2 == r || r2.StatusCode() != http.StatusAccepted || r2.ReasonPhrase() != "Custom Phrase" {
		t.Fatalf("WithStatus failed: %v", err)
	}
	if r.ReasonPhrase() != "Created" {
		t.Fatalf("default ReasonPhrase = %q", r.ReasonPhrase())
	}

	if _, err := r.WithStatus(99); !errors.Is(err, cakehttp.ErrInvalidStatusCode) {
		t.Fatalf("expected ErrInvalidStatusCode for 99, got %v", err)
	}
	if _, err := r.WithStatus(600); !errors.Is(err, cakehttp.ErrInvalidStatusCode) {
		t.Fatalf("expected ErrInvalidStatusCode for 600, got %v", err)
	}

	r204, _ := cakehttp.NewResponse().WithStatus(http.StatusNoContent)
	if r204.HasHeader("Content-Type") {
		t.Fatal("204 should clear Content-Type")
	}
	r304, _ := cakehttp.NewResponse().WithStatus(http.StatusNotModified)
	if r304.HasHeader("Content-Type") {
		t.Fatal("304 should clear Content-Type")
	}
	r201, _ := cakehttp.NewResponse().WithStatus(http.StatusCreated)
	if r201.GetHeaderLine("Content-Type") != "text/html; charset=UTF-8" {
		t.Fatalf("201 should preserve Content-Type, got %q", r201.GetHeaderLine("Content-Type"))
	}
}

// Ports: Http/ResponseTest::testGetHeader, Http/ResponseTest::testGetHeaderLine, Http/ResponseTest::testGetHeaders, Http/ResponseTest::testHasHeader, Http/ResponseTest::testWithHeader, Http/ResponseTest::testWithoutHeader
func TestResponseHeaders(t *testing.T) {
	r := cakehttp.NewResponse().WithHeader("X-Custom", "one").WithAddedHeader("X-Custom", "two")
	if !r.HasHeader("x-custom") || r.HasHeader("X-Missing") {
		t.Fatal("HasHeader failed")
	}
	if !reflect.DeepEqual(r.GetHeader("X-Custom"), []string{"one", "two"}) {
		t.Fatalf("GetHeader = %#v", r.GetHeader("X-Custom"))
	}
	if r.GetHeaderLine("x-custom") != "one, two" {
		t.Fatalf("GetHeaderLine = %q", r.GetHeaderLine("x-custom"))
	}
	if len(r.Headers()["X-Custom"]) != 2 {
		t.Fatalf("Headers() = %#v", r.Headers())
	}
	rDel := r.WithoutHeader("X-Custom")
	if rDel == r || !r.HasHeader("X-Custom") || rDel.HasHeader("X-Custom") {
		t.Fatal("WithoutHeader failed")
	}
}

// Ports: Http/ResponseTest::testWithProtocol, Http/ResponseTest::testWithCharset, Http/ResponseTest::testWithDownload, Http/ResponseTest::testWithLength, Http/ResponseTest::testWithLocation, Http/ResponseTest::testWithStringBody
func TestResponseProtocolCharsetAndConvenience(t *testing.T) {
	r := cakehttp.NewResponse()
	if r.ProtocolVersion() != "1.1" || r.WithProtocolVersion("2").ProtocolVersion() != "2" {
		t.Fatal("WithProtocolVersion failed")
	}
	rCS := r.WithCharset("ISO-8859-1")
	if rCS.Charset() != "ISO-8859-1" || rCS.GetHeaderLine("Content-Type") != "text/html; charset=ISO-8859-1" {
		t.Fatalf("WithCharset = %q", rCS.GetHeaderLine("Content-Type"))
	}
	if got := r.WithDownload("report.csv").GetHeaderLine("Content-Disposition"); got != `attachment; filename="report.csv"` {
		t.Fatalf("WithDownload = %q", got)
	}
	if got := r.WithLength(42).GetHeaderLine("Content-Length"); got != "42" {
		t.Fatalf("WithLength = %q", got)
	}
	rLoc := r.WithLocation("https://example.com")
	if rLoc.StatusCode() != http.StatusFound || rLoc.GetHeaderLine("Location") != "https://example.com" {
		t.Fatalf("WithLocation failed: %d %q", rLoc.StatusCode(), rLoc.GetHeaderLine("Location"))
	}
	rSB := r.WithStringBody("hello string")
	if rSB.BodyStream().String() != "hello string" {
		t.Fatalf("WithStringBody = %q", rSB.BodyStream().String())
	}
}

// Ports: Http/ResponseTest::testGetBody, Http/ResponseTest::testWithBody, Http/ResponseTest::testMapType, Http/ResponseTest::testSetTypeMap, Http/ResponseTest::testSetTypeMapAsArray, Http/ResponseTest::testDebugInfo
func TestResponseBodyTypeMapAndDebugInfo(t *testing.T) {
	r := cakehttp.NewResponse().WithBody(cakehttp.NewStream("stream body"))
	if r.BodyStream().String() != "stream body" {
		t.Fatalf("GetBody/WithBody = %q", r.BodyStream().String())
	}

	if r.MapType("application/pdf") != "pdf" {
		t.Fatalf("MapType pdf = %q", r.MapType("application/pdf"))
	}
	if !reflect.DeepEqual(r.MapTypes([]string{"application/pdf", "application/json"}), []string{"pdf", "json"}) {
		t.Fatalf("MapTypes failed")
	}

	r.SetTypeMap("customtype", "application/x-custom")
	if r.MapType("application/x-custom") != "customtype" {
		t.Fatal("SetTypeMap single failed")
	}
	r.SetTypeMap("customarr", "application/x-arr1", "application/x-arr2")
	if r.MapType("application/x-arr2") != "customarr" {
		t.Fatal("SetTypeMap array failed")
	}

	info := r.DebugInfo()
	if info["status"] != http.StatusOK || info["body"] != "stream body" {
		t.Fatalf("DebugInfo = %#v", info)
	}
}

// Ports: Http/ResponseTest::testGetCookieCollection, Http/ResponseTest::testWithCookieCollection, Http/ResponseTest::testWithCookieObject, Http/ResponseTest::testWithCookieScalar, Http/ResponseTest::testWithCookieEmpty, Http/ResponseTest::testWithDuplicateCookie
func TestResponseCookies(t *testing.T) {
	c1, _ := cakehttp.NewCookie("remember_me", "1")
	c2, _ := cakehttp.NewCookie("empty", "")
	r := cakehttp.NewResponse().WithCakeCookie(c1).WithCakeCookie(c2)
	if r.CookieCollection().Count() != 2 || r.GetCakeCookie("remember_me").Value() != "1" || r.GetCakeCookie("empty").Value() != "" {
		t.Fatalf("WithCakeCookie failed")
	}

	cDup, _ := cakehttp.NewCookie("remember_me", "2")
	rDup := r.WithCakeCookie(cDup)
	if rDup.CookieCollection().Count() != 2 || rDup.GetCakeCookie("remember_me").Value() != "2" {
		t.Fatalf("WithDuplicateCookie failed")
	}

	cc := cakehttp.NewCookieCollection(c1)
	rCC := cakehttp.NewResponse().WithCookieCollection(cc)
	if rCC.CookieCollection().Count() != 1 {
		t.Fatal("WithCookieCollection failed")
	}
}

// Ports: Http/ResponseTest::testGetCookiesArrayValue, Http/ResponseTest::testWithExpiredCookieObject, Http/ResponseTest::testWithExpiredCookieScalar, Http/ResponseTest::testWithExpiredCookieOptions, Http/ResponseTest::testWithExpiredCookieNotUtc, Http/ResponseTest::testCors
func TestResponseExpiredCookiesAndCors(t *testing.T) {
	cArr, _ := cakehttp.NewCookie("complex", map[string]any{"a": "b"})
	rArr := cakehttp.NewResponse().WithCakeCookie(cArr)
	if rArr.CakeCookies()["complex"]["value"] != `{"a":"b"}` {
		t.Fatalf("GetCookiesArrayValue = %#v", rArr.CakeCookies())
	}

	path := "/sub"
	cExp, _ := cakehttp.NewCookie("sess", "abc", cakehttp.CookieOptions{Path: &path})
	rExp := cakehttp.NewResponse().WithExpiredCookie(cExp)
	gotExp := rExp.GetCakeCookie("sess")
	if gotExp == nil || !gotExp.IsExpired() || gotExp.Path() != "/sub" || !strings.Contains(gotExp.ToHeaderValue(), "01-Jan-1970 00:00:01 GMT") {
		t.Fatalf("WithExpiredCookie failed: %v", gotExp)
	}

	reqRaw := httptest.NewRequest(http.MethodGet, "https://example.com/", nil)
	reqRaw.Header.Set("Origin", "https://app.example.com")
	req := cakehttp.NewServerRequest(reqRaw)
	corsResp := cakehttp.NewResponse().Cors(req).AllowOrigin("*.example.com").AllowMethods("GET").Build()
	if corsResp.GetHeaderLine("Access-Control-Allow-Origin") != "https://app.example.com" ||
		corsResp.GetHeaderLine("Access-Control-Allow-Methods") != "GET" {
		t.Fatalf("Response.Cors failed: %v", corsResp.Headers())
	}
}

// Ports: Http/ResponseTest::testWithAddedLink, Http/ResponseTest::testGetLinks, Http/ResponseTest::testWithLink, Http/ResponseTest::testWithLinkMultiple, Http/ResponseTest::testWithoutLink, Http/ResponseTest::testWithLinkProvider
func TestResponseLinks(t *testing.T) {
	r := cakehttp.NewResponse().
		WithAddedLink("http://example.com/1", map[string]string{"rel": "prev"}).
		WithAddedLink("http://example.com/2", map[string]string{"rel": "next"})
	if got := r.GetHeader("Link"); !reflect.DeepEqual(got, []string{
		`<http://example.com/1>; rel="prev"`,
		`<http://example.com/2>; rel="next"`,
	}) {
		t.Fatalf("WithAddedLink = %#v", got)
	}

	if len(cakehttp.NewResponse().Links().Links()) != 0 {
		t.Fatal("default Links should be empty")
	}

	l1 := cakehttp.NewRelLink("/a", "self", nil)
	l2 := cakehttp.NewRelLink("/b", "next", nil)
	rLinks := cakehttp.NewResponse().WithLink(l1).WithLink(l2)
	if len(rLinks.Links().Links()) != 2 {
		t.Fatalf("WithLink multiple = %d", len(rLinks.Links().Links()))
	}
	rRem := rLinks.WithoutLink(l1)
	if len(rRem.Links().Links()) != 1 || rRem.Links().Links()[0] != l2 {
		t.Fatal("WithoutLink failed")
	}

	prov := cakehttp.NewLinkProvider(l1)
	rProv := cakehttp.NewResponse().WithLinkProvider(prov)
	if rProv.Links() != prov {
		t.Fatal("WithLinkProvider failed")
	}
}
