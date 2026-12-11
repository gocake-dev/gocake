package routing

import (
	"reflect"
	"testing"
)

func mustSpecialRoute(t *testing.T, class RouteClass, template string, defaults map[string]string, opts RouteOptions) RouteParser {
	t.Helper()
	r, err := class(template, defaults, opts)
	if err != nil {
		t.Fatalf("compile %q: %v", template, err)
	}
	return r
}

// Underscored controller and plugin names must obey the same route constraints as plain names.
//
// Ports: Routing/Route/InflectedRouteTest::testMatchBasic
func TestInflectedRouteMatchBasic(t *testing.T) {
	makeRoute := func(template string, defaults map[string]string, opts RouteOptions) RouteParser {
		t.Helper()
		return mustSpecialRoute(t, InflectedRouteClass, template, defaults, opts)
	}
	r := makeRoute("/{controller}/{action}/{id}", named("plugin", ""), RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "my_view"}, noMatch),
		m(URLArray{Controller: "Posts", Action: "my_view", Pass: []string{"0"}}, noMatch),
		m(URLArray{Controller: "MyPosts", Action: "my_view", Named: named("id", "1")}, "/my_posts/my_view/1"),
	)
	r = makeRoute("/", named("controller", "Pages", "action", "my_view"), RouteOptions{PassDefaults: []string{"home"}})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Pages", Action: "my_view", Pass: []string{"home"}}, "/"),
		m(URLArray{Controller: "Pages", Action: "display", Pass: []string{"about"}}, noMatch),
	)
	r = makeRoute("/blog/{action}", named("controller", "Posts"), RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Controller: "Posts", Action: "my_view"}, "/blog/my_view"),
		m(URLArray{Controller: "Posts", Action: "my_view", Query: []QueryParam{{"id", "2"}}}, "/blog/my_view?id=2"),
		m(URLArray{Controller: "Posts", Action: "my_view", Pass: []string{"1"}}, noMatch),
	)
	r = makeRoute("/foo/{controller}/{action}", named("action", "index"), RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "Posts", Action: "my_view"}, "/foo/posts/my_view"))
	r = makeRoute("/{plugin}/{id}/*", named("controller", "Posts", "action", "my_view"), RouteOptions{})
	assertMatchCases(t, r,
		m(URLArray{Plugin: "TestPlugin", Controller: "Posts", Action: "my_view", Named: named("id", "1")}, "/test_plugin/1/"),
		m(URLArray{Plugin: "TestPlugin", Controller: "Posts", Action: "my_view", Named: named("id", "1"), Pass: []string{"0"}}, "/test_plugin/1/0"),
		m(URLArray{Plugin: "TestPlugin", Controller: "Nodes", Action: "my_view", Named: named("id", "1")}, noMatch),
		m(URLArray{Plugin: "TestPlugin", Controller: "Posts", Action: "edit", Named: named("id", "1")}, noMatch),
	)
	r = makeRoute("/admin/subscriptions/{action}/*", named("controller", "Subscribe", "prefix", "Admin"), RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "Subscribe", Prefix: "Admin", Action: "edit_admin_e", Pass: []string{"1"}}, "/admin/subscriptions/edit_admin_e/1"))
	r = makeRoute("/{controller}/{action}-{id}", nil, RouteOptions{})
	assertMatchCases(t, r, m(URLArray{Controller: "MyPosts", Action: "my_view", Named: named("id", "1")}, "/my_posts/my_view-1"))
	r = makeRoute("/{controller}/{action}/{slug}-{id}", nil, RouteOptions{Patterns: named("id", patternID)})
	assertMatchCases(t, r, m(URLArray{Controller: "MyPosts", Action: "my_view", Named: named("slug", "the-slug", "id", "1")}, "/my_posts/my_view/the-slug-1"))
}

// Repeated reverse matches must preserve controller and action defaults for future requests.
//
// Ports: Routing/Route/InflectedRouteTest::testMatchDoesNotCorruptDefaults
func TestInflectedRouteMatchPreservesDefaults(t *testing.T) {
	r := mustSpecialRoute(t, InflectedRouteClass, "/user_permissions/edit", named("controller", "UserPermissions", "action", "edit"), RouteOptions{})
	for range 2 {
		assertMatchCases(t, r, m(URLArray{Controller: "UserPermissions", Action: "edit"}, "/user_permissions/edit"))
		if d := r.Defaults(); d["controller"] != "UserPermissions" || d["action"] != "edit" {
			t.Errorf("defaults after Match = %v", d)
		}
	}
}

// A generated plugin link must parse back to the same vendor, plugin, controller and action.
//
// Ports: Routing/Route/InflectedRouteTest::testMatchThenParse
func TestInflectedRouteMatchThenParse(t *testing.T) {
	r := mustSpecialRoute(t, InflectedRouteClass, "/plugin/{controller}/{action}", named("plugin", "Vendor/PluginName"), RouteOptions{})
	url := URLArray{Plugin: "Vendor/PluginName", Controller: "ControllerName", Action: "action_name"}
	path, ok := r.Match(url, MatchContext{})
	if !ok || path != "/plugin/controller_name/action_name" {
		t.Fatalf("Match = %q, %t", path, ok)
	}
	p := mustParse(t, r, path, "GET")
	if p.Controller != url.Controller || p.Action != url.Action || p.Plugin != url.Plugin {
		t.Errorf("parsed generated URL as %+v", p)
	}
}

// Parsing an underscored path recovers the controller while preserving action names and arguments.
//
// Ports: Routing/Route/InflectedRouteTest::testParse, Routing/Route/InflectedRouteTest::testParseMethodMatch
func TestInflectedRouteParse(t *testing.T) {
	id := RouteOptions{Patterns: named("id", patternID)}
	post := RouteOptions{Methods: []string{"POST"}}
	for _, tc := range []struct {
		template, path, method string
		defaults               map[string]string
		opts                   RouteOptions
		controller, action     string
		other                  map[string]string
		pass                   []string
	}{
		{"/{controller}/{action}/{id}", "/my_posts/my_view/1", "GET", nil, id, "MyPosts", "my_view", named("id", "1"), nil},
		{"/{controller}/{action}-{id}", "/my_posts/my_view-1", "GET", nil, RouteOptions{}, "MyPosts", "my_view", named("id", "1"), nil},
		{"/{controller}/{action}/{slug}-{id}", "/my_posts/my_view/the-slug-1", "GET", nil, id, "MyPosts", "my_view", named("id", "1", "slug", "the-slug"), nil},
		{"/admin/{controller}", "/admin/", "GET", named("prefix", "Admin", "action", "index"), RouteOptions{}, "", "", nil, nil},
		{"/admin/{controller}", "/admin/my_posts", "GET", named("prefix", "Admin", "action", "index"), RouteOptions{}, "MyPosts", "index", nil, nil},
		{"/media/search/*", "/media/search", "GET", named("controller", "Media", "action", "search_it"), RouteOptions{}, "Media", "search_it", nil, []string{}},
		{"/media/search/*", "/media/search/tv_shows", "GET", named("controller", "Media", "action", "search_it"), RouteOptions{}, "Media", "search_it", nil, []string{"tv_shows"}},
		{"/{controller}/{action}", "/blog_posts/add_new", "GET", nil, post, "", "", nil, nil},
		{"/{controller}/{action}", "/blog_posts/add_new", "POST", nil, post, "BlogPosts", "add_new", nil, nil},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			r := mustSpecialRoute(t, InflectedRouteClass, tc.template, tc.defaults, tc.opts)
			p, err := r.Parse(tc.path, tc.method)
			if err != nil {
				t.Fatal(err)
			}
			if tc.controller == "" {
				if p != nil {
					t.Errorf("unexpected match %+v", p)
				}
				return
			}
			if p == nil || p.Controller != tc.controller || p.Action != tc.action || p.Route != r {
				t.Fatalf("parsed %+v, want %s::%s on %q", p, tc.controller, tc.action, r.Template())
			}
			for k, want := range tc.other {
				if got, ok := p.Get(k); !ok || got != want {
					t.Errorf("param %q = %q, %t, want %q", k, got, ok, want)
				}
			}
			if tc.pass != nil && !reflect.DeepEqual(p.Pass, tc.pass) {
				t.Errorf("pass = %#v, want %#v", p.Pass, tc.pass)
			}
		})
	}
}
