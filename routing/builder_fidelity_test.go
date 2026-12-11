package routing

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// connectPanic returns what Connect panicked with, nil when it did not.
func connectPanic(fn func()) (v any) {
	defer func() { v = recover() }()
	fn()
	return nil
}

// Ports: Routing/RouterTest::testDuplicateNamedRouteException
//
// Two routes under one name would make reverse routing pick one silently;
// routes are code, so the second Connect panics with the collection's
// *DuplicateNamedRouteError.
func TestConnectDuplicateNamePanics(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/", nil)
	b.Connect("/users/{name}", map[string]string{"controller": "Members", "action": "view"}, RouteOptions{Name: "test"})
	b.Connect("/users/{name}", map[string]string{"controller": "Members", "action": "view"}, RouteOptions{Name: "otherName"})
	v := connectPanic(func() {
		b.Connect("/users/{name}", map[string]string{"controller": "Members", "action": "view"}, RouteOptions{Name: "test"})
	})
	if v == nil {
		t.Fatal("a second route named test was connected")
	}
	err, ok := v.(error)
	var dup *DuplicateNamedRouteError
	if !ok || !errors.As(err, &dup) || dup.Name != "test" {
		t.Errorf("panic = %v, want a *DuplicateNamedRouteError for test", v)
	}
	if n := len(c.Routes()); n != 2 {
		t.Errorf("routes = %d, want 2", n)
	}
}

// A "" default is PHP's null, which isset() does not see: it cannot
// conflict with the scope's parameter, and a null action is "index".
func TestConnectEmptyDefaultIsNull(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/api", map[string]string{"controller": "Articles"})
	if v := connectPanic(func() {
		b.Connect("/feed", map[string]string{"controller": "", "action": "feed"}, RouteOptions{})
	}); v != nil {
		t.Fatalf("controller \"\" conflicted with the scope: %v", v)
	}
	r := b.Connect("/latest", map[string]string{"action": ""}, RouteOptions{})
	if got := r.Defaults()["action"]; got != "index" {
		t.Errorf("action = %q, want index", got)
	}
	if v := connectPanic(func() {
		b.Connect("/other", map[string]string{"controller": "Comments"}, RouteOptions{})
	}); v == nil {
		t.Error("a controller other than the scope's was accepted")
	}
}

// A Map entry with an empty Path routes the resource's own path, as
// CakePHP's array_filter drops an empty path: POST /articles reaches the
// mapped action.
func TestResourcesMapEmptyPathIsTheCollection(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Resources("Articles", ResourceOptions{
		Map:  []ResourceRoute{{Name: "bulk", Action: "bulkAdd", Methods: []string{"POST"}, Path: ""}},
		Only: []string{"bulk", "index"},
	}, nil)
	if got := templates(c); !slices.Equal(got, []string{"/articles", "/articles"}) {
		t.Fatalf("templates = %v", got)
	}
	if p := parseMethod(t, c, "/articles", "POST"); p.Controller != "Articles" || p.Action != "bulkAdd" {
		t.Errorf("POST /articles = %#v", p)
	}
	if p := parseMethod(t, c, "/articles", "GET"); p.Action != "index" {
		t.Errorf("GET /articles = %#v", p)
	}
}

// The method is what tells a resource's routes on one path apart; in
// CakePHP it is a route default that connect options cannot replace, so
// ConnectOptions.Methods must not turn DELETE /articles/1 into a view.
func TestResourcesConnectOptionsCannotOverrideMethods(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Resources("Articles", ResourceOptions{
		ConnectOptions: RouteOptions{Methods: []string{"GET", "DELETE"}},
	}, nil)
	for _, r := range c.Routes() {
		if slices.Equal(r.Methods(), []string{"GET", "DELETE"}) {
			t.Errorf("%s %v took the connect options' methods", r.Template(), r.Defaults())
		}
	}
	if p := parseMethod(t, c, "/articles/1", "DELETE"); p.Action != "delete" {
		t.Errorf("DELETE /articles/1 = %s", p.Action)
	}
	if p := parseMethod(t, c, "/articles/1", "GET"); p.Action != "view" {
		t.Errorf("GET /articles/1 = %s", p.Action)
	}
}

// Router::parseRequest($request) + $params: what was on the request
// before routing and the route does not set survives, such as a prefix an
// earlier middleware chose; what the route sets wins.
func TestRoutingMiddlewareKeepsEarlierParams(t *testing.T) {
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, RouteOptions{})
	earlier := &Params{Prefix: "Admin", Action: "ignored", Named: map[string]string{"_csrfToken": "tok"}}
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/articles", nil)).WithAttribute(ParamsAttribute, earlier)
	var got *Params
	_, err := NewRoutingMiddleware(c).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		got, _ = RequestParams(r)
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Prefix != "Admin" || got.Controller != "Articles" || got.Action != "index" {
		t.Errorf("params = %+v, want prefix Admin kept and the route's action", got)
	}
	if tok, _ := got.Get("_csrfToken"); tok != "tok" {
		t.Errorf("_csrfToken = %q", tok)
	}
	// A route with its own (null) prefix default keeps it null.
	c = NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Connect("/login", map[string]string{"controller": "Members", "action": "login", "prefix": ""}, RouteOptions{})
	req = cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/login", nil)).WithAttribute(ParamsAttribute, &Params{Prefix: "Admin"})
	_, err = NewRoutingMiddleware(c).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		got, _ = RequestParams(r)
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if got.Prefix != "" {
		t.Errorf("prefix = %q, want the route's null prefix", got.Prefix)
	}
}

// Browsers treat a backslash like a slash, so "/\evil.com" in a redirect
// would leave the site; URL keeps such a target a local path.
func TestURLLeadingBackslashStaysLocal(t *testing.T) {
	for _, target := range []string{`/\evil.com`, `\\evil.com`, `/\/evil.com`, `\/evil.com`, `/\\\evil.com/x`} {
		got := URL(target, false)
		if !strings.HasPrefix(got, "/") || strings.HasPrefix(got, "//") || strings.HasPrefix(got, `/\`) {
			t.Errorf("URL(%q) = %q, leaves the site", target, got)
		}
		if !strings.HasPrefix(got, "/evil.com") {
			t.Errorf("URL(%q) = %q, want /evil.com...", target, got)
		}
	}
	if got := URL("/articles//view", false); got != "/articles/view" {
		t.Errorf("URL = %q", got)
	}
}

// A route compiled at Connect must not change when the caller later
// reuses the maps and slices it passed in.
func TestRouteKeepsCopiesOfOptions(t *testing.T) {
	patterns := map[string]string{"id": `[0-9]+`}
	pass := []string{"id"}
	methods := []string{"GET"}
	c := NewRouteCollection()
	NewRouteBuilder(c, "/", nil).Connect("/articles/{id}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{Patterns: patterns, Pass: pass, Methods: methods})
	patterns["id"] = `[a-z]+`
	pass[0] = "other"
	methods[0] = "POST"
	r := c.Routes()[0]
	opts := r.Options()
	opts.Patterns["id"] = "x"
	opts.Pass[0] = "x"
	opts.Methods[0] = "DELETE"

	p := parseMethod(t, c, "/articles/7", "GET")
	if p.Action != "view" || !slices.Equal(p.Pass, []string{"7"}) {
		t.Errorf("params = %+v", p)
	}
	if _, err := c.Parse("/articles/abc", "GET", nil); err == nil {
		t.Error("the caller's pattern change reached the route")
	}
	o := r.Options()
	if o.Patterns["id"] != `[0-9]+` || o.Pass[0] != "id" || o.Methods[0] != "GET" {
		t.Errorf("Options() = %s", fmt.Sprint(o.Patterns, o.Pass, o.Methods))
	}
}
