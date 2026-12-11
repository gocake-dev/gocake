package routing

import (
	"reflect"
	"slices"
	"testing"
)

// templates returns the templates of the collection's routes, in the order
// they were connected.
func templates(c *RouteCollection) []string {
	var out []string
	for _, r := range c.Routes() {
		out = append(out, r.Template())
	}
	return out
}

func parseMethod(t *testing.T, c *RouteCollection, path, method string) *Params {
	t.Helper()
	p, err := c.Parse(path, method, nil)
	if err != nil {
		t.Fatalf("Parse(%q, %q): %v", path, method, err)
	}
	return p
}

// Ports: Routing/RouteBuilderTest::testResources, Routing/RouteBuilderTest::testResourcesInflection, Routing/RouteBuilderTest::testResourcesPrefix, Routing/RouteBuilderTest::testResourcesNestedPrefix
//
// A resource is five routes on two paths; the scope's prefix, a resource
// prefix and the extension reach every one of them, and the path is the
// dasherized controller name.
func TestResources(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).
		Resources("Articles", ResourceOptions{Extensions: []string{"json"}}, nil)
	want := []string{"/api/articles", "/api/articles", "/api/articles/{id}", "/api/articles/{id}", "/api/articles/{id}"}
	if got := templates(c); !reflect.DeepEqual(got, want) {
		t.Fatalf("templates = %q, want %q", got, want)
	}
	first := c.Routes()[0]
	if d := first.Defaults(); d["controller"] != "Articles" || d["action"] != "index" || d["prefix"] != "Api" || d["plugin"] != "" || len(d) != 4 {
		t.Errorf("defaults = %v", d)
	}
	if e := first.Extensions(); !reflect.DeepEqual(e, []string{"json"}) {
		t.Errorf("extensions = %v", e)
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).
		Resources("BlogPosts", ResourceOptions{Extensions: []string{"json"}}, nil)
	if got := c.Routes()[0]; got.Template() != "/api/blog-posts" || got.Defaults()["controller"] != "BlogPosts" {
		t.Errorf("route = %q %v", got.Template(), got.Defaults())
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/api", nil).Resources("Articles", ResourceOptions{Prefix: "Rest"}, nil)
	if p := c.Routes()[0].Defaults()["prefix"]; p != "Rest" {
		t.Errorf("prefix = %q, want Rest", p)
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).Resources("Articles", ResourceOptions{Prefix: "Rest"}, nil)
	if len(c.Routes()) != 5 {
		t.Fatalf("routes = %d, want 5", len(c.Routes()))
	}
	for _, r := range c.Routes() {
		if d := r.Defaults(); d["prefix"] != "Api/Rest" || d["controller"] != "Articles" {
			t.Errorf("defaults = %v", d)
		}
	}
}

// Ports: Routing/RouteBuilderTest::testResourcesPathOption, Routing/RouteBuilderTest::testResourcesNestedInflection, Routing/RouteBuilderTest::testResourcesNested
//
// Nested resources live under the parent's id, named after the singular
// parent ({article_id}), even when the parent's path is not its name.
func TestResourcesNested(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/api", nil).Resources("Articles", ResourceOptions{Path: "posts"}, func(routes *RouteBuilder) {
		routes.Resources("Comments", ResourceOptions{}, nil)
	})
	got := templates(c)
	if len(got) != 10 || got[0] != "/api/posts" || got[2] != "/api/posts/{id}" ||
		got[5] != "/api/posts/{article_id}/comments" || got[7] != "/api/posts/{article_id}/comments/{id}" {
		t.Fatalf("templates = %q", got)
	}
	if c.Routes()[0].Defaults()["controller"] != "Articles" || c.Routes()[5].Defaults()["controller"] != "Comments" {
		t.Errorf("controllers = %v, %v", c.Routes()[0].Defaults(), c.Routes()[5].Defaults())
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/api", nil).Resources("NetworkObjects", ResourceOptions{}, func(routes *RouteBuilder) {
		routes.Resources("Attributes", ResourceOptions{}, nil)
	})
	got = templates(c)
	if len(got) != 10 || got[0] != "/api/network-objects" || got[2] != "/api/network-objects/{id}" ||
		got[5] != "/api/network-objects/{network_object_id}/attributes" {
		t.Fatalf("templates = %q", got)
	}

	c = NewRouteCollection()
	called := false
	NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).Resources("Articles", ResourceOptions{}, func(routes *RouteBuilder) {
		called = true
		if routes.Path() != "/api/articles/" {
			t.Errorf("path = %q", routes.Path())
		}
		if p := routes.Params(); !reflect.DeepEqual(p, map[string]string{"prefix": "Api"}) {
			t.Errorf("params = %v", p)
		}
	})
	if !called {
		t.Fatal("the nested scope was not built")
	}

	// The nested id reaches the action as a named parameter.
	c = NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Resources("Products", ResourceOptions{}, func(routes *RouteBuilder) {
		routes.Resources("Movements", ResourceOptions{}, nil)
	})
	p := parseMethod(t, c, "/products/7/movements", "POST")
	if p.Controller != "Movements" || p.Action != "add" || p.Named["product_id"] != "7" {
		t.Errorf("params = %#v", p)
	}
}

// Ports: Routing/RouteBuilderTest::testResourcesMappings, Routing/RouteBuilderTest::testResourcesWithMapOnly
//
// Extra resource methods are connected after the default ones, at their
// path, with methods normalized to upper case.
func TestResourcesMap(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).Resources("Articles", ResourceOptions{
		Extensions: []string{"json"},
		Map: []ResourceRoute{
			{Name: "delete_all", Action: "deleteAll", Methods: []string{"DELETE"}, Path: "delete_all"},
			{Name: "update_many", Action: "updateAll", Methods: []string{"DELETE"}, Path: "/updateAll"},
		},
	}, nil)
	all := c.Routes()
	if len(all) != 7 {
		t.Fatalf("routes = %d, want 7", len(all))
	}
	if all[5].Template() != "/api/articles/delete_all" || all[5].Defaults()["action"] != "deleteAll" {
		t.Errorf("route 5 = %q %v", all[5].Template(), all[5].Defaults())
	}
	if all[6].Template() != "/api/articles/updateAll" || all[6].Defaults()["action"] != "updateAll" || all[6].Defaults()["controller"] != "Articles" {
		t.Errorf("route 6 = %q %v", all[6].Template(), all[6].Defaults())
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/api", map[string]string{"prefix": "Api"}).Resources("Articles", ResourceOptions{
		Map:  []ResourceRoute{{Name: "conditions", Action: "conditions", Methods: []string{"DeLeTe"}, Path: "conditions"}},
		Only: []string{"conditions"},
	}, nil)
	all = c.Routes()
	if len(all) != 1 {
		t.Fatalf("routes = %d, want 1", len(all))
	}
	if m := all[0].Methods(); !reflect.DeepEqual(m, []string{"DELETE"}) {
		t.Errorf("methods = %v, want DELETE", m)
	}
	if p := parseMethod(t, c, "/api/articles/conditions", "DELETE"); p.Controller != "Articles" || p.Action != "conditions" {
		t.Errorf("params = %#v", p)
	}
}

// Ports: Routing/RouteBuilderTest::testResourcesParsing
//
// The HTTP method picks the action: this is what makes a REST API out of
// two URLs.
func TestResourcesParsing(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Resources("Articles", ResourceOptions{}, nil)
	for _, tc := range []struct {
		path, method, action string
		pass                 []string
	}{
		{"/articles", "GET", "index", []string{}},
		{"/articles/1", "GET", "view", []string{"1"}},
		{"/articles", "POST", "add", []string{}},
		{"/articles/1", "PUT", "edit", []string{"1"}},
		{"/articles/1", "PATCH", "edit", []string{"1"}},
		{"/articles/1", "DELETE", "delete", []string{"1"}},
		{"/articles/a6e7b0f2-6c3e-4c8e-9c3a-0e5b1f2d3c4a", "GET", "view", []string{"a6e7b0f2-6c3e-4c8e-9c3a-0e5b1f2d3c4a"}},
	} {
		p := parseMethod(t, c, tc.path, tc.method)
		if p.Controller != "Articles" || p.Action != tc.action || !reflect.DeepEqual(p.Pass, tc.pass) {
			t.Errorf("%s %s: params = %#v", tc.method, tc.path, p)
		}
	}
	// No route for a method the resource lacks, nor for an id that is
	// neither a number nor a UUID.
	for _, tc := range []struct{ path, method string }{
		{"/articles", "DELETE"}, {"/articles", "PUT"}, {"/articles/1", "POST"}, {"/articles/abc", "GET"}, {"/articles/-1", "GET"},
	} {
		if _, err := c.Parse(tc.path, tc.method, nil); err == nil {
			t.Errorf("%s %s: want no route", tc.method, tc.path)
		}
	}
}

// Ports: Routing/RouteBuilderTest::testResourcesOnlyString, Routing/RouteBuilderTest::testResourcesOnlyArray, Routing/RouteBuilderTest::testResourcesActions
//
// Only limits a resource to some of its routes; Actions renames the
// action behind one.
func TestResourcesOnlyAndActions(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Resources("Articles", ResourceOptions{Only: []string{"index"}}, nil)
	if got := templates(c); !reflect.DeepEqual(got, []string{"/articles"}) {
		t.Errorf("templates = %q", got)
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Resources("Articles", ResourceOptions{Only: []string{"index", "delete"}}, nil)
	all := c.Routes()
	if len(all) != 2 {
		t.Fatalf("routes = %d, want 2", len(all))
	}
	if all[0].Template() != "/articles" || all[0].Defaults()["action"] != "index" || !slices.Equal(all[0].Methods(), []string{"GET"}) {
		t.Errorf("route 0 = %q %v %v", all[0].Template(), all[0].Defaults(), all[0].Methods())
	}
	if all[1].Template() != "/articles/{id}" || all[1].Defaults()["action"] != "delete" || !slices.Equal(all[1].Methods(), []string{"DELETE"}) {
		t.Errorf("route 1 = %q %v %v", all[1].Template(), all[1].Defaults(), all[1].Methods())
	}

	c = NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Resources("Articles", ResourceOptions{
		Only: []string{"index", "delete"}, Actions: map[string]string{"index": "showList"},
	}, nil)
	all = c.Routes()
	if len(all) != 2 || all[0].Defaults()["action"] != "showList" || all[1].Defaults()["action"] != "delete" {
		t.Errorf("routes = %v", templates(c))
	}
}

// Ports: Routing/RouteBuilderTest::testPrefix, Routing/RouteBuilderTest::testPrefixWithNoParams, Routing/RouteBuilderTest::testPathWithDotInPrefix
//
// A prefix scope routes to the controllers of a sub-namespace (Admin,
// Api); nested prefixes join with "/" and a path option allows dots.
func TestPrefix(t *testing.T) {
	c := NewRouteCollection()
	routes := NewRouteBuilder(c, "/path", map[string]string{"key": "value"})
	called := 0
	res := routes.Prefix("admin", map[string]string{"param": "value"}, func(r *RouteBuilder) {
		called++
		if len(c.Routes()) != 0 || r.Path() != "/path/admin" {
			t.Errorf("path = %q", r.Path())
		}
		if p := r.Params(); !reflect.DeepEqual(p, map[string]string{"prefix": "Admin", "key": "value", "param": "value"}) {
			t.Errorf("params = %v", p)
		}
	})
	if res != routes {
		t.Error("Prefix should return the builder")
	}
	routes.Prefix("admin", nil, func(r *RouteBuilder) {
		called++
		if p := r.Params(); !reflect.DeepEqual(p, map[string]string{"prefix": "Admin", "key": "value"}) {
			t.Errorf("params = %v", p)
		}
	})

	NewRouteBuilder(c, "/admin", map[string]string{"prefix": "Admin"}).Prefix("Api", nil, func(r *RouteBuilder) {
		r.Prefix("v10", map[string]string{"path": "/v1.0"}, func(r2 *RouteBuilder) {
			called++
			if r2.Path() != "/admin/api/v1.0" {
				t.Errorf("path = %q", r2.Path())
			}
			if p := r2.Params(); !reflect.DeepEqual(p, map[string]string{"prefix": "Admin/Api/V10"}) {
				t.Errorf("params = %v", p)
			}
			r2.Prefix("b1", map[string]string{"path": "/beta.1"}, func(r3 *RouteBuilder) {
				called++
				if r3.Path() != "/admin/api/v1.0/beta.1" {
					t.Errorf("path = %q", r3.Path())
				}
				if p := r3.Params(); !reflect.DeepEqual(p, map[string]string{"prefix": "Admin/Api/V10/B1"}) {
					t.Errorf("params = %v", p)
				}
			})
		})
	})
	if called != 4 {
		t.Errorf("callbacks run = %d, want 4", called)
	}

	// Routes in a prefix scope parse with the prefix.
	c = NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Prefix("Api", nil, func(r *RouteBuilder) {
		r.Resources("Suppliers", ResourceOptions{}, nil)
	})
	if p := parseMethod(t, c, "/api/suppliers/3", "GET"); p.Prefix != "Api" || p.Controller != "Suppliers" || p.Action != "view" {
		t.Errorf("params = %#v", p)
	}
}
