// Package caching holds tested samples for the cache package documentation.
package caching

import (
	"context"

	"github.com/gocake-dev/gocake/cache"
)

// RegisterMemoryPool registers an in-memory ArrayEngine pool.
func RegisterMemoryPool(name string) error {
	eng := cache.NewArrayEngine(1000)
	return cache.SetConfig(name, eng)
}

// FetchOrCompute reads key from pool, computing and caching the value on a miss.
func FetchOrCompute(ctx context.Context, pool, key string, compute func(context.Context) (any, error)) (any, error) {
	return cache.Remember(ctx, key, compute, pool)
}
