package core

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// ErrConfigPath is wrapped by the error of an InstanceConfig write or
// delete whose dotted path runs into a value that is not an array, as
// "a.nested.value" does when "a.nested" holds a string.
var ErrConfigPath = errors.New("configuration path runs into a value that is not an array")

// ErrConfigReadOnly is returned by every write to an InstanceConfig that
// has been frozen.
var ErrConfigReadOnly = errors.New("this instance is read-only")

// InstanceConfig is the configuration of one object: defaults the type
// declares, changed through dotted keys ("a.nested"). It ports CakePHP's
// InstanceConfigTrait; a type that keeps per-instance config embeds a
// *InstanceConfig made by NewInstanceConfig, and so gets the trait's
// methods (GetConfig, SetConfig, MergeConfig, ConfigShallow,
// ReplaceConfig, DeleteConfig).
//
// Values are the any tree of utility/cakehash (map[string]any, []any).
// Writes never change a map or slice already stored or passed in: the
// containers along a path are copied. Values handed out are shared, and
// must be treated as read-only. An InstanceConfig is safe for concurrent
// use.
type InstanceConfig struct {
	mu       sync.RWMutex
	config   map[string]any
	readOnly bool
}

// NewInstanceConfig returns a configuration starting from a deep copy of
// defaults, the trait's $_defaultConfig.
func NewInstanceConfig(defaults map[string]any) *InstanceConfig {
	c, _ := deepCopy(defaults).(map[string]any)
	if c == nil {
		c = map[string]any{}
	}
	return &InstanceConfig{config: c}
}

// Freeze makes the configuration read-only: every later write and delete
// fails with ErrConfigReadOnly. It is how a type keeps its configuration
// from changing at run time (CakePHP overrides _configWrite to throw).
func (c *InstanceConfig) Freeze() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.readOnly = true
}

// Config returns a deep copy of the whole configuration, getConfig() without
// a key. Modifying the returned map does not affect the instance.
func (c *InstanceConfig) Config() map[string]any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	copied, _ := deepCopy(c.config).(map[string]any)
	if copied == nil {
		return map[string]any{}
	}
	return copied
}

// GetConfig returns the value at the dotted path key, or nil when there
// is none: a step of the path that is missing, nil or not an array ends
// the lookup.
func (c *InstanceConfig) GetConfig(key string) any {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if !strings.Contains(key, ".") {
		return c.config[key]
	}
	var cur any = c.config
	for _, k := range strings.Split(key, ".") {
		v, ok := child(cur, k)
		if !ok {
			return nil
		}
		cur = v
	}
	return cur
}

// GetConfigOr returns the value at key, or def when it is nil.
func (c *InstanceConfig) GetConfigOr(key string, def any) any {
	if v := c.GetConfig(key); v != nil {
		return v
	}
	return def
}

// GetConfigOrFail returns the value at key, or an error wrapping
// ErrConfigKeyNotFound when it is nil.
func (c *InstanceConfig) GetConfigOrFail(key string) (any, error) {
	if v := c.GetConfig(key); v != nil {
		return v, nil
	}
	return nil, expectedConfig(key)
}

func expectedConfig(key string) error {
	return fmt.Errorf("%w: expected configuration `%s` not found", ErrConfigKeyNotFound, key)
}

// SetConfig sets the value at the dotted path key, merging it into what
// is there: setConfig($key, $value). Arrays are merged recursively, as
// with MergeConfig; a nil value deletes the key, as DeleteConfig does.
func (c *InstanceConfig) SetConfig(key string, value any) error {
	if value == nil {
		return c.DeleteConfig(key)
	}
	return c.MergeConfig(map[string]any{key: value})
}

// MergeConfig merges values into the configuration, setConfig($array):
// each key is a dotted path, and arrays already configured are merged
// recursively with cakehash.Merge, so untouched nested keys stay.
func (c *InstanceConfig) MergeConfig(values map[string]any) error {
	return c.write(values, func(cur map[string]any, update map[string]any) map[string]any {
		return asMap(cakehash.Merge(cur, update))
	})
}

// ConfigShallow merges values into the configuration one level deep,
// configShallow($array): a top-level key given replaces what is there
// whole (PHP's array_merge: existing integer keys are renumbered from 0
// in numeric order and new integer keys are appended in numeric order),
// keys given as dotted paths included.
func (c *InstanceConfig) ConfigShallow(values map[string]any) error {
	return c.write(values, func(cur map[string]any, update map[string]any) map[string]any {
		out := make(map[string]any, len(cur)+len(update))
		type intEntry struct {
			k int64
			v any
		}
		var curInts, updInts []intEntry
		for k, v := range cur {
			if n, isInt := phpIntKey(k); isInt {
				curInts = append(curInts, intEntry{k: n, v: v})
			} else {
				out[k] = v
			}
		}
		slices.SortFunc(curInts, func(a, b intEntry) int {
			if a.k < b.k {
				return -1
			}
			if a.k > b.k {
				return 1
			}
			return 0
		})
		var next int64
		for _, e := range curInts {
			out[strconv.FormatInt(next, 10)] = e.v
			next++
		}
		for k, v := range update {
			if n, isInt := phpIntKey(k); isInt {
				updInts = append(updInts, intEntry{k: n, v: v})
			} else {
				out[k] = v
			}
		}
		slices.SortFunc(updInts, func(a, b intEntry) int {
			if a.k < b.k {
				return -1
			}
			if a.k > b.k {
				return 1
			}
			return 0
		})
		for _, e := range updInts {
			out[strconv.FormatInt(next, 10)] = e.v
			next++
		}
		return out
	})
}

// write expands values' dotted keys and applies merge under the lock.
// Values are deep-copied so mutating caller-owned maps later cannot bypass Freeze.
func (c *InstanceConfig) write(values map[string]any, merge func(cur, update map[string]any) map[string]any) error {
	copied, _ := deepCopy(values).(map[string]any)
	expanded, err := cakehash.Expand(copied, ".")
	if err != nil {
		return fmt.Errorf("set configuration: %w", err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readOnly {
		return ErrConfigReadOnly
	}
	c.config = merge(c.config, asMap(expanded))
	return nil
}

// ReplaceConfig sets each key of values without merging, setConfig($array,
// null, false): the value at each dotted path replaces what is there, an
// array included. Keys are applied in sorted order; a nil value deletes
// its key. A path that runs into a value that is not an array is an error
// wrapping ErrConfigPath, and the keys before it stay applied, as in
// CakePHP.
func (c *InstanceConfig) ReplaceConfig(values map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readOnly {
		return ErrConfigReadOnly
	}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		value := values[key]
		if value == nil {
			if err := c.deleteLocked(key); err != nil {
				return err
			}
			continue
		}
		out, ok := setPath(c.config, strings.Split(key, "."), deepCopy(value))
		if !ok {
			return fmt.Errorf("%w: cannot set `%s` value", ErrConfigPath, key)
		}
		c.config = asMap(out)
	}
	return nil
}

// DeleteConfig removes the value at the dotted path key. A missing key is
// not an error; a path that runs into a value that is not an array is an
// error wrapping ErrConfigPath.
func (c *InstanceConfig) DeleteConfig(key string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.readOnly {
		return ErrConfigReadOnly
	}
	return c.deleteLocked(key)
}

func (c *InstanceConfig) deleteLocked(key string) error {
	if !strings.Contains(key, ".") {
		if _, ok := c.config[key]; ok {
			out := maps.Clone(c.config)
			delete(out, key)
			c.config = out
		}
		return nil
	}
	out, ok := deletePath(c.config, strings.Split(key, "."))
	if !ok {
		return fmt.Errorf("%w: cannot unset `%s` value", ErrConfigPath, key)
	}
	c.config = asMap(out)
	return nil
}

// child returns the non-nil value under key of an array, isset($a[$k]).
func child(cur any, key string) (any, bool) {
	switch a := cur.(type) {
	case map[string]any:
		v := a[key]
		return v, v != nil
	case []any:
		i, ok := phpIntKey(key)
		if !ok || i < 0 || i >= int64(len(a)) || a[i] == nil {
			return nil, false
		}
		return a[i], true
	}
	return nil, false
}

// setPath returns cur with value stored at keys, copying the containers
// along the path. A nil step becomes an empty array ($u[$k] ??= []); a
// step that is any other non-array value fails.
func setPath(cur any, keys []string, value any) (any, bool) {
	if len(keys) == 0 {
		return value, true
	}
	var m map[string]any
	switch a := cur.(type) {
	case nil:
		m = map[string]any{}
	case map[string]any:
		m = maps.Clone(a)
	case []any:
		if i, ok := phpIntKey(keys[0]); ok && i >= 0 && i < int64(len(a)) {
			v, ok := setPath(a[i], keys[1:], value)
			if !ok {
				return nil, false
			}
			out := slices.Clone(a)
			out[i] = v
			return out, true
		}
		m = listToMap(a)
	default:
		return nil, false
	}
	v, ok := setPath(m[keys[0]], keys[1:], value)
	if !ok {
		return nil, false
	}
	m[keys[0]] = v
	return m, true
}

// deletePath returns cur without the value at keys, copying the
// containers along the path. A step that is not an array fails; a missing
// step ends the walk with nothing removed.
func deletePath(cur any, keys []string) (any, bool) {
	k := keys[0]
	switch a := cur.(type) {
	case map[string]any:
		v, ok := a[k]
		if !ok || v == nil {
			return cur, true
		}
		out := maps.Clone(a)
		if len(keys) == 1 {
			delete(out, k)
			return out, true
		}
		nv, ok := deletePath(v, keys[1:])
		if !ok {
			return nil, false
		}
		out[k] = nv
		return out, true
	case []any:
		v, ok := child(a, k)
		if !ok {
			return cur, true
		}
		if len(keys) == 1 {
			m := listToMap(a)
			delete(m, k)
			return m, true
		}
		nv, ok := deletePath(v, keys[1:])
		if !ok {
			return nil, false
		}
		out := slices.Clone(a)
		i, _ := phpIntKey(k)
		out[i] = nv
		return out, true
	}
	return nil, false
}

// phpIntKey reports whether key is one PHP stores as an integer key, and
// its value.
func phpIntKey(key string) (int64, bool) {
	i, err := strconv.ParseInt(key, 10, 64)
	if err != nil || strconv.FormatInt(i, 10) != key {
		return 0, false
	}
	return i, true
}

// nextIntKey is the key $array[] = ... uses: one more than the largest
// integer key, or 0.
func nextIntKey(m map[string]any) int64 {
	var next int64
	for k := range m {
		if i, ok := phpIntKey(k); ok && i+1 > next {
			next = i + 1
		}
	}
	return next
}

func listToMap(a []any) map[string]any {
	m := make(map[string]any, len(a))
	for i, v := range a {
		m[strconv.Itoa(i)] = v
	}
	return m
}

// deepCopy copies the maps and slices of a cakehash tree.
func deepCopy(v any) any {
	switch a := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(a))
		for k, x := range a {
			out[k] = deepCopy(x)
		}
		return out
	case []any:
		out := make([]any, len(a))
		for i, x := range a {
			out[i] = deepCopy(x)
		}
		return out
	}
	return v
}
