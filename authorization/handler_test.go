package authorization_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/authorization"
	"github.com/gocake-dev/gocake/routing"
)

func matchAnyAuthError(err error) bool {
	var e *authorization.Error
	var m *authorization.MissingIdentityError
	return errors.As(err, &e) || errors.As(err, &m)
}

// Ports: Authorization/Middleware/UnauthorizedHandler/ExceptionHandlerTest::testHandle
// Ensures ExceptionHandler propagates the authorization error unchanged.
func TestExceptionHandler(t *testing.T) {
	want := &authorization.Error{Message: "denied"}
	resp, err := (authorization.ExceptionHandler{}).Handle(want, newTestRequest(http.MethodGet, "/"))
	if resp != nil {
		t.Fatalf("resp = %v, want nil", resp)
	}
	if !errors.Is(err, want) {
		t.Fatalf("err = %v, want %v", err, want)
	}
}

// Ports: Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirection, Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirectionWithQuery, Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirectionNoQuery, Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirectWithBasePath, Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleException
// Verifies RedirectHandler builds 302 redirect responses with encoded return queries, respects omitted query params and base paths, and rethrows unmatched errors.
func TestRedirectHandlerBasics(t *testing.T) {
	authErr := &authorization.Error{Message: "denied"}

	t.Run("default", func(t *testing.T) {
		h := authorization.RedirectHandler{
			RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
		}
		resp, err := h.Handle(authErr, newTestRequest(http.MethodGet, "/"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/login?redirect=%2F" {
			t.Fatalf("got (%d, %q), want (302, /login?redirect=%%2F)", resp.StatusCode(), resp.Header().Get("Location"))
		}
	})

	t.Run("withQuery", func(t *testing.T) {
		h := authorization.RedirectHandler{
			URL:             "/login?foo=bar",
			RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
		}
		resp, err := h.Handle(authErr, newTestRequest(http.MethodGet, "/path?key=value"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "/login?foo=bar&redirect=%2Fpath%3Fkey%3Dvalue"
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != want {
			t.Fatalf("got (%d, %q), want (302, %q)", resp.StatusCode(), resp.Header().Get("Location"), want)
		}
	})

	t.Run("noQuery", func(t *testing.T) {
		h := authorization.RedirectHandler{
			URL: "/users/login",
			RedirectOptions: authorization.RedirectOptions{
				Match:          matchAnyAuthError,
				OmitQueryParam: true,
			},
		}
		resp, err := h.Handle(authErr, newTestRequest(http.MethodGet, "/"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/users/login" {
			t.Fatalf("got (%d, %q), want (302, /users/login)", resp.StatusCode(), resp.Header().Get("Location"))
		}
	})

	t.Run("withBasePath", func(t *testing.T) {
		req := newTestRequest(http.MethodGet, "/path").WithAttribute(routing.BaseAttribute, "/basedir")
		h := authorization.RedirectHandler{
			URL:             "/basedir/login",
			RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
		}
		resp, err := h.Handle(authErr, req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "/basedir/login?redirect=%2Fpath"
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != want {
			t.Fatalf("got (%d, %q), want (302, %q)", resp.StatusCode(), resp.Header().Get("Location"), want)
		}
	})

	t.Run("unmatchedErrorRethrown", func(t *testing.T) {
		h := authorization.RedirectHandler{}
		resp, err := h.Handle(authErr, newTestRequest(http.MethodGet, "/"))
		if resp != nil || !errors.Is(err, authErr) {
			t.Fatalf("got (%v, %v), want (nil, authErr)", resp, err)
		}
	})
}

// Ports: Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirectionIgnoreNonIdempotentMethods
// Ensures RedirectHandler omits the return redirect query parameter for non-GET HTTP methods.
func TestRedirectHandlerNonGetMethods(t *testing.T) {
	methods := []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions, http.MethodHead}
	h := authorization.RedirectHandler{
		URL:             "/login?foo=bar",
		RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
	}
	authErr := &authorization.Error{Message: "denied"}
	for _, method := range methods {
		t.Run(method, func(t *testing.T) {
			resp, err := h.Handle(authErr, newTestRequest(method, "/path?key=value"))
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/login?foo=bar" {
				t.Fatalf("got (%d, %q), want (302, /login?foo=bar)", resp.StatusCode(), resp.Header().Get("Location"))
			}
		})
	}
}

// Ports: Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirectionWithExtensionsFalse, Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirectionWithExtension, Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirectionWithExtensionAllowlisted, Authorization/Middleware/UnauthorizedHandler/RedirectHandlerTest::testHandleRedirectionWithExtensionAllowedNoExtensionInRequest
// Ensures RedirectHandler honors extension allowlists and DisableRedirect so API/file endpoints are not erroneously redirected.
func TestRedirectHandlerExtensions(t *testing.T) {
	missingID := &authorization.MissingIdentityError{Attribute: "identity"}
	csvReq := newTestRequest(http.MethodGet, "/reports.csv").WithAttribute(routing.ParamsAttribute, &routing.Params{Ext: "csv"})
	plainReq := newTestRequest(http.MethodGet, "/reports").WithAttribute(routing.ParamsAttribute, &routing.Params{})

	t.Run("disabled", func(t *testing.T) {
		h := authorization.RedirectHandler{
			URL: "/users/login",
			RedirectOptions: authorization.RedirectOptions{
				Match:           matchAnyAuthError,
				DisableRedirect: true,
			},
		}
		resp, err := h.Handle(missingID, csvReq)
		if resp != nil || !errors.Is(err, missingID) {
			t.Fatalf("got (%v, %v), want (nil, missingID)", resp, err)
		}
	})

	t.Run("emptyAllowlistBlocksExtension", func(t *testing.T) {
		h := authorization.RedirectHandler{
			URL: "/users/login",
			RedirectOptions: authorization.RedirectOptions{
				AllowedExtensions: []string{},
			},
		}
		resp, err := h.Handle(missingID, csvReq)
		if resp != nil || !errors.Is(err, missingID) {
			t.Fatalf("got (%v, %v), want (nil, missingID)", resp, err)
		}
	})

	t.Run("allowlistedExtensionRedirects", func(t *testing.T) {
		h := authorization.RedirectHandler{
			URL: "/users/login",
			RedirectOptions: authorization.RedirectOptions{
				Match:             matchAnyAuthError,
				OmitQueryParam:    true,
				AllowedExtensions: []string{"csv"},
			},
		}
		resp, err := h.Handle(missingID, csvReq)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/users/login" {
			t.Fatalf("got (%d, %q), want (302, /users/login)", resp.StatusCode(), resp.Header().Get("Location"))
		}
	})

	t.Run("noExtensionPassesAllowlist", func(t *testing.T) {
		h := authorization.RedirectHandler{
			URL: "/users/login",
			RedirectOptions: authorization.RedirectOptions{
				Match:             matchAnyAuthError,
				OmitQueryParam:    true,
				AllowedExtensions: []string{"csv"},
			},
		}
		resp, err := h.Handle(&authorization.Error{Message: "denied"}, plainReq)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/users/login" {
			t.Fatalf("got (%d, %q), want (302, /users/login)", resp.StatusCode(), resp.Header().Get("Location"))
		}
	})
}

func newLoginRoutes(t *testing.T) *routing.RouteCollection {
	t.Helper()
	rc := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(rc, "/", nil)
	b.Connect("/login", map[string]string{"controller": "Users", "action": "login"}, routing.RouteOptions{Name: "login"})
	b.Connect("/{controller}/{action}", nil, routing.RouteOptions{})
	return rc
}

// Ports: Authorization/Middleware/UnauthorizedHandler/CakeRedirectHandlerTest::testHandleRedirectionDefault, Authorization/Middleware/UnauthorizedHandler/CakeRedirectHandlerTest::testHandleRedirectionNamed, Authorization/Middleware/UnauthorizedHandler/CakeRedirectHandlerTest::testHandleRedirectionWithQuery, Authorization/Middleware/UnauthorizedHandler/CakeRedirectHandlerTest::testHandleRedirectionNoQuery, Authorization/Middleware/UnauthorizedHandler/CakeRedirectHandlerTest::testHandleRedirectWithBasePath, Authorization/Middleware/UnauthorizedHandler/CakeRedirectHandlerTest::testHandleRedirectionIgnoreNonIdempotentMethods
// Verifies CakeRedirectHandler reverse-routes default, named, query-preserving, no-query, base-path, and non-GET redirects.
func TestCakeRedirectHandler(t *testing.T) {
	routes := newLoginRoutes(t)
	authErr := &authorization.Error{Message: "denied"}

	t.Run("default", func(t *testing.T) {
		h := authorization.CakeRedirectHandler{
			Routes:          routes,
			RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
		}
		resp, err := h.Handle(authErr, newTestRequest(http.MethodGet, "/admin/dashboard"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "/login?redirect=%2Fadmin%2Fdashboard"
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != want {
			t.Fatalf("got (%d, %q), want (302, %q)", resp.StatusCode(), resp.Header().Get("Location"), want)
		}
	})

	t.Run("named", func(t *testing.T) {
		h := authorization.CakeRedirectHandler{
			Routes:          routes,
			URL:             &routing.URLArray{Name: "login"},
			RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
		}
		resp, err := h.Handle(authErr, newTestRequest(http.MethodGet, "/admin/dashboard"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "/login?redirect=%2Fadmin%2Fdashboard"
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != want {
			t.Fatalf("got (%d, %q), want (302, %q)", resp.StatusCode(), resp.Header().Get("Location"), want)
		}
	})

	t.Run("withQuery", func(t *testing.T) {
		h := authorization.CakeRedirectHandler{
			Routes: routes,
			URL: &routing.URLArray{
				Name:  "login",
				Query: []routing.QueryParam{{Key: "foo", Value: "bar"}},
			},
			RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
		}
		resp, err := h.Handle(authErr, newTestRequest(http.MethodGet, "/"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "/login?foo=bar&redirect=%2F"
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != want {
			t.Fatalf("got (%d, %q), want (302, %q)", resp.StatusCode(), resp.Header().Get("Location"), want)
		}
	})

	t.Run("noQuery", func(t *testing.T) {
		h := authorization.CakeRedirectHandler{
			Routes: routes,
			RedirectOptions: authorization.RedirectOptions{
				Match:          matchAnyAuthError,
				OmitQueryParam: true,
			},
		}
		resp, err := h.Handle(authErr, newTestRequest(http.MethodGet, "/"))
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/login" {
			t.Fatalf("got (%d, %q), want (302, /login)", resp.StatusCode(), resp.Header().Get("Location"))
		}
	})

	t.Run("withBasePath", func(t *testing.T) {
		req := newTestRequest(http.MethodGet, "/admin/dashboard").WithAttribute(routing.BaseAttribute, "/basedir")
		h := authorization.CakeRedirectHandler{
			Routes:          routes,
			URL:             &routing.URLArray{Name: "login"},
			RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
		}
		resp, err := h.Handle(authErr, req)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		want := "/basedir/login?redirect=%2Fadmin%2Fdashboard"
		if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != want {
			t.Fatalf("got (%d, %q), want (302, %q)", resp.StatusCode(), resp.Header().Get("Location"), want)
		}
	})

	t.Run("nonGetMethods", func(t *testing.T) {
		h := authorization.CakeRedirectHandler{
			Routes:          routes,
			RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
		}
		for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodPatch, http.MethodOptions, http.MethodHead} {
			resp, err := h.Handle(authErr, newTestRequest(method, "/admin/dashboard"))
			if err != nil {
				t.Fatalf("%s unexpected error: %v", method, err)
			}
			if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/login" {
				t.Fatalf("%s got (%d, %q), want (302, /login)", method, resp.StatusCode(), resp.Header().Get("Location"))
			}
		}
	})
}

func TestCakeRedirectHandlerUsesRequestRoutesFallback(t *testing.T) {
	routes := newLoginRoutes(t)
	req := newTestRequest(http.MethodGet, "/admin/dashboard").WithAttribute(routing.RoutesAttribute, routes)
	h := authorization.CakeRedirectHandler{
		RedirectOptions: authorization.RedirectOptions{Match: matchAnyAuthError},
	}
	resp, err := h.Handle(&authorization.Error{Message: "denied"}, req)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Header().Get("Location") != "/login?redirect=%2Fadmin%2Fdashboard" {
		t.Fatalf("Location = %q", resp.Header().Get("Location"))
	}
}
