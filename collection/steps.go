package collection

import (
	"iter"
	"reflect"
	"strings"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// Each calls fn with each value and key, in order, and returns the
// collection. Unlike the other steps it runs at once.
func (c Collection[K, V]) Each(fn func(v V, k K)) Collection[K, V] {
	for k, v := range c.All() {
		fn(v, k)
	}
	return c
}

// Filter returns the elements for which keep returns true, with their
// keys. A nil keep keeps the values PHP reads as true (not nil, false,
// 0, "", "0" or an empty slice or map).
func (c Collection[K, V]) Filter(keep func(v V, k K) bool) Collection[K, V] {
	if keep == nil {
		keep = truthy[K, V]
	}
	return lazy(func(yield func(K, V) bool) {
		for k, v := range c.All() {
			if keep(v, k) && !yield(k, v) {
				return
			}
		}
	})
}

// Reject returns the elements for which drop returns false: the opposite
// of Filter. A nil drop drops the values PHP reads as true.
func (c Collection[K, V]) Reject(drop func(v V, k K) bool) Collection[K, V] {
	if drop == nil {
		drop = truthy[K, V]
	}
	return c.Filter(func(v V, k K) bool { return !drop(v, k) })
}

func truthy[K comparable, V any](v V, _ K) bool { return cakehash.Bool(v) }

// Unique returns the elements whose identity has not been seen before,
// keeping the first of each. The identity is what by returns, or the
// value itself when by is nil; identities are compared as PHP's ===
// compares them (see [Collection.Contains]).
func (c Collection[K, V]) Unique(by func(v V, k K) any) Collection[K, V] {
	if by == nil {
		by = func(v V, _ K) any { return v }
	}
	return lazy(func(yield func(K, V) bool) {
		var seen identitySet
		for k, v := range c.All() {
			if seen.add(by(v, k)) && !yield(k, v) {
				return
			}
		}
	})
}

// Every reports whether pass returns true for every element. It stops at
// the first element that fails; an empty collection passes.
func (c Collection[K, V]) Every(pass func(v V, k K) bool) bool {
	for k, v := range c.All() {
		if !pass(v, k) {
			return false
		}
	}
	return true
}

// Some reports whether pass returns true for at least one element. It
// stops at the first element that passes (CakePHP's some and any).
func (c Collection[K, V]) Some(pass func(v V, k K) bool) bool {
	for k, v := range c.All() {
		if pass(v, k) {
			return true
		}
	}
	return false
}

// Contains reports whether value is one of the values, compared as PHP's
// === compares them: values of the same type that are equal, slices and
// maps with equal contents, the same pointer.
func (c Collection[K, V]) Contains(value V) bool {
	for _, v := range c.All() {
		if identical(v, value) {
			return true
		}
	}
	return false
}

// Map returns a collection of what fn returns for each element, with the
// same keys.
func Map[K comparable, V, U any](c Collection[K, V], fn func(v V, k K) U) Collection[K, U] {
	return Collection[K, U]{seq: func(yield func(K, U) bool) {
		for k, v := range c.All() {
			if !yield(k, fn(v, k)) {
				return
			}
		}
	}, size: c.size}
}

// Reduce folds the elements into one value: it starts from initial and
// replaces it with what fn returns for it and each element in turn.
func Reduce[K comparable, V, A any](c Collection[K, V], fn func(acc A, v V, k K) A, initial A) A {
	acc := initial
	for k, v := range c.All() {
		acc = fn(acc, v, k)
	}
	return acc
}

// Reduce folds the elements into one value starting from the first
// value, which fn does not see as an element (CakePHP's reduce without an
// initial value). An empty collection reduces to the zero value.
func (c Collection[K, V]) Reduce(fn func(acc, v V, k K) V) V {
	var acc V
	first := true
	for k, v := range c.All() {
		if first {
			acc, first = v, false
			continue
		}
		acc = fn(acc, v, k)
	}
	return acc
}

// Take returns the first n elements. It panics if n is negative.
func (c Collection[K, V]) Take(n int) Collection[K, V] {
	if n < 0 {
		panic("collection: Take requires a number that is not negative")
	}
	size := -1
	if c.size >= 0 {
		size = min(n, c.size)
	}
	return Collection[K, V]{seq: func(yield func(K, V) bool) {
		if n == 0 {
			return
		}
		i := 0
		for k, v := range c.All() {
			if !yield(k, v) {
				return
			}
			if i++; i == n {
				return
			}
		}
	}, size: size}
}

// Skip returns the elements after the first n. It panics if n is
// negative.
func (c Collection[K, V]) Skip(n int) Collection[K, V] {
	if n < 0 {
		panic("collection: Skip requires a number that is not negative")
	}
	size := -1
	if c.size >= 0 {
		size = max(0, c.size-n)
	}
	return Collection[K, V]{seq: func(yield func(K, V) bool) {
		i := 0
		for k, v := range c.All() {
			if i < n {
				i++
				continue
			}
			if !yield(k, v) {
				return
			}
		}
	}, size: size}
}

// First returns the first value; ok is false when the collection is
// empty. It reads one element.
func (c Collection[K, V]) First() (v V, ok bool) {
	for _, v := range c.All() {
		return v, true
	}
	return v, false
}

// Last returns the last value; ok is false when the collection is empty.
func (c Collection[K, V]) Last() (v V, ok bool) {
	for _, x := range c.All() {
		v, ok = x, true
	}
	return v, ok
}

// TakeLast returns the last n elements, in order, with their keys. It
// reads a collection whose size is unknown once, keeping n elements. It
// panics if n is less than 1.
func (c Collection[K, V]) TakeLast(n int) Collection[K, V] {
	if n < 1 {
		panic("collection: TakeLast requires a number greater than 0")
	}
	if c.size >= 0 {
		return c.Skip(max(0, c.size-n))
	}
	return lazy(func(yield func(K, V) bool) {
		keys := make([]K, 0, min(n, chunkCap))
		values := make([]V, 0, min(n, chunkCap))
		next := 0
		for k, v := range c.All() {
			if len(keys) < n {
				keys = append(keys, k)
				values = append(values, v)
				continue
			}
			keys[next], values[next] = k, v
			next = (next + 1) % n
		}
		for i := range keys {
			j := (next + i) % len(keys)
			if !yield(keys[j], values[j]) {
				return
			}
		}
	})
}

// Append returns the elements followed by those of other. Keys are kept,
// so they may repeat.
func (c Collection[K, V]) Append(other Collection[K, V]) Collection[K, V] {
	size := -1
	if c.size >= 0 && other.size >= 0 {
		size = c.size + other.size
	}
	return Collection[K, V]{seq: func(yield func(K, V) bool) {
		for k, v := range c.All() {
			if !yield(k, v) {
				return
			}
		}
		for k, v := range other.All() {
			if !yield(k, v) {
				return
			}
		}
	}, size: size}
}

// AppendItem returns the elements followed by value under key.
func (c Collection[K, V]) AppendItem(value V, key K) Collection[K, V] {
	return c.Append(one(key, value))
}

// Prepend returns the elements of other followed by these.
func (c Collection[K, V]) Prepend(other Collection[K, V]) Collection[K, V] {
	return other.Append(c)
}

// PrependItem returns value under key followed by the elements.
func (c Collection[K, V]) PrependItem(value V, key K) Collection[K, V] {
	return one(key, value).Append(c)
}

func one[K comparable, V any](key K, value V) Collection[K, V] {
	return Collection[K, V]{seq: func(yield func(K, V) bool) { yield(key, value) }, size: 1}
}

// StopWhen returns the elements before the first one for which stop
// returns true.
func (c Collection[K, V]) StopWhen(stop func(v V, k K) bool) Collection[K, V] {
	return lazy(func(yield func(K, V) bool) {
		for k, v := range c.All() {
			if stop(v, k) || !yield(k, v) {
				return
			}
		}
	})
}

// Through returns what fn returns for the collection, so that a step
// written as a function joins the chain.
func (c Collection[K, V]) Through(fn func(Collection[K, V]) Collection[K, V]) Collection[K, V] {
	return fn(c)
}

// When returns what fn returns for the collection when cond is true, and
// the collection itself otherwise.
func (c Collection[K, V]) When(cond bool, fn func(Collection[K, V]) Collection[K, V]) Collection[K, V] {
	if cond {
		return fn(c)
	}
	return c
}

// Unless returns what fn returns for the collection when cond is false,
// and the collection itself otherwise.
func (c Collection[K, V]) Unless(cond bool, fn func(Collection[K, V]) Collection[K, V]) Collection[K, V] {
	return c.When(!cond, fn)
}

// Implode joins the values with glue, each written as PHP's (string)
// cast writes it (nil and false as "", true as "1", numbers in PHP's
// notation).
func (c Collection[K, V]) Implode(glue string) string {
	var b strings.Builder
	first := true
	for _, v := range c.All() {
		if !first {
			b.WriteString(glue)
		}
		first = false
		b.WriteString(cakehash.String(v))
	}
	return b.String()
}

// Unfold returns the elements of each value that is itself a sequence
// (a slice or array other than bytes, a map, a cakehash.Container, a
// Collection), one level deep, keyed 0, 1, 2, ... Other values are
// left out. Typed code uses [UnfoldFunc].
func (c Collection[K, V]) Unfold() Collection[int, any] {
	return UnfoldFunc(c, func(v V, _ K) iter.Seq[any] { return elements(v) })
}

// UnfoldFunc returns the values of the sequences fn returns for each
// element, in order, keyed 0, 1, 2, ... (CakePHP keys them by their
// position inside each sequence; its toArray renumbers them).
func UnfoldFunc[K comparable, V, U any](c Collection[K, V], fn func(v V, k K) iter.Seq[U]) Collection[int, U] {
	return FromSeq(func(yield func(U) bool) {
		for k, v := range c.All() {
			for u := range fn(v, k) {
				if !yield(u) {
					return
				}
			}
		}
	})
}

// elements yields the values of v when it is a sequence, else nothing.
func elements(v any) iter.Seq[any] {
	return func(yield func(any) bool) {
		seq, ok := iterable(v)
		if !ok {
			return
		}
		for _, x := range seq {
			if !yield(x) {
				return
			}
		}
	}
}

// iterable returns the pairs of v and true when v is something PHP's
// is_iterable accepts: a Collection, a cakehash.Container, a slice or
// array (not bytes) or a map with string or integer keys.
func iterable(v any) (iter.Seq2[any, any], bool) {
	if c, ok := v.(anyCollection); ok {
		return c.anyItems(), true
	}
	if !cakehash.IsContainer(v) {
		return nil, false
	}
	return func(yield func(any, any) bool) {
		for k, x := range cakehash.Each(v) {
			if !yield(k, x) {
				return
			}
		}
	}, true
}

// identical is PHP's ===: values of the same dynamic type that are ==,
// or deeply equal when the type cannot be compared with == (slices,
// maps; PHP compares arrays by value).
func identical(a, b any) bool {
	ra, rb := reflect.ValueOf(a), reflect.ValueOf(b)
	if !ra.IsValid() || !rb.IsValid() {
		return ra.IsValid() == rb.IsValid()
	}
	if ra.Type() != rb.Type() {
		return false
	}
	if ra.Comparable() && rb.Comparable() {
		return ra.Equal(rb)
	}
	return reflect.DeepEqual(a, b)
}

// identitySet holds values for Unique: a map for those Go can hash, a
// list compared with identical for the others.
type identitySet struct {
	hashed map[any]struct{}
	others []any
}

// add records v and reports whether it was not there before.
func (s *identitySet) add(v any) bool {
	if rv := reflect.ValueOf(v); !rv.IsValid() || rv.Comparable() {
		if _, ok := s.hashed[v]; ok {
			return false
		}
		if s.hashed == nil {
			s.hashed = map[any]struct{}{}
		}
		s.hashed[v] = struct{}{}
		return true
	}
	for _, o := range s.others {
		if identical(o, v) {
			return false
		}
	}
	s.others = append(s.others, v)
	return true
}
