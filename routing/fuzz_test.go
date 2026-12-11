package routing

import "testing"

// FuzzRouteTemplate compiles arbitrary templates and parses arbitrary
// paths with them and with the fallback routes. Templates are written by
// developers, but paths come from clients: neither may panic, and a route
// that compiles must accept or refuse any path cleanly.
func FuzzRouteTemplate(f *testing.F) {
	for _, s := range [][2]string{
		{"/{controller}/{action}/*", "/posts/edit/1/2"},
		{"/posts/{id}:{title}/{year}", "/posts/1:name/2009/"},
		{"/category/**", "/category/%D9%85%D9%88"},
		{"/{extra}/page/{slug}/*", "/page/x%2fy"},
		{"/api/{/{action}/*", "/api/{/x"},
		{"{a}{b}", "%%2"},
		{"/", "//"},
	} {
		f.Add(s[0], s[1])
	}
	fallbacks := NewRouteCollection()
	NewRouteBuilder(fallbacks, "/", nil).SetRouteClass(DashedRouteClass).Fallbacks(nil)
	f.Fuzz(func(t *testing.T, template, path string) {
		if p, err := fallbacks.Parse(path, "GET", nil); (p == nil) == (err == nil) {
			t.Fatalf("fallbacks.Parse(%q) = %v, %v", path, p, err)
		}
		r, err := NewRoute(template, map[string]string{"controller": "Posts", "id": "1"},
			RouteOptions{Patterns: map[string]string{"id": "[0-9]*"}, Pass: []string{"id"}})
		if err != nil {
			return
		}
		_ = r.StaticPath()
		p, err := r.Parse(path, "GET")
		if err != nil {
			t.Fatalf("Parse(%q) with %q: %v", path, template, err)
		}
		if p != nil && p.Pass == nil {
			t.Fatalf("Parse(%q) with %q: nil Pass", path, template)
		}
	})
}
