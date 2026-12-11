// Package cache ports CakePHP 5's Cake\Cache: named cache configurations,
// groups, fallback pools, DSN configuration parsing, the facade helpers, and
// the built-in Array, Null, File, Redis, and Memcached storage engines.
package cache

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gocake-dev/gocake/core"
)

// DefaultConfig is the default cache pool name used when facade helpers are
// called without an explicit configuration name.
const DefaultConfig = "default"

// Config is a typed configuration for SetConfig alongside CakePHP-style
// map[string]any, DSN strings, and Engine instances.
type Config struct {
	ClassName  string
	Engine     Engine
	Factory    EngineFactory
	URL        string
	Duration   time.Duration
	Prefix     string
	Groups     []string
	Fallback   string
	NoFallback bool
	Options    map[string]any
}

var dsnClassMap = map[string]string{
	"array":     "Array",
	"file":      "File",
	"memcached": "Memcached",
	"null":      "Null",
	"redis":     "Redis",
}

var (
	// configs holds normalized raw configurations keyed by pool name.
	configs core.Registry[map[string]any]

	stateMu        sync.RWMutex
	defaultReg     = NewRegistry()
	groupsMap      = map[string][]string{}
	buildingPools  = map[string]bool{}
	enabledFlag    atomic.Bool
	warningHandler func(string)
)

func init() {
	enabledFlag.Store(true)
	RegisterEngine("array", newArrayEngineFromConfig)
	RegisterEngine("null", newNullEngineFromConfig)
	RegisterEngine("file", newFileEngineFromConfig)
	RegisterEngine("redis", newRedisEngineFromConfig)
	RegisterEngine("memcached", newMemcachedEngineFromConfig)
}

// SetWarningHandler installs a callback notified when a cache engine fails
// initialization and degrades to NullEngine or a fallback pool, or when
// FileEngine encounters a non-writable directory. Pass nil to clear.
func SetWarningHandler(fn func(string)) {
	stateMu.Lock()
	defer stateMu.Unlock()
	warningHandler = fn
}

func emitWarning(msg string) {
	stateMu.RLock()
	fn := warningHandler
	stateMu.RUnlock()
	if fn != nil {
		fn(msg)
	}
}

// GetRegistry returns the active CacheRegistry holding loaded engines.
func GetRegistry() *Registry {
	stateMu.RLock()
	defer stateMu.RUnlock()
	return defaultReg
}

// SetRegistry replaces the active CacheRegistry. Passing nil installs a fresh
// empty Registry.
func SetRegistry(r *Registry) {
	stateMu.Lock()
	defer stateMu.Unlock()
	if r == nil {
		r = NewRegistry()
	}
	defaultReg = r
}

// Enable re-enables caching after Disable.
func Enable() {
	enabledFlag.Store(true)
}

// Disable disables caching; Pool returns NullEngine and operations become no-ops.
func Disable() {
	enabledFlag.Store(false)
}

// Enabled reports whether caching is currently enabled.
func Enabled() bool {
	return enabledFlag.Load()
}

// SetConfig configures the named cache pool. config may be:
//   - an Engine instance (already constructed),
//   - a CakePHP-style map[string]any (supporting className/engine, url, duration,
//     prefix, groups, fallback, and engine-specific keys),
//   - a Config (or *Config) struct,
//   - a DSN string (e.g. "redis://127.0.0.1:6390?database=1&prefix=app_"),
//   - or an EngineFactory function.
//
// Reconfiguring an existing name returns an error wrapping core.ErrConfigExists.
func SetConfig(name string, config any) error {
	if isNilInterface(config) {
		return fmt.Errorf("cache: %w: the `%s` cache configuration has no engine", ErrInvalidArgument, name)
	}

	normalized, err := normalizeConfig(name, config)
	if err != nil {
		return err
	}

	if err := configs.Set(name, normalized); err != nil {
		return fmt.Errorf("cache: %w", err)
	}
	return nil
}

// SetConfigs configures multiple named cache pools in sorted key order,
// stopping at the first error.
func SetConfigs(cfgs map[string]any) error {
	for _, name := range slices.Sorted(maps.Keys(cfgs)) {
		if err := SetConfig(name, cfgs[name]); err != nil {
			return err
		}
	}
	return nil
}

// GetConfig returns a shallow copy of the normalized configuration stored
// under name, matching CakePHP's Cache::getConfig.
func GetConfig(name string) (map[string]any, bool) {
	cfg, ok := configs.Get(name)
	if !ok {
		return nil, false
	}
	out := maps.Clone(cfg)
	delete(out, "_directInstance")
	return out, true
}

func normalizeConfig(name string, raw any) (map[string]any, error) {
	switch c := raw.(type) {
	case Engine:
		if isNilInterface(c) {
			return nil, fmt.Errorf("cache: %w: the `%s` cache configuration has no engine", ErrInvalidArgument, name)
		}
		return map[string]any{
			"className":       c,
			"_directInstance": true,
		}, nil
	case EngineFactory:
		if c == nil {
			return nil, fmt.Errorf("cache: %w: the `%s` cache configuration has no engine", ErrInvalidArgument, name)
		}
		return map[string]any{"className": c}, nil
	case string:
		parsed, err := core.ParseDSN(c, dsnClassMap)
		if err != nil {
			return nil, fmt.Errorf("cache: %w: %w", ErrInvalidArgument, err)
		}
		return parsed, nil
	case Config:
		return configStructToMap(c)
	case *Config:
		if c == nil {
			return nil, fmt.Errorf("cache: %w: the `%s` cache configuration has no engine", ErrInvalidArgument, name)
		}
		return configStructToMap(*c)
	case map[string]any:
		out := maps.Clone(c)
		if u, ok := out["url"].(string); ok && u != "" {
			parsed, err := core.ParseDSN(u, dsnClassMap)
			if err != nil {
				return nil, fmt.Errorf("cache: %w: %w", ErrInvalidArgument, err)
			}
			delete(out, "url")
			// Explicit map entries take precedence over parsed DSN values,
			// except DSN query params override URL parts (already done by ParseDSN).
			merged := maps.Clone(parsed)
			maps.Copy(merged, out)
			out = merged
		}
		if eng, hasEng := out["engine"]; hasEng {
			if _, hasClass := out["className"]; !hasClass || out["className"] == nil || out["className"] == "" {
				out["className"] = eng
			}
			delete(out, "engine")
		}
		return out, nil
	default:
		return nil, fmt.Errorf("cache: %w: unsupported configuration type %T", ErrInvalidArgument, raw)
	}
}

func configStructToMap(c Config) (map[string]any, error) {
	m := map[string]any{}
	if c.Options != nil {
		maps.Copy(m, c.Options)
	}
	if c.URL != "" {
		m["url"] = c.URL
	}
	if c.Duration != 0 {
		m["duration"] = c.Duration
	}
	if c.Prefix != "" {
		m["prefix"] = c.Prefix
	}
	if len(c.Groups) > 0 {
		m["groups"] = slices.Clone(c.Groups)
	}
	if c.NoFallback {
		m["fallback"] = false
	} else if c.Fallback != "" {
		m["fallback"] = c.Fallback
	}
	switch {
	case c.Engine != nil:
		m["className"] = c.Engine
	case c.Factory != nil:
		m["className"] = c.Factory
	case c.ClassName != "":
		m["className"] = c.ClassName
	}
	return normalizeConfig("", m)
}

// Pool returns the engine configured as name, lazily building it on first
// access. When caching is disabled via Disable(), Pool returns a NullEngine.
// If construction of name reenters Pool(name), it degrades to a NullEngine to
// prevent infinite recursion.
func Pool(name string) (Engine, error) {
	if !Enabled() {
		return NewNullEngine(), nil
	}

	reg := GetRegistry()
	if eng, ok := reg.Get(name); ok {
		return eng, nil
	}

	stateMu.Lock()
	if buildingPools[name] {
		stateMu.Unlock()
		return NewNullEngine(), nil
	}
	buildingPools[name] = true
	stateMu.Unlock()

	defer func() {
		stateMu.Lock()
		delete(buildingPools, name)
		stateMu.Unlock()
	}()

	return buildEngine(reg, name)
}

func buildEngine(reg *Registry, name string) (Engine, error) {
	cfg, ok := configs.Get(name)
	if !ok || cfg["className"] == nil || cfg["className"] == "" {
		return nil, fmt.Errorf("%w: the `%s` cache configuration does not exist", ErrMissingConfig, name)
	}

	eng, err := reg.Load(name, cfg)
	if err != nil {
		if !errors.Is(err, ErrInitFailed) {
			return nil, err
		}

		fbVal, hasFallback := cfg["fallback"]
		if !hasFallback {
			emitWarning(err.Error())
			nullEng := NewNullEngine()
			reg.Set(name, nullEng)
			return nullEng, nil
		}

		if fbBool, isBool := fbVal.(bool); isBool && !fbBool {
			return nil, err
		}

		fbName, isStr := fbVal.(string)
		if !isStr || fbName == "" {
			return nil, fmt.Errorf("%w: invalid fallback value %v for `%s`", ErrInvalidArgument, fbVal, name)
		}
		if fbName == name {
			return nil, fmt.Errorf("%w: `%s` cache configuration cannot fallback to itself: %w", ErrInvalidArgument, name, err)
		}

		fbEngine, fbErr := Pool(fbName)
		if fbErr != nil {
			return nil, fbErr
		}

		groups := parseGroups(cfg["groups"])
		prefix, hasPrefix := cfg["prefix"].(string)
		if cloner, ok := fbEngine.(fallbackCloner); ok {
			cloned, cloneErr := cloner.cloneForFallback(prefix, hasPrefix && prefix != "", groups)
			if cloneErr != nil {
				return nil, cloneErr
			}
			eng = cloned
		} else {
			eng = fbEngine
		}
		reg.Set(name, eng)
	}

	// Register group mappings from config or from the engine instance itself.
	groups := parseGroups(cfg["groups"])
	if len(groups) == 0 {
		if g, ok := eng.(interface{ Groups() []string }); ok {
			groups = g.Groups()
		}
	}
	if len(groups) > 0 {
		stateMu.Lock()
		for _, grp := range groups {
			list := append(groupsMap[grp], name)
			slices.Sort(list)
			groupsMap[grp] = slices.Compact(list)
		}
		stateMu.Unlock()
	}

	return eng, nil
}

// Drop removes the named configuration, unloads its engine from the active
// registry, and removes it from all group mappings. It reports whether the
// configuration existed.
func Drop(name string) bool {
	stateMu.Lock()
	for grp, list := range groupsMap {
		filtered := slices.DeleteFunc(slices.Clone(list), func(s string) bool { return s == name })
		if len(filtered) == 0 {
			delete(groupsMap, grp)
		} else {
			groupsMap[grp] = filtered
		}
	}
	reg := defaultReg
	stateMu.Unlock()

	reg.Unload(name)
	return configs.Drop(name)
}

// Configured returns the names of all configured cache pools in sorted order.
func Configured() []string {
	return configs.Configured()
}

// GroupConfigs returns group-to-configuration-names mappings. Calling
// GroupConfigs initializes all configured pools so their groups are known.
// When group is omitted (or empty), all group mappings are returned. When a
// specific group name is given and does not exist, an error wrapping
// ErrInvalidArgument is returned.
func GroupConfigs(group ...string) (map[string][]string, error) {
	for _, cfgName := range Configured() {
		if _, err := Pool(cfgName); err != nil {
			// Skip pools that fail only if caller didn't ask for them?
			// CakePHP lets pool() run for every configured name and propagates errors.
			return nil, err
		}
	}

	stateMu.RLock()
	defer stateMu.RUnlock()

	if len(group) == 0 || group[0] == "" {
		out := make(map[string][]string, len(groupsMap))
		for g, list := range groupsMap {
			out[g] = slices.Clone(list)
		}
		return out, nil
	}

	g := group[0]
	list, ok := groupsMap[g]
	if !ok {
		return nil, fmt.Errorf("%w: invalid cache group `%s`", ErrInvalidArgument, g)
	}
	return map[string][]string{g: slices.Clone(list)}, nil
}

func configName(config []string) string {
	if len(config) > 0 && config[0] != "" {
		return config[0]
	}
	return DefaultConfig
}

// Read retrieves the value stored under key from the named cache pool
// (default "default"). ok is false on miss or expiry.
func Read(ctx context.Context, key string, config ...string) (any, bool, error) {
	pool, err := Pool(configName(config))
	if err != nil {
		return nil, false, err
	}
	return pool.Get(ctx, key)
}

// Write stores value under key in the named cache pool (default "default")
// using that pool's default duration.
func Write(ctx context.Context, key string, value any, config ...string) error {
	if err := ValidateKey(key); err != nil {
		return err
	}
	name := configName(config)
	pool, err := Pool(name)
	if err != nil {
		return err
	}
	if err := pool.Set(ctx, key, value, 0); err != nil {
		if errors.Is(err, ErrInvalidArgument) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		return fmt.Errorf("%w: %s cache was unable to write '%s' to %T cache: %w", ErrCacheWrite, name, key, pool, err)
	}
	return nil
}

// Add writes value under key only if key does not already exist in the cache.
// It reports whether the value was stored.
func Add(ctx context.Context, key string, value any, config ...string) (bool, error) {
	if err := ValidateKey(key); err != nil {
		return false, err
	}
	pool, err := Pool(configName(config))
	if err != nil {
		return false, err
	}
	if adder, ok := pool.(interface {
		Add(context.Context, string, any) (bool, error)
	}); ok {
		return adder.Add(ctx, key, value)
	}
	_, exists, err := pool.Get(ctx, key)
	if err != nil {
		return false, err
	}
	if exists {
		return false, nil
	}
	if err := pool.Set(ctx, key, value, 0); err != nil {
		return false, err
	}
	return true, nil
}

// Delete removes key from the named cache pool and reports whether the key
// existed (for engines that track deletion status).
func Delete(ctx context.Context, key string, config ...string) (bool, error) {
	pool, err := Pool(configName(config))
	if err != nil {
		return false, err
	}
	if kd, ok := pool.(interface {
		DeleteKey(context.Context, string) (bool, error)
	}); ok {
		return kd.DeleteKey(ctx, key)
	}
	if err := pool.Delete(ctx, key); err != nil {
		return false, err
	}
	return true, nil
}

// Increment atomically adds offset to an integer cache entry and returns the
// new value. A negative offset returns an error wrapping ErrInvalidArgument.
func Increment(ctx context.Context, key string, offset int64, config ...string) (int64, error) {
	if offset < 0 {
		return 0, fmt.Errorf("%w: offset cannot be less than 0", ErrInvalidArgument)
	}
	pool, err := Pool(configName(config))
	if err != nil {
		return 0, err
	}
	inc, ok := pool.(interface {
		Increment(context.Context, string, int64) (int64, error)
	})
	if !ok {
		return 0, fmt.Errorf("%w: engine %T does not support Increment", ErrUnsupported, pool)
	}
	return inc.Increment(ctx, key, offset)
}

// Decrement atomically subtracts offset from an integer cache entry and
// returns the new value. A negative offset returns an error wrapping
// ErrInvalidArgument.
func Decrement(ctx context.Context, key string, offset int64, config ...string) (int64, error) {
	if offset < 0 {
		return 0, fmt.Errorf("%w: offset cannot be less than 0", ErrInvalidArgument)
	}
	pool, err := Pool(configName(config))
	if err != nil {
		return 0, err
	}
	dec, ok := pool.(interface {
		Decrement(context.Context, string, int64) (int64, error)
	})
	if !ok {
		return 0, fmt.Errorf("%w: engine %T does not support Decrement", ErrUnsupported, pool)
	}
	return dec.Decrement(ctx, key, offset)
}

// Remember performs read-through caching: if key exists with a non-nil value,
// it returns that value; otherwise it calls fn, stores the result in cache,
// and returns it.
func Remember(ctx context.Context, key string, fn func(context.Context) (any, error), config ...string) (any, error) {
	val, ok, err := Read(ctx, key, config...)
	if err != nil {
		return nil, err
	}
	if ok && val != nil {
		return val, nil
	}
	computed, err := fn(ctx)
	if err != nil {
		return nil, err
	}
	if err := Write(ctx, key, computed, config...); err != nil {
		return nil, err
	}
	return computed, nil
}

// ReadMany retrieves multiple keys from the named cache pool. Missing keys
// map to nil.
func ReadMany(ctx context.Context, keys []string, config ...string) (map[string]any, error) {
	pool, err := Pool(configName(config))
	if err != nil {
		return nil, err
	}
	if gm, ok := pool.(interface {
		GetMultiple(context.Context, []string, any) (map[string]any, error)
	}); ok {
		return gm.GetMultiple(ctx, keys, nil)
	}
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return nil, err
		}
	}
	res := make(map[string]any, len(keys))
	for _, k := range keys {
		v, ok, err := pool.Get(ctx, k)
		if err != nil {
			return nil, err
		}
		if ok {
			res[k] = v
		} else {
			res[k] = nil
		}
	}
	return res, nil
}

// WriteMany stores multiple key-value pairs in the named cache pool.
func WriteMany(ctx context.Context, values map[string]any, config ...string) error {
	pool, err := Pool(configName(config))
	if err != nil {
		return err
	}
	if sm, ok := pool.(interface {
		SetMultiple(context.Context, map[string]any, time.Duration) error
	}); ok {
		return sm.SetMultiple(ctx, values, 0)
	}
	for k := range values {
		if err := ValidateKey(k); err != nil {
			return err
		}
	}
	for k, v := range values {
		if err := pool.Set(ctx, k, v, 0); err != nil {
			return err
		}
	}
	return nil
}

// WriteManySeq stores key-value pairs yielded by an iterator sequence into
// the named cache pool (Go's counterpart to CakePHP's Traversable writeMany).
func WriteManySeq(ctx context.Context, values iter.Seq2[string, any], config ...string) error {
	m := map[string]any{}
	for k, v := range values {
		if err := ValidateKey(k); err != nil {
			return err
		}
		m[k] = v
	}
	return WriteMany(ctx, m, config...)
}

// DeleteMany removes multiple keys from the named cache pool, attempting all
// keys even if some do not exist, and reports whether every key was deleted.
func DeleteMany(ctx context.Context, keys []string, config ...string) (bool, error) {
	pool, err := Pool(configName(config))
	if err != nil {
		return false, err
	}
	if dm, ok := pool.(interface {
		DeleteMultiple(context.Context, []string) (bool, error)
	}); ok {
		return dm.DeleteMultiple(ctx, keys)
	}
	for _, k := range keys {
		if err := ValidateKey(k); err != nil {
			return false, err
		}
	}
	allDeleted := true
	var errs []error
	for _, k := range keys {
		if err := pool.Delete(ctx, k); err != nil {
			allDeleted = false
			errs = append(errs, err)
		}
	}
	return allDeleted, errors.Join(errs...)
}

// Clear removes all keys belonging to the named cache pool.
func Clear(ctx context.Context, config ...string) error {
	pool, err := Pool(configName(config))
	if err != nil {
		return err
	}
	c, ok := pool.(interface{ Clear(context.Context) error })
	if !ok {
		return fmt.Errorf("%w: engine %T does not support Clear", ErrUnsupported, pool)
	}
	return c.Clear(ctx)
}

// ClearGroup invalidates all entries belonging to group in the named pool.
func ClearGroup(ctx context.Context, group string, config ...string) error {
	pool, err := Pool(configName(config))
	if err != nil {
		return err
	}
	cg, ok := pool.(interface {
		ClearGroup(context.Context, string) error
	})
	if !ok {
		return fmt.Errorf("%w: engine %T does not support ClearGroup", ErrUnsupported, pool)
	}
	return cg.ClearGroup(ctx, group)
}

// ClearAll clears every configured cache pool and returns per-pool errors
// alongside an aggregated error (nil when every pool succeeded).
func ClearAll(ctx context.Context) (map[string]error, error) {
	names := Configured()
	results := make(map[string]error, len(names))
	var errs []error
	for _, name := range names {
		err := Clear(ctx, name)
		results[name] = err
		if err != nil {
			errs = append(errs, fmt.Errorf("cache clear %q: %w", name, err))
		}
	}
	return results, errors.Join(errs...)
}
