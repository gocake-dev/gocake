package realtime

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gocake-dev/gocake/database"
)

const (
	defaultDBPollInterval     = 100 * time.Millisecond
	defaultDBPollBatchSize    = 100
	defaultDBPollRetention    = 5 * time.Minute
	defaultDBPollCleanupEvery = 30 * time.Second
	dbTimeLayout              = "2006-01-02 15:04:05.000000"
)

var dbTimeLayouts = []string{
	dbTimeLayout,
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
}

// DBPollBroker is a multi-process pub/sub Broker backed by polling the
// gocake_realtime_events table across SQLite, MySQL/MariaDB, and PostgreSQL.
type DBPollBroker struct {
	conn            *database.Connection
	table           string
	pollInterval    time.Duration
	batchSize       int
	bufferSize      int
	dropOldest      bool
	retention       time.Duration
	retentionSet    bool
	cleanupInterval time.Duration
	cleanupSet      bool
	ensureSchema    bool
	logger          *slog.Logger
	now             func() time.Time

	subs   *subRegistry
	lastID atomic.Int64
	pokeCh chan struct{}

	loopCtx    context.Context
	cancelLoop context.CancelFunc
	wg         sync.WaitGroup

	closed    atomic.Bool
	closeOnce sync.Once
}

var (
	_ Broker             = (*DBPollBroker)(nil)
	_ bufferedSubscriber = (*DBPollBroker)(nil)
)

// DBPollOption configures a DBPollBroker created by NewDBPollBroker.
type DBPollOption func(*DBPollBroker)

// WithDBPollTable sets the table name used by DBPollBroker (defaults to DefaultTable).
func WithDBPollTable(table string) DBPollOption {
	return func(b *DBPollBroker) {
		if table != "" {
			b.table = table
		}
	}
}

// WithDBPollInterval sets how often DBPollBroker checks for new rows.
func WithDBPollInterval(d time.Duration) DBPollOption {
	return func(b *DBPollBroker) {
		if d > 0 {
			b.pollInterval = d
		}
	}
}

// WithDBPollBatchSize sets the maximum number of rows fetched per poll query.
func WithDBPollBatchSize(n int) DBPollOption {
	return func(b *DBPollBroker) {
		if n > 0 {
			b.batchSize = n
		}
	}
}

// WithDBPollBufferSize sets the per-subscriber buffered channel capacity.
func WithDBPollBufferSize(size int) DBPollOption {
	return func(b *DBPollBroker) {
		if size > 0 {
			b.bufferSize = size
		}
	}
}

// WithDBPollDropOldest controls slow-subscriber overflow behavior (defaults to true).
func WithDBPollDropOldest(dropOldest bool) DBPollOption {
	return func(b *DBPollBroker) {
		b.dropOldest = dropOldest
	}
}

// WithDBPollRetention sets how long published events are retained before
// background pruning removes them (0 disables automatic pruning).
func WithDBPollRetention(d time.Duration) DBPollOption {
	return func(b *DBPollBroker) {
		b.retention = max(d, 0)
		b.retentionSet = true
	}
}

// WithDBPollCleanupInterval sets how often expired event rows are pruned.
func WithDBPollCleanupInterval(d time.Duration) DBPollOption {
	return func(b *DBPollBroker) {
		if d > 0 {
			b.cleanupInterval = d
			b.cleanupSet = true
		}
	}
}

// WithDBPollEnsureSchema creates the events table automatically in NewDBPollBroker
// if it does not already exist.
func WithDBPollEnsureSchema(ensure bool) DBPollOption {
	return func(b *DBPollBroker) {
		b.ensureSchema = ensure
	}
}

// WithDBPollLogger sets the logger used for background polling diagnostics.
func WithDBPollLogger(l *slog.Logger) DBPollOption {
	return func(b *DBPollBroker) {
		if l != nil {
			b.logger = l
		}
	}
}

// WithDBPollClock overrides the clock used by DBPollBroker (intended for testing).
func WithDBPollClock(fn func() time.Time) DBPollOption {
	return func(b *DBPollBroker) {
		if fn != nil {
			b.now = fn
		}
	}
}

// NewDBPollBroker constructs a DBPollBroker on conn, reads the current event
// cursor, and starts its background polling loop.
func NewDBPollBroker(ctx context.Context, conn *database.Connection, opts ...DBPollOption) (*DBPollBroker, error) {
	if conn == nil {
		return nil, ErrNilConnection
	}

	b := &DBPollBroker{
		conn:            conn,
		table:           DefaultTable,
		pollInterval:    defaultDBPollInterval,
		batchSize:       defaultDBPollBatchSize,
		bufferSize:      DefaultBufferSize,
		dropOldest:      true,
		retention:       defaultDBPollRetention,
		cleanupInterval: defaultDBPollCleanupEvery,
		logger:          slog.New(slog.DiscardHandler),
		now:             time.Now,
		pokeCh:          make(chan struct{}, 1),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(b)
		}
	}
	if !b.retentionSet {
		b.retention = defaultDBPollRetention
	}
	if !b.cleanupSet && b.retention > 0 {
		b.cleanupInterval = min(defaultDBPollCleanupEvery, max(b.retention/2, time.Second))
	}
	b.subs = newSubRegistry(b.bufferSize, b.dropOldest)

	if b.ensureSchema {
		if err := EnsureTable(ctx, conn, b.table); err != nil {
			return nil, err
		}
	}

	maxID, err := b.readMaxID(ctx)
	if err != nil {
		return nil, fmt.Errorf("realtime: initialize dbpoll cursor on %q: %w", b.table, err)
	}
	b.lastID.Store(maxID)

	b.loopCtx, b.cancelLoop = context.WithCancel(context.WithoutCancel(ctx))
	b.wg.Add(1)
	go b.pollLoop()

	return b, nil
}

// Publish persists ev for topic in the events table. If ctx carries an active
// database.Connection transaction, the insert participates in that transaction
// and notifies the local poller after commit.
func (b *DBPollBroker) Publish(ctx context.Context, topic string, ev Event) error {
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
		ev.Timestamp = b.now().UTC()
	}

	var payloadVal any
	if ev.Data != nil {
		raw, err := json.Marshal(ev.Data)
		if err != nil {
			return fmt.Errorf("realtime: marshal event data for topic %q: %w", topic, err)
		}
		payloadVal = string(raw)
	}

	var eventIDVal any
	if ev.ID != "" {
		eventIDVal = ev.ID
	}
	var eventNameVal any
	if ev.Name != "" {
		eventNameVal = ev.Name
	}

	qi := b.conn.QuoteIdentifier
	insertSQL := fmt.Sprintf(
		"INSERT INTO %s (%s, %s, %s, %s, %s, %s) VALUES (?, ?, ?, ?, ?, ?)",
		qi(b.table),
		qi("topic"), qi("event_id"), qi("event_name"), qi("payload"), qi("retry_ns"), qi("created"),
	)
	createdText := ev.Timestamp.UTC().Format(dbTimeLayout)

	err := retrySQLiteBusy(ctx, b.conn, func() error {
		_, execErr := b.conn.Execute(ctx, insertSQL, topic, eventIDVal, eventNameVal, payloadVal, int64(ev.Retry), createdText)
		return execErr
	})
	if err != nil {
		return fmt.Errorf("realtime: insert event for topic %q: %w", topic, err)
	}

	if b.conn.InTransaction(ctx) {
		_ = b.conn.AfterCommit(ctx, func(context.Context) error {
			b.poke()
			return nil
		})
	} else {
		b.poke()
	}
	return nil
}

// Subscribe registers a local subscriber channel for topic.
func (b *DBPollBroker) Subscribe(ctx context.Context, topic string) (<-chan Event, func(), error) {
	return b.subscribeBuffered(ctx, topic, b.bufferSize)
}

func (b *DBPollBroker) subscribeBuffered(ctx context.Context, topic string, bufferSize int) (<-chan Event, func(), error) {
	if b == nil || b.closed.Load() {
		return nil, nil, ErrBrokerClosed
	}
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	return b.subs.subscribe(topic, bufferSize)
}

// Close stops the background polling loop and closes all active subscriber
// channels. It does not close the caller-owned *database.Connection.
func (b *DBPollBroker) Close() error {
	if b == nil {
		return nil
	}
	b.closeOnce.Do(func() {
		b.closed.Store(true)
		if b.cancelLoop != nil {
			b.cancelLoop()
		}
		b.wg.Wait()
		if b.subs != nil {
			b.subs.closeAll()
		}
	})
	return nil
}

// Prune deletes event rows older than the configured retention period and
// returns the number of removed rows.
func (b *DBPollBroker) Prune(ctx context.Context) (int64, error) {
	if b == nil || b.conn == nil {
		return 0, ErrNilConnection
	}
	if b.retention <= 0 {
		return 0, nil
	}
	return b.PruneBefore(ctx, b.now().UTC().Add(-b.retention))
}

// PruneBefore deletes event rows created strictly before cutoff and returns
// the number of removed rows.
func (b *DBPollBroker) PruneBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	if b == nil || b.conn == nil {
		return 0, ErrNilConnection
	}
	qi := b.conn.QuoteIdentifier
	deleteSQL := fmt.Sprintf("DELETE FROM %s WHERE %s < ?", qi(b.table), qi("created"))
	cutoffText := cutoff.UTC().Format(dbTimeLayout)

	var deleted int64
	err := retrySQLiteBusy(ctx, b.conn, func() error {
		res, execErr := b.conn.Execute(ctx, deleteSQL, cutoffText)
		if execErr != nil {
			return execErr
		}
		n, _ := res.RowsAffected()
		deleted = n
		return nil
	})
	if err != nil {
		return 0, fmt.Errorf("realtime: prune events on %q: %w", b.table, err)
	}
	return deleted, nil
}

// Dropped returns the cumulative count of events dropped due to full subscriber
// buffers.
func (b *DBPollBroker) Dropped() int64 {
	if b == nil || b.subs == nil {
		return 0
	}
	return b.subs.droppedCount()
}

func (b *DBPollBroker) poke() {
	select {
	case b.pokeCh <- struct{}{}:
	default:
	}
}

func (b *DBPollBroker) readMaxID(ctx context.Context) (int64, error) {
	qi := b.conn.QuoteIdentifier
	query := fmt.Sprintf("SELECT COALESCE(MAX(%s), 0) FROM %s", qi("id"), qi(b.table))
	var maxID int64
	err := retrySQLiteBusy(ctx, b.conn, func() error {
		rows, err := b.conn.Query(ctx, query)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		if rows.Next() {
			if scanErr := rows.Scan(&maxID); scanErr != nil {
				return scanErr
			}
		}
		return rows.Err()
	})
	return maxID, err
}

func (b *DBPollBroker) pollLoop() {
	defer b.wg.Done()

	pollTicker := time.NewTicker(b.pollInterval)
	defer pollTicker.Stop()

	var cleanupTicker *time.Ticker
	var cleanupC <-chan time.Time
	if b.retention > 0 && b.cleanupInterval > 0 {
		cleanupTicker = time.NewTicker(b.cleanupInterval)
		defer cleanupTicker.Stop()
		cleanupC = cleanupTicker.C
	}

	for {
		select {
		case <-b.loopCtx.Done():
			return
		case <-pollTicker.C:
			b.pollDrain()
		case <-b.pokeCh:
			b.pollDrain()
		case <-cleanupC:
			if _, err := b.Prune(b.loopCtx); err != nil && b.loopCtx.Err() == nil {
				b.logger.Warn("realtime: dbpoll prune failed", "table", b.table, "error", err)
			}
		}
	}
}

func (b *DBPollBroker) pollDrain() {
	for {
		if b.loopCtx.Err() != nil {
			return
		}
		n, err := b.pollBatch()
		if err != nil {
			if b.loopCtx.Err() == nil && !errors.Is(err, context.Canceled) {
				b.logger.Warn("realtime: dbpoll query failed", "table", b.table, "error", err)
			}
			return
		}
		if n < b.batchSize {
			return
		}
	}
}

type dbPollRow struct {
	id    int64
	topic string
	event Event
}

func (b *DBPollBroker) pollBatch() (int, error) {
	qi := b.conn.QuoteIdentifier
	query := fmt.Sprintf(
		"SELECT %s, %s, %s, %s, %s, %s, %s FROM %s WHERE %s > ? ORDER BY %s ASC LIMIT ?",
		qi("id"), qi("topic"), qi("event_id"), qi("event_name"), qi("payload"), qi("retry_ns"), qi("created"),
		qi(b.table), qi("id"), qi("id"),
	)
	afterID := b.lastID.Load()
	var batch []dbPollRow

	err := retrySQLiteBusy(b.loopCtx, b.conn, func() error {
		batch = nil
		rows, err := b.conn.Query(b.loopCtx, query, afterID, b.batchSize)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()

		for rows.Next() {
			row, scanErr := scanDBPollRow(rows)
			if scanErr != nil {
				return scanErr
			}
			batch = append(batch, row)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}

	for _, row := range batch {
		b.lastID.Store(row.id)
		_ = b.subs.dispatch(row.topic, row.event)
	}
	return len(batch), nil
}

func scanDBPollRow(rows *database.Statement) (dbPollRow, error) {
	var (
		id        int64
		topic     string
		eventID   sql.NullString
		eventName sql.NullString
		payload   sql.NullString
		retryNs   int64
		created   any
	)
	if err := rows.Scan(&id, &topic, &eventID, &eventName, &payload, &retryNs, &created); err != nil {
		return dbPollRow{}, err
	}
	ev := Event{
		ID:    eventID.String,
		Name:  eventName.String,
		Retry: time.Duration(retryNs),
	}
	if payload.Valid {
		var data any
		if err := json.Unmarshal([]byte(payload.String), &data); err != nil {
			return dbPollRow{}, fmt.Errorf("realtime: unmarshal event %d payload: %w", id, err)
		}
		ev.Data = data
	}
	if ts, ok, err := parseDBTime(created); err != nil {
		return dbPollRow{}, err
	} else if ok {
		ev.Timestamp = ts
	}
	return dbPollRow{id: id, topic: topic, event: ev}, nil
}

func parseDBTime(v any) (time.Time, bool, error) {
	if v == nil {
		return time.Time{}, false, nil
	}
	switch x := v.(type) {
	case time.Time:
		if x.IsZero() {
			return time.Time{}, false, nil
		}
		return x.UTC(), true, nil
	case []byte:
		return parseDBTimeString(string(x))
	case string:
		return parseDBTimeString(x)
	default:
		return time.Time{}, false, fmt.Errorf("realtime: unexpected timestamp type %T", v)
	}
}

func parseDBTimeString(s string) (time.Time, bool, error) {
	s = strings.TrimSpace(s)
	if s == "" || strings.HasPrefix(s, "0000-00-00") {
		return time.Time{}, false, nil
	}
	for _, layout := range dbTimeLayouts {
		if tm, err := time.ParseInLocation(layout, s, time.UTC); err == nil {
			return tm.UTC(), true, nil
		}
	}
	return time.Time{}, false, fmt.Errorf("realtime: cannot parse timestamp %q", s)
}
