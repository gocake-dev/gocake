---
title: "Realtime & SSE"
linkTitle: "Realtime & SSE"
group: "Digging Deeper"
weight: 55
description: "Pub/sub Hub with MemoryBroker, PostgreSQL LISTEN/NOTIFY PostgresBroker, cross-DB DBPollBroker, and pure-Go Server-Sent Events (SSE) streaming."
---

The package `github.com/gocake-dev/gocake/realtime` provides concurrency-safe
pub/sub event delivery and pure-Go Server-Sent Events (SSE) on top of
`cakehttp`'s post-middleware streaming handoff (`SetStreamHandler` and
`SetDisableWriteTimeout`).

| Feature | API |
|---|---|
| Hub & Events | `realtime.NewHub`, `realtime.Event`, `realtime.Broker`, `Hub.Publish`, `Hub.Subscribe`, `Hub.Close` |
| In-process broker | `realtime.NewMemoryBroker`, `WithMemoryBufferSize`, `WithMemoryDropOldest` |
| PostgreSQL LISTEN/NOTIFY | `realtime.NewPostgresBroker`, `WithPostgresChannel`, `WithPostgresReconnectBackoff` |
| DB polling broker (3 DBs) | `realtime.NewDBPollBroker`, `realtime.EnsureSchema`, `realtime.Migrations`, `realtime.MigrationSource` |
| Pure-Go SSE streaming | `Hub.ServeSSE`, `Hub.ServeSSEHandler`, `Hub.SSEHandler`, `realtime.SSEOptions`, `realtime.FormatEvent` |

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
