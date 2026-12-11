package routing

import (
	"errors"
	"testing"
)

func redirectBuilder(t *testing.T, base string) *RouteBuilder {
	t.Helper()
	setFullBase(t, base)
	b := NewRouteBuilder(NewRouteCollection(), "/", nil)
	b.Fallbacks(nil)
	return b
}

func assertRedirect(t *testing.T, r RouteParser, path, location string, status int) {
	t.Helper()
	p, err := r.Parse(path, "GET")
	var e *RedirectError
	if p != nil || !errors.As(err, &e) || e.Error() != location || e.StatusCode() != status {
		t.Fatalf("Parse(%q) = %v, %v; want %d %q", path, p, err, status, location)
	}
}

// Redirects participate only in forward matching and leave unrelated paths available.
// Ports: Routing/Route/RedirectRouteTest::testMatch, Routing/Route/RedirectRouteTest::testParseMiss, Routing/Route/RedirectRouteTest::testSetStatus
func TestRedirectSelection(t *testing.T) {
	b := redirectBuilder(t, "http://localhost")
	r := b.Redirect("/home", named("controller", "Posts"), RouteOptions{}).(*RedirectRoute)
	assertMatchCases(t, r, m(URLArray{Controller: "Posts", Action: "index"}, noMatch))
	for _, path := range []string{"/nope", "/homes"} {
		if p, err := r.Parse(path, ""); p != nil || err != nil {
			t.Fatalf("%s: %v, %v", path, p, err)
		}
	}
	if r.SetStatus(302) != r || r.Options().Status != 302 {
		t.Fatal(r.Options())
	}
}

// Literal destinations and reverse-routed targets both produce the configured redirect code.
// Ports: Routing/Route/RedirectRouteTest::testParseSimple, Routing/Route/RedirectRouteTest::testParseArray, Routing/Route/RedirectRouteTest::testParseAbsolute, Routing/Route/RedirectRouteTest::testParseRedirectOption, Routing/Route/RedirectRouteTest::testParseStatusCode
func TestRedirectTargets(t *testing.T) {
	for _, tc := range []struct {
		template, path string
		target         any
		status         int
		want           string
		code           int
	}{
		{"/home", "/home", named("controller", "Posts"), 0, "http://localhost/Posts", 301},
		{"/home", "/home", named("controller", "Posts", "action", "index"), 0, "http://localhost/Posts", 301},
		{"/google", "/google", "http://google.com", 0, "http://google.com", 301},
		{"/home", "/home", URLArray{Controller: "Posts"}, 0, "http://localhost/Posts", 301},
		{"/posts/*", "/posts/2", named("controller", "Posts", "action", "view"), 302, "http://localhost/Posts/view", 302},
	} {
		b := redirectBuilder(t, "http://localhost")
		assertRedirect(t, b.Redirect(tc.template, tc.target, RouteOptions{Status: tc.status}), tc.path, tc.want, tc.code)
	}
}

// Redirect persistence forwards path arguments while preserving the configured destination action.
// Ports: Routing/Route/RedirectRouteTest::testParsePersist, Routing/Route/RedirectRouteTest::testParsePersistBaseDirectory, Routing/Route/RedirectRouteTest::testParsePersistPassedArgs, Routing/Route/RedirectRouteTest::testParseNoPersistPassedArgs, Routing/Route/RedirectRouteTest::testParsePersistStringUrl
func TestRedirectPersistArguments(t *testing.T) {
	for _, tc := range []struct {
		base, template, path string
		target               any
		persist              []string
		want                 string
	}{
		{"http://localhost", "/posts/*", "/posts/2", named("controller", "Posts", "action", "view"), []string{}, "http://localhost/Posts/view/2"},
		{"http://localhost/basedir", "/posts/*", "/posts/2", named("controller", "Posts", "action", "view"), []string{}, "http://localhost/basedir/Posts/view/2"},
		{"http://localhost", "/my_controllers/{action}/*", "/my_controllers/do_something/passme", named("controller", "Tags", "action", "add"), []string{}, "http://localhost/Tags/add/passme"},
		{"http://localhost", "/my_controllers/{action}/*", "/my_controllers/do_something/passme", named("controller", "Tags", "action", "add"), nil, "http://localhost/Tags/add"},
		{"http://localhost", "/posts/*", "/posts/2", "/test", []string{}, "http://localhost/test"},
	} {
		b := redirectBuilder(t, tc.base)
		assertRedirect(t, b.Redirect(tc.template, tc.target, RouteOptions{Persist: tc.persist}), tc.path, tc.want, 301)
	}
}

// An application mounted under a sub-path redirects within it: the
// request's base is written before a reverse-routed target with its
// persisted arguments, as testParsePersistBaseDirectory's request base.
func TestRedirectPersistRequestBase(t *testing.T) {
	setFullBase(t, "http://localhost")
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/", nil)
	b.Redirect("/posts/*", named("controller", "Posts", "action", "view"), RouteOptions{Persist: []string{}})
	b.Fallbacks(nil)
	p, err := c.ParseRequest(routerRequest("/posts/2", "/basedir", nil))
	var e *RedirectError
	if p != nil || !errors.As(err, &e) || e.Location != "http://localhost/basedir/Posts/view/2" || e.StatusCode() != 301 {
		t.Fatalf("ParseRequest = %v, %v", p, err)
	}
}

// A persistent language selects a more specific target route when one exists.
// Ports: Routing/Route/RedirectRouteTest::testParsePersistPatterns, Routing/Route/RedirectRouteTest::testParsePersistMatchesAnotherRoute
func TestRedirectPersistElements(t *testing.T) {
	b := redirectBuilder(t, "http://localhost")
	opts := RouteOptions{Persist: []string{"lang"}, Patterns: named("lang", "(nl|en)")}
	d := named("controller", "Tags", "action", "add")
	r := b.Redirect("/{lang}/my_controllers", d, opts)
	assertRedirect(t, r, "/nl/my_controllers/", "http://localhost/Tags/add", 301)
	b.Connect("/{lang}/preferred_controllers", d, opts)
	assertRedirect(t, r, "/nl/my_controllers/", "http://localhost/nl/preferred_controllers", 301)
}

// A redirect connected inside a prefix or plugin scope goes to the
// scope's route: RouteBuilder::redirect connects through connect(), whose
// `$defaults += $this->_params + ['plugin' => null]` makes the redirect
// target carry the scope, so an admin redirect stays in the admin area.
func TestRedirectCarriesScopeParams(t *testing.T) {
	for _, target := range []any{named("controller", "Posts"), URLArray{Controller: "Posts"}} {
		b := redirectBuilder(t, "http://localhost")
		var prefixed, plugin RouteParser
		b.Prefix("Admin", nil, func(a *RouteBuilder) {
			prefixed = a.Redirect("/old", target, RouteOptions{})
			a.Fallbacks(DashedRouteClass)
		})
		b.Plugin("Blog", nil, func(p *RouteBuilder) {
			plugin = p.Redirect("/old", target, RouteOptions{})
			p.Fallbacks(DashedRouteClass)
		})
		assertRedirect(t, prefixed, "/admin/old", "http://localhost/admin/posts", 301)
		assertRedirect(t, plugin, "/blog/old", "http://localhost/blog/posts", 301)
	}
}

// contextRedirect is a custom redirect class: it records what it was
// built with and the context it parsed in.
type contextRedirect struct {
	*Route
	defaults map[string]string
	ctx      *MatchContext
}

func (r *contextRedirect) ParseContext(path, method string, ctx MatchContext) (*Params, error) {
	p, err := r.Parse(path, method)
	if p != nil {
		*r.ctx = ctx
	}
	return p, err
}

// A custom redirect class gets the redirect target as its defaults, as
// RouteBuilder::redirect passes ['redirect' => $url] or the array URL
// (with the scope's params) to the route class, and parses with the
// request's context through ContextParser, as the built-in one does.
func TestRedirectCustomClassGetsTarget(t *testing.T) {
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/", nil)
	var got []*contextRedirect
	var seen MatchContext
	class := func(tpl string, d map[string]string, o RouteOptions) (RouteParser, error) {
		r, err := NewRoute(tpl, d, o)
		if err != nil {
			return nil, err
		}
		cr := &contextRedirect{Route: r, defaults: d, ctx: &seen}
		got = append(got, cr)
		return cr, nil
	}
	b.Redirect("/old", "/forums", RouteOptions{RedirectClass: class})
	b.Prefix("Admin", nil, func(a *RouteBuilder) {
		a.Redirect("/posts", named("controller", "Articles"), RouteOptions{RedirectClass: class})
	})
	if len(got) != 2 || got[0].defaults["redirect"] != "/forums" {
		t.Fatalf("string target defaults %+v", got)
	}
	if d := got[1].defaults; d["controller"] != "Articles" || d["prefix"] != "Admin" || d["action"] != "index" {
		t.Fatalf("array target defaults %v", d)
	}
	if _, err := c.ParseRequest(routerRequest("/old", "/sub", nil)); err != nil {
		t.Fatal(err)
	}
	if seen.Request == nil || seen.Base != "/sub" {
		t.Fatalf("custom redirect parsed without the request context: %+v", seen)
	}
}

// NewRedirectRoute builds the built-in redirect from defaults, so a
// custom class can wrap it: a "redirect" default is a literal target,
// anything else a routing array.
func TestNewRedirectRouteFromDefaults(t *testing.T) {
	setFullBase(t, "http://localhost")
	c := NewRouteCollection()
	b := NewRouteBuilder(c, "/", nil)
	b.Fallbacks(DashedRouteClass)
	lit, err := NewRedirectRoute(c, "/old", named("redirect", "/forums"), RouteOptions{})
	if err != nil {
		t.Fatal(err)
	}
	assertRedirect(t, lit, "/old", "http://localhost/forums", 301)
	arr, err := NewRedirectRoute(c, "/old", named("controller", "Posts", "action", "view"), RouteOptions{Status: 302})
	if err != nil {
		t.Fatal(err)
	}
	assertRedirect(t, arr, "/old", "http://localhost/posts/view", 302)
}
