package cache

import (
	"container/list"
	"context"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"
)

// DefaultArrayEntries is the size of an ArrayEngine made with
// NewArrayEngine(0).
const DefaultArrayEntries = 100_000

// ArrayOptions configures an ArrayEngine created with NewArrayEngineWithOptions.
type ArrayOptions struct {
	MaxEntries int
	Duration   time.Duration
	Prefix     string
	Groups     []string
}

// ArrayEngine is an Engine in the process's memory, for a single server,
// tests and commands: CakePHP's ArrayEngine. Unlike CakePHP's, it holds
// at most a fixed number of entries, so that a client sending ever new
// keys (a rate limiter's identifiers) cannot grow it without end. It is
// safe for concurrent use.
//
// Entries sit in one of two lists in the order they were last used:
// "fresh" entries were written once and never used again, "returned"
// ones were read or written again after that. When the cache is full,
// expired entries at the front of either list go first; otherwise the
// oldest fresh entry makes room, and only when there is none the least
// recently used returned one. A flood of new identifiers, each used
// once, therefore evicts only its own entries, and a client that keeps
// coming back (a refused client reads its counter on every attempt)
// keeps its counter. Every operation takes constant time.
type ArrayEngine struct {
	mu            sync.Mutex
	max           int
	duration      time.Duration
	prefix        string
	groups        []string
	groupVersions map[string]int64
	entries       map[string]*list.Element
	fresh         list.List // of *arrayEntry, least recently used first
	returned      list.List
	// now reads the time; nil is time.Now.
	now func() time.Time
	// examined counts the entries makeRoom looked at, for the test that
	// shows its work does not grow with the number of entries.
	examined int
}

var (
	_ Engine         = (*ArrayEngine)(nil)
	_ FullEngine     = (*ArrayEngine)(nil)
	_ Initializer    = (*ArrayEngine)(nil)
	_ fallbackCloner = (*ArrayEngine)(nil)
)

type arrayEntry struct {
	key     string
	value   any
	expires time.Time // zero: never
	// returned tells which list holds the entry.
	returned bool
}

// NewArrayEngine returns an empty ArrayEngine holding at most
// maxEntries entries (DefaultArrayEntries when not positive), with no
// default expiry and no key prefix.
func NewArrayEngine(maxEntries int) *ArrayEngine {
	if maxEntries <= 0 {
		maxEntries = DefaultArrayEntries
	}
	return &ArrayEngine{
		max:           maxEntries,
		entries:       make(map[string]*list.Element),
		groupVersions: make(map[string]int64),
	}
}

// NewArrayEngineWithOptions returns an ArrayEngine configured with opts.
func NewArrayEngineWithOptions(opts ArrayOptions) *ArrayEngine {
	e := NewArrayEngine(opts.MaxEntries)
	e.duration = opts.Duration
	e.prefix = opts.Prefix
	if len(opts.Groups) > 0 {
		e.groups = parseGroups(opts.Groups)
	}
	return e
}

func newArrayEngineFromConfig(cfg map[string]any) (Engine, error) {
	e := NewArrayEngine(0)
	if err := e.Init(cfg); err != nil {
		return nil, err
	}
	return e, nil
}

// Init applies CakePHP-style map configuration to the ArrayEngine.
func (c *ArrayEngine) Init(cfg map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.prefix = DefaultPrefix
	if p, ok := cfg["prefix"]; ok {
		if p == nil {
			c.prefix = ""
		} else if s, ok := p.(string); ok {
			c.prefix = s
		}
	}

	dur := DefaultDuration
	if d, ok := cfg["duration"]; ok {
		parsed, err := ParseDuration(d, DefaultDuration)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInitFailed, err)
		}
		dur = parsed
	}
	c.duration = dur

	if g, ok := cfg["groups"]; ok {
		c.groups = parseGroups(g)
	}

	for _, limitKey := range []string{"maxEntries", "storeLimit", "limit"} {
		if v, ok := cfg[limitKey]; ok {
			n, err := parseInt(v, c.max)
			if err != nil {
				return fmt.Errorf("%w: %w", ErrInitFailed, err)
			}
			if n > 0 {
				c.max = n
			}
		}
	}
	if c.entries == nil {
		c.entries = make(map[string]*list.Element)
	}
	if c.groupVersions == nil {
		c.groupVersions = make(map[string]int64)
	}
	return nil
}

func (c *ArrayEngine) cloneForFallback(prefix string, hasPrefix bool, groups []string) (Engine, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	opts := ArrayOptions{
		MaxEntries: c.max,
		Duration:   c.duration,
		Prefix:     c.prefix,
		Groups:     groups,
	}
	if hasPrefix {
		opts.Prefix = prefix
	}
	return NewArrayEngineWithOptions(opts), nil
}

// Config returns a snapshot of the engine's configuration.
func (c *ArrayEngine) Config() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return map[string]any{
		"duration":   durationSeconds(c.duration),
		"groups":     slices.Clone(c.groups),
		"prefix":     c.prefix,
		"maxEntries": c.max,
	}
}

// Groups returns the engine's sorted group names.
func (c *ArrayEngine) Groups() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.groups)
}

// clock returns the time entries expire against.
func (c *ArrayEngine) clock() time.Time {
	if c.now == nil {
		return time.Now()
	}
	return c.now()
}

// SetClock makes the cache read the time from now, for entry expiry;
// nil is time.Now.
func (c *ArrayEngine) SetClock(now func() time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = now
}

// storageKey builds the internal key including prefix and group version hash.
// Caller must hold c.mu.
func (c *ArrayEngine) storageKey(key string) string {
	var grpHash string
	if len(c.groups) > 0 {
		tokens := make([]string, len(c.groups))
		for i, g := range c.groups {
			v, ok := c.groupVersions[g]
			if !ok {
				v = 1
				c.groupVersions[g] = v
			}
			tokens[i] = g + strconv.FormatInt(v, 10)
		}
		grpHash = hashGroupTokens(tokens)
	}
	return c.prefix + grpHash + sanitizeKeyWhitespace(key)
}

// Get returns the unexpired value of key.
func (c *ArrayEngine) Get(ctx context.Context, key string) (any, bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
	}
	if err := ValidateKey(key); err != nil {
		return nil, false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sk := c.storageKey(key)
	el, ok := c.entries[sk]
	if !ok {
		return nil, false, nil
	}
	e := el.Value.(*arrayEntry)
	if e.expired(c.clock()) {
		c.remove(el)
		return nil, false, nil
	}
	c.touch(el)
	return e.value, true, nil
}

// GetDefault returns the cached value for key, or defaultVal on miss.
func (c *ArrayEngine) GetDefault(ctx context.Context, key string, defaultVal any) (any, error) {
	v, ok, err := c.Get(ctx, key)
	if err != nil {
		return nil, err
	}
	if !ok {
		return defaultVal, nil
	}
	return v, nil
}

// Has reports whether key is present and unexpired.
func (c *ArrayEngine) Has(ctx context.Context, key string) (bool, error) {
	_, ok, err := c.Get(ctx, key)
	return ok, err
}

// Set stores value under key for ttl; a ttl that is not positive uses the
// engine's configured duration (no expiry for NewArrayEngine).
func (c *ArrayEngine) Set(ctx context.Context, key string, value any, ttl time.Duration) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	if err := ValidateKey(key); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setLocked(c.storageKey(key), value, resolveDuration(ttl, c.duration))
	return nil
}

func (c *ArrayEngine) setLocked(sk string, value any, d time.Duration) {
	now := c.clock()
	var expires time.Time
	if d > 0 {
		expires = now.Add(d)
	}
	if el, ok := c.entries[sk]; ok {
		e := el.Value.(*arrayEntry)
		e.value, e.expires = value, expires
		c.touch(el)
		return
	}
	if len(c.entries) >= c.max {
		c.makeRoom(now)
	}
	c.entries[sk] = c.fresh.PushBack(&arrayEntry{key: sk, value: value, expires: expires})
}

// Add writes value under key only if key does not already exist (or is expired).
func (c *ArrayEngine) Add(ctx context.Context, key string, value any) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	if err := ValidateKey(key); err != nil {
		return false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sk := c.storageKey(key)
	if el, ok := c.entries[sk]; ok {
		e := el.Value.(*arrayEntry)
		if !e.expired(c.clock()) {
			return false, nil
		}
		c.remove(el)
	}
	c.setLocked(sk, value, c.duration)
	return true, nil
}

// Increment atomically adds offset to an integer entry, initializing missing
// or expired entries to 0 before adding offset.
func (c *ArrayEngine) Increment(ctx context.Context, key string, offset int64) (int64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if err := ValidateKey(key); err != nil {
		return 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.addDeltaLocked(c.storageKey(key), offset)
}

// Decrement atomically subtracts offset from an integer entry, initializing
// missing or expired entries to 0 before subtracting offset.
func (c *ArrayEngine) Decrement(ctx context.Context, key string, offset int64) (int64, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	if err := ValidateKey(key); err != nil {
		return 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.addDeltaLocked(c.storageKey(key), -offset)
}

func (c *ArrayEngine) addDeltaLocked(sk string, delta int64) (int64, error) {
	now := c.clock()
	var current int64
	if el, ok := c.entries[sk]; ok {
		e := el.Value.(*arrayEntry)
		if e.expired(now) {
			c.remove(el)
			c.setLocked(sk, delta, c.duration)
			return delta, nil
		}
		n, isInt := asInt64(e.value)
		if !isInt {
			return 0, fmt.Errorf("%w: cached value for %q is not an integer (%T)", ErrInvalidArgument, sk, e.value)
		}
		current = n + delta
		e.value = current
		c.touch(el)
		return current, nil
	}
	c.setLocked(sk, delta, c.duration)
	return delta, nil
}

// GetMultiple retrieves multiple keys; missing keys map to defaultVal.
func (c *ArrayEngine) GetMultiple(ctx context.Context, keys []string, defaultVal any) (map[string]any, error) {
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return nil, err
		}
	}
	out := make(map[string]any, len(keys))
	for _, k := range keys {
		v, ok, err := c.Get(ctx, k)
		if err != nil {
			return nil, err
		}
		if ok {
			out[k] = v
		} else {
			out[k] = defaultVal
		}
	}
	return out, nil
}

// SetMultiple stores multiple key-value pairs with ttl.
func (c *ArrayEngine) SetMultiple(ctx context.Context, values map[string]any, ttl time.Duration) error {
	for k := range values {
		if err := ValidateKey(k); err != nil {
			return err
		}
	}
	for k, v := range values {
		if err := c.Set(ctx, k, v, ttl); err != nil {
			return err
		}
	}
	return nil
}

// Delete removes key.
func (c *ArrayEngine) Delete(ctx context.Context, key string) error {
	_, err := c.DeleteKey(ctx, key)
	return err
}

// DeleteKey removes key and returns true (matching CakePHP ArrayEngine::delete).
func (c *ArrayEngine) DeleteKey(ctx context.Context, key string) (bool, error) {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return false, err
		}
	}
	if err := ValidateKey(key); err != nil {
		return false, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	sk := c.storageKey(key)
	if el, ok := c.entries[sk]; ok {
		c.remove(el)
	}
	return true, nil
}

// DeleteMultiple removes all given keys.
func (c *ArrayEngine) DeleteMultiple(ctx context.Context, keys []string) (bool, error) {
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return false, err
		}
	}
	all := true
	for _, k := range keys {
		ok, err := c.DeleteKey(ctx, k)
		if err != nil {
			return false, err
		}
		if !ok {
			all = false
		}
	}
	return all, nil
}

// Clear drops all stored entries and resets group generation counters.
func (c *ArrayEngine) Clear(ctx context.Context) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.entries = make(map[string]*list.Element)
	c.fresh.Init()
	c.returned.Init()
	clear(c.groupVersions)
	return nil
}

// ClearGroup increments the generation counter for group, invalidating all
// entries stored under that group.
func (c *ArrayEngine) ClearGroup(ctx context.Context, group string) error {
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if v, ok := c.groupVersions[group]; ok {
		c.groupVersions[group] = v + 1
	}
	return nil
}

// touch moves the entry of el to the back of the returned list.
func (c *ArrayEngine) touch(el *list.Element) {
	e := el.Value.(*arrayEntry)
	if e.returned {
		c.returned.MoveToBack(el)
		return
	}
	c.fresh.Remove(el)
	e.returned = true
	c.entries[e.key] = c.returned.PushBack(e)
}

// remove drops the entry of el.
func (c *ArrayEngine) remove(el *list.Element) {
	e := el.Value.(*arrayEntry)
	if e.returned {
		c.returned.Remove(el)
	} else {
		c.fresh.Remove(el)
	}
	delete(c.entries, e.key)
}

// makeRoom frees at least one entry: the expired entries at the front
// of both lists (each entry is dropped once, so this is constant time
// over all calls), else the oldest fresh entry, else the least recently
// used returned one.
func (c *ArrayEngine) makeRoom(now time.Time) {
	freed := false
	for _, l := range []*list.List{&c.fresh, &c.returned} {
		for el := l.Front(); el != nil; el = l.Front() {
			c.examined++
			if !el.Value.(*arrayEntry).expired(now) {
				break
			}
			c.remove(el)
			freed = true
		}
	}
	if freed {
		return
	}
	if el := c.fresh.Front(); el != nil {
		c.remove(el)
	} else if el := c.returned.Front(); el != nil {
		c.remove(el)
	}
}

func (e *arrayEntry) expired(now time.Time) bool {
	return !e.expires.IsZero() && !now.Before(e.expires)
}

// Len returns the number of entries held, expired ones included until
// they are read or evicted.
func (c *ArrayEngine) Len() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}
