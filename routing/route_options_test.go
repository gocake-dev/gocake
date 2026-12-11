package routing

import (
	"errors"
	"github.com/gocake-dev/gocake/cakehttp"
	"maps"
	"net/http/httptest"
	"slices"
	"testing"
)

// Construction exposes the template and options used to compile the route.
// Ports: Routing/Route/RouteTest::testConstruction
func TestRouteConstruction(t *testing.T) {
	template := "/{controller}/{action}/{id}"
	r := mustRoute(t, template, nil, RouteOptions{Patterns: named("id", patternID)})
	if r.Template() != template || len(r.Defaults()) != 0 || !maps.Equal(r.Options().Patterns, named("id", patternID)) || len(r.Extensions()) != 0 || r.Regexp() == "" {
		t.Fatalf("constructed route: %+v", r)
	}
}

// Balanced braces delimit even single-letter placeholders next to literal text.
// Ports: Routing/Route/RouteTest::testRouteCompileBraces, Routing/Route/RouteTest::testRouteCompileSmallPlaceholders, Routing/Route/RouteTest::testRouteCompileMixedPlaceholders
func TestRouteBraceRoundTrip(t *testing.T) {
	for _, tc := range []struct {
		template, controller, action, path, want string
		opts                                     RouteOptions
		values                                   map[string]string
		query                                    []QueryParam
	}{
		{"/fighters/{id}/move/{x}/{y}", "Fighters", "move", "/fighters/123/move/8/42", "/fighters/123/move/8/42", RouteOptions{Patterns: named("id", `\d+`, "x", `\d+`, "y", `\d+`), Pass: []string{"id", "x", "y"}}, named("id", "123", "x", "8", "y", "42"), nil},
		{"/images/{id}/{x}x{y}", "Images", "view", "/images/123/640x480", "/images/123/8x42", RouteOptions{}, named("id", "123", "x", "8", "y", "42"), nil},
		{"/images/{open/{id}", "Images", "open", "/images/{open/9", "/images/{open/123", RouteOptions{}, named("id", "123"), nil},
		{"/fighters/{id}/move/{x}/:y", "Fighters", "move", "/fighters/123/move/8/:y", "/fighters/123/move/8/:y?y=9", RouteOptions{Patterns: named("id", `\d+`, "x", `\d+`), Pass: []string{"id", "x"}}, named("id", "123", "x", "8"), []QueryParam{{"y", "9"}}},
	} {
		r := mustRoute(t, tc.template, named("controller", tc.controller, "action", tc.action), tc.opts)
		assertMatches(t, r, tc.path)
		assertMatchCases(t, r, m(URLArray{Controller: tc.controller, Action: tc.action, Named: tc.values, Query: tc.query}, tc.want))
	}
}

// Host-bound routes generate absolute URLs only for matching hosts.
// Ports: Routing/Route/RouteTest::testMatchWithHostOption, Routing/Route/RouteTest::testMatchWithHostWildcardOption
func TestRouteHostMatch(t *testing.T) {
	r := mustRoute(t, "/fallback", named("controller", "Articles", "action", "index"), RouteOptions{Host: "www.example.com"})
	u := URLArray{Controller: "Articles", Action: "index"}
	assertMatchCases(t, r, m(u, "http://www.example.com/fallback"))
	r.SetHost("*.example.com")
	for _, tc := range []struct {
		host string
		ctx  MatchContext
		want string
	}{
		{"", MatchContext{}, noMatch}, {"", MatchContext{Host: "wrong.com"}, noMatch}, {"wrong.com", MatchContext{}, noMatch}, {"foo.example.com", MatchContext{}, "http://foo.example.com/fallback"}, {"", MatchContext{Host: "foo.example.com"}, "http://foo.example.com/fallback"}, {"", MatchContext{Scheme: "https", Host: "foo.example.com", Port: 8080}, "https://foo.example.com:8080/fallback"},
	} {
		u.Host = tc.host
		assertMatchCases(t, r, matchCase{u, tc.ctx, tc.want})
	}
}

type recordingRoute struct {
	RouteParser
	paths, methods []string
}

func (r *recordingRoute) Parse(path, method string) (*Params, error) {
	r.paths = append(r.paths, path)
	r.methods = append(r.methods, method)
	return nil, nil
}

// Request parsing passes the original path and verb to the concrete route exactly once.
// Ports: Routing/Route/RouteTest::testParseRequestDelegates
func TestRouteRequestDelegation(t *testing.T) {
	r := &recordingRoute{}
	_, err := ParseRouteRequest(r, cakehttp.NewServerRequest(httptest.NewRequest("GET", "/forward", nil)))
	if err != nil || !slices.Equal(r.paths, []string{"/forward"}) || !slices.Equal(r.methods, []string{"GET"}) {
		t.Fatalf("delegation = %+v, %v", r, err)
	}
}

// A host restriction distinguishes otherwise identical paths on different sites.
// Ports: Routing/Route/RouteTest::testSetHost, Routing/Route/RouteTest::testParseRequestHostConditions
func TestParseHostBoundRoute(t *testing.T) {
	for _, tc := range []struct {
		path, controller, option, host string
		match                          bool
	}{
		{"/fallback", "Articles", "*.example.com", "a.example.com", true}, {"/fallback", "Articles", "*.example.com", "foo.bar.example.com", true}, {"/fallback", "Articles", "*.example.com", "example.test.com", false}, {"/reviews", "Reviews", "blog.example.com", "a.example.com", false}, {"/reviews", "Reviews", "blog.example.com", "blog.example.com", true},
	} {
		r := mustRoute(t, tc.path, named("controller", tc.controller, "action", "index"), RouteOptions{})
		if r.SetHost(tc.option) != r {
			t.Fatal("SetHost lost route identity")
		}
		p, err := ParseRouteRequest(r, cakehttp.NewServerRequest(httptest.NewRequest("GET", "http://"+tc.host+tc.path, nil)))
		if err != nil || (p != nil) != tc.match {
			t.Fatalf("%s: %+v, %v", tc.host, p, err)
		}
		if p != nil {
			if p.Route != r {
				t.Fatal("wrong route")
			}
			assertParams(t, p, Params{Controller: tc.controller, Action: "index", MatchedRoute: tc.path, Pass: []string{}})
		}
	}
}

// Method changes validate the entire list before publishing it.
// Ports: Routing/Route/RouteTest::testSetMethods, Routing/Route/RouteTest::testSetMethodsInvalid
func TestRouteMethodSetter(t *testing.T) {
	r := mustRoute(t, "/books/reviews", named("controller", "Reviews", "action", "index"), RouteOptions{})
	for _, tc := range []struct{ in, out []string }{{[]string{"put"}, []string{"PUT"}}, {[]string{"post", "get", "patch"}, []string{"POST", "GET", "PATCH"}}} {
		got, err := r.SetMethods(tc.in)
		if err != nil || got != r || !slices.Equal(r.Methods(), tc.out) {
			t.Fatalf("methods = %v, %v", r.Methods(), err)
		}
	}
	_, err := r.SetMethods([]string{"nope"})
	if !errors.Is(err, ErrInvalidRoute) || err.Error() != "invalid route: invalid HTTP method received. `NOPE` is invalid" {
		t.Fatalf("invalid method: %v", err)
	}
}

// Configured placeholders supply action arguments, persistent parameters, and path constraints.
// Ports: Routing/Route/RouteTest::testSetPass, Routing/Route/RouteTest::testSetPersist, Routing/Route/RouteTest::testSetPatterns, Routing/Route/RouteTest::testSetPatternsMultibyte
func TestRoutePlaceholderSetters(t *testing.T) {
	d := named("controller", "Reviews", "action", "view")
	r := mustRoute(t, "/reviews/{date}/{id}", d, RouteOptions{})
	if r.SetPass([]string{"date", "id"}) != r || !slices.Equal(r.Options().Pass, []string{"date", "id"}) {
		t.Fatal(r.Options())
	}
	if r.SetPersist([]string{"date"}) != r || !slices.Equal(r.Options().Persist, []string{"date"}) {
		t.Fatal(r.Options())
	}
	patterns := named("date", `\d+\-\d+\-\d+`, "id", "[a-z]+")
	got, err := r.SetPatterns(patterns)
	if err != nil || got != r || !maps.Equal(r.Options().Patterns, patterns) {
		t.Fatalf("patterns: %+v %v", r.Options(), err)
	}
	assertNotMatches(t, r, "/reviews/a-b-c/xyz")
	mustParse(t, r, "/reviews/2016-05-12/xyz", "GET")
	r = mustRoute(t, "/reviews/{accountid}/{slug}", d, RouteOptions{})
	if _, err = r.SetPatterns(named("date", `[A-zА-я\-\ ]+`, "accountid", "[a-z]+")); err != nil {
		t.Fatal(err)
	}
	mustParse(t, r, "/reviews/abcs/bla-blan-тест", "GET")
}

// Encoded Unicode and ASCII section names both select the expected controller.
// Ports: Routing/Route/RouteTest::testUTF8PatternOnSection
func TestRouteSectionUTF8(t *testing.T) {
	r := mustRoute(t, "/{section}", named("plugin", "blogs", "controller", "Posts", "action", "index"), RouteOptions{Persist: []string{"section"}, Patterns: named("section", "آموزش|weblog")})
	for _, tc := range []struct{ path, section string }{{"/%D8%A2%D9%85%D9%88%D8%B2%D8%B4", "آموزش"}, {"/weblog", "weblog"}} {
		p := mustParse(t, r, tc.path, "GET")
		if p.Route != r {
			t.Fatal("wrong route")
		}
		assertParams(t, p, Params{Plugin: "blogs", Controller: "Posts", Action: "index", Pass: []string{}, Named: named("section", tc.section), MatchedRoute: r.Template()})
	}
}
