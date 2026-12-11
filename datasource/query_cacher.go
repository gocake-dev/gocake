package datasource

import (
	"context"
	"errors"
	"fmt"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/core"
)

// ErrCacheKey is returned when a QueryCacher has no key for a query:
// neither Key nor KeyFunc is set, or KeyFunc returned "".
var ErrCacheKey = errors.New("invalid query cache key")

// QueryCacher reads a query's results from a cache and stores them
// there, CakePHP's Datasource\QueryCacher. The key is Key, or KeyFunc's
// result for the query; the cache is Engine, or the cache configured as
// Config (cache.Pool), looked up on every call as CakePHP's does.
type QueryCacher struct {
	// Key is the cache key; KeyFunc, when set, is used instead.
	Key string
	// KeyFunc builds the key from the query. An empty key is an error
	// (CakePHP rejects a function returning something other than a
	// string, and its engines an empty key).
	KeyFunc func(query any) string
	// Engine is the cache; Config names a configured one instead when
	// Engine is nil.
	Engine cache.Engine
	// Config is the name of the cache configuration to use.
	Config string
}

// Fetch returns the results cached for query and whether there were
// any. As in CakePHP, a cached value PHP counts as empty (nil, false,
// "", "0", 0, an empty []any or map) is a miss.
func (q *QueryCacher) Fetch(ctx context.Context, query any) (any, bool, error) {
	key, err := q.key(query)
	if err != nil {
		return nil, false, err
	}
	storage, err := q.storage()
	if err != nil {
		return nil, false, err
	}
	v, ok, err := storage.Get(ctx, key)
	if err != nil {
		return nil, false, fmt.Errorf("datasource: query cache read %q: %w", key, err)
	}
	if !ok || core.Empty(v) {
		return nil, false, nil
	}
	return v, true, nil
}

// Store writes results to the cache under query's key, for the cache's
// own duration.
func (q *QueryCacher) Store(ctx context.Context, query, results any) error {
	key, err := q.key(query)
	if err != nil {
		return err
	}
	storage, err := q.storage()
	if err != nil {
		return err
	}
	if err := storage.Set(ctx, key, results, 0); err != nil {
		return fmt.Errorf("datasource: query cache write %q: %w", key, err)
	}
	return nil
}

// key resolves the cache key of query, _resolveKey.
func (q *QueryCacher) key(query any) (string, error) {
	if q.KeyFunc == nil {
		if q.Key == "" {
			return "", fmt.Errorf("datasource: %w: the query cacher has no key", ErrCacheKey)
		}
		return q.Key, nil
	}
	key := q.KeyFunc(query)
	if key == "" {
		return "", fmt.Errorf("datasource: %w: cache key functions must return a non-empty string", ErrCacheKey)
	}
	return key, nil
}

// storage resolves the cache engine, _resolveCacher.
func (q *QueryCacher) storage() (cache.Engine, error) {
	if q.Engine != nil {
		return q.Engine, nil
	}
	e, err := cache.Pool(q.Config)
	if err != nil {
		return nil, fmt.Errorf("datasource: query cache: %w", err)
	}
	return e, nil
}
