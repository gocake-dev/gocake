package ratelimit_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	cakecache "github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/cakehttp/ratelimit"
)

// slowClientCache holds every Get of a key containing "slow" until
// release is closed; other keys pass straight through.
type slowClientCache struct {
	ratelimit.Cache
	entered chan struct{}
	release chan struct{}
}

func (c *slowClientCache) Get(ctx context.Context, key string) (any, bool, error) {
	if strings.Contains(key, "slow") {
		c.entered <- struct{}{}
		<-c.release
	}
	return c.Cache.Get(ctx, key)
}

// A slow cache call for one client must not stall the attempts of
// others: the limiters lock per identifier, not per limiter, so a
// networked cache does not cap the whole process at one call at a time
// (REV-51).
func TestSlowClientDoesNotStallOthers(t *testing.T) {
	for _, mk := range []func(ratelimit.Cache) ratelimit.RateLimiter{
		func(c ratelimit.Cache) ratelimit.RateLimiter { return ratelimit.NewSlidingWindow(c, nil) },
		func(c ratelimit.Cache) ratelimit.RateLimiter { return ratelimit.NewFixedWindow(c, nil) },
		func(c ratelimit.Cache) ratelimit.RateLimiter { return ratelimit.NewTokenBucket(c, nil) },
	} {
		cache := &slowClientCache{Cache: cakecache.NewArrayEngine(0), entered: make(chan struct{}), release: make(chan struct{})}
		l := mk(cache)
		done := make(chan error, 1)
		go func() {
			_, err := l.Attempt(context.Background(), "slow", 5, time.Minute, 1)
			done <- err
		}()
		<-cache.entered
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		r, err := l.Attempt(ctx, "fast", 5, time.Minute, 1)
		if err != nil {
			t.Fatalf("%T: another client's attempt waited for the slow one: %v", l, err)
		}
		if !r.Allowed || r.Remaining != 4 {
			t.Fatalf("%T: got %+v", l, r)
		}
		if err := l.Reset(ctx, "fast", time.Minute); err != nil {
			t.Fatalf("%T: another client's reset waited for the slow one: %v", l, err)
		}
		cancel()
		close(cache.release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		if n := ratelimit.LockedIdentifiers(l); n != 0 {
			t.Fatalf("%T: %d identifiers still hold a lock, want 0", l, n)
		}
	}
}

// A waiter that gives up and every finished attempt drop their lock, so
// the per-identifier locks do not grow with the number of clients.
func TestKeyedLocksAreDropped(t *testing.T) {
	cache := &slowClientCache{Cache: cakecache.NewArrayEngine(0), entered: make(chan struct{}), release: make(chan struct{})}
	l := ratelimit.NewFixedWindow(cache, nil)
	for i := range 100 {
		attemptCtx(t, l, fmt.Sprint("client", i))
	}
	done := make(chan error, 1)
	go func() {
		_, err := l.Attempt(context.Background(), "slow", 5, time.Minute, 1)
		done <- err
	}()
	<-cache.entered
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := l.Attempt(ctx, "slow", 5, time.Minute, 1); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
	if n := ratelimit.LockedIdentifiers(l); n != 1 {
		t.Fatalf("%d identifiers hold a lock while one attempt is in flight, want 1", n)
	}
	close(cache.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if n := ratelimit.LockedIdentifiers(l); n != 0 {
		t.Fatalf("%d identifiers still hold a lock, want 0", n)
	}
}

func attemptCtx(t *testing.T, l ratelimit.RateLimiter, id string) {
	t.Helper()
	if _, err := l.Attempt(context.Background(), id, 5, time.Minute, 1); err != nil {
		t.Fatal(err)
	}
}
