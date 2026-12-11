package routing

import (
	"strings"
	"testing"
)

// Fixed defaults, including a literal zero or a null prefix, select the same dispatch target in both directions.
//
// Ports: Routing/RouterTest::testNullPrefixInDefaults, Routing/RouterTest::testRouteParamDefaults, Routing/RouterTest::testRouteNameCasing
func TestRouterFixedDefaults(t *testing.T) {
	c, b := newBuilder("/", nil)
	for _, action := range []string{"login", "logout"} {
		b.Connect("/"+action, named("controller", "Users", "action", action, "prefix", ""), RouteOptions{})
	}
	for _, action := range []string{"login", "logout"} {
		assertURL(t, c, MatchContext{}, URLArray{Controller: "Users", Action: action}, "/"+action)
		p := mustParseURL(t, c, "/"+action)
		if p.Action != action || p.Controller != "Users" || p.Prefix != "" {
			t.Errorf("%+v", p)
		}
	}
	b.Connect("/cache/*", named("prefix", "", "plugin", "1", "controller", "0", "action", "1"), RouteOptions{})
	u := URLArray{Controller: "0", Action: "1", Plugin: "1", Pass: []string{"test"}}
	assertURL(t, c, MatchContext{}, u, "/cache/test")
	u.Plugin = ""
	for _, prefix := range []string{"", "1"} {
		u.Prefix = prefix
		_, err := c.URL(u, MatchContext{})
		requireMissingRoute(t, err)
	}
	c, b = newBuilder("/", nil)
	b.ConnectPath("/articles/{id}", "Articles::view", RouteOptions{})
	b.SetRouteClass(InflectedRouteClass).Connect("/{controller}/{action}/*", nil, RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Articles", Action: "view", Named: named("id", "10")}, "/articles/10")
}

// Positional defaults select their matching route and leave the remaining arguments in the wildcard.
//
// Ports: Routing/RouterTest::testPassedArgsOrder, Routing/RouterTest::testUrlCatchAllRoute
func TestRouterPassedArgs(t *testing.T) {
	c, b := newBuilder("/", nil)
	for _, tc := range []struct{ template, arg string }{{"/test-passed/*", "home"}, {"/test2/*", "2"}, {"/test/*", "1"}} {
		b.ConnectPath(tc.template, "Pages::display/"+tc.arg, RouteOptions{})
	}
	for _, tc := range []struct{ arg, want string }{{"1", "/test/whatever"}, {"2", "/test2/whatever"}, {"home", "/test-passed/whatever"}} {
		assertURL(t, c, MatchContext{}, URLArray{Controller: "Pages", Action: "display", Pass: []string{tc.arg, "whatever"}}, tc.want)
	}
	c, b = newBuilder("/", nil)
	b.ConnectPath("/*", "Categories::index", RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Categories", Action: "index", Pass: []string{"0"}}, "/0")
	for _, path := range []string{"/0", "0"} {
		assertParams(t, mustParseURL(t, c, "/"+strings.TrimPrefix(path, "/")), Params{Controller: "Categories", Action: "index", Pass: []string{"0"}, MatchedRoute: "/*"})
	}
}

type absoluteRoute struct{ *Route }

func (absoluteRoute) Match(URLArray, MatchContext) (string, bool) {
	return "http://example.com/posts/view/1", true
}

// The router recognizes missing destinations and preserves absolute URLs supplied by a custom route.
//
// Ports: Routing/RouterTest::testRouteExists, Routing/RouterTest::testUrlFullUrlReturnFromRoute
func TestRouterRouteExists(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/posts/{action}", named("controller", "Posts"), RouteOptions{})
	for _, tc := range []struct {
		u      URLArray
		exists bool
	}{{URLArray{Controller: "Posts", Action: "view"}, true}, {URLArray{Controller: "Users", Action: "view", Plugin: "test"}, false}} {
		if ok, err := c.RouteExists(tc.u, MatchContext{}); err != nil || ok != tc.exists {
			t.Errorf("exists(%+v) = %t, %v", tc.u, ok, err)
		}
	}
	c, b = newBuilder("/", nil)
	b.ConnectInstance(absoluteRoute{mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{})})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Posts", Action: "view", Pass: []string{"1"}}, "http://example.com/posts/view/1")
}

// URL helpers produce the same destination as direct use of the router.
//
// Ports: Routing/RouterTest::testUrlFunction, Routing/FunctionsTest::testUrl, Routing/FunctionsGlobalTest::testUrl
func TestRouterURLShortcut(t *testing.T) {
	if got := (MatchContext{}).StringURL("/", false); got != URL("/", false) {
		t.Errorf("root URL %q", got)
	}
	c, b := newBuilder("/", nil)
	b.Fallbacks(nil)
	req := routerRequest("/", "", nil).WithAttribute(RoutesAttribute, c)
	u := URLArray{Controller: "Articles"}
	got, err := URLFor(req, u)
	if err != nil {
		t.Fatal(err)
	}
	want, err := c.URL(u, MatchContext{})
	if err != nil || got != want {
		t.Errorf("shortcut %s, direct %s, %v", got, want, err)
	}
}

// Explicit prefix and controller choices override only the requested parts of the current destination.
//
// Ports: Routing/RouterTest::testUrlGenerationWithAutoPrefixes
func TestRouterAutoPrefixes(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/protected/{controller}/{action}/*", named("prefix", "Protected"), RouteOptions{})
	b.Connect("/admin/{controller}/{action}/*", named("prefix", "Admin"), RouteOptions{})
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	ctx := MatchContext{Params: &Params{Controller: "Images", Action: "index"}}
	for _, tc := range []struct{ controller, action, prefix, arg, want string }{
		{"Images", "add", "", "", "/Images/add"}, {"Images", "add", "Protected", "", "/protected/Images/add"}, {"Images", "add_protected_test", "Protected", "", "/protected/Images/add_protected_test"},
		{"", "edit", "", "1", "/Images/edit/1"}, {"", "edit", "Protected", "1", "/protected/Images/edit/1"}, {"", "protectedEdit", "Protected", "1", "/protected/Images/protectedEdit/1"}, {"", "edit", "Protected", "1", "/protected/Images/edit/1"},
		{"Others", "edit", "", "1", "/Others/edit/1"}, {"Others", "edit", "Protected", "1", "/protected/Others/edit/1"},
	} {
		u := URLArray{Controller: tc.controller, Action: tc.action, Prefix: tc.prefix}
		if tc.arg != "" {
			u.Pass = []string{tc.arg}
		}
		assertURL(t, c, ctx, u, tc.want)
	}
}

// The request prefix persists across named, wildcard and controller routes, including mounted applications.
//
// Ports: Routing/RouterTest::testUrlGenerationWithPrefix
func TestRouterPrefixContext(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.ConnectPath("/pages/*", "Pages::display", RouteOptions{})
	b.Connect("/reset/*", named("admin", "1", "controller", "Users", "action", "reset"), RouteOptions{})
	b.ConnectPath("/tests", "Tests::index", RouteOptions{})
	b.Connect("/admin/{controller}/{action}/*", named("prefix", "Admin"), RouteOptions{})
	ctx := RequestContext(routerRequest("/admin/registrations/index", "", &Params{Controller: "Registrations", Action: "index", Prefix: "Admin", Ext: "html"}))
	assertURL(t, c, ctx, URLArray{}, "/admin/registrations/index")
	c, b = newBuilder("/", nil)
	b.Connect("/admin/subscriptions/{action}/*", named("controller", "Subscribe", "prefix", "Admin"), RouteOptions{})
	b.Connect("/admin/{controller}/{action}/*", named("prefix", "Admin"), RouteOptions{})
	ctx = RequestContext(routerRequest("/admin/subscriptions/edit/1", "/magazine", &Params{Controller: "Subscribe", Action: "index", Prefix: "Admin"}))
	assertURL(t, c, ctx, URLArray{Action: "edit", Pass: []string{"1"}}, "/magazine/admin/subscriptions/edit/1")
	assertURL(t, c, ctx, URLArray{Prefix: "Admin", Controller: "Accounts", Action: "login"}, "/magazine/admin/Accounts/login")
	c, b = newBuilder("/", nil)
	b.ConnectPath("/page/*", "Admin/Pages::view", RouteOptions{})
	ctx = MatchContext{Params: &Params{Controller: "Users", Action: "index", Prefix: "Admin"}}
	assertURL(t, c, ctx, URLArray{Controller: "Pages", Action: "view", Prefix: "Admin", Pass: []string{"my-page"}}, "/page/my-page")
	for _, tc := range []struct {
		template           string
		opts               RouteOptions
		controller, action string
		pass               []string
		u                  URLArray
		want               string
	}{
		{"/admin/{controller}/{action}/*", RouteOptions{}, "Pages", "add", nil, URLArray{Controller: "Pages", Action: "add", NoPlugin: true, Named: named("id", "")}, "/admin/Pages/add"},
		{"/admin/{controller}/{action}/{id}", RouteOptions{Patterns: named("id", "[0-9]+")}, "Pages", "edit", []string{"284"}, URLArray{Controller: "Pages", Action: "edit", NoPlugin: true, Named: named("id", "284")}, "/admin/Pages/edit/284"},
		{"/admin/{controller}/{action}/*", RouteOptions{}, "Pages", "edit", nil, URLArray{Controller: "Pages", Action: "edit", NoPlugin: true, Pass: []string{"284"}}, "/admin/Pages/edit/284"},
	} {
		c, b = newBuilder("/", nil)
		b.Connect(tc.template, named("prefix", "Admin"), tc.opts)
		ctx = MatchContext{Params: &Params{Controller: tc.controller, Action: tc.action, Prefix: "Admin", Pass: tc.pass}}
		assertURL(t, c, ctx, tc.u, tc.want)
	}
	c, b = newBuilder("/", nil)
	b.ConnectPath("/admin/posts/*", "Admin/Posts::index", RouteOptions{})
	assertURL(t, c, MatchContext{Params: &Params{Controller: "Posts", Action: "index", Prefix: "Admin", Pass: []string{"284"}}}, URLArray{Pass: []string{"all"}}, "/admin/posts/all")
}

// Extensions and query strings belong to the generated link and never leak in from the current request.
//
// Ports: Routing/RouterTest::testUrlGenerationWithExtensions, Routing/RouterTest::testUrlGenerationWithExtensionInCurrentRequest, Routing/RouterTest::testUrlGenerationWithQueryStrings
func TestRouterExtensionAndQueryURLs(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{controller}", named("action", "index"), RouteOptions{})
	b.Connect("/{controller}/{action}", nil, RouteOptions{})
	for _, tc := range []struct {
		action string
		named  map[string]string
		query  []QueryParam
		want   string
	}{
		{"add", named("id", ""), nil, "/Articles/add.json"}, {"add", nil, nil, "/Articles/add.json"}, {"index", named("id", ""), nil, "/Articles.json"}, {"index", nil, []QueryParam{{"id", "testing"}}, "/Articles.json?id=testing"},
	} {
		assertURL(t, c, MatchContext{}, URLArray{NoPlugin: true, Controller: "Articles", Action: tc.action, Named: tc.named, Ext: "json", Query: tc.query}, tc.want)
	}
	c, b = newBuilder("/", nil)
	b.SetExtensions("rss").Fallbacks(InflectedRouteClass)
	ctx := MatchContext{Params: &Params{Controller: "Tasks", Action: "index", Ext: "rss"}}
	for _, tc := range []struct{ ext, path string }{{"", "/tasks/view/1"}, {"json", "/tasks/view/1.json"}} {
		assertURL(t, c, ctx, URLArray{Controller: "Tasks", Action: "view", Pass: []string{"1"}, Ext: tc.ext}, tc.path)
	}
	c, b = newBuilder("/", nil)
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	q := []QueryParam{{"var", "test"}, {"var2", "test2"}}
	for _, tc := range []struct {
		query      []QueryParam
		frag, path string
	}{{q, "", "/Posts/index/0?var=test&var2=test2"}, {nil, "", "/Posts/index/0"}, {q, "unencoded string %", "/Posts/index/0?var=test&var2=test2#unencoded string %"}} {
		assertURL(t, c, MatchContext{}, URLArray{Controller: "Posts", Pass: []string{"0"}, Query: tc.query, Fragment: tc.frag}, tc.path)
	}
}

// Qualified routes win when their parameters match and fall back when their constraints are unsatisfied.
//
// Ports: Routing/RouterTest::testUrlGenerationWithRegexQualifiedParams
func TestRouterQualifiedURLs(t *testing.T) {
	c, b := newBuilder("/", nil)
	lang := RouteOptions{Patterns: named("language", "[a-z]{3}")}
	b.ConnectPath("{language}/galleries", "Galleries::index", lang)
	b.Connect("/{language}/{admin}/{controller}/{action}/*", named("admin", "admin"), RouteOptions{Patterns: named("language", "[a-z]{3}", "admin", "admin")})
	b.Connect("/{language}/{controller}/{action}/*", nil, lang)
	for _, language := range []string{"dan", "eng"} {
		assertURL(t, c, MatchContext{}, URLArray{Controller: "Galleries", Action: "index", Named: named("admin", "", "language", language)}, "/"+language+"/galleries")
	}
	c, b = newBuilder("/", nil)
	b.ConnectPath("/{language}/pages", "Pages::index", lang)
	b.Connect("/{language}/{controller}/{action}/*", nil, lang)
	for _, tc := range []struct{ action, path string }{{"index", "/eng/pages"}, {"", "/eng/pages"}, {"add", "/eng/Pages/add"}} {
		assertURL(t, c, MatchContext{}, URLArray{Controller: "Pages", Action: tc.action, Named: named("language", "eng")}, tc.path)
	}
	for _, prefix := range []string{"/forestillinger", "/kalender"} {
		c, b = newBuilder("/", nil)
		b.ConnectPath(prefix+"/{month}/{year}/*", "Shows.Shows::calendar", RouteOptions{Patterns: named("month", "0[1-9]|1[012]", "year", "[12][0-9]{3}")})
		u := URLArray{Controller: "Shows", Plugin: "Shows", Action: "calendar", Pass: []string{"min-forestilling"}}
		if prefix == "/kalender" {
			b.ConnectPath(prefix+"/*", "Shows.Shows::calendar", RouteOptions{})
			assertURL(t, c, MatchContext{}, u, prefix+"/min-forestilling")
		}
		u.Named = named("month", "10", "year", "2007")
		assertURL(t, c, MatchContext{}, u, prefix+"/10/2007/min-forestilling")
	}
}
