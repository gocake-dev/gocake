package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sync"
)

type handlerFunc func(ctx context.Context, raw []byte) error

// Registry maps job kind names to typed handler functions.
// It is safe for concurrent read and write access.
type Registry struct {
	mu       sync.RWMutex
	handlers map[string]handlerFunc
}

// NewRegistry returns an empty job handler Registry.
func NewRegistry() *Registry {
	return &Registry{
		handlers: make(map[string]handlerFunc),
	}
}

// Register binds kind to a typed handler function on r. It panics if r is nil,
// kind is empty, fn is nil, or kind is already registered (boot-time validation).
func Register[P any](r *Registry, kind string, fn func(ctx context.Context, payload P) error) {
	if r == nil {
		panic("jobs: Register called with nil registry")
	}
	if kind == "" {
		panic("jobs: Register requires a non-empty kind")
	}
	if fn == nil {
		panic("jobs: Register requires a non-nil handler")
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.handlers[kind]; exists {
		panic(fmt.Sprintf("jobs: handler for kind %q is already registered", kind))
	}

	r.handlers[kind] = func(ctx context.Context, raw []byte) error {
		var payload P
		if len(bytes.TrimSpace(raw)) > 0 {
			if err := json.Unmarshal(raw, &payload); err != nil {
				return Discard(fmt.Errorf("jobs: decode payload for kind %q: %w", kind, err))
			}
		}
		return fn(ctx, payload)
	}
}

// Has reports whether a handler is registered for kind.
func (r *Registry) Has(kind string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.handlers[kind]
	return ok
}

// Kinds returns all registered job kind names in sorted order.
func (r *Registry) Kinds() []string {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if len(r.handlers) == 0 {
		return nil
	}
	kinds := make([]string, 0, len(r.handlers))
	for k := range r.handlers {
		kinds = append(kinds, k)
	}
	slices.Sort(kinds)
	return kinds
}

func (r *Registry) lookup(kind string) (handlerFunc, bool) {
	if r == nil {
		return nil, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	fn, ok := r.handlers[kind]
	return fn, ok
}
