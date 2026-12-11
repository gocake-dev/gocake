// Package collection works with sequences of keyed values in a chain of
// small steps, as CakePHP's Cake\Collection does for arrays and iterators.
//
// A [Collection] wraps an iter.Seq2 of keys and values. Steps that keep
// the key and value types (Filter, Take, Append, ...) are methods; steps
// that change a type ([Map], [Reduce], [UnfoldFunc], ...) are functions,
// because Go methods cannot have type parameters of their own.
//
// Collections are lazy: a step does nothing until the collection is
// iterated, and a collection is iterated again, from its source, each
// time it is read. A source that can be read only once (a generator,
// a database cursor) is read once; [Collection.Buffered] and
// [Collection.Compile] keep what was read so that it can be read again.
//
// CakePHP accepts a callback or a property path wherever it reads a value
// out of an element. gocake takes a function; [Path] turns a CakePHP path
// ("author.name", "comments.{*}.id") into one.
package collection

import (
	"cmp"
	"fmt"
	"iter"
	"reflect"
	"slices"
)

// Collection is a sequence of key-value pairs. The zero Collection is
// empty. A Collection is a small value: copying it copies a reference to
// its source, not the elements.
type Collection[K comparable, V any] struct {
	seq iter.Seq2[K, V]
	// size is the number of elements when it is known without iterating
	// (a slice, a map, a compiled collection), else -1. It stands for
	// PHP's Countable, which lets Last and TakeLast skip to the end.
	size int
	// stored is true when seq reads values held in memory (a slice, a
	// map, a compiled collection), so reading it again is free of side
	// effects: PHP's innerIsArray. DebugInfo lists only such collections.
	stored bool
}

// New returns a collection of the values of items, keyed by their indexes.
// The slice is not copied: the collection reads it as it is when it is
// iterated.
func New[V any](items []V) Collection[int, V] {
	return Collection[int, V]{seq: slices.All(items), size: len(items), stored: true}
}

// FromMap returns a collection of the entries of m in ascending key
// order (a Go map has no order of its own). The map is read when the
// collection is iterated, so its size is not known up front: Count and
// TakeLast read the map as iteration does, and agree with it after the
// map changes.
func FromMap[M ~map[K]V, K cmp.Ordered, V any](m M) Collection[K, V] {
	return Collection[K, V]{seq: func(yield func(K, V) bool) {
		keys := make([]K, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if !yield(k, m[k]) {
				return
			}
		}
	}, size: -1, stored: true}
}

// FromSeq returns a collection of the values of seq, keyed 0, 1, 2, ...
func FromSeq[V any](seq iter.Seq[V]) Collection[int, V] {
	return Collection[int, V]{seq: func(yield func(int, V) bool) {
		i := 0
		for v := range seq {
			if !yield(i, v) {
				return
			}
			i++
		}
	}, size: -1}
}

// FromSeq2 returns a collection of the pairs of seq, with their keys.
func FromSeq2[K comparable, V any](seq iter.Seq2[K, V]) Collection[K, V] {
	return Collection[K, V]{seq: seq, size: -1}
}

// lazy wraps seq as a collection whose size is unknown.
func lazy[K comparable, V any](seq iter.Seq2[K, V]) Collection[K, V] {
	return Collection[K, V]{seq: seq, size: -1}
}

// All yields the keys and values of the collection, for range loops.
func (c Collection[K, V]) All() iter.Seq2[K, V] {
	if c.seq == nil {
		return func(func(K, V) bool) {}
	}
	return c.seq
}

// anyItems lets dynamic code (Path's {*}, Unfold) read a collection of
// any type parameters held in an interface.
func (c Collection[K, V]) anyItems() iter.Seq2[any, any] {
	return func(yield func(any, any) bool) {
		for k, v := range c.All() {
			if !yield(k, v) {
				return
			}
		}
	}
}

// anyCollection is implemented by every Collection type.
type anyCollection interface {
	anyItems() iter.Seq2[any, any]
}

// ToMap returns the elements as a map. When keys repeat (after Append,
// say), the last value for a key wins, as in PHP's toArray. For a
// Collection with an interface key type (such as any) that may hold
// unhashable values (slices, maps), use [Collection.TryToMap].
func (c Collection[K, V]) ToMap() map[K]V {
	m := map[K]V{}
	for k, v := range c.All() {
		m[k] = v
	}
	return m
}

// TryToMap is [Collection.ToMap] returning an error instead of panicking if
// an interface key (such as any) holds an unhashable value (a slice, map,
// or func).
func (c Collection[K, V]) TryToMap() (map[K]V, error) {
	m := map[K]V{}
	for k, v := range c.All() {
		if err := checkHashableKey(any(k)); err != nil {
			return nil, err
		}
		m[k] = v
	}
	return m, nil
}

func checkHashableKey(key any) error {
	if key == nil {
		return nil
	}
	if !reflect.ValueOf(key).Comparable() {
		return fmt.Errorf("collection: a %T cannot be a key", key)
	}
	return nil
}

// ToList returns the values in order, without their keys.
func (c Collection[K, V]) ToList() []V {
	var list []V
	if c.size > 0 {
		list = make([]V, 0, c.size)
	}
	for _, v := range c.All() {
		list = append(list, v)
	}
	if list == nil {
		list = []V{}
	}
	return list
}

// Count returns the number of elements, iterating the collection unless
// its size is known. Repeated keys count each time.
func (c Collection[K, V]) Count() int {
	if c.size >= 0 {
		return c.size
	}
	n := 0
	for range c.All() {
		n++
	}
	return n
}

// CountKeys returns the number of distinct keys: the length of ToMap.
func (c Collection[K, V]) CountKeys() int {
	return len(c.ToMap())
}

// IsEmpty reports whether the collection has no elements. It reads at
// most one element.
func (c Collection[K, V]) IsEmpty() bool {
	if c.size >= 0 {
		return c.size == 0
	}
	for range c.All() {
		return false
	}
	return true
}

// Keys returns a collection of the keys, in order.
func (c Collection[K, V]) Keys() Collection[int, K] {
	return FromSeq(func(yield func(K) bool) {
		for k := range c.All() {
			if !yield(k) {
				return
			}
		}
	}).withSize(c.size)
}

// Values returns a collection of the values keyed 0, 1, 2, ...
func (c Collection[K, V]) Values() Collection[int, V] {
	return FromSeq(func(yield func(V) bool) {
		for _, v := range c.All() {
			if !yield(v) {
				return
			}
		}
	}).withSize(c.size)
}

func (c Collection[K, V]) withSize(n int) Collection[K, V] {
	c.size = n
	return c
}

// Compile reads the collection once and returns a collection of what it
// read, which can be iterated any number of times without running the
// steps before it again. Keys that repeat keep the position of their
// first occurrence and the last value, as in PHP's toArray. Stored slice
// or map values are handed out directly on each read and must be treated
// as read-only. For a Collection whose interface key type (any) may hold
// unhashable values, use [Collection.TryCompile].
func (c Collection[K, V]) Compile() Collection[K, V] {
	compiled := newOrderedMap[K, V]()
	for k, v := range c.All() {
		compiled.set(k, v)
	}
	return compiled.collection()
}

// TryCompile is [Collection.Compile] returning an error instead of panicking
// if an interface key (such as any) holds an unhashable value.
func (c Collection[K, V]) TryCompile() (Collection[K, V], error) {
	compiled := newOrderedMap[K, V]()
	for k, v := range c.All() {
		if err := checkHashableKey(any(k)); err != nil {
			return Collection[K, V]{}, err
		}
		compiled.set(k, v)
	}
	return compiled.collection(), nil
}
