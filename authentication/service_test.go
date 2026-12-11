package authentication_test

import (
	"errors"
	"net/url"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
)

// newService returns a service that authenticates the session, then the
// login form, against mariano with the password "password".
func newService(config authentication.ServiceConfig) *authentication.Service {
	resolver := &recordingResolver{identity: map[string]any{"id": 1, "username": "mariano", "password": "h:password"}}
	id := authentication.NewPasswordIdentifier(authentication.PasswordIdentifierConfig{Resolver: resolver, PasswordHasher: checkingHasher{}})
	return authentication.NewService(config).
		AddAuthenticator(authentication.NewSessionAuthenticator(id, authentication.SessionAuthenticatorConfig{})).
		AddAuthenticator(authentication.NewFormAuthenticator(id, authentication.FormAuthenticatorConfig{}))
}

// Ports: Authentication/AuthenticationServiceTest::testAuthenticate, Authentication/AuthenticationServiceTest::testGetResult, Authentication/AuthenticationServiceTest::testGetIdentity, Authentication/AuthenticationServiceTest::testGetIdentityNull, Authentication/AuthenticationServiceTest::testNoAuthenticatorsLoadedException
// The service tries its authenticators in order and keeps the result and
// the provider that succeeded; a service with no authenticators is a
// configuration error.
func TestServiceAuthenticate(t *testing.T) {
	s := newService(authentication.ServiceConfig{})
	if s.Result() != nil || s.Identity() != nil {
		t.Error("result before authenticating")
	}
	req := request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"})
	r, err := s.Authenticate(req)
	if err != nil || !r.IsValid() || s.Result() != r {
		t.Fatalf("Authenticate = %v, %v", r, err)
	}
	if _, ok := s.AuthenticationProvider().(*authentication.FormAuthenticator); !ok {
		t.Errorf("provider = %T", s.AuthenticationProvider())
	}
	if _, ok := s.IdentificationProvider().(*authentication.PasswordIdentifier); !ok {
		t.Errorf("identifier = %T", s.IdentificationProvider())
	}
	if id := s.Identity(); id == nil || id.Get("username") != "mariano" || id.Identifier() != 1 {
		t.Errorf("identity = %v", id)
	}
	failed := newService(authentication.ServiceConfig{})
	r, _ = failed.Authenticate(request("POST", "/testpath", map[string]any{"username": "mariano", "password": "wrong"}))
	if r.IsValid() || failed.Identity() != nil || failed.AuthenticationProvider() != nil {
		t.Errorf("failed login: %s", r.Status())
	}
	if _, err := authentication.NewService(authentication.ServiceConfig{}).Authenticate(req); !errors.Is(err, authentication.ErrNoAuthenticators) {
		t.Errorf("no authenticators: %v", err)
	}
}

// customIdentity is an application's own Identity.
type customIdentity struct{ data any }

func (c customIdentity) Identifier() any   { return "custom" }
func (c customIdentity) Get(string) any    { return nil }
func (c customIdentity) OriginalData() any { return c.data }

// Ports: Authentication/AuthenticationServiceTest::testBuildIdentity, Authentication/AuthenticationServiceTest::testBuildIdentityWithInstance, Authentication/AuthenticationServiceTest::testCallableIdentityProvider, Authentication/AuthenticationServiceTest::testGetIdentityAttribute
// The identity wraps the user's data, by default or by the application's
// builder, and an identity is never wrapped twice.
func TestServiceBuildIdentity(t *testing.T) {
	s := newService(authentication.ServiceConfig{})
	id := s.BuildIdentity(map[string]any{"username": "robert"})
	if _, ok := id.(*authentication.DataIdentity); !ok || id.Get("username") != "robert" {
		t.Errorf("default identity = %#v", id)
	}
	if s.BuildIdentity(id) != id {
		t.Error("an identity was wrapped again")
	}
	custom := newService(authentication.ServiceConfig{IdentityBuilder: func(data any) authentication.Identity { return customIdentity{data} }, IdentityAttribute: "user"})
	if got := custom.BuildIdentity(map[string]any{}); got.Identifier() != "custom" {
		t.Errorf("builder identity = %#v", got)
	}
	if s.IdentityAttribute() != "identity" || custom.IdentityAttribute() != "user" {
		t.Errorf("attributes = %q %q", s.IdentityAttribute(), custom.IdentityAttribute())
	}
}

// Ports: Authentication/AuthenticationServiceTest::testPersistIdentity, Authentication/AuthenticationServiceTest::testPersistIdentityWithCustomIdentityAttribute, Authentication/AuthenticationServiceTest::testClearIdentity, Authentication/AuthenticationServiceTest::testClearIdentityWithCustomIdentityAttribute
// Logging in stores the identity in the session and on the request;
// logging out removes both.
func TestServicePersistAndClearIdentity(t *testing.T) {
	for _, attr := range []string{"", "customIdentity"} {
		s := newService(authentication.ServiceConfig{IdentityAttribute: attr})
		name := s.IdentityAttribute()
		req := request("GET", "/", nil)
		req, _, err := s.PersistIdentity(req, cakehttp.NewResponse(), map[string]any{"username": "florian"})
		if err != nil {
			t.Fatal(err)
		}
		v, _ := req.Attribute(name)
		if id, ok := v.(authentication.Identity); !ok || id.Get("username") != "florian" {
			t.Errorf("%s attribute = %v", name, v)
		}
		if req.Session().Read("Auth.username") != "florian" {
			t.Errorf("session = %v", req.Session().ReadAll())
		}
		req, _, err = s.ClearIdentity(req, cakehttp.NewResponse())
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := req.Attribute(name); ok || req.Session().Check("Auth") {
			t.Errorf("%s still set after ClearIdentity", name)
		}
	}
}

// getWithQuery returns a GET request for path with the query parameter
// redirect set to value.
func getWithQuery(path, value string) *cakehttp.ServerRequest {
	return request("GET", path+"?"+url.Values{"redirect": {value}}.Encode(), nil)
}

// Ports: Authentication/AuthenticationServiceTest::testGetUnauthenticatedRedirectUrl, Authentication/AuthenticationServiceTest::testGetUnauthenticatedRedirectUrlForPost, Authentication/AuthenticationServiceTest::testGetUnauthenticatedRedirectUrlNoValues
// A visitor of a protected page is sent to the login page with the page
// they wanted, for GET only, keeping the login URL's query and fragment.
func TestServiceUnauthenticatedRedirectURL(t *testing.T) {
	req := request("GET", "/secrets", nil)
	if got := authentication.NewService(authentication.ServiceConfig{}).UnauthenticatedRedirectURL(req); got != "" {
		t.Errorf("no target = %q", got)
	}
	for _, tc := range []struct{ target, param, want string }{
		{"/users/login", "", "/users/login"},
		{"/users/login", "redirect", "/users/login?redirect=%2Fsecrets"},
		{"/users/login?foo=bar", "redirect", "/users/login?foo=bar&redirect=%2Fsecrets"},
		{"/users/login?foo=bar#fragment", "redirect", "/users/login?foo=bar&redirect=%2Fsecrets#fragment"},
	} {
		s := authentication.NewService(authentication.ServiceConfig{UnauthenticatedRedirect: tc.target, QueryParam: tc.param})
		if got := s.UnauthenticatedRedirectURL(req); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.target, got, tc.want)
		}
	}
	s := authentication.NewService(authentication.ServiceConfig{UnauthenticatedRedirect: "/users/login", QueryParam: "redirect"})
	if got := s.UnauthenticatedRedirectURL(request("POST", "/secrets", nil)); got != "/users/login" {
		t.Errorf("POST = %q", got)
	}
	if got := s.UnauthenticatedRedirectURL(request("GET", "/secrets?a=1&b=2", nil)); got != "/users/login?redirect=%2Fsecrets%3Fa%3D1%26b%3D2" {
		t.Errorf("with query = %q", got)
	}
}

// Ports: Authentication/AuthenticationServiceTest::testGetLoginRedirectInvalid, Authentication/AuthenticationServiceTest::testGetLoginRedirectValidationDisabled
// The page to return to after login is attacker-controlled, so only local
// paths are accepted, with backslashes read as browsers read them. A "://"
// inside a local path stays part of the path (REV-1: dropping what came
// before it turned "/a:////evil.com" into the off-site "//evil.com").
func TestServiceLoginRedirect(t *testing.T) {
	s := authentication.NewService(authentication.ServiceConfig{UnauthenticatedRedirect: "/users/login", QueryParam: "redirect"})
	if got := s.LoginRedirect(request("GET", "/secrets", nil)); got != "" {
		t.Errorf("no parameter = %q", got)
	}
	for value, want := range map[string]string{
		"":                         "",
		"http://evil.ca/evil/path": "",
		"ok.com/path":              "/ok.com/path",
		"/path/with?query=string":  "/path/with?query=string",
		`/\evil.com`:               "",
		`\/\evil.com`:              "",
		`\evil.com/path`:           "/evil.com/path",
		`\\evil.com/path`:          "",
		"javascript:alert(1)":      "",
		"//evil.com":               "",
		"/login?redirect=/x":       "/login?redirect=/x",
		"/a:////evil.com":          "/a:////evil.com",
		`/a:\\\\evil.com`:          "/a:////evil.com",
		"/a://b/c":                 "/a://b/c",
	} {
		if got := s.LoginRedirect(getWithQuery("/login", value)); got != want {
			t.Errorf("%q: %q, want %q", value, got, want)
		}
	}
	if got := authentication.NewService(authentication.ServiceConfig{}).LoginRedirect(getWithQuery("/login", "/x")); got != "" {
		t.Errorf("without QueryParam = %q", got)
	}
}

// Ports: Authentication/AuthenticationServiceTest::testGetLoginRedirectValidationNestedRedirects, Authentication/AuthenticationServiceTest::testGetLoginRedirectValidationEncodingLevels, Authentication/AuthenticationServiceTest::testGetLoginRedirectValidationMaxLength, Authentication/AuthenticationServiceTest::testGetLoginRedirectValidationWithQueryParameters
// With validation on, redirect loops, double encoding and very long
// targets are refused.
func TestServiceLoginRedirectValidation(t *testing.T) {
	s := authentication.NewService(authentication.ServiceConfig{QueryParam: "redirect", RedirectValidation: authentication.RedirectValidation{Enabled: true}})
	for value, want := range map[string]string{
		"/articles/view/1":                                    "/articles/view/1",
		"/login?redirect=/articles/view/1":                    "",
		"/login?redirect=%2Flogin%3Fredirect%3D%252Farticles": "",
		"/articles%2Fview%2F1":                                "/articles%2Fview%2F1",
		"/articles%252Fview%252F1":                            "",
		"/articles/index?page=2&sort=title":                   "/articles/index?page=2&sort=title",
	} {
		if got := s.LoginRedirect(getWithQuery("/secrets", value)); got != want {
			t.Errorf("%q: %q, want %q", value, got, want)
		}
	}
	short := authentication.NewService(authentication.ServiceConfig{QueryParam: "redirect", RedirectValidation: authentication.RedirectValidation{Enabled: true, MaxLength: 100}})
	if got := short.LoginRedirect(getWithQuery("/secrets", "/articles/"+strings.Repeat("a", 150))); got != "" {
		t.Errorf("long target = %q", got)
	}
	if got := short.LoginRedirect(getWithQuery("/secrets", "/articles/view/1")); got != "/articles/view/1" {
		t.Errorf("short target = %q", got)
	}
}
