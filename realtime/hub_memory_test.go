package realtime_test

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/realtime"
)

func TestMemoryBrokerAndHubBasic(t *testing.T) {
	ctx := context.Background()
	hub := realtime.NewHub()
	t.Cleanup(func() { _ = hub.Close() })

	if _, ok := hub.Broker().(*realtime.MemoryBroker); !ok {
		t.Fatalf("default broker type = %T, want *realtime.MemoryBroker", hub.Broker())
	}

	if err := hub.Publish(ctx, "", realtime.Event{Data: "x"}); !errors.Is(err, realtime.ErrEmptyTopic) {
		t.Fatalf("empty topic Publish err = %v, want ErrEmptyTopic", err)
	}
	if _, _, err := hub.Subscribe(ctx, ""); !errors.Is(err, realtime.ErrEmptyTopic) {
		t.Fatalf("empty topic Subscribe err = %v, want ErrEmptyTopic", err)
	}

	ch1, unsub1, err := hub.Subscribe(ctx, "orders")
	if err != nil {
		t.Fatalf("Subscribe 1: %v", err)
	}
	ch2, unsub2, err := hub.Subscribe(ctx, "orders")
	if err != nil {
		t.Fatalf("Subscribe 2: %v", err)
	}
	chOther, unsubOther, err := hub.Subscribe(ctx, "alerts")
	if err != nil {
		t.Fatalf("Subscribe other: %v", err)
	}
	defer unsubOther()

	mem := hub.Broker().(*realtime.MemoryBroker)
	if got := mem.SubscriberCount("orders"); got != 2 {
		t.Fatalf("SubscriberCount(orders) = %d, want 2", got)
	}

	want := realtime.Event{
		ID:   "evt-1",
		Name: "order.created",
		Data: map[string]any{"order_id": 42},
	}
	if err := hub.Publish(ctx, "orders", want); err != nil {
		t.Fatalf("Publish: %v", err)
	}

	for i, ch := range []<-chan realtime.Event{ch1, ch2} {
		select {
		case got := <-ch:
			if got.ID != want.ID || got.Name != want.Name || got.Timestamp.IsZero() {
				t.Fatalf("sub %d got %+v, want ID=%q Name=%q with timestamp", i+1, got, want.ID, want.Name)
			}
		case <-time.After(time.Second):
			t.Fatalf("sub %d timed out waiting for event", i+1)
		}
	}

	select {
	case unexpected := <-chOther:
		t.Fatalf("alerts topic received unexpected event: %+v", unexpected)
	case <-time.After(30 * time.Millisecond):
	}

	// Unsubscribe is idempotent and closes the subscriber channel.
	unsub1()
	unsub1()
	if _, ok := <-ch1; ok {
		t.Fatal("expected unsubscribed channel to be closed")
	}
	if got := mem.SubscriberCount("orders"); got != 1 {
		t.Fatalf("SubscriberCount(orders) after unsub1 = %d, want 1", got)
	}

	// Publishing still reaches remaining subscriber.
	if err := hub.Publish(ctx, "orders", realtime.Event{ID: "evt-2", Data: "second"}); err != nil {
		t.Fatalf("Publish second: %v", err)
	}
	select {
	case got := <-ch2:
		if got.ID != "evt-2" {
			t.Fatalf("sub 2 got ID=%q, want evt-2", got.ID)
		}
	case <-time.After(time.Second):
		t.Fatal("sub 2 timed out waiting for second event")
	}

	// Close is idempotent and shuts down active subscriptions.
	if err := hub.Close(); err != nil {
		t.Fatalf("Close 1: %v", err)
	}
	if err := hub.Close(); err != nil {
		t.Fatalf("Close 2: %v", err)
	}
	unsub2()
	if _, ok := <-ch2; ok {
		t.Fatal("expected channel to be closed after Hub.Close")
	}
	if err := hub.Publish(ctx, "orders", realtime.Event{Data: "late"}); !errors.Is(err, realtime.ErrHubClosed) {
		t.Fatalf("Publish after Close err = %v, want ErrHubClosed", err)
	}
	if _, _, err := hub.Subscribe(ctx, "orders"); !errors.Is(err, realtime.ErrHubClosed) {
		t.Fatalf("Subscribe after Close err = %v, want ErrHubClosed", err)
	}
}

func TestMemoryBrokerSlowConsumerNonBlockingAndRace(t *testing.T) {
	ctx := context.Background()

	t.Run("drop oldest", func(t *testing.T) {
		b := realtime.NewMemoryBroker(realtime.WithMemoryBufferSize(2), realtime.WithMemoryDropOldest(true))
		t.Cleanup(func() { _ = b.Close() })

		slowCh, unsubSlow, err := b.Subscribe(ctx, "ticks")
		if err != nil {
			t.Fatal(err)
		}
		defer unsubSlow()

		const total = 50
		for i := 1; i <= total; i++ {
			if err := b.Publish(ctx, "ticks", realtime.Event{ID: fmt.Sprintf("%d", i), Data: i}); err != nil {
				t.Fatalf("Publish %d: %v", i, err)
			}
		}
		if b.Dropped() == 0 {
			t.Fatal("expected Dropped() > 0 for slow consumer")
		}

		var got []int
		for range 2 {
			ev := <-slowCh
			got = append(got, ev.Data.(int))
		}
		if got[0] != total-1 || got[1] != total {
			t.Fatalf("dropOldest buffered = %v, want [%d %d]", got, total-1, total)
		}
	})

	t.Run("drop newest", func(t *testing.T) {
		b := realtime.NewMemoryBroker(realtime.WithMemoryBufferSize(2), realtime.WithMemoryDropOldest(false))
		t.Cleanup(func() { _ = b.Close() })

		slowCh, unsubSlow, err := b.Subscribe(ctx, "ticks")
		if err != nil {
			t.Fatal(err)
		}
		defer unsubSlow()

		for i := 1; i <= 20; i++ {
			if err := b.Publish(ctx, "ticks", realtime.Event{ID: fmt.Sprintf("%d", i), Data: i}); err != nil {
				t.Fatalf("Publish %d: %v", i, err)
			}
		}
		if b.Dropped() != 18 {
			t.Fatalf("Dropped() = %d, want 18", b.Dropped())
		}

		var got []int
		for range 2 {
			ev := <-slowCh
			got = append(got, ev.Data.(int))
		}
		if got[0] != 1 || got[1] != 2 {
			t.Fatalf("dropNewest buffered = %v, want [1 2]", got)
		}
	})

	t.Run("concurrent pub sub unsub under race", func(t *testing.T) {
		hub := realtime.NewHub(
			realtime.WithBufferSize(8),
			realtime.WithHeartbeat(25*time.Millisecond),
			realtime.WithLogger(slog.New(slog.DiscardHandler)),
		)

		var (
			wg       sync.WaitGroup
			received atomic.Int64
		)

		// Dedicated fast consumer.
		fastCh, unsubFast, err := hub.Subscribe(ctx, "stream")
		if err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range fastCh {
				received.Add(1)
			}
		}()

		// Churning subscribers.
		for range 8 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 20 {
					ch, unsub, err := hub.Subscribe(ctx, "stream")
					if err != nil {
						return
					}
					select {
					case <-ch:
					case <-time.After(2 * time.Millisecond):
					}
					unsub()
				}
			}()
		}

		// Concurrent publishers.
		var pubWG sync.WaitGroup
		for g := range 6 {
			pubWG.Add(1)
			go func(worker int) {
				defer pubWG.Done()
				for i := range 50 {
					_ = hub.Publish(ctx, "stream", realtime.Event{
						ID:   fmt.Sprintf("%d-%d", worker, i),
						Data: i,
					})
				}
			}(g)
		}

		pubWG.Wait()
		unsubFast()
		_ = hub.Close()
		wg.Wait()

		if received.Load() == 0 {
			t.Fatal("expected fast consumer to receive events")
		}
	})
}

type stubBroker struct {
	mu      sync.Mutex
	closed  bool
	subs    int
	publish func(ctx context.Context, topic string, ev realtime.Event) error
}

func (s *stubBroker) Publish(ctx context.Context, topic string, ev realtime.Event) error {
	if s.publish != nil {
		return s.publish(ctx, topic, ev)
	}
	return nil
}

func (s *stubBroker) Subscribe(_ context.Context, _ string) (<-chan realtime.Event, func(), error) {
	s.mu.Lock()
	s.subs++
	s.mu.Unlock()
	ch := make(chan realtime.Event)
	return ch, sync.OnceFunc(func() { close(ch) }), nil
}

func (s *stubBroker) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}

func TestHubWithCustomBroker(t *testing.T) {
	stub := &stubBroker{}
	hub := realtime.NewHub(realtime.WithBroker(stub), realtime.WithBufferSize(16), realtime.WithHeartbeat(0))
	if hub.Broker() != stub {
		t.Fatal("Hub.Broker() did not return custom broker")
	}

	var gotEvent realtime.Event
	stub.publish = func(_ context.Context, topic string, ev realtime.Event) error {
		if topic != "custom" {
			t.Fatalf("topic = %q, want custom", topic)
		}
		gotEvent = ev
		return nil
	}
	if err := hub.Publish(context.Background(), "custom", realtime.Event{Name: "ping", Data: "ok"}); err != nil {
		t.Fatal(err)
	}
	if gotEvent.Timestamp.IsZero() || gotEvent.Name != "ping" {
		t.Fatalf("unexpected published event: %+v", gotEvent)
	}

	ch, unsub, err := hub.Subscribe(context.Background(), "custom")
	if err != nil {
		t.Fatal(err)
	}
	unsub()
	if _, ok := <-ch; ok {
		t.Fatal("expected stub channel to close on unsub")
	}
	if err := hub.Close(); err != nil {
		t.Fatal(err)
	}
	if !stub.closed {
		t.Fatal("expected Hub.Close to close custom broker")
	}
}
