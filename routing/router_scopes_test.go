package routing

import (
	"maps"
	"slices"
	"testing"
)

// New builders share their collection but capture route class and extension defaults when created.
//
// Ports: Routing/RouterTest::testCreateRouteBuilder, Routing/RouterTest::testGetRouteCollection, Routing/RouterTest::testDefaultRouteClass
func TestRouterBuilderDefaults(t *testing.T) {
	c := NewRouteCollection()
	if len(c.Routes()) != 0 || c.CreateRouteBuilder("/api").Path() != "/api" {
		t.Fatal("unexpected initial routes or scope")
	}
	b := c.CreateRouteBuilder("/").SetRouteClass(InflectedRouteClass).SetExtensions("json")
	if !slices.Equal(b.Extensions(), []string{"json"}) {
		t.Fatalf("extensions %v", b.Extensions())
	}
	c.CreateRouteBuilder("/").Connect("/{controller}", named("action", "index"), RouteOptions{})
	index := URLArray{Controller: "FooBar", Action: "index"}
	assertURL(t, c, MatchContext{}, index, "/FooBar")
	c.SetDefaultRouteClass(DashedRouteClass)
	c.CreateRouteBuilder("/").Connect("/cake/{controller}", named("action", "cake"), RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "FooBar", Action: "cake"}, "/cake/foo-bar")
	assertURL(t, c, MatchContext{}, index, "/FooBar")
	c = NewRouteCollection()
	c.SetDefaultRouteClass(DashedRouteClass)
	c.CreateRouteBuilder("/").Fallbacks(nil)
	assertURL(t, c, MatchContext{}, index, "/foo-bar")
}

// Scope metadata is inherited without turning a route name prefix into a dispatch parameter.
//
// Ports: Routing/RouterTest::testScope, Routing/RouterTest::testScopeNamePrefix, Routing/RouterTest::testScopeOptions
func TestRouterScopeMetadata(t *testing.T) {
	for _, prefix := range []string{"", "path:"} {
		c, b := newBuilder("/", nil)
		b.SetRouteClass(InflectedRouteClass).SetExtensions("json")
		b.Scope("/path", named("param", "value", "_namePrefix", prefix), func(r *RouteBuilder) {
			if r.Path() != "/path" || !maps.Equal(r.Params(), named("param", "value")) || r.NamePrefix() != prefix || !slices.Equal(r.Extensions(), []string{"json"}) {
				t.Fatalf("unexpected scope %+v", r)
			}
			r.Connect("/articles", named("controller", "Articles"), RouteOptions{})
		})
		if _, ok := c.Routes()[0].(*InflectedRoute); !ok {
			t.Errorf("inherited class %T", c.Routes()[0])
		}
	}
}

// Plugin and prefix builders keep their dispatch namespace when callers customize paths and names.
//
// Ports: Routing/RouterTest::testPlugin, Routing/RouterTest::testPluginOptions, Routing/RouterTest::testPrefix, Routing/RouterTest::testPrefixOptions
func TestRouterPluginPrefixOptions(t *testing.T) {
	_, b := newBuilder("/", nil)
	for _, tc := range []struct {
		scope              func(string, map[string]string, func(*RouteBuilder)) *RouteBuilder
		name, path, prefix string
		opts, want         map[string]string
	}{
		{b.Plugin, "DebugKit", "/debug-kit", "", nil, named("plugin", "DebugKit")},
		{b.Plugin, "DebugKit", "/debugger", "", named("path", "/debugger"), named("plugin", "DebugKit")},
		{b.Plugin, "Contacts", "/contacts", "contacts:", named("_namePrefix", "contacts:"), named("plugin", "Contacts")},
		{b.Prefix, "admin", "/admin", "", nil, named("prefix", "Admin")},
		{b.Prefix, "admin", "/admin", "admin:", named("_namePrefix", "admin:"), named("prefix", "Admin")},
		{b.Prefix, "admin", "/admin", "", named("param", "value"), named("prefix", "Admin", "param", "value")},
		{b.Prefix, "CustomPath", "/custom-path", "", named("path", "/custom-path"), named("prefix", "CustomPath")},
	} {
		tc.scope(tc.name, tc.opts, func(r *RouteBuilder) {
			if r.Path() != tc.path || r.NamePrefix() != tc.prefix || !maps.Equal(r.Params(), tc.want) {
				t.Errorf("%s unexpected scope %+v", tc.name, r)
			}
		})
	}
}

// Extension defaults apply to new builders and child overrides stay local to their scope.
//
// Ports: Routing/RouterTest::testSetExtensions, Routing/RouterTest::testExtensionsWithScopedRoutes, Routing/RouterTest::testScopeExtensionsContained
func TestRouterScopedExtensions(t *testing.T) {
	c := NewRouteCollection()
	c.SetDefaultExtensions([]string{"rss"}, false)
	if !slices.Contains(c.RouterExtensions(), "rss") {
		t.Fatal("missing default extension")
	}
	c.CreateRouteBuilder("/").Fallbacks(nil)
	for _, tc := range []struct{ path, ext string }{{"/posts.rss", "rss"}, {"/posts.xml", ""}} {
		if p := mustParseURL(t, c, tc.path); p.Ext != tc.ext {
			t.Errorf("%s: %+v", tc.path, p)
		}
	}
	c.SetDefaultExtensions([]string{"xml"}, true)
	c = NewRouteCollection()
	c.SetDefaultExtensions([]string{"json"}, false)
	check := func(got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("extensions %v, want %v", got, want)
		}
	}
	b := c.CreateRouteBuilder("/")
	b.Scope("/", nil, func(r *RouteBuilder) {
		check(r.Extensions(), "json")
		r.SetExtensions("rss")
		check(r.Extensions(), "rss")
		r.ConnectPath("/home", "Pages::index", RouteOptions{})
	})
	check(c.RouterExtensions(), "json", "rss")
	b.Scope("/api", nil, func(r *RouteBuilder) {
		check(r.Extensions(), "json")
		r.SetExtensions("json", "csv")
		r.Connect("/export", nil, RouteOptions{})
		r.Scope("/v1", nil, func(n *RouteBuilder) { check(n.Extensions(), "json", "csv") })
	})
	check(c.RouterExtensions(), "json", "rss", "csv")
	c = NewRouteCollection()
	c.SetDefaultExtensions([]string{"json"}, false)
	c.CreateRouteBuilder("/").Scope("/", nil, func(r *RouteBuilder) {
		r.SetExtensions("rss").ConnectPath("/", "Pages::index", RouteOptions{})
		r.Scope("/api", nil, func(n *RouteBuilder) { n.SetExtensions("xml").ConnectPath("/docs", "ApiDocs::index", RouteOptions{}) })
	})
	check(c.RouterExtensions(), "json", "rss", "xml")
}

// Prefixed routes generate URLs for nested namespaces, plugins and explicit changes of prefix.
//
// Ports: Routing/RouterTest::testUrlGenerationMultiplePrefixes, Routing/RouterTest::testUrlGenerationPrefixedPlugin, Routing/RouterTest::testPrefixOverride, Routing/RouterTest::testUrlWritingWithPrefixesAndCustomRoutes
func TestRouterNestedPrefixURLs(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Prefix("admin", nil, func(r *RouteBuilder) {
		r.Prefix("backoffice", nil, func(n *RouteBuilder) { n.Fallbacks(InflectedRouteClass) })
		r.Plugin("MyPlugin", nil, func(n *RouteBuilder) { n.Fallbacks(InflectedRouteClass) })
	})
	assertURL(t, c, MatchContext{}, URLArray{Prefix: "Admin/Backoffice", Controller: "Dashboards", Action: "home"}, "/admin/backoffice/dashboards/home")
	assertURL(t, c, MatchContext{}, URLArray{Prefix: "Admin", Plugin: "MyPlugin", Controller: "Forms", Action: "edit", Pass: []string{"2"}}, "/admin/my-plugin/forms/edit/2")
	c, b = newBuilder("/", nil)
	b.Connect("/admin/{controller}/{action}", named("prefix", "Admin"), RouteOptions{})
	b.Connect("/protected/{controller}/{action}", named("prefix", "Protected"), RouteOptions{})
	for _, tc := range []struct{ from, to, path string }{{"Protected", "Admin", "/admin/Images/add"}, {"Admin", "Protected", "/protected/Images/add"}} {
		assertURL(t, c, MatchContext{Params: &Params{Controller: "Images", Prefix: tc.from, Action: "index"}}, URLArray{Controller: "Images", Action: "add", Prefix: tc.to}, tc.path)
	}
	c, b = newBuilder("/", nil)
	b.ConnectPath("/admin/login", "Admin/Users::login", RouteOptions{})
	for range 2 {
		assertURL(t, c, MatchContext{Params: &Params{Controller: "Posts", Action: "index", Prefix: "Admin"}}, URLArray{Controller: "Users", Action: "login"}, "/admin/login")
	}
}

// Resource URLs select distinct operations at the same path by HTTP method.
//
// Ports: Routing/RouterTest::testGenerateUrlResourceRoute, Routing/RouterTest::testMultipleResourceRoute
func TestRouterResourceMethods(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Scope("/", nil, func(r *RouteBuilder) { r.Resources("Posts", ResourceOptions{}, nil) })
	for _, tc := range []struct {
		action, method, path string
		id                   bool
	}{{"index", "GET", "/posts", false}, {"view", "GET", "/posts/10", true}, {"add", "POST", "/posts", false}, {"edit", "PUT", "/posts/10", true}, {"delete", "DELETE", "/posts/10", true}, {"edit", "PATCH", "/posts/10", true}} {
		u := URLArray{Controller: "Posts", Action: tc.action, Methods: []string{tc.method}}
		if tc.id {
			u.Named = named("id", "10")
		}
		assertURL(t, c, MatchContext{}, u, tc.path)
	}
	c, b = newBuilder("/", nil)
	methods := []string{"GET", "POST"}
	b.Connect("/{controller}", named("action", "index"), RouteOptions{Methods: methods})
	for _, method := range methods {
		p, err := parseURL(t, c, method, "/Posts")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(p.Route.Methods(), methods) {
			t.Errorf("methods %v", p.Route.Methods())
		}
		assertParams(t, p, Params{Controller: "Posts", Action: "index", Pass: []string{}, MatchedRoute: "/{controller}"})
	}
}
