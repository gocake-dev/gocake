package routing

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// passThrough is middleware that does nothing but call the next handler.
var passThrough = cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	return next.Handle(req)
})

// mustPanicWith runs fn and checks that it panics with a message that
// contains want.
func mustPanicWith(t *testing.T, want string, fn func()) {
	t.Helper()
	defer func() {
		t.Helper()
		msg, _ := recover().(string)
		if !strings.Contains(msg, want) {
			t.Errorf("panic = %q, want it to contain %q", msg, want)
		}
	}()
	fn()
}

// Scoped middleware is registered once by name on the collection and
// grouped, so that routes can refer to it.
//
// Ports: Routing/RouteCollectionTest::testRegisterMiddleware, Routing/RouteCollectionTest::testMiddlewareGroup, Routing/RouteCollectionTest::testMiddlewareGroupOverwrite, Routing/RouteBuilderTest::testRegisterMiddleware, Routing/RouteBuilderTest::testMiddlewareGroup
func TestRegisterMiddlewareAndGroups(t *testing.T) {
	c := NewRouteCollection()
	if c.RegisterMiddleware("closure", passThrough) != c {
		t.Error("RegisterMiddleware should chain")
	}
	c.RegisterMiddleware("callable", passThrough)
	if !c.HasMiddleware("closure") || !c.HasMiddleware("callable") || c.HasMiddleware("nope") {
		t.Error("HasMiddleware")
	}
	c.MiddlewareGroup("group", []string{"callable"})
	c.MiddlewareGroup("group", []string{"closure", "callable"})
	if !c.HasMiddlewareGroup("group") || !c.MiddlewareExists("group") || c.HasMiddleware("group") {
		t.Error("the group should exist as a group only")
	}
	if got, err := c.Middleware([]string{"group"}); err != nil || len(got) != 2 {
		t.Errorf("Middleware(group) = %d middleware, %v; a group registered again is replaced", len(got), err)
	}
	if _, err := c.Middleware([]string{"unknown"}); err == nil || !strings.Contains(err.Error(), "the middleware named `unknown` has not been registered") {
		t.Errorf("unknown middleware: %v", err)
	}

	b := NewRouteBuilder(NewRouteCollection(), "/api", nil)
	if b.RegisterMiddleware("test", passThrough) != b || b.RegisterMiddleware("test_two", passThrough).MiddlewareGroup("group", []string{"test", "test_two"}) != b {
		t.Error("the builder's methods should chain")
	}
	if !b.collection.HasMiddleware("test") || !b.collection.MiddlewareExists("test") || !b.collection.HasMiddlewareGroup("group") {
		t.Error("the builder registers on its collection")
	}
}

// Groups cannot shadow middleware or hold names nobody registered.
//
// Ports: Routing/RouteCollectionTest::testMiddlewareGroupUnregisteredMiddleware, Routing/RouteBuilderTest::testMiddlewareGroupOverlap, Routing/RouteBuilderTest::testApplyMiddlewareInvalidName
func TestMiddlewareDefinitionMistakesPanic(t *testing.T) {
	mustPanicWith(t, "cannot add 'bad' middleware to group 'group'. It has not been registered.", func() {
		NewRouteCollection().MiddlewareGroup("group", []string{"bad"})
	})
	mustPanicWith(t, "cannot add middleware group 'test'. A middleware by this name has already been registered.", func() {
		NewRouteBuilder(NewRouteCollection(), "/api", nil).RegisterMiddleware("test", passThrough).MiddlewareGroup("test", []string{"test"})
	})
	mustPanicWith(t, "cannot apply `bad` middleware or middleware group. Use `RegisterMiddleware()` to register middleware", func() {
		NewRouteBuilder(NewRouteCollection(), "/api", nil).ApplyMiddleware("bad")
	})
}

// Applied middleware accumulates once per name, in order, reaches the
// routes connected afterwards and the scopes opened inside.
//
// Ports: Routing/RouteBuilderTest::testApplyMiddleware, Routing/RouteBuilderTest::testApplyMiddlewareMerges, Routing/RouteBuilderTest::testApplyMiddlewareUnique, Routing/RouteBuilderTest::testApplyMiddlewareAttachToRoutes, Routing/RouteBuilderTest::testScopeInheritMiddleware
func TestApplyMiddleware(t *testing.T) {
	b := NewRouteBuilder(NewRouteCollection(), "/api", map[string]string{"prefix": "Api"})
	b.RegisterMiddleware("test", passThrough).RegisterMiddleware("test2", passThrough)
	if b.ApplyMiddleware("test") != b {
		t.Error("ApplyMiddleware should chain")
	}
	b.ApplyMiddleware("test2")
	b.ApplyMiddleware("test2", "test")
	if got := b.Middleware(); !slices.Equal(got, []string{"test", "test2"}) {
		t.Errorf("Middleware() = %v", got)
	}
	route := b.Connect("/docs", map[string]string{"controller": "Docs"}, RouteOptions{})
	if got := route.Middleware(); !slices.Equal(got, []string{"test", "test2"}) {
		t.Errorf("route middleware = %v", got)
	}
	b.Scope("/v1", nil, func(nested *RouteBuilder) {
		if got := nested.Middleware(); !slices.Equal(got, []string{"test", "test2"}) {
			t.Errorf("the nested scope should inherit the middleware, got %v", got)
		}
		if nested.Path() != "/api/v1" || nested.Params()["prefix"] != "Api" {
			t.Errorf("nested scope: %s %v", nested.Path(), nested.Params())
		}
	})
}

// A route carries its middleware names and hands them to the request's
// parameters.
//
// Ports: Routing/Route/RouteTest::testConstructorSetMiddleware, Routing/Route/RouteTest::testParseWithMiddleware, Routing/Route/RouteTest::testSetMiddleware
func TestRouteMiddleware(t *testing.T) {
	r, err := NewRoute("/{controller}/{action}/*", nil, RouteOptions{Middleware: []string{"auth", "cookie"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Middleware(); !slices.Equal(got, []string{"auth", "cookie"}) {
		t.Errorf("Middleware() = %v", got)
	}
	r, err = NewRoute("/{controller}", map[string]string{"action": "display"}, RouteOptions{PassDefaults: []string{"home"}})
	if err != nil {
		t.Fatal(err)
	}
	if r.SetMiddleware([]string{"auth", "cookie"}) != r {
		t.Error("SetMiddleware should chain")
	}
	p, err := r.Parse("/Posts", http.MethodGet)
	if err != nil || p == nil {
		t.Fatalf("Parse: %v, %v", p, err)
	}
	if p.Controller != "Posts" || p.Action != "display" || !slices.Equal(p.Pass, []string{"home"}) ||
		p.MatchedRoute != "/{controller}" || p.Route != r || !slices.Equal(p.Middleware, []string{"auth", "cookie"}) {
		t.Errorf("params = %+v", p)
	}
}

// Middleware applied in a scope guards the routes of that scope only; a
// path that escapes the scope by an encoded slash or a different case
// reaches the fallbacks without it.
//
// Ports: Routing/RouteBuilderTest::testScopeMiddlewarePathMatch, Routing/RouteBuilderTest::testScopeMiddlewarePathMatchWithFallbackRoutes
func TestScopeMiddlewarePathMatch(t *testing.T) {
	c := NewRouteCollection()
	routes := NewRouteBuilder(c, "/", nil)
	routes.RegisterMiddleware("gate", passThrough)
	routes.Scope("/admin", nil, func(b *RouteBuilder) {
		b.ApplyMiddleware("gate")
		b.Connect("/secret", map[string]string{"controller": "Admin", "action": "secret"}, RouteOptions{})
	})
	routes.Fallbacks(DashedRouteClass)
	p := mustParseURL(t, c, "/admin/secret")
	if !slices.Equal(p.Route.Middleware(), []string{"gate"}) || p.Route.Template() != "/admin/secret" {
		t.Errorf("/admin/secret: %v %q", p.Route.Middleware(), p.Route.Template())
	}
	p = mustParseURL(t, c, "/admin%2Fsecret")
	if p.Route.Template() != "/{controller}" || p.Controller != "Admin%2fsecret" || p.Action != "index" || len(p.Middleware) != 0 {
		t.Errorf("/admin%%2Fsecret: %q %q %q %v", p.Route.Template(), p.Controller, p.Action, p.Middleware)
	}

	c = NewRouteCollection()
	routes = NewRouteBuilder(c, "/", nil).SetRouteClass(DashedRouteClass)
	routes.RegisterMiddleware("gate", passThrough)
	routes.Scope("/admin", nil, func(b *RouteBuilder) {
		b.ApplyMiddleware("gate")
		b.Connect("/{action}", map[string]string{"controller": "Admin"}, RouteOptions{})
	})
	routes.Fallbacks(nil)
	for _, tc := range []struct {
		url, template, controller string
		middleware                []string
	}{
		{"/admin/secret", "/admin/{action}", "Admin", []string{"gate"}},
		{"/Admin/secret", "/{controller}/{action}/*", "Admin", nil},
		// CakePHP's test expects "Admin-" here, but Inflector::camelize
		// ("admin-", "-") as written makes "Admin", and so does gocake's
		// port of it (specs/routing.md). What matters is that the gate
		// does not apply.
		{"/admin-/secret", "/{controller}/{action}/*", "Admin", nil},
	} {
		p := mustParseURL(t, c, tc.url)
		if p.Route.Template() != tc.template || p.Controller != tc.controller || p.Action != "secret" || !slices.Equal(p.Route.Middleware(), tc.middleware) {
			t.Errorf("%s: route %q controller %q action %q middleware %v", tc.url, p.Route.Template(), p.Controller, p.Action, p.Route.Middleware())
		}
	}
}

// logging returns middleware that records name and, unless it answers
// itself, calls the next handler.
func logging(log *[]string, name string, answer bool) cakehttp.Middleware {
	return cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		*log = append(*log, name)
		if answer {
			return cakehttp.NewResponse(), nil
		}
		return next.Handle(req)
	})
}

// runRouting routes a GET of url through RoutingMiddleware into a handler
// that logs "last".
func runRouting(t *testing.T, c *RouteCollection, url string, log *[]string) {
	t.Helper()
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, url, nil))
	_, err := NewRoutingMiddleware(c).Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		*log = append(*log, "last")
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
}

// The routing middleware runs the matched route's middleware in the
// order it was applied, before the rest of the application; middleware
// that answers itself ends the request there. This is how the depot keeps
// CSRF protection on its HTML pages and off its JSON API.
//
// Ports: Routing/Middleware/RoutingMiddlewareTest::testInvokeScopedMiddleware, Routing/Middleware/RoutingMiddlewareTest::testInvokeScopedMiddlewareReturnResponse, Routing/Middleware/RoutingMiddlewareTest::testInvokeScopedMiddlewareReturnResponseMainScope, Routing/Middleware/RoutingMiddlewareTest::testInvokeScopedMiddlewareIsolatedScopes
func TestRoutingMiddlewareRunsScopedMiddleware(t *testing.T) {
	var log []string
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Scope("/api", nil, func(b *RouteBuilder) {
		b.RegisterMiddleware("first", logging(&log, "first", false)).
			RegisterMiddleware("second", logging(&log, "second", false)).
			RegisterMiddleware("dumb", passThrough).
			ApplyMiddleware("second", "first", "dumb")
		b.Connect("/ping", map[string]string{"controller": "Pings"}, RouteOptions{})
	})
	runRouting(t, c, "/api/ping", &log)
	if !slices.Equal(log, []string{"second", "first", "last"}) {
		t.Errorf("log = %v", log)
	}

	for _, tc := range []struct {
		url  string
		want []string
	}{{"/api/articles", []string{"first", "second"}}, {"/", []string{"first"}}} {
		log = nil
		c = NewRouteCollection()
		b := NewRouteBuilder(c, "/", nil)
		answerFirst := tc.url == "/"
		b.RegisterMiddleware("first", logging(&log, "first", answerFirst)).
			RegisterMiddleware("second", logging(&log, "second", !answerFirst)).
			ApplyMiddleware("first")
		b.Connect("/", map[string]string{"controller": "Home"}, RouteOptions{})
		b.Scope("/api", nil, func(api *RouteBuilder) {
			api.ApplyMiddleware("second")
			api.Connect("/articles", map[string]string{"controller": "Articles"}, RouteOptions{})
		})
		req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, tc.url, nil))
		_, err := NewRoutingMiddleware(c).Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			t.Errorf("%s: the handler should not run when middleware answers", tc.url)
			return nil, nil
		}))
		if err != nil || !slices.Equal(log, tc.want) {
			t.Errorf("%s: log = %v, %v", tc.url, log, err)
		}
	}

	for _, tc := range []struct {
		url  string
		want []string
	}{{"/api/ping", []string{"first", "last"}}, {"/api/version", []string{"second", "last"}}} {
		log = nil
		c = NewRouteCollection()
		b := NewRouteBuilder(c, "/", nil)
		b.RegisterMiddleware("first", logging(&log, "first", false)).RegisterMiddleware("second", logging(&log, "second", false))
		b.Scope("/api", nil, func(api *RouteBuilder) {
			api.ApplyMiddleware("first")
			api.Connect("/ping", map[string]string{"controller": "Pings"}, RouteOptions{})
		})
		b.Scope("/api", nil, func(api *RouteBuilder) {
			api.ApplyMiddleware("second")
			api.Connect("/version", map[string]string{"controller": "Version"}, RouteOptions{})
		})
		runRouting(t, c, tc.url, &log)
		if !slices.Equal(log, tc.want) {
			t.Errorf("%s: log = %v", tc.url, log)
		}
	}
}
