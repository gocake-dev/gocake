package routing

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func parseURL(t *testing.T, c *RouteCollection, method, target string) (*Params, error) {
	t.Helper()
	return c.ParseRequest(cakehttp.NewServerRequest(httptest.NewRequest(method, target, nil)))
}

func mustParseURL(t *testing.T, c *RouteCollection, target string) *Params {
	t.Helper()
	p, err := parseURL(t, c, http.MethodGet, target)
	if err != nil {
		t.Fatalf("ParseRequest(%q): %v", target, err)
	}
	return p
}

// Ports: Routing/RouteCollectionTest::testParseMissingRoute, Routing/RouteCollectionTest::testParseRequestMissingRoute, Routing/RouteCollectionTest::testParseMissingRouteMethod
//
// A URL no route takes is a MissingRouteError, which the server answers
// with 404; a route restricted to GET does not take a POST.
func TestCollectionParseMissingRoute(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/b", map[string]string{"key": "value"})
	b.Connect("/", map[string]string{"controller": "Articles"}, RouteOptions{})
	b.Connect("/{id}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{})
	_, err := parseURL(t, c, http.MethodGet, "/")
	var missing *MissingRouteError
	if !errors.As(err, &missing) || err.Error() != "A route matching `/` could not be found." {
		t.Fatalf("err = %v", err)
	}
	if cakehttp.ErrorStatus(err) != http.StatusNotFound {
		t.Errorf("status = %d", cakehttp.ErrorStatus(err))
	}

	c = NewRouteCollection()
	b = NewRouteBuilder(c, "/b", map[string]string{"key": "value"})
	b.Connect("/", map[string]string{"controller": "Articles"}, RouteOptions{Methods: []string{"GET"}})
	if _, err := parseURL(t, c, http.MethodGet, "/b"); err != nil {
		t.Fatalf("GET /b: %v", err)
	}
	_, err = parseURL(t, c, http.MethodPost, "/b")
	if !errors.As(err, &missing) || err.Error() != "A route matching `/b` could not be found." {
		t.Fatalf("POST /b: err = %v", err)
	}
}

// Ports: Routing/RouteCollectionTest::testParse, Routing/RouteCollectionTest::testParseRequest
//
// The collection tries the routes whose static path fits the URL, adds the
// scope's parameters and the query string.
func TestCollectionParse(t *testing.T) {
	for _, name := range []string{"testParse", "testParseRequest"} {
		c := NewRouteCollection()
		b := NewRouteBuilder(c, "/b", map[string]string{"key": "value"})
		b.Connect("/", map[string]string{"controller": "Articles"}, RouteOptions{})
		b.Connect("/{id}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{})
		b.Connect("/media/search/*", map[string]string{"controller": "Media", "action": "search"}, RouteOptions{})

		assertParams(t, mustParseURL(t, c, "/b/"), Params{
			Controller: "Articles", Action: "index", Pass: []string{},
			Named: map[string]string{"key": "value"}, MatchedRoute: "/b",
		})
		assertParams(t, mustParseURL(t, c, "/b/the-thing?one=two"), Params{
			Controller: "Articles", Action: "view", Pass: []string{},
			Named: map[string]string{"key": "value", "id": "the-thing"}, Query: url.Values{"one": {"two"}},
			MatchedRoute: "/b/{id}",
		})
		assertParams(t, mustParseURL(t, c, "/b/media/search"), Params{
			Controller: "Media", Action: "search", Pass: []string{},
			Named: map[string]string{"key": "value"}, MatchedRoute: "/b/media/search/*",
		})
		assertParams(t, mustParseURL(t, c, "/b/media/search/thing"), Params{
			Controller: "Media", Action: "search", Pass: []string{"thing"},
			Named: map[string]string{"key": "value"}, MatchedRoute: "/b/media/search/*",
		})
		if t.Failed() {
			t.Fatalf("%s failed", name)
		}
	}
}

// Ports: Routing/RouteCollectionTest::testParseRequestQueryString, Routing/RouteCollectionTest::testParseQueryString
//
// The query string never takes part in matching; it is parsed into Query.
func TestCollectionParseQueryString(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/", nil)
	b.Connect("/{id}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{})
	b.Connect("/media/search/*", map[string]string{"controller": "Media", "action": "search"}, RouteOptions{})
	assertParams(t, mustParseURL(t, c, "/media/search/php?one=two"), Params{
		Controller: "Media", Action: "search", Pass: []string{"php"},
		Query: url.Values{"one": {"two"}}, MatchedRoute: "/media/search/*",
	})
	assertParams(t, mustParseURL(t, c, "/thing?one=two"), Params{
		Controller: "Articles", Action: "view", Pass: []string{}, Named: map[string]string{"id": "thing"},
		Query: url.Values{"one": {"two"}}, MatchedRoute: "/{id}",
	})
}

// Ports: Routing/RouteCollectionTest::testParseRequestUnicode, Routing/RouteCollectionTest::testParseEncodedBytesInFixedSegment
//
// Static segments with non-ASCII characters match whether the client
// encoded them or not.
func TestCollectionParseUnicode(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/b", nil).Connect("/alta/confirmación", map[string]string{"controller": "Media", "action": "confirm"}, RouteOptions{})
	want := Params{Controller: "Media", Action: "confirm", Pass: []string{}, MatchedRoute: "/b/alta/confirmación"}
	assertParams(t, mustParseURL(t, c, "/b/alta/confirmaci%C3%B3n"), want)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.URL = &url.URL{Path: "/b/alta/confirmación"}
	p, err := c.ParseRequest(cakehttp.NewServerRequest(r))
	if err != nil {
		t.Fatal(err)
	}
	assertParams(t, p, want)

	c = NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Connect("/ден/{day}-{month}", map[string]string{"controller": "Events", "action": "index"}, RouteOptions{})
	assertParams(t, mustParseURL(t, c, "/%D0%B4%D0%B5%D0%BD/15-%D0%BE%D0%BA%D1%82%D0%BE%D0%BC%D0%B2%D1%80%D0%B8?test=foo"), Params{
		Controller: "Events", Action: "index", Pass: []string{},
		Named: map[string]string{"day": "15", "month": "октомври"}, Query: url.Values{"test": {"foo"}},
		MatchedRoute: "/ден/{day}-{month}",
	})
}

// Ports: Routing/RouteBuilderTest::testPath, Routing/RouteBuilderTest::testParams
//
// A scope's path is its static prefix; its parameters are the defaults of
// its routes.
func TestBuilderPathAndParams(t *testing.T) {
	c := NewRouteCollection()
	for path, want := range map[string]string{
		"/some/path":          "/some/path",
		"/{book_id}":          "/",
		"/path/{book_id}":     "/path/",
		"/path/book{book_id}": "/path/book",
	} {
		if got := NewRouteBuilder(c, path, nil).Path(); got != want {
			t.Errorf("Path(%q) = %q, want %q", path, got, want)
		}
	}
	if got := NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).Params(); len(got) != 1 || got["prefix"] != "Api" {
		t.Errorf("Params = %v", got)
	}
}

// Ports: Routing/RouteBuilderTest::testConnectBasic, Routing/RouteBuilderTest::testRoutes
//
// Connect prefixes the scope's path and fills the defaults every route
// has: the scope's parameters, an empty plugin and the index action.
func TestBuilderConnect(t *testing.T) {
	c := NewRouteCollection()
	r := NewRouteBuilder(c, "/l", map[string]string{"prefix": "Api"}).Connect("/{controller}", nil, RouteOptions{})
	route, ok := r.(*Route)
	if !ok || c.Routes()[0] != r || route.Template() != "/l/{controller}" {
		t.Fatalf("route = %#v", r)
	}
	if d := route.Defaults(); len(d) != 3 || d["prefix"] != "Api" || d["action"] != "index" || d["plugin"] != "" {
		t.Errorf("defaults = %v", d)
	}

	c = NewRouteCollection()
	b := NewRouteBuilder(c, "/l", nil)
	b.Connect("/{controller}", map[string]string{"action": "index"}, RouteOptions{})
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	all := c.Routes()
	if len(all) != 2 {
		t.Fatalf("routes = %d", len(all))
	}
	for _, r := range all {
		if _, ok := r.(*Route); !ok {
			t.Errorf("route %T, want *Route", r)
		}
	}
}

// Ports: Routing/RouteBuilderTest::testConnectTrimTrailingSlash
//
// "/articles" and "/articles/" reach the same route.
func TestBuilderConnectTrimTrailingSlash(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/articles", map[string]string{"controller": "Articles"}).Connect("/", map[string]string{"action": "index"}, RouteOptions{})
	want := Params{Controller: "Articles", Action: "index", Pass: []string{}, MatchedRoute: "/articles"}
	assertParams(t, mustParseURL(t, c, "/articles"), want)
	assertParams(t, mustParseURL(t, c, "/articles/"), want)
}

// Ports: Routing/RouteBuilderTest::testConnectConflictingParameters
//
// A route that contradicts its scope is a definition mistake.
func TestBuilderConnectConflict(t *testing.T) {
	defer func() {
		msg, _ := recover().(string)
		if !strings.Contains(msg, "you cannot define routes that conflict with the scope.") {
			t.Errorf("panic = %q", msg)
		}
	}()
	NewRouteBuilder(NewRouteCollection(), "/admin", map[string]string{"plugin": "TestPlugin"}).
		Connect("/", map[string]string{"plugin": "TestPlugin2", "controller": "Dashboard", "action": "view"}, RouteOptions{})
}

// Ports: Routing/RouteBuilderTest::testFallbacks, Routing/RouteBuilderTest::testDefaultRouteClassFallbacks, Routing/RouteBuilderTest::testRouteClass
//
// Fallbacks connect the two catch-all routes with the builder's route
// class, which is what makes "/no-such-thing" reach the controller
// factory (and a 404) rather than a missing route.
func TestBuilderFallbacks(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).Fallbacks(nil)
	all := c.Routes()
	if all[0].Template() != "/api/{controller}" || all[1].Template() != "/api/{controller}/{action}/*" {
		t.Errorf("templates = %q, %q", all[0].Template(), all[1].Template())
	}
	if _, ok := all[0].(*Route); !ok {
		t.Errorf("route %T, want *Route", all[0])
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).SetRouteClass(DashedRouteClass).Fallbacks(nil)
	if _, ok := c.Routes()[0].(*DashedRoute); !ok {
		t.Errorf("route %T, want *DashedRoute", c.Routes()[0])
	}

	c = NewRouteCollection()
	b := NewRouteBuilder(c, "/l", nil)
	if b.SetRouteClass(DashedRouteClass) != b {
		t.Error("SetRouteClass should return the builder")
	}
	b.Connect("/{controller}", map[string]string{"action": "index"}, RouteOptions{})
	if _, ok := c.Routes()[0].(*DashedRoute); !ok {
		t.Errorf("route %T, want *DashedRoute", c.Routes()[0])
	}
}

// Ports: Routing/RouteBuilderTest::testScope, Routing/RouteBuilderTest::testScopeWithAction
//
// A nested scope adds its path and parameters to its parent's, and its
// parameters become defaults of its routes.
func TestBuilderScope(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"})
	called := false
	b.Scope("/v1", map[string]string{"version": "1"}, func(routes *RouteBuilder) {
		called = true
		if routes.Path() != "/api/v1" {
			t.Errorf("path = %q", routes.Path())
		}
		if p := routes.Params(); len(p) != 2 || p["prefix"] != "Api" || p["version"] != "1" {
			t.Errorf("params = %v", p)
		}
	})
	if !called {
		t.Fatal("scope callback not called")
	}

	b.Scope("/prices", map[string]string{"controller": "Prices", "action": "view"}, func(routes *RouteBuilder) {
		routes.Connect("/shared", map[string]string{"shared": "1"}, RouteOptions{})
		routes.Connect("/exclusive", map[string]string{"exclusive": "1"}, RouteOptions{Methods: []string{"GET"}})
	})
	all := c.Routes()
	if len(all) != 2 {
		t.Fatalf("routes = %d", len(all))
	}
	for i, key := range []string{"shared", "exclusive"} {
		d := all[i].(*Route).Defaults()
		if _, ok := d[key]; !ok || d["action"] != "view" {
			t.Errorf("defaults %d = %v", i, d)
		}
	}
}

// Named routes retain both their name and the surrounding scope's defaults.
//
// Ports: Routing/RouteCollectionTest::testParseWithNameParameter
func TestCollectionParseNamedRoute(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/b", named("key", "value"))
	b.Connect("/", named("controller", "Articles"), RouteOptions{})
	b.Connect("/{id}", named("controller", "Articles", "action", "view"), RouteOptions{})
	b.Connect("/media/search/*", named("controller", "Media", "action", "search"), RouteOptions{Name: "media_search"})
	for _, tc := range []struct {
		path string
		want Params
	}{
		{"/b/", Params{Controller: "Articles", Action: "index", Pass: []string{}, Named: named("key", "value"), MatchedRoute: "/b"}},
		{"/b/the-thing?one=two", Params{Controller: "Articles", Action: "view", Pass: []string{}, Named: named("key", "value", "id", "the-thing"), Query: url.Values{"one": {"two"}}, MatchedRoute: "/b/{id}"}},
		{"/b/media/search", Params{Controller: "Media", Action: "search", Pass: []string{}, Named: named("key", "value", "_name", "media_search"), MatchedRoute: "/b/media/search/*"}},
		{"/b/media/search/thing", Params{Controller: "Media", Action: "search", Pass: []string{"thing"}, Named: named("key", "value", "_name", "media_search"), MatchedRoute: "/b/media/search/*"}},
	} {
		assertParams(t, mustParseURL(t, c, tc.path), tc.want)
	}
}

// Unmatched resource paths can still select a controller action through a fallback.
//
// Ports: Routing/RouteCollectionTest::testParseFallback
func TestCollectionParseFallback(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/", nil)
	b.Resources("Articles", ResourceOptions{}, nil)
	b.SetRouteClass(InflectedRouteClass)
	b.Connect("/{controller}", named("action", "index"), RouteOptions{})
	b.Connect("/{controller}/{action}", nil, RouteOptions{})
	assertParams(t, mustParseURL(t, c, "/articles/add"), Params{Controller: "Articles", Action: "add", Pass: []string{}, MatchedRoute: "/{controller}/{action}"})
}

type queryParamRoute struct{ *Route }

func (r queryParamRoute) Parse(path, method string) (*Params, error) {
	p, err := r.Route.Parse(path, method)
	if p != nil {
		p.Query = url.Values{"x": {"1"}}
	}
	return p, err
}

// Static routes can supply query defaults and the incoming query takes precedence.
//
// Ports: Routing/RouteCollectionTest::testParseRequestQueryStringFromRoute
func TestCollectionParseRouteQuery(t *testing.T) {
	c := NewRouteCollection()
	r, err := NewRoute("/test", named("controller", "Articles", "action", "view"), RouteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Add(queryParamRoute{r}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ path, x string }{{"/test?y=2", "1"}, {"/test?x=3&y=2", "3"}} {
		assertParams(t, mustParseURL(t, c, tc.path), Params{Controller: "Articles", Action: "view", Pass: []string{}, MatchedRoute: "/test", Query: url.Values{"x": {tc.x}, "y": {"2"}}})
	}
}

// A wildcard subdomain route matches nested subdomains while requiring its complete domain suffix.
//
// Ports: Routing/RouteCollectionTest::testParseRequestCheckHostCondition, Routing/RouteCollectionTest::testParseRequestCheckHostConditionFail
func TestCollectionRequestHostCondition(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Connect("/fallback", named("controller", "Articles", "action", "index"), RouteOptions{Host: "*.example.com"})
	for _, host := range []string{"a.example.com", "foo.bar.example.com"} {
		assertParams(t, mustParseURL(t, c, "http://"+host+"/fallback"), Params{Controller: "Articles", Action: "index", Pass: []string{}, MatchedRoute: "/fallback"})
	}
	for _, host := range []string{"example.test.com", "wrong.example", "example.com", "aexample.com"} {
		_, err := parseURL(t, c, "GET", "http://"+host+"/fallback")
		var missing *MissingRouteError
		if !errors.As(err, &missing) || err.Error() != "A route matching `/fallback` could not be found." {
			t.Errorf("%s: %v", host, err)
		}
	}
}

// An encoded slash cannot split a single request segment into two static route segments.
//
// Ports: Routing/RouteCollectionTest::testParseRequestNoDecode2f
func TestCollectionEncodedSlash(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/b", nil).Connect("/media/confirm", named("controller", "Media", "action", "confirm"), RouteOptions{})
	_, err := parseURL(t, c, "GET", "/b/media%2fconfirm")
	var missing *MissingRouteError
	if !errors.As(err, &missing) {
		t.Fatalf("err = %v", err)
	}
}
