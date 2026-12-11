package cakehttp_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// An HTTPError is raised to be shown: its headers go out with the page
// whatever its status and whether or not it has a message (a 405 must
// carry Allow, a 503 Retry-After), and a 5xx shows its own message, as
// WebExceptionRenderer replaces only the messages of other exceptions.
// Any other error keeps the generic wording, so internals stay private.
func TestPublicErrorOfHTTPErrors(t *testing.T) {
	allow := &cakehttp.HTTPError{Code: 405, Headers: http.Header{"Allow": {"GET, POST"}}}
	down := cakehttp.NewHTTPError(503, "Down for maintenance")
	down.Headers = http.Header{"Retry-After": {"120"}}
	cases := []struct {
		name    string
		err     error
		status  int
		message string
		header  string
	}{
		{"405 without a message", allow, 405, "Method Not Allowed", "GET, POST"},
		{"503 with a message", down, 503, "Down for maintenance", "120"},
		{"wrapped 503", fmt.Errorf("maintenance: %w", down), 503, "Down for maintenance", "120"},
		{"503 without a message", &cakehttp.HTTPError{Code: 503}, 503, "Service Unavailable", ""},
		{"plain error", errors.New("db password is hunter2"), 500, cakehttp.GenericErrorMessage, ""},
		{"HTTPError with a code that is no status", &cakehttp.HTTPError{Code: 0, Message: "secret detail"}, 500, cakehttp.GenericErrorMessage, ""},
	}
	for _, c := range cases {
		status, message, header := cakehttp.PublicError(c.err)
		if status != c.status || message != c.message {
			t.Errorf("%s: got %d %q, want %d %q", c.name, status, message, c.status, c.message)
		}
		got := header.Get("Allow") + header.Get("Retry-After")
		if got != c.header {
			t.Errorf("%s: header %v, want %q", c.name, header, c.header)
		}
	}
}

// The server's last-resort page follows the same rule: a 503 raised as an
// HTTPError says why and tells the client when to come back.
func TestServerPageOfA503(t *testing.T) {
	s := cakehttp.NewServer(&middlewareApp{handle: func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		e := cakehttp.NewHTTPError(503, "Down for maintenance")
		e.Headers = http.Header{"Retry-After": {"120"}}
		return nil, e
	}}, cakehttp.ServerConfig{}, nil)
	resp := serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	page := body(t, resp)
	if resp.StatusCode != 503 || resp.Header.Get("Retry-After") != "120" {
		t.Errorf("got %d, Retry-After %q; want 503 with 120", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	if !strings.Contains(page, "<h2>Down for maintenance</h2>") {
		t.Errorf("the page lacks the error's message:\n%s", page)
	}
}
