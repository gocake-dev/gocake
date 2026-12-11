package collection

import (
	"errors"
	"fmt"
	"reflect"
)

// ErrNoReducer is returned by MapReduce when the mapper emitted
// intermediate values and there is no reducer to read them.
var ErrNoReducer = errors.New("collection: no reducer function was provided")

// ErrIntermediateInReduce is returned by MapReduce when the reducer emits
// an intermediate value: a bucket it opens would never be reduced.
var ErrIntermediateInReduce = errors.New("collection: the reducer emitted an intermediate value")

// emitter phases.
const (
	mapping = iota
	reducing
	finished
)

// Emitter collects what the mapper and the reducer of [MapReduce] emit:
// intermediate values in buckets of type B, and results of type O.
type Emitter[B comparable, I, O any] struct {
	buckets *orderedMap[B, *orderedMap[any, I]]
	next    map[B]int
	result  *orderedMap[any, O]
	counter int
	err     error
	phase   int
}

// EmitIntermediate adds value to bucket, after the values already there.
// Its key within the bucket is the next integer, as PHP's $array[] gives.
func (e *Emitter[B, I, O]) EmitIntermediate(value I, bucket B) {
	if e.phase != mapping || !e.usable(bucket) {
		// Not stored: EmitIntermediateKey reports why (or panics after
		// the run). e.next cannot be indexed by an unhashable bucket.
		e.EmitIntermediateKey(value, bucket, 0)
		return
	}
	e.EmitIntermediateKey(value, bucket, e.next[bucket])
}

// EmitIntermediateKey stores value in bucket under key, replacing a value
// stored there under the same key.
func (e *Emitter[B, I, O]) EmitIntermediateKey(value I, bucket B, key any) {
	e.live()
	if e.phase == reducing {
		if e.err == nil {
			e.err = ErrIntermediateInReduce
		}
		return
	}
	if !e.usable(bucket) || !e.usable(key) {
		return
	}
	list, ok := e.buckets.values[bucket]
	if !ok {
		list = newOrderedMap[any, I]()
		e.buckets.set(bucket, list)
	}
	list.set(key, value)
	if n, ok := key.(int); ok && n >= e.next[bucket] {
		e.next[bucket] = n + 1
	}
}

// Emit adds value to the result, keyed by the number of values emitted
// before it.
func (e *Emitter[B, I, O]) Emit(value O) {
	e.EmitKey(value, e.counter)
}

// EmitKey adds value to the result under key, replacing a value emitted
// under the same key (in its place). It counts as an emitted value for
// the keys Emit gives.
func (e *Emitter[B, I, O]) EmitKey(value O, key any) {
	e.live()
	e.counter++
	if e.usable(key) {
		e.result.set(key, value)
	}
}

// live panics when the emitter is used after its MapReduce returned: the
// result is final, so a late emit is a bug in the caller (an emitter kept
// by a mapper or reducer).
func (e *Emitter[B, I, O]) live() {
	if e.phase == finished {
		panic("collection: Emitter used after its MapReduce returned")
	}
}

// usable records an error for a key Go cannot hash.
func (e *Emitter[B, I, O]) usable(key any) bool {
	if rv := reflect.ValueOf(key); rv.IsValid() && !rv.Comparable() {
		if e.err == nil {
			e.err = fmt.Errorf("collection: a %T cannot be a key", key)
		}
		return false
	}
	return true
}

// MapReduce reads the collection now and runs a map-reduce over it.
// mapper is called with each element; it emits intermediate values into
// buckets, or final results directly. Then reducer is called with the
// values of each bucket, keyed as they were emitted, in the order the
// buckets were first used; it emits final results. The result holds what
// was emitted, in order.
//
// reducer may be nil when the mapper emits only final results; it returns
// ErrNoReducer if the mapper emitted intermediate values anyway,
// ErrIntermediateInReduce if the reducer emits an intermediate value, and
// an error if a key or bucket is a value Go cannot hash. The emitter
// belongs to this call: using it after MapReduce returns panics, so the
// result never changes afterwards.
func MapReduce[K comparable, V any, B comparable, I, O any](
	c Collection[K, V],
	mapper func(v V, k K, e *Emitter[B, I, O]),
	reducer func(values Collection[any, I], bucket B, e *Emitter[B, I, O]),
) (Collection[any, O], error) {
	e := &Emitter[B, I, O]{
		buckets: newOrderedMap[B, *orderedMap[any, I]](),
		next:    map[B]int{},
		result:  newOrderedMap[any, O](),
	}
	for k, v := range c.All() {
		mapper(v, k, e)
	}
	if e.err == nil && len(e.buckets.keys) > 0 {
		if reducer == nil {
			return Collection[any, O]{}, ErrNoReducer
		}
		e.phase = reducing
		for _, b := range e.buckets.keys {
			reducer(e.buckets.values[b].collection(), b, e)
		}
	}
	e.phase = finished
	if e.err != nil {
		return Collection[any, O]{}, e.err
	}
	return e.result.collection(), nil
}
