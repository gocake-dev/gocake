package routing

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Short route paths keep namespaces, named values and positional arguments distinct.
//
// Ports: Routing/RouterTest::testParseRoutePath
func TestRouterParseRoutePath(t *testing.T) {
	for _, tc := range []struct {
		path string
		want URLArray
	}{
		{"Bookmarks::view", URLArray{Controller: "Bookmarks", Action: "view"}},
		{"Admin/Bookmarks::view", URLArray{Controller: "Bookmarks", Action: "view", Prefix: "Admin"}},
		{"LongPrefix/BackEnd/Bookmarks::view", URLArray{Controller: "Bookmarks", Action: "view", Prefix: "LongPrefix/BackEnd"}},
		{"Cms.Articles::edit", URLArray{Controller: "Articles", Action: "edit", Plugin: "Cms"}},
		{"Vendor/Cms.Management/Admin/Articles::view", URLArray{Controller: "Articles", Action: "view", Plugin: "Vendor/Cms", Prefix: "Management/Admin"}},
		{"Bookmarks::view/1/", URLArray{Controller: "Bookmarks", Action: "view", Pass: []string{"1"}}},
		{"Bookmarks::view/1", URLArray{Controller: "Bookmarks", Action: "view", Pass: []string{"1"}}},
		{"Cms.Articles::edit/2023/03/5th", URLArray{Controller: "Articles", Action: "edit", Plugin: "Cms", Pass: []string{"2023", "03", "5th"}}},
		{"Bookmarks::view/organization=cakephp/repository=debug_kit", URLArray{Controller: "Bookmarks", Action: "view", Named: named("organization", "cakephp", "repository", "debug_kit")}},
		{"Bookmarks::view/organization=cakephp/bake", URLArray{Controller: "Bookmarks", Action: "view", Named: named("organization", "cakephp"), Pass: []string{"bake"}}},
		{`Bookmarks::view/organization="cakephp=test"`, URLArray{Controller: "Bookmarks", Action: "view", Named: named("organization", "cakephp=test")}},
		{"Bookmarks::view/test='repo=debug_kit'", URLArray{Controller: "Bookmarks", Action: "view", Named: named("test", "repo=debug_kit")}},
		{`Bookmarks::view/organization="cakephp=test"/test='repo=debug_kit'`, URLArray{Controller: "Bookmarks", Action: "view", Named: named("organization", "cakephp=test", "test", "repo=debug_kit")}},
		{"Bookmarks::view/organization='cakephp='", URLArray{Controller: "Bookmarks", Action: "view", Named: named("organization", "cakephp=")}},
		{"Bookmarks::view/organization='cakephp'", URLArray{Controller: "Bookmarks", Action: "view", Named: named("organization", "cakephp")}},
		{"Bookmarks::view/organization='foo@bar.com~1!#$%^&*()'", URLArray{Controller: "Bookmarks", Action: "view", Named: named("organization", "foo@bar.com~1!#$%^&*()")}},
	} {
		got, err := ParseRoutePath(tc.path)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s = %+v, %v; want %+v", tc.path, got, err, tc.want)
		}
	}
}

// Malformed dispatch paths and invalid named keys produce distinguishable definition errors.
//
// Ports: Routing/RouterTest::testParseInvalidRoutePath, Routing/RouterTest::testParseRoutePathInvalidNumeric, Routing/RouterTest::testParseRoutePathInvalidParameterKey
func TestRouterParseInvalidPaths(t *testing.T) {
	for _, path := range []string{"view", "Bookmarks:view", "Bookmarks/view", `Vendor\Cms.Articles::edit`, "Vendor//Cms.Articles::edit", "Cms./Articles::edit", "Cms./Admin/Articles::edit", "Cms.Admin//Articles::edit", `Vendor\Cms.Management\Admin\Articles::edit`} {
		_, err := ParseRoutePath(path)
		if !errors.Is(err, ErrInvalidRoute) || !strings.Contains(err.Error(), "Could not parse a string route path") {
			t.Errorf("%q: %v", path, err)
		}
	}
	for _, key := range []string{"1invalid", "-invalid"} {
		_, err := ParseRoutePath("Bookmarks::view/" + key + "=cakephp")
		if !errors.Is(err, ErrInvalidRoute) || !strings.Contains(err.Error(), "Param key `"+key+"` is not valid") {
			t.Errorf("%s: %v", key, err)
		}
	}
}

// Short targets select their own dispatch scope even when generated inside a prefixed plugin.
//
// Ports: Routing/RouterTest::testUrlGenerationWithPathUrl, Routing/RouterTest::testUrlGenerationWithRoutePathWithContext, Routing/RouterTest::testConnectShortStringSyntax
func TestRouterPathURL(t *testing.T) {
	c, b := newBuilder("/", nil)
	for _, tc := range []struct{ template, target string }{{"/articles", "Articles::index"}, {"/articles/view/*", "Articles::view"}, {"/article/{slug}", "Articles::read"}, {"/admin/articles", "Admin/Articles::index"}, {"/cms/articles", "Cms.Articles::index"}, {"/cms/admin/articles", "Cms.Admin/Articles::index"}, {"/admin/articles/view", "Admin/Articles::view"}} {
		b.ConnectPath(tc.template, tc.target, RouteOptions{})
	}
	assertParams(t, mustParseURL(t, c, "/admin/articles/view"), Params{Controller: "Articles", Action: "view", Prefix: "Admin", Pass: []string{}, MatchedRoute: "/admin/articles/view"})
	for _, ctx := range []MatchContext{{}, {Params: &Params{Plugin: "Cms", Prefix: "Admin", Controller: "Articles", Action: "edit", Pass: []string{"3"}}}} {
		for _, tc := range []struct {
			target, path string
			u            URLArray
		}{
			{"Articles::index", "/articles", URLArray{}}, {"Articles::view", "/articles/view/3", URLArray{Pass: []string{"3"}}}, {"Articles::read", "/article/title", URLArray{Named: named("slug", "title")}},
			{"Admin/Articles::index", "/admin/articles", URLArray{}}, {"Cms.Admin/Articles::index", "/cms/admin/articles", URLArray{}}, {"Cms.Articles::index", "/cms/articles", URLArray{}},
		} {
			got, err := c.PathURL(tc.target, tc.u, ctx)
			if err != nil || got != tc.path {
				t.Errorf("%s = %s, %v", tc.target, got, err)
			}
			tc.u.Path = tc.target
			assertURL(t, c, ctx, tc.u, tc.path)
		}
	}
}

// A short target and explicit dispatch fields cannot supply competing destinations.
//
// Ports: Routing/RouterTest::testUrlGenerationOverridingPathKey, Routing/RouterTest::testUrlGenerationOverridingShortString
func TestRouterPathConflicts(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.ConnectPath("/articles", "Articles::index", RouteOptions{})
	for _, u := range []URLArray{{NoPlugin: true}, {Plugin: "Cms"}, {NoPrefix: true}, {Prefix: "Manager"}, {Controller: "Bookmarks"}, {Controller: "Articles"}, {Action: "edit"}, {Action: "index"}} {
		_, first := c.PathURL("Articles::index", u, MatchContext{})
		u.Path = "Articles::index"
		_, second := c.URL(u, MatchContext{})
		for _, err := range []error{first, second} {
			if !errors.Is(err, ErrInvalidRoute) || !strings.Contains(err.Error(), "cannot be used when defining route targets with a string route path") {
				t.Errorf("conflicting fields %+v: %v", u, err)
			}
		}
	}
}

// Short-target URL arrays leave unrelated request namespaces and retain additional arguments and queries.
//
// Ports: Routing/RouterTest::testUrlArray, Routing/FunctionsTest::testUrlArray, Routing/FunctionsGlobalTest::testUrlArray
func TestRouterURLArrayFromPath(t *testing.T) {
	for _, tc := range []struct {
		path         string
		extras, want URLArray
	}{
		{"Bookmarks::view", URLArray{}, URLArray{Controller: "Bookmarks", Action: "view", NoPrefix: true, NoPlugin: true}},
		{"Admin/Bookmarks::view", URLArray{}, URLArray{Controller: "Bookmarks", Action: "view", Prefix: "Admin", NoPlugin: true}},
		{"Vendor/Cms.Management/Admin/Articles::view", URLArray{Pass: []string{"3"}, Query: []QueryParam{{"query", "string"}}}, URLArray{Controller: "Articles", Action: "view", Prefix: "Management/Admin", Plugin: "Vendor/Cms", Pass: []string{"3"}, Query: []QueryParam{{"query", "string"}}}},
	} {
		got, err := URLArrayFromPath(tc.path, tc.extras)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s = %+v, %v", tc.path, got, err)
		}
	}
	want, err := ParseRoutePath("Controller::articles")
	if err != nil {
		t.Fatal(err)
	}
	want.NoPrefix, want.NoPlugin = true, true
	got, err := URLArrayFromPath("Controller::articles", URLArray{})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("url array %+v, %v", got, err)
	}
}
