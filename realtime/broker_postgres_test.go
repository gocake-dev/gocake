package realtime_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/realtime"
)

func TestPostgresBrokerValidation(t *testing.T) {
	ctx := context.Background()
	if _, err := realtime.NewPostgresBroker(ctx, ""); !errors.Is(err, realtime.ErrMissingPostgresDSN) {
		t.Fatalf("empty DSN err = %v, want ErrMissingPostgresDSN", err)
	}
	if _, err := realtime.NewPostgresBroker(ctx, "postgres://gocake:gocake@127.0.0.1:5432/postgres", realtime.WithPostgresChannel("bad;drop")); !errors.Is(err, realtime.ErrInvalidPostgresChannel) {
		t.Fatalf("invalid channel err = %v, want ErrInvalidPostgresChannel", err)
	}
}

func TestPostgresBrokerCrossHubFanoutAndArbitraryTopics(t *testing.T) {
	dsn := testdb.New(t, "postgres")
	ctx := context.Background()

	brokerA, err := realtime.NewPostgresBroker(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPostgresBroker A: %v", err)
	}
	t.Cleanup(func() { _ = brokerA.Close() })

	brokerB, err := realtime.NewPostgresBroker(ctx, dsn)
	if err != nil {
		t.Fatalf("NewPostgresBroker B: %v", err)
	}
	t.Cleanup(func() { _ = brokerB.Close() })

	hubA := realtime.NewHub(realtime.WithBroker(brokerA))
	t.Cleanup(func() { _ = hubA.Close() })

	hubB := realtime.NewHub(realtime.WithBroker(brokerB))
	t.Cleanup(func() { _ = hubB.Close() })

	topics := []string{
		"articles:comments:42",
		"tenant:org_1234567890:workspace:abcdef:articles:comments:thread_9876543210:updates",
		"a'; DROP TABLE users; --",
	}

	subs := make(map[string]<-chan realtime.Event, len(topics))
	for _, topic := range topics {
		ch, unsub, subErr := hubB.Subscribe(ctx, topic)
		if subErr != nil {
			t.Fatalf("Subscribe(%q): %v", topic, subErr)
		}
		t.Cleanup(unsub)
		subs[topic] = ch
	}

	for i, topic := range topics {
		ev := realtime.Event{
			ID:    fmt.Sprintf("pg-%d", i+1),
			Name:  "comment.added",
			Retry: 2 * time.Second,
			Data:  map[string]any{"topic": topic, "seq": i + 1},
		}
		if err := hubA.Publish(ctx, topic, ev); err != nil {
			t.Fatalf("Publish(%q): %v", topic, err)
		}
	}

	for i, topic := range topics {
		select {
		case got := <-subs[topic]:
			if got.ID != fmt.Sprintf("pg-%d", i+1) || got.Name != "comment.added" || got.Retry != 2*time.Second {
				t.Fatalf("topic %q got %+v", topic, got)
			}
			m, ok := got.Data.(map[string]any)
			if !ok || m["topic"] != topic {
				t.Fatalf("topic %q got data %#v", topic, got.Data)
			}
		case <-time.After(3 * time.Second):
			t.Fatalf("timed out waiting for event on topic %q across hubs", topic)
		}
	}
}

func TestPostgresBrokerListenerReconnectAndConcurrency(t *testing.T) {
	dsn := testdb.New(t, "postgres")
	ctx := context.Background()

	pubBroker, err := realtime.NewPostgresBroker(ctx, dsn, realtime.WithPostgresChannel("gocake_rt_custom"))
	if err != nil {
		t.Fatalf("NewPostgresBroker pub: %v", err)
	}
	t.Cleanup(func() { _ = pubBroker.Close() })

	subBroker, err := realtime.NewPostgresBroker(ctx, dsn,
		realtime.WithPostgresChannel("gocake_rt_custom"),
		realtime.WithPostgresReconnectBackoff(15*time.Millisecond, 60*time.Millisecond),
	)
	if err != nil {
		t.Fatalf("NewPostgresBroker sub: %v", err)
	}
	t.Cleanup(func() { _ = subBroker.Close() })

	hubPub := realtime.NewHub(realtime.WithBroker(pubBroker))
	hubSub := realtime.NewHub(realtime.WithBroker(subBroker))
	t.Cleanup(func() { _ = hubPub.Close(); _ = hubSub.Close() })

	ch, unsub, err := hubSub.Subscribe(ctx, "reconnect:topic")
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	// Terminate the active LISTEN backend connection to trigger reconnect loop.
	adminConn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatalf("admin connect: %v", err)
	}
	defer func() { _ = adminConn.Close(ctx) }()

	var terminated int
	err = adminConn.QueryRow(ctx,
		`SELECT count(*) FROM (
			SELECT pg_terminate_backend(pid)
			FROM pg_stat_activity
			WHERE datname = current_database()
			  AND pid <> pg_backend_pid()
			  AND query LIKE 'LISTEN%'
		) t`,
	).Scan(&terminated)
	if err != nil {
		t.Fatalf("terminate LISTEN backend: %v", err)
	}
	if terminated == 0 {
		t.Fatal("expected at least one LISTEN backend connection to terminate")
	}

	// Publish until the reconnected listener delivers a post-reconnect event.
	deadline := time.Now().Add(4 * time.Second)
	var received bool
	for i := 0; time.Now().Before(deadline) && !received; i++ {
		_ = hubPub.Publish(ctx, "reconnect:topic", realtime.Event{
			ID:   fmt.Sprintf("after-%d", i),
			Data: "back-online",
		})
		select {
		case ev := <-ch:
			if ev.Data == "back-online" {
				received = true
			}
		case <-time.After(40 * time.Millisecond):
		}
	}
	if !received {
		t.Fatal("PostgresBroker did not recover and deliver event after listener backend termination")
	}

	// Concurrent publishers under -race.
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range 10 {
				if err := hubPub.Publish(ctx, "reconnect:topic", realtime.Event{
					ID:   fmt.Sprintf("c-%d-%d", worker, i),
					Data: i,
				}); err != nil {
					t.Errorf("concurrent Publish: %v", err)
				}
			}
		}(g)
	}
	wg.Wait()

	if err := pubBroker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := pubBroker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := pubBroker.Publish(ctx, "reconnect:topic", realtime.Event{Data: "late"}); !errors.Is(err, realtime.ErrBrokerClosed) {
		t.Fatalf("Publish after Close = %v, want ErrBrokerClosed", err)
	}
	if _, _, err := pubBroker.Subscribe(ctx, "reconnect:topic"); !errors.Is(err, realtime.ErrBrokerClosed) {
		t.Fatalf("Subscribe after Close = %v, want ErrBrokerClosed", err)
	}
}
