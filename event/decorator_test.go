package event

import (
	"context"
	"errors"
	"testing"
)

// Ports: Event/Decorator/ConditionDecoratorTest::testCanTriggerIf
// A conditional listener runs only when the event's data allows it.
func TestConditionDecoratorIf(t *testing.T) {
	called := 0
	d := &ConditionDecorator{
		Listener: Func(func(context.Context, *Event) error { called++; return nil }),
		If:       func(e *Event) bool { b, _ := e.Data("canTrigger").(bool); return b },
	}
	e := New("decorator.test", &subjectType{}, nil)
	if d.CanTrigger(e) {
		t.Error("CanTrigger without canTrigger")
	}
	if err := d.HandleEvent(context.Background(), e); err != nil || called != 0 {
		t.Errorf("HandleEvent = %v, called %d", err, called)
	}
	e = New("decorator.test", &subjectType{}, map[string]any{"canTrigger": true})
	if !d.CanTrigger(e) {
		t.Error("CanTrigger false with canTrigger")
	}
	if err := d.HandleEvent(context.Background(), e); err != nil || called != 1 {
		t.Errorf("HandleEvent = %v, called %d", err, called)
	}

	d.Unless = func(*Event) bool { return true }
	if d.CanTrigger(e) {
		t.Error("Unless true did not prevent the call")
	}
	if !(&ConditionDecorator{Listener: d.Listener}).CanTrigger(e) {
		t.Error("a decorator without conditions does not trigger")
	}
}

// Ports: Event/Decorator/ConditionDecoratorTest::testCascadingEvents
// A decorated listener that does not trigger leaves the event to the next one.
func TestConditionDecoratorCascading(t *testing.T) {
	g := resetGlobal(t)
	inc := func(e *Event) { e.SetData("counter", e.Data("counter").(int)+1) }
	g.On("decorator.test2", &ConditionDecorator{
		Listener: Func(func(_ context.Context, e *Event) error { inc(e); return nil }),
		If:       func(*Event) bool { return false },
	})
	g.On("decorator.test2", Func(func(_ context.Context, e *Event) error {
		inc(e)
		e.SetResult(false)
		return nil
	}))
	e := New("decorator.test2", &subjectType{}, map[string]any{"counter": 1})
	if err := g.Dispatch(context.Background(), e); err != nil {
		t.Fatal(err)
	}
	if e.Data("counter") != 2 {
		t.Errorf("counter = %v", e.Data("counter"))
	}
}

// otherSubject is a subject type the filter does not allow.
type otherSubject struct{}

// Ports: Event/Decorator/SubjectFilterDecoratorTest::testCanTrigger
// A listener can be limited to events about one kind of subject.
func TestSubjectFilterDecorator(t *testing.T) {
	called := 0
	l := Func(func(context.Context, *Event) error { called++; return nil })
	e := New("decorator.test", &subjectType{}, nil)

	d, err := NewSubjectFilter(l, (*subjectType)(nil))
	if err != nil {
		t.Fatal(err)
	}
	if !d.CanTrigger(e) {
		t.Error("allowed subject refused")
	}
	if err := d.HandleEvent(context.Background(), e); err != nil || called != 1 {
		t.Errorf("HandleEvent = %v, called %d", err, called)
	}

	d, err = NewSubjectFilter(l, (*otherSubject)(nil), subjectType{})
	if err != nil {
		t.Fatal(err)
	}
	if d.CanTrigger(e) {
		t.Error("other subject allowed (a value type is not its pointer)")
	}
	if err := d.HandleEvent(context.Background(), e); err != nil || called != 1 {
		t.Errorf("HandleEvent = %v, called %d", err, called)
	}
	if d.CanTrigger(New("decorator.test", nil, nil)) {
		t.Error("an event without a subject passed the filter")
	}
	if _, err := NewSubjectFilter(l); !errors.Is(err, ErrMissingSubjectFilter) {
		t.Errorf("NewSubjectFilter() = %v", err)
	}
}
