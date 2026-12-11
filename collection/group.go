package collection

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
)

// The errors GroupBy, IndexBy, CountBy and Combine return when the
// function they were given returns nil for an element (CakePHP's
// InvalidArgumentException). A path that does not reach a value reads as
// nil, so these usually mean a mistyped path.
var (
	ErrNilGroup = errors.New("collection: cannot group by a path that does not exist or contains a nil value; use a function that returns a default value for that path")
	ErrNilIndex = errors.New("collection: cannot index by a path that does not exist or contains a nil value; use a function that returns a default value for that path")
)

// orderedMap is a PHP array being built: keys keep the position of their
// first assignment.
type orderedMap[K comparable, V any] struct {
	keys   []K
	values map[K]V
}

func newOrderedMap[K comparable, V any]() *orderedMap[K, V] {
	return &orderedMap[K, V]{values: map[K]V{}}
}

// set assigns v to k, as $array[$k] = $v.
func (o *orderedMap[K, V]) set(k K, v V) {
	if _, ok := o.values[k]; !ok {
		o.keys = append(o.keys, k)
	}
	o.values[k] = v
}

// add assigns v to k unless k is there, as $array += [$k => $v].
func (o *orderedMap[K, V]) add(k K, v V) {
	if _, ok := o.values[k]; !ok {
		o.keys = append(o.keys, k)
		o.values[k] = v
	}
}

// collection returns the entries in key order, re-readable.
func (o *orderedMap[K, V]) collection() Collection[K, V] {
	return Collection[K, V]{seq: func(yield func(K, V) bool) {
		for _, k := range o.keys {
			if !yield(k, o.values[k]) {
				return
			}
		}
	}, size: len(o.keys), stored: true}
}

// checkKey returns err for a nil key and an error for a key that cannot
// be a map key (a slice or map held in an interface), which would make
// Go panic.
func checkKey(key any, err error) error {
	if key == nil {
		return err
	}
	if !reflect.ValueOf(key).Comparable() {
		return fmt.Errorf("collection: a %T cannot be a key", key)
	}
	return nil
}

// GroupBy reads the collection and returns its values in groups, keyed
// by what by returns for them, in the order each group first appears.
// The values keep their order and are keyed 0, 1, ... within a group.
// Each yielded group slice is a fresh copy so mutating it does not affect
// subsequent reads. It returns ErrNilGroup if by returns nil for an element.
//
// A Go enum (a defined type with constants) is a key as it is; CakePHP's
// reading of a PHP enum's value or name has no counterpart to port.
func GroupBy[K comparable, V any, G comparable](c Collection[K, V], by func(v V) G) (Collection[G, []V], error) {
	groups := newOrderedMap[G, []V]()
	for _, v := range c.All() {
		g := by(v)
		if err := checkKey(any(g), ErrNilGroup); err != nil {
			return Collection[G, []V]{}, err
		}
		groups.set(g, append(groups.values[g], v))
	}
	return Collection[G, []V]{seq: func(yield func(G, []V) bool) {
		for _, k := range groups.keys {
			if !yield(k, slices.Clone(groups.values[k])) {
				return
			}
		}
	}, size: len(groups.keys), stored: true}, nil
}

// GroupByWithKeys is GroupBy keeping the keys of the values within each
// group (CakePHP's groupBy with $preserveKeys). When a key repeats within
// a group, its last value wins.
func GroupByWithKeys[K comparable, V any, G comparable](c Collection[K, V], by func(v V) G) (Collection[G, Collection[K, V]], error) {
	groups := newOrderedMap[G, *orderedMap[K, V]]()
	for k, v := range c.All() {
		g := by(v)
		if err := checkKey(any(g), ErrNilGroup); err != nil {
			return Collection[G, Collection[K, V]]{}, err
		}
		group, ok := groups.values[g]
		if !ok {
			group = newOrderedMap[K, V]()
			groups.set(g, group)
		}
		group.set(k, v)
	}
	return Map(groups.collection(), func(group *orderedMap[K, V], _ G) Collection[K, V] {
		return group.collection()
	}).Compile(), nil
}

// IndexBy reads the collection and returns its values keyed by what by
// returns for them. When two values get the same key, the last one wins,
// at the position of the first. Stored slice or map values are shared
// across reads and must be treated as read-only. It returns ErrNilIndex
// if by returns nil for an element.
func IndexBy[K comparable, V any, I comparable](c Collection[K, V], by func(v V) I) (Collection[I, V], error) {
	index := newOrderedMap[I, V]()
	for _, v := range c.All() {
		i := by(v)
		if err := checkKey(any(i), ErrNilIndex); err != nil {
			return Collection[I, V]{}, err
		}
		index.set(i, v)
	}
	return index.collection(), nil
}

// CountBy reads the collection and returns how many values fall in each
// group, keyed by what by returns for them, in the order each group first
// appears. It returns ErrNilGroup if by returns nil for an element
// (CakePHP counts those under "").
func CountBy[K comparable, V any, G comparable](c Collection[K, V], by func(v V) G) (Collection[G, int], error) {
	counts := newOrderedMap[G, int]()
	for _, v := range c.All() {
		g := by(v)
		if err := checkKey(any(g), ErrNilGroup); err != nil {
			return Collection[G, int]{}, err
		}
		counts.set(g, counts.values[g]+1)
	}
	return counts.collection(), nil
}

// Combine reads the collection and returns a collection with the key and
// the value that key and value return for each element. When two
// elements give the same key, the last value wins, at the position of
// the first. It returns ErrNilIndex if key returns nil.
func Combine[K comparable, V any, CK comparable, CV any](c Collection[K, V], key func(v V, k K) CK, value func(v V, k K) CV) (Collection[CK, CV], error) {
	out := newOrderedMap[CK, CV]()
	for k, v := range c.All() {
		ck := key(v, k)
		if err := checkKey(any(ck), ErrNilIndex); err != nil {
			return Collection[CK, CV]{}, err
		}
		out.set(ck, value(v, k))
	}
	return out.collection(), nil
}

// CombineGroups is Combine with a group: it returns, for each group that
// group returns, in the order the groups first appear, the keys and
// values key and value return for the elements of the group. Within a
// group the first value for a key wins. key and value receive the
// element's group, not its key, as CakePHP passes them. It returns
// ErrNilGroup if group returns nil and ErrNilIndex if key does.
func CombineGroups[K comparable, V any, G, CK comparable, CV any](c Collection[K, V], key func(v V, g G) CK, value func(v V, g G) CV, group func(v V, k K) G) (Collection[G, Collection[CK, CV]], error) {
	groups := newOrderedMap[G, *orderedMap[CK, CV]]()
	for k, v := range c.All() {
		g := group(v, k)
		if err := checkKey(any(g), ErrNilGroup); err != nil {
			return Collection[G, Collection[CK, CV]]{}, err
		}
		ck := key(v, g)
		if err := checkKey(any(ck), ErrNilIndex); err != nil {
			return Collection[G, Collection[CK, CV]]{}, err
		}
		members, ok := groups.values[g]
		if !ok {
			members = newOrderedMap[CK, CV]()
			groups.set(g, members)
		}
		members.add(ck, value(v, g))
	}
	return Map(groups.collection(), func(members *orderedMap[CK, CV], _ G) Collection[CK, CV] {
		return members.collection()
	}).Compile(), nil
}

// Shuffle reads the collection now and returns its values in a random
// order, keyed 0, 1, 2, ... The result keeps that order however often it
// is read. The randomness is not fit for secrets.
func (c Collection[K, V]) Shuffle() Collection[int, V] {
	items := c.ToList()
	rand.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] }) //nolint:gosec // an order for display or sampling, as PHP's shuffle; not a secret
	return New(items)
}

// Sample returns up to n values of the collection chosen at random, in a
// random order, keyed 0, 1, 2, ... It reads the collection now and panics
// if n is negative.
func (c Collection[K, V]) Sample(n int) Collection[int, V] {
	return c.Shuffle().Take(n)
}

// Chunk returns the values in slices of n, the last one shorter when
// they do not divide evenly. Each slice is keyed by the key of its first
// value. It panics if n is less than 1. It is a function because a method
// of Collection[K, V] cannot return a collection of []V.
func Chunk[K comparable, V any](c Collection[K, V], n int) Collection[K, []V] {
	if n < 1 {
		panic("collection: Chunk requires a size of at least 1")
	}
	return Collection[K, []V]{seq: func(yield func(K, []V) bool) {
		var first K
		var chunk []V
		for k, v := range c.All() {
			if len(chunk) == 0 {
				first, chunk = k, make([]V, 0, min(n, chunkCap))
			}
			chunk = append(chunk, v)
			if len(chunk) == n {
				if !yield(first, chunk) {
					return
				}
				chunk = nil
			}
		}
		if len(chunk) > 0 {
			yield(first, chunk)
		}
	}, size: chunks(c.size, n)}
}

// ChunkWithKeys is Chunk keeping the keys of the values: each chunk is a
// collection of up to n elements. When a key repeats within a chunk, its
// last value wins. (CakePHP's chunkWithKeys without keys is Chunk.) It is
// a function because a method of Collection[K, V] cannot return a
// collection of Collection[K, V].
func ChunkWithKeys[K comparable, V any](c Collection[K, V], n int) Collection[K, Collection[K, V]] {
	if n < 1 {
		panic("collection: ChunkWithKeys requires a size of at least 1")
	}
	return Collection[K, Collection[K, V]]{seq: func(yield func(K, Collection[K, V]) bool) {
		var first K
		var chunk *orderedMap[K, V]
		read := 0
		for k, v := range c.All() {
			if read == 0 {
				first, chunk = k, newOrderedMap[K, V]()
			}
			chunk.set(k, v)
			read++
			if read == n {
				if !yield(first, chunk.collection()) {
					return
				}
				read = 0
			}
		}
		if read > 0 {
			yield(first, chunk.collection())
		}
	}, size: chunks(c.size, n)}
}

// chunks is the number of chunks of n in size elements, -1 when size is
// not known.
func chunks(size, n int) int {
	if size < 0 {
		return -1
	}
	if size%n == 0 {
		return size / n
	}
	return size/n + 1
}

// chunkCap is the most room Chunk and TakeLast reserve up front: a size
// may come from input, and the slices grow as values arrive.
const chunkCap = 64
