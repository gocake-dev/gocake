package realtime

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DefaultBufferSize is the default per-subscriber channel buffer capacity.
	DefaultBufferSize = 64

	// DefaultHeartbeat is the default idle keepalive interval for SSE streams.
	DefaultHeartbeat = 15 * time.Second
)

// Broker delivers published events to topic subscribers. Implementations must
// be safe for concurrent use by multiple goroutines.
type Broker interface {
	Publish(ctx context.Context, topic string, ev Event) error
	Subscribe(ctx context.Context, topic string) (<-chan Event, func(), error)
	Close() error
}

// bufferedSubscriber allows Hub and ServeSSE to request a custom subscriber
// channel buffer size on built-in brokers without expanding the public Broker
// interface.
type bufferedSubscriber interface {
	subscribeBuffered(ctx context.Context, topic string, bufferSize int) (<-chan Event, func(), error)
}

type wireEnvelope struct {
	Topic string `json:"topic"`
	Event Event  `json:"event"`
}

type subscriber struct {
	mu     sync.Mutex
	ch     chan Event
	closed bool
}

func (s *subscriber) send(ev Event, dropOldest bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return false
	}
	select {
	case s.ch <- ev:
		return false
	default:
		if dropOldest {
			select {
			case <-s.ch:
			default:
			}
			select {
			case s.ch <- ev:
			default:
			}
		}
		return true
	}
}

func (s *subscriber) close() {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		close(s.ch)
	}
	s.mu.Unlock()
}

// subRegistry manages topic-indexed bounded subscriber channels safely across
// concurrent publishers, subscribers, unsubscribes, and Close calls.
type subRegistry struct {
	mu         sync.RWMutex
	closed     bool
	bufferSize int
	dropOldest bool
	subs       map[string]map[*subscriber]struct{}
	dropped    atomic.Int64
}

func newSubRegistry(bufferSize int, dropOldest bool) *subRegistry {
	if bufferSize <= 0 {
		bufferSize = DefaultBufferSize
	}
	return &subRegistry{
		bufferSize: bufferSize,
		dropOldest: dropOldest,
		subs:       make(map[string]map[*subscriber]struct{}),
	}
}

func (r *subRegistry) subscribe(topic string, bufferSize int) (<-chan Event, func(), error) {
	if topic == "" {
		return nil, nil, ErrEmptyTopic
	}
	if bufferSize <= 0 {
		bufferSize = r.bufferSize
	}

	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return nil, nil, ErrBrokerClosed
	}
	if r.subs == nil {
		r.subs = make(map[string]map[*subscriber]struct{})
	}
	topicSubs := r.subs[topic]
	if topicSubs == nil {
		topicSubs = make(map[*subscriber]struct{})
		r.subs[topic] = topicSubs
	}
	sub := &subscriber{ch: make(chan Event, bufferSize)}
	topicSubs[sub] = struct{}{}
	r.mu.Unlock()

	unsub := sync.OnceFunc(func() {
		r.unsubscribe(topic, sub)
	})
	return sub.ch, unsub, nil
}

func (r *subRegistry) unsubscribe(topic string, sub *subscriber) {
	r.mu.Lock()
	if topicSubs := r.subs[topic]; topicSubs != nil {
		delete(topicSubs, sub)
		if len(topicSubs) == 0 {
			delete(r.subs, topic)
		}
	}
	r.mu.Unlock()
	sub.close()
}

func (r *subRegistry) dispatch(topic string, ev Event) error {
	r.mu.RLock()
	if r.closed {
		r.mu.RUnlock()
		return ErrBrokerClosed
	}
	for sub := range r.subs[topic] {
		if sub.send(ev, r.dropOldest) {
			r.dropped.Add(1)
		}
	}
	r.mu.RUnlock()
	return nil
}

func (r *subRegistry) closeAll() {
	r.mu.Lock()
	if r.closed {
		r.mu.Unlock()
		return
	}
	r.closed = true
	all := r.subs
	r.subs = nil
	r.mu.Unlock()

	for _, topicSubs := range all {
		for sub := range topicSubs {
			sub.close()
		}
	}
}

func (r *subRegistry) subscriberCount(topic string) int {
	r.mu.RLock()
	n := len(r.subs[topic])
	r.mu.RUnlock()
	return n
}

func (r *subRegistry) droppedCount() int64 {
	return r.dropped.Load()
}
