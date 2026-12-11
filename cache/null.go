package cache

import (
	"context"
	"slices"
	"time"
)

// NullEngine is a no-op cache engine where writes succeed without persisting
// anything and reads always miss. It ports CakePHP's Cache\Engine\NullEngine
// and is returned by Pool when caching is disabled or when an engine degrades.
type NullEngine struct {
	duration time.Duration
	prefix   string
	groups   []string
}

var (
	_ Engine         = (*NullEngine)(nil)
	_ FullEngine     = (*NullEngine)(nil)
	_ Initializer    = (*NullEngine)(nil)
	_ fallbackCloner = (*NullEngine)(nil)
)

// NewNullEngine returns a new no-op NullEngine with default settings.
func NewNullEngine() *NullEngine {
	return &NullEngine{
		duration: DefaultDuration,
		prefix:   DefaultPrefix,
	}
}

func newNullEngineFromConfig(cfg map[string]any) (Engine, error) {
	e := NewNullEngine()
	if err := e.Init(cfg); err != nil {
		return nil, err
	}
	return e, nil
}

// Init applies optional duration, prefix, and groups settings.
func (n *NullEngine) Init(cfg map[string]any) error {
	if p, ok := cfg["prefix"]; ok {
		if p == nil {
			n.prefix = ""
		} else if s, ok := p.(string); ok {
			n.prefix = s
		}
	}
	if d, ok := cfg["duration"]; ok {
		parsed, err := ParseDuration(d, DefaultDuration)
		if err != nil {
			return err
		}
		n.duration = parsed
	}
	if g, ok := cfg["groups"]; ok {
		n.groups = parseGroups(g)
	}
	return nil
}

func (n *NullEngine) cloneForFallback(prefix string, hasPrefix bool, groups []string) (Engine, error) {
	c := &NullEngine{
		duration: n.duration,
		prefix:   n.prefix,
		groups:   parseGroups(groups),
	}
	if hasPrefix {
		c.prefix = prefix
	}
	return c, nil
}

// Config returns the engine's configuration snapshot.
func (n *NullEngine) Config() map[string]any {
	return map[string]any{
		"duration": durationSeconds(n.duration),
		"groups":   slices.Clone(n.groups),
		"prefix":   n.prefix,
	}
}

// Groups returns the configured groups.
func (n *NullEngine) Groups() []string {
	return slices.Clone(n.groups)
}

// Get always reports a cache miss.
func (n *NullEngine) Get(_ context.Context, _ string) (any, bool, error) {
	return nil, false, nil
}

// GetDefault always returns defaultVal.
func (n *NullEngine) GetDefault(_ context.Context, _ string, defaultVal any) (any, error) {
	return defaultVal, nil
}

// Has always reports false.
func (n *NullEngine) Has(_ context.Context, _ string) (bool, error) {
	return false, nil
}

// Set is a no-op that succeeds.
func (n *NullEngine) Set(_ context.Context, _ string, _ any, _ time.Duration) error {
	return nil
}

// SetMultiple is a no-op that succeeds.
func (n *NullEngine) SetMultiple(_ context.Context, _ map[string]any, _ time.Duration) error {
	return nil
}

// GetMultiple returns a map associating every key in keys with defaultVal.
func (n *NullEngine) GetMultiple(_ context.Context, keys []string, defaultVal any) (map[string]any, error) {
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		out[k] = defaultVal
	}
	return out, nil
}

// Add is a no-op that reports true (matching CakePHP NullEngine::add).
func (n *NullEngine) Add(_ context.Context, _ string, _ any) (bool, error) {
	return true, nil
}

// Increment is a no-op that returns 1 (matching CakePHP NullEngine::increment).
func (n *NullEngine) Increment(_ context.Context, _ string, _ int64) (int64, error) {
	return 1, nil
}

// Decrement is a no-op that returns 0 (matching CakePHP NullEngine::decrement).
func (n *NullEngine) Decrement(_ context.Context, _ string, _ int64) (int64, error) {
	return 0, nil
}

// Delete is a no-op that succeeds.
func (n *NullEngine) Delete(_ context.Context, _ string) error {
	return nil
}

// DeleteKey is a no-op that reports true.
func (n *NullEngine) DeleteKey(_ context.Context, _ string) (bool, error) {
	return true, nil
}

// DeleteMultiple is a no-op that reports true.
func (n *NullEngine) DeleteMultiple(_ context.Context, _ []string) (bool, error) {
	return true, nil
}

// Clear is a no-op that succeeds.
func (n *NullEngine) Clear(_ context.Context) error {
	return nil
}

// ClearGroup is a no-op that succeeds.
func (n *NullEngine) ClearGroup(_ context.Context, _ string) error {
	return nil
}
