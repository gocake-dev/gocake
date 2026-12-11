package routing

import "testing"

func setFullBase(t *testing.T, base string) {
	t.Helper()
	saved := FullBaseURL()
	if err := SetFullBaseURL(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = SetFullBaseURL(saved) })
}

// Ports: Routing/RouterTest::testFullBaseURL, Routing/RouterTest::testBaseUrl
// Redirects and absolute links are built from the configured public base
// URL, so the Host header cannot send a visitor elsewhere.
func TestFullBaseURL(t *testing.T) {
	setFullBase(t, "http://example.com")
	if got := URL("/", true); got != "http://example.com/" {
		t.Errorf("URL(/, true) = %q", got)
	}
	setFullBase(t, "https://example.com/")
	if FullBaseURL() != "https://example.com" || URL("/users/login", true) != "https://example.com/users/login" {
		t.Errorf("FullBaseURL %q, URL %q", FullBaseURL(), URL("/users/login", true))
	}
	if got := URL("/users/login", false); got != "/users/login" {
		t.Errorf("URL(path, false) = %q", got)
	}
	for _, bad := range []string{"example.com", "ftp://example.com", "http://", "http://h/?q=1", "http://u:p@h"} {
		if err := SetFullBaseURL(bad); err == nil {
			t.Errorf("SetFullBaseURL(%q) should fail", bad)
		}
	}
	setFullBase(t, "")
	if got := URL("/a", true); got != "/a" {
		t.Errorf("without a base URL(/a, true) = %q", got)
	}
}

// Ports: Routing/RouterTest::testUrlProtocol, Routing/RouterTest::testUrlGenerationPlainString
// URLs with a scheme, protocol-relative URLs, fragments and queries are
// passed through untouched; anything else becomes a local path.
func TestURLPlainStrings(t *testing.T) {
	setFullBase(t, "http://localhost")
	for _, u := range []string{
		"http://example.com", "ed2k://example.com", "svn+ssh://example.com", "://example.com",
		"//example.com", "javascript:void(0)", "tel:012345-678", "sms:012345-678", "#here",
		"?param=0", "mailto:mark@example.com", "#first",
	} {
		if got := URL(u, true); got != u {
			t.Errorf("URL(%q) = %q", u, got)
		}
	}
	if got := URL("users//add", false); got != "/users/add" {
		t.Errorf("URL(users//add) = %q", got)
	}
}

// Normalize gives one spelling of a local URL, so that URLs from
// configuration can be compared and used as redirect targets; URLs with a
// scheme are left alone. (RouterTest::testUrlNormalization also covers
// array URLs and the request base, which wait for PKG-ROUTE.)
func TestNormalizeStrings(t *testing.T) {
	for in, want := range map[string]string{
		"/users/logout/":           "/users/logout",
		"//users//logout//":        "/users/logout",
		"users/logout":             "/users/logout",
		"/":                        "/",
		"":                         "/",
		"http://google.com/":       "http://google.com/",
		"http://google.com//":      "http://google.com//",
		"/users/login/scope://foo": "/users/login/scope:/foo",
		"/recipe/recipes/add":      "/recipe/recipes/add",
	} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}
