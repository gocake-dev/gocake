package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// ErrConfigKeyNotFound is returned by ReadOrFail and ConsumeOrFail for a
// key that holds no value.
var ErrConfigKeyNotFound = errors.New("configuration key not found")

// ErrMissingEngine is returned by Load and Dump for an engine name that is
// not configured.
var ErrMissingEngine = errors.New("config engine not found")

// ConfigEngine reads and writes configuration in some storage, as
// CakePHP's ConfigEngineInterface does. Key names what to read: a file
// name without its extension for the file engines.
type ConfigEngine interface {
	// Read returns the values stored under key.
	Read(ctx context.Context, key string) (map[string]any, error)
	// Dump stores data under key, so that Read returns it.
	Dump(ctx context.Context, key string, data map[string]any) error
}

// DefaultEngine is the engine name Load and Dump use when the caller has
// none in mind. When no engine has that name, the first use configures a
// JSONConfig reading the "config" directory of the working directory.
const DefaultEngine = "default"

// Configure holds an application's configuration: nested values read and
// written by dotted paths ("App.encoding"), and the engines that load them
// from files and dump them back. It ports CakePHP's static Configure class
// as a value; AppConfig returns the one the whole application shares.
//
// A Configure is safe for concurrent use. Values handed out by Read and
// All are shared with it: treat them as read-only.
type Configure struct {
	mu      sync.RWMutex
	values  any
	engines map[string]ConfigEngine
	order   []string
}

// NewConfigure returns a Configure holding only "debug" = false, as
// CakePHP's Configure starts.
func NewConfigure() *Configure {
	return &Configure{
		values:  map[string]any{"debug": false},
		engines: map[string]ConfigEngine{},
	}
}

var appConfig = NewConfigure()

// AppConfig returns the Configure the whole application shares: CakePHP's
// static Configure.
func AppConfig() *Configure { return appConfig }

// Write stores value at the dotted path key, creating the nested maps on
// the way and replacing a scalar in the way. A nil value makes Check false
// for the key. The error comes from a value already stored that cannot be
// written into (a read-only cakehash.Container).
func (c *Configure) Write(key string, value any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.write(key, value)
}

// WriteAll writes each key of values as Write does, in key order, so that
// "Error" is written before "Error.level".
func (c *Configure) WriteAll(values map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.writeAll(values)
}

// writeAllIfAbsent acquires c.mu once and writes values only if guardKey is
// not already set (Check semantics), so a concurrent Write to guardKey is not
// overwritten.
func (c *Configure) writeAllIfAbsent(guardKey string, values map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if guardKey != "" && guardKey != "0" && cakehash.Get(c.values, guardKey, nil) != nil {
		return nil
	}
	return c.writeAll(values)
}

func (c *Configure) write(key string, value any) error {
	out, err := cakehash.Insert(c.values, key, value)
	if err != nil {
		return fmt.Errorf("configure: write %q: %w", key, err)
	}
	c.values = out
	return nil
}

func (c *Configure) writeAll(values map[string]any) error {
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := c.write(k, values[k]); err != nil {
			return err
		}
	}
	return nil
}

// Read returns the value at the dotted path key, or nil when there is
// none.
func (c *Configure) Read(key string) any {
	return c.ReadOr(key, nil)
}

// ReadOr returns the value at the dotted path key, or def when there is
// none.
func (c *Configure) ReadOr(key string, def any) any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return cakehash.Get(c.values, key, def)
}

// All returns every value, keyed by the top-level names (CakePHP's read()
// without a key).
func (c *Configure) All() map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := map[string]any{}
	for k, v := range cakehash.Each(c.values) {
		out[k] = v
	}
	return out
}

// Check reports whether key holds a value other than nil. The empty key
// and "0" (PHP's falsy strings) are never set.
func (c *Configure) Check(key string) bool {
	if key == "" || key == "0" {
		return false
	}
	return c.Read(key) != nil
}

// ReadOrFail returns the value at key, or an error wrapping
// ErrConfigKeyNotFound when Check is false for it.
func (c *Configure) ReadOrFail(key string) (any, error) {
	if !c.Check(key) {
		return nil, notFound(key)
	}
	return c.Read(key), nil
}

func notFound(key string) error {
	return fmt.Errorf("%w: expected configuration key `%s` not found", ErrConfigKeyNotFound, key)
}

// Delete removes the value at the dotted path key; a missing key is not
// an error.
func (c *Configure) Delete(key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.delete(key)
}

func (c *Configure) delete(key string) error {
	out, err := cakehash.Remove(c.values, key)
	if err != nil {
		return fmt.Errorf("configure: delete %q: %w", key, err)
	}
	c.values = out
	return nil
}

// Consume returns the value at key and deletes it: a value read once at
// bootstrap and not kept. A key without a dot that holds nil is left as it
// is; nil is returned for it as for a missing key.
func (c *Configure) Consume(key string) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	v := cakehash.Get(c.values, key, nil)
	if v == nil && !strings.Contains(key, ".") {
		return nil, nil
	}
	return v, c.delete(key)
}

// ConsumeOrFail is Consume with an error wrapping ErrConfigKeyNotFound
// when Check is false for key.
func (c *Configure) ConsumeOrFail(key string) (any, error) {
	if !c.Check(key) {
		return nil, notFound(key)
	}
	return c.Consume(key)
}

// Clear removes every value, "debug" included.
func (c *Configure) Clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.values = map[string]any{}
}

// SetEngine configures engine under name (CakePHP's Configure::config),
// replacing an engine of that name.
func (c *Configure) SetEngine(name string, engine ConfigEngine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.setEngine(name, engine)
}

func (c *Configure) setEngine(name string, engine ConfigEngine) {
	if _, ok := c.engines[name]; !ok {
		c.order = append(c.order, name)
	}
	c.engines[name] = engine
}

// IsConfigured reports whether an engine is configured under name.
func (c *Configure) IsConfigured(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.engines[name]
	return ok
}

// Configured returns the names of the configured engines, in the order
// they were first configured.
func (c *Configure) Configured() []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return slices.Clone(c.order)
}

// Drop removes the engine configured under name and reports whether there
// was one.
func (c *Configure) Drop(name string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.engines[name]; !ok {
		return false
	}
	delete(c.engines, name)
	c.order = slices.DeleteFunc(c.order, func(n string) bool { return n == name })
	return true
}

// engine returns the engine called name. DefaultEngine is configured on
// first use as a JSONConfig of the "config" directory.
func (c *Configure) engine(name string) (ConfigEngine, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e, ok := c.engines[name]; ok {
		return e, true
	}
	if name != DefaultEngine {
		return nil, false
	}
	e := NewJSONConfig("config")
	c.setEngine(name, e)
	return e, true
}

// Load reads key with the engine configured as engineName and writes what
// it read. With merge, nested maps are merged into the values already
// held (cakehash.Merge); without it each top-level key read replaces the
// value held under it. Keys that are not read are kept either way.
func (c *Configure) Load(ctx context.Context, key, engineName string, merge bool) error {
	e, ok := c.engine(engineName)
	if !ok {
		return fmt.Errorf("%w: config %s engine not found when attempting to load %s", ErrMissingEngine, engineName, key)
	}
	values, err := e.Read(ctx, key)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if merge {
		merged := map[string]any{}
		for k, v := range cakehash.Each(cakehash.Merge(c.values, values)) {
			merged[k] = v
		}
		values = merged
	}
	return c.writeAll(values)
}

// Dump stores the values held with the engine configured as engineName
// under key: all of them, or only the top-level keys named.
func (c *Configure) Dump(ctx context.Context, key, engineName string, keys ...string) error {
	e, ok := c.engine(engineName)
	if !ok {
		return fmt.Errorf("%w: there is no `%s` config engine", ErrMissingEngine, engineName)
	}
	values := c.All()
	if len(keys) > 0 {
		for k := range values {
			if !slices.Contains(keys, k) {
				delete(values, k)
			}
		}
	}
	return e.Dump(ctx, key, values)
}

// ConfigCache is the cache Store and Restore keep values in: a cache
// configuration of CakePHP's Cache. Every cache.Engine (cache.Pool of a
// configured name) is one; a zero ttl is the cache's own.
type ConfigCache interface {
	Get(ctx context.Context, key string) (value any, ok bool, err error)
	Set(ctx context.Context, key string, value any, ttl time.Duration) error
}

// Store writes data to cache under name, or all the values held when data
// is nil, so that Restore can bring them back in a later process without
// reading the configuration files again.
func (c *Configure) Store(ctx context.Context, name string, cache ConfigCache, data map[string]any) error {
	if data == nil {
		data = c.All()
	}
	if err := cache.Set(ctx, name, data, 0); err != nil {
		return fmt.Errorf("configure: store %q: %w", name, err)
	}
	return nil
}

// Restore writes the values Store kept in cache under name, and reports
// whether there were any.
func (c *Configure) Restore(ctx context.Context, name string, cache ConfigCache) (bool, error) {
	v, ok, err := cache.Get(ctx, name)
	if err != nil {
		return false, fmt.Errorf("configure: restore %q: %w", name, err)
	}
	values, isMap := v.(map[string]any)
	if !ok || !isMap || len(values) == 0 {
		return false, nil
	}
	return true, c.WriteAll(values)
}

// Version returns "Cake.version" when it is set, and otherwise the version
// of gocake the program was built with (the package's Version).
func (c *Configure) Version() string {
	if v := c.Read("Cake.version"); v != nil {
		return cakehash.String(v)
	}
	return Version()
}
