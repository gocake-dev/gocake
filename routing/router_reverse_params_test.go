package routing

import (
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

func routerRequest(target, base string, p *Params) *cakehttp.ServerRequest {
	return cakehttp.NewServerRequest(httptest.NewRequest("GET", target, nil)).WithAttribute(BaseAttribute, base).WithAttribute(ParamsAttribute, p)
}

// Parsed and manually supplied parameters preserve positional arguments, locale, and query on reverse routing.
//
// Ports: Routing/RouterTest::testReverseArrayQuery, Routing/RouterTest::testReverseLocalized, Routing/RouterTest::testReverseFull, Routing/RouterTest::testReverseToArrayQuery
func TestRouterReverseParams(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Connect("/{lang}/{controller}/{action}/*", nil, RouteOptions{Patterns: named("lang", "[a-z]{3}")})
	p := &Params{Controller: "Posts", Action: "view", Named: named("lang", "eng"), Pass: []string{"123"}, Query: url.Values{"foo": {"bar"}, "baz": {"quu"}}}
	want := URLArray{Controller: "Posts", Action: "view", NoPlugin: true, Pass: []string{"123"}, Named: named("lang", "eng"), Query: []QueryParam{{"baz", "quu"}, {"foo", "bar"}}}
	if got := c.ReverseToArray(p); !reflect.DeepEqual(got, want) {
		t.Errorf("URL array %+v", got)
	}
	p.Pass = []string{"1"}
	for _, tc := range []struct {
		query url.Values
		path  string
	}{{url.Values{"foo": {"bar"}}, "/eng/Posts/view/1?foo=bar"}, {nil, "/eng/Posts/view/1"}} {
		p.Query = tc.query
		got, err := c.Reverse(p, false, MatchContext{})
		if err != nil || got != tc.path {
			t.Errorf("reverse = %q, %v", got, err)
		}
	}
	c, b = newBuilder("/", nil)
	b.Fallbacks(nil)
	setFullBase(t, "http://example.com")
	got, err := c.Reverse(p, true, MatchContext{})
	if err != nil || !strings.HasPrefix(got, "http://") {
		t.Fatalf("absolute = %q, %v", got, err)
	}
}

// Reversing a request reads its current query and extension as well as dispatch parameters.
//
// Ports: Routing/RouterTest::testReverseToArrayRequestQuery, Routing/RouterTest::testReverseCakeRequestQuery, Routing/RouterTest::testReverseWithExtension
func TestRouterReverseRequest(t *testing.T) {
	c, b := newBuilder("/", nil)
	r := b.Connect("/{lang}/{controller}/{action}/*", nil, RouteOptions{Patterns: named("lang", "[a-z]{3}")})
	p := &Params{Controller: "Posts", Action: "view", Named: named("lang", "eng"), Pass: []string{"123"}}
	for _, tc := range []struct {
		key, val string
		route    RouteParser
	}{{"test", "value", nil}, {"x", "y", r}} {
		req := routerRequest("/eng/posts/view/1?"+tc.key+"="+tc.val, "", p).WithAttribute(RouteAttribute, tc.route)
		want := URLArray{Controller: "Posts", Action: "view", NoPlugin: true, Pass: []string{"123"}, Named: named("lang", "eng"), Query: []QueryParam{{tc.key, tc.val}}}
		if got := c.ReverseRequestToArray(req); !reflect.DeepEqual(got, want) {
			t.Errorf("URL array %+v", got)
		}
	}
	p.Pass = []string{"1"}
	got, err := c.ReverseRequest(routerRequest("/eng/posts/view/1?test=value", "", p), false)
	if err != nil || got != "/eng/Posts/view/1?test=value" {
		t.Errorf("reverse = %s, %v", got, err)
	}
	c, b = newBuilder("/", nil)
	b.Connect("/{controller}/{action}/*", nil, RouteOptions{})
	p.Ext = "json"
	p.Named = nil
	got, err = c.ReverseRequest(routerRequest("/posts/view/1.json", "", p), false)
	if err != nil || got != "/Posts/view/1.json" {
		t.Errorf("reverse = %s, %v", got, err)
	}
}

// Reversing a parsed route removes the configured leading passes by position even when values repeat.
//
// Ports: Routing/RouterTest::testReverseRouteKeyAndPass, Routing/RouterTest::testReverseRouteKeyAndPassDuplicateValues
func TestRouterReverseRoutePasses(t *testing.T) {
	for _, tc := range []struct {
		template, path string
		keys, pass     []string
		values         map[string]string
		want           string
	}{
		{"/articles/{slug}", "/articles/first-post", []string{"slug"}, []string{"first-post"}, named("lang", "eng", "slug", "first-post"), "/articles/first-post"},
		{"/authors/{author_id}/articles/{id}", "/authors/1/articles/1", []string{"id"}, []string{"1"}, named("author_id", "1", "id", "1"), "/authors/1/articles/1"},
		{"/authors/{author_id}/articles/{id}/*", "/authors/88/articles/11", []string{"id", "author_id"}, []string{"11", "88", "99"}, named("author_id", "88", "id", "11"), "/authors/88/articles/11/99"},
		{"/authors/{author_id}/articles/{id}/*", "/authors/1/articles/1/1", []string{"id", "author_id"}, []string{"1", "1", "1"}, named("author_id", "1", "id", "1"), "/authors/1/articles/1/1"},
	} {
		c, b := newBuilder("/", nil)
		b.ConnectPath(tc.template, "Articles::view", RouteOptions{Pass: tc.keys})
		p := &Params{Controller: "Articles", Action: "view", Pass: tc.pass, Named: tc.values, MatchedRoute: tc.template}
		got, err := c.ReverseRequest(routerRequest(tc.path, "", p), false)
		if err != nil || got != tc.want {
			t.Errorf("%s = %s, %v", tc.path, got, err)
		}
	}
}

// A URL parsed by the fallback routes retains its path, arguments and query when reversed.
//
// Ports: Routing/RouterTest::testParseReverseSymmetry
func TestRouterParseReverseSymmetry(t *testing.T) {
	c, b := newBuilder("/", nil)
	b.Fallbacks(nil)
	for _, path := range []string{"/controller/action", "/controller/action/param", "/controller/action?param1=value1&param2=value2", "/controller/action/param?param1=value1"} {
		got, err := c.Reverse(mustParseURL(t, c, path), false, MatchContext{})
		if err != nil || got != path {
			t.Errorf("%s = %s, %v", path, got, err)
		}
	}
}
