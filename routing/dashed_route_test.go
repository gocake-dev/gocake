package routing

import (
	"reflect"
	"testing"
)

// Ports: Routing/Route/DashedRouteTest::testParse
//
// Dashed URLs reach CamelCased controllers and camelBacked actions; this
// is how "/no-such-controller" becomes the controller NoSuchController.
func TestDashedRouteParse(t *testing.T) {
	check := func(p *Params, controller, action string, named map[string]string) {
		t.Helper()
		if p.Controller != controller || p.Action != action {
			t.Errorf("controller, action = %q, %q; want %q, %q", p.Controller, p.Action, controller, action)
		}
		for k, v := range named {
			if got, _ := p.Get(k); got != v {
				t.Errorf("%s = %q, want %q", k, got, v)
			}
		}
	}
	mk := func(tpl string, d map[string]string, o RouteOptions) *DashedRoute {
		r, err := NewDashedRoute(tpl, d, o)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	id := RouteOptions{Patterns: map[string]string{"id": patternID}}
	check(mustParse(t, mk("/{controller}/{action}/{id}", nil, id), "/my-posts/my-view/1", "GET"), "MyPosts", "myView", map[string]string{"id": "1"})
	check(mustParse(t, mk("/{controller}/{action}-{id}", nil, RouteOptions{}), "/my-posts/my-view-1", "GET"), "MyPosts", "myView", map[string]string{"id": "1"})
	check(mustParse(t, mk("/{controller}/{action}/{slug}-{id}", nil, id), "/my-posts/my-view/the-slug-1", "GET"),
		"MyPosts", "myView", map[string]string{"id": "1", "slug": "the-slug"})

	r := mk("/admin/{controller}", map[string]string{"prefix": "Admin", "action": "index"}, RouteOptions{})
	if p, err := r.Parse("/admin/", "GET"); p != nil || err != nil {
		t.Errorf("Parse(/admin/) = %v, %v", p, err)
	}
	check(mustParse(t, r, "/admin/my-posts", "GET"), "MyPosts", "index", nil)

	r = mk("/media/search/*", map[string]string{"controller": "Media", "action": "searchIt"}, RouteOptions{})
	p := mustParse(t, r, "/media/search", "GET")
	check(p, "Media", "searchIt", nil)
	if p.Pass == nil || len(p.Pass) != 0 {
		t.Errorf("pass = %#v", p.Pass)
	}
	p = mustParse(t, r, "/media/search/tv_shows", "GET")
	check(p, "Media", "searchIt", nil)
	if !reflect.DeepEqual(p.Pass, []string{"tv_shows"}) {
		t.Errorf("pass = %v", p.Pass)
	}
	if p.Route != r {
		t.Errorf("Route = %v, want the DashedRoute", p.Route)
	}
}
