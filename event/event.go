// Package event is gocake's event system, the port of CakePHP's Cake\Event:
// named events carrying a subject and data, a Manager that calls the
// listeners attached to an event name in priority order, a global Manager
// that hears every event any other manager dispatches, an EventList that
// records dispatched events, and decorators that call a listener only under
// a condition.
//
// A listener is a Listener value: a function wrapped with Func, or any type
// with a HandleEvent method. A listener stops the event with
// Event.StopPropagation or by setting the result false, and aborts the
// dispatch by returning an error, which Dispatch returns.
package event

import (
	"context"
	"maps"
)

// Event is one occurrence of a named event, passed to every listener in
// turn. It is not safe for concurrent use: a dispatch calls its listeners
// one after the other.
type Event struct {
	name    string
	subject any
	data    map[string]any
	result  any
	stopped bool
}

// New returns an event with a name, the object it applies to (usually the
// one dispatching it; nil for none) and data for the listeners. The data map
// is copied.
func New(name string, subject any, data map[string]any) *Event {
	d := make(map[string]any, len(data))
	maps.Copy(d, data)
	return &Event{name: name, subject: subject, data: d}
}

// Name returns the name the event was created with, the key listeners are
// attached to.
func (e *Event) Name() string { return e.name }

// Subject returns the object the event applies to, or nil when it was
// created without one (where CakePHP's getSubject() throws).
func (e *Event) Subject() any { return e.subject }

// StopPropagation stops the event: no further listener is called.
func (e *Event) StopPropagation() { e.stopped = true }

// IsStopped reports whether the event was stopped.
func (e *Event) IsStopped() bool { return e.stopped }

// Result returns the value listeners left on the event with SetResult.
func (e *Event) Result() any { return e.result }

// SetResult sets the event's result. A result of false also stops the event
// once the listener that set it returns.
func (e *Event) SetResult(v any) *Event {
	e.result = v
	return e
}

// Data returns the value of one data key, nil when the key is not set.
func (e *Event) Data(key string) any { return e.data[key] }

// AllData returns a copy of the event's data.
func (e *Event) AllData() map[string]any { return maps.Clone(e.data) }

// SetData sets one data key, for later listeners and the dispatcher.
func (e *Event) SetData(key string, v any) *Event {
	e.data[key] = v
	return e
}

// ReplaceData replaces all of the event's data with a copy of data.
func (e *Event) ReplaceData(data map[string]any) *Event {
	e.data = make(map[string]any, len(data))
	maps.Copy(e.data, data)
	return e
}

// Listener handles events. An error aborts the dispatch and is returned by
// Manager.Dispatch, as an exception thrown by a CakePHP listener leaves
// dispatch().
type Listener interface {
	HandleEvent(ctx context.Context, e *Event) error
}

// FuncListener is a function used as a Listener. It is always handled
// through the pointer Func returns, so that the same listener can be
// attached to several events and detached again by identity.
type FuncListener struct {
	fn func(ctx context.Context, e *Event) error
}

// Func wraps a function as a Listener. Keep the returned value to detach it
// later; wrapping the same function twice gives two different listeners.
func Func(fn func(ctx context.Context, e *Event) error) *FuncListener {
	return &FuncListener{fn: fn}
}

// HandleEvent calls the wrapped function.
func (f *FuncListener) HandleEvent(ctx context.Context, e *Event) error {
	return f.fn(ctx, e)
}
