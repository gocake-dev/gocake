---
title: "Caching"
linkTitle: "Caching"
group: "Digging Deeper"
weight: 15
description: "Configuring named cache pools with Array, File, Redis, Memcached, and Null engines, plus Remember, Read, Write, Increment, and groups."
---

The package `github.com/gocake-dev/gocake/cache` ports CakePHP 5's
`Cake\Cache` (`Cache` facade, `Engine` interface, `ArrayEngine`, `FileEngine`,
`RedisEngine`, `MemcachedEngine`, and `NullEngine`).

| CakePHP | gocake |
|---|---|
| `Cache::setConfig('pool', [...])` | `cache.SetConfig("pool", engine)` |
| `Cache::read($key, 'pool')` | `cache.Read(ctx, key, "pool")` |
| `Cache::write($key, $val, 'pool')` | `cache.Write(ctx, key, val, "pool")` |
| `Cache::remember($key, $fn, 'pool')` | `cache.Remember(ctx, key, fn, "pool")` |
| `Cache::clearGroup($group, 'pool')` | `cache.ClearGroup(ctx, group, "pool")` |

## Registering a pool and using Remember

Register an engine under a pool name at startup, then read, write, or memoize
values with `cache.Remember`:

```go
// RegisterMemoryPool registers an in-memory ArrayEngine pool.
func RegisterMemoryPool(name string) error {
	eng := cache.NewArrayEngine(1000)
	return cache.SetConfig(name, eng)
}

// FetchOrCompute reads key from pool, computing and caching the value on a miss.
func FetchOrCompute(ctx context.Context, pool, key string, compute func(context.Context) (any, error)) (any, error) {
	return cache.Remember(ctx, key, compute, pool)
}
```
