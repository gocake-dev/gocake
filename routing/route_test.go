package routing

import (
	"errors"
	"net/http"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// The patterns of CakePHP's Router constants.
const (
	patternID    = `[0-9]+`
	patternYear  = `[12][0-9]{3}`
	patternMonth = `0[1-9]|1[012]`
	patternDay   = `0[1-9]|[12][0-9]|3[01]`
)

func mustRoute(t *testing.T, template string, defaults map[string]string, opts RouteOptions) *Route {
	t.Helper()
	r, err := NewRoute(template, defaults, opts)
	if err != nil {
		t.Fatalf("NewRoute(%q): %v", template, err)
	}
	return r
}

func assertMatches(t *testing.T, r *Route, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if !r.regex.MatchString(p) {
			t.Errorf("route %q (%s) should match %q", r.template, r.regex, p)
		}
	}
}

func assertNotMatches(t *testing.T, r *Route, paths ...string) {
	t.Helper()
	for _, p := range paths {
		if r.regex.MatchString(p) {
			t.Errorf("route %q (%s) should not match %q", r.template, r.regex, p)
		}
	}
}

func mustParse(t *testing.T, r RouteParser, path, method string) *Params {
	t.Helper()
	p, err := r.Parse(path, method)
	if err != nil {
		t.Fatalf("Parse(%q, %q): %v", path, method, err)
	}
	if p == nil {
		t.Fatalf("Parse(%q, %q) = nil, want a match", path, method)
	}
	return p
}

func assertParams(t *testing.T, got *Params, want Params) {
	t.Helper()
	g := *got
	g.Route = nil
	if !reflect.DeepEqual(g, want) {
		t.Errorf("params = %#v\nwant     %#v", g, want)
	}
}

// Ports: Routing/Route/RouteTest::testConstructionWithInvalidMethod
//
// A route restricted to a method that does not exist is a definition
// mistake, reported where the route is made.
func TestNewRouteInvalidMethod(t *testing.T) {
	_, err := NewRoute("/books/reviews", map[string]string{"controller": "Reviews", "action": "index"},
		RouteOptions{Methods: []string{"nope"}})
	if !errors.Is(err, ErrInvalidRoute) || err.Error() != "invalid route: invalid HTTP method received. `NOPE` is invalid" {
		t.Fatalf("err = %v", err)
	}
}

// Ports: Routing/Route/RouteTest::testBasicRouteCompiling
//
// The compiled pattern decides which URLs a route takes: placeholders take
// one segment each, `*` takes the rest.
func TestBasicRouteCompiling(t *testing.T) {
	r := mustRoute(t, "/", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{PassDefaults: []string{"home"}})
	if r.Regexp() != `^/*$` || len(r.Keys()) != 0 {
		t.Errorf("regexp = %q, keys = %v", r.Regexp(), r.Keys())
	}

	r = mustRoute(t, "/{controller}/{action}", map[string]string{"controller": "Posts"}, RouteOptions{})
	assertMatches(t, r, "/posts/edit", "/posts/super_delete")
	assertNotMatches(t, r, "/posts", "/posts/super_delete/1")

	r = mustRoute(t, "/posts/foo{id}", map[string]string{"controller": "Posts", "action": "view"}, RouteOptions{})
	assertMatches(t, r, "/posts/foo:1", "/posts/foo:param")
	assertNotMatches(t, r, "/posts", "/posts/")
	if !reflect.DeepEqual(r.Keys(), []string{"id"}) {
		t.Errorf("keys = %v", r.Keys())
	}

	r = mustRoute(t, "/{plugin}/{controller}/{action}/*", map[string]string{"plugin": "test_plugin", "action": "index"}, RouteOptions{})
	assertMatches(t, r, "/test_plugin/posts/index", "/test_plugin/posts/edit/5", "/test_plugin/posts/edit/5/name:value/nick:name")
}

// Ports: Routing/Route/RouteTest::testRouteCompileBracesVariableName, Routing/Route/RouteTest::testRouteCompileBracesInvalid
//
// Only `{name}` with a name that starts with a letter and has no spaces is
// a placeholder; anything else is literal text.
func TestRouteCompileBraces(t *testing.T) {
	d := map[string]string{"controller": "Fighters", "action": "move"}
	assertNotMatches(t, mustRoute(t, "/fighters/{0id}", d, RouteOptions{}), "/fighters/123")
	for _, tpl := range []string{"/fighters/{Id}", "/fighters/{i_d}", "/fighters/{id99}"} {
		assertMatches(t, mustRoute(t, tpl, d, RouteOptions{}), "/fighters/123")
	}
	for _, tpl := range []string{"/fighters/{ id }", "/fighters/{i d}"} {
		assertNotMatches(t, mustRoute(t, tpl, d, RouteOptions{}), "/fighters/123")
	}
}

// Ports: Routing/Route/RouteTest::testRouteParameterOverlap
//
// A placeholder whose name starts with another's must not be replaced by
// the shorter one.
func TestRouteParameterOverlap(t *testing.T) {
	d := map[string]string{"controller": "Invoices", "action": "add"}
	assertMatches(t, mustRoute(t, "/invoices/add/{idd}/{id}", d, RouteOptions{}), "/invoices/add/1/3")
	assertMatches(t, mustRoute(t, "/invoices/add/{id}/{idd}", d, RouteOptions{}), "/invoices/add/1/3")
}

// Ports: Routing/Route/RouteTest::testRouteCompilingWithParamPatterns
//
// Patterns restrict what a placeholder takes, and placeholders can share a
// segment around any delimiter.
func TestRouteCompilingWithParamPatterns(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/{id}", nil, RouteOptions{Patterns: map[string]string{"id": patternID}})
	assertMatches(t, r, "/posts/edit/1", "/posts/view/518098")
	assertNotMatches(t, r, "/posts/edit/name-of-post", "/posts/edit/4/other:param")
	if !reflect.DeepEqual(r.Keys(), []string{"id", "controller", "action"}) {
		t.Errorf("keys = %v", r.Keys())
	}

	r = mustRoute(t, "/{lang}/{controller}/{action}/{id}", map[string]string{"controller": "Testing4"},
		RouteOptions{Patterns: map[string]string{"id": patternID, "lang": "[a-z]{3}"}})
	assertMatches(t, r, "/eng/posts/edit/1", "/cze/articles/view/1")
	assertNotMatches(t, r, "/language/articles/view/2", "/eng/articles/view/name-of-article")
	if !reflect.DeepEqual(r.Keys(), []string{"lang", "id", "controller", "action"}) {
		t.Errorf("keys = %v", r.Keys())
	}

	for _, delim := range []string{":", "@", ";", "$", "-"} {
		r = mustRoute(t, "/posts/{id}"+delim+"{title}", nil, RouteOptions{})
		assertMatches(t, r, "/posts/1"+delim+"name-of-article", "/posts/13244"+delim+"name-of_Article[]")
		assertNotMatches(t, r, "/posts/11!nameofarticle", "/posts/11")
		if !reflect.DeepEqual(r.Keys(), []string{"title", "id"}) {
			t.Errorf("keys = %v", r.Keys())
		}
	}

	r = mustRoute(t, "/posts/{id}:{title}/{year}", map[string]string{"controller": "Posts", "action": "view"},
		RouteOptions{Patterns: map[string]string{"id": patternID, "year": patternYear, "title": "[a-z-_]+"}})
	assertMatches(t, r, "/posts/1:name-of-article/2009/", "/posts/13244:name-of-article/1999")
	assertNotMatches(t, r, "/posts/hey_now:nameofarticle", "/posts/:nameofarticle/2009", "/posts/:nameofarticle/01")
	if !reflect.DeepEqual(r.Keys(), []string{"year", "title", "id"}) {
		t.Errorf("keys = %v", r.Keys())
	}

	r = mustRoute(t, "/posts/{url_title}-(uuid:{id})", map[string]string{"controller": "Posts", "action": "view"},
		RouteOptions{Pass: []string{"id", "url_title"}, Patterns: map[string]string{"id": patternID}})
	assertMatches(t, r, "/posts/some_title_for_article-(uuid:12534)/", "/posts/some_title_for_article-(uuid:12534)")
	assertNotMatches(t, r, "/posts/", "/posts/nameofarticle", "/posts/nameofarticle-12347")
	if !reflect.DeepEqual(r.Keys(), []string{"url_title", "id"}) {
		t.Errorf("keys = %v", r.Keys())
	}
}

// Ports: Routing/Route/RouteTest::testComplexRouteCompilingAndParsing
//
// Patterned placeholders with defaults are optional, defaults that are
// placeholders are dropped, and alternations restrict whole segments.
func TestComplexRouteCompilingAndParsing(t *testing.T) {
	r := mustRoute(t, "/posts/{month}/{day}/{year}/*", map[string]string{"controller": "Posts", "action": "view"},
		RouteOptions{Patterns: map[string]string{"year": patternYear, "month": patternMonth, "day": patternDay}})
	assertMatches(t, r, "/posts/08/01/2007/title-of-post")
	p := mustParse(t, r, "/posts/08/01/2007/title-of-post", "GET")
	if p.Route != r {
		t.Errorf("Route = %v", p.Route)
	}
	assertParams(t, p, Params{
		Controller: "Posts", Action: "view", Pass: []string{"title-of-post"},
		Named:        map[string]string{"year": "2007", "month": "08", "day": "01"},
		MatchedRoute: "/posts/{month}/{day}/{year}/*",
	})

	r = mustRoute(t, "/{extra}/page/{slug}/*", map[string]string{"controller": "Pages", "action": "view", "extra": ""},
		RouteOptions{Patterns: map[string]string{"extra": "[a-z1-9_]*", "slug": "[a-z1-9_]+", "action": "view"}})
	assertMatches(t, r, "/some_extra/page/this_is_the_slug", "/page/this_is_the_slug")
	if !reflect.DeepEqual(r.Keys(), []string{"slug", "extra"}) {
		t.Errorf("keys = %v", r.Keys())
	}
	if !reflect.DeepEqual(r.Defaults(), map[string]string{"controller": "Pages", "action": "view"}) {
		t.Errorf("defaults = %v", r.Defaults())
	}

	r = mustRoute(t, "/{controller}/{action}/*", map[string]string{"project": "false"}, RouteOptions{Patterns: map[string]string{
		"controller": "source|wiki|commits|tickets|comments|view",
		"action":     "branches|history|branch|logs|view|start|add|edit|modify",
	}})
	if p, err := r.Parse("/chaw_test/wiki", "GET"); p != nil || err != nil {
		t.Errorf("Parse = %v, %v; want no match", p, err)
	}
	assertNotMatches(t, r, "/some_project/source", "/chaw_test/wiki", "/source/weird_action")
	assertMatches(t, r, "/source/view", "/source/view/other/params")
}

// Ports: Routing/Route/RouteTest::testParse
//
// Parsing fills the parameters from the URL and the defaults; a greedy
// route passes the remaining segments.
func TestRouteParse(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/{id}", map[string]string{"controller": "Testing4", "id": ""},
		RouteOptions{Patterns: map[string]string{"id": patternID}})
	p := mustParse(t, r, "/Posts/view/1", "GET")
	if id, _ := p.Get("id"); p.Controller != "Posts" || p.Action != "view" || id != "1" {
		t.Errorf("params = %+v", p)
	}

	r = mustRoute(t, "/admin/{controller}", map[string]string{"prefix": "Admin", "action": "index"}, RouteOptions{})
	if p, err := r.Parse("/admin/", "GET"); p != nil || err != nil {
		t.Errorf("Parse(/admin/) = %v, %v", p, err)
	}
	p = mustParse(t, r, "/admin/Posts", "GET")
	if p.Controller != "Posts" || p.Action != "index" || p.Prefix != "Admin" {
		t.Errorf("params = %+v", p)
	}

	r = mustRoute(t, "/media/search/*", map[string]string{"controller": "Media", "action": "search"}, RouteOptions{})
	p = mustParse(t, r, "/media/search", "GET")
	if p.Controller != "Media" || p.Action != "search" || len(p.Pass) != 0 || p.Pass == nil {
		t.Errorf("params = %+v", p)
	}
	p = mustParse(t, r, "/media/search/tv/shows", "GET")
	if !reflect.DeepEqual(p.Pass, []string{"tv", "shows"}) {
		t.Errorf("pass = %v", p.Pass)
	}
}

// Ports: Routing/Route/RouteTest::testParseException
//
// An HTTP method no route knows is a client error (405 Method Not
// Allowed), not a missing route and not a server error.
func TestRouteParseInvalidMethod(t *testing.T) {
	r := mustRoute(t, "/{controller}", map[string]string{"prefix": "Admin", "action": "index"}, RouteOptions{})
	_, err := r.Parse("/posts", "NOPE")
	if cakehttp.ErrorStatus(err) != http.StatusMethodNotAllowed || err.Error() != "Invalid HTTP method received. `NOPE` is invalid." {
		t.Fatalf("err = %v", err)
	}
}

// Ports: Routing/Route/RouteTest::testParseUrlDecodeElements, Routing/Route/RouteTest::testParseUrlDecodeButNot2f
//
// Placeholders receive decoded values, but an encoded slash never splits
// a segment, so it cannot change which route matches.
func TestRouteParseURLDecode(t *testing.T) {
	r := mustRoute(t, "/{controller}/{slug}", map[string]string{"action": "view"}, RouteOptions{})
	for _, path := range []string{"/posts/%E2%88%82%E2%88%82", "/posts/∂∂"} {
		p := mustParse(t, r, path, "GET")
		if slug, _ := p.Get("slug"); p.Controller != "posts" || p.Action != "view" || slug != "∂∂" {
			t.Errorf("Parse(%q) = %+v", path, p)
		}
	}
	if slug, _ := mustParse(t, r, "/posts/foo", "GET").Get("slug"); slug != "foo" {
		t.Errorf("slug = %q", slug)
	}
	if slug, _ := mustParse(t, r, "/posts/foo%20bar", "GET").Get("slug"); slug != "foo bar" {
		t.Errorf("slug = %q", slug)
	}
	if p, err := r.Parse("/posts%2ffoo", "GET"); p != nil || err != nil {
		t.Errorf("an encoded / should not count as a real one: %+v, %v", p, err)
	}
}

// Ports: Routing/Route/RouteTest::testParseWithPassDefaults, Routing/Route/RouteTest::testParsePassedArgument
//
// Pass defaults and the segments of `*` become the action's arguments; a
// "0" segment is an argument, not an empty one.
func TestRouteParsePass(t *testing.T) {
	r := mustRoute(t, "/{controller}", map[string]string{"action": "display"}, RouteOptions{PassDefaults: []string{"home"}})
	assertParams(t, mustParse(t, r, "/Posts", "GET"), Params{
		Controller: "Posts", Action: "display", Pass: []string{"home"}, MatchedRoute: "/{controller}",
	})

	r = mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{})
	assertParams(t, mustParse(t, r, "/Posts/edit/1/2/0", "GET"), Params{
		Controller: "Posts", Action: "edit", Pass: []string{"1", "2", "0"}, MatchedRoute: "/{controller}/{action}/*",
	})
}

// Ports: Routing/Route/RouteTest::testParseWithHttpHeaderConditions, Routing/Route/RouteTest::testParseWithMultipleHttpMethodConditions
//
// A route restricted to methods ignores the others, whatever the case of
// the method.
func TestRouteParseMethods(t *testing.T) {
	r := mustRoute(t, "/sample", map[string]string{"controller": "Posts", "action": "index"}, RouteOptions{Methods: []string{"POST"}})
	if p, err := r.Parse("/sample", "GET"); p != nil || err != nil {
		t.Errorf("GET = %v, %v", p, err)
	}
	want := Params{Controller: "Posts", Action: "index", Pass: []string{}, MatchedRoute: "/sample"}
	assertParams(t, mustParse(t, r, "/sample", "post"), want)

	r = mustRoute(t, "/sample", map[string]string{"controller": "Posts", "action": "index"}, RouteOptions{Methods: []string{"put", "post"}})
	if !reflect.DeepEqual(r.Methods(), []string{"PUT", "POST"}) {
		t.Errorf("methods = %v", r.Methods())
	}
	if p, err := r.Parse("/sample", "GET"); p != nil || err != nil {
		t.Errorf("GET = %v, %v", p, err)
	}
	assertParams(t, mustParse(t, r, "/sample", "POST"), want)
}

// Ports: Routing/Route/RouteTest::testPassArgRestructure
//
// Placeholders named in Pass also reach the action as arguments.
func TestRoutePassArgRestructure(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/{slug}", nil, RouteOptions{Pass: []string{"slug"}})
	assertParams(t, mustParse(t, r, "/Posts/view/my-title", "GET"), Params{
		Controller: "Posts", Action: "view", Pass: []string{"my-title"},
		Named: map[string]string{"slug": "my-title"}, MatchedRoute: "/{controller}/{action}/{slug}",
	})
}

// Ports: Routing/Route/RouteTest::testParseTrailing, Routing/Route/RouteTest::testParseTrailingUTF8
//
// `**` passes the rest of the path as one argument, slashes included, and
// decoded.
func TestRouteParseTrailing(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/**", nil, RouteOptions{})
	for path, pass := range map[string]string{
		"/Posts/index/1/2/3/foo:bar":      "1/2/3/foo:bar",
		"/Posts/index/http://example.com": "http://example.com",
	} {
		assertParams(t, mustParse(t, r, path, "GET"), Params{
			Controller: "Posts", Action: "index", Pass: []string{pass}, MatchedRoute: "/{controller}/{action}/**",
		})
	}

	r = mustRoute(t, "/category/**", map[string]string{"controller": "Categories", "action": "index"}, RouteOptions{})
	assertParams(t, mustParse(t, r, "/category/%D9%85%D9%88%D8%A8%D8%A7%DB%8C%D9%84", "GET"), Params{
		Controller: "Categories", Action: "index", Pass: []string{"موبایل"}, MatchedRoute: "/category/**",
	})
}

// Ports: Routing/Route/RouteTest::testUrlWithEncodedSlash
//
// A route that keeps raw segments sees the escapes as they were sent.
func TestRouteRawSegments(t *testing.T) {
	r := mustRoute(t, "/products/tests/*", map[string]string{"controller": "Products", "action": "test"}, RouteOptions{RawSegments: true})
	assertParams(t, mustParse(t, r, "/products/tests/xx%2Fyy", "GET"), Params{
		Controller: "Products", Action: "test", Pass: []string{"xx%2Fyy"}, MatchedRoute: "/products/tests/*",
	})
	r = mustRoute(t, "/products/view/{slug}", map[string]string{"controller": "Products", "action": "view"}, RouteOptions{RawSegments: true})
	assertParams(t, mustParse(t, r, "/products/view/xx%2Fyy", "GET"), Params{
		Controller: "Products", Action: "view", Pass: []string{}, Named: map[string]string{"slug": "xx%2Fyy"},
		MatchedRoute: "/products/view/{slug}",
	})
}

// Ports: Routing/Route/RouteTest::testStaticPathBrace
//
// The static path is the prefix the collection indexes a route by.
func TestRouteStaticPath(t *testing.T) {
	d := map[string]string{"controller": "Pages", "action": "display"}
	for tpl, want := range map[string]string{
		"/*":                       "/",
		"/pages/*":                 "/pages",
		"/pages/{id}/*":            "/pages/",
		"/{controller}/{action}/*": "/",
		"/api/{/{action}/*":        "/api/{/",
		"/books/reviews":           "/books/reviews",
	} {
		if got := mustRoute(t, tpl, d, RouteOptions{}).StaticPath(); got != want {
			t.Errorf("StaticPath(%q) = %q, want %q", tpl, got, want)
		}
	}
}

// A pattern that is not a valid Go regular expression is an error where
// the route is defined.
func TestNewRouteInvalidPattern(t *testing.T) {
	_, err := NewRoute("/{id}", nil, RouteOptions{Patterns: map[string]string{"id": "(?<=x)"}})
	if !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("err = %v", err)
	}
}

// CakePHP 5 has only `{name}` placeholders: a `:name` in a template is
// literal text (RouteTest::testRouteCompileMixedPlaceholders asserts this
// for reverse routing), and so is an unclosed brace.
func TestColonIsLiteral(t *testing.T) {
	r := mustRoute(t, "/fighters/{id}/move/{x}/:y", map[string]string{"controller": "Fighters", "action": "move"},
		RouteOptions{Patterns: map[string]string{"id": patternID, "x": patternID}})
	p := mustParse(t, r, "/fighters/123/move/8/:y", "GET")
	if id, _ := p.Get("id"); id != "123" {
		t.Errorf("id = %q", id)
	}
	if _, ok := p.Get("y"); ok {
		t.Error(":y must not be a placeholder")
	}
	assertNotMatches(t, r, "/fighters/123/move/8/42")
	assertMatches(t, mustRoute(t, "/images/{open/9", nil, RouteOptions{}), "/images/{open/9")
}

// A route without a Name option is named after its template and defaults,
// so that `cake routes` can show every route and reverse routing can find
// it; the Name option overrides that name but not DefaultName.
//
// Ports: Routing/Route/RouteTest::testGetName, Routing/Route/RouteTest::testGetNamePlugins, Routing/Route/RouteTest::testGetNamePrefix
func TestRouteName(t *testing.T) {
	for _, c := range []struct {
		template string
		defaults map[string]string
		want     string
	}{
		{"/{controller}/{action}", nil, "_controller:_action"},
		{"/articles/{action}", map[string]string{"controller": "Posts"}, "posts:_action"},
		{"/articles/list", map[string]string{"controller": "Posts", "action": "index"}, "posts:index"},
		{"/{controller}/{action}", map[string]string{"action": "index"}, "_controller:_action"},
		{"/a/{controller}/{action}", map[string]string{"plugin": "Asset"}, "asset._controller:_action"},
		{"/a/assets/{action}", map[string]string{"plugin": "Asset", "controller": "Assets"}, "asset.assets:_action"},
		{"/assets/get", map[string]string{"plugin": "Asset", "controller": "Assets", "action": "get"}, "asset.assets:get"},
		{"/admin/{controller}/{action}", map[string]string{"prefix": "Admin"}, "admin:_controller:_action"},
		{"/{prefix}/assets/{action}", map[string]string{"controller": "Assets"}, "_prefix:assets:_action"},
		{"/admin/assets/get", map[string]string{"prefix": "Admin", "plugin": "Asset", "controller": "Assets", "action": "get"}, "admin:asset.assets:get"},
		{"/{prefix}/{plugin}/{controller}/{action}/*", nil, "_prefix:_plugin._controller:_action"},
	} {
		r, err := NewRoute(c.template, c.defaults, RouteOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := r.DefaultName(); got != c.want {
			t.Errorf("%s %v: DefaultName = %q, want %q", c.template, c.defaults, got, c.want)
		}
		if got := r.Name(); got != c.want {
			t.Errorf("%s %v: Name = %q, want %q", c.template, c.defaults, got, c.want)
		}
	}

	r, err := NewRoute("/foo/bar", nil, RouteOptions{Name: "testing"})
	if err != nil {
		t.Fatal(err)
	}
	if r.DefaultName() != "" || r.Name() != "testing" {
		t.Errorf("named route: DefaultName = %q, Name = %q; want \"\", \"testing\"", r.DefaultName(), r.Name())
	}
}
