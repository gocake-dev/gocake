package events

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/event"
)

func TestOrdersAnnounceAndVeto(t *testing.T) {
	ctx := context.Background()
	orders := &Orders{}
	audit := &Audit{}
	orders.EventManager().Subscribe(audit).On("Order.beforePlace", Limit(100))

	if err := orders.Place(ctx, &Order{ID: 1, Total: 40}); err != nil {
		t.Fatal(err)
	}
	if err := orders.Place(ctx, &Order{ID: 2, Total: 400}); !errors.Is(err, ErrRejected) {
		t.Fatalf("Place over the limit = %v", err)
	}
	want := []string{"placing order 1", "placed order 1 for 40", "placing order 2"}
	if !slices.Equal(audit.Lines, want) {
		t.Errorf("audit = %q", audit.Lines)
	}

	orders.EventManager().Unsubscribe(audit)
	if err := orders.Place(ctx, &Order{ID: 3, Total: 1}); err != nil {
		t.Fatal(err)
	}
	if len(audit.Lines) != 3 {
		t.Errorf("unsubscribed audit still heard: %q", audit.Lines)
	}
}

func TestGlobalListenerHearsEveryManager(t *testing.T) {
	old := event.Instance()
	t.Cleanup(func() { event.SetInstance(old) })
	global := event.SetInstance(event.NewManager())
	global.SetEventList(event.NewList())

	if err := (&Orders{}).Place(context.Background(), &Order{ID: 7}); err != nil {
		t.Fatal(err)
	}
	if !global.EventList().HasEvent("Order.afterPlace") {
		t.Error("the global list missed the order")
	}
}
