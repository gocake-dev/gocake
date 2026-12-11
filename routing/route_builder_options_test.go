package routing

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/core"
)

// Short targets dispatch and reverse with the same controller, plugin and prefix as explicit defaults.
//
// Ports: Routing/RouteBuilderTest::testConnectShortString, Routing/RouteBuilderTest::testConnectShortStringPrefix, Routing/RouteBuilderTest::testConnectShortStringPlugin, Routing/RouteBuilderTest::testConnectShortStringPluginPrefix
func TestBuilderConnectPath(t *testing.T) {
	for _, tc := range []struct{ path, target, plugin, prefix, controller, action string }{
		{"/my-articles/view", "Articles::view", "", "", "Articles", "view"},
		{"/blog/articles/view", "Blog.Articles::view", "Blog", "", "Articles", "view"},
		{"/admin/bookmarks", "Admin/Bookmarks::index", "", "Admin", "Bookmarks", "index"},
		{"/admin/blog/articles/view", "Vendor/Blog.Management/Admin/Articles::view", "Vendor/Blog", "Management/Admin", "Articles", "view"},
	} {
		c, b := newBuilder("/", nil)
		b.ConnectPath(tc.path, tc.target, RouteOptions{})
		assertParams(t, mustParseURL(t, c, tc.path), Params{Controller: tc.controller, Action: tc.action, Prefix: tc.prefix, Plugin: tc.plugin, MatchedRoute: tc.path, Pass: []string{}})
		assertCollectionMatch(t, c, URLArray{Controller: tc.controller, Action: tc.action, Prefix: tc.prefix, Plugin: tc.plugin}, strings.TrimPrefix(tc.path, "/"))
	}
}

// Malformed short targets are rejected when the routes are connected.
//
// Ports: Routing/RouteBuilderTest::testConnectShortStringInvalid
func TestBuilderInvalidShortTarget(t *testing.T) {
	_, b := newBuilder("/", nil)
	defer func() {
		err, _ := recover().(error)
		if !errors.Is(err, ErrInvalidRoute) {
			t.Errorf("panic = %v", err)
		}
	}()
	b.ConnectPath("/my-articles/view", "Articles:no", RouteOptions{})
}

// An already compiled route retains its identity when registered in a scope.
//
// Ports: Routing/RouteBuilderTest::testConnectInstance
func TestBuilderConnectInstance(t *testing.T) {
	c, b := newBuilder("/l", named("prefix", "Api"))
	r := mustSpecialRoute(t, PlainRouteClass, "/{controller}", nil, RouteOptions{})
	if b.ConnectInstance(r) != r || c.Routes()[0] != r {
		t.Fatal("connected route lost its identity")
	}
}

// Fallback templates use the caller's explicit route class.
//
// Ports: Routing/RouteBuilderTest::testFallbacksWithClass
func TestBuilderExplicitFallbackClass(t *testing.T) {
	c, b := newBuilder("/api", named("prefix", "Api"))
	b.Fallbacks(InflectedRouteClass)
	all := c.Routes()
	if len(all) != 2 || all[0].Template() != "/api/{controller}" || all[1].Template() != "/api/{controller}/{action}/*" {
		t.Fatalf("fallbacks = %v", all)
	}
	if _, ok := all[0].(*InflectedRoute); !ok {
		t.Errorf("class = %T", all[0])
	}
}

// Method routes retain their method and qualified name for both supported target forms.
//
// Ports: Routing/RouteBuilderTest::testHttpMethods, Routing/RouteBuilderTest::testHttpMethodsStringTarget
func TestBuilderMethods(t *testing.T) {
	defaults := named("controller", "Bookmarks", "action", "view")
	for _, method := range []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD"} {
		for _, target := range []any{defaults, "Bookmarks::view"} {
			_, b := newBuilder("/", nil)
			r := b.SetNamePrefix("app:").Method(method, "/bookmarks/{id}", target, RouteOptions{Name: "route-name"})
			if _, ok := r.(*Route); !ok || !slices.Equal(r.Methods(), []string{method}) || r.Options().Name != "app:route-name" || r.Template() != "/bookmarks/{id}" || !maps.Equal(r.Defaults(), named("plugin", "", "controller", "Bookmarks", "action", "view")) {
				t.Errorf("%s: route %+v defaults %v", method, r, r.Defaults())
			}
		}
	}
}

// Method-specific named routes apply host, pattern and passed-argument constraints on incoming requests.
//
// Ports: Routing/RouteBuilderTest::testHttpMethodIntegration
func TestBuilderMethodIntegration(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Scope("/", nil, func(r *RouteBuilder) {
		faq := r.Method("GET", "/faq/{page}", named("controller", "Pages", "action", "faq"), RouteOptions{Name: "faq"}).(*Route)
		if _, err := faq.SetPatterns(named("page", "[a-z0-9_]+")); err != nil {
			t.Fatal(err)
		}
		faq.SetHost("docs.example.com")
		post := r.Method("POST", "/articles/{id}", named("controller", "Articles", "action", "update"), RouteOptions{Name: "article:update"}).(*Route)
		if _, err := post.SetPatterns(named("id", "[0-9]+")); err != nil {
			t.Fatal(err)
		}
		post.SetPass([]string{"id"})
	})
	all := c.Routes()
	if len(all) != 2 || len(c.Named()) != 2 || c.Named()["faq"] != all[0] || c.Named()["article:update"] != all[1] {
		t.Fatal("incorrect named routes")
	}
	mustParseURL(t, c, "http://docs.example.com/faq/things_you_know")
	p, err := parseURL(t, c, "POST", "/articles/123")
	if err != nil || !slices.Equal(p.Pass, []string{"123"}) {
		t.Fatalf("POST parsed %+v, %v", p, err)
	}
}

// A missing plugin fails explicitly and loading a plugin once disables its automatic route hook.
//
// Ports: Routing/RouteBuilderTest::testLoadPlugin, Routing/RouteBuilderTest::testLoadPluginBadPlugin
func TestBuilderLoadPlugin(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	c, b := newBuilder("/", nil)
	if err := b.LoadPlugin(plugins, "Nope"); !errors.Is(err, core.ErrMissingPlugin) {
		t.Fatalf("missing plugin error = %v", err)
	}
	p := blogPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Blog"})}
	if err := plugins.Add(p); err != nil {
		t.Fatal(err)
	}
	if err := b.LoadPlugin(plugins, "Blog"); err != nil {
		t.Fatal(err)
	}
	if len(c.Routes()) != 1 || p.IsEnabled(core.HookRoutes) {
		t.Fatal("expected one route and a disabled hook")
	}
	mustParseURL(t, c, "/blog")
}

// The builder can check a route name before defining a fallback.
//
// Ports: Routing/RouteBuilderTest::testNameExists
func TestBuilderNameExists(t *testing.T) {
	_, b := newBuilder("/l", named("prefix", "Api"))
	if b.NameExists("myRouteName") {
		t.Fatal("unexpected name")
	}
	b.Connect("myRouteUrl", named("action", "index"), RouteOptions{Name: "myRouteName"})
	if !b.NameExists("myRouteName") {
		t.Fatal("name missing after connection")
	}
}

// Nested prefixes compose controller namespaces independently of their route name prefix.
//
// Ports: Routing/RouteBuilderTest::testNestedPrefix
func TestBuilderNestedPrefix(t *testing.T) {
	_, b := newBuilder("/admin", named("prefix", "Admin"))
	res := b.Prefix("api", named("_namePrefix", "api:"), func(r *RouteBuilder) {
		if r.Path() != "/admin/api" || r.NamePrefix() != "api:" || !maps.Equal(r.Params(), named("prefix", "Admin/Api")) {
			t.Fatalf("nested builder %+v", r)
		}
	})
	if res != b {
		t.Fatal("prefix lost parent")
	}
}

// Plugin scopes inherit defaults and let callers customize the URL path independently of the plugin name.
//
// Ports: Routing/RouteBuilderTest::testPlugin, Routing/RouteBuilderTest::testPluginPathOption
func TestBuilderPlugin(t *testing.T) {
	for _, tc := range []struct {
		opts map[string]string
		path string
	}{{nil, "/b/contacts"}, {named("path", "/people"), "/b/people"}} {
		c, b := newBuilder("/b", named("key", "value"))
		res := b.Plugin("Contacts", tc.opts, func(r *RouteBuilder) {
			if r.Path() != tc.path || !maps.Equal(r.Params(), named("plugin", "Contacts", "key", "value")) {
				t.Fatalf("plugin scope %+v", r)
			}
			r.Connect("/{controller}", nil, RouteOptions{})
			if !maps.Equal(c.Routes()[0].Defaults(), named("key", "value", "plugin", "Contacts", "action", "index")) {
				t.Fatalf("defaults %v", c.Routes()[0].Defaults())
			}
		})
		if res != b {
			t.Fatal("plugin lost parent")
		}
	}
}

// Scope and plugin name prefixes accumulate until the child explicitly replaces its prefix.
//
// Ports: Routing/RouteBuilderTest::testPluginNamePrefix, Routing/RouteBuilderTest::testScopeNamePrefixes
func TestBuilderScopedNames(t *testing.T) {
	_, b := newBuilder("/b", named("key", "value"))
	for _, tc := range []struct{ parent, plugin, prefix, want string }{{"", "Contacts", "contacts.", "contacts."}, {"default.", "Blog", "blog.", "default.blog."}} {
		b.SetNamePrefix(tc.parent).Plugin(tc.plugin, named("_namePrefix", tc.prefix), func(r *RouteBuilder) {
			if r.NamePrefix() != tc.want {
				t.Errorf("prefix = %q", r.NamePrefix())
			}
		})
	}
	c, b := newBuilder("/api", nil)
	b.SetNamePrefix("api:").Scope("/v1", named("version", "1", "_namePrefix", "v1:"), func(r *RouteBuilder) {
		if r.NamePrefix() != "api:v1:" {
			t.Fatalf("prefix %s", r.NamePrefix())
		}
		r.Connect("/ping", named("controller", "Pings"), RouteOptions{Name: "ping"})
		r.SetNamePrefix("web:").Connect("/pong", named("controller", "Pongs"), RouteOptions{Name: "pong"})
	})
	if c.Named()["api:v1:ping"] == nil || c.Named()["web:pong"] == nil {
		t.Fatalf("names %v", c.Named())
	}
}

// Redirect definitions keep literal destinations, allow route classes, and return the registered instance.
//
// Ports: Routing/RouteBuilderTest::testRedirect, Routing/RouteBuilderTest::testRedirectWithCustomRouteClass
func TestBuilderRedirect(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Redirect("/p/{id}", named("controller", "Posts", "action", "view"), RouteOptions{Status: 301})
	b.Redirect("/old", "/forums", RouteOptions{Status: 301})
	r := b.Redirect("/old", "/forums", RouteOptions{})
	b.Redirect("/old", "/forums", RouteOptions{Status: 301, RedirectClass: InflectedRouteClass})
	all := c.Routes()
	if _, ok := all[0].(*RedirectRoute); !ok {
		t.Fatalf("redirect type %T", all[0])
	}
	if dest, ok := all[1].(*RedirectRoute); !ok || dest.path != "/forums" {
		t.Fatalf("literal redirect %+v", all[1])
	}
	if _, ok := r.(*RedirectRoute); !ok || all[2] != r {
		t.Fatal("redirect lost identity")
	}
	if _, ok := all[3].(*InflectedRoute); !ok {
		t.Fatalf("custom redirect type %T", all[3])
	}
}

// Resource edit links honor the enclosing scope and its extensions.
//
// Ports: Routing/RouteBuilderTest::testResourcesInScope, Routing/RouterTest::testResourcesInScope
func TestBuilderResourcesInScope(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Scope("/api", named("prefix", "Api"), func(r *RouteBuilder) { r.SetExtensions("json").Resources("Articles", ResourceOptions{}, nil) })
	for _, tc := range []struct{ ext, path string }{{"", "/api/articles/99"}, {"json", "/api/articles/99.json"}} {
		assertURL(t, c, MatchContext{}, URLArray{Controller: "Articles", Prefix: "Api", Action: "edit", Methods: []string{"PUT"}, Ext: tc.ext, Named: named("id", "99")}, tc.path)
	}
}

// A missing scope callback reports a route-definition error at startup.
//
// Ports: Routing/RouteBuilderTest::testScopeException
func TestBuilderScopeNeedsCallback(t *testing.T) {
	_, b := newBuilder("/api", named("prefix", "Api"))
	defer func() {
		msg, _ := recover().(string)
		if !strings.Contains(msg, "Need a valid Closure to connect routes.") {
			t.Errorf("panic = %q", msg)
		}
	}()
	b.Scope("/v1", nil, nil)
}

// Scope defaults survive nesting while a route or child scope can override its own options.
//
// Ports: Routing/RouteBuilderTest::testSetOptions, Routing/RouteBuilderTest::testSetOptionsMultiple, Routing/RouteBuilderTest::testSetOptionsOverride, Routing/RouteBuilderTest::testSetOptionsInheritance, Routing/RouteBuilderTest::testSetOptionsInheritanceOverride
func TestBuilderOptionInheritance(t *testing.T) {
	_, b := newBuilder("/", nil)
	b.SetOptions(RouteOptions{Host: "example.com", Extensions: []string{"json"}, Persist: []string{"lang"}})
	r := b.Connect("/{controller}/{action}", nil, RouteOptions{})
	if o := r.Options(); o.Host != "example.com" || !slices.Equal(o.Extensions, []string{"json"}) || !slices.Equal(o.Persist, []string{"lang"}) {
		t.Errorf("options %+v", o)
	}
	b.SetOptions(RouteOptions{Host: "example.com"})
	check := func(r RouteParser, host string) {
		t.Helper()
		if r.Options().Host != host {
			t.Errorf("%s host %q, want %q", r.Template(), r.Options().Host, host)
		}
	}
	check(b.Connect("/{controller}", named("action", "index"), RouteOptions{}), "example.com")
	check(b.ConnectPath("/admin", "Admin::index", RouteOptions{Host: "admin.example.com"}), "admin.example.com")
	check(b.ConnectPath("/user", "Users::index", RouteOptions{}), "example.com")
	b.Scope("/api", nil, func(r *RouteBuilder) {
		check(r.ConnectPath("/users", "Users::index", RouteOptions{}), "example.com")
		check(r.SetOptions(RouteOptions{Host: "api.example.com"}).ConnectPath("/users", "Users::index", RouteOptions{}), "api.example.com")
	})
	check(b.ConnectPath("/pages", "Pages::index", RouteOptions{}), "example.com")
}

// Scoped options apply to method routes and coexist with plugin and prefix dispatch defaults.
//
// Ports: Routing/RouteBuilderTest::testSetOptionsMethodRoutes, Routing/RouteBuilderTest::testSetOptionsWithPlugin, Routing/RouteBuilderTest::testSetOptionsWithPrefix
func TestBuilderScopedOptions(t *testing.T) {
	_, b := newBuilder("/", nil)
	b.SetOptions(RouteOptions{Host: "api.example.com"})
	for _, tc := range []struct{ method, action string }{{"GET", "index"}, {"POST", "add"}} {
		r := b.Method(tc.method, "/posts", named("controller", "Posts", "action", tc.action), RouteOptions{})
		if r.Options().Host != "api.example.com" {
			t.Errorf("%s host %s", tc.method, r.Options().Host)
		}
	}
	for _, tc := range []struct {
		scope           func(string, map[string]string, func(*RouteBuilder)) *RouteBuilder
		key, name, host string
	}{
		{b.Plugin, "plugin", "MyPlugin", "plugin.example.com"}, {b.Prefix, "prefix", "Admin", "admin.example.com"},
	} {
		tc.scope(tc.name, nil, func(r *RouteBuilder) {
			route := r.SetOptions(RouteOptions{Host: tc.host}).ConnectPath("/dashboard", "Dashboard::index", RouteOptions{})
			if route.Options().Host != tc.host || route.Defaults()[tc.key] != tc.name {
				t.Errorf("scoped route %v, %v", route.Options(), route.Defaults())
			}
		})
	}
}
