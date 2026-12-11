package routing

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// Leaving the plugin or prefix ('plugin' => null, 'prefix' => false) is
// kept when a named route is asked for: a route whose defaults put it in
// a plugin or prefix does not match, as in CakePHP, instead of quietly
// writing a URL into the area the caller asked to leave.
func TestNamedRouteLeavingPrefixOrPluginDoesNotMatch(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/admin/articles", map[string]string{"prefix": "Admin", "controller": "Articles", "action": "index"}, RouteOptions{Name: "admin-articles"})
	b.Connect("/blog/posts", map[string]string{"plugin": "Blog", "controller": "Posts", "action": "index"}, RouteOptions{Name: "blog-posts"})
	b.Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, RouteOptions{Name: "articles"})

	for _, u := range []URLArray{
		{Name: "admin-articles", NoPrefix: true},
		{Name: "blog-posts", NoPlugin: true},
	} {
		_, err := c.URL(u, MatchContext{})
		var missing *MissingRouteError
		if !errors.As(err, &missing) {
			t.Errorf("URL(%+v) err = %v, want a MissingRouteError", u, err)
		}
	}
	assertURL(t, c, MatchContext{}, URLArray{Name: "admin-articles"}, "/admin/articles")
	assertURL(t, c, MatchContext{}, URLArray{Name: "articles", NoPrefix: true, NoPlugin: true}, "/articles")

	_, err := c.URL(URLArray{Name: "admin-articles", NoPrefix: true, NoPlugin: true}, MatchContext{})
	want := "A named route was found for `admin-articles`, but matching failed. Passed parameters: `{\"plugin\":null,\"prefix\":false}`."
	if err == nil || err.Error() != want {
		t.Errorf("err = %v\nwant %s", err, want)
	}
}

// The named-route failure message shows the parameters as PHP's
// json_encode writes them, so that messages read the same as CakePHP's:
// "/" escaped, non-ASCII as \u escapes, "<" left alone, and passed
// arguments alone as a list.
func TestNamedRouteFailureMessageIsJSONEncode(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/articles/{slug}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{Name: "slugged", Patterns: map[string]string{"slug": "[0-9]+"}})
	b.Connect("/fixed", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{Name: "fixed"})

	cases := []struct {
		u    URLArray
		want string
	}{
		{URLArray{Name: "slugged", Named: named("slug", "a/é<b>&\U0001F600\"")},
			"{\"slug\":\"a\\/\\u00e9<b>&\\ud83d\\ude00\\\"\"}"},
		{URLArray{Name: "fixed", Pass: []string{"x", "y/z"}}, `["x","y\/z"]`},
		{URLArray{Name: "slugged"}, `[]`},
		{URLArray{Name: "slugged", Named: named("slug", "\xff")}, ``},
		{URLArray{Name: "fixed", Pass: []string{"1"}, Controller: "Pages", Host: "h", Port: 8080, Methods: []string{"GET"}},
			`{"controller":"Pages","0":"1","_host":"h","_port":8080,"_method":["GET"]}`},
	}
	for _, tc := range cases {
		_, err := c.Match(tc.u, MatchContext{})
		want := "A named route was found for `" + tc.u.Name + "`, but matching failed. Passed parameters: `" + tc.want + "`."
		if err == nil || err.Error() != want {
			t.Errorf("Match(%+v) err = %v\nwant %s", tc.u, err, want)
		}
	}
}

// Repeated query keys are written each, in order: gocake's list form,
// since URLArray has no nested '?' arrays (http_build_query's
// tags[0]=a&tags[1]=b). Keeping only the last value would lose a filter
// with several values.
func TestQueryRepeatedKeysAreAList(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, RouteOptions{})
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Articles", Query: []QueryParam{{"tag", "go"}, {"page", "2"}, {"tag", "web"}}},
		"/articles?tag=go&page=2&tag=web")
}

// A route keeps its own copy of its pass defaults too: a caller reusing
// the slice cannot change what the route parses or writes.
func TestRouteKeepsCopyOfPassDefaults(t *testing.T) {
	pd := []string{"home"}
	c, b := newBuilder("/", nil)
	b.Connect("/", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{PassDefaults: pd})
	pd[0] = "evil"
	c.Routes()[0].Options().PassDefaults[0] = "other"
	p := mustParseURL(t, c, "/")
	if len(p.Pass) != 1 || p.Pass[0] != "home" {
		t.Errorf("Pass = %q, want [home]", p.Pass)
	}
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Pages", Action: "display", Pass: []string{"home"}}, "/")
}

// One scheme test decides what is a URL with a scheme in URL, Normalize
// and RouteCollection.URL: they agree on upper-case schemes, and a path
// that merely contains "://" later on stays a path on this site (PHP
// returns `/\evil.com?://` as it is, which a browser reads as
// //evil.com).
func TestOneSchemeTest(t *testing.T) {
	setFullBase(t, "")
	for _, s := range []string{"HTTPS://example.com/x", "svn+ssh://h", "://h"} {
		if got := URL(s, false); got != s {
			t.Errorf("URL(%q) = %q", s, got)
		}
		if got := Normalize(s); got != s {
			t.Errorf("Normalize(%q) = %q", s, got)
		}
	}
	for in, want := range map[string]string{
		`/\evil.com?://`:            "/evil.com?://",
		`/\evil.com/://x`:           "/evil.com/:/x",
		"/login?next=https://a.b/c": "/login?next=https://a.b/c",
		"a//b#x//y":                 "/a/b#x//y",
	} {
		if got := URL(in, false); got != want {
			t.Errorf("URL(%q) = %q, want %q", in, got, want)
		}
	}

	c, b := newBuilder("/", nil)
	b.Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, RouteOptions{})
	assertURL(t, c, MatchContext{Host: "example.com"}, URLArray{Controller: "Articles", Scheme: "HTTPS"}, "HTTPS://example.com/articles")
}

// What Match writes for a patterned element, Parse reads back: an
// alternation restricts the whole value both ways.
func TestMatchParseRoundTripWithAlternation(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{lang}/articles", map[string]string{"controller": "Articles", "action": "index"}, RouteOptions{Patterns: map[string]string{"lang": "en|fr"}})
	for _, lang := range []string{"enx", "xfr", "english"} {
		if out, err := c.URL(URLArray{Controller: "Articles", Action: "index", Named: named("lang", lang)}, MatchContext{}); err == nil {
			t.Errorf("lang %q written as %q, which Parse refuses", lang, out)
		}
	}
	out, err := c.URL(URLArray{Controller: "Articles", Action: "index", Named: named("lang", "fr")}, MatchContext{})
	if err != nil || out != "/fr/articles" {
		t.Fatalf("URL = %q, %v", out, err)
	}
	if p := mustParseURL(t, c, out); p.Named["lang"] != "fr" {
		t.Errorf("Parse(%q) lang = %q", out, p.Named["lang"])
	}
}

// The port of the request's Host header never reaches a full URL: the
// host, scheme and port come from the full base URL, so a client sending
// Host: example.com:80 does not get https://example.com:80 links.
func TestHostHeaderPortNotWritten(t *testing.T) {
	setFullBase(t, "https://example.com")
	c, b := newBuilder("/", nil)
	b.Connect("/articles", map[string]string{"controller": "Articles", "action": "index"}, RouteOptions{})
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "http://example.com:80/articles", nil))
	var got []string
	_, err := NewRoutingMiddleware(c).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		for _, u := range []URLArray{{Scheme: "https"}, {Full: true}, {Scheme: "http"}} {
			out, err := URLFor(r, u)
			if err != nil {
				return nil, err
			}
			got = append(got, out)
		}
		return cakehttp.NewResponse(), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"https://example.com/articles", "https://example.com/articles", "http://example.com/articles"}
	for i := range want {
		if i >= len(got) || got[i] != want[i] {
			t.Errorf("URLs = %q, want %q", got, want)
			break
		}
	}
}

// A value that would be the path segment "." or ".." is refused: it
// survives rawurlencode, and browsers resolve it (and %2E) against the
// path, so the link would lead to another page than the route's.
func TestMatchRefusesDotSegments(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/articles/{slug}", map[string]string{"controller": "Articles", "action": "view"}, RouteOptions{})
	b.Connect("/files/{path}", map[string]string{"controller": "Files", "action": "view"}, RouteOptions{Patterns: map[string]string{"path": ".+"}})
	b.Connect("/pages/*", map[string]string{"controller": "Pages", "action": "display"}, RouteOptions{})
	b.Connect("/docs/**", map[string]string{"controller": "Docs", "action": "show"}, RouteOptions{})

	for _, u := range []URLArray{
		{Controller: "Articles", Action: "view", Named: named("slug", "..")},
		{Controller: "Articles", Action: "view", Named: named("slug", ".")},
		{Controller: "Files", Action: "view", Named: named("path", "a/../b")},
		{Controller: "Pages", Action: "display", Pass: []string{"a", ".."}},
		{Controller: "Docs", Action: "show", Pass: []string{"x/../y"}},
	} {
		if out, err := c.URL(u, MatchContext{}); err == nil {
			t.Errorf("URL(%+v) = %q, want no match", u, out)
		}
	}
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Articles", Action: "view", Named: named("slug", "...")}, "/articles/...")
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Pages", Action: "display", Pass: []string{"a/../b"}}, "/pages/a%2F..%2Fb")
	assertURL(t, c, MatchContext{}, URLArray{Controller: "Files", Action: "view", Named: named("path", "a/.b/c")}, "/files/a/.b/c")
}
