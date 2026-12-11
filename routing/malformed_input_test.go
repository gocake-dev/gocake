package routing_test

import (
	"bufio"
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// The paths, methods and headers below are those of the blog's acceptance
// test TestMalformedRequestsNeverCauseServerErrors, fed to the router and
// the asset middleware on their own: a path that cannot be routed is a
// 4xx, never a panic or a server error.

var malformedLong = strings.Repeat("a", 5000)

var malformedPaths = []string{
	"/articles/view/" + malformedLong, "/articles/view/%00", "/articles/view/..%2f..%2fetc%2fpasswd",
	"/articles/view/%ff%fe", "/articles/edit/" + malformedLong, "/articles/tagged/" + malformedLong,
	"/articles/tagged/a/b/c/d/e/f/g/h", "/articles." + malformedLong, "/articles.json", "/articles.",
	"/%2e%2e/%2e%2e/etc/passwd", "//articles//", "/articles/view", "/%", "/%zz", "/articles/%",
	"/articles/view/%2", "/.json", "/" + strings.Repeat("a/", 2000), "/articles/view/a%2fb%00.json",
}

var malformedMethods = []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS", "HEAD", "TRACE", "PROPFIND", "BREW", ""}

// blogRoutes connects routes as the blog does: dashed fallbacks with a
// .json extension, and a greedy route under /articles/tagged.
func blogRoutes() *routing.RouteCollection {
	c := routing.NewRouteCollection()
	b := routing.NewRouteBuilder(c, "/", nil)
	b.SetRouteClass(routing.DashedRouteClass)
	b.SetExtensions("json")
	b.Scope("/articles", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/tagged/*", map[string]string{"controller": "Articles", "action": "tags"}, routing.RouteOptions{})
	})
	b.Scope("/", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
		builder.Fallbacks(nil)
	})
	return c
}

// rawRequest reads a request for target as net/http's server reads it off
// the wire. It reports false for a target the server refuses itself, with
// a 400, before any handler runs.
func rawRequest(t *testing.T, method, target string) (*http.Request, bool) {
	t.Helper()
	r, err := http.ReadRequest(bufio.NewReader(strings.NewReader(method + " " + target + " HTTP/1.1\r\nHost: example.com\r\n\r\n")))
	if err != nil {
		return nil, false
	}
	return r.WithContext(context.Background()), true
}

// Every malformed path and method either routes or is a 4xx: a 404 for
// a path no route matches, a 405 for a method that is not one.
func TestParseMalformedPaths(t *testing.T) {
	c := blogRoutes()
	for _, path := range malformedPaths {
		for _, method := range malformedMethods {
			p, err := c.Parse(path, method, nil)
			if err != nil {
				if status := cakehttp.ErrorStatus(err); status < 400 || status > 499 {
					t.Errorf("%s %.60s: %v answers %d, want a 4xx", method, path, err, status)
				}
				continue
			}
			if p.Controller == "" || p.Action == "" {
				t.Errorf("%s %.60s: routed to %+v", method, path, p)
			}
		}
	}
}

// Through the routing middleware, with a request built from the raw
// target, the outcome is the same.
func TestRoutingMiddlewareMalformedRequests(t *testing.T) {
	m := routing.NewRoutingMiddleware(blogRoutes())
	for _, path := range malformedPaths {
		r, ok := rawRequest(t, http.MethodGet, path)
		if !ok {
			continue
		}
		req := cakehttp.NewServerRequest(r)
		_, err := m.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return cakehttp.NewResponse(), nil
		}))
		if err != nil && cakehttp.ErrorStatus(err) != http.StatusNotFound {
			t.Errorf("%.60s: %v answers %d, want 404", path, err, cakehttp.ErrorStatus(err))
		}
	}
}

// The asset middleware serves a file or passes the request on whatever
// its headers say: a broken If-Modified-Since or Range is ignored, and a
// directory or an unsafe path is not served.
func TestAssetMalformedRequests(t *testing.T) {
	m := routing.NewAssetMiddleware(webroot(t).FS(), routing.AssetOptions{})
	headers := []http.Header{
		{"If-Modified-Since": {"not a date"}}, {"If-Modified-Since": {""}},
		{"Range": {"bytes=9-1,5-,-" + malformedLong}}, {"Accept": {";;;,,,q=x"}},
		{"Cookie": {"=; ;;; =x; a; csrfToken"}}, {"Authorization": {"Basic %%%"}},
	}
	for _, target := range append([]string{"/js/", "/root.js", "/js"}, malformedPaths...) {
		for _, h := range headers {
			r, ok := rawRequest(t, http.MethodGet, target)
			if !ok {
				continue
			}
			for name, values := range h {
				r.Header[name] = values
			}
			resp, err := m.Process(cakehttp.NewServerRequest(r), passedOn)
			if err != nil {
				t.Errorf("%.60s %v: %v", target, h, err)
				continue
			}
			if status := resp.StatusCode(); status >= 500 {
				t.Errorf("%.60s %v: %d", target, h, status)
			}
			if target == "/js/" && resp.StatusCode() != http.StatusNotFound {
				t.Errorf("a directory was served: %d", resp.StatusCode())
			}
			if target == "/root.js" && resp.StatusCode() != http.StatusOK {
				t.Errorf("/root.js with %v: %d, want it served", h, resp.StatusCode())
			}
		}
	}
}
