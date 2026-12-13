package realtime_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/realtime"
)

func openTestConn(t *testing.T, dsn string) *database.Connection {
	t.Helper()
	conn, err := database.Open("test", dsn)
	if err != nil {
		t.Fatalf("database.Open: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestRealtimeMigrationsUpRollbackAndEnsureSchema(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _ string, dsn string) {
		ctx := context.Background()
		conn := openTestConn(t, dsn)

		if len(realtime.Migrations()) != 1 {
			t.Fatalf("len(Migrations()) = %d, want 1", len(realtime.Migrations()))
		}
		adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
		if err != nil {
			t.Fatalf("migrations.NewAdapter: %v", err)
		}
		if err := adapter.Connect(ctx); err != nil {
			t.Fatalf("adapter.Connect: %v", err)
		}
		out := consoletest.NewStubOutput()
		io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
		mgr := migrations.NewManager(adapter, realtime.MigrationSource(), io)
		if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
			t.Fatalf("Migrate up: %v", err)
		}
		has, err := adapter.HasTable(ctx, realtime.DefaultTable)
		if err != nil || !has {
			t.Fatalf("expected %s to exist after Migrate: has=%v err=%v", realtime.DefaultTable, has, err)
		}

		// EnsureSchema is idempotent when table already exists.
		if err := realtime.EnsureSchema(ctx, conn); err != nil {
			t.Fatalf("EnsureSchema idempotent: %v", err)
		}

		if err := mgr.Rollback(ctx, "0", false, true, false); err != nil {
			t.Fatalf("Rollback: %v", err)
		}
		hasAfter, err := adapter.HasTable(ctx, realtime.DefaultTable)
		if err != nil || hasAfter {
			t.Fatalf("expected %s to be dropped after Rollback: has=%v err=%v", realtime.DefaultTable, hasAfter, err)
		}

		// EnsureSchema recreates it cleanly.
		if err := realtime.EnsureSchema(ctx, conn); err != nil {
			t.Fatalf("EnsureSchema recreate: %v", err)
		}
		hasRecreated, err := adapter.HasTable(ctx, realtime.DefaultTable)
		if err != nil || !hasRecreated {
			t.Fatalf("expected %s to exist after EnsureSchema: has=%v err=%v", realtime.DefaultTable, hasRecreated, err)
		}
	})
}

func TestDBPollBrokerCrossHubAcrossThreeDBs(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind string, dsn string) {
		ctx := context.Background()
		connA := openTestConn(t, dsn)
		connB := openTestConn(t, dsn)

		if err := realtime.EnsureSchema(ctx, connA); err != nil {
			t.Fatalf("EnsureSchema: %v", err)
		}

		// Seed a historical event before brokerB starts; brokerB must not replay it on live Subscribe.
		brokerA, err := realtime.NewDBPollBroker(ctx, connA,
			realtime.WithDBPollInterval(15*time.Millisecond),
			realtime.WithDBPollRetention(0),
		)
		if err != nil {
			t.Fatalf("NewDBPollBroker A: %v", err)
		}
		t.Cleanup(func() { _ = brokerA.Close() })

		if err := brokerA.Publish(ctx, "articles:1", realtime.Event{ID: "old-1", Data: "stale"}); err != nil {
			t.Fatalf("Publish old: %v", err)
		}

		brokerB, err := realtime.NewDBPollBroker(ctx, connB,
			realtime.WithDBPollInterval(15*time.Millisecond),
			realtime.WithDBPollRetention(0),
		)
		if err != nil {
			t.Fatalf("NewDBPollBroker B: %v", err)
		}
		t.Cleanup(func() { _ = brokerB.Close() })

		hubA := realtime.NewHub(realtime.WithBroker(brokerA))
		hubB := realtime.NewHub(realtime.WithBroker(brokerB))
		t.Cleanup(func() { _ = hubA.Close(); _ = hubB.Close() })

		chArticles, unsubA, err := hubB.Subscribe(ctx, "articles:comments:42")
		if err != nil {
			t.Fatal(err)
		}
		defer unsubA()

		chOther, unsubO, err := hubB.Subscribe(ctx, "other")
		if err != nil {
			t.Fatal(err)
		}
		defer unsubO()

		events := []realtime.Event{
			{ID: "ev-1", Name: "created", Retry: 500 * time.Millisecond, Data: map[string]any{"kind": kind, "n": 1}},
			{ID: "ev-2", Name: "text", Data: "hello"},
			{ID: "ev-3", Name: "empty", Data: nil},
		}
		for _, ev := range events {
			if err := hubA.Publish(ctx, "articles:comments:42", ev); err != nil {
				t.Fatalf("Publish %s: %v", ev.ID, err)
			}
		}

		for _, want := range events {
			select {
			case got := <-chArticles:
				if got.ID != want.ID || got.Name != want.Name || got.Retry != want.Retry || got.Timestamp.IsZero() {
					t.Fatalf("got %+v, want ID=%q Name=%q Retry=%v", got, want.ID, want.Name, want.Retry)
				}
				if want.Data == nil && got.Data != nil {
					t.Fatalf("expected nil data, got %#v", got.Data)
				}
				if want.ID == "ev-2" && got.Data != "hello" {
					t.Fatalf("expected string data hello, got %#v", got.Data)
				}
			case <-time.After(3 * time.Second):
				t.Fatalf("timed out waiting for %s on %s", want.ID, kind)
			}
		}

		select {
		case unexpected := <-chOther:
			t.Fatalf("other topic received unexpected event: %+v", unexpected)
		case <-time.After(40 * time.Millisecond):
		}
	})
}

func TestDBPollBrokerTransactionalAndPrune(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _ string, dsn string) {
		ctx := context.Background()
		conn := openTestConn(t, dsn)

		now := time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)
		broker, err := realtime.NewDBPollBroker(ctx, conn,
			realtime.WithDBPollEnsureSchema(true),
			realtime.WithDBPollInterval(15*time.Millisecond),
			realtime.WithDBPollRetention(1*time.Minute),
			realtime.WithDBPollClock(func() time.Time { return now }),
		)
		if err != nil {
			t.Fatalf("NewDBPollBroker: %v", err)
		}
		t.Cleanup(func() { _ = broker.Close() })

		hub := realtime.NewHub(realtime.WithBroker(broker))
		t.Cleanup(func() { _ = hub.Close() })

		ch, unsub, err := hub.Subscribe(ctx, "tx:topic")
		if err != nil {
			t.Fatal(err)
		}
		defer unsub()

		// Rolled-back transactional publish is never delivered.
		rollbackSentinel := errors.New("abort tx")
		err = conn.Transactional(ctx, func(txCtx context.Context) error {
			if pubErr := hub.Publish(txCtx, "tx:topic", realtime.Event{ID: "rolled-back", Data: "never"}); pubErr != nil {
				return pubErr
			}
			return rollbackSentinel
		})
		if !errors.Is(err, rollbackSentinel) {
			t.Fatalf("unexpected tx error: %v", err)
		}
		select {
		case got := <-ch:
			t.Fatalf("received event from rolled-back tx: %+v", got)
		case <-time.After(50 * time.Millisecond):
		}

		// Committed transactional publish IS delivered.
		err = conn.Transactional(ctx, func(txCtx context.Context) error {
			return hub.Publish(txCtx, "tx:topic", realtime.Event{
				ID:        "committed-1",
				Data:      "yes",
				Timestamp: now.Add(-2 * time.Minute),
			})
		})
		if err != nil {
			t.Fatalf("committed tx: %v", err)
		}
		select {
		case got := <-ch:
			if got.ID != "committed-1" || got.Data != "yes" {
				t.Fatalf("got %+v, want committed-1", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for committed tx event")
		}

		// Publish a recent event and verify Prune removes only the older row.
		if err := hub.Publish(ctx, "tx:topic", realtime.Event{
			ID:        "fresh-1",
			Data:      "keep",
			Timestamp: now,
		}); err != nil {
			t.Fatalf("Publish fresh: %v", err)
		}
		select {
		case got := <-ch:
			if got.ID != "fresh-1" {
				t.Fatalf("got %+v, want fresh-1", got)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for fresh-1")
		}

		pruned, err := broker.Prune(ctx)
		if err != nil {
			t.Fatalf("Prune: %v", err)
		}
		if pruned != 1 {
			t.Fatalf("Prune deleted %d rows, want 1", pruned)
		}

		rows, err := conn.Query(ctx, fmt.Sprintf("SELECT COUNT(*) FROM %s", conn.QuoteIdentifier(realtime.DefaultTable)))
		if err != nil {
			t.Fatalf("count remaining: %v", err)
		}
		defer func() { _ = rows.Close() }()
		var remaining int
		if rows.Next() {
			if err := rows.Scan(&remaining); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if remaining != 1 {
			t.Fatalf("remaining rows after Prune = %d, want 1", remaining)
		}
	})
}

func TestDBPollBrokerBatchingCustomTableAndErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := realtime.NewDBPollBroker(ctx, nil); !errors.Is(err, realtime.ErrNilConnection) {
		t.Fatalf("nil conn err = %v, want ErrNilConnection", err)
	}

	dsn := testdb.New(t, "sqlite")
	conn := openTestConn(t, dsn)

	broker, err := realtime.NewDBPollBroker(ctx, conn,
		realtime.WithDBPollTable("custom_rt_events"),
		realtime.WithDBPollEnsureSchema(true),
		realtime.WithDBPollInterval(15*time.Millisecond),
		realtime.WithDBPollBatchSize(3),
		realtime.WithDBPollRetention(0),
	)
	if err != nil {
		t.Fatalf("NewDBPollBroker custom: %v", err)
	}
	defer func() { _ = broker.Close() }()

	if pruned, err := broker.Prune(ctx); err != nil || pruned != 0 {
		t.Fatalf("Prune with retention=0 = (%d, %v), want (0, nil)", pruned, err)
	}

	ch, unsub, err := broker.Subscribe(ctx, "batch")
	if err != nil {
		t.Fatal(err)
	}
	defer unsub()

	const total = 10
	for i := 1; i <= total; i++ {
		if err := broker.Publish(ctx, "batch", realtime.Event{ID: fmt.Sprintf("b-%d", i), Data: i}); err != nil {
			t.Fatalf("Publish %d: %v", i, err)
		}
	}

	for i := 1; i <= total; i++ {
		select {
		case got := <-ch:
			if got.ID != fmt.Sprintf("b-%d", i) {
				t.Fatalf("got ID=%q, want b-%d", got.ID, i)
			}
		case <-time.After(2 * time.Second):
			t.Fatalf("timed out waiting for batch event %d", i)
		}
	}

	if err := broker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := broker.Close(); err != nil {
		t.Fatal(err)
	}
	if err := broker.Publish(ctx, "batch", realtime.Event{Data: "late"}); !errors.Is(err, realtime.ErrBrokerClosed) {
		t.Fatalf("Publish after Close = %v, want ErrBrokerClosed", err)
	}
	if _, _, err := broker.Subscribe(ctx, "batch"); !errors.Is(err, realtime.ErrBrokerClosed) {
		t.Fatalf("Subscribe after Close = %v, want ErrBrokerClosed", err)
	}
}
