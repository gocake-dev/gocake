package event

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
)

// resetGlobal gives a test a fresh global manager and restores the old one
// afterwards, as CakePHP's TestCase does in setUp.
func resetGlobal(t *testing.T) *Manager {
	t.Helper()
	old := Instance()
	t.Cleanup(func() { SetInstance(old) })
	return SetInstance(NewManager())
}

// recorder is the port of the test application's EventTestListener: its
// listeners record their names in calls.
type recorder struct {
	calls                       []string
	first, second, third, stopL *FuncListener
}

func newRecorder() *recorder {
	r := &recorder{}
	rec := func(name string) *FuncListener {
		return Func(func(context.Context, *Event) error {
			r.calls = append(r.calls, name)
			return nil
		})
	}
	r.first = rec("listenerFunction")
	r.second = rec("secondListenerFunction")
	r.third = rec("thirdListenerFunction")
	r.stopL = Func(func(_ context.Context, e *Event) error {
		e.StopPropagation()
		return nil
	})
	return r
}

// customSubscriber is the port of CustomTestEventListenerInterface.
type customSubscriber struct{ *recorder }

func newCustomSubscriber() *customSubscriber { return &customSubscriber{newRecorder()} }

func (s *customSubscriber) ImplementedEvents() []Binding {
	return []Binding{
		Bind("fake.event", s.first),
		Bind("another.event", s.second),
		Bind("closure.event", s.third),
		Bind("multiple.handlers", s.first),
		Bind("multiple.handlers", s.second),
	}
}

func assertListeners(t *testing.T, got []Listener, want ...Listener) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("listeners = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("listener %d is not the expected one", i)
		}
	}
}

func dispatch(t *testing.T, m *Manager, e *Event) {
	t.Helper()
	if err := m.Dispatch(context.Background(), e); err != nil {
		t.Fatal(err)
	}
}

// Ports: Event/EventManagerTest::testAttachListener, Event/EventManagerTest::testOnSubscriber
// A subscriber attaches all its listeners at once and they hear their events.
func TestSubscribe(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	s := newCustomSubscriber()
	m.Subscribe(s)
	assertListeners(t, m.Listeners("fake.event"), s.first)
	assertListeners(t, m.Listeners("closure.event"), s.third)

	dispatch(t, m, New("fake.event", nil, nil))
	if !slices.Equal(s.calls, []string{"listenerFunction"}) {
		t.Errorf("calls = %v", s.calls)
	}
	dispatch(t, m, New("another.event", s, map[string]any{"some": "data"}))
	if !slices.Equal(s.calls, []string{"listenerFunction", "secondListenerFunction"}) {
		t.Errorf("calls = %v", s.calls)
	}
}

// Ports: Event/EventManagerTest::testMatchingListeners
// Finding listeners by part of a name is literal: no regular expression or
// wildcard in the pattern means anything.
func TestMatchingListeners(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	l := newRecorder().first
	names := []string{"fake.event", "real.event", "test.event", "event.test"}
	for _, n := range names {
		m.On(n, l)
	}
	keys := func(p string) []string {
		var out []string
		for _, n := range m.EventNames() {
			if _, ok := m.MatchingListeners(p)[n]; ok {
				out = append(out, n)
			}
		}
		if len(out) != len(m.MatchingListeners(p)) {
			t.Fatalf("MatchingListeners(%q) has names the manager does not", p)
		}
		return out
	}
	cases := map[string][]string{
		"fake.event": {"fake.event"}, "real.event": {"real.event"},
		"test.event": {"test.event"}, "event.test": {"event.test"},
		"fake": {"fake.event"}, "real": {"real.event"},
		"test":   {"test.event", "event.test"},
		"event":  names,
		".event": {"fake.event", "real.event", "test.event"},
		"test.":  {"test.event"}, ".test": {"event.test"},
	}
	for p, want := range cases {
		if got := keys(p); !slices.Equal(got, want) {
			t.Errorf("MatchingListeners(%q) = %v, want %v", p, got, want)
		}
	}
	for _, p := range []string{"/test", "test/", "/test/", "test$", "ev.nt", "^test", "^event", "*event", "event*", "foo"} {
		if got := m.MatchingListeners(p); len(got) != 0 {
			t.Errorf("MatchingListeners(%q) = %v, want none", p, got)
		}
	}
	if got := m.MatchingListeners("fake")["fake.event"]; len(got) != 1 || got[0] != l {
		t.Errorf("MatchingListeners(fake) listeners = %v", got)
	}
}

// Ports: Event/EventManagerTest::testOn, Event/EventManagerTest::testDispatchPrioritized
// A lower priority runs first, whatever the order of attaching.
func TestOnWithPriority(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	r := newRecorder()
	m.On("my.event", r.first)
	assertListeners(t, m.Listeners("my.event"), r.first)
	m.On("my.event", r.second, Priority(1))
	assertListeners(t, m.Listeners("my.event"), r.second, r.first)

	s := newCustomSubscriber()
	m.Subscribe(s)
	assertListeners(t, m.Listeners("fake.event"), s.first)

	m2 := NewManager()
	r2 := newRecorder()
	m2.On("fake.event", r2.first)
	m2.On("fake.event", r2.second, Priority(5))
	dispatch(t, m2, New("fake.event", nil, nil))
	if !slices.Equal(r2.calls, []string{"secondListenerFunction", "listenerFunction"}) {
		t.Errorf("calls = %v", r2.calls)
	}
}

// Ports: Event/EventManagerTest::testOnInvalidCall
// Attaching nothing is a programming error, caught where it is made.
func TestOnNilListenerPanics(t *testing.T) {
	defer func() {
		if r := recover(); r == nil || !strings.Contains(r.(string), "must not be nil") {
			t.Errorf("recover = %v", r)
		}
	}()
	NewManager().On("my.event", nil)
}

// Ports: Event/EventManagerTest::testOff, Event/EventManagerTest::testRemoveAllListeners
// Detaching removes exactly the listener or the event named, nothing else.
func TestOff(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	r := newRecorder()
	m.On("fake.event", r.first)
	m.On("another.event", r.first)
	m.On("another.event", r.second, Priority(1))

	m.Off("fake.event", r.first)
	assertListeners(t, m.Listeners("fake.event"))
	m.Off("another.event", r.first)
	assertListeners(t, m.Listeners("another.event"), r.second)
	m.Off("another.event", r.second)
	assertListeners(t, m.Listeners("another.event"))

	m2 := NewManager()
	m2.On("fake.event", r.first)
	m2.On("another.event", r.second, Priority(1))
	m2.OffEvent("fake.event")
	assertListeners(t, m2.Listeners("another.event"), r.second)
	assertListeners(t, m2.Listeners("fake.event"))
	if slices.Contains(m2.EventNames(), "fake.event") {
		t.Error("OffEvent kept the event name")
	}
}

// Ports: Event/EventManagerTest::testOffFromAll
// One listener attached to several events is detached from all of them.
func TestOffAll(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	r := newRecorder()
	m.On("fake.event", r.first)
	m.On("another.event", r.first)
	m.On("another.event", r.second, Priority(1))
	m.OffAll(r.first)
	assertListeners(t, m.Listeners("another.event"), r.second)
	assertListeners(t, m.Listeners("fake.event"))
}

// Ports: Event/EventManagerTest::testDispatch, Event/EventManagerTest::testDispatchWithKeyName
// Every listener of the event is called once.
func TestDispatch(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	a, b := newRecorder(), newRecorder()
	m.On("fake.event", a.first)
	m.On("fake.event", b.first)
	dispatch(t, m, New("fake.event", nil, nil))
	if !slices.Equal(a.calls, []string{"listenerFunction"}) || !slices.Equal(b.calls, []string{"listenerFunction"}) {
		t.Errorf("calls = %v, %v", a.calls, b.calls)
	}

	m2 := NewManager()
	c := newRecorder()
	m2.On("fake.event", c.first)
	e, err := m2.DispatchName(context.Background(), "fake.event")
	if err != nil || e.Name() != "fake.event" {
		t.Fatalf("DispatchName = %v, %v", e, err)
	}
	if !slices.Equal(c.calls, []string{"listenerFunction"}) {
		t.Errorf("calls = %v", c.calls)
	}
}

// Ports: Event/EventManagerTest::testDispatchReturnValue
// A listener hands a value back to the dispatcher through the event's result.
func TestDispatchResult(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	r := newRecorder()
	m.On("fake.event", Func(func(_ context.Context, e *Event) error {
		r.calls = append(r.calls, "setter")
		e.SetResult("something special")
		return nil
	}))
	m.On("fake.event", r.first)
	e := New("fake.event", nil, nil)
	dispatch(t, m, e)
	if e.Result() != "something special" || !slices.Equal(r.calls, []string{"setter", "listenerFunction"}) {
		t.Errorf("result %v, calls %v", e.Result(), r.calls)
	}
}

// Ports: Event/EventManagerTest::testDispatchFalseStopsEvent
// A result of false vetoes the event: later listeners are not called.
func TestDispatchFalseStopsEvent(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	r := newRecorder()
	m.On("fake.event", Func(func(_ context.Context, e *Event) error {
		r.calls = append(r.calls, "vetoer")
		e.SetResult(false)
		return nil
	}))
	m.On("fake.event", r.first)
	e := New("fake.event", nil, nil)
	dispatch(t, m, e)
	if !e.IsStopped() || !slices.Equal(r.calls, []string{"vetoer"}) {
		t.Errorf("stopped %v, calls %v", e.IsStopped(), r.calls)
	}
}

// A listener's error aborts the dispatch and reaches the dispatcher, as an
// exception thrown by a CakePHP listener does.
func TestDispatchErrorAborts(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	r := newRecorder()
	boom := errors.New("boom")
	m.On("fake.event", Func(func(context.Context, *Event) error { return boom }))
	m.On("fake.event", r.first)
	if err := m.Dispatch(context.Background(), New("fake.event", nil, nil)); !errors.Is(err, boom) {
		t.Errorf("Dispatch = %v", err)
	}
	if len(r.calls) != 0 {
		t.Errorf("a listener after the error ran: %v", r.calls)
	}
}

// multiSubscriber binds two of its listeners to one event.
type multiSubscriber struct{ *recorder }

func (s *multiSubscriber) ImplementedEvents() []Binding {
	return []Binding{Bind("multiple.handlers", s.first), Bind("multiple.handlers", s.second)}
}

// Ports: Event/EventManagerTest::testOnSubscriberMultiple
// A subscriber may bind several listeners to one event; they run in order.
func TestSubscriberMultiple(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	s := &multiSubscriber{newRecorder()}
	m.Subscribe(s)
	dispatch(t, m, New("multiple.handlers", nil, nil))
	if !slices.Equal(s.calls, []string{"listenerFunction", "secondListenerFunction"}) {
		t.Errorf("calls = %v", s.calls)
	}
}

// invokable is a subscriber that is its own listener.
type invokable struct{ calls []string }

func (l *invokable) HandleEvent(context.Context, *Event) error {
	l.calls = append(l.calls, "__invoke")
	return nil
}

func (l *invokable) ImplementedEvents() []Binding { return []Binding{Bind("some.event", l)} }

// Ports: Event/EventManagerTest::testOnListenerClass
// A subscriber can bind itself as the listener.
func TestSubscriberIsItsOwnListener(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	l := &invokable{}
	m.Subscribe(l)
	dispatch(t, m, New("some.event", nil, nil))
	if !slices.Equal(l.calls, []string{"__invoke"}) {
		t.Errorf("calls = %v", l.calls)
	}
}

// methodSubscriber binds method values, which are new values on every call
// of ImplementedEvents: unsubscribing must not depend on their identity.
type methodSubscriber struct{ calls int }

func (s *methodSubscriber) on(context.Context, *Event) error { s.calls++; return nil }

func (s *methodSubscriber) ImplementedEvents() []Binding {
	return []Binding{Bind("fake.event", Func(s.on)), Bind("another.event", Func(s.on))}
}

// Ports: Event/EventManagerTest::testDetachSubscriber
// Unsubscribing removes everything the subscriber attached.
func TestUnsubscribe(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	s := newCustomSubscriber()
	m.Subscribe(s)
	assertListeners(t, m.Listeners("another.event"), s.second)
	assertListeners(t, m.Listeners("fake.event"), s.first)
	m.Unsubscribe(s)
	assertListeners(t, m.Listeners("fake.event"))
	assertListeners(t, m.Listeners("another.event"))

	ms := &methodSubscriber{}
	m.Subscribe(ms)
	m.UnsubscribeFrom("fake.event", ms)
	if len(m.Listeners("fake.event")) != 0 || len(m.Listeners("another.event")) != 1 {
		t.Errorf("UnsubscribeFrom left %d, %d", len(m.Listeners("fake.event")), len(m.Listeners("another.event")))
	}
	m.Unsubscribe(ms)
	if len(m.Listeners("another.event")) != 0 {
		t.Error("Unsubscribe kept a method-value listener")
	}
}

// uncomparable is a listener type Go cannot compare.
type uncomparable struct{ fn func() }

func (uncomparable) HandleEvent(context.Context, *Event) error { return nil }

// Detaching a listener of a type Go cannot compare must not panic.
func TestOffUncomparableListener(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	l := uncomparable{fn: func() {}}
	m.On("fake.event", l)
	m.Off("fake.event", l).OffAll(l)
	if len(m.Listeners("fake.event")) != 1 {
		t.Error("an uncomparable listener matched")
	}
}

// Ports: Event/EventManagerTest::testGlobalDispatcherGetter
// The global manager can be replaced, so tests can isolate it.
func TestGlobalInstance(t *testing.T) {
	resetGlobal(t)
	if Instance() == nil {
		t.Fatal("Instance is nil")
	}
	m := NewManager()
	SetInstance(m)
	if Instance() != m {
		t.Error("SetInstance ignored")
	}
}

// Ports: Event/EventManagerTest::testDispatchWithGlobal
// A tracking global manager records the events of every other manager.
func TestDispatchWithGlobal(t *testing.T) {
	resetGlobal(t)
	g := NewManager().TrackEvents(true).SetEventList(NewList())
	SetInstance(g)
	m := NewManager()
	s := &customSubscriber{newRecorder()}
	m.Subscribe(s)
	dispatch(t, m, New("fake.event", nil, nil))
	if !slices.Equal(s.calls, []string{"listenerFunction"}) || !g.EventList().HasEvent("fake.event") {
		t.Errorf("calls %v, global list %v", s.calls, g.EventList().HasEvent("fake.event"))
	}
}

// Ports: Event/EventManagerTest::testStopPropagation
// A stopped event reaches no listener after the one that stopped it.
func TestStopPropagation(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	r := newRecorder()
	m.On("fake.event", r.first)
	m.On("fake.event", r.stopL, Priority(8))
	m.On("fake.event", r.second, Priority(5))
	dispatch(t, m, New("fake.event", nil, nil))
	if !slices.Equal(r.calls, []string{"secondListenerFunction"}) {
		t.Errorf("calls = %v", r.calls)
	}
}

// Ports: Event/EventManagerTest::testDispatchPrioritizedWithGlobal, Event/EventManagerTest::testDispatchGlobalBeforeLocal
// Global and local listeners share one priority order; at equal priority
// the global ones go first.
func TestDispatchPriorityAcrossGlobal(t *testing.T) {
	g := resetGlobal(t)
	r := newRecorder()
	g.On("fake.event", r.second, Priority(11))
	m := NewManager()
	m.On("fake.event", r.first)
	m.On("fake.event", r.third, Priority(15))
	dispatch(t, m, New("fake.event", nil, nil))
	if !slices.Equal(r.calls, []string{"listenerFunction", "secondListenerFunction", "thirdListenerFunction"}) {
		t.Errorf("calls = %v", r.calls)
	}

	g = resetGlobal(t)
	r = newRecorder()
	g.On("fake.event", r.first)
	m = NewManager()
	m.On("fake.event", r.second)
	dispatch(t, m, New("fake.event", nil, nil))
	if !slices.Equal(r.calls, []string{"listenerFunction", "secondListenerFunction"}) {
		t.Errorf("calls = %v", r.calls)
	}
}

// Ports: Event/EventManagerTest::testDispatchLocalHandledByGlobal, Event/EventManagerTest::testDispatchWithGlobalAndLocalEvents
// Application-wide listeners on the global manager hear events of every
// local manager, alongside that manager's own.
func TestGlobalHearsLocalEvents(t *testing.T) {
	g := resetGlobal(t)
	g.On("my_event", Func(func(_ context.Context, e *Event) error {
		e.SetData("callback", "ok")
		return nil
	}))
	m := NewManager()
	e := New("my_event", m, nil)
	dispatch(t, m, e)
	if e.Data("callback") != "ok" {
		t.Errorf("callback = %v", e.Data("callback"))
	}

	s := newCustomSubscriber()
	g.Subscribe(s)
	r := newRecorder()
	m.On("fake.event", r.first)
	dispatch(t, m, New("fake.event", &subjectType{}, nil))
	if !slices.Equal(s.calls, []string{"listenerFunction"}) || !slices.Equal(r.calls, []string{"listenerFunction"}) {
		t.Errorf("calls = %v, %v", s.calls, r.calls)
	}
}

// Ports: Event/EventManagerTest::testGetDispatchedEvents
// Tests check what was dispatched through the manager's list.
func TestDispatchedEvents(t *testing.T) {
	resetGlobal(t)
	l := NewList()
	e1, e2 := New("my_event", &subjectType{}, nil), New("my_second_event", &subjectType{}, nil)
	m := NewManager().SetEventList(l)
	dispatch(t, m, e1)
	dispatch(t, m, e2)
	if got := m.EventList().Events(); len(got) != 2 || got[0] != e1 || got[1] != e2 {
		t.Errorf("events = %v", got)
	}
	m.EventList().Flush()
	if m.EventList().Len() != 0 {
		t.Error("Flush kept events")
	}
	m.UnsetEventList()
	dispatch(t, m, e1)
	if m.EventList() != nil || l.Len() != 0 {
		t.Error("UnsetEventList still records")
	}
}

// Ports: Event/EventManagerTest::testGetLocallyDispatchedEventsFromGlobal, Event/EventManagerTest::testIsTrackingEvents
// The global list sees local events; a local list does not see global ones.
func TestGlobalAndLocalLists(t *testing.T) {
	g := resetGlobal(t)
	if g.IsTrackingEvents() {
		t.Fatal("a new global manager tracks events")
	}
	globalList, localList := NewList(), NewList()
	g.SetEventList(globalList)
	m := NewManager().SetEventList(localList)
	dispatch(t, g, New("GlobalEvent", nil, nil))
	dispatch(t, m, New("LocalEvent", nil, nil))
	if !globalList.HasEvent("GlobalEvent") || localList.HasEvent("GlobalEvent") ||
		!localList.HasEvent("LocalEvent") || !globalList.HasEvent("LocalEvent") {
		t.Errorf("global %v, local %v", globalList.Events(), localList.Events())
	}

	m2 := NewManager().SetEventList(NewList())
	if !m2.IsTrackingEvents() {
		t.Error("SetEventList does not track")
	}
	m2.TrackEvents(false)
	if m2.IsTrackingEvents() {
		t.Error("TrackEvents(false) still tracks")
	}
}

// Ports: Event/EventManagerTest::testDebugInfo, Event/EventManagerTest::testDebugInfoEventList
// The debugging summary counts listeners per event and names what was dispatched.
func TestDebugInfo(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	want := DebugInfo{Listeners: map[string]int{}}
	if got := m.DebugInfo(); !reflect.DeepEqual(got, want) {
		t.Errorf("DebugInfo = %+v", got)
	}
	m.SetEventList(NewList())
	m.AddEventToList(New("Foo", &subjectType{}, nil))
	want = DebugInfo{Listeners: map[string]int{}, TrackEvents: true, DispatchedEvents: []string{"Foo with subject *event.subjectType"}}
	if got := m.DebugInfo(); !reflect.DeepEqual(got, want) {
		t.Errorf("DebugInfo = %+v", got)
	}
	m.UnsetEventList()
	f := newRecorder().first
	m.On("foo", f)
	if got := m.DebugInfo(); !reflect.DeepEqual(got, DebugInfo{Listeners: map[string]int{"foo": 1}}) {
		t.Errorf("DebugInfo = %+v", got)
	}
	m.Off("foo", f)
	if got := m.DebugInfo(); !reflect.DeepEqual(got, DebugInfo{Listeners: map[string]int{"foo": 0}}) {
		t.Errorf("DebugInfo = %+v", got)
	}
	m.On("bar", newRecorder().first).On("bar", newRecorder().first).On("bar", newRecorder().first).On("baz", f)
	if got := m.DebugInfo(); !reflect.DeepEqual(got, DebugInfo{Listeners: map[string]int{"foo": 0, "bar": 3, "baz": 1}}) {
		t.Errorf("DebugInfo = %+v", got)
	}

	m2 := NewManager().SetEventList(NewList())
	m2.On("example", f)
	if _, err := m2.DispatchName(context.Background(), "example"); err != nil {
		t.Fatal(err)
	}
	want = DebugInfo{Listeners: map[string]int{"example": 1}, TrackEvents: true, DispatchedEvents: []string{"example with no subject"}}
	if got := m2.DebugInfo(); !reflect.DeepEqual(got, want) {
		t.Errorf("DebugInfo = %+v", got)
	}
}

// emptySubscriber binds nothing.
type emptySubscriber struct{}

func (*emptySubscriber) ImplementedEvents() []Binding { return nil }

// Ports: Event/EventManagerTest::testChainableMethods
// Set-up code can chain the manager's methods.
func TestChainableMethods(t *testing.T) {
	resetGlobal(t)
	m := NewManager()
	s := &emptySubscriber{}
	f := newRecorder().first
	for i, got := range []*Manager{
		m.Subscribe(s), m.On("foo", f), m.On("foo", f, Priority(DefaultPriority)),
		m.Unsubscribe(s), m.UnsubscribeFrom("foo", s), m.Off("foo", f), m.OffAll(f), m.OffEvent("foo"),
		m.SetEventList(NewList()), m.AddEventToList(New("foo", nil, nil)), m.TrackEvents(true), m.UnsetEventList(),
	} {
		if got != m {
			t.Errorf("method %d did not return the manager", i)
		}
	}
}

// Managers are shared between requests: dispatching while listeners are
// attached and detached must be free of data races (run with -race).
func TestManagerConcurrentUse(t *testing.T) {
	resetGlobal(t)
	m := NewManager().SetEventList(NewList())
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			l := Func(func(context.Context, *Event) error { return nil })
			for range 50 {
				m.On("e", l, Priority(i))
				if err := m.Dispatch(context.Background(), New("e", nil, nil)); err != nil {
					t.Error(err)
				}
				_ = m.DebugInfo()
				m.Off("e", l)
			}
		}()
	}
	wg.Wait()
	if n := m.EventList().Len(); n != 400 {
		t.Errorf("recorded %d events, want 400", n)
	}
}
