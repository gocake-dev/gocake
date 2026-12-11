// Package cakehash reads and reshapes nested data with dot-separated paths,
// as CakePHP's Cake\Utility\Hash does for PHP arrays.
//
// PHP has one array type, an ordered map with integer and string keys. In
// Go the data is any mix of:
//
//   - slices and arrays (keys are the indexes, "0", "1", ...),
//   - maps with string or integer keys, such as map[string]any,
//   - values implementing [Container] (CakePHP's ArrayAccess objects).
//
// Go maps have no order. Hash visits a map's keys in a fixed order: keys
// that are integers (as PHP would store them: "7", "-3", not "07") in
// numeric order first, then the other keys in byte order. Data whose order
// matters belongs in a slice or a Container.
//
// Every other value is a scalar, including []byte and arrays of bytes
// ([16]byte UUIDs). Scalars of named types (type Status string, type ID
// int64) are read by their kind, as PHP's string, int, float or bool; a
// fmt.Stringer of another kind is read through its String method, and a
// nil pointer whose String method has a value receiver reads as nil.
package cakehash

import (
	"cmp"
	"iter"
	"reflect"
	"regexp"
	"slices"
	"strconv"
)

// Container is a value Hash reads like an array: CakePHP's ArrayAccess
// objects and entities with toArray. Keys are strings; a list's keys are
// its indexes written in decimal.
type Container interface {
	// Lookup returns the value stored at key and whether key exists. A key
	// that exists may hold nil.
	Lookup(key string) (any, bool)
	// All yields the keys and values in order.
	All() iter.Seq2[string, any]
}

// isContainer reports whether v is something Hash descends into.
func isContainer(v any) bool {
	switch v.(type) {
	case nil:
		return false
	case []any, map[string]any, map[any]any, Container:
		return true
	}
	return reflectContainer(reflect.ValueOf(v))
}

func reflectContainer(rv reflect.Value) bool {
	switch rv.Kind() {
	case reflect.Slice:
		return rv.Type().Elem().Kind() != reflect.Uint8
	case reflect.Array:
		return rv.Type().Elem().Kind() != reflect.Uint8
	case reflect.Map:
		return mapKeyKind(rv.Type().Key().Kind()) != 0
	}
	return false
}

// mapKeyKind is 's' for string keys, 'i' for signed and 'u' for unsigned
// integer keys, and 0 for keys Hash cannot address.
func mapKeyKind(k reflect.Kind) byte {
	switch k {
	case reflect.String:
		return 's'
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return 'i'
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return 'u'
	}
	return 0
}

// isEmptyArray is PHP's !$data for an array: a slice, array or map with
// no elements, or nil. A Container is an object and never empty.
func isEmptyArray(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	case map[any]any:
		return len(x) == 0
	case Container:
		return false
	}
	rv := reflect.ValueOf(v)
	return reflectContainer(rv) && rv.Len() == 0
}

// containerLen returns the number of elements in a container (0 for non-containers).
func containerLen(v any) int {
	switch x := v.(type) {
	case nil:
		return 0
	case []any:
		return len(x)
	case map[string]any:
		return len(x)
	case map[any]any:
		return len(x)
	case Container:
		n := 0
		for range x.All() {
			n++
		}
		return n
	}
	rv := reflect.ValueOf(v)
	if reflectContainer(rv) {
		return rv.Len()
	}
	return 0
}

// lookup returns data[key] and whether the key exists in data.
func lookup(data any, key string) (any, bool) {
	switch x := data.(type) {
	case nil:
		return nil, false
	case map[string]any:
		v, ok := x[key]
		return v, ok
	case map[any]any:
		if v, ok := x[key]; ok {
			return v, true
		}
		if isIntKey(key) {
			if n, err := strconv.ParseInt(key, 10, 64); err == nil {
				if v, ok := x[int(n)]; ok {
					return v, true
				}
				if v, ok := x[n]; ok {
					return v, true
				}
			}
			if u, err := strconv.ParseUint(key, 10, 64); err == nil {
				if v, ok := x[uint(u)]; ok {
					return v, true
				}
				if v, ok := x[u]; ok {
					return v, true
				}
			}
		}
		return nil, false
	case []any:
		i, ok := listIndex(key, len(x))
		if !ok {
			return nil, false
		}
		return x[i], true
	case Container:
		return x.Lookup(key)
	}
	rv := reflect.ValueOf(data)
	switch rv.Kind() {
	case reflect.Slice, reflect.Array:
		if !reflectContainer(rv) {
			return nil, false
		}
		i, ok := listIndex(key, rv.Len())
		if !ok {
			return nil, false
		}
		return rv.Index(i).Interface(), true
	case reflect.Map:
		k, ok := mapKey(rv.Type().Key(), key)
		if !ok {
			return nil, false
		}
		v := rv.MapIndex(k)
		if !v.IsValid() {
			return nil, false
		}
		return v.Interface(), true
	}
	return nil, false
}

// listIndex parses key as an index into a list of length n. PHP stores
// only canonical decimal integers as integer keys, so "01" is no index.
func listIndex(key string, n int) (int, bool) {
	if !isIntKey(key) {
		return 0, false
	}
	i, err := strconv.Atoi(key)
	if err != nil || i < 0 || i >= n {
		return 0, false
	}
	return i, true
}

// mapKey converts key to a reflect.Value of the map key type t.
func mapKey(t reflect.Type, key string) (reflect.Value, bool) {
	switch mapKeyKind(t.Kind()) {
	case 's':
		return reflect.ValueOf(key).Convert(t), true
	case 'i':
		if !isIntKey(key) {
			return reflect.Value{}, false
		}
		n, err := strconv.ParseInt(key, 10, t.Bits())
		if err != nil {
			return reflect.Value{}, false
		}
		return reflect.ValueOf(n).Convert(t), true
	case 'u':
		if !isIntKey(key) {
			return reflect.Value{}, false
		}
		n, err := strconv.ParseUint(key, 10, t.Bits())
		if err != nil {
			return reflect.Value{}, false
		}
		return reflect.ValueOf(n).Convert(t), true
	}
	return reflect.Value{}, false
}

// each yields the keys and values of a container in Hash's order; it
// yields nothing for a scalar.
func each(data any) iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		switch x := data.(type) {
		case nil:
			return
		case []any:
			for i, v := range x {
				if !yield(strconv.Itoa(i), v) {
					return
				}
			}
			return
		case map[string]any:
			for _, k := range sortKeys(x) {
				if !yield(k, x[k]) {
					return
				}
			}
			return
		case map[any]any:
			keys := make(map[string]any, len(x))
			for k, v := range x {
				ks, err := phpKey(k)
				if err != nil {
					continue
				}
				keys[ks] = v
			}
			for _, k := range sortKeys(keys) {
				if !yield(k, keys[k]) {
					return
				}
			}
			return
		case Container:
			for k, v := range x.All() {
				if !yield(k, v) {
					return
				}
			}
			return
		}
		rv := reflect.ValueOf(data)
		if !reflectContainer(rv) {
			return
		}
		if rv.Kind() != reflect.Map {
			for i := range rv.Len() {
				if !yield(strconv.Itoa(i), rv.Index(i).Interface()) {
					return
				}
			}
			return
		}
		keys := make(map[string]reflect.Value, rv.Len())
		for _, k := range rv.MapKeys() {
			keys[keyString(k)] = k
		}
		for _, k := range sortKeys(keys) {
			if !yield(k, rv.MapIndex(keys[k]).Interface()) {
				return
			}
		}
	}
}

func keyString(k reflect.Value) string {
	switch mapKeyKind(k.Kind()) {
	case 'i':
		return strconv.FormatInt(k.Int(), 10)
	case 'u':
		return strconv.FormatUint(k.Uint(), 10)
	}
	return k.String()
}

// sortKeys returns the keys of m in Hash's map order: integer keys in
// numeric order, then the others in byte order.
func sortKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.SortFunc(keys, compareKeys)
	return keys
}

func compareKeys(a, b string) int {
	ai, bi := isIntKey(a), isIntKey(b)
	switch {
	case ai && bi:
		x, _ := strconv.ParseInt(a, 10, 64)
		y, _ := strconv.ParseInt(b, 10, 64)
		return cmp.Compare(x, y)
	case ai:
		return -1
	case bi:
		return 1
	}
	return cmp.Compare(a, b)
}

var intKey = regexp.MustCompile(`^(?:0|-?[1-9][0-9]*)$`)

// isIntKey reports whether PHP would store key as an integer key: a
// canonical decimal integer that fits in 64 bits.
func isIntKey(key string) bool {
	if !intKey.MatchString(key) {
		return false
	}
	_, err := strconv.ParseInt(key, 10, 64)
	return err == nil
}
