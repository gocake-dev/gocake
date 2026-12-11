package cakehttp_test

import (
	"context"
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
)

// sessionApp counts visits in the session and renews it on /renew.
type sessionApp struct{}

func (sessionApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue { return q }

func (sessionApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	s := req.Session()
	resp := cakehttp.NewResponse()
	switch req.Path() {
	case "/peek":
		v, _ := s.Read("visits").(float64)
		_, _ = resp.WriteString(strings.Repeat("v", int(v)))
	case "/renew":
		s.Renew()
	case "/renew-panic":
		s.Renew()
		panic("rendering failed")
	default:
		v, _ := s.Read("visits").(float64)
		s.Write("visits", v+1)
	}
	return resp, nil
}

func sessionCookie(t *testing.T, resp *http.Response) *http.Cookie {
	t.Helper()
	for _, c := range resp.Cookies() {
		if c.Name == "CAKEPHP" {
			return c
		}
	}
	return nil
}

// The Server gives every request the session its cookie names, stores it
// afterwards and sends the cookie when the id is new: what a login needs
// to be remembered between requests.
func TestServerSessions(t *testing.T) {
	s := cakehttp.NewServer(sessionApp{}, cakehttp.ServerConfig{}, nil)

	resp := serve(t, s, httptest.NewRequest(http.MethodGet, "/peek", nil))
	if sessionCookie(t, resp) != nil {
		t.Fatal("a request that did not use the session must not start one")
	}

	resp = serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	c := sessionCookie(t, resp)
	if c == nil || !c.HttpOnly || c.SameSite != http.SameSiteLaxMode || c.Path != "/" || c.Secure {
		t.Fatalf("cookie = %v", c)
	}

	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(c)
	resp = serve(t, s, r)
	if sessionCookie(t, resp) != nil {
		t.Fatal("the client already has its cookie")
	}
	r = httptest.NewRequest(http.MethodGet, "/peek", nil)
	r.AddCookie(c)
	if got := body(t, serve(t, s, r)); got != "vv" {
		t.Fatalf("visits = %q", got)
	}

	r = httptest.NewRequest(http.MethodGet, "/renew", nil)
	r.AddCookie(c)
	renewed := sessionCookie(t, serve(t, s, r))
	if renewed == nil || renewed.Value == c.Value {
		t.Fatalf("renew must send a new id, got %v", renewed)
	}
	r = httptest.NewRequest(http.MethodGet, "/peek", nil)
	r.AddCookie(renewed)
	if got := body(t, serve(t, s, r)); got != "vv" {
		t.Fatalf("visits after renew = %q", got)
	}
	r = httptest.NewRequest(http.MethodGet, "/peek", nil)
	r.AddCookie(c)
	if got := body(t, serve(t, s, r)); got != "" {
		t.Fatal("the old id must not reach the session")
	}

	r = httptest.NewRequest(http.MethodGet, "/", nil)
	r.TLS = &tlsState
	if c := sessionCookie(t, serve(t, s, r)); c == nil || !c.Secure {
		t.Fatalf("a cookie sent over TLS must be Secure: %v", c)
	}
}

// A store that fails when the request ends is a 500, never a response
// that silently loses the session.
func TestServerSessionStoreFailure(t *testing.T) {
	cfg := cakehttp.ServerConfig{Session: cakehttp.SessionConfig{Handler: &writeFailingHandler{}}}
	s := cakehttp.NewServer(sessionApp{}, cfg, nil)
	resp := serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	if resp.StatusCode != http.StatusInternalServerError || sessionCookie(t, resp) != nil {
		t.Fatalf("status %d", resp.StatusCode)
	}
}

// writeFailingHandler reads like an empty store and fails every write.
type writeFailingHandler struct{ cakehttp.MemorySessionHandler }

func (*writeFailingHandler) Read(context.Context, string) ([]byte, bool, error) {
	return nil, false, nil
}

func (*writeFailingHandler) Write(context.Context, string, []byte, cakehttp.SessionWrite) error {
	return errStore
}

var tlsState tls.ConnectionState

// An error page is a response like any other: the session the request
// stored (a flash message, a new id) is useless without its cookie, and
// PHP sends the cookie from session_start whatever the page is.
func TestServerSessionCookieOnErrorResponse(t *testing.T) {
	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		req.Flash().Error("Not there.")
		return nil, cakehttp.NewNotFoundError("Not there.")
	})
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	resp := serve(t, s, httptest.NewRequest(http.MethodGet, "/missing", nil))
	c := sessionCookie(t, resp)
	if resp.StatusCode != http.StatusNotFound || c == nil {
		t.Fatalf("status %d, cookie %v: the 404 must carry the session cookie", resp.StatusCode, c)
	}

	peek := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		resp := cakehttp.NewResponse()
		for _, e := range req.Flash().Consume("flash") {
			_, _ = resp.WriteString(e.Message)
		}
		return resp, nil
	})
	s2 := cakehttp.NewServer(peek, cakehttp.ServerConfig{Session: s.Config().Session}, nil)
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(c)
	if got := body(t, serve(t, s2, r)); got != "Not there." {
		t.Fatalf("flash after the 404 = %q", got)
	}
}

// ctxHandler is a store that honours its context, as a database store
// would.
type ctxHandler struct{ *cakehttp.MemorySessionHandler }

func (h *ctxHandler) Write(ctx context.Context, id string, data []byte, w cakehttp.SessionWrite) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return h.MemorySessionHandler.Write(ctx, id, data, w)
}

// The session is stored after the app has finished, when the request's
// context may be cancelled already (the client went away, or the app
// cancelled it): the store still gets written and the app's response
// still goes out.
func TestServerSessionCloseIgnoresCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		req.Session().Write("seen", true)
		cancel()
		return cakehttp.NewResponse().SetBody("done"), nil
	})
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{Session: cakehttp.SessionConfig{Handler: &ctxHandler{cakehttp.NewMemorySessionHandler()}}}, nil)
	resp := serve(t, s, httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil))
	if resp.StatusCode != http.StatusOK || body(t, resp) != "done" || sessionCookie(t, resp) == nil {
		t.Fatalf("status %d: the response must survive a cancelled request context", resp.StatusCode)
	}
}

// countingCloser counts Close calls.
type countingCloser struct {
	*strings.Reader
	closed int
}

func (c *countingCloser) Close() error {
	c.closed++
	return nil
}

// A response that is not sent because the session could not be stored
// still owns its stream (an open file, say): it must be closed, or every
// such request leaks it.
func TestServerSessionStoreFailureClosesStream(t *testing.T) {
	stream := &countingCloser{Reader: strings.NewReader("file")}
	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		req.Session().Write("k", "v")
		return cakehttp.NewResponse().SetBodyStream(stream), nil
	})
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{Session: cakehttp.SessionConfig{Handler: &writeFailingHandler{}}}, nil)
	resp := serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	if resp.StatusCode != http.StatusInternalServerError || stream.closed != 1 {
		t.Fatalf("status %d, stream closed %d times", resp.StatusCode, stream.closed)
	}
}

// Review 25, REV-4: an unknown session id is replaced by a new one, so a
// client that makes up a cookie on every request and never keeps the one
// it is sent would add a session to the store each time. A session begun
// by the request that holds nothing is neither stored nor sent.
func TestServerForgedSessionCookiesDoNotGrowTheStore(t *testing.T) {
	handler := cakehttp.NewMemorySessionHandler()
	s := cakehttp.NewServer(sessionApp{}, cakehttp.ServerConfig{Session: cakehttp.SessionConfig{Handler: handler}}, nil)
	for i := range 200 {
		r := httptest.NewRequest(http.MethodGet, "/peek", nil)
		r.AddCookie(&http.Cookie{Name: "CAKEPHP", Value: "forged-" + strings.Repeat("x", i%50) + string(rune('a'+i%26))})
		resp := serve(t, s, r)
		if resp.StatusCode != http.StatusOK || sessionCookie(t, resp) != nil {
			t.Fatalf("request %d: status %d, cookie %v", i, resp.StatusCode, sessionCookie(t, resp))
		}
	}
	if n := handler.Len(); n != 0 {
		t.Fatalf("%d sessions stored for forged cookies, want 0", n)
	}
	// A session the app writes to is stored and sent as before.
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.AddCookie(&http.Cookie{Name: "CAKEPHP", Value: "forged"})
	if c := sessionCookie(t, serve(t, s, r)); c == nil || c.Value == "forged" || handler.Len() != 1 {
		t.Fatalf("cookie %v, %d stored", c, handler.Len())
	}
}

// An action that renews or destroys the session (a logout) and then
// panics must still retire the old id: the 500 must not leave a session
// id alive that the application meant to end.
func TestServerRetiresSessionIDWhenTheAppPanics(t *testing.T) {
	s := cakehttp.NewServer(sessionApp{}, cakehttp.ServerConfig{}, nil)
	c := sessionCookie(t, serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil)))
	if c == nil {
		t.Fatal("no session cookie")
	}
	r := httptest.NewRequest(http.MethodGet, "/renew-panic", nil)
	r.AddCookie(c)
	if resp := serve(t, s, r); resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	r = httptest.NewRequest(http.MethodGet, "/peek", nil)
	r.AddCookie(c)
	if got := body(t, serve(t, s, r)); got != "" {
		t.Fatalf("the renewed id still holds the session: visits = %q", got)
	}
}
