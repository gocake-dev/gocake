---
title: "Realtime, SSE & WebSockets"
linkTitle: "Realtime, SSE & WebSockets"
group: "Digging Deeper"
weight: 55
description: "Pub/sub Hub with MemoryBroker, PostgreSQL LISTEN/NOTIFY PostgresBroker, cross-DB DBPollBroker, pure-Go Server-Sent Events (SSE), and hardened WebSockets."
---

The package `github.com/gocake-dev/gocake/realtime` provides concurrency-safe
pub/sub event delivery, pure-Go Server-Sent Events (SSE), and RFC 6455
WebSockets on top of `cakehttp`'s post-middleware streaming and upgrade
handoffs (`SetStreamHandler`, `SetUpgrade`, and `SetDisableWriteTimeout`).

| Feature | API |
|---|---|
| Hub & Events | `realtime.NewHub`, `realtime.Event`, `realtime.Broker`, `Hub.Publish`, `Hub.Subscribe`, `Hub.Close` |
| In-process broker | `realtime.NewMemoryBroker`, `WithMemoryBufferSize`, `WithMemoryDropOldest` |
| PostgreSQL LISTEN/NOTIFY | `realtime.NewPostgresBroker`, `WithPostgresChannel`, `WithPostgresReconnectBackoff` |
| DB polling broker (3 DBs) | `realtime.NewDBPollBroker`, `realtime.EnsureSchema`, `realtime.Migrations`, `realtime.MigrationSource` |
| Pure-Go SSE streaming | `Hub.ServeSSE`, `Hub.ServeSSEHandler`, `Hub.SSEHandler`, `realtime.SSEOptions`, `realtime.FormatEvent` |
| Hardened WebSockets | `Hub.ServeWebSocket`, `Hub.ServeWebSocketHandler`, `Hub.WebSocketHandler`, `realtime.WebSocketOptions`, `realtime.Conn` |

## In-process Hub and publishing

`realtime.NewHub()` defaults to an in-process `MemoryBroker` with bounded
per-subscriber channels so slow consumers never block publishers:

```go
// NewInMemoryHub creates a Hub backed by MemoryBroker and publishes an event.
func NewInMemoryHub(ctx context.Context) (*realtime.Hub, error) {
	hub := realtime.NewHub(
		realtime.WithBufferSize(64),
		realtime.WithHeartbeat(15*time.Second),
	)
	err := hub.Publish(ctx, "articles:comments:42", realtime.Event{
		ID:   "evt-1",
		Name: "comment.created",
		Data: map[string]any{"author": "Ada", "body": "Ship it!"},
	})
	if err != nil {
		_ = hub.Close()
		return nil, err
	}
	return hub, nil
}
```

## Streaming Server-Sent Events (SSE)

`Hub.ServeSSE` configures `Content-Type: text/event-stream`,
`Cache-Control: no-cache`, and `X-Accel-Buffering: no`, disables `ServerConfig.WriteTimeout`
on the response via `SetStreamHandler`, subscribes before headers are flushed,
reads `Last-Event-ID` for missed-event replay, formats multi-line SSE frames,
flushes after every frame, emits periodic `: keepalive` heartbeats, and exits
cleanly on client disconnect or server shutdown:

```go
// StreamArticleComments handles an SSE HTTP request for an article's comments,
// replaying missed events when Last-Event-ID is present.
func StreamArticleComments(
	hub *realtime.Hub,
	req *cakehttp.ServerRequest,
	articleID string,
	replay func(ctx context.Context, lastEventID string) ([]realtime.Event, error),
) (*cakehttp.Response, error) {
	resp := cakehttp.NewResponse()
	err := hub.ServeSSE(req, resp, "articles:comments:"+articleID, realtime.SSEOptions{
		Retry:  3 * time.Second,
		Replay: replay,
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}
```

## Hardened WebSockets

`Hub.ServeWebSocket`, `Hub.ServeWebSocketHandler`, and `Hub.WebSocketHandler`
upgrade connections using `github.com/coder/websocket` through `cakehttp`'s
post-middleware `SetUpgrade` handoff. Because the upgrade runs after the
middleware pipeline, authentication, authorization, CSRF/session, and
rate-limiting middleware execute normally before the connection is hijacked, and
`SetDisableWriteTimeout(true)` keeps long-lived sockets from hitting
`ServerConfig.WriteTimeout`.

### Strict Origin Validation (CSWSH Defense)

By default (`InsecureSkipOriginVerify: false`), `ServeWebSocket` validates the
`Origin` header before accepting or hijacking the connection and rejects
mismatches with `403 Forbidden` (`realtime.ErrOriginNotAllowed`):

1. When `WebSocketOptions.AllowedOrigins` is non-empty, the `Origin` header must
   match one of the configured origins on scheme (`http` vs `https`),
   case-insensitive host, and normalized default port (`80` / `443`).
2. When `AllowedOrigins` is empty, `ServeWebSocket` derives the allowed origin
   from `WebSocketOptions.FullBaseURL`, `routing.FullBaseURL()`, or
   `core.AppConfig().Read("App.fullBaseUrl")`.
3. When neither `AllowedOrigins` nor a base URL is configured, `ServeWebSocket`
   enforces an exact same-origin check against the request's scheme and
   `req.Host()`, rejecting scheme mismatches (`http://` vs `https://`),
   `Origin: null`, and cross-site requests missing `Origin`.
4. Non-browser clients that omit `Origin` (without `Sec-Fetch-Site: cross-site`)
   are permitted unless explicitly rejected by application middleware. Set
   `InsecureSkipOriginVerify: true` only when you intentionally opt out.

### Limits, Keepalives, Typed JSON & Graceful Shutdown

`WebSocketOptions` and `*realtime.Conn` provide bounded framing, serialized
concurrent writes, and clean shutdown draining:

- `MaxMessageBytes` defaults to `64 * 1024` (64 KiB) via `SetReadLimit`,
  closing oversized frames with `realtime.StatusMessageTooBig` (`1009`).
- `ReadTimeout` applies an optional per-read timeout (`0` disables it);
  `WriteTimeout` defaults to `10 * time.Second`.
- `PingInterval` (default `30 * time.Second`, negative disables) and
  `PongTimeout` (default `min(10s, PingInterval)`) run an automatic ping/pong
  loop that evicts unresponsive peers with `realtime.StatusGoingAway` (`1001`)
  and cancels `Conn.Context()`.
- `Conn.Read`, `Conn.Write`, `Conn.ReadJSON`, `Conn.WriteJSON` (serialized by
  an internal write mutex so concurrent broadcasts never race), `Conn.WriteEvent`,
  `Conn.Subscribe` (auto-unsubscribed on close), `Conn.ForwardTopic`,
  `Conn.Publish`, and `Conn.Close` expose a clean typed API.
- On `Hub.Close()` or `cakehttp.Server` shutdown, active connections receive a
  `realtime.StatusGoingAway` (`1001`, `"server shutting down"`) close frame,
  cancel `Conn.Context()`, unsubscribe all `Conn.Subscribe` topics, and drain
  internal goroutines cleanly.

```go
// ChatMessage is a typed JSON payload exchanged over a room WebSocket.
type ChatMessage struct {
	Author string `json:"author"`
	Body   string `json:"body"`
}

// ServeRoomWebSocket upgrades an HTTP request to a WebSocket for roomID,
// enforcing an explicit Origin allowlist, a 64 KiB read limit, and ping/pong
// keepalives while bridging Hub broadcasts and incoming JSON messages.
func ServeRoomWebSocket(
	hub *realtime.Hub,
	req *cakehttp.ServerRequest,
	roomID string,
	allowedOrigins []string,
) (*cakehttp.Response, error) {
	resp := cakehttp.NewResponse()
	opts := realtime.WebSocketOptions{
		AllowedOrigins:  allowedOrigins,
		MaxMessageBytes: 64 * 1024,
		WriteTimeout:    10 * time.Second,
		PingInterval:    30 * time.Second,
		PongTimeout:     10 * time.Second,
	}
	topic := "rooms:" + roomID
	err := hub.ServeWebSocket(req, resp, opts, func(ctx context.Context, conn *realtime.Conn) error {
		ch, unsub, err := conn.Subscribe(topic)
		if err != nil {
			return err
		}
		defer unsub()

		done := make(chan struct{})
		go func() {
			defer close(done)
			for {
				select {
				case <-ctx.Done():
					return
				case ev, ok := <-ch:
					if !ok {
						return
					}
					if err := conn.WriteJSON(ctx, ev); err != nil {
						return
					}
				}
			}
		}()
		defer func() {
			_ = conn.Close(realtime.StatusNormalClosure, "")
			<-done
		}()

		for {
			var msg ChatMessage
			if err := conn.ReadJSON(ctx, &msg); err != nil {
				return err
			}
			if err := conn.Publish(ctx, topic, realtime.Event{
				Name: "chat.message",
				Data: msg,
			}); err != nil {
				return err
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return resp, nil
}
```

## Multi-process PostgreSQL LISTEN/NOTIFY broker

`PostgresBroker` uses `github.com/jackc/pgx/v5` on a dedicated `LISTEN`
connection with an automatic reconnect loop and JSON payload framing over a
single PostgreSQL channel (defaulting to `gocake_rt`). Topic names of arbitrary
length and characters such as `"articles:comments:42"` are dispatched safely
inside the JSON payload without SQL identifier limits or injection risks:

```go
// NewPostgresHub constructs a multi-process Hub backed by PostgreSQL LISTEN/NOTIFY.
func NewPostgresHub(ctx context.Context, dsn string) (*realtime.Hub, error) {
	broker, err := realtime.NewPostgresBroker(ctx, dsn,
		realtime.WithPostgresChannel("gocake_rt"),
		realtime.WithPostgresBufferSize(128),
	)
	if err != nil {
		return nil, err
	}
	return realtime.NewHub(realtime.WithBroker(broker)), nil
}
```

## Multi-process DB polling broker (SQLite, MySQL/MariaDB, PostgreSQL)

When running across multiple application processes without PostgreSQL
`LISTEN`/`NOTIFY`, `DBPollBroker` persists events in `gocake_realtime_events`
(created via `realtime.EnsureSchema` or `realtime.MigrationSource`) and polls
them across SQLite, MySQL/MariaDB, and PostgreSQL:

```go
// NewDBPollHub ensures the gocake_realtime_events schema and builds a multi-process
// Hub backed by database polling across SQLite, MySQL/MariaDB, and PostgreSQL.
func NewDBPollHub(ctx context.Context, conn *database.Connection) (*realtime.Hub, error) {
	if err := realtime.EnsureSchema(ctx, conn); err != nil {
		return nil, err
	}
	broker, err := realtime.NewDBPollBroker(ctx, conn,
		realtime.WithDBPollInterval(50*time.Millisecond),
		realtime.WithDBPollRetention(5*time.Minute),
	)
	if err != nil {
		return nil, err
	}
	return realtime.NewHub(realtime.WithBroker(broker)), nil
}
```
