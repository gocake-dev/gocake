package collection

import (
	"iter"
	"runtime"
	"sync"
)

// Buffer is a collection that keeps every element it reads from its
// source, made by [Collection.Buffered]. It is a [Collection] (the
// embedded field; pass b.Collection to the functions of this package)
// with a Close method that releases a source read only in part.
type Buffer[K comparable, V any] struct {
	Collection[K, V]
	buf *buffer[K, V]
}

// Close stops reading the source: a source that was not read to the end
// is stopped now, so that its deferred cleanup (closing a cursor, say)
// runs. The elements read before Close stay readable; a read past them
// ends there. Close may be called more than once and from any goroutine.
func (b Buffer[K, V]) Close() {
	if b.buf != nil {
		b.buf.close()
	}
}

// Buffered returns a collection that keeps every element it reads from
// this one, so that iterating it again replays them instead of reading
// the source again. A source that can be read only once (a generator, a
// cursor) can then be read any number of times. An iteration that stops
// early leaves the source where it stopped; the next one replays what was
// read and carries on from there. Close the buffer when it may not have
// been read to the end and its source holds a resource. A Buffer may be
// iterated from several goroutines at once.
//
// A panic in the source reaches the read that caused it, and every later
// read that goes past the elements read before it panics with the same
// value: the buffer is not silently shorter than its source.
func (c Collection[K, V]) Buffered() Buffer[K, V] {
	b := &buffer[K, V]{src: c.All()}
	return Buffer[K, V]{Collection: lazy(b.all), buf: b}
}

type buffer[K comparable, V any] struct {
	mu      sync.Mutex
	src     iter.Seq2[K, V]
	keys    []K
	values  []V
	next    func() (K, V, bool)
	stop    func()
	started bool
	done    bool
	// failed holds what the source panicked with, re-raised by every
	// read past the buffered elements (never nil once set: since Go
	// 1.21 a recovered panic value is not nil).
	failed any
}

// at returns the element at position i, reading the source up to it.
func (b *buffer[K, V]) at(i int) (k K, v V, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if i < len(b.keys) {
		return b.keys[i], b.values[i], true
	}
	if b.failed != nil {
		panic(b.failed)
	}
	if b.done {
		return k, v, false
	}
	if !b.started {
		b.started = true
		b.next, b.stop = iter.Pull2(b.src)
		// A buffer dropped before its source was read to the end and
		// without Close releases the source when it is collected.
		runtime.AddCleanup(b, func(stop func()) { stop() }, b.stop)
	}
	k, v, ok = b.pull()
	if !ok {
		b.done = true
		b.stop()
		return k, v, false
	}
	b.keys = append(b.keys, k)
	b.values = append(b.values, v)
	return k, v, true
}

// pull reads the next element, recording a panic of the source before
// passing it on. Called with mu held.
func (b *buffer[K, V]) pull() (K, V, bool) {
	defer func() {
		if r := recover(); r != nil {
			b.failed = r
			b.done = true
			b.stop()
			panic(r)
		}
	}()
	return b.next()
}

func (b *buffer[K, V]) close() {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.done {
		return
	}
	b.done = true
	if b.started {
		b.stop()
	}
}

func (b *buffer[K, V]) all(yield func(K, V) bool) {
	for i := 0; ; i++ {
		k, v, ok := b.at(i)
		if !ok || !yield(k, v) {
			return
		}
	}
}
