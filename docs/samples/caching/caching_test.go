package caching

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/cache"
)

func TestCachingSamples(t *testing.T) {
	pool := "caching_sample"
	if err := RegisterMemoryPool(pool); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cache.Drop(pool) })

	calls := 0
	fn := func(_ context.Context) (any, error) {
		calls++
		return "computed", nil
	}
	v1, err := FetchOrCompute(context.Background(), pool, "greeting", fn)
	if err != nil || v1 != "computed" {
		t.Fatalf("first call = %v, %v", v1, err)
	}
	v2, err := FetchOrCompute(context.Background(), pool, "greeting", fn)
	if err != nil || v2 != "computed" || calls != 1 {
		t.Fatalf("second call = %v, %v, calls=%d", v2, err, calls)
	}
}
