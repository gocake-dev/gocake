package event

import (
	"context"
	"testing"
)

// subjectType is a subject for events in these tests.
type subjectType struct{ name string }

// Ports: Event/EventTest::testName, Event/EventTest::testEventDirectPropertyAccess
// The name is the key listeners are attached to; the subject is what they act on.
func TestEventNameAndSubject(t *testing.T) {
	s := &subjectType{name: "order"}
	e := New("fake.event", s, nil)
	if e.Name() != "fake.event" {
		t.Errorf("Name = %q", e.Name())
	}
	if got, ok := e.Subject().(*subjectType); !ok || got != s || got.name != "order" {
		t.Errorf("Subject = %v", e.Subject())
	}
}

// Ports: Event/EventTest::testSubject
// An event without a subject says so (nil) instead of returning a stale one.
func TestEventSubject(t *testing.T) {
	s := &subjectType{}
	if got := New("fake.event", s, nil).Subject(); got != s {
		t.Errorf("Subject = %v, want the subject", got)
	}
	if got := New("fake.event", nil, nil).Subject(); got != nil {
		t.Errorf("Subject of an event without one = %v, want nil", got)
	}
}

// Ports: Event/EventTest::testPropagation
// Stopping an event is what lets a listener veto the rest.
func TestEventPropagation(t *testing.T) {
	e := New("fake.event", nil, nil)
	if e.IsStopped() {
		t.Fatal("a new event is stopped")
	}
	e.StopPropagation()
	if !e.IsStopped() {
		t.Error("StopPropagation did not stop the event")
	}
}

// Ports: Event/EventTest::testEventData
// Listeners read the data the dispatcher attached; a missing key is nil.
func TestEventData(t *testing.T) {
	in := map[string]any{"some": "data"}
	e := New("fake.event", &subjectType{}, in)
	in["some"] = "changed"
	if got := e.AllData(); len(got) != 1 || got["some"] != "data" {
		t.Errorf("AllData = %v", got)
	}
	if e.Data("some") != "data" {
		t.Errorf("Data(some) = %v", e.Data("some"))
	}
	if e.Data("undef") != nil {
		t.Errorf("Data(undef) = %v", e.Data("undef"))
	}
	e.SetData("other", 2).ReplaceData(map[string]any{"only": 1})
	if got := e.AllData(); len(got) != 1 || got["only"] != 1 {
		t.Errorf("after ReplaceData = %v", got)
	}
}

// Ports: Event/EventListTest::testAddEventAndFlush
// The list keeps dispatched events in order until flushed.
func TestListAddAndFlush(t *testing.T) {
	l := NewList()
	e1, e2 := New("my_event", nil, nil), New("my_second_event", nil, nil)
	l.Add(e1)
	l.Add(e2)
	if l.Len() != 2 {
		t.Fatalf("Len = %d", l.Len())
	}
	var got []*Event
	for _, e := range l.All() {
		got = append(got, e)
	}
	if len(got) != 2 || got[0] != e1 || got[1] != e2 {
		t.Errorf("All = %v", got)
	}
	l.Flush()
	if l.Len() != 0 {
		t.Errorf("Len after Flush = %d", l.Len())
	}
}

// Ports: Event/EventListTest::testArrayAccess
// Tests assert on dispatched events by name and by position. CakePHP 5.3
// deprecates array access and unsetting one event; Events() gives the
// positions and Flush is the only way to remove events, as 5.3 intends.
func TestListPositionsAndHasEvent(t *testing.T) {
	l := NewList()
	e1, e2 := New("my_event", nil, nil), New("my_second_event", nil, nil)
	l.Add(e1)
	l.Add(e2)
	if !l.HasEvent("my_event") || l.HasEvent("does-not-exist") {
		t.Error("HasEvent wrong")
	}
	events := l.Events()
	if len(events) != 2 || events[0] != e1 || events[1] != e2 {
		t.Errorf("Events = %v", events)
	}
	events[1] = nil
	if l.Events()[1] != e2 {
		t.Error("Events returned the list's own slice")
	}
	l.Flush()
	if l.Len() != 0 {
		t.Errorf("Len after Flush = %d", l.Len())
	}
}

// Ports: Event/EventDispatcherTraitTest::testGetEventManager
// An embedded Dispatcher works from its zero value.
func TestDispatcherEventManager(t *testing.T) {
	var d Dispatcher
	m := d.EventManager()
	if m == nil || d.EventManager() != m {
		t.Fatal("EventManager does not create and keep one manager")
	}
	other := NewManager()
	d.SetEventManager(other)
	if d.EventManager() != other {
		t.Error("SetEventManager ignored")
	}
}

// Ports: Event/EventDispatcherTraitTest::testDispatchEvent
// DispatchEvent builds the event the listeners get from name, data and subject.
func TestDispatcherDispatchEvent(t *testing.T) {
	resetGlobal(t)
	type owner struct{ Dispatcher }
	o := &owner{}
	e, err := o.DispatchEvent(context.Background(), "some.event", map[string]any{"foo": "bar"}, o)
	if err != nil {
		t.Fatal(err)
	}
	if e.Subject() != o || e.Name() != "some.event" || e.Data("foo") != "bar" || len(e.AllData()) != 1 {
		t.Errorf("event = %q %v %v", e.Name(), e.Subject(), e.AllData())
	}
}
