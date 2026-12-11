package cookietest

import (
	"encoding/json"
	"errors"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
)

func mustCookie(t *testing.T, name string, value any, opts ...cakehttp.CookieOptions) *cakehttp.Cookie {
	t.Helper()
	c, err := cakehttp.NewCookie(name, value, opts...)
	if err != nil {
		t.Fatalf("NewCookie(%q): %v", name, err)
	}
	return c
}

// Ports: Http/Cookie/CookieTest::testGetValue, Http/Cookie/CookieTest::testWithValue, Http/Cookie/CookieTest::testWithDomain, Http/Cookie/CookieTest::testWithPath, Http/Cookie/CookieTest::testDefaultPath, Http/Cookie/CookieTest::testWithName
func TestCookieBasicAccessors(t *testing.T) {
	c := mustCookie(t, "cakephp", "cakephp-rocks")
	if c.Value() != "cakephp-rocks" {
		t.Fatalf("Value() = %v", c.Value())
	}
	if mustCookie(t, "cakephp", "").Value() != "" {
		t.Fatal("expected empty value")
	}
	if !strings.Contains(c.ToHeaderValue(), "path=/") {
		t.Fatalf("expected default path=/ in %q", c.ToHeaderValue())
	}

	v2 := c.WithValue("new")
	if v2 == c || c.Value() != "cakephp-rocks" || v2.Value() != "new" {
		t.Fatal("WithValue immutability failed")
	}

	d2 := c.WithDomain("example.com")
	if d2 == c || strings.Contains(c.ToHeaderValue(), "example.com") || !strings.Contains(d2.ToHeaderValue(), "domain=example.com") {
		t.Fatal("WithDomain failed")
	}

	p2 := c.WithPath("/api")
	if p2 == c || strings.Contains(c.ToHeaderValue(), "path=/api") || !strings.Contains(p2.ToHeaderValue(), "path=/api") {
		t.Fatal("WithPath failed")
	}

	n2, err := c.WithName("user")
	if err != nil || n2 == c || c.Name() == "user" || n2.Name() != "user" {
		t.Fatalf("WithName failed: %v", err)
	}
}

// Ports: Http/Cookie/CookieTest::testWithSameSite, Http/Cookie/CookieTest::testWithSameSiteException, Http/Cookie/CookieTest::testGetSameSite, Http/Cookie/CookieTest::testWithHttpOnly, Http/Cookie/CookieTest::testWithSecure, Http/Cookie/CookieTest::testGetId
func TestCookieFlagsAndSameSite(t *testing.T) {
	c := mustCookie(t, "cakephp", "cakephp-rocks")

	lax, err := c.WithSameSite(string(cakehttp.SameSiteLax))
	if err != nil || lax == c || strings.Contains(c.ToHeaderValue(), "samesite=Lax") || !strings.Contains(lax.ToHeaderValue(), "samesite=Lax") {
		t.Fatalf("WithSameSite(Lax) failed: %v", err)
	}
	strict, err := c.WithSameSite(string(cakehttp.SameSiteStrict))
	if err != nil || !strings.Contains(strict.ToHeaderValue(), "samesite=Strict") {
		t.Fatalf("WithSameSite(Strict) failed: %v", err)
	}
	if _, err := c.WithSameSite("invalid"); !errors.Is(err, cakehttp.ErrInvalidSameSite) {
		t.Fatalf("expected ErrInvalidSameSite, got %v", err)
	}

	rawNone := "NONE"
	cNone := mustCookie(t, "cakephp", "cakephp-rocks", cakehttp.CookieOptions{SameSiteRaw: &rawNone})
	if cNone.SameSite() != cakehttp.SameSiteNone {
		t.Fatalf("SameSite() = %q, want None", cNone.SameSite())
	}

	ho := c.WithHTTPOnly(true)
	if ho == c || c.IsHTTPOnly() || !ho.IsHTTPOnly() {
		t.Fatal("WithHTTPOnly failed")
	}
	sec := c.WithSecure(true)
	if sec == c || c.IsSecure() || !sec.IsSecure() {
		t.Fatal("WithSecure failed")
	}

	if c.ID() != "cakephp;;/" {
		t.Fatalf("ID() = %q", c.ID())
	}
	if mustCookie(t, "CAKEPHP", "cakephp-rocks").ID() != "CAKEPHP;;/" {
		t.Fatal("case-sensitive ID failed")
	}
	path, domain := "/path", "example.com"
	cFull := mustCookie(t, "test", "val", cakehttp.CookieOptions{Path: &path, Domain: &domain})
	if cFull.ID() != "test;example.com;/path" {
		t.Fatalf("ID() = %q", cFull.ID())
	}
}

// Ports: Http/Cookie/CookieTest::testWithNeverExpire, Http/Cookie/CookieTest::testWithExpired, Http/Cookie/CookieTest::testWithExpiredNotUtc, Http/Cookie/CookieTest::testWithExpiry, Http/Cookie/CookieTest::testWithExpiryChangesTimezone, Http/Cookie/CookieTest::testIsExpired
func TestCookieExpiry(t *testing.T) {
	c := mustCookie(t, "cakephp", "cakephp-rocks")

	never := c.WithNeverExpire()
	if never == c || !strings.Contains(never.ToHeaderValue(), "01-Jan-2038") {
		t.Fatalf("WithNeverExpire = %q", never.ToHeaderValue())
	}

	exp := c.WithExpired()
	if exp == c || strings.Contains(c.ToHeaderValue(), "expires") || !strings.Contains(exp.ToHeaderValue(), "01-Jan-1970") {
		t.Fatalf("WithExpired = %q", exp.ToHeaderValue())
	}
	if !strings.Contains(exp.ToHeaderValue(), "01-Jan-1970 00:00:01 GMT") {
		t.Fatalf("WithExpired GMT = %q", exp.ToHeaderValue())
	}

	d := time.Date(2022, 6, 15, 0, 0, 0, 0, time.UTC)
	withExp := c.WithExpiry(d)
	if withExp == c || strings.Contains(c.ToHeaderValue(), "expires") || !strings.Contains(withExp.ToHeaderValue(), "expires=Wed, 15-Jun-2022") {
		t.Fatalf("WithExpiry = %q", withExp.ToHeaderValue())
	}

	ny := time.FixedZone("America/New_York", -4*3600)
	dNY := time.Date(2022, 6, 15, 12, 0, 0, 0, ny)
	withNY := c.WithExpiry(dNY)
	if !strings.Contains(withNY.ToHeaderValue(), "expires=Wed, 15-Jun-2022") || !strings.Contains(withNY.ToHeaderValue(), "GMT") {
		t.Fatalf("WithExpiry timezone = %q", withNY.ToHeaderValue())
	}
	ts, ok := withNY.ExpiresTimestamp()
	if !ok || ts != dNY.Unix() {
		t.Fatalf("ExpiresTimestamp() = %d, %v; want %d", ts, ok, dNY.Unix())
	}

	now := time.Now().UTC()
	if mustCookie(t, "cakephp", "yay").IsExpired(now) {
		t.Fatal("cookie without expiry should not be expired")
	}
	cAtNow := mustCookie(t, "cakephp", "yay", cakehttp.CookieOptions{Expires: &now})
	if cAtNow.IsExpired(now) {
		t.Fatal("same time should not be expired")
	}
	if !cAtNow.IsExpired(now.Add(10 * time.Second)) {
		t.Fatal("future now should be expired")
	}
	if cAtNow.IsExpired(now.Add(-time.Minute)) {
		t.Fatal("past now should not be expired")
	}
}

// Ports: Http/Cookie/CookieTest::testWithAddedValue, Http/Cookie/CookieTest::testWithoutAddedValue, Http/Cookie/CookieTest::testCheckStringSourceData, Http/Cookie/CookieTest::testCheckArraySourceData, Http/Cookie/CookieTest::testReadExpandsOnDemand, Http/Cookie/CookieTest::testReadComplexData
func TestCookieComplexData(t *testing.T) {
	c := mustCookie(t, "cakephp", `{"type":"mvc", "icing": true}`)
	n := c.WithAddedValue("type", "mvc").WithAddedValue("user.name", "mark")
	if n == c || c.Read("user.name") != nil || n.Read("type") != "mvc" || n.Read("user.name") != "mark" {
		t.Fatalf("WithAddedValue failed: orig=%v new=%v", c.Read(""), n.Read(""))
	}

	c2 := mustCookie(t, "cakephp", `{"type":"mvc", "user": {"name":"mark"}}`)
	n2 := c2.WithoutAddedValue("type").WithoutAddedValue("user.name")
	if n2 == c2 || c2.Read("type") == nil || n2.Read("type") != nil || n2.Read("user.name") != nil {
		t.Fatalf("WithoutAddedValue failed")
	}

	cStr := mustCookie(t, "cakephp", `{"type":"mvc", "user": {"name":"mark"}}`)
	if !cStr.Check("type") || !cStr.Check("user.name") || cStr.Check("nope") || cStr.Check("user.nope") {
		t.Fatal("Check on string source failed")
	}

	data := map[string]any{"type": "mvc", "user": map[string]any{"name": "mark"}}
	cArr := mustCookie(t, "cakephp", data)
	if !cArr.Check("type") || !cArr.Check("user.name") || cArr.Check("nope") || cArr.Check("user.nope") {
		t.Fatal("Check on array source failed")
	}

	profileData := map[string]any{
		"username": "florian",
		"profile":  map[string]any{"profession": "developer"},
	}
	encoded, _ := json.Marshal(profileData)
	cLazy := mustCookie(t, "cakephp", string(encoded))
	if cLazy.IsExpanded() {
		t.Fatal("should not be expanded before read")
	}
	if cLazy.Read("profile.profession") != "developer" || !cLazy.IsExpanded() {
		t.Fatal("Read should expand on demand")
	}
	cLazy2 := cLazy.WithValue(string(encoded))
	if !cLazy2.Check("profile.profession") || !cLazy2.IsExpanded() {
		t.Fatal("Check should expand on demand")
	}
	cLazy3 := cLazy.WithValue(string(encoded)).WithAddedValue("face", "punch")
	if !cLazy3.IsExpanded() || cLazy3.Read("face") != "punch" {
		t.Fatal("WithAddedValue should expand on demand")
	}

	cComplex := mustCookie(t, "cakephp", profileData)
	if !reflect.DeepEqual(cComplex.Value(), profileData) {
		t.Fatalf("Value() = %#v", cComplex.Value())
	}
	if cComplex.Read("foo") != nil {
		t.Fatal("expected nil for missing key")
	}
	if !reflect.DeepEqual(cComplex.Read(""), profileData) {
		t.Fatalf("Read('') = %#v", cComplex.Read(""))
	}
	if cComplex.Read("profile.profession") != "developer" {
		t.Fatal("expected developer")
	}
}

// Ports: Http/Cookie/CookieTest::testReadLegacyComplexData, Http/Cookie/CookieTest::testToHeaderValueCollapsesComplexData, Http/Cookie/CookieTest::testCreateFromHeaderStringInvalidSamesite, Http/Cookie/CookieTest::testCreateFromHeaderStringEmptyValue, Http/Cookie/CookieTest::testDefaults, Http/Cookie/CookieTest::testInvalidSameSiteForDefaults
func TestCookieLegacyHeaderAndDefaults(t *testing.T) {
	legacy := mustCookie(t, "cakephp", "key|value,key2|value2")
	if legacy.Read("key") != "value" || legacy.Read("nope") != nil {
		t.Fatalf("legacy read failed: %#v", legacy.Read(""))
	}

	data := map[string]any{
		"username": "florian",
		"profile":  map[string]any{"profession": "developer"},
	}
	cComplex := mustCookie(t, "cakephp", data)
	if cComplex.Read("profile.profession") != "developer" {
		t.Fatal("expected developer")
	}
	rawJSON, _ := json.Marshal(data)
	if !strings.Contains(cComplex.ToHeaderValue(), url.QueryEscape(string(rawJSON))) {
		t.Fatalf("ToHeaderValue() = %q", cComplex.ToHeaderValue())
	}

	hInvalidSS := "cakephp=cakephp-rocks; expires=Wed, 01-Dec-2027 12:00:00 GMT; path=/; domain=cakephp.org; samesite=invalid; secure; httponly"
	parsed, err := cakehttp.CreateCookieFromHeaderString(hInvalidSS, cakehttp.CookieOptions{})
	if err != nil || parsed.SameSite() != cakehttp.SameSiteEmpty {
		t.Fatalf("invalid SameSite should be ignored, got %q err=%v", parsed.SameSite(), err)
	}

	hEmpty := "cakephp; expires=Wed, 01-Dec-2027 12:00:00 GMT; path=/; domain=cakephp.org;"
	parsedEmpty, err := cakehttp.CreateCookieFromHeaderString(hEmpty, cakehttp.CookieOptions{})
	if err != nil || parsedEmpty.Value() != "" {
		t.Fatalf("empty value failed: %#v err=%v", parsedEmpty.Value(), err)
	}

	t.Cleanup(cakehttp.ResetCookieDefaults)
	p := "/cakephp"
	now := time.Now().UTC()
	if err := cakehttp.SetCookieDefaults(cakehttp.CookieOptions{Path: &p, Expires: &now}); err != nil {
		t.Fatalf("SetCookieDefaults: %v", err)
	}
	cDef := mustCookie(t, "cakephp", "cakephp-rocks")
	if cDef.Path() != "/cakephp" || cDef.Expiry() == nil {
		t.Fatalf("defaults not applied: path=%q exp=%v", cDef.Path(), cDef.Expiry())
	}

	root := "/"
	if err := cakehttp.SetCookieDefaults(cakehttp.CookieOptions{Path: &root, HasExpires: true, Expires: nil}); err != nil {
		t.Fatalf("SetCookieDefaults reset: %v", err)
	}
	cDef2 := mustCookie(t, "cakephp", "cakephp-rocks")
	if cDef2.Path() != "/" || cDef2.Expiry() != nil {
		t.Fatalf("defaults reset failed: path=%q exp=%v", cDef2.Path(), cDef2.Expiry())
	}

	badSS := "ompalompa"
	if err := cakehttp.SetCookieDefaults(cakehttp.CookieOptions{SameSiteRaw: &badSS}); !errors.Is(err, cakehttp.ErrInvalidSameSite) {
		t.Fatalf("expected ErrInvalidSameSite, got %v", err)
	}
}
