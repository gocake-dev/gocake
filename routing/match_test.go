package routing

import (
	"testing"
)

// noMatch is the want of a match case that must not match.
const noMatch = "<no match>"

type matchCase struct {
	u    URLArray
	ctx  MatchContext
	want string
}

func assertMatchCases(t *testing.T, r RouteParser, cases ...matchCase) {
	t.Helper()
	for _, c := range cases {
		got, ok := r.Match(c.u, c.ctx)
		if !ok {
			got = noMatch
		}
		if got != c.want {
			t.Errorf("route %q: Match(%+v) = %q, want %q", r.Template(), c.u, got, c.want)
		}
	}
}

func m(u URLArray, want string) matchCase { return matchCase{u: u, want: want} }

// named builds URLArray.Named.
func named(kv ...string) map[string]string {
	out := map[string]string{}
	for i := 0; i+1 < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

// Reverse routing is how links and redirects are built from where they
// lead rather than from written-out paths: a route must produce a URL only
// for the parameters it would parse back to the same place.
//
// Ports: Routing/Route/RouteTest::testMatchBasic
func TestRouteMatchBasic(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/{id}", map[string]string{"plugin": ""}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "view"}, noMatch),
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"0"}}, noMatch),
		m(URLArray{Controller: "Posts", Action: "view", Named: named("id", "1")}, "/Posts/view/1"),
	)

	r = mustRoute(t, "/", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{PassDefaults: []string{"home"}})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"home"}}, "/"),
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"about"}}, noMatch),
	)

	r = mustRoute(t, "/pages/*", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"home"}}, "/pages/home"),
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"about"}}, "/pages/about"),
	)

	r = mustRoute(t, "/blog/{action}", map[string]string{"controller": "Posts"}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "view"}, "/blog/view"),
		m(URLArray{Controller: "Posts", Action: "view", Query: []QueryParam{{"id", "2"}}}, "/blog/view?id=2"),
		m(URLArray{Controller: "Nodes", Action: "view"}, noMatch),
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"1"}}, noMatch),
	)

	r = mustRoute(t, "/foo/{controller}/{action}", map[string]string{"action": "index"}, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "Posts", Action: "view"}, "/foo/Posts/view"))

	r = mustRoute(t, "/{plugin}/{id}/*", map[string]string{"controller": "Posts", "action": "view"}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Plugin: "test", Controller: "Posts", Action: "view", Named: named("id", "1")}, "/test/1/"),
		m(URLArray{Plugin: "fo", Controller: "Posts", Action: "view", Named: named("id", "1"), Pass: []string{"0"}}, "/fo/1/0"),
		m(URLArray{Plugin: "fo", Controller: "Nodes", Action: "view", Named: named("id", "1")}, noMatch),
		m(URLArray{Plugin: "fo", Controller: "Posts", Action: "edit", Named: named("id", "1")}, noMatch),
	)

	r = mustRoute(t, "/admin/subscriptions/{action}/*", map[string]string{"controller": "Subscribe", "prefix": "Admin"}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Subscribe", Prefix: "Admin", Action: "edit", Pass: []string{"1"}}, "/admin/subscriptions/edit/1"),
		m(URLArray{Controller: "Subscribe", Prefix: "Admin", Action: "edit_admin_e", Pass: []string{"1"}}, "/admin/subscriptions/edit_admin_e/1"),
	)
}

// A persistent element (a language) is copied from the current request so
// that every link stays in it without naming it.
//
// Ports: Routing/Route/RouteTest::testMatchWithPersistOption
func TestRouteMatchPersist(t *testing.T) {
	r := mustRoute(t, "/{lang}/{controller}/{action}", nil, RouteOptions{Persist: []string{"lang"}})
	ctx := MatchContext{Params: &Params{Named: map[string]string{"lang": "en"}}}
	assertMatchCases(t, r, matchCase{u: URLArray{Controller: "Tasks", Action: "add"}, ctx: ctx, want: "/en/Tasks/add"})
}

// Host, scheme and port make a URL absolute; what the URL does not say
// comes from the request, and a scheme's own port is left out.
//
// Ports: Routing/Route/RouteTest::testMatchWithHostKeys
func TestRouteMatchHostKeys(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}", nil, RouteOptions{})
	ctx := MatchContext{Host: "foo.com", Scheme: "http", Port: 80}
	assertMatchCases(t, r,
		matchCase{URLArray{Controller: "Posts", Action: "index", Host: "example.com"}, ctx, "http://example.com/Posts/index"},
		matchCase{URLArray{Controller: "Posts", Action: "index", Scheme: "webcal"}, ctx, "webcal://foo.com:80/Posts/index"},
		matchCase{URLArray{Controller: "Posts", Action: "index", Port: 8080}, ctx, "http://foo.com:8080/Posts/index"},
		matchCase{URLArray{Controller: "Posts", Action: "index", Base: "/dir"}, ctx, "/dir/Posts/index"},
		matchCase{URLArray{Controller: "Posts", Action: "index", Port: 8080, Host: "example.com", Scheme: "https", Base: "/dir"}, ctx, "https://example.com:8080/dir/Posts/index"},
		matchCase{URLArray{Controller: "Posts", Action: "index", Port: 8080, Host: "example.com", Scheme: "https", Base: "/dir"}, MatchContext{Host: "foo.com", Scheme: "http", Port: 8080}, "https://example.com:8080/dir/Posts/index"},
	)
}

// Passed arguments belong to greedy routes only, so a URL with arguments
// never comes out of a route that would drop them.
//
// Ports: Routing/Route/RouteTest::testMatchGreedyRouteFailurePassedArg, Routing/Route/RouteTest::testMatchWithFalseyValues, Routing/Route/RouteTest::testMatchWithPassedArgs
func TestRouteMatchPassedArgs(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}", map[string]string{"plugin": ""}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"0"}}, noMatch),
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"test"}}, noMatch),
	)

	// testMatchWithFalseyValues: an unrelated null key ('admin' => false)
	// is ignored.
	r = mustRoute(t, "/{controller}/{action}/*", map[string]string{"plugin": ""}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "index", Named: named("admin", "")}, "/Posts/index/"),
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"5"}}, "/Posts/view/5"),
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"0"}}, "/Posts/view/0"),
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"word space"}}, "/Posts/view/word%20space"),
	)

	r = mustRoute(t, "/test2/*", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{PassDefaults: []string{"2"}})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"1"}}, noMatch),
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"2", "something"}}, "/test2/something"),
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"5", "something"}}, noMatch),
	)
}

// The pass option lets positional arguments fill the named elements, so
// that a link can be written the way the action receives its arguments.
// PHP's sparse case (`1 => 2, 2 => 'second'`) cannot be written with a Go
// slice.
//
// Ports: Routing/Route/RouteTest::testMatchWithPassOption, Routing/Route/RouteTest::testMatchWithPassOptionGreedy
func TestRouteMatchPassOption(t *testing.T) {
	defaults := map[string]string{"controller": "Blog", "action": "view"}
	r := mustRoute(t, "/blog/{id}-{slug}", defaults, RouteOptions{Pass: []string{"id", "slug"}})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Blog", Action: "view", Named: named("id", "1", "slug", "second")}, "/blog/1-second"),
		m(URLArray{Controller: "Blog", Action: "view", Pass: []string{"1", "second"}}, "/blog/1-second"),
		m(URLArray{Controller: "Blog", Action: "view", Pass: []string{"1", "second"}, Query: []QueryParam{{"query", "string"}}}, "/blog/1-second?query=string"),
		m(URLArray{Controller: "Blog", Action: "view", Pass: []string{"1"}}, noMatch),
	)

	r = mustRoute(t, "/blog/{id}-{slug}/*", defaults, RouteOptions{Pass: []string{"id", "slug"}})
	q := []QueryParam{{"query", "string"}}
	assertMatchCases(t, r,
		m(URLArray{Controller: "Blog", Action: "view", Named: named("id", "1", "slug", "second"), Pass: []string{"third", "fourth"}, Query: q}, "/blog/1-second/third/fourth?query=string"),
		m(URLArray{Controller: "Blog", Action: "view", Pass: []string{"1", "second", "third", "fourth"}, Query: q}, "/blog/1-second/third/fourth?query=string"),
	)
}

// The extension goes after the path, before the query string, and a
// trailing slash is dropped so that "/index/.json" is never written.
//
// Ports: Routing/Route/RouteTest::testMatchWithExtension
func TestRouteMatchExtension(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}", nil, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "Posts", Action: "index", Ext: "json"}, "/Posts/index.json"))

	r = mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "index", Ext: "json"}, "/Posts/index.json"),
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"1"}, Ext: "json"}, "/Posts/view/1.json"),
		m(URLArray{Controller: "Posts", Action: "view", Pass: []string{"1"}, Ext: "json", Query: []QueryParam{{"id", "b"}, {"c", "d"}}}, "/Posts/view/1.json?id=b&c=d"),
		m(URLArray{Controller: "Posts", Action: "index", Ext: "json.gz"}, "/Posts/index.json.gz"),
	)
}

// Patterns restrict what a route writes as they restrict what it parses,
// so a link never points at a URL its own route would refuse.
//
// Ports: Routing/Route/RouteTest::testMatchWithPatterns, Routing/Route/RouteTest::testMatchWithMultibytePattern, Routing/Route/RouteTest::testPatternOnAction
func TestRouteMatchPatterns(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/{id}", map[string]string{"plugin": ""}, RouteOptions{Patterns: map[string]string{"id": "[0-9]+"}})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "view", Named: named("id", "foo")}, noMatch),
		m(URLArray{Controller: "Posts", Action: "view", Named: named("id", "9")}, "/Posts/view/9"),
		m(URLArray{Controller: "Posts", Action: "view", Named: named("id", "922")}, "/Posts/view/922"),
		m(URLArray{Controller: "Posts", Action: "view", Named: named("id", "a99")}, noMatch),
	)

	r = mustRoute(t, "/articles/{action}/{id}", map[string]string{"controller": "Articles"}, RouteOptions{Patterns: map[string]string{"id": `\pL+`}})
	assertMatchCases(t, r, m(URLArray{Controller: "Articles", Action: "view", Named: named("id", "\xC4\x81")}, "/articles/view/\xC4\x81"))

	r = mustRoute(t, "/blog/{action}/*", map[string]string{"controller": "BlogPosts"}, RouteOptions{Patterns: map[string]string{"action": "other|actions"}})
	assertMatchCases(t, r,
		m(URLArray{Controller: "BlogPosts", Action: "foo"}, noMatch),
		m(URLArray{Controller: "BlogPosts", Action: "actions"}, "/blog/actions/"),
		// The alternation is grouped (PHP's ungrouped ^other|actions$
		// would write these, and Parse would then refuse them).
		m(URLArray{Controller: "BlogPosts", Action: "otherwise"}, noMatch),
		m(URLArray{Controller: "BlogPosts", Action: "transactions"}, noMatch),
	)
	assertParams(t, mustParse(t, r, "/blog/other", "GET"), Params{Controller: "BlogPosts", Action: "other", Pass: []string{}, MatchedRoute: "/blog/{action}/*"})
	if p, err := r.Parse("/blog/foobar", "GET"); p != nil || err != nil {
		t.Errorf("Parse(/blog/foobar) = %+v, %v; want no match", p, err)
	}
}

// A route restricted to methods writes URLs only for those methods; a URL
// without a method is for GET.
//
// Ports: Routing/Route/RouteTest::testMatchWithExplicitGet, Routing/Route/RouteTest::testMatchWithMultipleHttpMethodConditions
func TestRouteMatchMethods(t *testing.T) {
	r := mustRoute(t, "/anything", map[string]string{"controller": "Articles", "action": "foo"}, RouteOptions{Methods: []string{"GET"}})
	assertMatchCases(t, r, m(URLArray{Controller: "Articles", Action: "foo"}, "/anything"))

	r = mustRoute(t, "/sample", map[string]string{"controller": "Posts", "action": "index"}, RouteOptions{Methods: []string{"PUT", "POST"}})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "index"}, noMatch),
		m(URLArray{Controller: "Posts", Action: "index", Methods: []string{"GET"}}, noMatch),
		m(URLArray{Controller: "Posts", Action: "index", Methods: []string{"PUT"}}, "/sample"),
		m(URLArray{Controller: "Posts", Action: "index", Methods: []string{"POST"}}, "/sample"),
		m(URLArray{Controller: "Posts", Action: "index", Methods: []string{"PUT", "POST"}}, "/sample"),
		m(URLArray{Controller: "Posts", Action: "index", Methods: []string{"BREW"}}, noMatch),
	)
}

// The query string is urlencoded in the order given (PHP's
// http_build_query; gocake has no arg_separator.output setting, so the
// separator is always "&").
//
// Ports: Routing/Route/RouteTest::testQueryStringGeneration
func TestRouteMatchQueryString(t *testing.T) {
	r := mustRoute(t, "/{controller}/{action}/*", nil, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "index", Pass: []string{"0"}, Query: []QueryParam{{"test", "var"}, {"var2", "test2"}, {"more", "test data"}}}, "/Posts/index/0?test=var&var2=test2&more=test+data"),
		m(URLArray{Controller: "Posts", Action: "index", Query: []QueryParam{{"a b", "x&y=z~"}}}, "/Posts/index?a+b=x%26y%3Dz%7E"),
	)
}

// Placeholders are filled whole: one whose name starts with another's is
// not cut short, and `**` keeps the slashes of its argument.
//
// Ports: Routing/Route/RouteTest::testMatchSimilarParameters, Routing/Route/RouteTest::testMatchTrailing
func TestRouteMatchPlaceholders(t *testing.T) {
	r := mustRoute(t, "/{thisParam}/{thisParamIsLonger}", nil, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Named: named("thisParamIsLonger", "bar", "thisParam", "foo")}, "/foo/bar"))

	r = mustRoute(t, "/pages/**", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"test/ spaces/漢字/la†în"}},
		"/pages/test/%20spaces/%E6%BC%A2%E5%AD%97/la%E2%80%A0%C3%AEn"))
}

// Null values: an optional element given as null is left out, a missing
// controller or action never matches, and a null prefix default matches a
// URL without a prefix only.
//
// Ports: Routing/Route/RouteTest::testMatchNullValueOptionalKey, Routing/Route/RouteTest::testMatchControllerRequiredKeys, Routing/Route/RouteTest::testMatchWithNullPrefix
func TestRouteMatchNulls(t *testing.T) {
	r := mustRoute(t, "/path/{optional}/fixed", nil, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Named: named("optional", "")}, "/path/fixed"),
		m(URLArray{}, noMatch),
	)

	r = mustRoute(t, "/{controller}/", map[string]string{"action": "index"}, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Action: "index"}, noMatch))
	r = mustRoute(t, "/test/{action}", map[string]string{"controller": "Thing"}, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "Thing"}, noMatch))

	r = mustRoute(t, "/login", map[string]string{"controller": "Users", "action": "login", "prefix": ""}, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "Users", Action: "login"}, "/login"))
	r = mustRoute(t, "/logout", map[string]string{"controller": "Users", "action": "logout", "prefix": ""}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Users", Action: "logout"}, "/logout"),
		m(URLArray{Controller: "Users", Action: "logout", Prefix: "admin"}, noMatch),
	)
}

// DashedRoute writes the dashed URLs it parses: MyPosts/myView is
// /my-posts/my-view, matched against its defaults dasherized the same way.
//
// Ports: Routing/Route/DashedRouteTest::testMatchBasic, Routing/Route/DashedRouteTest::testMatchThenParse, Routing/Route/DashedRouteTest::testMatchDoesNotCorruptDefaults
func TestDashedRouteMatch(t *testing.T) {
	dashed := func(template string, defaults map[string]string, opts RouteOptions) *DashedRoute {
		t.Helper()
		r, err := NewDashedRoute(template, defaults, opts)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := dashed("/{controller}/{action}/{id}", map[string]string{"plugin": ""}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "myView"}, noMatch),
		m(URLArray{Controller: "Posts", Action: "myView", Pass: []string{"0"}}, noMatch),
		m(URLArray{Controller: "MyPosts", Action: "myView", Named: named("id", "1")}, "/my-posts/my-view/1"),
	)

	r = dashed("/", map[string]string{"controller": "Pages", "action": "myDisplay"}, RouteOptions{PassDefaults: []string{"home"}})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Pages", Action: "myDisplay", Pass: []string{"home"}}, "/"),
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"about"}}, noMatch),
	)

	r = dashed("/blog/{action}", map[string]string{"controller": "Posts"}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "myView"}, "/blog/my-view"),
		m(URLArray{Controller: "Posts", Action: "myView", Query: []QueryParam{{"id", "2"}}}, "/blog/my-view?id=2"),
		m(URLArray{Controller: "Posts", Action: "myView", Pass: []string{"1"}}, noMatch),
	)

	r = dashed("/foo/{controller}/{action}", map[string]string{"action": "index"}, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "Posts", Action: "myView"}, "/foo/posts/my-view"))

	r = dashed("/{plugin}/{id}/*", map[string]string{"controller": "Posts", "action": "myView"}, RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Plugin: "TestPlugin", Controller: "Posts", Action: "myView", Named: named("id", "1")}, "/test-plugin/1/"),
		m(URLArray{Plugin: "TestPlugin", Controller: "Posts", Action: "myView", Named: named("id", "1"), Pass: []string{"0"}}, "/test-plugin/1/0"),
	)

	// testMatchThenParse: the URL parses back to the same names.
	r = dashed("/plugin/{controller}/{action}", map[string]string{"plugin": "Vendor/PluginName"}, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Plugin: "Vendor/PluginName", Controller: "ControllerName", Action: "actionName"}, "/plugin/controller-name/action-name"))
	p := mustParse(t, r, "/plugin/controller-name/action-name", "GET")
	if p.Controller != "ControllerName" || p.Action != "actionName" || p.Plugin != "Vendor/PluginName" {
		t.Errorf("parsed back %+v", p)
	}

	// testMatchDoesNotCorruptDefaults: matching twice leaves the defaults.
	r = dashed("/user-permissions/edit", map[string]string{"controller": "UserPermissions", "action": "edit"}, RouteOptions{})
	for range 2 {
		assertMatchCases(t, r, m(URLArray{Controller: "UserPermissions", Action: "edit"}, "/user-permissions/edit"))
		if d := r.Defaults(); d["controller"] != "UserPermissions" || d["action"] != "edit" {
			t.Errorf("defaults after Match = %v", d)
		}
	}
}
