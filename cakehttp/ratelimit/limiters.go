package ratelimit

import (
	"context"
	"fmt"
	"math"
	"sync"
	"time"
)

// The limiters below read and write a client's cache entry under that
// client's lock, so that concurrent attempts of one identifier in one
// process are counted one after the other while other identifiers go
// ahead. CakePHP's get-then-set is not atomic; with a cache shared by
// several processes it is not atomic here either.

// keyedLocks hands out one lock per identifier, created on first use and
// dropped when its last holder or waiter leaves, so the map holds only
// identifiers with an attempt in flight.
type keyedLocks struct {
	mu    sync.Mutex
	locks map[string]*keyedLock
}

// keyedLock is a one-slot channel, so that a waiter can give up when its
// context ends, and the number of goroutines holding or waiting for it.
type keyedLock struct {
	ch   chan struct{}
	refs int
}

// acquire takes the lock of key, or returns ctx's error if ctx ends
// first. On success the caller must call release(key).
func (k *keyedLocks) acquire(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	k.mu.Lock()
	if k.locks == nil {
		k.locks = make(map[string]*keyedLock)
	}
	l := k.locks[key]
	if l == nil {
		l = &keyedLock{ch: make(chan struct{}, 1)}
		k.locks[key] = l
	}
	l.refs++
	k.mu.Unlock()
	select {
	case l.ch <- struct{}{}:
		return nil
	case <-ctx.Done():
		k.leave(key, l)
		return ctx.Err()
	}
}

// release frees the lock of key taken by acquire.
func (k *keyedLocks) release(key string) {
	k.mu.Lock()
	l := k.locks[key]
	k.mu.Unlock()
	<-l.ch
	k.leave(key, l)
}

// leave drops one reference to l, and l itself when it was the last.
func (k *keyedLocks) leave(key string, l *keyedLock) {
	k.mu.Lock()
	defer k.mu.Unlock()
	l.refs--
	if l.refs == 0 {
		delete(k.locks, key)
	}
}

// SlidingWindow approximates a sliding window from the counts of the
// current and the previous fixed window, the previous one weighted by how
// much of it still overlaps, CakePHP's SlidingWindowRateLimiter.
type SlidingWindow struct {
	cache Cache
	clock Clock
	locks keyedLocks
}

// NewSlidingWindow returns the limiter on cache, reading the time from
// clock (nil: time.Now).
func NewSlidingWindow(cache Cache, clock Clock) *SlidingWindow {
	return &SlidingWindow{cache: cache, clock: clock}
}

// Attempt implements RateLimiter.
func (l *SlidingWindow) Attempt(ctx context.Context, identifier string, limit int, window time.Duration, cost int) (Result, error) {
	w, err := windowSeconds(window)
	if err != nil {
		return Result{}, err
	}
	if err := l.locks.acquire(ctx, identifier); err != nil {
		return Result{}, err
	}
	defer l.locks.release(identifier)
	now := l.clock.Now().Unix()
	data, _, err := l.cache.Get(ctx, identifier)
	if err != nil {
		return Result{}, fmt.Errorf("ratelimit: reading %q: %w", identifier, err)
	}
	windowStart := intField(data, "window_start", now)
	// Entries written by older CakePHP versions only have `count`.
	current := intField(data, "current", intField(data, "count", 0))
	previous := intField(data, "previous", 0)

	elapsed := now - windowStart
	if elapsed >= w {
		if elapsed < 2*w {
			previous = current
		} else {
			previous = 0
		}
		current = 0
		windowStart += elapsed / w * w
		elapsed = now - windowStart
	}

	used := current + (previous*(w-elapsed)+w-1)/w
	c, lim := int64(cost), int64(limit)
	allowed := used+c <= lim
	reset := windowStart + w
	if !allowed {
		reset = retryAt(windowStart, w, lim, c, current, previous)
	} else {
		current += c
		used += c
		entry := map[string]int64{"window_start": windowStart, "current": current, "previous": previous}
		ttl := time.Duration(windowStart+2*w-now) * time.Second
		if err := l.cache.Set(ctx, identifier, entry, ttl); err != nil {
			return Result{}, fmt.Errorf("ratelimit: writing %q: %w", identifier, err)
		}
	}
	return Result{
		Allowed:   allowed,
		Limit:     limit,
		Remaining: int(max(0, lim-used)),
		Reset:     time.Unix(reset, 0),
	}, nil
}

// retryAt returns the first second at which an attempt of cost would be
// allowed, given the counts of the current and the previous window.
func retryAt(windowStart, window, limit, cost, current, previous int64) int64 {
	room := limit - cost - current
	if room >= 0 && previous > 0 {
		return windowStart + window - room*window/previous
	}
	room = limit - cost
	if room < 0 || current == 0 {
		return windowStart + 2*window
	}
	return windowStart + 2*window - room*window/current
}

// Reset implements RateLimiter; one entry holds every window, so window
// is not used.
func (l *SlidingWindow) Reset(ctx context.Context, identifier string, _ time.Duration) error {
	if err := l.locks.acquire(ctx, identifier); err != nil {
		return err
	}
	defer l.locks.release(identifier)
	return l.cache.Delete(ctx, identifier)
}

// FixedWindow counts attempts in windows aligned on multiples of the
// window's length, CakePHP's FixedWindowRateLimiter.
type FixedWindow struct {
	cache Cache
	clock Clock
	locks keyedLocks
}

// NewFixedWindow returns the limiter on cache, reading the time from
// clock (nil: time.Now).
func NewFixedWindow(cache Cache, clock Clock) *FixedWindow {
	return &FixedWindow{cache: cache, clock: clock}
}

// Attempt implements RateLimiter.
func (l *FixedWindow) Attempt(ctx context.Context, identifier string, limit int, window time.Duration, cost int) (Result, error) {
	w, err := windowSeconds(window)
	if err != nil {
		return Result{}, err
	}
	if err := l.locks.acquire(ctx, identifier); err != nil {
		return Result{}, err
	}
	defer l.locks.release(identifier)
	now := l.clock.Now().Unix()
	windowStart := now / w * w
	key := fmt.Sprintf("%s_%d", identifier, windowStart)
	data, _, err := l.cache.Get(ctx, key)
	if err != nil {
		return Result{}, fmt.Errorf("ratelimit: reading %q: %w", key, err)
	}
	count := intValue(data, 0)
	c, lim := int64(cost), int64(limit)
	allowed := count+c <= lim
	if allowed {
		count += c
		ttl := time.Duration(windowStart+w-now) * time.Second
		if err := l.cache.Set(ctx, key, count, ttl); err != nil {
			return Result{}, fmt.Errorf("ratelimit: writing %q: %w", key, err)
		}
	}
	return Result{
		Allowed:   allowed,
		Limit:     limit,
		Remaining: int(max(0, lim-count)),
		Reset:     time.Unix(windowStart+w, 0),
	}, nil
}

// Reset implements RateLimiter: it forgets the count of the window of
// that length holding the current time. CakePHP's reset() has no window
// and always deletes the hour-long one, so it forgets nothing under any
// other window.
func (l *FixedWindow) Reset(ctx context.Context, identifier string, window time.Duration) error {
	w, err := windowSeconds(window)
	if err != nil {
		return err
	}
	if err := l.locks.acquire(ctx, identifier); err != nil {
		return err
	}
	defer l.locks.release(identifier)
	windowStart := l.clock.Now().Unix() / w * w
	return l.cache.Delete(ctx, fmt.Sprintf("%s_%d", identifier, windowStart))
}

// TokenBucket holds limit tokens per identifier, refilled evenly over
// the window; an attempt takes cost tokens, CakePHP's
// TokenBucketRateLimiter. Every attempt, refused or not, stores the
// refilled bucket and the time it was refilled, as CakePHP's does; a
// refused attempt takes no tokens.
type TokenBucket struct {
	cache Cache
	clock Clock
	locks keyedLocks
}

// NewTokenBucket returns the limiter on cache, reading the time from
// clock (nil: time.Now).
func NewTokenBucket(cache Cache, clock Clock) *TokenBucket {
	return &TokenBucket{cache: cache, clock: clock}
}

// Attempt implements RateLimiter.
func (l *TokenBucket) Attempt(ctx context.Context, identifier string, limit int, window time.Duration, cost int) (Result, error) {
	w, err := windowSeconds(window)
	if err != nil {
		return Result{}, err
	}
	if err := l.locks.acquire(ctx, identifier); err != nil {
		return Result{}, err
	}
	defer l.locks.release(identifier)
	t := l.clock.Now()
	now := float64(t.UnixMicro()) / 1e6
	data, _, err := l.cache.Get(ctx, identifier)
	if err != nil {
		return Result{}, fmt.Errorf("ratelimit: reading %q: %w", identifier, err)
	}
	tokens := floatField(data, "tokens", float64(limit))
	lastUpdate := floatField(data, "last_update", now)
	refillRate := float64(limit) / float64(w)
	tokens = math.Min(float64(limit), tokens+(now-lastUpdate)*refillRate)
	allowed := tokens >= float64(cost)
	if allowed {
		tokens -= float64(cost)
	}
	entry := map[string]float64{"tokens": tokens, "last_update": now}
	if err := l.cache.Set(ctx, identifier, entry, time.Duration(w)*time.Second); err != nil {
		return Result{}, fmt.Errorf("ratelimit: writing %q: %w", identifier, err)
	}
	// A bucket of no tokens is always full; CakePHP divides by zero.
	secondsToFull := 0.0
	if refillRate > 0 {
		secondsToFull = (float64(limit) - tokens) / refillRate
	}
	return Result{
		Allowed:   allowed,
		Limit:     limit,
		Remaining: int(max(0, tokens)),
		Reset:     time.Unix(int64(now+secondsToFull), 0),
	}, nil
}

// Reset implements RateLimiter; one entry holds the bucket, so window is
// not used.
func (l *TokenBucket) Reset(ctx context.Context, identifier string, _ time.Duration) error {
	if err := l.locks.acquire(ctx, identifier); err != nil {
		return err
	}
	defer l.locks.release(identifier)
	return l.cache.Delete(ctx, identifier)
}

// intField returns data[key] as an integer, or def when data is not a
// map or has no such number.
func intField(data any, key string, def int64) int64 {
	switch m := data.(type) {
	case map[string]int64:
		if v, ok := m[key]; ok {
			return v
		}
	case map[string]any:
		if v, ok := m[key]; ok {
			return intValue(v, def)
		}
	}
	return def
}

// floatField returns data[key] as a float, or def when data is not a map
// or has no such number: the token bucket's map as it was written, or as
// a cache that serialises values hands it back (map[string]any).
func floatField(data any, key string, def float64) float64 {
	switch m := data.(type) {
	case map[string]float64:
		if v, ok := m[key]; ok {
			return v
		}
	case map[string]any:
		switch n := m[key].(type) {
		case float64:
			return n
		case int64:
			return float64(n)
		case int:
			return float64(n)
		}
	}
	return def
}

// intValue returns v as an integer, or def when it is not a number.
func intValue(v any, def int64) int64 {
	switch n := v.(type) {
	case int64:
		return n
	case int:
		return int64(n)
	case float64:
		return int64(n)
	}
	return def
}
