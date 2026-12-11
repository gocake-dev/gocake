package cakehash

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// ErrCombineCount is returned by Combine when the key and value paths
// match a different number of values.
var ErrCombineCount = errors.New("cakehash: Combine needs an equal number of keys and values")

// ErrKey is returned when a value Combine would use as a key is not a
// scalar (PHP's "Illegal offset type").
var ErrKey = errors.New("cakehash: value cannot be a key")

// A Selector says what Combine reads for its keys or values: the values at
// a path, those of several paths written through a format, or, as the
// zero Selector, nothing.
type Selector struct {
	set      bool
	isFormat bool
	format   string
	paths    []string
}

// Path selects the values matching an Extract path.
func Path(path string) Selector { return Selector{set: true, paths: []string{path}} }

// Formatted selects Format(data, paths, format): one string for each value
// of the first path.
func Formatted(format string, paths ...string) Selector {
	return Selector{set: true, isFormat: true, format: format, paths: paths}
}

// read returns the selected values.
func (s Selector) read(data any) ([]any, error) {
	if !s.isFormat {
		return extractList(data, s.paths[0]), nil
	}
	strs, err := Format(data, s.paths, s.format)
	if err != nil {
		return nil, err
	}
	out := make([]any, len(strs))
	for i, v := range strs {
		out[i] = v
	}
	return out, nil
}

// Combine builds a map from the values of data: keys from keyPath,
// values from valuePath, optionally grouped by the values at groupPath.
//
// With the zero Selector as keyPath the keys are the positions "0", "1",
// ...; with the zero Selector (or an empty path) as valuePath every value
// is nil. With groupPath, the result maps each group value to a map of
// that group's keys and values; a missing group value is the group "0".
// Keys are written as PHP casts array keys: integers in decimal, floats
// truncated, booleans "1"/"0", nil "". The empty groupPath does not group.
func Combine(data any, keyPath, valuePath Selector, groupPath string) (map[string]any, error) {
	out := map[string]any{}
	if isEmptyArray(data) {
		return out, nil
	}
	if !isContainer(data) {
		return nil, fmt.Errorf("%w: %T", ErrNotArray, data)
	}
	var keys []any
	if keyPath.set {
		var err error
		if keys, err = keyPath.read(data); err != nil {
			return nil, err
		}
		if len(keys) == 0 {
			return out, nil
		}
	}
	var vals []any
	if valuePath.isFormat || (valuePath.set && truthy(valuePath.paths[0])) {
		var err error
		if vals, err = valuePath.read(data); err != nil {
			return nil, err
		}
	}
	if len(vals) == 0 {
		n := len(keys)
		if !keyPath.set {
			n = len(snapshot(data))
		}
		vals = make([]any, n)
	}
	if keyPath.set && len(keys) != len(vals) {
		return nil, fmt.Errorf("%w: %d keys, %d values", ErrCombineCount, len(keys), len(vals))
	}
	key := func(i int) (string, error) {
		if !keyPath.set {
			return strconv.Itoa(i), nil
		}
		return combineKey(keys[i])
	}
	if groupPath != "" {
		if group := extractList(data, groupPath); len(group) > 0 {
			for i, v := range vals {
				var g any = 0
				if i < len(group) && group[i] != nil {
					g = group[i]
				}
				gk, err := phpKey(g)
				if err != nil {
					return nil, err
				}
				bucket, ok := out[gk].(map[string]any)
				if !ok {
					bucket = map[string]any{}
					out[gk] = bucket
				}
				k := strconv.Itoa(len(bucket))
				if keyPath.set {
					if k, err = phpKey(keys[i]); err != nil {
						return nil, err
					}
				}
				bucket[k] = v
			}
			return out, nil
		}
	}
	for i, v := range vals {
		k, err := key(i)
		if err != nil {
			return nil, err
		}
		out[k] = v
	}
	return out, nil
}

// Format extracts each of paths from data and writes the values found at
// the same position through format, as PHP's vsprintf does: one string
// for each value of the first path. It returns nil for no paths, and an
// error when the format is malformed or a path has too few values for it.
func Format(data any, paths []string, format string) ([]string, error) {
	if len(paths) == 0 {
		return nil, nil
	}
	extracted := make([]any, len(paths))
	for i, p := range paths {
		extracted[i] = Extract(data, p)
	}
	count := containerLen(extracted[0])
	out := make([]string, 0, count)
	for j := range count {
		key := strconv.Itoa(j)
		var args []any
		for _, values := range extracted {
			if v, ok := lookup(values, key); ok {
				args = append(args, v)
			}
		}
		s, err := phpfmt.Sprintf(format, args...)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// extractList is Extract as a list of values: a container a plain path
// ends at gives its elements in order.
func extractList(data any, path string) []any {
	r := Extract(data, path)
	if l, ok := r.([]any); ok {
		return l
	}
	var out []any
	for _, v := range each(r) {
		out = append(out, v)
	}
	return out
}

// combineKey is the key array_combine makes of a value: its string cast
// (float 1.5 is "1.5", false ""). An array or an object without String
// is an error wrapping ErrKey.
func combineKey(v any) (string, error) {
	if v = phpfmt.Value(v); v != nil && !isScalar(v) {
		return "", fmt.Errorf("%w: %T", ErrKey, v)
	}
	return castString(v), nil
}

// phpKey is the key PHP makes of a value used as an array offset: integers
// in decimal, floats truncated, booleans "1"/"0", nil "". A fmt.Stringer
// of another kind is its String, and bytes are their string.
func phpKey(v any) (string, error) {
	v = phpfmt.Value(v)
	switch x := v.(type) {
	case nil:
		return "", nil
	case string:
		return x, nil
	case bool:
		if x {
			return "1", nil
		}
		return "0", nil
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return rv.String(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10), nil
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsNaN(f) || math.IsInf(f, 0) || f >= math.MaxInt64 || f < math.MinInt64 {
			return "", fmt.Errorf("%w: %v", ErrKey, f)
		}
		return strconv.FormatInt(int64(f), 10), nil
	case reflect.Bool:
		if rv.Bool() {
			return "1", nil
		}
		return "0", nil
	}
	if s, ok := v.(fmt.Stringer); ok && !isContainer(v) {
		return s.String(), nil
	}
	if b, ok := phpfmt.Bytes(v); ok {
		return string(b), nil
	}
	return "", fmt.Errorf("%w: %T", ErrKey, v)
}
