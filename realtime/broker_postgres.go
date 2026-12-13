package realtime

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultPostgresChannel is the default PostgreSQL LISTEN/NOTIFY channel used
// by PostgresBroker. Topics are framed inside the JSON notification payload so
// arbitrary topic strings (such as "articles:comments:42") are supported safely.
const DefaultPostgresChannel = "gocake_rt"

const (
	defaultPGReconnectMin = 50 * time.Millisecond
	defaultPGReconnectMax = 5 * time.Second
)

var validPGChannelRe = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,62}$`)

// PostgresBroker is a multi-process pub/sub Broker backed by PostgreSQL
// LISTEN/NOTIFY via github.com/jackc/pgx/v5.
//
// It maintains a dedicated listener connection with automatic exponential-backoff
// reconnection and publishes via a pgxpool.Pool using parameterized pg_notify
// calls. Topic names are carried inside a JSON envelope on a single validated
// LISTEN/NOTIFY channel, avoiding SQL identifier length limits and SQL injection.
// Note that PostgreSQL enforces an ~8000-byte payload limit on NOTIFY messages.
type PostgresBroker struct {
	channel      string
	listenSQL    string
	bufferSize   int
	dropOldest   bool
	reconnectMin time.Duration
	reconnectMax time.Duration
	logger       *slog.Logger

	connCfg *pgx.ConnConfig
	pool    *pgxpool.Pool
	subs    *subRegistry

	loopCtx    context.Context
	cancelLoop context.CancelFunc
	wg         sync.WaitGroup

	closed    atomic.Bool
	closeOnce sync.Once
}

var (
	_ Broker             = (*PostgresBroker)(nil)
	_ bufferedSubscriber = (*PostgresBroker)(nil)
)

// PostgresOption configures a PostgresBroker created by NewPostgresBroker.
type PostgresOption func(*PostgresBroker)

// WithPostgresChannel sets the PostgreSQL LISTEN/NOTIFY channel name
// (defaults to DefaultPostgresChannel).
func WithPostgresChannel(channel string) PostgresOption {
	return func(b *PostgresBroker) {
		b.channel = channel
	}
}

// WithPostgresBufferSize sets the per-subscriber buffered channel capacity
// (defaults to DefaultBufferSize).
func WithPostgresBufferSize(size int) PostgresOption {
	return func(b *PostgresBroker) {
		if size > 0 {
			b.bufferSize = size
		}
	}
}

// WithPostgresDropOldest controls slow-subscriber overflow behavior (defaults
// to true, evicting the oldest queued event).
func WithPostgresDropOldest(dropOldest bool) PostgresOption {
	return func(b *PostgresBroker) {
		b.dropOldest = dropOldest
	}
}

// WithPostgresLogger sets the logger used for listener/reconnect diagnostics.
func WithPostgresLogger(l *slog.Logger) PostgresOption {
	return func(b *PostgresBroker) {
		if l != nil {
			b.logger = l
		}
	}
}

// WithPostgresReconnectBackoff sets the minimum and maximum wait durations
// between listener reconnect attempts.
func WithPostgresReconnectBackoff(minWait, maxWait time.Duration) PostgresOption {
	return func(b *PostgresBroker) {
		if minWait > 0 {
			b.reconnectMin = minWait
		}
		if maxWait > 0 {
			b.reconnectMax = maxWait
		}
	}
}

// NewPostgresBroker connects to PostgreSQL using dsn, establishes a dedicated
// LISTEN connection, opens a publish pool, and starts the background listener
// loop.
func NewPostgresBroker(ctx context.Context, dsn string, opts ...PostgresOption) (*PostgresBroker, error) {
	if dsn == "" {
		return nil, ErrMissingPostgresDSN
	}

	b := &PostgresBroker{
		channel:      DefaultPostgresChannel,
		bufferSize:   DefaultBufferSize,
		dropOldest:   true,
		reconnectMin: defaultPGReconnectMin,
		reconnectMax: defaultPGReconnectMax,
		logger:       slog.New(slog.DiscardHandler),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	if b.reconnectMax < b.reconnectMin {
		b.reconnectMax = b.reconnectMin
	}
	if !validPGChannelRe.MatchString(b.channel) {
		return nil, fmt.Errorf("%w: %q", ErrInvalidPostgresChannel, b.channel)
	}
	b.listenSQL = "LISTEN " + pgx.Identifier{b.channel}.Sanitize()
	b.subs = newSubRegistry(b.bufferSize, b.dropOldest)

	connCfg, err := pgx.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("realtime: parse postgres DSN: %w", err)
	}
	poolCfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("realtime: parse postgres pool DSN: %w", err)
	}
	b.connCfg = connCfg

	listenConn, err := b.dialAndListen(ctx)
	if err != nil {
		return nil, fmt.Errorf("realtime: connect postgres listener: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		b.closeConn(ctx, listenConn)
		return nil, fmt.Errorf("realtime: create postgres pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		b.closeConn(ctx, listenConn)
		return nil, fmt.Errorf("realtime: ping postgres pool: %w", err)
	}
	b.pool = pool

	// Listener lifetime is governed by Close(), independent of caller's dial ctx.
	loopCtx, cancelLoop := context.WithCancel(context.WithoutCancel(ctx))
	b.loopCtx = loopCtx
	b.cancelLoop = cancelLoop
	b.wg.Add(1)
	go b.listenLoop(loopCtx, listenConn)

	return b, nil
}

// Publish sends ev for topic via PostgreSQL NOTIFY.
func (b *PostgresBroker) Publish(ctx context.Context, topic string, ev Event) error {
	if b == nil || b.closed.Load() {
		return ErrBrokerClosed
	}
	if topic == "" {
		return ErrEmptyTopic
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}

	raw, err := json.Marshal(wireEnvelope{Topic: topic, Event: ev})
	if err != nil {
		return fmt.Errorf("realtime: marshal event for topic %q: %w", topic, err)
	}
	if _, err := b.pool.Exec(ctx, "SELECT pg_notify($1, $2)", b.channel, string(raw)); err != nil {
		return fmt.Errorf("realtime: pg_notify on channel %q: %w", b.channel, err)
	}
	return nil
}

// Subscribe registers a local subscriber channel for topic.
func (b *PostgresBroker) Subscribe(ctx context.Context, topic string) (<-chan Event, func(), error) {
	return b.subscribeBuffered(ctx, topic, b.bufferSize)
}

func (b *PostgresBroker) subscribeBuffered(ctx context.Context, topic string, bufferSize int) (<-chan Event, func(), error) {
	if b == nil || b.closed.Load() {
		return nil, nil, ErrBrokerClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return b.subs.subscribe(topic, bufferSize)
}

// Close stops the listener loop, closes PostgreSQL connections, and closes all
// active subscriber channels.
func (b *PostgresBroker) Close() error {
	if b == nil {
		return nil
	}
	b.closeOnce.Do(func() {
		b.closed.Store(true)
		if b.cancelLoop != nil {
			b.cancelLoop()
		}
		b.wg.Wait()
		if b.pool != nil {
			b.pool.Close()
		}
		if b.subs != nil {
			b.subs.closeAll()
		}
	})
	return nil
}

// Dropped returns the cumulative count of events dropped due to full subscriber
// buffers.
func (b *PostgresBroker) Dropped() int64 {
	if b == nil || b.subs == nil {
		return 0
	}
	return b.subs.droppedCount()
}

func (b *PostgresBroker) dialAndListen(ctx context.Context) (*pgx.Conn, error) {
	conn, err := pgx.ConnectConfig(ctx, b.connCfg.Copy())
	if err != nil {
		return nil, err
	}
	if _, err := conn.Exec(ctx, b.listenSQL); err != nil {
		b.closeConn(ctx, conn)
		return nil, err
	}
	return conn, nil
}

func (b *PostgresBroker) closeConn(ctx context.Context, conn *pgx.Conn) {
	if conn == nil {
		return
	}
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	_ = conn.Close(closeCtx)
}

func (b *PostgresBroker) listenLoop(ctx context.Context, conn *pgx.Conn) {
	defer b.wg.Done()
	defer func() {
		if conn != nil {
			b.closeConn(ctx, conn)
		}
	}()

	for {
		if conn == nil {
			var ok bool
			conn, ok = b.reconnectLoop(ctx)
			if !ok {
				return
			}
		}

		notif, err := conn.WaitForNotification(ctx)
		if err != nil {
			b.closeConn(ctx, conn)
			conn = nil
			if ctx.Err() != nil || errors.Is(err, context.Canceled) {
				return
			}
			b.logger.Warn("realtime: postgres listener disconnected; reconnecting", "channel", b.channel, "error", err)
			continue
		}
		if notif != nil {
			b.handlePayload(notif.Payload)
		}
	}
}

func (b *PostgresBroker) reconnectLoop(ctx context.Context) (*pgx.Conn, bool) {
	wait := b.reconnectMin
	for {
		if ctx.Err() != nil {
			return nil, false
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, false
		case <-timer.C:
		}

		dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		conn, err := b.dialAndListen(dialCtx)
		cancel()
		if err == nil {
			return conn, true
		}
		if ctx.Err() != nil {
			return nil, false
		}
		b.logger.Warn("realtime: postgres listener reconnect failed", "channel", b.channel, "error", err)
		wait = min(wait*2, b.reconnectMax)
	}
}

func (b *PostgresBroker) handlePayload(payload string) {
	var env wireEnvelope
	if err := json.Unmarshal([]byte(payload), &env); err != nil {
		b.logger.Warn("realtime: invalid postgres notification payload", "channel", b.channel, "error", err)
		return
	}
	if env.Topic == "" {
		return
	}
	_ = b.subs.dispatch(env.Topic, env.Event)
}
