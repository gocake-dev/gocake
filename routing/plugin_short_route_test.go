package routing

import "testing"

func pluginShortcut(t *testing.T) RouteParser {
	t.Helper()
	return mustSpecialRoute(t, PluginShortRouteClass, "/{plugin}", named("action", "index"), RouteOptions{Patterns: named("plugin", "foo|bar")})
}

// A plugin shortcut selects the namesake controller only for a recognized plugin.
//
// Ports: Routing/Route/PluginShortRouteTest::testParsing
func TestPluginShortRouteParsing(t *testing.T) {
	r := pluginShortcut(t)
	p := mustParse(t, r, "/foo", "GET")
	if p.Plugin != "Foo" || p.Controller != "Foo" || p.Action != "index" || p.Route != r {
		t.Fatalf("parsed %+v", p)
	}
	if p, err := r.Parse("/wrong", "GET"); p != nil || err != nil {
		t.Fatalf("unexpected result %+v, %v", p, err)
	}
}

// A shortcut can represent only a controller with the same name as its plugin.
//
// Ports: Routing/Route/PluginShortRouteTest::testMatch
func TestPluginShortRouteMatch(t *testing.T) {
	assertMatchCases(t, pluginShortcut(t),
		m(URLArray{Plugin: "Foo", Controller: "Posts", Action: "index"}, noMatch),
		m(URLArray{Plugin: "Foo", Controller: "Foo", Action: "index"}, "/foo"))
}
