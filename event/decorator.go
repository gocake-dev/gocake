package event

import (
	"context"
	"errors"
	"reflect"
	"slices"
)

// ConditionDecorator calls its listener only when If (if set) reports true
// and Unless (if set) reports false (CakePHP's ConditionDecorator). Attach a
// pointer to it, so that it can be detached again.
type ConditionDecorator struct {
	Listener Listener
	If       func(*Event) bool
	Unless   func(*Event) bool
}

// CanTrigger reports whether the decorator calls its listener for e.
func (d *ConditionDecorator) CanTrigger(e *Event) bool {
	if d.If != nil && !d.If(e) {
		return false
	}
	return d.Unless == nil || !d.Unless(e)
}

// HandleEvent calls the listener when CanTrigger allows it.
func (d *ConditionDecorator) HandleEvent(ctx context.Context, e *Event) error {
	if !d.CanTrigger(e) {
		return nil
	}
	return d.Listener.HandleEvent(ctx, e)
}

// ErrMissingSubjectFilter is returned by NewSubjectFilter without allowed
// subjects.
var ErrMissingSubjectFilter = errors.New("event: missing subject filter options")

// SubjectFilterDecorator calls its listener only for events whose subject
// has one of the allowed types (CakePHP's SubjectFilterDecorator, which
// compares class names). Make it with NewSubjectFilter.
type SubjectFilterDecorator struct {
	listener Listener
	allowed  []reflect.Type
}

// NewSubjectFilter returns a decorator of l that lets through the events
// whose subject has the type of one of the examples, which may be typed nil
// pointers: NewSubjectFilter(l, (*Article)(nil)).
func NewSubjectFilter(l Listener, examples ...any) (*SubjectFilterDecorator, error) {
	if len(examples) == 0 {
		return nil, ErrMissingSubjectFilter
	}
	d := &SubjectFilterDecorator{listener: l}
	for _, x := range examples {
		d.allowed = append(d.allowed, reflect.TypeOf(x))
	}
	return d, nil
}

// CanTrigger reports whether e's subject has an allowed type; an event
// without a subject never has.
func (d *SubjectFilterDecorator) CanTrigger(e *Event) bool {
	if e.subject == nil {
		return false
	}
	return slices.Contains(d.allowed, reflect.TypeOf(e.subject))
}

// HandleEvent calls the listener when CanTrigger allows it.
func (d *SubjectFilterDecorator) HandleEvent(ctx context.Context, e *Event) error {
	if !d.CanTrigger(e) {
		return nil
	}
	return d.listener.HandleEvent(ctx, e)
}
