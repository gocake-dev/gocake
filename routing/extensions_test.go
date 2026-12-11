package routing

import (
	"net/url"
	"slices"
	"testing"
)

// Ports: Routing/Route/RouteTest::testRouteParsingWithExtensions
//
// A route parses only the extensions it lists: /posts/index.json selects
// the JSON view, while an unlisted extension stays part of the action.
func TestRouteParsingWithExtensions(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{Extensions: []string{"json", "xml"}})
	if p := mustParse(t, r, "/posts/index", "GET"); p.Ext != "" {
		t.Errorf("no extension: Ext = %q", p.Ext)
	}
	if p := mustParse(t, r, "/posts/index.pdf", "GET"); p.Ext != "" || p.Action != "index.pdf" {
		t.Errorf("unlisted extension: Ext = %q, Action = %q", p.Ext, p.Action)
	}
	r.SetExtensions([]string{"pdf", "json", "xml", "xml.gz"})
	for path, want := range map[string]string{
		"/posts/index.pdf":    "pdf",
		"/posts/index.json":   "json",
		"/posts/index.xml":    "xml",
		"/posts/index.xml.gz": "xml.gz",
	} {
		p := mustParse(t, r, path, "GET")
		if p.Ext != want || p.Action != "index" {
			t.Errorf("%s: Ext = %q, Action = %q, want %q and index", path, p.Ext, p.Action, want)
		}
		if got, _ := p.Get("_ext"); got != want {
			t.Errorf("%s: Get(_ext) = %q", path, got)
		}
	}
}

// Ports: Routing/Route/RouteTest::testMatchParseExtension, Routing/Route/RouteTest::testNoMatchParseExtension
//
// Only the last dot-separated part(s) that equal a listed extension are cut
// off, so dots inside a slug or file name survive.
func TestRouteParseExtension(t *testing.T) {
	match := []struct {
		url, path, ext string
		exts           []string
	}{
		{"/foo/bar.xml", "/foo/bar", "xml", []string{"xml", "json", "xml.gz"}},
		{"/foo/bar.json", "/foo/bar", "json", []string{"xml", "json", "xml.gz"}},
		{"/foo/bar.xml.gz", "/foo/bar", "xml.gz", []string{"xml", "json", "xml.gz"}},
		{"/foo/with.dots.json.xml.zip", "/foo/with.dots.json.xml", "zip", []string{"zip"}},
		{"/foo/confusing.extensions.dots.json.xml.zip", "/foo/confusing.extensions.dots.json.xml", "zip", []string{"json", "xml", "zip"}},
		{"/foo/confusing.extensions.dots.json.xml", "/foo/confusing.extensions.dots.json", "xml", []string{"json", "xml", "zip"}},
		{"/foo/confusing.extensions.dots.json", "/foo/confusing.extensions.dots", "json", []string{"json", "xml", "zip"}},
	}
	for _, tc := range match {
		r := mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{Extensions: tc.exts})
		if path, ext := r.parseExtension(tc.url); path != tc.path || ext != tc.ext {
			t.Errorf("parseExtension(%q) = %q, %q; want %q, %q", tc.url, path, ext, tc.path, tc.ext)
		}
	}
	noMatch := []struct {
		url  string
		exts []string
	}{
		{"/foo/bar", []string{"xml"}},
		{"/foo/bar.zip", []string{"xml"}},
		{"/foo/bar.xml.zip", []string{"xml"}},
		{"/foo/bar.", []string{"xml"}},
		{"/foo/bar.xml", nil},
		{"/foo/bar...xml...zip...", []string{"xml"}},
	}
	for _, tc := range noMatch {
		r := mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{Extensions: tc.exts})
		if path, ext := r.parseExtension(tc.url); path != tc.url || ext != "" {
			t.Errorf("parseExtension(%q) = %q, %q; want it unchanged", tc.url, path, ext)
		}
	}
}

// Ports: Routing/Route/RouteTest::testSetExtensions, Routing/Route/RouteTest::testGetExtensions
//
// A route's extensions come from its options and can be replaced; they are
// what the collection learns when the route is added.
func TestRouteSetExtensions(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{})
	if got := r.Extensions(); len(got) != 0 {
		t.Fatalf("Extensions = %v, want none", got)
	}
	for _, exts := range [][]string{{"xml"}, {"xml", "json", "zip"}, {}} {
		r.SetExtensions(exts)
		if got := r.Extensions(); !slices.Equal(got, exts) {
			t.Errorf("after SetExtensions(%v): %v", exts, got)
		}
	}
	r = mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{Extensions: []string{"one", "TWO"}})
	if got := r.Extensions(); !slices.Equal(got, []string{"one", "two"}) {
		t.Errorf("Extensions = %v, want [one two] (lower-cased)", got)
	}
}

// Ports: Routing/RouteBuilderTest::testExtensions, Routing/RouteBuilderTest::testExtensionsString, Routing/RouteBuilderTest::testConnectExtensions, Routing/RouteBuilderTest::testConnectExtensionsAdd
//
// A builder's extensions apply to the routes it connects afterwards; the
// routes connected before keep theirs.
func TestBuilderExtensions(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/l", nil)
	if b.SetExtensions("html") != b || !slices.Equal(b.Extensions(), []string{"html"}) {
		t.Fatalf("Extensions = %v", b.Extensions())
	}
	b.SetExtensions("json")
	first := b.Connect("/{controller}", nil, RouteOptions{})
	b.SetExtensions("xml", "json")
	second := b.Connect("/{controller}/{action}", nil, RouteOptions{})
	if !slices.Equal(first.Extensions(), []string{"json"}) || !slices.Equal(second.Extensions(), []string{"xml", "json"}) {
		t.Errorf("route extensions = %v and %v", first.Extensions(), second.Extensions())
	}

	b = NewRouteBuilder(c, "/l", nil).SetExtensions("json")
	b.AddExtensions("xml")
	b.AddExtensions("csv", "json")
	if !slices.Equal(b.Extensions(), []string{"json", "xml", "csv"}) {
		t.Errorf("after AddExtensions: %v", b.Extensions())
	}
}

// Scopes start with the extensions of the builder that opens them and may
// change their own without changing the outer scope's; the collection
// collects the extensions of every route (Router::extensions, without
// CakePHP's global default list).
func TestScopeExtensionsContained(t *testing.T) {
	c := NewRouteCollection()
	root := NewRouteBuilder(c, "/", nil).SetExtensions("json")
	root.Scope("/", nil, func(b *RouteBuilder) {
		if !slices.Equal(b.Extensions(), []string{"json"}) {
			t.Errorf("nested scope extensions = %v, want [json]", b.Extensions())
		}
		b.SetExtensions("rss")
		b.Connect("/home", nil, RouteOptions{})
	})
	root.Scope("/api", nil, func(b *RouteBuilder) {
		if !slices.Equal(b.Extensions(), []string{"json"}) {
			t.Errorf("second scope extensions = %v, want [json]", b.Extensions())
		}
		b.SetExtensions("json", "csv")
		b.Connect("/export", nil, RouteOptions{})
		b.Scope("/v1", nil, func(b *RouteBuilder) {
			if !slices.Equal(b.Extensions(), []string{"json", "csv"}) {
				t.Errorf("inner scope extensions = %v", b.Extensions())
			}
		})
	})
	if got := c.Extensions(); !slices.Equal(got, []string{"rss", "json", "csv"}) {
		t.Errorf("collection extensions = %v", got)
	}
}

// Ports: Routing/RouteCollectionTest::testParseRequestExtension, Routing/RouteCollectionTest::testSetExtensions
//
// The extension is a routing parameter, so the controller can pick a view
// by it; a route without it leaves Ext empty. The collection's list merges
// unless told to replace.
func TestCollectionExtensions(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/", nil)
	b.Connect("/foo", map[string]string{"controller": "Articles"}, RouteOptions{Extensions: []string{"json"}})
	p, err := c.Parse("/foo", "GET", nil)
	if err != nil || p.Ext != "" || p.Controller != "Articles" {
		t.Fatalf("Parse(/foo) = %+v, %v", p, err)
	}
	p, err = c.Parse("/foo.json", "GET", nil)
	if err != nil || p.Ext != "json" || p.Controller != "Articles" || p.Action != "index" {
		t.Fatalf("Parse(/foo.json) = %+v, %v", p, err)
	}

	c = NewRouteCollection()
	if len(c.Extensions()) != 0 {
		t.Fatalf("new collection has extensions %v", c.Extensions())
	}
	c.SetExtensions([]string{"json"}, true)
	c.SetExtensions([]string{"rss", "xml"}, true)
	if got := c.Extensions(); !slices.Equal(got, []string{"json", "rss", "xml"}) {
		t.Errorf("merged = %v", got)
	}
	c.SetExtensions([]string{"csv"}, false)
	if got := c.Extensions(); !slices.Equal(got, []string{"csv"}) {
		t.Errorf("replaced = %v", got)
	}
}

// Ports: Routing/RouterTest::testExtensionParsing, Routing/RouterTest::testParsingWithTrailingPeriodAndParseExtensions, Routing/RouterTest::testParsingWithTrailingPeriod
//
// Fallback routes with extensions take /posts.rss to Posts::index as rss;
// an unlisted extension is part of the controller name; an `_ext` default
// sets the extension of a route that has none in its path; a trailing
// period is never taken for an extension.
func TestExtensionParsingThroughFallbacks(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).SetExtensions("rss", "xml").Fallbacks(nil)
	for _, tc := range []struct{ path, controller, action, ext string }{
		{"/posts.rss", "posts", "index", "rss"},
		{"/posts/view/1.rss", "posts", "view", "rss"},
		{"/posts.xml", "posts", "index", "xml"},
		{"/posts.atom", "posts.atom", "index", ""},
	} {
		p, err := c.Parse(tc.path, "GET", nil)
		if err != nil || p.Controller != tc.controller || p.Action != tc.action || p.Ext != tc.ext {
			t.Errorf("Parse(%q) = %+v, %v", tc.path, p, err)
		}
	}
	if p, _ := c.Parse("/posts/view/1.rss", "GET", url.Values{"query": {"test"}}); p == nil || !slices.Equal(p.Pass, []string{"1"}) || p.Query.Get("query") != "test" {
		t.Errorf("with a query: %+v", p)
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Connect("/controller/action", map[string]string{"controller": "Controller", "action": "action", "_ext": "rss"}, RouteOptions{})
	if p, err := c.Parse("/controller/action", "GET", nil); err != nil || p.Ext != "rss" || p.Named["_ext"] != "" {
		t.Errorf("_ext default: %+v, %v", p, err)
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Connect("/{controller}/{action}/*", nil, RouteOptions{})
	for _, path := range []string{"/posts/view/something.", "/posts/view/something. . ."} {
		p, err := c.Parse(path, "GET", nil)
		want := path[len("/posts/view/"):]
		if err != nil || len(p.Pass) != 1 || p.Pass[0] != want {
			t.Errorf("Parse(%q) = %+v, %v; want pass [%q]", path, p, err, want)
		}
	}
}
