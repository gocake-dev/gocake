package routing

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

func requireMissingRoute(t *testing.T, err error) {
	t.Helper()
	var missing *MissingRouteError
	if !errors.As(err, &missing) {
		t.Fatalf("expected missing route, got %v", err)
	}
}

// A static home route supplies its default argument while the pages wildcard reads the requested page.
//
// Ports: Routing/RouterTest::testPagesUrlParsing, Routing/RouterTest::testParseError
func TestRouterPagesDispatch(t *testing.T) {
	for _, tc := range []struct {
		home, wild           bool
		path, template, page string
	}{
		{true, true, "/", "/", "home"}, {true, true, "/pages/home/", "/pages/*", "home"}, {true, false, "/", "/", "home"}, {false, true, "/pages/contact/", "/pages/*", "contact"},
	} {
		c, b := newBuilder("/", nil)
		if tc.home {
			b.ConnectPath("/", "Pages::display/home", RouteOptions{})
		} else {
			b.ConnectPath("/", "Posts::index", RouteOptions{})
		}
		if tc.wild {
			b.ConnectPath("/pages/*", "Pages::display", RouteOptions{})
		}
		assertParams(t, mustParseURL(t, c, tc.path), Params{Controller: "Pages", Action: "display", Pass: []string{tc.page}, MatchedRoute: tc.template})
		_, err := parseURL(t, c, "GET", "/nope")
		requireMissingRoute(t, err)
	}
}

// Request parsing returns the selected concrete route's dispatch parameters, captures and arguments.
//
// Ports: Routing/RouterTest::testParseRequest, Routing/RouterTest::testUsingCustomRouteClass, Routing/RouterTest::testUuidRoutes
func TestRouterRequestDispatch(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/articles/{action}/*", named("controller", "Articles"), RouteOptions{})
	assertParams(t, mustParseURL(t, c, "/articles/view/1"), Params{Controller: "Articles", Action: "view", Pass: []string{"1"}, MatchedRoute: "/articles/{action}/*"})
	b.SetRouteClass(PluginShortRouteClass).Connect("/{slug}", named("plugin", "TestPlugin", "action", "index"), RouteOptions{Patterns: named("slug", "[a-z_-]+")})
	assertParams(t, mustParseURL(t, c, "/the-best"), Params{Controller: "TestPlugin", Plugin: "TestPlugin", Action: "index", Named: named("slug", "the-best"), Pass: []string{}, MatchedRoute: "/{slug}"})
	const id = "4795d601-19c8-49a6-930e-06a8b01d17b7"
	b.SetRouteClass(PlainRouteClass).ConnectPath("/subjects/add/{category_id}", "Subjects::add", RouteOptions{Patterns: named("category_id", `\w{8}-\w{4}-\w{4}-\w{4}-\w{12}`)})
	assertParams(t, mustParseURL(t, c, "/subjects/add/"+id), Params{Controller: "Subjects", Action: "add", Named: named("category_id", id), Pass: []string{}, MatchedRoute: "/subjects/add/{category_id}"})
}

// Action constraints reject the same invalid names on incoming requests and generated links.
//
// Ports: Routing/RouterTest::testPatternOnAction, Routing/RouterTest::testParsingWithPatternOnAction, Routing/RouterTest::testUrlPatternOnAction
func TestRouterActionPattern(t *testing.T) {
	const template = "/blog/{action}/*"
	defaults := named("controller", "BlogPosts")
	opts := RouteOptions{Patterns: named("action", "other|actions")}
	r := mustRoute(t, template, defaults, opts)
	good, bad := URLArray{Controller: "BlogPosts", Action: "actions"}, URLArray{Controller: "BlogPosts", Action: "foo"}
	assertMatchCases(t, r, m(good, "/blog/actions/"), m(bad, noMatch))
	want := Params{Controller: "BlogPosts", Action: "other", Pass: []string{}, MatchedRoute: template}
	p, err := ParseRouteRequest(r, routerRequest("/blog/other", "", nil))
	if err != nil {
		t.Fatal(err)
	}
	assertParams(t, p, want)
	if p, err := ParseRouteRequest(r, routerRequest("/blog/foobar", "", nil)); err != nil || p != nil {
		t.Fatalf("invalid action: %+v, %v", p, err)
	}
	c, b := newBuilder("/", nil)
	b.Connect(template, defaults, opts)
	assertParams(t, mustParseURL(t, c, "/blog/other"), want)
	_, err = parseURL(t, c, "GET", "/blog/foobar")
	requireMissingRoute(t, err)
	assertURL(t, c, MatchContext{}, good, "/blog/actions")
	_, err = c.URL(bad, MatchContext{})
	requireMissingRoute(t, err)
}

// Required locale patterns match named segments and require an explicit locale on reverse routing.
//
// Ports: Routing/RouterTest::testRegexRouteMatching, Routing/RouterTest::testRegexRouteMatchUrl
func TestRouterLocalePattern(t *testing.T) {
	c, b := newBuilder("/", nil)
	template := "/{locale}/{controller}/{action}/*"
	b.Connect(template, nil, RouteOptions{Patterns: named("locale", "dan|eng")})
	assertParams(t, mustParseURL(t, c, "/eng/Test/testAction"), Params{Controller: "Test", Action: "testAction", Named: named("locale", "eng"), Pass: []string{}, MatchedRoute: template})
	ctx := MatchContext{Params: &Params{Controller: "Test", Action: "index"}}
	assertURL(t, c, ctx, URLArray{Action: "testAnotherAction", Named: named("locale", "eng")}, "/eng/Test/testAnotherAction")
	_, err := c.URL(URLArray{Action: "testAnotherAction"}, ctx)
	requireMissingRoute(t, err)
}

// Literal namespace paths accept a trailing slash and reverse with the current request base.
//
// Ports: Routing/RouterTest::testParsingWithLiteralPrefixes
func TestRouterLiteralPrefix(t *testing.T) {
	ctx := MatchContext{Base: "/base", Params: &Params{Controller: "Controller", Action: "index"}}
	c, b := newBuilder("/", nil)
	admin := named("prefix", "Admin")
	b.Connect("/admin/{controller}", admin, RouteOptions{})
	b.Connect("/admin/{controller}/{action}/*", admin, RouteOptions{})
	for _, path := range []string{"/admin/Posts/", "/admin/Posts"} {
		assertParams(t, mustParseURL(t, c, path), Params{Controller: "Posts", Action: "index", Prefix: "Admin", Pass: []string{}, MatchedRoute: "/admin/{controller}"})
	}
	assertURL(t, c, ctx, URLArray{Prefix: "Admin", Controller: "Posts"}, "/base/admin/Posts")
	c, b = newBuilder("/", nil)
	for _, template := range []string{"/members/{controller}", "/members/{controller}/{action}", "/members/{controller}/{action}/*"} {
		b.Connect(template, named("prefix", "Members"), RouteOptions{})
	}
	assertParams(t, mustParseURL(t, c, "/members/Posts/index"), Params{Controller: "Posts", Action: "index", Prefix: "Members", Pass: []string{}, MatchedRoute: "/members/{controller}/{action}"})
	assertURL(t, c, ctx, URLArray{Prefix: "Members", Controller: "Accounts", Action: "add"}, "/base/members/Accounts/add")
}

// Optional placeholders preserve parse and generation symmetry with and without their segment.
//
// Ports: Routing/RouterTest::testRouteSymmetry
func TestRouterOptionalSymmetry(t *testing.T) {
	template := "/{extra}/page/{slug}/*"
	for _, tc := range []struct{ extra, path string }{{"some_extra", "/some_extra/page/this_is_the_slug"}, {"", "/page/this_is_the_slug"}} {
		d := named("controller", "Pages", "action", "view", "extra", "")
		patterns := named("extra", "[a-z1-9_]*", "slug", "[a-z1-9_]+", "action", "view")
		c, b := newBuilder("/", nil)
		b.Connect(template, d, RouteOptions{Patterns: patterns})
		values := named("slug", "this_is_the_slug", "extra", tc.extra)
		assertParams(t, mustParseURL(t, c, tc.path), Params{Controller: "Pages", Action: "view", Pass: []string{}, MatchedRoute: template, Named: values})
		c, b = newBuilder("/", nil)
		delete(patterns, "action")
		b.Connect(template, d, RouteOptions{Patterns: patterns})
		assertURL(t, c, MatchContext{}, URLArray{Controller: "Pages", Action: "view", NoPlugin: true, Named: values}, tc.path)
	}
}

// Named captures, literal punctuation, query strings and wildcard arguments retain their values and order.
//
// Ports: Routing/RouterTest::testUrlParsing
func TestRouterURLParsing(t *testing.T) {
	date := named("year", "[12][0-9]{3}", "month", "0[1-9]|1[012]", "day", "0[1-9]|[12][0-9]|3[01]")
	ymd := named("year", "2007", "month", "08", "day", "01")
	post := named("controller", "Posts", "action", "view")
	slug := "sample-post-title"
	uuid := "47fc97a9-019c-41d1-a058-1fa3cbdd56cb"
	args := []string{"title-of-post-here"}
	pass := []string{"id", "url_title"}
	for _, tc := range []struct {
		template, path     string
		defaults, patterns map[string]string
		passKeys           []string
		want               Params
	}{
		{"/posts/{value}/{somevalue}/{othervalue}/*", "/posts/2007/08/01/title-of-post-here", post, nil, nil, Params{Controller: "Posts", Action: "view", Named: named("value", "2007", "somevalue", "08", "othervalue", "01"), Pass: args}},
		{"/posts/{year}/{month}/{day}/*", "/posts/2007/08/01/title-of-post-here", post, date, nil, Params{Controller: "Posts", Action: "view", Named: ymd, Pass: args}},
		{"/posts/{day}/{year}/{month}/*", "/posts/01/2007/08/title-of-post-here", post, date, nil, Params{Controller: "Posts", Action: "view", Named: ymd, Pass: args}},
		{"/posts/{month}/{day}/{year}/*", "/posts/08/01/2007/title-of-post-here", post, date, nil, Params{Controller: "Posts", Action: "view", Named: ymd, Pass: args}},
		{"/posts/{year}/{month}/{day}/*", "/posts/2007/08/01/title-of-post-here", post, nil, nil, Params{Controller: "Posts", Action: "view", Named: ymd, Pass: args}},
		{"/page/*", "/page/my-page", named("controller", "Test"), nil, nil, Params{Controller: "Test", Action: "index", Pass: []string{"my-page"}}},
		{"/{language}/contact", "/eng/contact", named("language", "eng", "plugin", "Contact", "controller", "Contact", "action", "index"), named("language", "[a-z]{3}"), nil, Params{Controller: "Contact", Plugin: "Contact", Action: "index", Named: named("language", "eng"), Pass: []string{}}},
		{"/forestillinger/{month}/{year}/*", "/forestillinger/10/2007/min-forestilling", named("plugin", "Shows", "controller", "Shows", "action", "calendar"), named("month", "0[1-9]|1[012]", "year", "[12][0-9]{3}"), nil, Params{Plugin: "Shows", Controller: "Shows", Action: "calendar", Named: named("month", "10", "year", "2007"), Pass: []string{"min-forestilling"}}},
		{"/Posts/{id}:{url_title}", "/Posts/5:" + slug, post, named("id", `[\d]+`), pass, Params{Controller: "Posts", Action: "view", Named: named("id", "5", "url_title", slug), Pass: []string{"5", slug}}},
		{"/Posts/{id}:{url_title}/*", "/Posts/5:" + slug + "/other/params/4", post, named("id", `[\d]+`), pass, Params{Controller: "Posts", Action: "view", Named: named("id", "5", "url_title", slug), Pass: []string{"5", slug, "other", "params", "4"}}},
		{"/posts/view/*", "/posts/view/10?id=123&tab=abc", post, nil, nil, Params{Controller: "Posts", Action: "view", Pass: []string{"10"}, Query: url.Values{"id": {"123"}, "tab": {"abc"}}}},
		{"/posts/{url_title}-(uuid:{id})", "/posts/" + slug + "-(uuid:" + uuid + ")", post, named("id", UUIDPattern), pass, Params{Controller: "Posts", Action: "view", Named: named("id", uuid, "url_title", slug), Pass: []string{uuid, slug}}},
		{"/posts/view/*", "/posts/view/foo:bar/routing:fun", post, nil, nil, Params{Controller: "Posts", Action: "view", Pass: []string{"foo:bar", "routing:fun"}}},
	} {
		c, b := newBuilder("/", nil)
		b.Connect(tc.template, tc.defaults, RouteOptions{Patterns: tc.patterns, Pass: tc.passKeys})
		tc.want.MatchedRoute = tc.template
		assertParams(t, mustParseURL(t, c, tc.path), tc.want)
	}
	c, b := newBuilder("/", nil)
	b.Fallbacks(InflectedRouteClass)
	for _, path := range []string{"/pages/display/home", "pages/display/home/", "pages/display/home"} {
		assertParams(t, mustParseURL(t, c, "/"+strings.TrimPrefix(path, "/")), Params{Controller: "Pages", Action: "display", Pass: []string{"home"}, MatchedRoute: "/{controller}/{action}/*"})
	}
	c, b = newBuilder("/", nil)
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	b.Connect("/", named("plugin", "pages", "controller", "Pages", "action", "display"), RouteOptions{})
	assertParams(t, mustParseURL(t, c, "/"), Params{Controller: "Pages", Plugin: "pages", Action: "display", Pass: []string{}, MatchedRoute: "/"})
	assertParams(t, mustParseURL(t, c, "/Posts/edit/0"), Params{Controller: "Posts", Action: "edit", Pass: []string{"0"}, MatchedRoute: "/{controller}/{action}/*"})
}
