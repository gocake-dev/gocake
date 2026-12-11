package cakehttp

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"sync"

	"github.com/gocake-dev/gocake/core"
)

// ErrMiddlewareNotFound is returned when a named middleware cannot be resolved
// or a target class/name is not present in InsertBefore.
var ErrMiddlewareNotFound = errors.New("middleware not found")

// ErrQueueOutOfBounds is returned by MiddlewareQueue.Seek, Current, or Get
// when the requested position is outside the queue bounds.
var ErrQueueOutOfBounds = errors.New("middleware queue position out of bounds")

// Handler handles a request and returns a response, PSR-15's
// RequestHandlerInterface. An error is turned into an error page by the
// error handling middleware or, failing that, by the Server.
type Handler interface {
	Handle(req *ServerRequest) (*Response, error)
}

// HandlerFunc adapts a function to Handler.
type HandlerFunc func(req *ServerRequest) (*Response, error)

// Handle calls f.
func (f HandlerFunc) Handle(req *ServerRequest) (*Response, error) { return f(req) }

// Middleware processes a request on its way to the handler and the response
// on its way back, PSR-15's MiddlewareInterface. It calls next.Handle to go
// on, or returns a response of its own to stop. A middleware serves
// requests concurrently, so it must not keep per-request state in itself.
type Middleware interface {
	Process(req *ServerRequest, next Handler) (*Response, error)
}

// MiddlewareFunc adapts a function to Middleware, as CakePHP accepts a
// Closure.
type MiddlewareFunc func(req *ServerRequest, next Handler) (*Response, error)

// Process calls f.
func (f MiddlewareFunc) Process(req *ServerRequest, next Handler) (*Response, error) {
	return f(req, next)
}

var (
	middlewareRegistryMu sync.RWMutex
	middlewareRegistry   = map[string]func() Middleware{}
)

// RegisterMiddlewareFactory registers a named middleware constructor for
// string-based resolution in MiddlewareQueue (mirroring CakePHP's App::className).
func RegisterMiddlewareFactory(name string, factory func() Middleware) {
	middlewareRegistryMu.Lock()
	defer middlewareRegistryMu.Unlock()
	if factory == nil {
		delete(middlewareRegistry, name)
		return
	}
	middlewareRegistry[name] = factory
}

type queueEntry struct {
	name string
	mw   Middleware
}

// MiddlewareQueue is the ordered list of middleware a request passes
// through, CakePHP's MiddlewareQueue. The application fills it once at
// start-up.
type MiddlewareQueue struct {
	entries   []queueEntry
	position  int
	container *core.Container
}

// NewMiddlewareQueue returns a queue holding middleware, in order.
func NewMiddlewareQueue(middleware ...Middleware) *MiddlewareQueue {
	q := &MiddlewareQueue{}
	q.Add(middleware...)
	return q
}

// NewMiddlewareQueueWithContainer returns a queue backed by container for
// resolving named middleware entries (CakePHP's MiddlewareQueue::__construct($middleware, $container)).
func NewMiddlewareQueueWithContainer(container *core.Container, middleware ...Middleware) *MiddlewareQueue {
	q := &MiddlewareQueue{container: container}
	q.Add(middleware...)
	return q
}

// Add appends middleware to the end of the queue.
func (q *MiddlewareQueue) Add(middleware ...Middleware) *MiddlewareQueue {
	for _, m := range middleware {
		q.entries = append(q.entries, queueEntry{mw: m})
	}
	return q
}

// Push is an alias for Add, porting MiddlewareQueue::push.
func (q *MiddlewareQueue) Push(middleware ...Middleware) *MiddlewareQueue {
	return q.Add(middleware...)
}

// AddNamed appends one or more middleware names to be resolved lazily via the
// queue's DI container or registered middleware factories.
func (q *MiddlewareQueue) AddNamed(names ...string) *MiddlewareQueue {
	for _, n := range names {
		q.entries = append(q.entries, queueEntry{name: n})
	}
	return q
}

// Prepend puts middleware at the start of the queue.
func (q *MiddlewareQueue) Prepend(middleware ...Middleware) *MiddlewareQueue {
	added := make([]queueEntry, len(middleware))
	for i, m := range middleware {
		added[i] = queueEntry{mw: m}
	}
	q.entries = append(added, q.entries...)
	return q
}

// PrependNamed puts one or more named middleware at the start of the queue.
func (q *MiddlewareQueue) PrependNamed(names ...string) *MiddlewareQueue {
	added := make([]queueEntry, len(names))
	for i, n := range names {
		added[i] = queueEntry{name: n}
	}
	q.entries = append(added, q.entries...)
	return q
}

// InsertAt inserts middleware at index (supporting negative indices from the
// end and out-of-bounds indices that append, matching PHP's array_splice).
func (q *MiddlewareQueue) InsertAt(index int, middleware Middleware) *MiddlewareQueue {
	return q.insertEntryAt(index, queueEntry{mw: middleware})
}

// InsertNamedAt inserts a named middleware at index.
func (q *MiddlewareQueue) InsertNamedAt(index int, name string) *MiddlewareQueue {
	return q.insertEntryAt(index, queueEntry{name: name})
}

func (q *MiddlewareQueue) insertEntryAt(index int, e queueEntry) *MiddlewareQueue {
	n := len(q.entries)
	if index < 0 {
		index = max(0, n+index)
	}
	if index >= n {
		q.entries = append(q.entries, e)
		return q
	}
	q.entries = append(q.entries, queueEntry{})
	copy(q.entries[index+1:], q.entries[index:])
	q.entries[index] = e
	return q
}

func (q *MiddlewareQueue) findIndex(target any) (int, string) {
	if name, ok := target.(string); ok {
		for i, e := range q.entries {
			if e.name != "" && e.name == name {
				return i, name
			}
			if e.mw != nil && middlewareTypeName(e.mw) == name {
				return i, name
			}
		}
		return -1, name
	}
	t := reflect.TypeOf(target)
	for i, e := range q.entries {
		if e.mw != nil && reflect.TypeOf(e.mw) == t {
			return i, fmt.Sprint(t)
		}
		if e.name != "" && t != nil && (e.name == t.String() || e.name == t.Elem().Name()) {
			return i, fmt.Sprint(t)
		}
	}
	return -1, fmt.Sprint(target)
}

func middlewareTypeName(m Middleware) string {
	t := reflect.TypeOf(m)
	if t == nil {
		return ""
	}
	if t.Kind() == reflect.Pointer {
		return t.Elem().Name()
	}
	return t.Name()
}

// InsertBefore inserts middleware immediately before the first entry matching
// target (either a string name/type name or a prototype value of the target
// middleware type). Returns an error wrapping ErrMiddlewareNotFound if no
// matching middleware exists.
func (q *MiddlewareQueue) InsertBefore(target any, middleware Middleware) error {
	idx, label := q.findIndex(target)
	if idx < 0 {
		return fmt.Errorf("%w: no middleware matching `%s` could be found", ErrMiddlewareNotFound, label)
	}
	q.insertEntryAt(idx, queueEntry{mw: middleware})
	return nil
}

// InsertAfter inserts middleware immediately after the first entry matching
// target, or appends it at the end if target is not found.
func (q *MiddlewareQueue) InsertAfter(target any, middleware Middleware) *MiddlewareQueue {
	idx, _ := q.findIndex(target)
	if idx < 0 {
		return q.Add(middleware)
	}
	return q.insertEntryAt(idx+1, queueEntry{mw: middleware})
}

func (q *MiddlewareQueue) resolveEntry(ctx context.Context, i int) (Middleware, error) {
	e := &q.entries[i]
	if e.mw != nil {
		return e.mw, nil
	}
	if q.container != nil && q.container.Has(e.name) {
		v, err := q.container.Get(ctx, e.name)
		if err != nil {
			return nil, fmt.Errorf("%w: middleware `%s` was not found: %w", ErrMiddlewareNotFound, e.name, err)
		}
		m, ok := v.(Middleware)
		if !ok {
			return nil, fmt.Errorf("%w: middleware `%s` does not implement Middleware", ErrMiddlewareNotFound, e.name)
		}
		e.mw = m
		return m, nil
	}
	middlewareRegistryMu.RLock()
	factory, ok := middlewareRegistry[e.name]
	middlewareRegistryMu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("%w: middleware `%s` was not found", ErrMiddlewareNotFound, e.name)
	}
	e.mw = factory()
	return e.mw, nil
}

// Get resolves and returns the middleware at index.
func (q *MiddlewareQueue) Get(index int) (Middleware, error) {
	if index < 0 || index >= len(q.entries) {
		return nil, fmt.Errorf("%w: invalid position (%d)", ErrQueueOutOfBounds, index)
	}
	return q.resolveEntry(context.Background(), index)
}

// Seek moves the iterator cursor to pos, returning ErrQueueOutOfBounds if invalid.
func (q *MiddlewareQueue) Seek(pos int) error {
	if pos < 0 || pos >= len(q.entries) {
		return fmt.Errorf("%w: invalid seek position (%d)", ErrQueueOutOfBounds, pos)
	}
	q.position = pos
	return nil
}

// Rewind resets the iterator cursor to 0.
func (q *MiddlewareQueue) Rewind() { q.position = 0 }

// Current returns the middleware at the current iterator position.
func (q *MiddlewareQueue) Current() (Middleware, error) {
	if q.position < 0 || q.position >= len(q.entries) {
		return nil, fmt.Errorf("%w: invalid current position (%d)", ErrQueueOutOfBounds, q.position)
	}
	return q.resolveEntry(context.Background(), q.position)
}

// Key returns the current iterator position.
func (q *MiddlewareQueue) Key() int { return q.position }

// Next advances the iterator position by one.
func (q *MiddlewareQueue) Next() { q.position++ }

// Valid reports whether the current iterator position refers to an entry.
func (q *MiddlewareQueue) Valid() bool { return q.position >= 0 && q.position < len(q.entries) }

// All returns the middleware in the order they run (skipping any unresolvable named entries).
func (q *MiddlewareQueue) All() []Middleware {
	out := make([]Middleware, 0, len(q.entries))
	for i := range q.entries {
		if m, err := q.resolveEntry(context.Background(), i); err == nil {
			out = append(out, m)
		}
	}
	return out
}

// Count returns the number of middleware in the queue.
func (q *MiddlewareQueue) Count() int { return len(q.entries) }

// Run passes req through the queue's middleware in order and then to
// fallback, CakePHP's Runner::run. With no fallback, a request that passes
// every middleware gets a 500 response saying so. Run does not change the
// queue, so one queue serves concurrent requests.
func (q *MiddlewareQueue) Run(req *ServerRequest, fallback Handler) (*Response, error) {
	ctx := context.Background()
	if req != nil {
		ctx = req.Context()
	}
	return q.RunContext(ctx, req, fallback)
}

// RunContext is like Run, using ctx when resolving named middleware from the container.
func (q *MiddlewareQueue) RunContext(ctx context.Context, req *ServerRequest, fallback Handler) (*Response, error) {
	queue := make([]Middleware, len(q.entries))
	for i := range q.entries {
		m, err := q.resolveEntry(ctx, i)
		if err != nil {
			return nil, err
		}
		queue[i] = m
	}
	return runner{queue: queue, fallback: fallback}.Handle(req)
}

// runner is one position in the queue; calling the next middleware moves to
// the next position by value, so nothing is shared between requests.
type runner struct {
	queue    []Middleware
	next     int
	fallback Handler
}

func (r runner) Handle(req *ServerRequest) (*Response, error) {
	if r.next < len(r.queue) {
		m := r.queue[r.next]
		r.next++
		return m.Process(req, r)
	}
	if r.fallback != nil {
		return r.fallback.Handle(req)
	}
	resp := NewResponse().SetStatus(http.StatusInternalServerError)
	resp.SetBody("Middleware queue was exhausted without returning a response " +
		"and no fallback request handler was set for Runner")
	return resp, nil
}
