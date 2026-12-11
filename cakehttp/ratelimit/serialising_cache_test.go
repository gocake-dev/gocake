package ratelimit_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakehttp/ratelimit"
)

// jsonCache stores values as JSON, as a cache shared between servers
// does, so Get hands back map[string]any with float64 numbers instead of
// the map the limiter wrote.
type jsonCache struct {
	mu      sync.Mutex
	entries map[string][]byte
}

func (c *jsonCache) Get(_ context.Context, key string) (any, bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, ok := c.entries[key]
	if !ok {
		return nil, false, nil
	}
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		return nil, false, err
	}
	return v, true, nil
}

func (c *jsonCache) Set(_ context.Context, key string, value any, _ time.Duration) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries[key] = raw
	return nil
}

func (c *jsonCache) Delete(_ context.Context, key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, key)
	return nil
}

// Every limiter limits on a cache that serialises its values: a
// networked cache is the only way to share limits between servers, and
// the token bucket used to read only map[string]float64, so on such a
// cache its bucket was full on every request and nothing was ever
// refused (REV-45).
func TestLimitersOnSerialisingCache(t *testing.T) {
	start := time.Unix(boundary, 0)
	for _, tc := range []struct {
		name string
		make func(ratelimit.Cache, ratelimit.Clock) ratelimit.RateLimiter
	}{
		{"sliding window", func(c ratelimit.Cache, k ratelimit.Clock) ratelimit.RateLimiter {
			return ratelimit.NewSlidingWindow(c, k)
		}},
		{"fixed window", func(c ratelimit.Cache, k ratelimit.Clock) ratelimit.RateLimiter {
			return ratelimit.NewFixedWindow(c, k)
		}},
		{"token bucket", func(c ratelimit.Cache, k ratelimit.Clock) ratelimit.RateLimiter {
			return ratelimit.NewTokenBucket(c, k)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			clock := newClock(start)
			l := tc.make(&jsonCache{entries: map[string][]byte{}}, clock.now)
			check(t, attempt(t, l, "client", 2, time.Minute, 1), true, 1)
			check(t, attempt(t, l, "client", 2, time.Minute, 1), true, 0)
			check(t, attempt(t, l, "client", 2, time.Minute, 1), false, 0)
		})
	}
}
