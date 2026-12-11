// Package ratelimit holds the rate limiting strategies of CakePHP's
// Http\RateLimit namespace: a sliding window, a fixed window and a token
// bucket, each keeping its counters in a Cache. cakehttp's
// RateLimitMiddleware uses them; they can also be used on their own.
package ratelimit

import (
	"context"
	"errors"
	"time"
)

// Result is the outcome of one attempt, CakePHP's result array.
type Result struct {
	// Allowed reports whether the attempt fits in the limit.
	Allowed bool
	// Limit is the limit the attempt was checked against.
	Limit int
	// Remaining is how much of the limit is left after the attempt.
	Remaining int
	// Reset is when the limit is next restored, in whole seconds: the end
	// of the window, or when a refused attempt would be allowed.
	Reset time.Time
}

// RateLimiter counts attempts per identifier, CakePHP's
// RateLimiterInterface. Implementations are safe for concurrent use.
type RateLimiter interface {
	// Attempt records an attempt of cost by identifier when it fits in
	// limit per window, and reports the outcome. A refused attempt does
	// not count against the limit, but a limiter may still write its
	// entry (TokenBucket stores the bucket it refilled, as CakePHP's
	// does). A limit of 0 or less refuses every attempt of a positive
	// cost. A window under one second is an error.
	Attempt(ctx context.Context, identifier string, limit int, window time.Duration, cost int) (Result, error)
	// Reset forgets the attempts of identifier under limits of window,
	// the window its attempts were made with (CakePHP's reset() has no
	// window, and its fixed window assumes an hour).
	Reset(ctx context.Context, identifier string, window time.Duration) error
}

// Clock returns the current time; nil means time.Now. Tests set it, as
// CakePHP's tests set DateTime's test now.
type Clock func() time.Time

// Now returns the time of the clock.
func (c Clock) Now() time.Time {
	if c == nil {
		return time.Now()
	}
	return c()
}

// ErrWindow is returned by Attempt for a window under one second.
var ErrWindow = errors.New("ratelimit: window must be at least 1 second")

// windowSeconds returns window in whole seconds, or ErrWindow when that
// is not positive (CakePHP's window is an int of seconds).
func windowSeconds(window time.Duration) (int64, error) {
	w := int64(window / time.Second)
	if w <= 0 {
		return 0, ErrWindow
	}
	return w, nil
}

// Cache is the part of a PSR-16 cache the limiters use. Get reports
// whether key holds an unexpired value. The values are the limiters'
// maps (map[string]int64 for the windows, map[string]float64 for the
// token bucket), as CakePHP stores arrays; a cache that serialises them
// may hand them back as map[string]any of numbers. Every cache.Engine
// (cache.NewArrayEngine in memory, or a configured cache.Pool) is one.
type Cache interface {
	Get(ctx context.Context, key string) (value any, ok bool, err error)
	Set(ctx context.Context, key string, value any, ttl time.Duration) error
	Delete(ctx context.Context, key string) error
}
