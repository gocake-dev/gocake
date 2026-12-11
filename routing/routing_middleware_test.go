package routing_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

func routes() *routing.RouteCollection {
	c := routing.NewRouteCollection()
	routing.NewRouteBuilder(c, "/", nil).Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
	return c
}

func process(t *testing.T, req *cakehttp.ServerRequest, check func(*cakehttp.ServerRequest)) error {
	t.Helper()
	called := false
	_, err := routing.NewRoutingMiddleware(routes()).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		called = true
		check(r)
		return cakehttp.NewResponse(), nil
	}))
	if err == nil && !called {
		t.Error("the handler was not called")
	}
	return err
}

func get(path string) *cakehttp.ServerRequest {
	return cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, path, nil))
}

// Ports: Routing/Middleware/RoutingMiddlewareTest::testRouterSetParams, Routing/Middleware/RoutingMiddlewareTest::testRouterSetRoute
//
// The middleware is what puts the routing parameters on the request for
// the controller factory.
func TestRoutingMiddlewareSetsParams(t *testing.T) {
	err := process(t, get("/articles"), func(r *cakehttp.ServerRequest) {
		p, ok := routing.RequestParams(r)
		if !ok || p.Controller != "Articles" || p.Action != "index" || p.Plugin != "" || len(p.Pass) != 0 || p.MatchedRoute != "/articles" {
			t.Errorf("params = %+v", p)
		}
		route, _ := r.Attribute(routing.RouteAttribute)
		if rp, ok := route.(routing.RouteParser); !ok || rp.Template() != "/articles" {
			t.Errorf("route = %v", route)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Ports: Routing/Middleware/RoutingMiddlewareTest::testPreservingExistingParams
//
// Parameters set before routing survive it.
func TestRoutingMiddlewarePreservesParams(t *testing.T) {
	req := get("/articles").WithAttribute(routing.ParamsAttribute, &routing.Params{Named: map[string]string{"_csrfToken": "i-am-groot"}})
	err := process(t, req, func(r *cakehttp.ServerRequest) {
		p, _ := routing.RequestParams(r)
		if tok, _ := p.Get("_csrfToken"); tok != "i-am-groot" || p.Controller != "Articles" {
			t.Errorf("params = %+v", p)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Ports: Routing/Middleware/RoutingMiddlewareTest::testRouterNoopOnController
//
// A request that already names its controller is not routed again.
func TestRoutingMiddlewareNoopOnController(t *testing.T) {
	given := &routing.Params{Controller: "Articles"}
	err := process(t, get("/articles").WithAttribute(routing.ParamsAttribute, given), func(r *cakehttp.ServerRequest) {
		if p, _ := routing.RequestParams(r); p != given {
			t.Errorf("params = %+v", p)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Ports: Routing/Middleware/RoutingMiddlewareTest::testMissingRouteNotCaught
//
// A missing route is returned as an error for the error handling to turn
// into a 404.
func TestRoutingMiddlewareMissingRoute(t *testing.T) {
	err := process(t, get("/missing"), func(*cakehttp.ServerRequest) { t.Error("the handler should not run") })
	var missing *routing.MissingRouteError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v", err)
	}
}
