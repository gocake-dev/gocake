// Package events is the sample of the Events page: an order service that
// announces what it does, a subscriber that keeps an audit trail, and a
// listener that may veto an order.
package events

import (
	"context"
	"errors"
	"fmt"

	"github.com/gocake-dev/gocake/event"
)

// Order is the subject of the order events.
type Order struct {
	ID    int
	Total int
}

// Orders places orders and announces them through its own event manager.
type Orders struct {
	event.Dispatcher
}

// ErrRejected is returned by Place when a listener vetoed the order.
var ErrRejected = errors.New("order rejected")

// Place dispatches Order.beforePlace, which a listener may stop to refuse the
// order, then Order.afterPlace.
func (s *Orders) Place(ctx context.Context, o *Order) error {
	before, err := s.DispatchEvent(ctx, "Order.beforePlace", nil, o)
	if err != nil {
		return err
	}
	if before.IsStopped() {
		return fmt.Errorf("%w: %v", ErrRejected, before.Result())
	}
	_, err = s.DispatchEvent(ctx, "Order.afterPlace", map[string]any{"total": o.Total}, o)
	return err
}

// Audit is a subscriber: it attaches its listeners with Subscribe and
// detaches them all with Unsubscribe.
type Audit struct {
	Lines []string
}

// ImplementedEvents binds the audit's listeners to the order events; the
// first runs early, before the listeners at the default priority.
func (a *Audit) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind("Order.beforePlace", event.Func(a.before), event.Priority(1)),
		event.Bind("Order.afterPlace", event.Func(a.after)),
	}
}

func (a *Audit) before(_ context.Context, e *event.Event) error {
	a.Lines = append(a.Lines, fmt.Sprintf("placing order %d", e.Subject().(*Order).ID))
	return nil
}

func (a *Audit) after(_ context.Context, e *event.Event) error {
	a.Lines = append(a.Lines, fmt.Sprintf("placed order %d for %v", e.Subject().(*Order).ID, e.Data("total")))
	return nil
}

// Limit refuses orders above a total: a result of false stops the event.
func Limit(max int) event.Listener {
	return event.Func(func(_ context.Context, e *event.Event) error {
		if e.Subject().(*Order).Total > max {
			e.SetResult(false)
		}
		return nil
	})
}
