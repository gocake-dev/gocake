package cakehttp_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakehttp/ratelimit"
)

// A flash stack keeps only its last MaxFlashMessages messages: a client
// that posts, is redirected and never loads the page that shows the
// message must not be able to grow its session without limit.
func TestFlashStackIsBounded(t *testing.T) {
	req := cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil))
	flash := req.Flash()
	total := cakehttp.MaxFlashMessages + 5
	for i := range total {
		flash.Set(fmt.Sprintf("message %d", i))
	}
	got := flash.Consume("flash")
	if len(got) != cakehttp.MaxFlashMessages {
		t.Fatalf("the stack holds %d messages, want %d", len(got), cakehttp.MaxFlashMessages)
	}
	if got[0].Message != "message 5" || got[len(got)-1].Message != fmt.Sprintf("message %d", total-1) {
		t.Fatalf("the oldest messages must go first: first %q, last %q", got[0].Message, got[len(got)-1].Message)
	}
}

// The middleware keeps its own copy of the configuration: an application
// that builds several middlewares from one config value, changing it in
// between, must not change the limits of the ones already built.
func TestRateLimitConfigIsCopied(t *testing.T) {
	config := cakehttp.RateLimitConfig{
		Limit:           5,
		Identifier:      []string{cakehttp.RateLimitByIP},
		IPHeader:        []string{cakehttp.RemoteAddrIP},
		TokenHeaders:    []string{"X-API-Key"},
		Limiters:        map[string]cakehttp.RateLimiterOptions{"strict": {Limit: 1}},
		LimiterResolver: func(*cakehttp.ServerRequest) string { return "strict" },
	}
	m := newRateLimit(t, config)
	config.Limiters["strict"] = cakehttp.RateLimiterOptions{Limit: 100}
	config.Identifier[0] = cakehttp.RateLimitByAPIKey
	config.IPHeader[0] = "X-Client"
	config.TokenHeaders[0] = "X-Other"

	mustPass(t, m, limitRequest(t, http.MethodGet, "10.0.0.1", map[string]string{"X-Client": "a", "X-API-Key": "a"}))
	mustRefuse(t, m, limitRequest(t, http.MethodGet, "10.0.0.1", map[string]string{"X-Client": "b", "X-API-Key": "b"}))
}

// recordingLimiter is a sliding window that counts its attempts.
type recordingLimiter struct {
	ratelimit.RateLimiter
	attempts *int
}

func (l recordingLimiter) Attempt(ctx context.Context, id string, limit int, window time.Duration, cost int) (ratelimit.Result, error) {
	*l.attempts++
	return l.RateLimiter.Attempt(ctx, id, limit, window, cost)
}

// As in CakePHP's getRateLimiter, a middleware-wide Limiter (strategyClass)
// takes precedence over a named limiter's Strategy; only the named
// limiter's own Limiter overrides it.
func TestRateLimitGlobalLimiterWinsOverNamedStrategy(t *testing.T) {
	attempts := 0
	m := newRateLimit(t, cakehttp.RateLimitConfig{
		Limiter: func(c ratelimit.Cache, clock ratelimit.Clock) ratelimit.RateLimiter {
			return recordingLimiter{ratelimit.NewSlidingWindow(c, clock), &attempts}
		},
		Limiters:        map[string]cakehttp.RateLimiterOptions{"api": {Strategy: cakehttp.StrategyFixedWindow}},
		LimiterResolver: func(*cakehttp.ServerRequest) string { return "api" },
	})
	mustPass(t, m, limitRequest(t, http.MethodGet, "10.0.0.1", nil))
	if attempts != 1 {
		t.Fatalf("the middleware's Limiter made %d attempts, want 1", attempts)
	}
}

// The window error says what is checked: a window of at least a second.
func TestRateLimitWindowErrorText(t *testing.T) {
	limiter := ratelimit.NewSlidingWindow(cache.NewArrayEngine(0), nil)
	_, err := limiter.Attempt(context.Background(), "x", 1, 500*time.Millisecond, 1)
	if !errors.Is(err, ratelimit.ErrWindow) || !strings.Contains(err.Error(), "at least 1 second") {
		t.Fatalf("err = %v", err)
	}
}

// A request built outside the Server gets a session that makes its store
// only when used: the Server replaces that session on every request, and
// a store per request was garbage on every request. Used, it still works.
func TestServerRequestSessionStoreIsLazy(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if cakehttp.SessionHasStore(req.Session()) {
		t.Fatal("ReadServerRequest made a session store")
	}
	if cakehttp.SessionHasStore(cakehttp.NewServerRequest(r).Session()) {
		t.Fatal("NewServerRequest made a session store")
	}
	s := req.Session()
	s.Write("a", "b")
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if !cakehttp.SessionHasStore(s) || s.Config().Handler == nil {
		t.Fatal("a used session must have its store")
	}
}

// ReadServerRequest parses the query string once: a long query is the
// client's to choose, so parsing it twice doubled its cost per request.
func TestReadServerRequestParsesQueryOnce(t *testing.T) {
	pairs := make([]string, 300)
	for i := range pairs {
		pairs[i] = fmt.Sprintf("k%d=v%d", i, i)
	}
	target := "/?" + strings.Join(pairs, "&")
	limits := cakehttp.FormLimits{}
	r := httptest.NewRequest(http.MethodGet, target, nil)
	parse := testing.AllocsPerRun(20, func() { cakehttp.ParseQuery(r.URL.RawQuery, 1000) })
	read := testing.AllocsPerRun(20, func() {
		if _, err := cakehttp.ReadServerRequest(r, limits); err != nil {
			t.Fatal(err)
		}
	})
	if read-parse >= parse/2 {
		t.Fatalf("ReadServerRequest allocates %.0f times, parsing the query alone %.0f", read, parse)
	}
}

// Ports: Http/Cookie/CookieTest::testValidateNameInvalidChars, Http/Cookie/CookieTest::testValidateNameEmptyName
//
// A cookie whose name cannot be sent is an error, not a cookie silently
// left out of the response: the application would believe the client got
// it (a "remember me" that never works).
func TestResponseSetCookieValidatesName(t *testing.T) {
	for _, name := range []string{"no=", "no\rnewline", "no\nnewline", "no\ttab", "no,comma", "no;semi", "", "no space"} {
		resp := cakehttp.NewResponse()
		err := resp.SetCookie(&http.Cookie{Name: name, Value: "value"})
		if !errors.Is(err, cakehttp.ErrInvalidCookie) {
			t.Errorf("SetCookie(%q) = %v, want ErrInvalidCookie", name, err)
		}
		if len(resp.Cookies()) != 0 {
			t.Errorf("SetCookie(%q) added the cookie", name)
		}
	}
	if err := cakehttp.NewResponse().SetCookie(&http.Cookie{Name: "", Value: ""}); err == nil || !strings.Contains(err.Error(), "cannot be empty") {
		t.Errorf("empty name: %v", err)
	}
	if err := cakehttp.NewResponse().SetCookie(&http.Cookie{Name: "no;semi"}); err == nil || !strings.Contains(err.Error(), "contains invalid characters") {
		t.Errorf("invalid characters: %v", err)
	}
}

// A session cookie name the server cannot send is a 500, not a session
// that silently never reaches the client.
func TestServerInvalidSessionCookieNameIs500(t *testing.T) {
	s := cakehttp.NewServer(sessionApp{}, cakehttp.ServerConfig{Session: cakehttp.SessionConfig{Cookie: "bad name"}}, nil)
	resp := serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	if resp.StatusCode != http.StatusInternalServerError {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if len(resp.Header.Values("Set-Cookie")) != 0 {
		t.Fatalf("Set-Cookie = %q", resp.Header.Values("Set-Cookie"))
	}
}

// The Server logs the path of a failed request, not its query string,
// which can hold tokens (a password-reset link) that must not reach the
// logs.
func TestServerErrorLogLeavesOutQuery(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	app := appFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if req.Path() == "/panic" {
			panic("boom")
		}
		return nil, errors.New("database down")
	})
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{}, logger)
	for _, target := range []string{"/reset?token=s3cret", "/panic?token=s3cret"} {
		if resp := serve(t, s, httptest.NewRequest(http.MethodGet, target, nil)); resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("%s: status %d", target, resp.StatusCode)
		}
	}
	if strings.Contains(buf.String(), "s3cret") || !strings.Contains(buf.String(), "path=/reset") {
		t.Fatalf("log = %s", buf.String())
	}
}
