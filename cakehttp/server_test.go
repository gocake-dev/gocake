package cakehttp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
)

// middlewareApp is CakePHP's TestApp MiddlewareApplication: three
// middleware that add headers on the way out, the last one copying a
// request header.
type middlewareApp struct {
	handle func(req *cakehttp.ServerRequest) (*cakehttp.Response, error)
}

func (a *middlewareApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	header := func(name, value string, copyPass bool) cakehttp.Middleware {
		return cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			resp, err := next.Handle(req)
			if err != nil {
				return nil, err
			}
			if copyPass {
				if v := req.HTTPRequest().Header.Get("X-pass"); v != "" {
					resp.Header().Set("X-pass", v)
				}
			}
			resp.Header().Set(name, value)
			return resp, nil
		})
	}
	return q.Add(header("X-First", "first", false), header("X-Second", "second", false), header("X-Second", "second", true))
}

func (a *middlewareApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	if a.handle != nil {
		return a.handle(req)
	}
	resp := cakehttp.NewResponse()
	resp.Header().Set("X-testing", "source header")
	return resp, nil
}

func serve(t *testing.T, s *cakehttp.Server, r *http.Request) *http.Response {
	t.Helper()
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w.Result()
}

func body(t *testing.T, r *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Ports: Http/ServerTest::testRunWithRequest, Http/ServerTest::testRunMultipleMiddlewareSuccess
//
// The server passes each request through the application's middleware to
// the application and writes what comes back.
func TestServerRunsMiddleware(t *testing.T) {
	s := cakehttp.NewServer(&middlewareApp{}, cakehttp.ServerConfig{}, nil)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.Header.Set("X-pass", "request header")
	resp := serve(t, s, r)
	for name, want := range map[string]string{"X-First": "first", "X-Second": "second", "X-testing": "source header", "X-pass": "request header"} {
		if got := resp.Header.Get(name); got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

// statusError is an error of another package that knows its status.
type statusError struct{ code int }

func (e statusError) Error() string   { return "SELECT secret FROM users at handler.go:12" }
func (e statusError) StatusCode() int { return e.code }

// Errors that no middleware handled become a page that names the status
// and nothing of the error itself; only HTTPError messages are shown.
func TestServerErrorPages(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	cases := []struct {
		err    error
		panics bool
		status int
		want   string
	}{
		{statusError{http.StatusNotFound}, false, 404, "<h2>Not Found</h2>"},
		{cakehttp.NewNotFoundError("No such article"), false, 404, "<h2>No such article</h2>"},
		{cakehttp.NewBadRequestError("<b>bad</b>"), false, 400, "<h2>&lt;b&gt;bad&lt;/b&gt;</h2>"},
		{io.ErrUnexpectedEOF, false, 500, "<h2>An Internal Error Has Occurred.</h2>"},
		{nil, true, 500, "<h2>An Internal Error Has Occurred.</h2>"},
	}
	for _, c := range cases {
		s := cakehttp.NewServer(&middlewareApp{handle: func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			if c.panics {
				panic("boom at handler.go:12")
			}
			return nil, c.err
		}}, cakehttp.ServerConfig{}, logger)
		resp := serve(t, s, httptest.NewRequest(http.MethodGet, "/x?q=<script>", nil))
		b := body(t, resp)
		if resp.StatusCode != c.status || !strings.Contains(b, c.want) {
			t.Errorf("%v: %d %s", c.err, resp.StatusCode, b)
		}
		for _, leak := range []string{"SELECT", ".go:", "goroutine", "panic", "<script>", "unexpected EOF"} {
			if strings.Contains(b, leak) {
				t.Errorf("%v: page leaks %q: %s", c.err, leak, b)
			}
		}
		if resp.Header.Get("Content-Type") != "text/html; charset=UTF-8" {
			t.Errorf("content type = %q", resp.Header.Get("Content-Type"))
		}
	}
	if !strings.Contains(logs.String(), "boom at handler.go:12") || !strings.Contains(logs.String(), "unexpected EOF") {
		t.Errorf("server errors should be logged: %s", logs.String())
	}
}

// An API client that asks for JSON gets its errors as JSON, with the
// message, the escaped URL and the status repeated as "code"; a browser
// keeps the HTML page. Debug mode's file and line are not part of the
// page, since the server's page never shows debug detail.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testError400AsJson
func TestServerJSONErrorPages(t *testing.T) {
	cases := []struct {
		accept string
		err    error
		json   bool
		want   map[string]any
	}{
		{"application/json", cakehttp.NewNotFoundError("Custom message"), true,
			map[string]any{"message": "Custom message", "url": "/posts/view/1000?sort=title&amp;direction=desc", "code": float64(404)}},
		{"application/json", statusError{http.StatusNotFound}, true,
			map[string]any{"message": "Not Found", "url": "/posts/view/1000?sort=title&amp;direction=desc", "code": float64(404)}},
		{"application/json", io.ErrUnexpectedEOF, true,
			map[string]any{"message": "An Internal Error Has Occurred.", "url": "/posts/view/1000?sort=title&amp;direction=desc", "code": float64(500)}},
		{"text/plain;q=0.5, application/json", statusError{http.StatusNotFound}, true, nil},
		{"text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8", statusError{http.StatusNotFound}, false, nil},
		{"text/html, application/json", statusError{http.StatusNotFound}, true, nil},
		{"*/*", statusError{http.StatusNotFound}, false, nil},
		{"", statusError{http.StatusNotFound}, false, nil},
	}
	for _, c := range cases {
		s := cakehttp.NewServer(&middlewareApp{handle: func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
			return nil, c.err
		}}, cakehttp.ServerConfig{}, slog.New(slog.NewTextHandler(io.Discard, nil)))
		r := httptest.NewRequest(http.MethodGet, "/posts/view/1000?sort=title&direction=desc", nil)
		r.Header.Set("Accept", c.accept)
		resp := serve(t, s, r)
		b := body(t, resp)
		ct := resp.Header.Get("Content-Type")
		if !c.json {
			if !strings.HasPrefix(ct, "text/html") {
				t.Errorf("Accept %q: content type %q, want HTML", c.accept, ct)
			}
			continue
		}
		var got map[string]any
		if ct != "application/json" || json.Unmarshal([]byte(b), &got) != nil {
			t.Errorf("Accept %q: %s %s, want a JSON page", c.accept, ct, b)
			continue
		}
		if c.want != nil && !reflect.DeepEqual(got, c.want) {
			t.Errorf("Accept %q: %v, want %v", c.accept, got, c.want)
		}
		if strings.Contains(b, "unexpected EOF") {
			t.Errorf("the JSON page leaks the error: %s", b)
		}
	}
}

// A body over MAX_REQUEST_BODY is refused before the application reads it
// when its length is declared, and stops the read when it is not.
func TestServerBodyLimit(t *testing.T) {
	var readErr error
	s := cakehttp.NewServer(&middlewareApp{handle: func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		_, readErr = io.ReadAll(req.HTTPRequest().Body)
		if readErr != nil {
			return nil, readErr
		}
		return cakehttp.NewResponse(), nil
	}}, cakehttp.ServerConfig{MaxRequestBody: 10}, nil)

	resp := serve(t, s, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(strings.Repeat("x", 11))))
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("declared length: status = %d", resp.StatusCode)
	}
	r := httptest.NewRequest(http.MethodPost, "/", io.MultiReader(strings.NewReader(strings.Repeat("x", 11))))
	r.ContentLength = -1
	resp = serve(t, s, r)
	if resp.StatusCode != http.StatusRequestEntityTooLarge || readErr == nil {
		t.Errorf("chunked: status = %d, read error = %v", resp.StatusCode, readErr)
	}
	resp = serve(t, s, httptest.NewRequest(http.MethodPost, "/", strings.NewReader("0123456789")))
	if resp.StatusCode != http.StatusOK {
		t.Errorf("at the limit: status = %d", resp.StatusCode)
	}
}

// The process contract's variables set the limits; unset ones keep safe
// defaults, and nonsense is an error rather than an unlimited server.
func TestServerConfigFromEnv(t *testing.T) {
	env := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	c, err := cakehttp.ServerConfigFromEnv(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.ReadTimeout != cakehttp.DefaultReadTimeout || c.ReadHeaderTimeout != cakehttp.DefaultReadHeaderTimeout ||
		c.WriteTimeout != cakehttp.DefaultWriteTimeout || c.IdleTimeout != cakehttp.DefaultIdleTimeout ||
		c.MaxRequestBody != cakehttp.DefaultMaxRequestBody || c.MaxHeaderBytes != cakehttp.DefaultMaxHeaderBytes {
		t.Errorf("defaults = %+v", c)
	}
	c, err = cakehttp.ServerConfigFromEnv(env(map[string]string{
		"SERVER_READ_TIMEOUT": "3s", "SERVER_WRITE_TIMEOUT": "30s", "SERVER_IDLE_TIMEOUT": "4s", "MAX_REQUEST_BODY": "1048576",
		"TRUST_PROXY": "true", "TRUSTED_PROXIES": "10.0.0.0/8,127.0.0.1,::1",
	}))
	if err != nil {
		t.Fatal(err)
	}
	wantPrefixes := []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("127.0.0.1/32"),
		netip.MustParsePrefix("::1/128"),
	}
	if c.ReadTimeout != 3*time.Second || c.ReadHeaderTimeout != 3*time.Second || c.WriteTimeout != 30*time.Second ||
		c.IdleTimeout != 4*time.Second || c.MaxRequestBody != 1<<20 || !c.TrustProxy || !slices.Equal(c.TrustedProxies, wantPrefixes) {
		t.Errorf("config = %+v", c)
	}
	for k, v := range map[string]string{
		"SERVER_READ_TIMEOUT": "soon", "SERVER_IDLE_TIMEOUT": "-1s", "MAX_REQUEST_BODY": "1MB", "SERVER_WRITE_TIMEOUT": "0",
		"TRUST_PROXY": "maybe", "TRUSTED_PROXIES": "10.0.0.0/8,not-a-cidr",
	} {
		if _, err := cakehttp.ServerConfigFromEnv(env(map[string]string{k: v})); err == nil || !strings.HasPrefix(err.Error(), k) {
			t.Errorf("%s=%s: err = %v", k, v, err)
		}
	}
	if _, err := cakehttp.ServerConfigFromEnv(env(map[string]string{"MAX_REQUEST_BODY": "-5"})); err == nil {
		t.Error("a negative body limit should be an error")
	}
}

// ListenAndServe serves until its context ends, then returns cleanly.
func TestListenAndServeShutdown(t *testing.T) {
	s := cakehttp.NewServer(&middlewareApp{}, cakehttp.ServerConfig{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	addrs := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe(ctx, "127.0.0.1:0", func(a net.Addr) { addrs <- a }) }()
	addr := <-addrs
	resp, err := http.Get("http://" + addr.String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.Header.Get("X-First") != "first" {
		t.Errorf("headers = %v", resp.Header)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ListenAndServe = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop")
	}
	if _, err := http.Get("http://" + addr.String() + "/"); err == nil {
		t.Error("the server still answers after shutdown")
	}
}

// A request in flight when the server is told to stop still gets its
// response: SIGTERM during a deploy must not cut off a user's form post.
func TestListenAndServeFinishesRequestsInFlight(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	app := &middlewareApp{handle: func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		close(started)
		<-release
		if err := req.Context().Err(); err != nil {
			return nil, err
		}
		return cakehttp.NewResponse().SetBody("finished"), nil
	}}
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	ctx, cancel := context.WithCancel(context.Background())
	addrs := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() { done <- s.ListenAndServe(ctx, "127.0.0.1:0", func(a net.Addr) { addrs <- a }) }()
	addr := <-addrs

	type result struct {
		body string
		err  error
	}
	got := make(chan result, 1)
	go func() {
		resp, err := http.Get("http://" + addr.String() + "/")
		if err != nil {
			got <- result{err: err}
			return
		}
		b, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		got <- result{body: string(b), err: err}
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		t.Fatalf("ListenAndServe returned %v while a request was in flight", err)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	r := <-got
	if r.err != nil || r.body != "finished" {
		t.Errorf("in-flight request: body %q, err %v", r.body, r.err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("ListenAndServe = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not stop")
	}
}
