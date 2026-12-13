package realtime

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Hub coordinates pub/sub event delivery over a Broker and serves SSE streams
// and WebSocket connections.
type Hub struct {
	broker       Broker
	bufferSize   int
	heartbeat    time.Duration
	heartbeatSet bool
	logger       *slog.Logger

	done      chan struct{}
	closed    atomic.Bool
	closeOnce sync.Once
	closeErr  error
}

// HubOption configures a Hub created by NewHub.
type HubOption func(*Hub)

// WithBroker sets the pub/sub Broker backend (defaults to MemoryBroker).
func WithBroker(b Broker) HubOption {
	return func(h *Hub) {
		if b != nil {
			h.broker = b
		}
	}
}

// WithBufferSize sets the default subscriber channel buffer size.
func WithBufferSize(size int) HubOption {
	return func(h *Hub) {
		if size > 0 {
			h.bufferSize = size
		}
	}
}

// WithHeartbeat sets the default SSE keepalive interval (0 disables heartbeats).
func WithHeartbeat(d time.Duration) HubOption {
	return func(h *Hub) {
		h.heartbeat = max(d, 0)
		h.heartbeatSet = true
	}
}

// WithLogger sets the logger used by Hub for SSE stream diagnostics.
func WithLogger(l *slog.Logger) HubOption {
	return func(h *Hub) {
		if l != nil {
			h.logger = l
		}
	}
}

// NewHub constructs a Hub using the supplied options. By default it uses an
// in-memory MemoryBroker, DefaultBufferSize, DefaultHeartbeat, and a discarding
// logger.
func NewHub(opts ...HubOption) *Hub {
	h := &Hub{
		bufferSize: DefaultBufferSize,
		heartbeat:  DefaultHeartbeat,
		logger:     slog.New(slog.DiscardHandler),
		done:       make(chan struct{}),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(h)
		}
	}
	if !h.heartbeatSet {
		h.heartbeat = DefaultHeartbeat
	}
	if h.broker == nil {
		h.broker = NewMemoryBroker(WithMemoryBufferSize(h.bufferSize))
	}
	return h
}

// Broker returns the underlying pub/sub Broker.
func (h *Hub) Broker() Broker {
	if h == nil {
		return nil
	}
	return h.broker
}

// Publish sends ev to all subscribers of topic via the underlying Broker.
func (h *Hub) Publish(ctx context.Context, topic string, ev Event) error {
	if h == nil || h.closed.Load() {
		return ErrHubClosed
	}
	if topic == "" {
		return ErrEmptyTopic
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	return h.broker.Publish(ctx, topic, ev)
}

// Subscribe subscribes to topic and returns an event channel and an idempotent
// unsubscribe function.
func (h *Hub) Subscribe(ctx context.Context, topic string) (<-chan Event, func(), error) {
	return h.subscribeWithBuffer(ctx, topic, h.bufferSize)
}

func (h *Hub) subscribeWithBuffer(ctx context.Context, topic string, bufferSize int) (<-chan Event, func(), error) {
	if h == nil || h.closed.Load() {
		return nil, nil, ErrHubClosed
	}
	if topic == "" {
		return nil, nil, ErrEmptyTopic
	}
	if bufferSize <= 0 {
		bufferSize = h.bufferSize
	}

	var (
		ch    <-chan Event
		unsub func()
		err   error
	)
	if bs, ok := h.broker.(bufferedSubscriber); ok {
		ch, unsub, err = bs.subscribeBuffered(ctx, topic, bufferSize)
	} else {
		ch, unsub, err = h.broker.Subscribe(ctx, topic)
	}
	if err != nil {
		return nil, nil, err
	}
	if h.closed.Load() {
		if unsub != nil {
			unsub()
		}
		return nil, nil, ErrHubClosed
	}
	return ch, unsub, nil
}

// Close closes the Hub and its underlying Broker. Subsequent Publish and
// Subscribe calls return ErrHubClosed. Close is safe to call multiple times.
func (h *Hub) Close() error {
	if h == nil {
		return nil
	}
	h.closed.Store(true)
	h.closeOnce.Do(func() {
		if h.done != nil {
			close(h.done)
		}
		if h.broker != nil {
			h.closeErr = h.broker.Close()
		}
	})
	return h.closeErr
}

func (h *Hub) hubDone() <-chan struct{} {
	if h != nil && h.done != nil {
		return h.done
	}
	ch := make(chan struct{})
	close(ch)
	return ch
}
