package cakehttp_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
)

// newRateLimit returns the middleware of a valid config.
func newRateLimit(t *testing.T, config cakehttp.RateLimitConfig) *cakehttp.RateLimitMiddleware {
	t.Helper()
	m, err := cakehttp.NewRateLimitMiddleware(config)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// limitRequest is a request from remote (an IP) with headers.
func limitRequest(t *testing.T, method, remote string, headers map[string]string) *cakehttp.ServerRequest {
	t.Helper()
	r := httptest.NewRequest(method, "/", nil)
	r.RemoteAddr = remote + ":53211"
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return req
}

var okHandler = cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return cakehttp.NewResponse(), nil
})

func mustPass(t *testing.T, m *cakehttp.RateLimitMiddleware, req *cakehttp.ServerRequest) *cakehttp.Response {
	t.Helper()
	resp, err := m.Process(req, okHandler)
	if err != nil {
		t.Fatalf("the request should pass: %v", err)
	}
	return resp
}

// refusal is what a client sees of a 429.
type refusal struct {
	Message string
	Headers http.Header
}

// mustRefuse checks that req is refused with a 429 HTTPError and returns
// its message and headers.
func mustRefuse(t *testing.T, m *cakehttp.RateLimitMiddleware, req *cakehttp.ServerRequest) refusal {
	t.Helper()
	_, err := m.Process(req, okHandler)
	he, ok := errors.AsType[*cakehttp.HTTPError](err)
	if !ok || he.Code != http.StatusTooManyRequests {
		t.Fatalf("got %v, want a 429 error", err)
	}
	return refusal{he.Message, he.Headers}
}

// Requests within the limit pass and say how much is left; the next is
// a 429 with CakePHP's message and a Retry-After, so that clients know
// when to come back. Without headers the responses carry none.
//
// Ports: Http/Middleware/RateLimitMiddlewareTest::testBasicRateLimit, Http/Middleware/RateLimitMiddlewareTest::testNoHeaders
func TestRateLimitBasic(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 2, Window: time.Minute})
	req := limitRequest(t, "GET", "127.0.0.1", nil)
	resp := mustPass(t, m, req)
	if resp.Header().Get("X-RateLimit-Limit") != "2" || resp.Header().Get("X-RateLimit-Remaining") != "1" {
		t.Fatalf("headers %v", resp.Header())
	}
	if _, err := time.Parse(time.RFC3339, resp.Header().Get("X-RateLimit-Reset-Date")); err != nil {
		t.Fatal(err)
	}
	if resp = mustPass(t, m, req); resp.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatalf("headers %v", resp.Header())
	}
	he := mustRefuse(t, m, req)
	if he.Message != "Rate limit exceeded. Please try again later." || he.Headers.Get("Retry-After") == "" {
		t.Fatalf("got %q %v", he.Message, he.Headers)
	}

	quiet := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 10, Window: time.Minute, NoHeaders: true})
	resp = mustPass(t, quiet, req)
	for _, h := range []string{"X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset"} {
		if resp.Header().Get(h) != "" {
			t.Fatalf("%s should not be sent", h)
		}
	}
}

// Each client address has its own limit, and forwarded headers are
// ignored unless named in IPHeader: they are sent by the client, which
// could otherwise claim a new address for every request. When named,
// the left-most address of the chain is the client, so that varying the
// proxy hops does not escape the limit.
//
// Ports: Http/Middleware/RateLimitMiddlewareTest::testIpIdentification, Http/Middleware/RateLimitMiddlewareTest::testProxyHeadersWithTrustProxy, Http/Middleware/RateLimitMiddlewareTest::testProxyHeadersNoTrustProxy
func TestRateLimitByIP(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 1, Window: time.Minute, Identifier: []string{cakehttp.RateLimitByIP}})
	mustPass(t, m, limitRequest(t, "GET", "192.168.1.1", nil))
	mustPass(t, m, limitRequest(t, "GET", "192.168.1.2", nil))
	mustRefuse(t, m, limitRequest(t, "GET", "192.168.1.1", nil))

	proxied := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 1, Window: time.Minute, IPHeader: []string{"x-forwarded-for"}})
	mustPass(t, proxied, limitRequest(t, "GET", "127.0.0.1", map[string]string{"X-Forwarded-For": "192.168.1.101, 10.0.0.1"}))
	he := mustRefuse(t, proxied, limitRequest(t, "GET", "127.0.0.1", map[string]string{"X-Forwarded-For": "192.168.1.101, 10.9.9.9"}))
	if !strings.Contains(he.Message, "limit exceeded") {
		t.Fatal(he.Message)
	}
	mustPass(t, proxied, limitRequest(t, "GET", "127.0.0.1", map[string]string{"X-Forwarded-For": "192.168.1.102"}))

	direct := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 1, Window: time.Minute})
	mustPass(t, direct, limitRequest(t, "GET", "127.0.0.1", nil))
	mustRefuse(t, direct, limitRequest(t, "GET", "127.0.0.1", map[string]string{"X-Forwarded-For": "192.168.1.101, 10.0.0.1"}))
	mustRefuse(t, direct, limitRequest(t, "GET", "127.0.0.1", map[string]string{"Remote-Addr": "192.168.1.101"}))
}

// A skipped request is never counted, so health checks are never
// refused.
//
// Ports: Http/Middleware/RateLimitMiddlewareTest::testSkipCheck
func TestRateLimitSkipCheck(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{
		Limit: 1, Window: time.Minute,
		SkipCheck: func(req *cakehttp.ServerRequest) bool {
			action, _ := routing.RequestParams(req)
			return action != nil && action.Action == "health"
		},
	})
	req := limitRequest(t, "GET", "127.0.0.1", nil).WithAttribute(routing.ParamsAttribute, &routing.Params{Action: "health"})
	for range 3 {
		mustPass(t, m, req)
	}
}

// A custom identifier separates clients by whatever the application
// chooses (an API key here, the login name in the blog).
//
// Ports: Http/Middleware/RateLimitMiddlewareTest::testCustomIdentifier
func TestRateLimitCustomIdentifier(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{
		Limit: 1, Window: time.Minute,
		IdentifierFunc: func(req *cakehttp.ServerRequest) string { return req.HeaderLine("X-API-Key") },
	})
	key := func(k string) *cakehttp.ServerRequest {
		return limitRequest(t, "GET", "127.0.0.1", map[string]string{"X-API-Key": k})
	}
	mustPass(t, m, key("key1"))
	mustPass(t, m, key("key2"))
	mustRefuse(t, m, key("key1"))
}

// Costly requests take more of the limit; a window under a second and a
// negative cost are configuration errors, not silently accepted.
//
// Ports: Http/Middleware/RateLimitMiddlewareTest::testCostCallback, Http/Middleware/RateLimitMiddlewareTest::testInvalidWindow, Http/Middleware/RateLimitMiddlewareTest::testNegativeCost
func TestRateLimitCost(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{
		Limit: 10, Window: time.Minute,
		Cost: func(req *cakehttp.ServerRequest) int {
			if req.Method() == "POST" {
				return 5
			}
			return 1
		},
	})
	if r := mustPass(t, m, limitRequest(t, "GET", "127.0.0.1", nil)); r.Header().Get("X-RateLimit-Remaining") != "9" {
		t.Fatal(r.Header())
	}
	if r := mustPass(t, m, limitRequest(t, "POST", "127.0.0.1", nil)); r.Header().Get("X-RateLimit-Remaining") != "4" {
		t.Fatal(r.Header())
	}

	// CakePHP refuses a short window on every request; here the
	// constructor does, so a misconfiguration is not a 500 per request.
	_, err := cakehttp.NewRateLimitMiddleware(cakehttp.RateLimitConfig{Window: 500 * time.Millisecond})
	if !errors.Is(err, cakehttp.ErrRateLimitConfig) || !strings.Contains(err.Error(), "window must be at least 1 second, `500ms` given") {
		t.Fatalf("got %v", err)
	}
	_, err = cakehttp.NewRateLimitMiddleware(cakehttp.RateLimitConfig{Limiters: map[string]cakehttp.RateLimiterOptions{"x": {Window: time.Millisecond}}})
	if !errors.Is(err, cakehttp.ErrRateLimitConfig) || !strings.Contains(err.Error(), `limiter "x"`) {
		t.Fatalf("got %v", err)
	}
	negative := newRateLimit(t, cakehttp.RateLimitConfig{Cost: func(*cakehttp.ServerRequest) int { return -1 }})
	_, err = negative.Process(limitRequest(t, "GET", "127.0.0.1", nil), okHandler)
	if !errors.Is(err, cakehttp.ErrRateLimitConfig) || !strings.Contains(err.Error(), "cost must not be negative, `-1` given") {
		t.Fatalf("got %v", err)
	}
}

// A logged-in user is limited as a user, wherever they connect from.
//
// Ports: Http/Middleware/RateLimitMiddlewareTest::testUserIdentification
func TestRateLimitByUser(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 1, Window: time.Minute, Identifier: []string{cakehttp.RateLimitByUser}})
	identity := map[string]any{"id": "123"}
	req := limitRequest(t, "GET", "127.0.0.1", nil).WithAttribute("identity", identity)
	if r := mustPass(t, m, req); r.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatal(r.Header())
	}
	mustRefuse(t, m, limitRequest(t, "GET", "10.0.0.9", nil).WithAttribute("identity", identity))
	// Anonymous requests fall back to the address.
	mustPass(t, m, limitRequest(t, "GET", "10.0.0.9", nil))
}

// Each route has its own limit per client.
//
// Ports: Http/Middleware/RateLimitMiddlewareTest::testRouteIdentification
func TestRateLimitByRoute(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 1, Window: time.Minute, Identifier: []string{cakehttp.RateLimitByRoute}})
	route := func(action string) *cakehttp.ServerRequest {
		return limitRequest(t, "GET", "127.0.0.1", nil).
			WithAttribute(routing.ParamsAttribute, &routing.Params{Controller: "Users", Action: action})
	}
	if r := mustPass(t, m, route("login")); r.Header().Get("X-RateLimit-Remaining") != "0" {
		t.Fatal(r.Header())
	}
	mustPass(t, m, route("logout"))
	mustRefuse(t, m, route("login"))
}

// Retry-After counts from the clock the limiter uses: 110 seconds are
// left of a 120-second fixed window entered 10 seconds in.
//
// Ports: Http/Middleware/RateLimitMiddlewareTest::testRetryAfterUsesTestNow
func TestRateLimitRetryAfterUsesClock(t *testing.T) {
	now := time.Unix(1800000000+10, 0)
	m := newRateLimit(t, cakehttp.RateLimitConfig{
		Limit: 1, Window: 120 * time.Second, Strategy: cakehttp.StrategyFixedWindow,
		Clock: func() time.Time { return now },
	})
	req := limitRequest(t, "GET", "127.0.0.1", nil)
	mustPass(t, m, req)
	if he := mustRefuse(t, m, req); he.Headers.Get("Retry-After") != "110" {
		t.Fatalf("Retry-After %q, want 110", he.Headers.Get("Retry-After"))
	}
}

// API keys and bearer tokens identify clients by a digest of the token,
// so the token itself is never a cache key.
func TestRateLimitByAPIKey(t *testing.T) {
	var keys []string
	m := newRateLimit(t, cakehttp.RateLimitConfig{
		Limit: 1, Window: time.Minute, Identifier: []string{cakehttp.RateLimitByAPIKey},
		KeyGenerator: func(id string, _ *cakehttp.ServerRequest) string {
			keys = append(keys, id)
			return id
		},
	})
	mustPass(t, m, limitRequest(t, "GET", "127.0.0.1", map[string]string{"Authorization": "Bearer secret-token"}))
	mustRefuse(t, m, limitRequest(t, "GET", "10.0.0.1", map[string]string{"Authorization": "Bearer secret-token"}))
	mustPass(t, m, limitRequest(t, "GET", "127.0.0.1", map[string]string{"X-API-Key": "secret-key"}))
	mustPass(t, m, limitRequest(t, "GET", "127.0.0.1", nil))
	if !strings.HasPrefix(keys[0], "bearer_") || !strings.HasPrefix(keys[2], "token_") || keys[3] != "127.0.0.1" {
		t.Fatalf("identifiers %q", keys)
	}
	for _, k := range keys {
		if strings.Contains(k, "secret") {
			t.Fatalf("identifier %q contains the token", k)
		}
	}
}

// Named limiters apply their own limit and message to the requests the
// resolver picks, counted apart from the default limiter, and Reset forgives a client under the limiter its
// request resolves to.
func TestRateLimitNamedLimitersAndReset(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{
		Limit: 100, Window: time.Minute, Cache: cache.NewArrayEngine(10),
		Limiters: map[string]cakehttp.RateLimiterOptions{
			"strict": {Limit: 1, Message: "Slow down.", Strategy: cakehttp.StrategyTokenBucket},
		},
		LimiterResolver: func(req *cakehttp.ServerRequest) string {
			if req.Method() == "POST" {
				return "strict"
			}
			return ""
		},
	})
	post := limitRequest(t, "POST", "127.0.0.1", nil)
	mustPass(t, m, post)
	if he := mustRefuse(t, m, post); he.Message != "Slow down." {
		t.Fatal(he.Message)
	}
	if r := mustPass(t, m, limitRequest(t, "GET", "127.0.0.1", nil)); r.Header().Get("X-RateLimit-Limit") != "100" {
		t.Fatal(r.Header())
	}
	if err := m.Reset(post); err != nil {
		t.Fatal(err)
	}
	// The default limiter counts apart: a GET neither uses up nor resets
	// the strict limit.
	mustPass(t, m, limitRequest(t, "GET", "127.0.0.1", nil))
	mustPass(t, m, post)
	mustPass(t, m, limitRequest(t, "GET", "127.0.0.1", nil))
	mustRefuse(t, m, post)
}

// A limit of 0 refuses every request in CakePHP (`limit` is read with
// ??, so 0 stays 0); since the zero value of Limit is the default, a
// negative Limit says it here.
func TestRateLimitZeroRefusesEveryRequest(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{Limit: -1})
	mustRefuse(t, m, limitRequest(t, "GET", "127.0.0.1", nil))
	byFunc := newRateLimit(t, cakehttp.RateLimitConfig{LimitFunc: func(*cakehttp.ServerRequest, string) int { return 0 }})
	mustRefuse(t, m, limitRequest(t, "GET", "127.0.0.1", nil))
	mustRefuse(t, byFunc, limitRequest(t, "GET", "127.0.0.1", nil))
}

// X-RateLimit-Reset-Date is PHP's date('c'): an ISO 8601 date with a
// +hh:mm offset, never Z. gocake writes it in UTC whatever the server's
// zone, so clients see the same header from every server.
func TestRateLimitResetDateIsUTCWithOffset(t *testing.T) {
	zone := time.FixedZone("UTC+2", 2*3600)
	now := time.Date(2026, 12, 6, 10, 0, 30, 0, zone)
	m := newRateLimit(t, cakehttp.RateLimitConfig{Strategy: cakehttp.StrategyFixedWindow, Clock: func() time.Time { return now }})
	r := mustPass(t, m, limitRequest(t, "GET", "127.0.0.1", nil))
	if got := r.Header().Get("X-RateLimit-Reset-Date"); got != "2026-12-06T08:01:00+00:00" {
		t.Fatalf("X-RateLimit-Reset-Date = %q, want 2026-12-06T08:01:00+00:00", got)
	}
}

// Reset forgets a fixed-window count whatever the window: CakePHP's
// fixed window reset() deletes the hour-long window only, so a
// one-minute limit could never be forgiven.
func TestRateLimitResetFixedWindowOfAnyWindow(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 1, Window: time.Minute, Strategy: cakehttp.StrategyFixedWindow})
	req := limitRequest(t, "GET", "127.0.0.1", nil)
	mustPass(t, m, req)
	mustRefuse(t, m, req)
	if err := m.Reset(req); err != nil {
		t.Fatal(err)
	}
	mustPass(t, m, req)
}

// Behind a reverse proxy every request comes from the proxy's address;
// ClientIPAddr limits by ServerRequest.ClientIP, which reads
// X-Forwarded-For only when the proxy is trusted and skips the trusted
// proxies, so two clients behind one proxy are counted apart and a
// client cannot pick its identity when the proxy is not trusted.
func TestRateLimitByClientIPBehindATrustedProxy(t *testing.T) {
	m := newRateLimit(t, cakehttp.RateLimitConfig{Limit: 1, IPHeader: []string{cakehttp.ClientIPAddr}})
	from := func(xff string, trust bool) *cakehttp.ServerRequest {
		return limitRequest(t, "GET", "10.0.0.1", map[string]string{"X-Forwarded-For": xff}).WithTrustProxy(trust)
	}
	mustPass(t, m, from("203.0.113.7", true))
	mustPass(t, m, from("198.51.100.9", true))
	mustRefuse(t, m, from("203.0.113.7", true))
	// Untrusted, X-Forwarded-For is ignored: both are the proxy.
	mustPass(t, m, from("192.0.2.1", false))
	mustRefuse(t, m, from("192.0.2.2", false))
}
