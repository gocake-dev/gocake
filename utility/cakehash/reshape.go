package cakehash

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// ErrSeparator is returned by Expand for an empty separator.
var ErrSeparator = errors.New("cakehash: the separator must not be empty")

// Contains reports whether data holds every key of needle with a loosely
// equal value (PHP's ==), descending into the arrays of needle. Empty data
// or an empty needle contains nothing.
func Contains(data, needle any) bool {
	if noElements(data) || noElements(needle) {
		return false
	}
	return contains(data, needle)
}

func contains(data, needle any) bool {
	for k, want := range each(needle) {
		got, ok := lookup(data, k)
		if ok && isArray(want) {
			if !noElements(want) && !contains(got, want) {
				return false
			}
			continue
		}
		if !ok || !looseEqual(got, want) {
			return false
		}
	}
	return true
}

// Filter removes, at every depth, the values keep rejects, keeping the
// keys of the rest. A nil keep removes nil, false, "" and empty arrays
// (what PHP calls empty, except 0, 0.0 and "0"). Nested arrays are filtered
// before keep sees them, so an array that ends up empty goes too.
func Filter(data any, keep func(any) bool) any {
	if keep == nil {
		keep = notEmpty
	}
	out := map[string]any{}
	for k, v := range each(data) {
		if isArray(v) {
			v = Filter(v, keep)
		}
		if keep(v) {
			out[k] = v
		}
	}
	return listOrMap(out, isList(data))
}

func notEmpty(v any) bool {
	if _, f, _, ok := phpNumber(v); ok && f == 0 {
		return true
	}
	if s, ok := phpString(v); ok && s == "0" {
		return true
	}
	return phpBool(v)
}

// Flatten collapses nested arrays into one map whose keys are the paths
// to the leaves joined by separator: [{"Foo": {"Bar": "Far"}}] becomes
// {"0.Foo.Bar": "Far"}. Empty arrays and Containers are leaves.
func Flatten(data any, separator string) map[string]any {
	out := map[string]any{}
	flatten(out, "", data, separator)
	return out
}

func flatten(out map[string]any, prefix string, data any, separator string) {
	for k, v := range each(data) {
		if isArray(v) && !noElements(v) {
			flatten(out, prefix+k+separator, v, separator)
			continue
		}
		out[prefix+k] = v
	}
}

// Expand is the inverse of Flatten: each key of data is a path split at
// separator, and the value is stored at that path in a new nested array.
// A value that is neither an array nor nil in the way of a longer path is
// an error wrapping ErrNotArray (PHP cannot index a scalar either).
func Expand(data any, separator string) (any, error) {
	if separator == "" {
		return nil, ErrSeparator
	}
	root := &node{m: map[string]any{}, list: true}
	for path, value := range each(data) {
		keys := strings.Split(path, separator)
		n := root
		for i, key := range keys[:len(keys)-1] {
			c, err := n.child(key)
			if err != nil {
				return nil, fmt.Errorf("%w: %q holds %T at %q", err, path, n.m[key], strings.Join(keys[:i+1], separator))
			}
			n = c
		}
		n.m[keys[len(keys)-1]] = value
	}
	return root.finish(), nil
}

// node is an array Expand is building.
type node struct {
	m    map[string]any
	list bool
}

func (n *node) child(key string) (*node, error) {
	v, ok := n.m[key]
	var c *node
	switch {
	case !ok, v == nil, v == false:
		c = &node{m: map[string]any{}, list: true}
	case isArray(v):
		c = &node{m: toMap(v), list: isList(v)}
	default:
		if x, isNode := v.(*node); isNode {
			return x, nil
		}
		return nil, ErrNotArray
	}
	n.m[key] = c
	return c, nil
}

func (n *node) finish() any {
	type frame struct {
		n       *node
		visited bool
	}
	stack := []frame{{n: n}}
	results := make(map[*node]any)
	for len(stack) > 0 {
		top := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		if top.visited {
			for k, v := range top.n.m {
				if c, ok := v.(*node); ok {
					top.n.m[k] = results[c]
					delete(results, c)
				}
			}
			results[top.n] = listOrMap(top.n.m, top.n.list)
			continue
		}
		stack = append(stack, frame{n: top.n, visited: true})
		for _, v := range top.n.m {
			if c, ok := v.(*node); ok {
				stack = append(stack, frame{n: c})
			}
		}
	}
	return results[n]
}

// Merge merges each of merges into data in turn and returns the result:
// a key both hold as non-empty arrays is merged recursively, an integer
// key data already holds (not nil) is appended under the next free
// integer key, and any other key is overwritten. Data and the merges are
// read as PHP's (array) cast: a scalar is a one-element list, nil is
// empty. Nothing passed in is modified.
func Merge(data any, merges ...any) any {
	out := data
	for _, m := range merges {
		out = merge(out, m)
	}
	return out
}

func merge(dst, src any) any {
	out := map[string]any{}
	for k, v := range asArray(dst) {
		out[k] = v
	}
	counter := newIndexCounter(out)
	for k, v := range asArray(src) {
		cur, ok := out[k]
		switch {
		case ok && isArray(cur) && !noElements(cur) && isArray(v):
			out[k] = merge(cur, v)
		case ok && cur != nil && isIntKey(k):
			out[counter.alloc()] = v
		default:
			out[k] = v
			if i, err := strconv.ParseInt(k, 10, 64); err == nil && isIntKey(k) {
				counter.observe(i)
			}
		}
	}
	return listOrMap(out, dst == nil || isList(dst) || !isContainer(dst))
}

// indexCounter tracks the next free integer key for Merge without wrapping
// past math.MaxInt64 into negative keys.
type indexCounter struct {
	next  int64
	found bool
	over  uint64 // non-zero once next would exceed math.MaxInt64
}

func newIndexCounter(m map[string]any) indexCounter {
	var c indexCounter
	for k := range m {
		if !isIntKey(k) {
			continue
		}
		i, _ := strconv.ParseInt(k, 10, 64)
		c.observe(i)
	}
	return c
}

func (c *indexCounter) observe(i int64) {
	if c.over != 0 {
		return
	}
	if i == math.MaxInt64 {
		c.over = uint64(math.MaxInt64) + 1
		c.found = true
		return
	}
	if !c.found || i+1 > c.next {
		c.next = i + 1
		c.found = true
	}
}

func (c *indexCounter) alloc() string {
	if c.over != 0 {
		k := strconv.FormatUint(c.over, 10)
		c.over++
		return k
	}
	k := strconv.FormatInt(c.next, 10)
	if c.next == math.MaxInt64 {
		c.over = uint64(math.MaxInt64) + 1
	} else {
		c.next++
	}
	c.found = true
	return k
}

// MergeDiff adds to data the keys of compare that data lacks, descending
// into keys both hold as arrays. Data's own values are never replaced.
func MergeDiff(data, compare any) any {
	if noElements(data) && !noElements(compare) {
		return compare
	}
	if noElements(compare) {
		return data
	}
	out := toMap(data)
	for k, v := range each(compare) {
		cur, ok := out[k]
		switch {
		case !ok:
			out[k] = v
		case isArray(v) && isArray(cur):
			out[k] = MergeDiff(cur, v)
		}
	}
	return listOrMap(out, isList(data))
}

// Diff returns the elements of data and compare that the other lacks: keys
// both hold with loosely equal values (PHP's ==) are dropped, then data's
// remaining elements are joined by compare's keys that data lacks.
func Diff(data, compare any) any {
	if noElements(data) {
		return compare
	}
	if noElements(compare) {
		return data
	}
	d, c := toMap(data), toMap(compare)
	for k, v := range d {
		if w, ok := c[k]; ok && looseEqual(v, w) {
			delete(d, k)
			delete(c, k)
		}
	}
	for k, v := range c {
		if _, ok := d[k]; !ok {
			d[k] = v
		}
	}
	return listOrMap(d, isList(data))
}

// Normalize turns a list of names, some with options, into a map from
// name to options: an element under an integer key becomes a key of its
// own with def as its value. Without assoc a list whose keys are all
// integers comes back as it is. A value that cannot be a key (an array,
// for instance) is an error wrapping ErrKey.
func Normalize(data any, assoc bool, def any) (any, error) {
	entries := snapshot(data)
	if !assoc {
		list := true
		for _, e := range entries {
			if !isIntKey(e.key) {
				list = false
				break
			}
		}
		if list {
			return data, nil
		}
	}
	out := make(map[string]any, len(entries))
	for _, e := range entries {
		if !isIntKey(e.key) {
			out[e.key] = e.value
			continue
		}
		k, err := phpKey(e.value)
		if err != nil {
			return nil, err
		}
		out[k] = def
	}
	return out, nil
}

// Numeric reports whether data has elements and all of them are numbers
// or numeric strings (PHP's is_numeric).
func Numeric(data any) bool {
	if noElements(data) {
		return false
	}
	for _, v := range each(data) {
		if !isNumericValue(v) {
			return false
		}
	}
	return true
}

// Dimensions counts the dimensions of data by following first elements
// only: it stops at the first one that is not an array or is empty. Use
// MaxDimensions for uneven data.
func Dimensions(data any) int {
	if noElements(data) {
		return 0
	}
	depth := 1
	for {
		var first any
		for _, v := range each(data) {
			first = v
			break
		}
		if !phpBool(first) || !isArray(first) {
			return depth
		}
		depth++
		data = first
	}
}

// MaxDimensions is the deepest nesting of arrays in data: 0 when empty,
// 1 for a flat array.
func MaxDimensions(data any) int {
	depth := 0
	for _, v := range each(data) {
		d := 1
		if isArray(v) {
			d = MaxDimensions(v) + 1
		}
		depth = max(depth, d)
	}
	return depth
}

// Map extracts the values at path (see Extract) and returns fn of each.
func Map(data any, path string, fn func(any) any) []any {
	values := extractList(data, path)
	out := make([]any, len(values))
	for i, v := range values {
		out[i] = fn(v)
	}
	return out
}

// Reduce extracts the values at path and folds them with fn, starting
// from nil.
func Reduce(data any, path string, fn func(acc, value any) any) any {
	var acc any
	for _, v := range extractList(data, path) {
		acc = fn(acc, v)
	}
	return acc
}

// Apply extracts the values at path and returns fn of all of them, for
// counting or summing what a path selects.
func Apply(data any, path string, fn func([]any) any) any {
	values := extractList(data, path)
	if values == nil {
		values = []any{}
	}
	return fn(values)
}
