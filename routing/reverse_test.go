package routing

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// collectionContext is the request context RouteCollectionTest matches in.
var collectionContext = MatchContext{Base: "/", Scheme: "http", Host: "example.org"}

func newBuilder(path string, params map[string]string) (*RouteCollection, *RouteBuilder) {
	c := NewRouteCollection()
	return c, NewRouteBuilder(c, path, params)
}

func assertCollectionMatch(t *testing.T, c *RouteCollection, u URLArray, want string) {
	t.Helper()
	got, err := c.Match(u, collectionContext)
	if err != nil || got != want {
		t.Errorf("Match(%+v) = %q, %v; want %q", u, got, err, want)
	}
}

// The collection finds the route for a URL array by the route names it
// could have, and trims the slashes of the URL it writes.
//
// Ports: Routing/RouteCollectionTest::testMatch, Routing/RouteCollectionTest::testMatchPlugin
func TestRouteCollectionMatch(t *testing.T) {
	c, b := newBuilder("/b", nil)
	b.Connect("/", map[string]string{"controller": "Articles"}, RouteOptions{})
	b.Connect("/{id}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{})
	assertCollectionMatch(t, c, URLArray{Controller: "Articles", Action: "index"}, "b")
	assertCollectionMatch(t, c, URLArray{Controller: "Articles", Action: "view", Named: named("id", "thing")}, "b/thing")

	c, b = newBuilder("/contacts", map[string]string{"plugin": "Contacts"})
	b.Connect("/", map[string]string{"controller": "Contacts"}, RouteOptions{})
	assertCollectionMatch(t, c, URLArray{Plugin: "Contacts", Controller: "Contacts", Action: "index"}, "contacts")
}

// A URL array no route can write is an error that names it, a 404.
//
// Ports: Routing/RouteCollectionTest::testMatchError
func TestRouteCollectionMatchError(t *testing.T) {
	c, b := newBuilder("/b", nil)
	b.Connect("/", map[string]string{"controller": "Articles"}, RouteOptions{})
	_, err := c.Match(URLArray{Controller: "Articles", Action: "add"}, collectionContext)
	var missing *MissingRouteError
	if !errors.As(err, &missing) || missing.StatusCode() != http.StatusNotFound {
		t.Fatalf("err = %v, want a MissingRouteError", err)
	}
	if want := "A route matching `{\"controller\":\"Articles\",\"action\":\"add\"}` could not be found."; err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
}

// A named route is found by its name directly; its defaults fill the URL
// array, and its URL is returned as written.
//
// Ports: Routing/RouteCollectionTest::testMatchNamed
func TestRouteCollectionMatchNamed(t *testing.T) {
	c, b := newBuilder("/b", nil)
	b.Connect("/", map[string]string{"controller": "Articles"}, RouteOptions{})
	b.Connect("/{id}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{Name: "article:view"})
	assertCollectionMatch(t, c, URLArray{Name: "article:view", Named: named("id", "2")}, "/b/2")
	assertCollectionMatch(t, c, URLArray{Controller: "Articles", Action: "view", Named: named("id", "2")}, "b/2")
}

// A named route that cannot write the URL, and a name no route has, are
// errors; the first says what was passed.
//
// Ports: Routing/RouteCollectionTest::testMatchNamedError, Routing/RouteCollectionTest::testMatchNamedMissingError
func TestRouteCollectionMatchNamedErrors(t *testing.T) {
	c, b := newBuilder("/b", nil)
	b.Connect("/{lang}/articles", map[string]string{"controller": "Articles"}, RouteOptions{Name: "fail"})
	_, err := c.Match(URLArray{Name: "fail", Controller: "Articles"}, collectionContext)
	var missing *MissingRouteError
	want := "A named route was found for `fail`, but matching failed. Passed parameters: `{\"controller\":\"Articles\"}`."
	if !errors.As(err, &missing) || err.Error() != want {
		t.Errorf("err = %v, want %q", err, want)
	}

	c, b = newBuilder("/b", nil)
	b.Connect("/{id}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{Name: "article:view"})
	if _, err := c.Match(URLArray{Name: "derp"}, collectionContext); !errors.As(err, &missing) || missing.URL != "derp" {
		t.Errorf("err = %v, want a MissingRouteError for derp", err)
	}
}

// A URL array with a prefix tries the prefixed route names first, so a
// prefixed route wins over an unprefixed one connected earlier.
//
// Ports: Routing/RouteCollectionTest::testMatchPrefixSpecificity
func TestRouteCollectionMatchPrefixSpecificity(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{action}/*", map[string]string{"controller": "Users"}, RouteOptions{})
	b.Connect("/admin/{controller}", map[string]string{"prefix": "Admin", "action": "index"}, RouteOptions{})
	assertCollectionMatch(t, c, URLArray{Prefix: "Admin", Controller: "Users", Action: "index"}, "admin/Users")
	assertCollectionMatch(t, c, URLArray{Controller: "Users", Action: "index"}, "index")
}

// Named routes are listed by name; a name can be given to one route only.
//
// Ports: Routing/RouteCollectionTest::testNamed, Routing/RouteCollectionTest::testAddingDuplicateNamedRoutes, Routing/RouteCollectionTest::testAddingRoutes
func TestRouteCollectionNamed(t *testing.T) {
	c, b := newBuilder("/l", nil)
	b.Connect("/{controller}", map[string]string{"action": "index"}, RouteOptions{Name: "cntrl"})
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	all := c.Named()
	if len(all) != 1 || all["cntrl"] == nil || all["cntrl"].Template() != "/l/{controller}" {
		t.Errorf("Named() = %v", all)
	}

	c = NewRouteCollection()
	one := mustRoute(t, "/pages/*", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{Name: "test"})
	two := mustRoute(t, "/", map[string]string{"controller": "Dashboards", "action": "display"}, RouteOptions{Name: "test"})
	if err := c.Add(one); err != nil {
		t.Fatal(err)
	}
	err := c.Add(two)
	var dup *DuplicateNamedRouteError
	if !errors.As(err, &dup) || err.Error() != "A route named `test` has already been connected to `/pages/*`." {
		t.Errorf("err = %v, want a DuplicateNamedRouteError", err)
	}
	if routes := c.Routes(); len(routes) != 1 || routes[0] != RouteParser(one) {
		t.Errorf("Routes() = %v, want only the first route", routes)
	}

	c = NewRouteCollection()
	three := mustRoute(t, "/", map[string]string{"controller": "Dashboards", "action": "display"}, RouteOptions{})
	for _, r := range []RouteParser{one, three} {
		if err := c.Add(r); err != nil {
			t.Fatal(err)
		}
	}
	if routes := c.Routes(); len(routes) != 2 || routes[0] != RouteParser(one) || routes[1] != RouteParser(three) {
		t.Errorf("Routes() = %v", routes)
	}
}

func assertURL(t *testing.T, c *RouteCollection, ctx MatchContext, u URLArray, want string) {
	t.Helper()
	got, err := c.URL(u, ctx)
	if err != nil || got != want {
		t.Errorf("URL(%+v) = %q, %v; want %q", u, got, err, want)
	}
}

// requestContext is the context of a request with these routing params.
func requestContext(p *Params) MatchContext { return MatchContext{Params: p} }

// URL arrays are how links name their target; the current request fills
// in what a link leaves out (the controller for an action-only link).
//
// Ports: Routing/RouterTest::testUrlGenerationBasic
func TestURLGenerationBasic(t *testing.T) {
	const id = `[0-9]+`
	c, b := newBuilder("/", nil)
	b.Connect("/", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{PassDefaults: []string{"home"}})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Pages", Action: "display", Pass: []string{"home"}}, "/")
	b.Connect("/pages/*", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Pages", Action: "display", Pass: []string{"about"}}, "/pages/about")

	c, b = newBuilder("/", nil)
	b.Connect("/{plugin}/{id}/*", map[string]string{"controller": "Posts", "action": "view"}, RouteOptions{Patterns: map[string]string{"id": id}})
	assertURL(t, c, MatchContext{}, URLArray{Plugin: "CakePlugin", Controller: "Posts", Action: "view", Named: named("id", "1")}, "/CakePlugin/1")
	assertURL(t, c, MatchContext{}, URLArray{Plugin: "CakePlugin", Controller: "Posts", Action: "view", Named: named("id", "1"), Pass: []string{"0"}}, "/CakePlugin/1/0")

	c, b = newBuilder("/", nil)
	b.Connect("/{controller}/{action}/{id}", nil, RouteOptions{Patterns: map[string]string{"id": id}})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Posts", Action: "view", Named: named("id", "1")}, "/Posts/view/1")

	c, b = newBuilder("/", nil)
	b.Connect("/{controller}/{id}", map[string]string{"action": "view"}, RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Posts", Action: "view", Named: named("id", "1")}, "/Posts/1")
	b.Connect("/view/*", map[string]string{"controller": "Posts", "action": "view"}, RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Posts", Action: "view", Pass: []string{"1"}}, "/view/1")

	c, b = newBuilder("/", nil)
	b.Connect("/{controller}/{action}", nil, RouteOptions{})
	assertURL(t, c, requestContext(&Params{Controller: "Members", Action: "index"}), URLArray{Action: "login"}, "/Members/login")

	c, b = newBuilder("/", nil)
	b.Connect("/contact/{action}", map[string]string{"plugin": "Contact", "controller": "Contact"}, RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Plugin: "Contact", Controller: "Contact", Action: "me"}, "/contact/me")

	c, b = newBuilder("/", nil)
	b.Connect("/{controller}", map[string]string{"action": "index"}, RouteOptions{})
	ctx := requestContext(&Params{Plugin: "Myplugin", Controller: "Mycontroller", Action: "index"})
	assertURL(t, c, ctx, URLArray{NoPlugin: true, Controller: "Myothercontroller"}, "/Myothercontroller")
}

// Named routes are written from their name and their own elements; the
// query, a full base URL and a fragment are added around them.
//
// Ports: Routing/RouterTest::testUrlGenerationNamedRoute
func TestURLGenerationNamedRoute(t *testing.T) {
	setFullBase(t, "http://localhost")
	c, b := newBuilder("/", nil)
	b.Connect("/users", map[string]string{"controller": "Users", "action": "index"}, RouteOptions{Name: "users-index"})
	b.Connect("/users/{name}", map[string]string{"controller": "Users", "action": "view"}, RouteOptions{Name: "test"})
	b.Connect("/view/*", map[string]string{"action": "view"}, RouteOptions{Name: "Articles::view"})

	assertURL(t, c, MatchContext{}, URLArray{Name: "test", Named: named("name", "mark")}, "/users/mark")
	assertURL(t, c, MatchContext{}, URLArray{Name: "test", Named: named("name", "mark"),
		Query: []QueryParam{{"page", "1"}, {"sort", "title"}, {"dir", "desc"}}}, "/users/mark?page=1&sort=title&dir=desc")
	assertURL(t, c, MatchContext{}, URLArray{Name: "Articles::view"}, "/view/")
	assertURL(t, c, MatchContext{}, URLArray{Name: "Articles::view", Pass: []string{"1"}}, "/view/1")
	assertURL(t, c, MatchContext{}, URLArray{Name: "Articles::view", Full: true, Pass: []string{"1"}}, "http://localhost/view/1")
	assertURL(t, c, MatchContext{}, URLArray{Name: "Articles::view", Pass: []string{"1"}, Fragment: "frag"}, "/view/1#frag")
}

// A name no route has is an error, not a guessed URL.
//
// Ports: Routing/RouterTest::testNamedRouteException
func TestURLNamedRouteMissing(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/users/{name}", map[string]string{"controller": "Users", "action": "view"}, RouteOptions{Name: "test"})
	_, err := c.URL(URLArray{Name: "junk", Named: named("name", "mark")}, MatchContext{})
	var missing *MissingRouteError
	if !errors.As(err, &missing) {
		t.Errorf("err = %v, want a MissingRouteError", err)
	}
}

// Inside a prefix, links stay in it unless they name another prefix or
// leave it (NoPrefix): an admin page links to admin pages by default.
//
// Ports: Routing/RouterTest::testPrefixRoutePersistence, Routing/RouterTest::testUrlWritingWithPrefixes
func TestURLPrefixPersistence(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/protected/{controller}/{action}", map[string]string{"prefix": "Protected"}, RouteOptions{})
	b.Connect("/{controller}/{action}", nil, RouteOptions{})
	ctx := requestContext(&Params{Controller: "Images", Action: "index", Prefix: "Protected"})
	assertURL(t, c, ctx, URLArray{Prefix: "Protected", Controller: "Images", Action: "add"}, "/protected/Images/add")
	assertURL(t, c, ctx, URLArray{Controller: "Images", Action: "add"}, "/protected/Images/add")
	assertURL(t, c, ctx, URLArray{Controller: "Images", Action: "add", NoPrefix: true}, "/Images/add")

	c, b = newBuilder("/", nil)
	b.Connect("/company/{controller}/{action}/*", map[string]string{"prefix": "Company"}, RouteOptions{})
	b.Connect("/{action}", map[string]string{"controller": "Members"}, RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Members", Action: "login", Prefix: "Company"}, "/company/Members/login")
	ctx = requestContext(&Params{Controller: "Members", Action: "login", Prefix: "Company"})
	assertURL(t, c, ctx, URLArray{Controller: "Members", Action: "login", NoPrefix: true}, "/login")
}

// A route's persistent elements (a language) are carried from the current
// request into every link it writes.
//
// Ports: Routing/RouterTest::testUrlParamPersistence
func TestURLParamPersistence(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{lang}/{controller}/{action}/*", nil, RouteOptions{Persist: []string{"lang"}})
	ctx := requestContext(&Params{Controller: "Posts", Action: "index", Named: map[string]string{"lang": "en"}})
	assertURL(t, c, ctx, URLArray{Controller: "Tasks", Action: "edit", Pass: []string{"1234"}}, "/en/Tasks/edit/1234")
}

// A link can leave the current plugin while keeping the current prefix.
//
// Ports: Routing/RouterTest::testCanLeavePlugin
func TestURLCanLeavePlugin(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/admin/{controller}", map[string]string{"action": "index", "prefix": "Admin"}, RouteOptions{})
	b.Connect("/admin/{controller}/{action}/*", map[string]string{"prefix": "Admin"}, RouteOptions{})
	ctx := requestContext(&Params{Prefix: "Admin", Plugin: "this", Controller: "Interesting", Action: "index"})
	assertURL(t, c, ctx, URLArray{NoPlugin: true, Controller: "Posts", Action: "index"}, "/admin/Posts")
}

// Within a request, URLFor reverse routes with the routes that served it
// and the request's own parameters; full URLs come from the full base URL,
// not from the Host header the client sent.
func TestURLForRequest(t *testing.T) {
	setFullBase(t, "https://example.com")
	c, b := newBuilder("/", nil)
	b.Prefix("Admin", nil, func(b *RouteBuilder) { b.Fallbacks(nil) })
	b.Fallbacks(nil)

	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://evil.test/admin/suppliers/view/3", nil))
	if _, err := URLFor(req, URLArray{Controller: "Products"}); !errors.Is(err, ErrNoRoutes) {
		t.Errorf("URLFor outside RoutingMiddleware: err = %v, want ErrNoRoutes", err)
	}
	var urls []string
	_, err := NewRoutingMiddleware(c).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		for _, u := range []URLArray{
			{Controller: "Products", Action: "view", Pass: []string{"5"}},
			{Controller: "Products", Action: "view", Pass: []string{"5"}, NoPrefix: true},
			{Action: "edit", Pass: []string{"3"}, Full: true},
			{Controller: "Suppliers", Scheme: "http", Full: true},
		} {
			got, err := URLFor(r, u)
			if err != nil {
				return nil, err
			}
			urls = append(urls, got)
		}
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"/admin/Products/view/5",
		"/Products/view/5",
		"https://example.com/admin/suppliers/edit/3",
		"http://example.com/admin/Suppliers",
	}
	if strings.Join(urls, " ") != strings.Join(want, " ") {
		t.Errorf("URLs = %q, want %q", urls, want)
	}
}

// An absolute URL (a Scheme, Host or Port) never takes its host from the
// request: the Host header is the client's to choose, so a link or a
// redirect built from it could point at any site. Without a full base URL
// such a URL is an error; with one, its host and path are used.
func TestURLAbsoluteNeverFromRequest(t *testing.T) {
	setFullBase(t, "")
	c, b := newBuilder("/", nil)
	b.Fallbacks(nil)

	route := func(base string, urls ...URLArray) ([]string, []error) {
		setFullBase(t, base)
		hr := httptest.NewRequest(http.MethodGet, "https://evil.example:8443/articles/index", nil)
		hr.Header.Set("X-Forwarded-Host", "evil.example")
		hr.Header.Set("X-Forwarded-Proto", "https")
		req := cakehttp.NewServerRequest(hr)
		var got []string
		var errs []error
		_, err := NewRoutingMiddleware(c).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			for _, u := range urls {
				out, err := URLFor(r, u)
				got = append(got, out)
				errs = append(errs, err)
			}
			return cakehttp.NewResponse(), nil
		}))
		if err != nil {
			t.Fatal(err)
		}
		return got, errs
	}

	got, errs := route("",
		URLArray{Controller: "Articles", Action: "index", Scheme: "https"},
		URLArray{Controller: "Articles", Action: "index", Port: 8443},
		URLArray{Controller: "Articles", Action: "index", Scheme: "https", Full: true},
		URLArray{Controller: "Articles", Action: "index", Full: true},
	)
	for i := range 3 {
		if !errors.Is(errs[i], ErrNoHost) || strings.Contains(got[i], "evil") {
			t.Errorf("URL %d without a full base URL = %q, %v; want ErrNoHost", i, got[i], errs[i])
		}
	}
	if got[3] != "/Articles" || errs[3] != nil {
		t.Errorf("Full URL without a full base URL = %q, %v; want the path /Articles", got[3], errs[3])
	}

	got, errs = route("https://ex.com/app",
		URLArray{Controller: "Articles", Action: "index", Scheme: "https", Full: true},
		URLArray{Controller: "Articles", Action: "index", Scheme: "http"},
		URLArray{Controller: "Articles", Action: "index", Port: 8080},
		URLArray{Controller: "Articles", Action: "index", Host: "other.example"},
		URLArray{Controller: "Articles", Action: "index", Full: true},
		URLArray{Controller: "Articles", Action: "index"},
	)
	want := []string{
		"https://ex.com/app/Articles",
		"http://ex.com/app/Articles",
		"https://ex.com:8080/app/Articles",
		"https://other.example/Articles",
		"https://ex.com/app/Articles",
		"/Articles",
	}
	for i := range want {
		if got[i] != want[i] || errs[i] != nil {
			t.Errorf("URL %d = %q, %v; want %q", i, got[i], errs[i], want[i])
		}
	}

	got, errs = route("http://[::1]:8765", URLArray{Controller: "Articles", Action: "index", Scheme: "http"})
	if got[0] != "http://[::1]:8765/Articles" || errs[0] != nil {
		t.Errorf("IPv6 full base URL: %q, %v", got[0], errs[0])
	}
}

// Outside a request (the zero MatchContext) an absolute URL takes its
// host from the full base URL, and is an error without one, never
// "https:///...".
func TestCollectionURLAbsoluteWithoutContext(t *testing.T) {
	setFullBase(t, "")
	c, b := newBuilder("/", nil)
	b.Fallbacks(nil)
	u := URLArray{Controller: "Articles", Action: "index", Scheme: "https"}
	if out, err := c.URL(u, MatchContext{}); !errors.Is(err, ErrNoHost) {
		t.Errorf("URL = %q, %v; want ErrNoHost", out, err)
	}
	if out, err := c.Match(u, MatchContext{}); !errors.Is(err, ErrNoHost) {
		t.Errorf("Match = %q, %v; want ErrNoHost", out, err)
	}
	setFullBase(t, "http://ex.com")
	if out, err := c.URL(u, MatchContext{}); out != "https://ex.com/Articles" || err != nil {
		t.Errorf("URL with a full base URL = %q, %v", out, err)
	}
}

// Element values come from records and requests (slugs, persisted
// languages), so they must not be able to move into the query or the
// fragment, point the link at another host, or fill another placeholder.
// CakePHP inserts them raw; gocake encodes them (REV-37, specs/routing.md).
func TestURLElementValuesStayInTheirSegment(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/articles/{slug}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{})
	b.Connect("/go/{slug}", map[string]string{"controller": "Go", "action": "view"}, RouteOptions{})
	b.Connect("/{slug}/{id}", map[string]string{"controller": "Pages", "action": "view"}, RouteOptions{})
	b.Connect("/files/{path}", map[string]string{"controller": "Files", "action": "view"}, RouteOptions{Patterns: map[string]string{"path": ".+"}})

	cases := []struct {
		u    URLArray
		want string
	}{
		{URLArray{Controller: "Articles", Action: "view", Named: named("slug", "a?b#c")}, "/articles/a%3Fb%23c"},
		{URLArray{Controller: "Go", Action: "view", Named: named("slug", "https:////evil.com")}, "/go/https%3A%2F%2F%2F%2Fevil.com"},
		{URLArray{Controller: "Pages", Action: "view", Named: named("slug", "{id}", "id", "5")}, "/%7Bid%7D/5"},
		{URLArray{Controller: "Pages", Action: "view", Named: named("slug", "*", "id", "5")}, "/%2A/5"},
		// A pattern that allows "/" keeps it, but slash runs collapse, so
		// no protocol-relative "//host" can come out of it.
		{URLArray{Controller: "Files", Action: "view", Named: named("path", "a/b c")}, "/files/a/b%20c"},
		{URLArray{Controller: "Files", Action: "view", Named: named("path", "///evil.com")}, "/files/evil.com"},
	}
	for _, tc := range cases {
		got, err := c.URL(tc.u, MatchContext{})
		if err != nil || got != tc.want {
			t.Errorf("URL(%+v) = %q, %v; want %q", tc.u, got, err, tc.want)
		}
	}

	// A template that starts with its element cannot be turned into an
	// absolute or protocol-relative URL either.
	r := mustRoute(t, "/{slug}", map[string]string{"controller": "Go", "action": "view"}, RouteOptions{Patterns: map[string]string{"slug": ".+"}})
	for _, slug := range []string{"https:////evil.com", "//evil.com", "///evil.com", `\evil.com`} {
		got, ok := r.Match(URLArray{Controller: "Go", Action: "view", Named: named("slug", slug)}, MatchContext{})
		if !ok || hasScheme(got) || strings.HasPrefix(got, "//") || strings.ContainsAny(got, `\:`) {
			t.Errorf("Match(slug %q) = %q, %v; want a path on this host", slug, got, ok)
		}
	}

	// A persisted value comes from the request path, decoded.
	c, b = newBuilder("/", nil)
	b.Connect("/{lang}/articles", map[string]string{"controller": "Articles", "action": "index"}, RouteOptions{Persist: []string{"lang"}})
	ctx := MatchContext{Params: mustParseURL(t, c, "/%5Cevil.com/articles")}
	got, err := c.URL(URLArray{Controller: "Articles", Action: "index"}, ctx)
	if err != nil || got != "/%5Cevil.com/articles" {
		t.Errorf("URL with persisted lang = %q, %v; want %q", got, err, "/%5Cevil.com/articles")
	}
}
