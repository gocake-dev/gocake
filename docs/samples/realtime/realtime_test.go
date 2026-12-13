package realtimesamples

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/realtime"
)

type sseApp struct {
	hub *realtime.Hub
}

func (a *sseApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue { return q }

func (a *sseApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	if req.Path() == "/ws" {
		return ServeRoomWebSocket(a.hub, req, "42", []string{"https://app.example.com"})
	}
	return StreamArticleComments(a.hub, req, "42", func(_ context.Context, lastID string) ([]realtime.Event, error) {
		if lastID == "evt-0" {
			return []realtime.Event{{ID: "evt-1", Name: "comment.created", Data: "missed"}}, nil
		}
		return nil, nil
	})
}

func TestRealtimeSamples(t *testing.T) {
	ctx := context.Background()

	hub, err := NewInMemoryHub(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = hub.Close() })

	srv := cakehttp.NewServer(&sseApp{hub: hub}, cakehttp.ServerConfig{WriteTimeout: 50 * time.Millisecond}, nil)
	srvCtx, cancelSrv := context.WithCancel(ctx)
	addrs := make(chan net.Addr, 1)
	done := make(chan error, 1)
	go func() {
		done <- srv.ListenAndServe(srvCtx, "127.0.0.1:0", func(a net.Addr) { addrs <- a })
	}()
	addr := (<-addrs).String()
	t.Cleanup(func() {
		cancelSrv()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})

	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/sse", nil)
	req.Header.Set("Last-Event-ID", "evt-0")
	resp, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()

	if err := hub.Publish(ctx, "articles:comments:42", realtime.Event{ID: "evt-2", Name: "comment.created", Data: "live"}); err != nil {
		t.Fatal(err)
	}

	reader := bufio.NewReader(resp.Body)
	var collected strings.Builder
	for !strings.Contains(collected.String(), "id: evt-2") || !strings.Contains(collected.String(), "data: live\n\n") {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		collected.WriteString(line)
	}
	out := collected.String()
	if !strings.Contains(out, "retry: 3000") || !strings.Contains(out, "id: evt-1") || !strings.Contains(out, "id: evt-2") {
		t.Fatalf("unexpected SSE stream output:\n%s", out)
	}

	// WebSocket sample: reject disallowed Origin with 403, then exchange typed JSON over allowed Origin.
	_, wsRejectedResp, wsRejectErr := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"https://evil.example.com"}},
	})
	if wsRejectErr == nil || wsRejectedResp == nil || wsRejectedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for disallowed WebSocket origin, got resp=%v err=%v", wsRejectedResp, wsRejectErr)
	}

	wsConn, _, err := websocket.Dial(ctx, "ws://"+addr+"/ws", &websocket.DialOptions{
		HTTPHeader: http.Header{"Origin": {"https://app.example.com"}},
	})
	if err != nil {
		t.Fatalf("WebSocket dial: %v", err)
	}
	if err := wsjson.Write(ctx, wsConn, ChatMessage{Author: "Ada", Body: "hi ws"}); err != nil {
		_ = wsConn.CloseNow()
		t.Fatalf("wsjson.Write: %v", err)
	}
	var wsEv realtime.Event
	if err := wsjson.Read(ctx, wsConn, &wsEv); err != nil {
		_ = wsConn.CloseNow()
		t.Fatalf("wsjson.Read: %v", err)
	}
	if wsEv.Name != "chat.message" {
		_ = wsConn.CloseNow()
		t.Fatalf("unexpected WebSocket event: %+v", wsEv)
	}
	_ = wsConn.Close(websocket.StatusNormalClosure, "done")

	// PostgresBroker sample across two independent Hub instances.
	pgDSN := testdb.New(t, "postgres")
	pgHub1, err := NewPostgresHub(ctx, pgDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pgHub1.Close() })

	pgHub2, err := NewPostgresHub(ctx, pgDSN)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = pgHub2.Close() })

	pgCh, pgUnsub, err := pgHub2.Subscribe(ctx, "articles:comments:42")
	if err != nil {
		t.Fatal(err)
	}
	defer pgUnsub()

	if err := pgHub1.Publish(ctx, "articles:comments:42", realtime.Event{ID: "pg-1", Data: "pg-ok"}); err != nil {
		t.Fatal(err)
	}
	select {
	case ev := <-pgCh:
		if ev.ID != "pg-1" || ev.Data != "pg-ok" {
			t.Fatalf("unexpected postgres event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for PostgresHub event")
	}

	// DBPollBroker sample across SQLite, MySQL/MariaDB, and PostgreSQL.
	testdb.Run(t, func(t *testing.T, _ string, dsn string) {
		connA, err := database.Open("test", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connA.Close() })

		connB, err := database.Open("test", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = connB.Close() })

		dbHub1, err := NewDBPollHub(ctx, connA)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = dbHub1.Close() })

		dbHub2, err := NewDBPollHub(ctx, connB)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = dbHub2.Close() })

		dbCh, dbUnsub, err := dbHub2.Subscribe(ctx, "articles:comments:42")
		if err != nil {
			t.Fatal(err)
		}
		defer dbUnsub()

		if err := dbHub1.Publish(ctx, "articles:comments:42", realtime.Event{ID: "db-1", Data: "db-ok"}); err != nil {
			t.Fatal(err)
		}
		select {
		case ev := <-dbCh:
			if ev.ID != "db-1" || ev.Data != "db-ok" {
				t.Fatalf("unexpected dbpoll event: %+v", ev)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("timed out waiting for DBPollHub event")
		}
	})
}
