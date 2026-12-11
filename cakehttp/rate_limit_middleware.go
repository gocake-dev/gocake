package cakehttp

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp/ratelimit"
)

// The ways RateLimitMiddleware identifies a client, CakePHP's
// IDENTIFIER_* constants.
const (
	RateLimitByIP     = "ip"
	RateLimitByUser   = "user"
	RateLimitByRoute  = "route"
	RateLimitByAPIKey = "api_key"
	RateLimitByToken  = "token"
)

// The rate limiting strategies, CakePHP's STRATEGY_* constants.
const (
	StrategySlidingWindow = "sliding_window"
	StrategyTokenBucket   = "token_bucket"
	StrategyFixedWindow   = "fixed_window"
)

// The RateLimitConfig.IPHeader entries that are not headers.
const (
	// RemoteAddrIP stands for the connecting address.
	RemoteAddrIP = "remote_addr"
	// ClientIPAddr stands for ServerRequest.ClientIP: behind a reverse
	// proxy the server trusts (ServerConfig.TrustProxy), the address the
	// proxy reports, skipping the trusted proxies; otherwise the
	// connecting address.
	ClientIPAddr = "client_ip"
)

// The defaults of RateLimitConfig.
const (
	DefaultRateLimit        = 60
	DefaultRateLimitWindow  = time.Minute
	DefaultRateLimitMessage = "Rate limit exceeded. Please try again later."
)

// NewLimiter makes a rate limiter on a cache, CakePHP's `strategyClass`.
type NewLimiter func(ratelimit.Cache, ratelimit.Clock) ratelimit.RateLimiter

// RateLimiterOptions are a named limiter of RateLimitConfig.Limiters.
// Zero fields take the middleware's value; a negative Limit refuses every
// request. The limiter is made by Limiter, else by the middleware's
// Limiter, else by Strategy: as in CakePHP, a middleware-wide Limiter
// (strategyClass) wins over a named limiter's Strategy.
type RateLimiterOptions struct {
	Limit    int
	Window   time.Duration
	Strategy string
	Limiter  NewLimiter
	Message  string
}

// RateLimitConfig configures RateLimitMiddleware; the zero value is
// CakePHP's defaults: 60 requests a minute per client address, sliding
// window, rate limit headers and Retry-After sent.
type RateLimitConfig struct {
	// Limit is the number of requests allowed per Window
	// (DefaultRateLimit when 0). A negative limit is CakePHP's limit 0:
	// every request is refused.
	Limit int
	// Window is the period limits apply to, at least a second
	// (DefaultRateLimitWindow when 0).
	Window time.Duration
	// Identifier lists the RateLimitBy* ways to identify a client, joined
	// with "_" when there are several; [RateLimitByIP] when empty.
	Identifier []string
	// Strategy is one of the Strategy* constants; unknown or empty is the
	// sliding window.
	Strategy string
	// Limiter, when set, makes the limiter instead of Strategy.
	Limiter NewLimiter
	// Cache holds the counters; a cache.ArrayEngine of the default
	// size when nil. Every limiter of the middleware shares it.
	Cache ratelimit.Cache
	// NoHeaders leaves out the X-RateLimit-* response headers.
	NoHeaders bool
	// Message is the message of the 429 error (DefaultRateLimitMessage
	// when empty).
	Message string
	// SkipCheck, when it returns true, lets the request through uncounted.
	SkipCheck func(*ServerRequest) bool
	// Cost returns what a request costs (1 when nil). A negative cost is
	// an error.
	Cost func(*ServerRequest) int
	// IdentifierFunc, when set, identifies the client instead of
	// Identifier.
	IdentifierFunc func(*ServerRequest) string
	// LimitFunc, when set, returns the limit of a request instead of
	// Limit; 0 or less refuses the request.
	LimitFunc func(req *ServerRequest, identifier string) int
	// IPHeader lists where the client address is read, in order:
	// RemoteAddrIP, ClientIPAddr or header names, whose left-most
	// comma-separated entry is taken. [RemoteAddrIP] when empty.
	// Forwarded headers are sent by clients: name one only when a proxy
	// you control overwrites it; behind a proxy, ClientIPAddr is the safe
	// choice.
	IPHeader []string
	// NoRetryAfter leaves out the Retry-After header of the 429 error.
	NoRetryAfter bool
	// KeyGenerator, when set, makes the cache key of an identifier.
	KeyGenerator func(identifier string, req *ServerRequest) string
	// TokenHeaders are the headers RateLimitByAPIKey reads, in order
	// (Authorization and X-API-Key when empty).
	TokenHeaders []string
	// Limiters are named limiters with their own options, chosen by
	// LimiterResolver or by the route's `_rateLimiter` parameter.
	Limiters map[string]RateLimiterOptions
	// LimiterResolver returns the name of the limiter for a request, ""
	// for the default one.
	LimiterResolver func(*ServerRequest) string
	// Clock reads the time; nil is time.Now.
	Clock ratelimit.Clock
}

// RateLimitMiddleware refuses requests past a limit per client with a
// 429 error carrying Retry-After, and adds X-RateLimit-* headers to the
// responses it lets through, CakePHP's RateLimitMiddleware. Its limiters
// are made once, so it is safe for concurrent use.
type RateLimitMiddleware struct {
	config   RateLimitConfig
	limiter  ratelimit.RateLimiter
	limiters map[string]ratelimit.RateLimiter
}

// NewRateLimitMiddleware returns the middleware, or an error wrapping
// ErrRateLimitConfig when the window or the window of a named limiter is
// under a second (CakePHP checks those on every request).
//
// The configuration is copied: changing the caller's Limiters map or
// Identifier, IPHeader and TokenHeaders slices afterwards changes nothing.
func NewRateLimitMiddleware(config RateLimitConfig) (*RateLimitMiddleware, error) {
	config.Identifier = slices.Clone(config.Identifier)
	config.IPHeader = slices.Clone(config.IPHeader)
	config.TokenHeaders = slices.Clone(config.TokenHeaders)
	config.Limiters = maps.Clone(config.Limiters)
	switch {
	case config.Limit == 0:
		config.Limit = DefaultRateLimit
	case config.Limit < 0:
		config.Limit = 0
	}
	if config.Window == 0 {
		config.Window = DefaultRateLimitWindow
	}
	if err := checkWindow(config.Window); err != nil {
		return nil, err
	}
	for name, o := range config.Limiters {
		if o.Window == 0 {
			continue
		}
		if err := checkWindow(o.Window); err != nil {
			return nil, fmt.Errorf("limiter %q: %w", name, err)
		}
	}
	if len(config.Identifier) == 0 {
		config.Identifier = []string{RateLimitByIP}
	}
	if config.Message == "" {
		config.Message = DefaultRateLimitMessage
	}
	if len(config.IPHeader) == 0 {
		config.IPHeader = []string{RemoteAddrIP}
	}
	if len(config.TokenHeaders) == 0 {
		config.TokenHeaders = []string{"Authorization", "X-API-Key"}
	}
	if config.Cache == nil {
		config.Cache = cache.NewArrayEngine(0)
	}
	m := &RateLimitMiddleware{config: config, limiters: make(map[string]ratelimit.RateLimiter, len(config.Limiters))}
	m.limiter = m.newLimiter(config.Limiter, config.Strategy)
	for name, o := range config.Limiters {
		if o.Limiter == nil && o.Strategy == "" {
			m.limiters[name] = m.limiter
			continue
		}
		// As getRateLimiter: the limiter's own Limiter, else the
		// middleware's (strategyClass takes precedence over any
		// strategy), else the limiter's Strategy.
		newFn := o.Limiter
		if newFn == nil {
			newFn = config.Limiter
		}
		m.limiters[name] = m.newLimiter(newFn, o.Strategy)
	}
	return m, nil
}

func checkWindow(window time.Duration) error {
	if window < time.Second {
		return fmt.Errorf("%w: window must be at least 1 second, `%s` given", ErrRateLimitConfig, window)
	}
	return nil
}

func (m *RateLimitMiddleware) newLimiter(newFn NewLimiter, strategy string) ratelimit.RateLimiter {
	if newFn != nil {
		return newFn(m.config.Cache, m.config.Clock)
	}
	switch strategy {
	case StrategyTokenBucket:
		return ratelimit.NewTokenBucket(m.config.Cache, m.config.Clock)
	case StrategyFixedWindow:
		return ratelimit.NewFixedWindow(m.config.Cache, m.config.Clock)
	default:
		return ratelimit.NewSlidingWindow(m.config.Cache, m.config.Clock)
	}
}

// ErrRateLimitConfig is wrapped by the errors of a window under a second
// (from NewRateLimitMiddleware) or a negative cost (from Process, since
// RateLimitConfig.Cost is called per request), CakePHP's
// InvalidArgumentException.
var ErrRateLimitConfig = errors.New("invalid rate limit")

// Process implements Middleware.
func (m *RateLimitMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	if m.config.SkipCheck != nil && m.config.SkipCheck(req) {
		return next.Handle(req)
	}
	name, opts, limiter := m.resolve(req)
	identifier := m.identifier(req)
	limit := opts.Limit
	if limit == 0 {
		limit = m.config.Limit
		if m.config.LimitFunc != nil {
			limit = m.config.LimitFunc(req, identifier)
		}
	}
	limit = max(0, limit)
	window := m.window(opts)
	cost := 1
	if m.config.Cost != nil {
		cost = m.config.Cost(req)
	}
	if cost < 0 {
		return nil, fmt.Errorf("%w: cost must not be negative, `%d` given", ErrRateLimitConfig, cost)
	}
	result, err := limiter.Attempt(req.Context(), m.key(name, identifier, req), limit, window, cost)
	if err != nil {
		return nil, err
	}
	if !result.Allowed {
		message := opts.Message
		if message == "" {
			message = m.config.Message
		}
		e := NewTooManyRequestsError(message)
		if !m.config.NoRetryAfter {
			retry := max(1, result.Reset.Unix()-m.config.Clock.Now().Unix())
			e.Headers = http.Header{"Retry-After": {strconv.FormatInt(retry, 10)}}
		}
		return nil, e
	}
	resp, err := next.Handle(req)
	if err != nil || resp == nil || m.config.NoHeaders {
		return resp, err
	}
	h := resp.Header()
	h.Set("X-RateLimit-Limit", strconv.Itoa(result.Limit))
	h.Set("X-RateLimit-Remaining", strconv.Itoa(result.Remaining))
	h.Set("X-RateLimit-Reset", strconv.FormatInt(result.Reset.Unix(), 10))
	// PHP's date('c') in the zone the server runs in; here always UTC,
	// with date('c')'s +00:00 rather than RFC 3339's Z.
	h.Set("X-RateLimit-Reset-Date", result.Reset.UTC().Format("2006-01-02T15:04:05-07:00"))
	return resp, nil
}

// Reset forgets the requests counted for the client of req, under the
// limiter req resolves to: an application calls it to forgive a client,
// after a successful login say. CakePHP's middleware has no such method;
// its limiters' reset() needs the key, which the middleware makes.
func (m *RateLimitMiddleware) Reset(req *ServerRequest) error {
	name, opts, limiter := m.resolve(req)
	return limiter.Reset(req.Context(), m.key(name, m.identifier(req), req), m.window(opts))
}

// window returns the window of a named limiter's options, else the
// middleware's.
func (m *RateLimitMiddleware) window(opts RateLimiterOptions) time.Duration {
	if opts.Window != 0 {
		return opts.Window
	}
	return m.config.Window
}

// resolve returns the name, options and limiter of the named limiter of
// req, or "", the zero options and the default limiter.
func (m *RateLimitMiddleware) resolve(req *ServerRequest) (string, RateLimiterOptions, ratelimit.RateLimiter) {
	if m.config.LimiterResolver != nil {
		if name := m.config.LimiterResolver(req); name != "" {
			if o, ok := m.config.Limiters[name]; ok {
				return name, o, m.limiters[name]
			}
		}
	}
	if name, ok := routeParam(req, "_rateLimiter"); ok {
		if o, ok := m.config.Limiters[name]; ok {
			return name, o, m.limiters[name]
		}
	}
	return "", RateLimiterOptions{}, m.limiter
}

// routeParam returns a routing parameter of req. cakehttp cannot import
// routing, so the "params" attribute is read through its Get method.
func routeParam(req *ServerRequest, name string) (string, bool) {
	v, _ := req.Attribute("params")
	if p, ok := v.(interface{ Get(string) (string, bool) }); ok {
		return p.Get(name)
	}
	return "", false
}

func (m *RateLimitMiddleware) identifier(req *ServerRequest) string {
	if m.config.IdentifierFunc != nil {
		return m.config.IdentifierFunc(req)
	}
	parts := make([]string, len(m.config.Identifier))
	for i, kind := range m.config.Identifier {
		switch kind {
		case RateLimitByUser:
			parts[i] = m.userIdentifier(req)
		case RateLimitByRoute:
			parts[i] = m.routeIdentifier(req)
		case RateLimitByAPIKey, RateLimitByToken:
			parts[i] = m.apiKeyIdentifier(req)
		default:
			parts[i] = m.clientIP(req)
		}
	}
	return strings.Join(parts, "_")
}

// clientIP returns the client address from the first IPHeader entry that
// has one, else the connecting address, else "unknown".
func (m *RateLimitMiddleware) clientIP(req *ServerRequest) string {
	remote := req.remoteAddr()
	for _, header := range m.config.IPHeader {
		if strings.EqualFold(header, RemoteAddrIP) {
			if remote != "" {
				return remote
			}
			continue
		}
		if strings.EqualFold(header, ClientIPAddr) {
			if ip := req.ClientIP(); ip != "" {
				return ip
			}
			continue
		}
		if v := req.HeaderLine(header); v != "" {
			first, _, _ := strings.Cut(v, ",")
			return strings.TrimSpace(first)
		}
	}
	if remote == "" {
		return "unknown"
	}
	return remote
}

// userIdentifier identifies the logged-in user: an identity attribute
// with an Identifier method (authentication.Identity) or an "id" key,
// else the client address.
func (m *RateLimitMiddleware) userIdentifier(req *ServerRequest) string {
	v, _ := req.Attribute("identity")
	switch u := v.(type) {
	case interface{ Identifier() any }:
		if id := u.Identifier(); id != nil {
			return "user_" + fmt.Sprint(id)
		}
	case map[string]any:
		if id, ok := u["id"]; ok && id != nil {
			return "user_" + fmt.Sprint(id)
		}
	}
	return m.clientIP(req)
}

// routeIdentifier is plugin::Controller.action of the route, then the
// client address.
func (m *RateLimitMiddleware) routeIdentifier(req *ServerRequest) string {
	param := func(name, def string) string {
		if v, ok := routeParam(req, name); ok && v != "" {
			return v
		}
		return def
	}
	return fmt.Sprintf("%s::%s.%s_%s", param("plugin", "app"), param("controller", "unknown"),
		param("action", "unknown"), m.clientIP(req))
}

// apiKeyIdentifier hashes the first token header the request has; an
// Authorization header keeps its scheme. Without one it is the client
// address.
func (m *RateLimitMiddleware) apiKeyIdentifier(req *ServerRequest) string {
	for _, header := range m.config.TokenHeaders {
		v := req.HeaderLine(header)
		if v == "" {
			continue
		}
		if header == "Authorization" {
			if scheme, token, ok := strings.Cut(v, " "); ok {
				return strings.ToLower(scheme) + "_" + digest(token)
			}
		}
		return "token_" + digest(v)
	}
	return m.clientIP(req)
}

// key returns the cache key of identifier under the limiter named
// limiter ("" for the default one). CakePHP keys by the identifier only,
// so a client's requests under different limiters share one counter, and
// limiters of different strategies overwrite each other's entries, which
// lets alternating requests escape both limits; here each named limiter
// counts apart. A KeyGenerator is given the identifier as CakePHP's is.
func (m *RateLimitMiddleware) key(limiter, identifier string, req *ServerRequest) string {
	if m.config.KeyGenerator != nil {
		return m.config.KeyGenerator(identifier, req)
	}
	if limiter != "" {
		identifier = limiter + "\x00" + identifier
	}
	return "rate_limit_" + digest(identifier)
}

// digest is a SHA-256 prefix: CakePHP uses xxh3, which the standard
// library lacks and whose collisions a client could craft to share
// somebody else's limit.
func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:16])
}

// NewTooManyRequestsError returns a 429 HTTPError
// (TooManyRequestsException).
func NewTooManyRequestsError(message string) *HTTPError {
	return NewHTTPError(http.StatusTooManyRequests, message)
}
