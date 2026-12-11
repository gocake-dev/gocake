package authentication_test

import (
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

func withFullBaseURL(t *testing.T, base string) {
	t.Helper()
	prev := routing.FullBaseURL()
	if err := routing.SetFullBaseURL(base); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = routing.SetFullBaseURL(prev) })
}

// Ports: Authentication/UrlChecker/DefaultUrlCheckerTest::testCheckBase
func TestDefaultURLCheckerWithBase(t *testing.T) {
	c := authentication.DefaultURLChecker{}
	r := httptest.NewRequest("GET", "http://localhost/users/login", nil)
	req := cakehttp.NewServerRequest(r).WithAttribute(routing.BaseAttribute, "/base")
	if !c.Check(req, []string{"http://localhost/base/users/login"}, authentication.URLCheckOptions{CheckFullURL: true}) {
		t.Error("expected full URL with base path to match")
	}
}

func routerCheckerRoutes(t *testing.T) *routing.RouteCollection {
	t.Helper()
	routes := routing.NewRouteCollection()
	b := routes.CreateRouteBuilder("/")
	b.Connect("/login", map[string]string{"controller": "Users", "action": "login"}, routing.RouteOptions{Name: "login"})
	b.Connect("/{controller}/{action}", nil, routing.RouteOptions{})
	b.Connect("/login", map[string]string{"controller": "Users", "action": "login"}, routing.RouteOptions{
		Host: "auth.localhost",
		Name: "secureLogin",
	})
	return routes
}

// Ports: Authentication/UrlChecker/CakeRouterUrlCheckerTest::testCheckSimple, Authentication/UrlChecker/CakeRouterUrlCheckerTest::testCheckFullUrls, Authentication/UrlChecker/CakeRouterUrlCheckerTest::testEmptyUrl, Authentication/UrlChecker/CakeRouterUrlCheckerTest::testNamedRoute, Authentication/UrlChecker/CakeRouterUrlCheckerTest::testInvalidNamedRoute, Authentication/UrlChecker/CakeRouterUrlCheckerTest::testMultipleUrls
func TestRouterURLChecker(t *testing.T) {
	withFullBaseURL(t, "http://localhost")
	routes := routerCheckerRoutes(t)
	checker := authentication.NewRouterURLChecker(routes)

	// Simple mismatch
	req := cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://localhost/users/invalid", nil))
	matched, err := checker.CheckRoutes(req, []routing.URLArray{{Controller: "Users", Action: "login"}}, authentication.URLCheckOptions{})
	if err != nil || matched {
		t.Errorf("simple mismatch = %v, %v", matched, err)
	}

	// Full URLs
	loginArr := []routing.URLArray{{Controller: "users", Action: "login"}}
	reqMatch := cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://localhost/users/login", nil))
	if ok, err := checker.CheckRoutes(reqMatch, loginArr, authentication.URLCheckOptions{CheckFullURL: true}); err != nil || !ok {
		t.Errorf("full URL match = %v, %v", ok, err)
	}
	if ok, err := checker.CheckRoutes(req, loginArr, authentication.URLCheckOptions{CheckFullURL: true}); err != nil || ok {
		t.Errorf("full URL mismatch = %v, %v", ok, err)
	}

	// Host-bound named route
	reqLocal := cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://localhost/login", nil))
	if ok, err := checker.CheckRoutes(reqLocal, []routing.URLArray{{Name: "secureLogin"}}, authentication.URLCheckOptions{CheckFullURL: true}); err != nil || ok {
		t.Errorf("secureLogin on localhost = %v, %v", ok, err)
	}
	reqAuthHost := cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://auth.localhost/login", nil))
	if ok, err := checker.CheckRoutes(reqAuthHost, []routing.URLArray{{Name: "secureLogin"}}, authentication.URLCheckOptions{CheckFullURL: true}); err != nil || !ok {
		t.Errorf("secureLogin on auth.localhost = %v, %v", ok, err)
	}

	// Empty login URLs
	if _, err := checker.CheckRoutes(reqMatch, nil, authentication.URLCheckOptions{}); !errors.Is(err, authentication.ErrEmptyLoginURLs) {
		t.Errorf("empty URLs err = %v, want ErrEmptyLoginURLs", err)
	}

	// Named route
	if ok, err := checker.CheckRoutes(reqLocal, []routing.URLArray{{Name: "login"}}, authentication.URLCheckOptions{}); err != nil || !ok {
		t.Errorf("named route = %v, %v", ok, err)
	}

	// Invalid named route
	var missing *routing.MissingRouteError
	if _, err := checker.CheckRoutes(reqLocal, []routing.URLArray{{Name: "login-does-not-exist"}}, authentication.URLCheckOptions{}); !errors.As(err, &missing) {
		t.Errorf("invalid named route err = %v, want *MissingRouteError", err)
	}

	// Multiple URLs
	multi := []routing.URLArray{
		{Controller: "users", Action: "login"},
		{Controller: "admins", Action: "login"},
	}
	if ok, err := checker.CheckRoutes(reqMatch, multi, authentication.URLCheckOptions{CheckFullURL: true}); err != nil || !ok {
		t.Errorf("multi users = %v, %v", ok, err)
	}
	reqAdmin := cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://localhost/admins/login", nil))
	if ok, err := checker.CheckRoutes(reqAdmin, multi, authentication.URLCheckOptions{CheckFullURL: true}); err != nil || !ok {
		t.Errorf("multi admins = %v, %v", ok, err)
	}
	if ok, err := checker.CheckRoutes(req, multi, authentication.URLCheckOptions{CheckFullURL: true}); err != nil || ok {
		t.Errorf("multi invalid = %v, %v", ok, err)
	}
}
