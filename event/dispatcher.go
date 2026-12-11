package event

import (
	"context"
	"sync"
)

// Dispatcher gives a type its own event manager (CakePHP's
// EventDispatcherTrait): embed it, and the zero value creates the manager
// on first use. It is safe for concurrent use.
type Dispatcher struct {
	mu      sync.Mutex
	manager *Manager
}

// EventManager returns the dispatcher's manager, creating it on first use.
func (d *Dispatcher) EventManager() *Manager {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.manager == nil {
		d.manager = NewManager()
	}
	return d.manager
}

// SetEventManager replaces the dispatcher's manager.
func (d *Dispatcher) SetEventManager(m *Manager) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.manager = m
}

// DispatchEvent creates an event with a name, data and subject, dispatches
// it through the manager and returns it with the dispatch's error. Go has no
// $this for an embedded type, so the subject (usually the embedding value)
// is passed explicitly.
func (d *Dispatcher) DispatchEvent(ctx context.Context, name string, data map[string]any, subject any) (*Event, error) {
	e := New(name, subject, data)
	return e, d.EventManager().Dispatch(ctx, e)
}
