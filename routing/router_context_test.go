package routing

import (
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// URL generation uses the application's base directory unless explicitly disabled.
//
// Ports: Routing/RouterTest::testBaseUrlWithBasePath, Routing/RouterTest::testBaseUrlWithBasePathArrayUrl, Routing/RouterTest::testRemoveBase, Routing/RouterTest::testSetRequestContextCakePHP
func TestRouterBaseDirectory(t *testing.T) {
	setFullBase(t, "http://example.com")
	ctx := MatchContext{Base: "/cakephp"}
	if got := ctx.StringURL("/tasks", true); got != "http://example.com/cakephp/tasks" {
		t.Errorf("URL = %s", got)
	}
	c, b := newBuilder("/", nil)
	b.Scope("/", nil, func(r *RouteBuilder) { r.Method("GET", "/{controller}", named("action", "index"), RouteOptions{}) })
	u := URLArray{Controller: "Tasks", Action: "index", Methods: []string{"GET"}, Full: true}
	assertURL(t, c, ctx, u, "http://example.com/cakephp/Tasks")
	u.NoBase = true
	assertURL(t, c, ctx, u, "http://example.com/Tasks")
	c, b = newBuilder("/", nil)
	b.Connect("/{controller}/{action}", nil, RouteOptions{})
	ctx = RequestContext(routerRequest("/", "/base", &Params{Controller: "Controller", Action: "index"}))
	u = URLArray{Controller: "MyController", Action: "myAction"}
	assertURL(t, c, ctx, u, "/base/MyController/myAction")
	u.NoBase = true
	assertURL(t, c, ctx, u, "/MyController/myAction")
	c, b = newBuilder("/", nil)
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	ctx = RequestContext(routerRequest("/articles/view/1", "/subdir", nil))
	setFullBase(t, "http://localhost")
	u = URLArray{Controller: "Things", Action: "add"}
	assertURL(t, c, ctx, u, "/subdir/Things/add")
	u.Full = true
	assertURL(t, c, ctx, u, "http://localhost/subdir/Things/add")
	if got := ctx.StringURL("/pages/home", false); got != "/subdir/pages/home" {
		t.Errorf("URL = %s", got)
	}
}

// Current, literal and reverse-routed URLs share the request base directory.
//
// Ports: Routing/RouterTest::testCurrentUrlWithBasePath, Routing/RouterTest::testUrlGenerationWithBasePath, Routing/RouterTest::testGetRequest
func TestRouterCurrentURL(t *testing.T) {
	setFullBase(t, "http://example.com")
	for _, path := range []string{"/", "/posts"} {
		req := routerRequest(path, "", nil)
		if RequestContext(req).Request != req {
			t.Fatalf("request identity lost for %s", path)
		}
	}
	ctx := RequestContext(routerRequest("/cakephp/pages/view/1", "", &Params{Controller: "Pages", Action: "view", Pass: []string{"1"}}))
	for _, tc := range []struct {
		full bool
		want string
	}{{true, "http://example.com/cakephp/pages/view/1"}, {false, "/cakephp/pages/view/1"}} {
		if got := ctx.StringURL("", tc.full); got != tc.want {
			t.Errorf("current = %s", got)
		}
	}
	c, b := newBuilder("/", nil)
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	ctx = RequestContext(routerRequest("/subscribe", "/magazine", &Params{Controller: "Subscribe", Action: "index"}))
	for _, tc := range []struct{ in, out string }{{"", "/magazine/subscribe"}, {"/", "/magazine/"}, {"/articles/", "/magazine/articles/"}, {"/articles::index", "/magazine/articles::index"}, {"/articles/view", "/magazine/articles/view"}} {
		if got := ctx.StringURL(tc.in, false); got != tc.out {
			t.Errorf("%q = %s", tc.in, got)
		}
	}
	assertURL(t, c, ctx, URLArray{}, "/magazine/subscribe")
	assertURL(t, c, ctx, URLArray{Controller: "Articles", Action: "view", Pass: []string{"1"}}, "/magazine/Articles/view/1")
}

// Absolute URLs honor scheme overrides while using the configured public host.
//
// Ports: Routing/RouterTest::testGenerationWithHttpsOption, Routing/RouterTest::testGenerateWithHttpsInHttps, Routing/RouterTest::testUrlGenerationHostOptionRequestContext
func TestRouterTransportContext(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	for _, tc := range []struct{ base, in string }{{"http://app.test", "http://localhost/images/index"}, {"https://app.test", "https://app.test/images/index"}} {
		setFullBase(t, tc.base)
		ctx := RequestContext(routerRequest(tc.in, "", &Params{Controller: "Images", Action: "index"}))
		for _, secure := range []bool{false, true} {
			scheme := "http"
			if secure {
				scheme = "https"
			}
			assertURL(t, c, ctx, URLArray{HTTPS: &secure}, scheme+"://app.test/Images/index")
		}
	}
	setFullBase(t, "http://foo.example.com")
	c, b = newBuilder("/", nil)
	b.Connect("/fallback", named("controller", "Articles"), RouteOptions{Host: "*.example.com"})
	ctx := RequestContext(routerRequest("http://foo.example.com/articles/view/1", "/subdir", nil))
	for _, full := range []bool{false, true} {
		assertURL(t, c, ctx, URLArray{Controller: "Articles", Action: "index", Full: full}, "http://foo.example.com/subdir/fallback")
	}
}

// Canonical URLs strip the request base and normalize local separators while preserving absolute URL spelling.
//
// Ports: Routing/RouterTest::testUrlNormalization
func TestRouterContextNormalization(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{controller}/{action}", nil, RouteOptions{})
	for _, tc := range []struct {
		base   string
		target any
		want   string
	}{
		{"", "/users/logout/", "/users/logout"}, {"", "//users//logout//", "/users/logout"}, {"", "users/logout", "/users/logout"},
		{"", URLArray{Controller: "Accounts", Action: "logout"}, "/Accounts/logout"}, {"", "/", "/"}, {"", "http://google.com/", "http://google.com/"}, {"", "http://google.com//", "http://google.com//"},
		{"", "/users/login/scope://foo", "/users/login/scope:/foo"}, {"", "/recipe/recipes/add", "/recipe/recipes/add"},
		{"/us", "/us/users/logout/", "/users/logout"}, {"/cake_12", "/cake_12/users/logout/", "/users/logout"}, {"", "users/login", "/users/login"},
		{"beer", "beer/admin/beers_tags/add", "/admin/beers_tags/add"}, {"beer", "/admin/beers_tags/add", "/admin/beers_tags/add"},
	} {
		got, err := c.NormalizeURL(tc.target, MatchContext{Base: tc.base})
		if err != nil || got != tc.want {
			t.Errorf("%v = %s, %v", tc.target, got, err)
		}
	}
}

// Filters can use request parameters and compose changes in registration order.
//
// Ports: Routing/RouterTest::testUrlGenerationWithUrlFilter
func TestRouterURLFilters(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{lang}/{controller}/{action}/*", nil, RouteOptions{})
	calls := 0
	c.AddURLFilter(func(u URLArray, req *cakehttp.ServerRequest) (URLArray, error) {
		calls++
		p, _ := RequestParams(req)
		u.Named = named("lang", p.Named["lang"])
		return u, nil
	})
	c.AddURLFilter(func(u URLArray, _ *cakehttp.ServerRequest) (URLArray, error) {
		calls++
		u.Pass = append(u.Pass, "1234")
		return u, nil
	})
	ctx := RequestContext(routerRequest("/", "", &Params{Controller: "Posts", Action: "index", Named: named("lang", "en")}))
	assertURL(t, c, ctx, URLArray{Controller: "Tasks", Action: "edit"}, "/en/Tasks/edit/1234")
	if calls != 2 {
		t.Errorf("calls = %d", calls)
	}
}

// A failed filter identifies its source location and preserves its error for callers.
//
// Ports: Routing/RouterTest::testUrlGenerationWithUrlFilterFailureClosure, Routing/RouterTest::testUrlGenerationWithUrlFilterFailureMethod
func TestRouterURLFilterError(t *testing.T) {
	loc := regexp.MustCompile(`URL filter defined in .*router_context_test\.go on line [0-9]+ could not be applied\. The filter failed with: `)
	for _, message := range []string{"nope", ""} {
		c, b := newBuilder("/", nil)
		b.Connect("/{lang}/{controller}/{action}/*", nil, RouteOptions{})
		cause := errors.New(message)
		c.AddURLFilter(func(URLArray, *cakehttp.ServerRequest) (URLArray, error) { return URLArray{}, cause })
		_, err := c.URL(URLArray{Controller: "Posts", Action: "index", Named: named("lang", "en")}, RequestContext(routerRequest("/", "", &Params{Controller: "Posts", Action: "index", Named: named("lang", "en")})))
		if !errors.Is(err, cause) || !loc.MatchString(err.Error()) || !strings.HasSuffix(err.Error(), message) {
			t.Errorf("filter error = %v", err)
		}
	}
}
