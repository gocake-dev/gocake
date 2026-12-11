package event

import (
	"iter"
	"slices"
	"sync"
)

// List records dispatched events, in order (CakePHP's EventList). A Manager
// with a list adds every event it dispatches; the global manager's list also
// gets the events of every other manager. It is safe for concurrent use.
type List struct {
	mu     sync.Mutex
	events []*Event
}

// NewList returns an empty list.
func NewList() *List { return &List{} }

// Add appends an event.
func (l *List) Add(e *Event) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = append(l.events, e)
}

// Flush empties the list.
func (l *List) Flush() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.events = nil
}

// Len returns the number of events in the list.
func (l *List) Len() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.events)
}

// Events returns the events in the order they were added.
func (l *List) Events() []*Event {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.events)
}

// All iterates over a snapshot of the events in the order they were added.
func (l *List) All() iter.Seq2[int, *Event] {
	return slices.All(l.Events())
}

// HasEvent reports whether an event with the name was added.
func (l *List) HasEvent(name string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.ContainsFunc(l.events, func(e *Event) bool { return e.name == name })
}
