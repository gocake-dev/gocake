package cookietest

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
)

func strPtr(s string) *string { return &s }
func boolPtr(b bool) *bool    { return &b }

// Ports: Http/Cookie/CookieCollectionTest::testConstructorWithEmptyArray, Http/Cookie/CookieCollectionTest::testConstructorWithCookieArray, Http/Cookie/CookieCollectionTest::testIteration, Http/Cookie/CookieCollectionTest::testAdd, Http/Cookie/CookieCollectionTest::testAddDuplicates
func TestCookieCollectionBasics(t *testing.T) {
	empty := cakehttp.NewCookieCollection()
	if empty.Count() != 0 {
		t.Fatalf("Count() = %d", empty.Count())
	}

	c1 := mustCookie(t, "one", "one")
	c2 := mustCookie(t, "two", "two")
	cc := cakehttp.NewCookieCollection(c1, c2)
	if cc.Count() != 2 {
		t.Fatalf("Count() = %d", cc.Count())
	}

	itCC := cakehttp.NewCookieCollection(
		mustCookie(t, "remember_me", "a"),
		mustCookie(t, "gtm", "b"),
		mustCookie(t, "three", "tree"),
	)
	var names []string
	for c := range itCC.Iter() {
		names = append(names, c.Name())
	}
	if !reflect.DeepEqual(names, []string{"remember_me", "gtm", "three"}) {
		t.Fatalf("Iter names = %#v", names)
	}

	rem := mustCookie(t, "remember_me", "a")
	added := empty.Add(rem)
	if added == empty || empty.Count() != 0 || empty.Has("remember_me") || added.Count() != 1 || !added.Has("remember_me") {
		t.Fatal("Add immutability failed")
	}
	got, err := added.Get("remember_me")
	if err != nil || got != rem {
		t.Fatalf("Get() = %v, %v", got, err)
	}

	dup1 := mustCookie(t, "remember_me", "yes")
	dup2 := mustCookie(t, "remember_me", "no", cakehttp.CookieOptions{Path: strPtr("/path2")})
	if dup1.ID() == dup2.ID() {
		t.Fatal("expected distinct IDs")
	}
	dups := empty.Add(dup1).Add(dup2)
	if dups.Count() != 2 {
		t.Fatalf("expected 2 cookies, got %d", dups.Count())
	}
	first, _ := dups.Get("remember_me")
	if first != dup1 {
		t.Fatal("Get should return first cookie")
	}
}

// Ports: Http/Cookie/CookieCollectionTest::testHas, Http/Cookie/CookieCollectionTest::testMagicIssetAndGet, Http/Cookie/CookieCollectionTest::testRemove, Http/Cookie/CookieCollectionTest::testGetByName
func TestCookieCollectionLookupAndRemove(t *testing.T) {
	c1 := mustCookie(t, "remember_me", "a")
	c2 := mustCookie(t, "gtm", "b")
	cc := cakehttp.NewCookieCollection(c1, c2)

	if cc.Has("nope") || !cc.Has("remember_me") || !cc.Has("REMEMBER_me") {
		t.Fatal("Has failed")
	}
	if cc.Lookup("nope") != nil || cc.Lookup("remember_me").Value() != "a" || cc.Lookup("GTM").Value() != "b" {
		t.Fatal("Lookup failed")
	}
	got, err := cc.Get("REMEMBER_me")
	if err != nil || got != c1 {
		t.Fatalf("Get case-insensitive failed: %v, %v", got, err)
	}

	removed := cc.Remove("remember_me")
	if removed == cc || !cc.Has("remember_me") || removed.Has("remember_me") {
		t.Fatal("Remove failed")
	}
	if _, err := removed.Get("remember_me"); !errors.Is(err, cakehttp.ErrCookieNotFound) {
		t.Fatalf("expected ErrCookieNotFound, got %v", err)
	}
}

// Ports: Http/Cookie/CookieCollectionTest::testAddFromResponse, Http/Cookie/CookieCollectionTest::testAddFromResponseValueUrldecodeData, Http/Cookie/CookieCollectionTest::testAddFromResponseIgnoreEmpty, Http/Cookie/CookieCollectionTest::testAddFromResponseIgnoreExpired, Http/Cookie/CookieCollectionTest::testAddFromResponseRemoveExpired
func TestCookieCollectionAddFromResponse(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://example.com/app", nil))
	resp := cakehttp.NewResponse()
	resp.Header().Add("Set-Cookie", "test=value")
	resp.Header().Add("Set-Cookie", "expiring=soon; Expires=Mon, 09-Jun-2031 10:18:14 GMT; Path=/; HttpOnly; Secure;")
	resp.Header().Add("Set-Cookie", "session=123abc; Domain=www.example.com")
	resp.Header().Add("Set-Cookie", "maxage=value; Max-Age=60; Expires=Mon, 09-Jun-2031 10:18:14 GMT;")

	cc := cakehttp.NewCookieCollection()
	next := cc.AddFromResponse(resp, req)
	if next == cc || !next.Has("test") || !next.Has("session") || !next.Has("expiring") || !next.Has("maxage") {
		t.Fatalf("AddFromResponse missing cookies: %d", next.Count())
	}
	if next.Lookup("test").Value() != "value" || next.Lookup("test").Path() != "/app" || next.Lookup("test").Expiry() != nil {
		t.Fatal("test cookie mismatch")
	}
	if next.Lookup("expiring").Path() != "/" || next.Lookup("expiring").Expiry().Format("2006-01-02 15:04:05") != "2031-06-09 10:18:14" {
		t.Fatalf("expiring cookie mismatch: %v", next.Lookup("expiring").Expiry())
	}
	if next.Lookup("session").Domain() != "www.example.com" || next.Lookup("session").Expiry() != nil {
		t.Fatal("session cookie mismatch")
	}
	if next.Lookup("maxage").Expiry() == nil || next.Lookup("maxage").Expiry().After(time.Now().UTC().Add(65*time.Second)) {
		t.Fatalf("maxage expiry mismatch: %v", next.Lookup("maxage").Expiry())
	}

	// URL decoded data
	respEnc := cakehttp.NewResponse()
	respEnc.Header().Add("Set-Cookie", "test=val%3Bue; Path=/example; Secure;")
	ccEnc := cakehttp.NewCookieCollection().AddFromResponse(respEnc, req)
	if ccEnc.Lookup("test").Value() != "val;ue" || ccEnc.Lookup("test").Path() != "/example" {
		t.Fatalf("urldecode failed: %v", ccEnc.Lookup("test").Value())
	}

	// Ignore empty
	respEmpty := cakehttp.NewResponse()
	respEmpty.Header().Add("Set-Cookie", "")
	if cakehttp.NewCookieCollection().AddFromResponse(respEmpty, req).Count() != 0 {
		t.Fatal("expected empty Set-Cookie ignored")
	}

	// Ignore expired
	respExp := cakehttp.NewResponse()
	respExp.Header().Add("Set-Cookie", "test=value")
	respExp.Header().Add("Set-Cookie", "expired=soon; Expires=Wed, 09-Jun-2012 10:18:14 GMT; Path=/;")
	if cakehttp.NewCookieCollection().AddFromResponse(respExp, req).Has("expired") {
		t.Fatal("expected expired cookie ignored")
	}

	// Remove existing when expired
	existing := cakehttp.NewCookieCollection(
		mustCookie(t, "expired", "not yet", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("example.com")}),
	)
	if existing.AddFromResponse(respExp, req).Has("expired") {
		t.Fatal("expected existing expired cookie removed")
	}
}

// Ports: Http/Cookie/CookieCollectionTest::testAddFromResponseInvalidExpires, Http/Cookie/CookieCollectionTest::testAddFromResponseUpdateExisting, Http/Cookie/CookieCollectionTest::testAddFromResponseDomainMatch
func TestCookieCollectionAddFromResponseEdgeCases(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://example.com/app", nil))
	resp := cakehttp.NewResponse()
	resp.Header().Add("Set-Cookie", "test=value")
	resp.Header().Add("Set-Cookie", "expired=no; Expires=1w; Path=/; HttpOnly; Secure;")
	cc := cakehttp.NewCookieCollection().AddFromResponse(resp, req)
	if !cc.Has("test") || !cc.Has("expired") || cc.Lookup("expired").Expiry() != nil {
		t.Fatal("invalid expires should leave nil expiry")
	}

	existing := cakehttp.NewCookieCollection(
		mustCookie(t, "key", "old value", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("example.com")}),
	)
	reqRoot := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://example.com/", nil))
	respUpd := cakehttp.NewResponse()
	respUpd.Header().Add("Set-Cookie", "key=new value")
	updated := existing.AddFromResponse(respUpd, reqRoot)
	if updated.Lookup("key").Value() != "new value" {
		t.Fatalf("update existing failed: %v", updated.Lookup("key").Value())
	}

	reqSub := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://foo.example.com/app", nil))
	respDom1 := cakehttp.NewResponse()
	respDom1.Header().Add("Set-Cookie", "match=yes; Domain=example.com")
	respDom1.Header().Add("Set-Cookie", "nope=nope; Domain=evil.com")
	d1 := cakehttp.NewCookieCollection().AddFromResponse(respDom1, reqSub)
	if !d1.Has("match") || d1.Has("nope") {
		t.Fatal("domain match 1 failed")
	}

	respDom2 := cakehttp.NewResponse()
	respDom2.Header().Add("Set-Cookie", "match=yes; Domain=foo.example.com")
	respDom2.Header().Add("Set-Cookie", "nope=nope; Domain=badexample.com")
	d2 := cakehttp.NewCookieCollection().AddFromResponse(respDom2, req)
	if !d2.Has("match") || d2.Has("nope") {
		t.Fatal("domain match 2 failed")
	}
}

// Ports: Http/Cookie/CookieCollectionTest::testAddToRequest, Http/Cookie/CookieCollectionTest::testAddToRequestSubdomain, Http/Cookie/CookieCollectionTest::testAddToRequestNoCookies, Http/Cookie/CookieCollectionTest::testCookieSizeWarning, Http/Cookie/CookieCollectionTest::testAddToRequestExtraCookies
func TestCookieCollectionAddToRequest(t *testing.T) {
	past := time.Now().UTC().Add(-2 * time.Second)
	cc := cakehttp.NewCookieCollection().
		Add(mustCookie(t, "default", "1", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("example.com")})).
		Add(mustCookie(t, "api", "A", cakehttp.CookieOptions{Path: strPtr("/api"), Domain: strPtr("example.com")})).
		Add(mustCookie(t, "blog", "b", cakehttp.CookieOptions{Path: strPtr("/blog"), Domain: strPtr("blog.example.com")})).
		Add(mustCookie(t, "expired", "ex", cakehttp.CookieOptions{Expires: &past, Path: strPtr("/"), Domain: strPtr("example.com")}))

	if h, _ := cc.BuildCookieHeader("http", "example.com", "/api"); h != "default=1; api=A" {
		t.Fatalf("/api = %q", h)
	}
	if h, _ := cc.BuildCookieHeader("http", "example.com", "/"); h != "default=1" {
		t.Fatalf("/ = %q", h)
	}
	if h, _ := cc.BuildCookieHeader("http", "example.com", ""); h != "default=1" {
		t.Fatalf("empty path = %q", h)
	}
	if h, _ := cc.BuildCookieHeader("http", "example.com", "/blog"); h != "default=1" {
		t.Fatalf("/blog = %q", h)
	}
	if h, _ := cc.BuildCookieHeader("http", "foo.blog.example.com", "/blog"); h != "default=1; blog=b" {
		t.Fatalf("foo.blog = %q", h)
	}

	// Subdomain isolation
	sub1 := cakehttp.NewCookieCollection(
		mustCookie(t, "bad", "1", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("example.com")}),
		mustCookie(t, "include", "A", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("notexample.com")}),
	)
	if h, _ := sub1.BuildCookieHeader("http", "notexample.com", "/api"); h != "include=A" {
		t.Fatalf("subdomain 1 = %q", h)
	}
	sub2 := cakehttp.NewCookieCollection(
		mustCookie(t, "bad", "1", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("notapi.example.com")}),
		mustCookie(t, "include", "A", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("api.example.com")}),
	)
	if h, _ := sub2.BuildCookieHeader("http", "api.example.com", "/api"); h != "include=A" {
		t.Fatalf("subdomain 2 = %q", h)
	}

	// No cookies
	if h, _ := cakehttp.NewCookieCollection().BuildCookieHeader("http", "example.com", "/api"); h != "" {
		t.Fatalf("expected empty header, got %q", h)
	}

	// Size warning
	big := cakehttp.NewCookieCollection(
		mustCookie(t, "default", strings.Repeat("x", 9000), cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("example.com")}),
	)
	_, warnings := big.BuildCookieHeader("http", "example.com", "/api")
	if len(warnings) != 1 || !strings.Contains(warnings[0], "The cookie `default` exceeds the recommended maximum cookie length of 4096 bytes.") {
		t.Fatalf("expected size warning, got %#v", warnings)
	}

	// Extra cookies
	ccExtra := cakehttp.NewCookieCollection(
		mustCookie(t, "api", "A", cakehttp.CookieOptions{Path: strPtr("/api"), Domain: strPtr("example.com")}),
		mustCookie(t, "blog", "b", cakehttp.CookieOptions{Path: strPtr("/blog"), Domain: strPtr("blog.example.com")}),
		mustCookie(t, "expired", "ex", cakehttp.CookieOptions{Expires: &past, Path: strPtr("/"), Domain: strPtr("example.com")}),
	)
	if h, _ := ccExtra.BuildCookieHeader("http", "example.com", "/api", cakehttp.CookiePair{Name: "b", Value: "B"}); h != "b=B; api=A" {
		t.Fatalf("extra 1 = %q", h)
	}
	if h, _ := ccExtra.BuildCookieHeader("http", "example.com", "/api", cakehttp.CookiePair{Name: "api", Value: "custom"}); h != "api=custom" {
		t.Fatalf("extra 2 = %q", h)
	}
}

// Ports: Http/Cookie/CookieCollectionTest::testAddToRequestLeadingDot, Http/Cookie/CookieCollectionTest::testAddToRequestSecureCrumb, Http/Cookie/CookieCollectionTest::testCreateFromHeader, Http/Cookie/CookieCollectionTest::testCreateFromServerRequest
func TestCookieCollectionLeadingDotSecureAndFactories(t *testing.T) {
	dot := cakehttp.NewCookieCollection(
		mustCookie(t, "public", "b", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr(".example.com")}),
	)
	if h, _ := dot.BuildCookieHeader("http", "example.com", "/blog"); h != "public=b" {
		t.Fatalf("leading dot = %q", h)
	}

	sec := cakehttp.NewCookieCollection(
		mustCookie(t, "secret", "A", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr("example.com"), Secure: boolPtr(true)}),
		mustCookie(t, "public", "b", cakehttp.CookieOptions{Path: strPtr("/"), Domain: strPtr(".example.com"), Secure: boolPtr(false)}),
	)
	if h, _ := sec.BuildCookieHeader("https", "example.com", "/api"); h != "secret=A; public=b" {
		t.Fatalf("https secure = %q", h)
	}
	if h, _ := sec.BuildCookieHeader("http", "example.com", "/api"); h != "public=b" {
		t.Fatalf("http secure = %q", h)
	}

	headers := []string{
		"http=name; HttpOnly; Secure;",
		"expires=expiring; Expires=Mon, 17-Apr-2023 10:22:22; Path=/api; HttpOnly; Secure;",
		"expired=expired; version=1; Expires=Wed, 15-Jun-2015 10:22:22;",
		"invalid=invalid-secure; Expires=Mon, 17-Apr-2023 10:22:22; Secure=true; SameSite=none",
		"7=numeric",
	}
	fromH := cakehttp.CreateCookieCollectionFromHeader(headers, cakehttp.CookieOptions{})
	if fromH.Count() != 4 || !fromH.Has("http") || !fromH.Has("expires") || fromH.Has("version") || !fromH.Has("expired") || fromH.Has("invalid") || !fromH.Has("7") {
		t.Fatalf("CreateCookieCollectionFromHeader failed: count=%d", fromH.Count())
	}

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)).WithCookies(map[string]string{
		"name":    "val",
		"cakephp": "rocks",
		"123":     "a integer key cookie",
	})
	fromReq := cakehttp.CreateCookieCollectionFromServerRequest(req)
	if fromReq.Count() != 3 || fromReq.Lookup("name").Value() != "val" || fromReq.Lookup("name").Path() != "/" || fromReq.Lookup("name").Domain() != "" || fromReq.Lookup("123").Value() != "a integer key cookie" {
		t.Fatalf("CreateCookieCollectionFromServerRequest failed: count=%d", fromReq.Count())
	}
}
