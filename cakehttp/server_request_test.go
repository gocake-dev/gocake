package cakehttp_test

import (
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// Ports: Http/ServerRequestTest::testQueryStringParsingFromInputUrl
//
// A request built from a URL (as application tests build one, without a
// client) splits the query string off the path and parses it, and a
// relative URL gets its leading slash, so routing sees the same path a
// real request would carry.
func TestServerRequestFromConfigParsesQueryString(t *testing.T) {
	req, err := cakehttp.NewServerRequestFromConfig(cakehttp.ServerRequestConfig{URL: "some/path?one=something&two=else"})
	if err != nil {
		t.Fatal(err)
	}
	if got := req.Path(); got != "/some/path" {
		t.Errorf("Path() = %q, want /some/path", got)
	}
	q := req.Query()
	if q.Get("one") != "something" || q.Get("two") != "else" || len(q) != 2 {
		t.Errorf("Query() = %v", q)
	}
	if got := req.HTTPRequest().URL.RawQuery; got != "one=something&two=else" {
		t.Errorf("raw query = %q", got)
	}
	if req.Method() != "GET" {
		t.Errorf("Method() = %q, want GET", req.Method())
	}
	if req.Session() == nil {
		t.Error("the request has no session")
	}
}

// An empty URL is the root, the method given is kept, and a URL that cannot
// be parsed is an error rather than a request with a wrong path.
func TestServerRequestFromConfigDefaultsAndErrors(t *testing.T) {
	req, err := cakehttp.NewServerRequestFromConfig(cakehttp.ServerRequestConfig{Method: "POST"})
	if err != nil {
		t.Fatal(err)
	}
	if req.Path() != "/" || req.Method() != "POST" {
		t.Errorf("Path() = %q, Method() = %q", req.Path(), req.Method())
	}
	if _, err := cakehttp.NewServerRequestFromConfig(cakehttp.ServerRequestConfig{URL: "/a%zz"}); err == nil {
		t.Error("an invalid URL escape was accepted")
	}
}
