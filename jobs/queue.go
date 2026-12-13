package jobs

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// Queue enqueues and inspects background jobs stored in the database.
type Queue struct {
	conn               *database.Connection
	table              string
	defaultQueue       string
	defaultMaxAttempts int
	now                func() time.Time
}

// QueueOption configures a Queue created with NewQueue.
type QueueOption func(*Queue)

// WithTable sets the database table name used by Queue (defaults to DefaultTable).
func WithTable(name string) QueueOption {
	return func(q *Queue) {
		if name != "" {
			q.table = name
		}
	}
}

// WithDefaultQueue sets the default queue name used when WithQueue is omitted.
func WithDefaultQueue(name string) QueueOption {
	return func(q *Queue) {
		if name != "" {
			q.defaultQueue = name
		}
	}
}

// WithDefaultMaxAttempts sets the default max attempts used when WithMaxAttempts is omitted.
func WithDefaultMaxAttempts(n int) QueueOption {
	return func(q *Queue) {
		if n > 0 {
			q.defaultMaxAttempts = n
		}
	}
}

// WithClock overrides the clock used by Queue (intended for testing).
func WithClock(fn func() time.Time) QueueOption {
	return func(q *Queue) {
		if fn != nil {
			q.now = fn
		}
	}
}

// NewQueue constructs a Queue backed by conn.
func NewQueue(conn *database.Connection, opts ...QueueOption) *Queue {
	q := &Queue{
		conn:               conn,
		table:              DefaultTable,
		defaultQueue:       DefaultQueue,
		defaultMaxAttempts: DefaultMaxAttempts,
		now:                time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(q)
		}
	}
	return q
}

type enqueueConfig struct {
	kind        string
	queue       string
	priority    int
	maxAttempts int
	hasMaxAtt   bool
	delay       time.Duration
	hasDelay    bool
	runAt       time.Time
	hasRunAt    bool
	uniqueKey   string
}

// EnqueueOption configures a single job inserted via Enqueue or EnqueueTx.
type EnqueueOption func(*enqueueConfig)

// WithQueue sets the job's queue name.
func WithQueue(name string) EnqueueOption {
	return func(c *enqueueConfig) {
		if name != "" {
			c.queue = name
		}
	}
}

// WithPriority sets the job's priority (higher values are claimed first).
func WithPriority(p int) EnqueueOption {
	return func(c *enqueueConfig) {
		c.priority = p
	}
}

// WithMaxAttempts sets the maximum number of attempts for the job (must be >= 1).
func WithMaxAttempts(n int) EnqueueOption {
	return func(c *enqueueConfig) {
		c.maxAttempts = n
		c.hasMaxAtt = true
	}
}

// WithDelay schedules the job to run after d from now.
func WithDelay(d time.Duration) EnqueueOption {
	return func(c *enqueueConfig) {
		c.delay = d
		c.hasDelay = true
		c.hasRunAt = false
	}
}

// WithRunAt schedules the job to run at t.
func WithRunAt(t time.Time) EnqueueOption {
	return func(c *enqueueConfig) {
		c.runAt = t.UTC()
		c.hasRunAt = true
		c.hasDelay = false
	}
}

// WithUniqueKey sets a deduplication key. While an active job ('pending',
// 'running', or 'retryable') with the same key exists, Enqueue and EnqueueTx
// return (existingID, ErrDuplicateJob).
func WithUniqueKey(key string) EnqueueOption {
	return func(c *enqueueConfig) {
		c.uniqueKey = key
	}
}

// Enqueue inserts a new job into the queue. If ctx carries a transaction
// started by database.Connection.Transactional, the insert automatically
// participates in that transaction.
func (q *Queue) Enqueue(ctx context.Context, kind string, payload any, opts ...EnqueueOption) (int64, error) {
	if q == nil || q.conn == nil {
		return 0, ErrNilConnection
	}
	cfg, payloadJSON, runAt, now, err := q.prepareEnqueue(kind, payload, opts)
	if err != nil {
		return 0, err
	}
	runner := &connSQLRunner{conn: q.conn}
	if cfg.uniqueKey == "" {
		var id int64
		err := retrySQLiteBusy(ctx, q.conn, func() error {
			var insertErr error
			id, insertErr = q.insertJob(ctx, runner, cfg, payloadJSON, runAt, now)
			return insertErr
		})
		return id, err
	}

	if q.conn.InTransaction(ctx) {
		return q.enqueueUniqueInTx(ctx, runner, cfg, payloadJSON, runAt, now)
	}

	if isMysql(q.conn) {
		var id int64
		err := q.conn.Session(ctx, func(sessCtx context.Context) error {
			lockName := mysqlUniqueLockName(q.conn.Driver().Schema(), q.table, cfg.uniqueKey)
			if err := acquireMySQLLock(sessCtx, runner, lockName); err != nil {
				return err
			}
			defer releaseMySQLLock(sessCtx, runner, lockName)
			return q.conn.Transactional(sessCtx, func(txCtx context.Context) error {
				var txErr error
				id, txErr = q.enqueueUniqueCore(txCtx, runner, cfg, payloadJSON, runAt, now, false)
				return txErr
			})
		})
		return id, err
	}

	var id int64
	err = retrySQLiteBusy(ctx, q.conn, func() error {
		return q.conn.Transactional(ctx, func(txCtx context.Context) error {
			var txErr error
			id, txErr = q.enqueueUniqueInTx(txCtx, runner, cfg, payloadJSON, runAt, now)
			return txErr
		})
	})
	return id, err
}

// EnqueueTx inserts a new job using an explicit *sql.Tx so it commits or rolls
// back atomically with the caller's database transaction.
func (q *Queue) EnqueueTx(ctx context.Context, tx *sql.Tx, kind string, payload any, opts ...EnqueueOption) (int64, error) {
	if q == nil || q.conn == nil {
		return 0, ErrNilConnection
	}
	if tx == nil {
		return 0, ErrNilTransaction
	}
	cfg, payloadJSON, runAt, now, err := q.prepareEnqueue(kind, payload, opts)
	if err != nil {
		return 0, err
	}
	runner := &txSQLRunner{tx: tx, driver: q.conn.Driver()}
	if cfg.uniqueKey == "" {
		return q.insertJob(ctx, runner, cfg, payloadJSON, runAt, now)
	}
	if isMysql(q.conn) {
		lockName := mysqlUniqueLockName(q.conn.Driver().Schema(), q.table, cfg.uniqueKey)
		if err := acquireMySQLLock(ctx, runner, lockName); err != nil {
			return 0, err
		}
		defer releaseMySQLLock(ctx, runner, lockName)
		return q.enqueueUniqueCore(ctx, runner, cfg, payloadJSON, runAt, now, false)
	}
	return q.enqueueUniqueInTx(ctx, runner, cfg, payloadJSON, runAt, now)
}

// Get retrieves a job by ID, returning ErrJobNotFound if no such job exists.
func (q *Queue) Get(ctx context.Context, id int64) (*Job, error) {
	if q == nil || q.conn == nil {
		return nil, ErrNilConnection
	}
	query := fmt.Sprintf("SELECT %s FROM %s WHERE %s = ?",
		jobSelectColumns(q.conn), q.conn.QuoteIdentifier(q.table), q.conn.QuoteIdentifier("id"))
	rows, err := q.conn.Query(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return nil, err
		}
		return nil, ErrJobNotFound
	}
	job, err := scanJob(rows)
	if err != nil {
		return nil, err
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return job, nil
}

// Delete removes a job row by ID, returning ErrJobNotFound if no row was deleted.
func (q *Queue) Delete(ctx context.Context, id int64) error {
	if q == nil || q.conn == nil {
		return ErrNilConnection
	}
	query := fmt.Sprintf("DELETE FROM %s WHERE %s = ?",
		q.conn.QuoteIdentifier(q.table), q.conn.QuoteIdentifier("id"))
	var res sql.Result
	err := retrySQLiteBusy(ctx, q.conn, func() error {
		var execErr error
		res, execErr = q.conn.Execute(ctx, query, id)
		return execErr
	})
	if err != nil {
		return err
	}
	if n, nerr := res.RowsAffected(); nerr == nil && n == 0 {
		return ErrJobNotFound
	}
	return nil
}

func (q *Queue) prepareEnqueue(kind string, payload any, opts []EnqueueOption) (enqueueConfig, string, time.Time, time.Time, error) {
	if kind == "" {
		return enqueueConfig{}, "", time.Time{}, time.Time{}, errors.New("jobs: kind must not be empty")
	}
	cfg := enqueueConfig{
		kind:        kind,
		queue:       q.defaultQueue,
		maxAttempts: q.defaultMaxAttempts,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.hasMaxAtt && cfg.maxAttempts < 1 {
		return enqueueConfig{}, "", time.Time{}, time.Time{}, fmt.Errorf("jobs: max_attempts must be at least 1, got %d", cfg.maxAttempts)
	}
	if cfg.maxAttempts < 1 {
		cfg.maxAttempts = DefaultMaxAttempts
	}
	if cfg.queue == "" {
		cfg.queue = DefaultQueue
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return enqueueConfig{}, "", time.Time{}, time.Time{}, fmt.Errorf("jobs: marshal payload for %q: %w", kind, err)
	}
	now := q.now().UTC()
	runAt := now
	switch {
	case cfg.hasRunAt:
		runAt = cfg.runAt
	case cfg.hasDelay:
		runAt = now.Add(cfg.delay)
	}
	return cfg, string(raw), runAt, now, nil
}

type sqlRunner interface {
	exec(ctx context.Context, query string, args ...any) (sql.Result, error)
	queryRowScan(ctx context.Context, query string, args []any, dest ...any) (bool, error)
	insertReturningID(ctx context.Context, query string, args ...any) (int64, error)
}

type connSQLRunner struct {
	conn *database.Connection
}

func (r *connSQLRunner) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return r.conn.Execute(ctx, query, args...)
}

func (r *connSQLRunner) queryRowScan(ctx context.Context, query string, args []any, dest ...any) (bool, error) {
	rows, err := r.conn.Query(ctx, query, args...)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return false, rows.Err()
	}
	if err := rows.Scan(dest...); err != nil {
		return false, err
	}
	return true, rows.Err()
}

func (r *connSQLRunner) insertReturningID(ctx context.Context, query string, args ...any) (int64, error) {
	if !r.conn.Driver().InsertIDReturning() {
		res, err := r.conn.Execute(ctx, query, args...)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	var id int64
	ok, err := r.queryRowScan(ctx, query+" RETURNING "+r.conn.QuoteIdentifier("id"), args, &id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, database.ErrNoRowInserted
	}
	return id, nil
}

type txSQLRunner struct {
	tx     *sql.Tx
	driver database.Driver
}

func (r *txSQLRunner) exec(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return r.tx.ExecContext(ctx, r.driver.Rebind(query), args...)
}

func (r *txSQLRunner) queryRowScan(ctx context.Context, query string, args []any, dest ...any) (bool, error) {
	rows, err := r.tx.QueryContext(ctx, r.driver.Rebind(query), args...)
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return false, rows.Err()
	}
	if err := rows.Scan(dest...); err != nil {
		return false, err
	}
	return true, rows.Err()
}

func (r *txSQLRunner) insertReturningID(ctx context.Context, query string, args ...any) (int64, error) {
	if !r.driver.InsertIDReturning() {
		res, err := r.tx.ExecContext(ctx, r.driver.Rebind(query), args...)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	var id int64
	ok, err := r.queryRowScan(ctx, query+" RETURNING "+r.driver.QuoteIdentifier("id"), args, &id)
	if err != nil {
		return 0, err
	}
	if !ok {
		return 0, database.ErrNoRowInserted
	}
	return id, nil
}

func (q *Queue) insertJob(ctx context.Context, runner sqlRunner, cfg enqueueConfig, payloadJSON string, runAt, now time.Time) (int64, error) {
	qi := q.conn.QuoteIdentifier
	var uniqueVal any
	if cfg.uniqueKey != "" {
		uniqueVal = cfg.uniqueKey
	}
	query := fmt.Sprintf(
		"INSERT INTO %s (%s, %s, %s, %s, %s, %s, %s, %s, %s, %s, %s) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		qi(q.table),
		qi("queue"), qi("kind"), qi("payload"), qi("state"), qi("priority"),
		qi("attempt"), qi("max_attempts"), qi("run_at"), qi("unique_key"),
		qi("created"), qi("modified"),
	)
	nowText := formatDBTime(now)
	return runner.insertReturningID(
		ctx, query,
		cfg.queue, cfg.kind, payloadJSON, StatePending, cfg.priority,
		0, cfg.maxAttempts, formatDBTime(runAt), uniqueVal,
		nowText, nowText,
	)
}

func (q *Queue) findActiveUniqueID(ctx context.Context, runner sqlRunner, uniqueKey string) (int64, bool, error) {
	qi := q.conn.QuoteIdentifier
	query := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = ? AND %s IN (?, ?, ?) ORDER BY %s ASC LIMIT 1",
		qi("id"), qi(q.table), qi("unique_key"), qi("state"), qi("id"),
	)
	var existingID int64
	found, err := runner.queryRowScan(ctx, query, []any{uniqueKey, StatePending, StateRunning, StateRetryable}, &existingID)
	return existingID, found, err
}

func (q *Queue) enqueueUniqueInTx(ctx context.Context, runner sqlRunner, cfg enqueueConfig, payloadJSON string, runAt, now time.Time) (int64, error) {
	if isPostgres(q.conn) {
		lockKey := postgresUniqueLockKey(q.conn.Driver().Schema(), q.table, cfg.uniqueKey)
		if _, err := runner.queryRowScan(ctx, "SELECT pg_advisory_xact_lock(?)", []any{lockKey}, new(any)); err != nil {
			return 0, fmt.Errorf("jobs: acquire advisory lock: %w", err)
		}
		return q.enqueueUniqueCore(ctx, runner, cfg, payloadJSON, runAt, now, true)
	}
	return q.enqueueUniqueCore(ctx, runner, cfg, payloadJSON, runAt, now, false)
}

func (q *Queue) enqueueUniqueCore(
	ctx context.Context,
	runner sqlRunner,
	cfg enqueueConfig,
	payloadJSON string,
	runAt, now time.Time,
	useSavepoint bool,
) (int64, error) {
	const maxAttempts = 3
	for range maxAttempts {
		existingID, found, err := q.findActiveUniqueID(ctx, runner, cfg.uniqueKey)
		if err != nil {
			return 0, err
		}
		if found {
			return existingID, ErrDuplicateJob
		}

		if useSavepoint {
			if _, err := runner.exec(ctx, "SAVEPOINT gocake_job_uq"); err != nil {
				return 0, err
			}
		}
		id, err := q.insertJob(ctx, runner, cfg, payloadJSON, runAt, now)
		if err == nil {
			if useSavepoint {
				if _, relErr := runner.exec(ctx, "RELEASE SAVEPOINT gocake_job_uq"); relErr != nil {
					return 0, relErr
				}
			}
			return id, nil
		}
		if useSavepoint {
			_, _ = runner.exec(context.WithoutCancel(ctx), "ROLLBACK TO SAVEPOINT gocake_job_uq")
			_, _ = runner.exec(context.WithoutCancel(ctx), "RELEASE SAVEPOINT gocake_job_uq")
		}
		if !database.IsUniqueViolation(err) {
			return 0, err
		}
		// Another concurrent writer committed the same unique_key first; look up its ID.
		existingID, found, findErr := q.findActiveUniqueID(ctx, runner, cfg.uniqueKey)
		if findErr != nil {
			return 0, findErr
		}
		if found {
			return existingID, ErrDuplicateJob
		}
	}
	return 0, fmt.Errorf("jobs: failed to enqueue unique job %q after retries", cfg.uniqueKey)
}

func mysqlUniqueLockName(schema, table, uniqueKey string) string {
	sum := sha256.Sum256([]byte("gocake_jobs_uq\x00" + schema + "\x00" + table + "\x00" + uniqueKey))
	return "gocake_job_" + hex.EncodeToString(sum[:24])
}

func postgresUniqueLockKey(schema, table, uniqueKey string) int64 {
	sum := sha256.Sum256([]byte("gocake_jobs_uq\x00" + schema + "\x00" + table + "\x00" + uniqueKey))
	return int64(binary.BigEndian.Uint64(sum[:8]) & ((1 << 63) - 1))
}

func acquireMySQLLock(ctx context.Context, runner sqlRunner, lockName string) error {
	var got sql.NullInt64
	ok, err := runner.queryRowScan(ctx, "SELECT GET_LOCK(?, 5)", []any{lockName}, &got)
	if err != nil {
		return fmt.Errorf("jobs: acquire MySQL lock %q: %w", lockName, err)
	}
	if !ok || !got.Valid || got.Int64 != 1 {
		return fmt.Errorf("jobs: failed to acquire MySQL lock %q", lockName)
	}
	return nil
}

func releaseMySQLLock(ctx context.Context, runner sqlRunner, lockName string) {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = runner.queryRowScan(releaseCtx, "SELECT RELEASE_LOCK(?)", []any{lockName}, new(any))
}
