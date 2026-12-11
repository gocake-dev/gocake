package ratelimit_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	cakecache "github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp/ratelimit"
)

const boundary = 1800000000

// testClock is a clock the test moves, CakePHP's DateTime::setTestNow.
type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock(t time.Time) *testClock { return &testClock{t: t} }

func (c *testClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) set(t time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = t
}

// fixture returns a memory cache and a clock at now, the cache reading
// the same clock.
func fixture(now time.Time) (*cakecache.ArrayEngine, *testClock) {
	clock := newClock(now)
	cache := cakecache.NewArrayEngine(0)
	cache.SetClock(clock.now)
	return cache, clock
}

func attempt(t *testing.T, l ratelimit.RateLimiter, id string, limit int, window time.Duration, cost int) ratelimit.Result {
	t.Helper()
	r, err := l.Attempt(context.Background(), id, limit, window, cost)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func check(t *testing.T, r ratelimit.Result, allowed bool, remaining int) {
	t.Helper()
	if r.Allowed != allowed || r.Remaining != remaining {
		t.Fatalf("got allowed=%v remaining=%d, want allowed=%v remaining=%d", r.Allowed, r.Remaining, allowed, remaining)
	}
}

func setEntry(t *testing.T, c ratelimit.Cache, id string, entry map[string]int64) {
	t.Helper()
	if err := c.Set(context.Background(), id, entry, 0); err != nil {
		t.Fatal(err)
	}
}

// A first attempt is allowed and leaves the rest of the limit; attempts
// past the limit are refused with nothing remaining, and each identifier
// has its own count. Costs take several units at once, and a refused
// attempt takes nothing.
//
// Ports: Http/RateLimit/SlidingWindowRateLimiterTest::testBasicAttempt, Http/RateLimit/SlidingWindowRateLimiterTest::testRateLimitExceeded, Http/RateLimit/SlidingWindowRateLimiterTest::testSeparateIdentifiers, Http/RateLimit/SlidingWindowRateLimiterTest::testCost, Http/RateLimit/SlidingWindowRateLimiterTest::testResetTime
func TestSlidingWindowCounts(t *testing.T) {
	now := time.Unix(boundary+7, 0)
	cache, clock := fixture(now)
	l := ratelimit.NewSlidingWindow(cache, clock.now)
	minute := time.Minute

	r := attempt(t, l, "test_user", 5, minute, 1)
	check(t, r, true, 4)
	if r.Limit != 5 || !r.Reset.After(now) {
		t.Fatalf("limit %d reset %v", r.Limit, r.Reset)
	}
	if r.Reset.Unix() < now.Unix()+60 || r.Reset.Unix() > now.Unix()+61 {
		t.Fatalf("reset %d should be one window from %d", r.Reset.Unix(), now.Unix())
	}

	for i := range 3 {
		check(t, attempt(t, l, "test_user_limit", 3, minute, 1), true, 3-i-1)
	}
	check(t, attempt(t, l, "test_user_limit", 3, minute, 1), false, 0)

	check(t, attempt(t, l, "user1", 1, minute, 1), true, 0)
	check(t, attempt(t, l, "user2", 1, minute, 1), true, 0)
	check(t, attempt(t, l, "user1", 1, minute, 1), false, 0)
	check(t, attempt(t, l, "user2", 1, minute, 1), false, 0)

	check(t, attempt(t, l, "test_cost", 10, minute, 3), true, 7)
	check(t, attempt(t, l, "test_cost", 10, minute, 5), true, 2)
	check(t, attempt(t, l, "test_cost", 10, minute, 3), false, 2)
	check(t, attempt(t, l, "test_cost", 10, minute, 2), true, 0)
}

// Reset gives an identifier its whole limit back, so that an
// application can forgive a client (after a successful login, say).
//
// Ports: Http/RateLimit/SlidingWindowRateLimiterTest::testReset
func TestSlidingWindowReset(t *testing.T) {
	cache, clock := fixture(time.Unix(boundary, 0))
	l := ratelimit.NewSlidingWindow(cache, clock.now)
	for range 2 {
		attempt(t, l, "test_reset", 2, time.Minute, 1)
	}
	check(t, attempt(t, l, "test_reset", 2, time.Minute, 1), false, 0)
	if err := l.Reset(context.Background(), "test_reset", time.Minute); err != nil {
		t.Fatal(err)
	}
	check(t, attempt(t, l, "test_reset", 2, time.Minute, 1), true, 1)
}

// The previous window counts in proportion to how much of it the sliding
// window still covers, rounded up, so that a burst at the end of one
// window cannot be followed by a full burst at the start of the next.
// Within the current window nothing decays, and the reported reset is
// the second the next attempt fits.
//
// Ports: Http/RateLimit/SlidingWindowRateLimiterTest::testSlidingWindowDecay, Http/RateLimit/SlidingWindowRateLimiterTest::testNoDecayWithinCurrentWindow, Http/RateLimit/SlidingWindowRateLimiterTest::testRepeatedAttemptsDoNotCompoundDecay, Http/RateLimit/SlidingWindowRateLimiterTest::testPreviousWindowExpires
func TestSlidingWindowDecay(t *testing.T) {
	now := time.Unix(boundary+5, 0)
	cache, clock := fixture(now)
	l := ratelimit.NewSlidingWindow(cache, clock.now)
	ts := now.Unix()

	// 30s into the next window, half of the previous 10 still counts.
	setEntry(t, cache, "test_sliding", map[string]int64{"window_start": ts - 90, "current": 10, "previous": 0})
	check(t, attempt(t, l, "test_sliding", 10, time.Minute, 1), true, 4)

	for range 5 {
		if !attempt(t, l, "test_no_bypass", 5, time.Minute, 1).Allowed {
			t.Fatal("the first five attempts should be allowed")
		}
	}
	start := ts - 12
	setEntry(t, cache, "test_no_bypass", map[string]int64{"window_start": start, "current": 5, "previous": 0})
	for range 10 {
		r := attempt(t, l, "test_no_bypass", 5, time.Minute, 1)
		check(t, r, false, 0)
		if r.Reset.Unix() != start+72 {
			t.Fatalf("reset %d, want %d", r.Reset.Unix(), start+72)
		}
	}

	start = ts - 72
	setEntry(t, cache, "test_compound", map[string]int64{"window_start": start, "current": 5, "previous": 0})
	check(t, attempt(t, l, "test_compound", 5, time.Minute, 1), true, 0)
	for range 10 {
		r := attempt(t, l, "test_compound", 5, time.Minute, 1)
		if r.Allowed || r.Reset.Unix() != start+84 {
			t.Fatalf("got allowed=%v reset=%d, want refused until %d", r.Allowed, r.Reset.Unix(), start+84)
		}
	}

	setEntry(t, cache, "test_previous_expires", map[string]int64{"window_start": ts - 130, "current": 5, "previous": 5})
	check(t, attempt(t, l, "test_previous_expires", 5, time.Minute, 1), true, 4)
}

// An entry with only CakePHP's older `count` key is still counted, so
// that a shared cache written by an older version does not reset limits.
//
// Ports: Http/RateLimit/SlidingWindowRateLimiterTest::testLegacyCacheEntry
func TestSlidingWindowLegacyEntry(t *testing.T) {
	now := time.Unix(boundary, 0)
	cache, clock := fixture(now)
	l := ratelimit.NewSlidingWindow(cache, clock.now)
	if err := cache.Set(context.Background(), "test_legacy", map[string]any{
		"count": 5, "reset": now.Unix() + 50, "window_start": float64(now.Unix() - 10),
	}, 0); err != nil {
		t.Fatal(err)
	}
	if attempt(t, l, "test_legacy", 5, time.Minute, 1).Allowed {
		t.Fatal("a legacy entry at the limit should refuse the attempt")
	}
}

// Once the window has passed, attempts are allowed again; a window under
// a second is refused rather than dividing by zero.
//
// Ports: Http/RateLimit/SlidingWindowRateLimiterTest::testWindowExpiration, Http/RateLimit/SlidingWindowRateLimiterTest::testZeroWindow
func TestSlidingWindowExpiry(t *testing.T) {
	now := time.Unix(boundary, 0)
	cache, clock := fixture(now)
	l := ratelimit.NewSlidingWindow(cache, clock.now)
	check(t, attempt(t, l, "test_expiration", 1, time.Second, 1), true, 0)
	check(t, attempt(t, l, "test_expiration", 1, time.Second, 1), false, 0)
	clock.set(now.Add(2 * time.Second))
	if !attempt(t, l, "test_expiration", 1, time.Second, 1).Allowed {
		t.Fatal("an attempt after the window should be allowed")
	}
	for _, w := range []time.Duration{0, 999 * time.Millisecond, -time.Second} {
		if _, err := l.Attempt(context.Background(), "test_zero_window", 5, w, 1); !errors.Is(err, ratelimit.ErrWindow) {
			t.Fatalf("window %v: got %v, want ErrWindow", w, err)
		}
	}
}

// A fixed window starts at a multiple of its length and ends there too,
// whatever the time of the first attempt; Reset forgets the current
// hour-long window.
//
// Ports: Http/RateLimit/FixedWindowRateLimiterTest::testAttemptUsesTestNow, Http/RateLimit/FixedWindowRateLimiterTest::testResetUsesTestNow
func TestFixedWindow(t *testing.T) {
	cache, clock := fixture(time.Unix(boundary+119, 0))
	l := ratelimit.NewFixedWindow(cache, clock.now)
	w := 120 * time.Second
	check(t, attempt(t, l, "test", 2, w, 1), true, 1)
	check(t, attempt(t, l, "test", 2, w, 1), true, 0)
	r := attempt(t, l, "test", 2, w, 1)
	check(t, r, false, 0)
	if r.Reset.Unix() != boundary+120 {
		t.Fatalf("reset %d, want %d", r.Reset.Unix(), boundary+120)
	}
	clock.set(time.Unix(boundary+120, 0))
	r = attempt(t, l, "test", 2, w, 1)
	check(t, r, true, 1)
	if r.Reset.Unix() != boundary+240 {
		t.Fatalf("reset %d, want %d", r.Reset.Unix(), boundary+240)
	}

	clock.set(time.Unix(boundary+10, 0))
	check(t, attempt(t, l, "hour", 1, time.Hour, 1), true, 0)
	check(t, attempt(t, l, "hour", 1, time.Hour, 1), false, 0)
	if err := l.Reset(context.Background(), "hour", time.Hour); err != nil {
		t.Fatal(err)
	}
	check(t, attempt(t, l, "hour", 1, time.Hour, 1), true, 0)
}

// A token bucket refills one token every window/limit, to the
// sub-second: 4.9 seconds into a 5-second refill nothing is back yet.
//
// Ports: Http/RateLimit/TokenBucketRateLimiterTest::testAttemptUsesTestNow
func TestTokenBucket(t *testing.T) {
	start := time.Unix(boundary, 0)
	cache, clock := fixture(start)
	l := ratelimit.NewTokenBucket(cache, clock.now)
	w := 10 * time.Second
	check(t, attempt(t, l, "test", 2, w, 1), true, 1)
	check(t, attempt(t, l, "test", 2, w, 1), true, 0)
	r := attempt(t, l, "test", 2, w, 1)
	if r.Allowed || r.Reset.Unix() != boundary+10 {
		t.Fatalf("got allowed=%v reset=%d, want refused until %d", r.Allowed, r.Reset.Unix(), boundary+10)
	}
	clock.set(start.Add(4900 * time.Millisecond))
	if attempt(t, l, "test", 2, w, 1).Allowed {
		t.Fatal("no token should be back after 4.9s")
	}
	clock.set(start.Add(5 * time.Second))
	if !attempt(t, l, "test", 2, w, 1).Allowed {
		t.Fatal("a token should be back after 5s")
	}
	if attempt(t, l, "test", 2, w, 1).Allowed {
		t.Fatal("only one token should be back after 5s")
	}
}

// Concurrent attempts are counted one after the other: of many
// simultaneous attempts on one identifier, exactly the limit get
// through.
func TestConcurrentAttemptsRespectTheLimit(t *testing.T) {
	cache, clock := fixture(time.Unix(boundary, 0))
	for name, l := range map[string]ratelimit.RateLimiter{
		"sliding": ratelimit.NewSlidingWindow(cache, clock.now),
		"fixed":   ratelimit.NewFixedWindow(cache, clock.now),
		"bucket":  ratelimit.NewTokenBucket(cache, clock.now),
	} {
		var wg sync.WaitGroup
		var mu sync.Mutex
		allowed := 0
		for range 50 {
			wg.Go(func() {
				r, err := l.Attempt(context.Background(), "concurrent-"+name, 10, time.Hour, 1)
				if err != nil {
					t.Error(err)
					return
				}
				if r.Allowed {
					mu.Lock()
					allowed++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		if allowed != 10 {
			t.Fatalf("%s: %d attempts allowed, want 10", name, allowed)
		}
	}
}

// A refused client keeps its counter in a full cache while a flood of
// new identifiers, each used once, passes through: the flood evicts its
// own entries, not the counter of the client it is meant to reset.
func TestArrayEngineFloodKeepsRefusedCounter(t *testing.T) {
	now := time.Unix(boundary, 0)
	clock := newClock(now)
	cache := cakecache.NewArrayEngine(4)
	cache.SetClock(clock.now)
	l := ratelimit.NewSlidingWindow(cache, clock.now)
	for i := range 3 {
		attempt(t, l, fmt.Sprint("other", i), 5, time.Minute, 1)
		attempt(t, l, fmt.Sprint("other", i), 5, time.Minute, 1)
	}
	for range 5 {
		attempt(t, l, "a", 5, time.Minute, 1)
	}
	check(t, attempt(t, l, "a", 5, time.Minute, 1), false, 0)
	for i := range 1000 {
		attempt(t, l, fmt.Sprint("flood", i), 5, time.Minute, 1)
	}
	if cache.Len() != 4 {
		t.Fatalf("len %d, want 4", cache.Len())
	}
	check(t, attempt(t, l, "a", 5, time.Minute, 1), false, 0)
	// Only the least recently used returned entry made room for the
	// first flood entry; the other clients kept theirs.
	check(t, attempt(t, l, "other2", 5, time.Minute, 1), true, 2)
}

// blockingCache holds every Get until release is closed.
type blockingCache struct {
	ratelimit.Cache
	entered chan struct{}
	release chan struct{}
}

func (c *blockingCache) Get(ctx context.Context, key string) (any, bool, error) {
	c.entered <- struct{}{}
	<-c.release
	return c.Cache.Get(ctx, key)
}

// An attempt waiting for the limiter's lock gives up when its context
// ends: a slow cache must not hold every request past its deadline.
func TestAttemptWaitingForLockHonoursContext(t *testing.T) {
	for _, mk := range []func(ratelimit.Cache) ratelimit.RateLimiter{
		func(c ratelimit.Cache) ratelimit.RateLimiter { return ratelimit.NewSlidingWindow(c, nil) },
		func(c ratelimit.Cache) ratelimit.RateLimiter { return ratelimit.NewFixedWindow(c, nil) },
		func(c ratelimit.Cache) ratelimit.RateLimiter { return ratelimit.NewTokenBucket(c, nil) },
	} {
		cache := &blockingCache{Cache: cakecache.NewArrayEngine(0), entered: make(chan struct{}), release: make(chan struct{})}
		l := mk(cache)
		done := make(chan error, 1)
		go func() {
			_, err := l.Attempt(context.Background(), "a", 5, time.Minute, 1)
			done <- err
		}()
		<-cache.entered
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if _, err := l.Attempt(ctx, "a", 5, time.Minute, 1); !errors.Is(err, context.Canceled) {
			t.Fatalf("%T: Attempt with a cancelled context: %v, want context.Canceled", l, err)
		}
		if err := l.Reset(ctx, "a", time.Minute); !errors.Is(err, context.Canceled) {
			t.Fatalf("%T: Reset with a cancelled context: %v, want context.Canceled", l, err)
		}
		close(cache.release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
}

// TestFixedWindowResetAnyWindow: CakePHP's FixedWindowRateLimiter::reset
// deletes the hour-long window only, so under a one-minute limit it
// forgave nobody; given the window, Reset forgets the current count.
func TestFixedWindowResetAnyWindow(t *testing.T) {
	cache, clock := fixture(time.Unix(boundary+5, 0))
	l := ratelimit.NewFixedWindow(cache, clock.now)
	check(t, attempt(t, l, "minute", 1, time.Minute, 1), true, 0)
	check(t, attempt(t, l, "minute", 1, time.Minute, 1), false, 0)
	if err := l.Reset(context.Background(), "minute", time.Minute); err != nil {
		t.Fatal(err)
	}
	check(t, attempt(t, l, "minute", 1, time.Minute, 1), true, 0)
	if err := l.Reset(context.Background(), "minute", time.Millisecond); !errors.Is(err, ratelimit.ErrWindow) {
		t.Fatalf("Reset with a window under a second: %v, want ErrWindow", err)
	}
}

// spyCache records the writes of a limiter.
type spyCache struct {
	*cakecache.ArrayEngine
	sets int
}

func (c *spyCache) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	c.sets++
	return c.ArrayEngine.Set(ctx, key, value, ttl)
}

// TestTokenBucketRefusedAttemptWritesTheBucket: as CakePHP's, the token
// bucket stores its refilled bucket on every attempt, refused or not,
// which RateLimiter's doc states; the refused attempt takes no token,
// so the client is allowed again as soon as one has refilled.
func TestTokenBucketRefusedAttemptWritesTheBucket(t *testing.T) {
	mem, clock := fixture(time.Unix(boundary, 0))
	cache := &spyCache{ArrayEngine: mem}
	l := ratelimit.NewTokenBucket(cache, clock.now)
	check(t, attempt(t, l, "b", 1, 10*time.Second, 1), true, 0)
	check(t, attempt(t, l, "b", 1, 10*time.Second, 1), false, 0)
	if cache.sets != 2 {
		t.Fatalf("%d writes, want 2 (the refused attempt writes too)", cache.sets)
	}
	clock.set(time.Unix(boundary+10, 0))
	check(t, attempt(t, l, "b", 1, 10*time.Second, 1), true, 0)
}

// TestLimitZeroRefusesEverything: a limit of 0 (or less) lets no attempt
// through, as `$count + $cost <= $limit` in CakePHP.
func TestLimitZeroRefusesEverything(t *testing.T) {
	cache, clock := fixture(time.Unix(boundary, 0))
	for _, l := range []ratelimit.RateLimiter{
		ratelimit.NewSlidingWindow(cache, clock.now),
		ratelimit.NewFixedWindow(cache, clock.now),
		ratelimit.NewTokenBucket(cache, clock.now),
	} {
		check(t, attempt(t, l, fmt.Sprintf("%T", l), 0, time.Minute, 1), false, 0)
	}
}
