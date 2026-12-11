package cakehttp

import (
	"context"
	"errors"
	"time"

	"github.com/gocake-dev/gocake/cache"
)

// ErrMissingCacheConfig is returned when CacheSessionHandler is created without
// a cache configuration name.
var ErrMissingCacheConfig = errors.New("The cache configuration name to use is required")

// ErrEmptySessionID is returned when attempting to write a session with an empty ID.
var ErrEmptySessionID = errors.New("session ID cannot be empty")

// CacheSessionConfig configures CacheSessionHandler.
type CacheSessionConfig struct {
	// Config is the required Cache configuration name (CakePHP's 'config').
	Config string
}

// CacheSessionHandler stores session data in CakePHP's Cache engine,
// porting Http\Session\CacheSession.
type CacheSessionHandler struct {
	config string
}

var _ SessionHandler = (*CacheSessionHandler)(nil)

// NewCacheSessionHandler creates a CacheSessionHandler for cfg.Config.
func NewCacheSessionHandler(cfg CacheSessionConfig) (*CacheSessionHandler, error) {
	if cfg.Config == "" {
		return nil, ErrMissingCacheConfig
	}
	return &CacheSessionHandler{config: cfg.Config}, nil
}

// Open implements AbstractSession::open and always returns true.
func (h *CacheSessionHandler) Open(_, _ string) bool { return true }

// Read loads session bytes for id from the configured cache engine.
func (h *CacheSessionHandler) Read(ctx context.Context, id string) ([]byte, bool, error) {
	v, ok, err := cache.Read(ctx, id, h.config)
	if err != nil || !ok || v == nil {
		return nil, false, err
	}
	switch raw := v.(type) {
	case string:
		return []byte(raw), true, nil
	case []byte:
		return raw, true, nil
	default:
		return nil, false, nil
	}
}

// Write persists session bytes under id in the configured cache engine.
// Respects the SessionHandler Loaded contract: a write-back to a missing ID is ignored.
func (h *CacheSessionHandler) Write(ctx context.Context, id string, data []byte, w SessionWrite) error {
	if id == "" {
		return ErrEmptySessionID
	}
	if w.Loaded {
		_, ok, err := cache.Read(ctx, id, h.config)
		if err != nil {
			return err
		}
		if !ok {
			return nil
		}
	}
	return cache.Write(ctx, id, string(data), h.config)
}

// Destroy deletes id from the configured cache engine.
func (h *CacheSessionHandler) Destroy(ctx context.Context, id string) error {
	_, _ = cache.Delete(ctx, id, h.config)
	return nil
}

// GC is a no-op for cache-backed sessions and always returns 0.
func (h *CacheSessionHandler) GC(_ context.Context, _ time.Duration) (int, error) {
	return 0, nil
}
