package authentication_test

import (
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
)

// fixed returns a provider that always hands out s, so the test can
// inspect it afterwards.
func fixed(s *authentication.Service) authentication.ServiceProvider {
	return func(*cakehttp.ServerRequest) *authentication.Service { return s }
}

// Ports: Authentication/Middleware/AuthenticationMiddlewareTest::testSuccessfulAuthentication, Authentication/Middleware/AuthenticationMiddlewareTest::testSuccessfulAuthenticationPersistIdentity, Authentication/Middleware/AuthenticationMiddlewareTest::testNonSuccessfulAuthentication, Authentication/Middleware/AuthenticationMiddlewareTest::testProviderAuthentication, Authentication/Middleware/AuthenticationMiddlewareTest::testSuccessfulAuthenticationWithCustomIdentityAttribute
// The application sees the service, the result and the identity on the
// request, and a login posted through the form is in the session only
// after the action ran.
func TestMiddlewareAuthenticates(t *testing.T) {
	for _, attr := range []string{"", "customIdentity"} {
		s := newService(authentication.ServiceConfig{IdentityAttribute: attr})
		req := request("POST", "/testpath", map[string]any{"username": "mariano", "password": "password"})
		var seen *cakehttp.ServerRequest
		_, err := authentication.NewMiddleware(fixed(s)).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			seen = r
			if r.Session().Read("Auth") != nil {
				t.Error("the identity was persisted before the handler ran")
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		if !s.Result().IsValid() {
			t.Fatalf("result = %s", s.Result().Status())
		}
		v, _ := seen.Attribute(s.IdentityAttribute())
		if id, ok := v.(authentication.Identity); !ok || id.Get("username") != "mariano" {
			t.Errorf("%s attribute = %v", s.IdentityAttribute(), v)
		}
		if v, _ := seen.Attribute(authentication.ServiceAttribute); v != s {
			t.Error("service attribute missing")
		}
		if v, _ := seen.Attribute(authentication.ResultAttribute); v != s.Result() {
			t.Error("result attribute missing")
		}
		if seen.Session().Read("Auth.username") != "mariano" {
			t.Errorf("session after the handler = %v", seen.Session().ReadAll())
		}
	}

	s := newService(authentication.ServiceConfig{})
	req := request("POST", "/testpath", map[string]any{"username": "mariano", "password": "wrong"})
	_, err := authentication.NewMiddleware(fixed(s)).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if v, ok := r.Attribute("identity"); !ok || v != nil {
			t.Errorf("identity of a failed login = %v, %v", v, ok)
		}
		return cakehttp.NewResponse(), nil
	}))
	if err != nil || s.Result().IsValid() || req.Session().Check("Auth") {
		t.Errorf("failed login: %v %s", err, s.Result().Status())
	}
}

// Ports: Authentication/Middleware/AuthenticationMiddlewareTest::testUnauthenticatedNoRedirect, Authentication/Middleware/AuthenticationMiddlewareTest::testUnauthenticatedRedirect, Authentication/Middleware/AuthenticationMiddlewareTest::testUnauthenticatedRedirectWithQueryStringData, Authentication/Middleware/AuthenticationMiddlewareTest::testUnauthenticatedRedirectWithExistingQuery, Authentication/Middleware/AuthenticationMiddlewareTest::testUnauthenticatedRedirectWithFragment
// A page that needs a login answers with a redirect to the login page when
// one is configured, and with 401 otherwise.
func TestMiddlewareUnauthenticated(t *testing.T) {
	deny := cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, fmt.Errorf("articles: %w", authentication.ErrUnauthenticated)
	})
	_, err := authentication.NewMiddleware(fixed(newService(authentication.ServiceConfig{}))).Process(request("GET", "/testpath", nil), deny)
	if !errors.Is(err, authentication.ErrUnauthenticated) || cakehttp.ErrorStatus(err) != http.StatusUnauthorized {
		t.Errorf("no redirect: %v", err)
	}
	for _, tc := range []struct{ target, param, path, want string }{
		{"/users/login", "", "/testpath", "/users/login"},
		{"/users/login", "redirect", "/testpath?a=b&c=d", "/users/login?redirect=%2Ftestpath%3Fa%3Db%26c%3Dd"},
		{"/users/login?hello=world", "redirect", "/testpath", "/users/login?hello=world&redirect=%2Ftestpath"},
		{"/users/login#gohere", "redirect", "/testpath", "/users/login?redirect=%2Ftestpath#gohere"},
	} {
		s := newService(authentication.ServiceConfig{UnauthenticatedRedirect: tc.target, QueryParam: tc.param})
		resp, err := authentication.NewMiddleware(fixed(s)).Process(request("GET", tc.path, nil), deny)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != tc.want || len(resp.Body()) != 0 {
			t.Errorf("%s: %d %q, want %q", tc.target, resp.StatusCode(), resp.Header().Get("Location"), tc.want)
		}
	}
}

// Ports: Authentication/Middleware/AuthenticationMiddlewareTest::testAuthenticationAndClearIdentityInteraction
// Logging out during the request wins over the session login that
// authenticated it: nothing is stored again afterwards.
func TestMiddlewareClearIdentity(t *testing.T) {
	s := newService(authentication.ServiceConfig{})
	req := request("GET", "/testpath", nil)
	req.Session().Write("Auth", map[string]any{"username": "mariano"})
	_, err := authentication.NewMiddleware(fixed(s)).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if v, _ := r.Attribute("identity"); v == nil {
			t.Error("no identity before logging out")
		}
		v, _ := r.Attribute(authentication.ServiceAttribute)
		_, resp, err := v.(*authentication.Service).ClearIdentity(r, cakehttp.NewResponse())
		return resp, err
	}))
	if err != nil {
		t.Fatal(err)
	}
	if s.AuthenticationProvider() != nil || req.Session().Check("Auth") {
		t.Errorf("after logout: provider %v, session %v", s.AuthenticationProvider(), req.Session().ReadAll())
	}
}

// Ports: Authentication/Controller/Component/AuthenticationComponentTest::testGetResult, Authentication/Controller/Component/AuthenticationComponentTest::testGetIdentity, Authentication/Controller/Component/AuthenticationComponentTest::testGetLoginRedirect
// A controller reads the login result and the identity through the
// component, and learns where to go after logging in.
func TestComponent(t *testing.T) {
	if _, err := authentication.NewComponent(controllerFor(request("GET", "/", nil)), authentication.ComponentConfig{}); !errors.Is(err, authentication.ErrMissingService) {
		t.Errorf("without the middleware: %v", err)
	}
	plain := request("GET", "/", nil).WithAttribute(authentication.ServiceAttribute, newService(authentication.ServiceConfig{QueryParam: "redirect"}))
	if c, err := authentication.NewComponent(controllerFor(plain), authentication.ComponentConfig{}); err != nil || c.LoginRedirect("/dashboard") != "/dashboard" {
		t.Errorf("fallback: %v", err)
	}
	s := newService(authentication.ServiceConfig{QueryParam: "redirect"})
	req := request("POST", "/users/login?redirect=ok%2Fpath%3Fvalue%3Dkey", map[string]any{"username": "mariano", "password": "password"})
	_, err := authentication.NewMiddleware(fixed(s)).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		c, err := authentication.NewComponent(controllerFor(r), authentication.ComponentConfig{})
		if err != nil {
			return nil, err
		}
		if c.Result() != s.Result() || !c.Result().IsValid() {
			t.Errorf("result = %v", c.Result())
		}
		if id := c.Identity(); id == nil || id.Get("username") != "mariano" {
			t.Errorf("identity = %v", id)
		}
		if got := c.LoginRedirect("/dashboard"); got != "/ok/path?value=key" {
			t.Errorf("login redirect = %q", got)
		}
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
}
