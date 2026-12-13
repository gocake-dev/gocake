package realtime

import (
	"context"
	"time"
)

// MemoryBroker is an in-process, concurrency-safe pub/sub Broker with bounded
// per-subscriber buffers. Slow subscribers drop buffered events without blocking
// publishers.
type MemoryBroker struct {
	bufferSize int
	dropOldest bool
	regs       *subRegistry
}

var (
	_ Broker             = (*MemoryBroker)(nil)
	_ bufferedSubscriber = (*MemoryBroker)(nil)
)

// MemoryOption configures a MemoryBroker created by NewMemoryBroker.
type MemoryOption func(*MemoryBroker)

// WithMemoryBufferSize sets the per-subscriber buffered channel capacity
// (defaults to DefaultBufferSize).
func WithMemoryBufferSize(size int) MemoryOption {
	return func(b *MemoryBroker) {
		if size > 0 {
			b.bufferSize = size
		}
	}
}

// WithMemoryDropOldest controls slow-subscriber overflow behavior. When true
// (the default), the oldest queued event is evicted to make room for the
// newest event; when false, the newest event is dropped for that subscriber.
func WithMemoryDropOldest(dropOldest bool) MemoryOption {
	return func(b *MemoryBroker) {
		b.dropOldest = dropOldest
	}
}

// NewMemoryBroker constructs an in-process MemoryBroker.
func NewMemoryBroker(opts ...MemoryOption) *MemoryBroker {
	b := &MemoryBroker{
		bufferSize: DefaultBufferSize,
		dropOldest: true,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	b.regs = newSubRegistry(b.bufferSize, b.dropOldest)
	return b
}

// Publish delivers ev to all current subscribers of topic without blocking on
// slow consumers.
func (b *MemoryBroker) Publish(ctx context.Context, topic string, ev Event) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if topic == "" {
		return ErrEmptyTopic
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	return b.regs.dispatch(topic, ev)
}

// Subscribe registers a subscriber channel for topic and returns the channel
// together with an idempotent unsubscribe callback.
func (b *MemoryBroker) Subscribe(ctx context.Context, topic string) (<-chan Event, func(), error) {
	return b.subscribeBuffered(ctx, topic, b.bufferSize)
}

func (b *MemoryBroker) subscribeBuffered(ctx context.Context, topic string, bufferSize int) (<-chan Event, func(), error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return b.regs.subscribe(topic, bufferSize)
}

// Close closes the broker and all active subscriber channels.
func (b *MemoryBroker) Close() error {
	b.regs.closeAll()
	return nil
}

// Dropped returns the cumulative count of events dropped due to full subscriber
// buffers.
func (b *MemoryBroker) Dropped() int64 {
	return b.regs.droppedCount()
}

// SubscriberCount returns the number of active subscribers for topic.
func (b *MemoryBroker) SubscriberCount(topic string) int {
	return b.regs.subscriberCount(topic)
}
