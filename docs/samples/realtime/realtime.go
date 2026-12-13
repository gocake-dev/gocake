// Package realtimesamples holds compiled and tested samples for the realtime documentation page.
package realtimesamples

import (
	"context"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/realtime"
)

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
