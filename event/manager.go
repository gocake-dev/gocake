package event

import (
	"cmp"
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
)

// DefaultPriority is the priority of a listener attached without one.
// Listeners with a lower number are called first.
const DefaultPriority = 10

// Option configures a listener when it is attached.
type Option func(*binding)

// Priority sets the priority of a listener: lower numbers run first, and
// listeners of the same priority run in the order they were attached.
func Priority(p int) Option {
	return func(b *binding) { b.priority = p }
}

// Subscriber is a type that attaches several listeners at once
// (CakePHP's EventListenerInterface): Manager.Subscribe attaches every
// binding it returns, and Manager.Unsubscribe detaches them all again.
type Subscriber interface {
	ImplementedEvents() []Binding
}

// Binding is one listener a Subscriber attaches to one event name. Make it
// with Bind.
type Binding struct {
	b binding
}

type binding struct {
	name     string
	listener Listener
	priority int
}

// Bind returns the binding of a listener to an event name, at
// DefaultPriority unless an option says otherwise.
func Bind(name string, l Listener, opts ...Option) Binding {
	b := binding{name: name, listener: l, priority: DefaultPriority}
	for _, o := range opts {
		o(&b)
	}
	return Binding{b: b}
}

// Name returns the event name of the binding.
func (b Binding) Name() string { return b.b.name }

// Listener returns the bound listener.
func (b Binding) Listener() Listener { return b.b.listener }

// Priority returns the binding's priority.
func (b Binding) Priority() int { return b.b.priority }

// entry is one attached listener; owner is the Subscriber that attached it.
type entry struct {
	listener Listener
	owner    Subscriber
	priority int
	seq      uint64
}

// Manager keeps the listeners attached to event names and calls them when an
// event is dispatched (CakePHP's EventManager). The zero value is ready to
// use, and a Manager is safe for concurrent use. Listeners run outside its
// lock, so a listener may attach and detach listeners.
type Manager struct {
	mu        sync.RWMutex
	listeners map[string][]entry // in the order attached
	order     []string           // event names in the order first attached
	seq       uint64
	isGlobal  bool
	list      *List
	tracking  bool
}

// NewManager returns an empty manager.
func NewManager() *Manager { return &Manager{} }

var (
	globalMu sync.Mutex
	global   *Manager
)

// Instance returns the global manager, creating it on first use. The global
// manager's listeners hear the events of every manager, before the local
// listeners of the same priority.
func Instance() *Manager {
	globalMu.Lock()
	defer globalMu.Unlock()
	if global == nil {
		global = &Manager{}
		global.markGlobal()
	}
	return global
}

// SetInstance makes m the global manager and returns it.
func SetInstance(m *Manager) *Manager {
	globalMu.Lock()
	defer globalMu.Unlock()
	m.markGlobal()
	global = m
	return m
}

func (m *Manager) markGlobal() {
	m.mu.Lock()
	m.isGlobal = true
	m.mu.Unlock()
}

// On attaches a listener to an event name. A nil listener is a programming
// error and panics.
func (m *Manager) On(name string, l Listener, opts ...Option) *Manager {
	b := Bind(name, l, opts...).b
	if b.listener == nil {
		panic("event: the listener given to Manager.On must not be nil")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.attach(b, nil)
	return m
}

// attach adds a binding; m.mu must be held.
func (m *Manager) attach(b binding, owner Subscriber) {
	if m.listeners == nil {
		m.listeners = map[string][]entry{}
	}
	if _, ok := m.listeners[b.name]; !ok {
		m.order = append(m.order, b.name)
	}
	m.seq++
	m.listeners[b.name] = append(m.listeners[b.name], entry{listener: b.listener, owner: owner, priority: b.priority, seq: m.seq})
}

// Subscribe attaches every listener of a subscriber. A binding without a
// listener panics.
func (m *Manager) Subscribe(s Subscriber) *Manager {
	bindings := s.ImplementedEvents()
	for _, bd := range bindings {
		if bd.b.listener == nil {
			panic(fmt.Sprintf("event: %T binds %q to a nil listener", s, bd.b.name))
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, bd := range bindings {
		m.attach(bd.b, s)
	}
	return m
}

// Off detaches a listener from one event name. It removes the earliest
// attachment of the listener at each priority, as CakePHP's off() does.
func (m *Manager) Off(name string, l Listener) *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.off(name, l)
	return m
}

func (m *Manager) off(name string, l Listener) {
	entries := m.listeners[name]
	removed := map[int]bool{}
	kept := entries[:0:0]
	for _, e := range entries {
		if !removed[e.priority] && sameValue(e.listener, l) {
			removed[e.priority] = true
			continue
		}
		kept = append(kept, e)
	}
	if entries != nil {
		m.listeners[name] = kept
	}
}

// OffAll detaches a listener from every event name.
func (m *Manager) OffAll(l Listener) *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, name := range m.order {
		m.off(name, l)
	}
	return m
}

// OffEvent detaches every listener of an event name.
func (m *Manager) OffEvent(name string) *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.listeners[name]; ok {
		delete(m.listeners, name)
		m.order = slices.DeleteFunc(m.order, func(n string) bool { return n == name })
	}
	return m
}

// Unsubscribe detaches every listener a subscriber attached.
func (m *Manager) Unsubscribe(s Subscriber) *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, name := range m.order {
		m.unsubscribe(name, s)
	}
	return m
}

// UnsubscribeFrom detaches the listeners a subscriber attached to one event
// name.
func (m *Manager) UnsubscribeFrom(name string, s Subscriber) *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.unsubscribe(name, s)
	return m
}

func (m *Manager) unsubscribe(name string, s Subscriber) {
	entries, ok := m.listeners[name]
	if !ok {
		return
	}
	m.listeners[name] = slices.DeleteFunc(slices.Clone(entries), func(e entry) bool {
		return e.owner != nil && sameValue(e.owner, s)
	})
}

// sameValue reports whether two interface values are the same listener or
// subscriber. Values of a type Go cannot compare (a struct holding a func,
// say) are never the same, rather than panicking.
func sameValue(a, b any) bool {
	if a == nil || b == nil {
		return false
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb || !reflect.ValueOf(a).Comparable() {
		return false
	}
	return a == b
}

// Listeners returns the listeners an event of the name reaches through this
// manager, in the order Dispatch calls them: by priority, and at the same
// priority the global manager's before this manager's, each in the order
// attached.
func (m *Manager) Listeners(name string) []Listener {
	entries := m.dispatchOrder(name)
	out := make([]Listener, len(entries))
	for i, e := range entries {
		out[i] = e.listener
	}
	return out
}

func (m *Manager) dispatchOrder(name string) []entry {
	m.mu.RLock()
	isGlobal := m.isGlobal
	var local []entry
	if !isGlobal {
		local = slices.Clone(m.listeners[name])
	}
	m.mu.RUnlock()
	g := Instance()
	g.mu.RLock()
	globals := slices.Clone(g.listeners[name])
	g.mu.RUnlock()
	if isGlobal {
		local = nil
	}
	byPriority := func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.priority, b.priority), cmp.Compare(a.seq, b.seq))
	}
	slices.SortStableFunc(globals, byPriority)
	slices.SortStableFunc(local, byPriority)
	out := make([]entry, 0, len(globals)+len(local))
	for len(globals) > 0 || len(local) > 0 {
		if len(local) == 0 || (len(globals) > 0 && globals[0].priority <= local[0].priority) {
			out = append(out, globals[0])
			globals = globals[1:]
			continue
		}
		out = append(out, local[0])
		local = local[1:]
	}
	return out
}

// MatchingListeners returns this manager's listeners, by event name, of the
// event names that contain pattern as a plain substring (no wildcards).
func (m *Manager) MatchingListeners(pattern string) map[string][]Listener {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string][]Listener{}
	for _, name := range m.order {
		if !strings.Contains(name, pattern) {
			continue
		}
		ls := make([]Listener, 0, len(m.listeners[name]))
		for _, e := range m.listeners[name] {
			ls = append(ls, e.listener)
		}
		out[name] = ls
	}
	return out
}

// EventNames returns the event names this manager has listeners for, in
// the order they were first attached.
func (m *Manager) EventNames() []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.order)
}

// Dispatch calls the listeners of the event's name in order until one stops
// the event (StopPropagation, or a result of false) or returns an error,
// which Dispatch returns. Before that it records the event in this manager's
// list and, for a manager other than the global one, in the global
// manager's list, when they track events.
func (m *Manager) Dispatch(ctx context.Context, e *Event) error {
	listeners := m.dispatchOrder(e.name)
	if m.IsTrackingEvents() {
		m.AddEventToList(e)
	}
	m.mu.RLock()
	isGlobal := m.isGlobal
	m.mu.RUnlock()
	if g := Instance(); !isGlobal && g.IsTrackingEvents() {
		g.AddEventToList(e)
	}
	for _, l := range listeners {
		if e.IsStopped() {
			break
		}
		if err := l.listener.HandleEvent(ctx, e); err != nil {
			return err
		}
		if r, ok := e.result.(bool); ok && !r {
			e.StopPropagation()
		}
	}
	return nil
}

// DispatchName dispatches a new event of the name, with no subject or data,
// and returns it.
func (m *Manager) DispatchName(ctx context.Context, name string) (*Event, error) {
	e := New(name, nil, nil)
	return e, m.Dispatch(ctx, e)
}

// EventList returns the manager's event list, nil when it has none.
func (m *Manager) EventList() *List {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.list
}

// AddEventToList adds an event to the manager's list, if it has one.
func (m *Manager) AddEventToList(e *Event) *Manager {
	if l := m.EventList(); l != nil {
		l.Add(e)
	}
	return m
}

// TrackEvents turns the recording of dispatched events on or off; it records
// only while the manager has a list.
func (m *Manager) TrackEvents(enabled bool) *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tracking = enabled
	return m
}

// IsTrackingEvents reports whether the manager records the events it
// dispatches: tracking is on and it has a list.
func (m *Manager) IsTrackingEvents() bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.tracking && m.list != nil
}

// SetEventList gives the manager a list and turns tracking on.
func (m *Manager) SetEventList(l *List) *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = l
	m.tracking = true
	return m
}

// UnsetEventList removes the manager's list and turns tracking off.
func (m *Manager) UnsetEventList() *Manager {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.list = nil
	m.tracking = false
	return m
}

// DebugInfo is a summary of a manager for debugging (CakePHP's
// __debugInfo): listener counts by event name, its flags, and the events in
// its list as "<name> with subject <type>" or "<name> with no subject" (nil
// when it has no list).
type DebugInfo struct {
	Listeners        map[string]int
	IsGlobal         bool
	TrackEvents      bool
	DispatchedEvents []string
}

// DebugInfo returns the manager's debugging summary.
func (m *Manager) DebugInfo() DebugInfo {
	m.mu.RLock()
	info := DebugInfo{Listeners: map[string]int{}, IsGlobal: m.isGlobal, TrackEvents: m.tracking}
	for name, entries := range m.listeners {
		info.Listeners[name] = len(entries)
	}
	list := m.list
	m.mu.RUnlock()
	if list == nil {
		return info
	}
	info.DispatchedEvents = []string{}
	for _, e := range list.Events() {
		if e.subject == nil {
			info.DispatchedEvents = append(info.DispatchedEvents, e.name+" with no subject")
			continue
		}
		info.DispatchedEvents = append(info.DispatchedEvents, fmt.Sprintf("%s with subject %T", e.name, e.subject))
	}
	return info
}
