package routing

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func TestRev158DoubleStarRefusesDotSegmentInNamedElement(t *testing.T) {
	r := mustRoute(t, "/{slug}/**", named("controller", "Files", "action", "view"), RouteOptions{})
	for _, slug := range []string{"x/..", "../x", "x/.", "./x", "a/../b", ".", ".."} {
		if got, ok := r.Match(URLArray{
			Controller: "Files",
			Action:     "view",
			Named:      named("slug", slug),
			Pass:       []string{"y"},
		}, MatchContext{}); ok {
			t.Errorf("slug %q matched %q, want refusal", slug, got)
		}
	}
	// Legitimate multi-segment slug without dot segments still matches.
	got, ok := r.Match(URLArray{
		Controller: "Files",
		Action:     "view",
		Named:      named("slug", "a/b"),
		Pass:       []string{"y"},
	}, MatchContext{})
	if !ok || got != "/a/b/y" {
		t.Errorf("safe slug matched (%q, %v), want (/a/b/y, true)", got, ok)
	}
}

func TestRev158HostRestrictedRouteCaseInsensitive(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/status", named("controller", "Api", "action", "status"), RouteOptions{Host: "api.example.com"})
	b.Connect("/sub", named("controller", "Sub", "action", "index"), RouteOptions{Host: "*.example.com"})

	for _, tc := range []struct {
		url        string
		controller string
	}{
		{"http://API.Example.com/status", "Api"},
		{"http://api.EXAMPLE.COM:8080/status", "Api"},
		{"http://FOO.Bar.Example.COM/sub", "Sub"},
	} {
		req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, tc.url, nil))
		p, err := c.ParseRequest(req)
		if err != nil || p == nil || p.Controller != tc.controller {
			t.Errorf("%s: got (%+v, %v), want controller %s", tc.url, p, err, tc.controller)
		}
	}

	// Non-matching host is still rejected.
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://OTHER.Example.com/status", nil))
	if _, err := c.ParseRequest(req); err == nil {
		t.Fatal("other host unexpectedly matched")
	}
}

func TestRev158ReverseRequestToArrayPreservesQueryOrder(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})

	p := &Params{Controller: "Posts", Action: "view", Pass: []string{"1"}}
	req := routerRequest("/Posts/view/1?z=1&a=2&m=3&z=4", "", p)

	got := c.ReverseRequestToArray(req)
	wantQuery := []QueryParam{{"z", "1"}, {"a", "2"}, {"m", "3"}, {"z", "4"}}
	if !reflect.DeepEqual(got.Query, wantQuery) {
		t.Fatalf("ReverseRequestToArray query = %+v, want %+v", got.Query, wantQuery)
	}

	reversed, err := c.ReverseRequest(req, false)
	if err != nil || reversed != "/Posts/view/1?z=1&a=2&m=3&z=4" {
		t.Fatalf("ReverseRequest = %q, %v; want /Posts/view/1?z=1&a=2&m=3&z=4", reversed, err)
	}
}

func TestRev158MethodRouteBuilderExtensionsAndMiddlewareWinOverSetOptions(t *testing.T) {
	c, b := newBuilder("/", nil)
	noop := cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		return next.Handle(req)
	})
	c.RegisterMiddleware("optMw", noop)
	c.RegisterMiddleware("builderMw", noop)
	c.RegisterMiddleware("explicitMw", noop)

	b.SetOptions(RouteOptions{
		Host:       "api.example.com",
		Extensions: []string{"xml"},
		Middleware: []string{"optMw"},
	})
	b.SetExtensions("json")
	b.ApplyMiddleware("builderMw")

	// Builder's extensions and middleware take precedence over SetOptions' on Method routes.
	r := b.Method(http.MethodGet, "/items", "Items::index", RouteOptions{})
	if !slices.Equal(r.Extensions(), []string{"json"}) {
		t.Errorf("Method route extensions = %v, want [json]", r.Extensions())
	}
	if !slices.Equal(r.Middleware(), []string{"builderMw"}) {
		t.Errorf("Method route middleware = %v, want [builderMw]", r.Middleware())
	}
	if r.Options().Host != "api.example.com" {
		t.Errorf("Method route lost SetOptions.Host: %q", r.Options().Host)
	}

	// Even when the builder has no extensions/middleware, SetOptions' do not bleed into Method routes.
	_, bEmpty := newBuilder("/", nil)
	bEmpty.SetOptions(RouteOptions{Extensions: []string{"xml"}, Middleware: []string{"optMw"}})
	rEmpty := bEmpty.Method(http.MethodPost, "/items", "Items::add", RouteOptions{})
	if len(rEmpty.Extensions()) != 0 || len(rEmpty.Middleware()) != 0 {
		t.Errorf("Method route with empty builder got ext=%v mw=%v, want empty", rEmpty.Extensions(), rEmpty.Middleware())
	}

	// Explicit opts on Method still win.
	rExplicit := b.Method(http.MethodPut, "/items", "Items::edit", RouteOptions{
		Extensions: []string{"csv"},
		Middleware: []string{"explicitMw"},
	})
	if !slices.Equal(rExplicit.Extensions(), []string{"csv"}) || !slices.Equal(rExplicit.Middleware(), []string{"explicitMw"}) {
		t.Errorf("Method explicit opts got ext=%v mw=%v", rExplicit.Extensions(), rExplicit.Middleware())
	}
}

func TestRev158URLArrayFromPathCallerPrecedence(t *testing.T) {
	// Caller's Pass, Named, and Ext take precedence over the short path's (CakePHP's unwrapShortString).
	got, err := URLArrayFromPath("Articles::view/1/2/slug=from-path/only=path", URLArray{
		Pass:  []string{"99"},
		Named: named("slug", "from-caller", "extra", "yes"),
		Ext:   "json",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := URLArray{
		Controller: "Articles",
		Action:     "view",
		NoPlugin:   true,
		NoPrefix:   true,
		Pass:       []string{"99", "2"},
		Named:      named("slug", "from-caller", "only", "path", "extra", "yes"),
		Ext:        "json",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("URLArrayFromPath = %+v, want %+v", got, want)
	}

	// Conflicting dispatch fields are rejected just like expandRoutePath.
	if _, err := URLArrayFromPath("Articles::view", URLArray{Controller: "Other"}); !errors.Is(err, ErrInvalidRoute) {
		t.Errorf("conflicting Controller err = %v, want ErrInvalidRoute", err)
	}
}

func TestRev158RouteAttributeConstantAndEntityRoute(t *testing.T) {
	if RouteAttribute != "route" {
		t.Fatalf("RouteAttribute = %q, want \"route\"", RouteAttribute)
	}
	c, b := newBuilder("/", nil)
	b.SetRouteClass(EntityRouteClass)
	b.Connect("/articles/{category_id}/{slug}", named("controller", "Articles", "action", "view"), RouteOptions{Name: "article"})

	// RouteCollection.Match surfaces MatchEntity's error instead of panicking.
	_, err := c.Match(URLArray{Name: "article", Entity: 42}, MatchContext{})
	if !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("RouteCollection.Match invalid entity err = %v, want ErrInvalidRoute", err)
	}

	// Nil pointer entity is rejected cleanly without panicking inside reflection.
	var nilArticle *routeArticle
	_, err = c.Match(URLArray{Name: "article", Entity: nilArticle}, MatchContext{})
	if !errors.Is(err, ErrInvalidRoute) {
		t.Fatalf("RouteCollection.Match nil entity err = %v, want ErrInvalidRoute", err)
	}
}
