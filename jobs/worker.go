package jobs

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// Worker polls the database for pending and retryable jobs, claims them
// atomically using dialect-appropriate locking, runs their registered handlers,
// applies exponential backoff with jitter on retryable failures, moves
// permanent or exhausted failures to 'dead', and reaps stale locks.
type Worker struct {
	conn              *database.Connection
	registry          *Registry
	table             string
	queues            []string
	id                string
	concurrency       int
	batchSize         int
	pollInterval      time.Duration
	visibilityTimeout time.Duration
	reapInterval      time.Duration
	reapIntervalSet   bool
	shutdownTimeout   time.Duration
	baseBackoff       time.Duration
	baseBackoffSet    bool
	maxBackoff        time.Duration
	jitterFraction    float64
	jitterSet         bool
	logger            *slog.Logger
	now               func() time.Time
}

// WorkerOption configures a Worker created with NewWorker.
type WorkerOption func(*Worker)

// WithWorkerTable sets the jobs table name (defaults to DefaultTable).
func WithWorkerTable(name string) WorkerOption {
	return func(w *Worker) {
		if name != "" {
			w.table = name
		}
	}
}

// WithWorkerQueue sets the single queue polled by the worker.
func WithWorkerQueue(name string) WorkerOption {
	return func(w *Worker) {
		if name != "" {
			w.queues = []string{name}
		}
	}
}

// WithWorkerQueues sets one or more queues polled by the worker.
func WithWorkerQueues(names ...string) WorkerOption {
	return func(w *Worker) {
		var clean []string
		for _, n := range names {
			if n != "" && !slices.Contains(clean, n) {
				clean = append(clean, n)
			}
		}
		if len(clean) > 0 {
			w.queues = clean
		}
	}
}

// WithWorkerID sets the worker identifier written to locked_by.
func WithWorkerID(id string) WorkerOption {
	return func(w *Worker) {
		if id != "" {
			w.id = id
		}
	}
}

// WithConcurrency sets the maximum number of jobs executed concurrently by Run.
func WithConcurrency(n int) WorkerOption {
	return func(w *Worker) {
		if n > 0 {
			w.concurrency = n
		}
	}
}

// WithBatchSize sets the maximum number of jobs claimed per poll transaction in Run.
func WithBatchSize(n int) WorkerOption {
	return func(w *Worker) {
		if n > 0 {
			w.batchSize = n
		}
	}
}

// WithPollInterval sets how long Run waits before polling again when no jobs are ready.
func WithPollInterval(d time.Duration) WorkerOption {
	return func(w *Worker) {
		if d > 0 {
			w.pollInterval = d
		}
	}
}

// WithVisibilityTimeout sets how long a claimed running job lock remains valid
// before ReapStale considers it stale and resets it.
func WithVisibilityTimeout(d time.Duration) WorkerOption {
	return func(w *Worker) {
		if d > 0 {
			w.visibilityTimeout = d
		}
	}
}

// WithReapInterval sets how often Run calls ReapStale (0 disables periodic reaping).
func WithReapInterval(d time.Duration) WorkerOption {
	return func(w *Worker) {
		w.reapInterval = max(d, 0)
		w.reapIntervalSet = true
	}
}

// WithShutdownTimeout sets how long Run waits for in-flight jobs after ctx is cancelled.
func WithShutdownTimeout(d time.Duration) WorkerOption {
	return func(w *Worker) {
		if d > 0 {
			w.shutdownTimeout = d
		}
	}
}

// WithBaseBackoff sets the initial retry delay before exponential scaling.
func WithBaseBackoff(d time.Duration) WorkerOption {
	return func(w *Worker) {
		w.baseBackoff = max(d, 0)
		w.baseBackoffSet = true
	}
}

// WithMaxBackoff sets the upper bound for retry backoff delays.
func WithMaxBackoff(d time.Duration) WorkerOption {
	return func(w *Worker) {
		if d > 0 {
			w.maxBackoff = d
		}
	}
}

// WithBackoffJitter sets the fractional random jitter added to retry delays (e.g. 0.25).
func WithBackoffJitter(fraction float64) WorkerOption {
	return func(w *Worker) {
		if fraction < 0 {
			fraction = 0
		}
		w.jitterFraction = fraction
		w.jitterSet = true
	}
}

// WithLogger sets the logger used by Worker for background error reporting.
func WithLogger(l *slog.Logger) WorkerOption {
	return func(w *Worker) {
		if l != nil {
			w.logger = l
		}
	}
}

// WithWorkerClock overrides the clock used by Worker (intended for testing).
func WithWorkerClock(fn func() time.Time) WorkerOption {
	return func(w *Worker) {
		if fn != nil {
			w.now = fn
		}
	}
}

// NewWorker creates a Worker polling conn and dispatching jobs to registry.
func NewWorker(conn *database.Connection, registry *Registry, opts ...WorkerOption) *Worker {
	if registry == nil {
		registry = NewRegistry()
	}
	w := &Worker{
		conn:              conn,
		registry:          registry,
		table:             DefaultTable,
		queues:            []string{DefaultQueue},
		id:                defaultWorkerID(),
		concurrency:       DefaultConcurrency,
		batchSize:         DefaultBatchSize,
		pollInterval:      DefaultPollInterval,
		visibilityTimeout: DefaultVisibilityTimeout,
		reapInterval:      DefaultReapInterval,
		shutdownTimeout:   DefaultShutdownTimeout,
		baseBackoff:       DefaultBaseBackoff,
		maxBackoff:        DefaultMaxBackoff,
		jitterFraction:    DefaultBackoffJitter,
		logger:            slog.New(slog.DiscardHandler),
		now:               time.Now,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(w)
		}
	}
	if !w.reapIntervalSet {
		// Adapt default reap cadence when a shorter visibility timeout is configured.
		w.reapInterval = min(DefaultReapInterval, max(w.visibilityTimeout/2, 25*time.Millisecond))
	}
	if !w.baseBackoffSet {
		w.baseBackoff = DefaultBaseBackoff
	}
	if !w.jitterSet {
		w.jitterFraction = DefaultBackoffJitter
	}
	return w
}

// Run polls and processes jobs until ctx is cancelled, then stops claiming new
// jobs and waits up to ShutdownTimeout for in-flight jobs to finish.
func (w *Worker) Run(ctx context.Context) error {
	if w == nil || w.conn == nil {
		return ErrNilConnection
	}
	if ctx.Err() != nil {
		return nil
	}

	jobBaseCtx, cancelJobs := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelJobs()

	var (
		wg     sync.WaitGroup
		active atomic.Int64
		freeCh = make(chan struct{}, 1)
	)

	var reapTicker *time.Ticker
	var reapCh <-chan time.Time
	if w.reapInterval > 0 {
		reapTicker = time.NewTicker(w.reapInterval)
		defer reapTicker.Stop()
		reapCh = reapTicker.C
	}

	notifyFree := func() {
		select {
		case freeCh <- struct{}{}:
		default:
		}
	}

claimLoop:
	for ctx.Err() == nil {
		avail := w.concurrency - int(active.Load())
		if avail <= 0 {
			select {
			case <-ctx.Done():
				break claimLoop
			case <-freeCh:
				continue
			case <-reapCh:
				if _, err := w.ReapStale(ctx); err != nil && ctx.Err() == nil {
					w.logger.Warn("jobs: reap stale locks failed", slog.Any("error", err))
				}
				continue
			}
		}

		limit := min(avail, w.batchSize)
		if limit < 1 {
			limit = 1
		}
		claimed, err := w.claimBatch(ctx, limit)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			w.logger.Warn("jobs: claim batch failed", slog.Any("error", err))
			if !waitOrReap(ctx, w.pollInterval, reapCh, func() {
				if _, rerr := w.ReapStale(ctx); rerr != nil && ctx.Err() == nil {
					w.logger.Warn("jobs: reap stale locks failed", slog.Any("error", rerr))
				}
			}) {
				break
			}
			continue
		}

		for _, job := range claimed {
			active.Add(1)
			wg.Add(1)
			go func(j *Job) {
				defer wg.Done()
				defer func() {
					active.Add(-1)
					notifyFree()
				}()
				if err := w.executeJob(jobBaseCtx, j); err != nil {
					w.logger.Error("jobs: persist job result failed", slog.Int64("job_id", j.ID), slog.Any("error", err))
				}
			}(job)
		}

		if len(claimed) == limit {
			continue
		}

		// Queue had fewer ready jobs than requested; pause before next poll.
		timer := time.NewTimer(w.pollInterval)
	waitLoop:
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				break claimLoop
			case <-timer.C:
				break waitLoop
			case <-reapCh:
				if _, rerr := w.ReapStale(ctx); rerr != nil && ctx.Err() == nil {
					w.logger.Warn("jobs: reap stale locks failed", slog.Any("error", rerr))
				}
			}
		}
	}

	done := make(chan struct{})
	go func() {
		wg.Wait()
		close(done)
	}()

	timer := time.NewTimer(w.shutdownTimeout)
	defer timer.Stop()
	select {
	case <-done:
		return nil
	case <-timer.C:
		cancelJobs()
		return fmt.Errorf("jobs: shutdown timed out after %s: %w", w.shutdownTimeout, context.DeadlineExceeded)
	}
}

func waitOrReap(ctx context.Context, d time.Duration, reapCh <-chan time.Time, onReap func()) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer.C:
			return true
		case <-reapCh:
			onReap()
		}
	}
}

// ProcessOne claims and processes at most one ready job synchronously. It
// returns (true, nil) when a job was claimed and its outcome (completed,
// retryable, or dead) was persisted, (false, nil) when no ready job existed,
// or an error if claiming or updating the database failed.
func (w *Worker) ProcessOne(ctx context.Context) (bool, error) {
	if w == nil || w.conn == nil {
		return false, ErrNilConnection
	}
	claimed, err := w.claimBatch(ctx, 1)
	if err != nil {
		return false, err
	}
	if len(claimed) == 0 {
		return false, nil
	}
	if err := w.executeJob(ctx, claimed[0]); err != nil {
		return true, err
	}
	return true, nil
}

// ProcessAll drains all currently ready jobs synchronously, returning the number
// of jobs processed.
func (w *Worker) ProcessAll(ctx context.Context) (int, error) {
	if w == nil || w.conn == nil {
		return 0, ErrNilConnection
	}
	count := 0
	for {
		processed, err := w.ProcessOne(ctx)
		if processed {
			count++
		}
		if err != nil {
			return count, err
		}
		if !processed {
			return count, nil
		}
	}
}

// ReapStale resets running jobs whose locked_at is at or before
// now - VisibilityTimeout back to 'retryable' (or 'dead' when attempt >= max_attempts).
func (w *Worker) ReapStale(ctx context.Context) (int64, error) {
	if w == nil || w.conn == nil {
		return 0, ErrNilConnection
	}
	now := w.now().UTC()
	cutoff := now.Add(-w.visibilityTimeout)
	nowText := formatDBTime(now)
	cutoffText := formatDBTime(cutoff)
	qi := w.conn.QuoteIdentifier

	queueClause, queueArgs := w.queuePredicate()
	var total int64

	err := retrySQLiteBusy(ctx, w.conn, func() error {
		total = 0
		return w.conn.Transactional(ctx, func(txCtx context.Context) error {
			deadSQL := fmt.Sprintf(
				"UPDATE %s SET %s = ?, %s = NULL, %s = NULL, %s = COALESCE(%s, ?), %s = ? "+
					"WHERE %s AND %s = ? AND %s IS NOT NULL AND %s <= ? AND %s >= %s",
				qi(w.table),
				qi("state"), qi("locked_at"), qi("locked_by"),
				qi("last_error"), qi("last_error"), qi("modified"),
				queueClause, qi("state"), qi("locked_at"), qi("locked_at"),
				qi("attempt"), qi("max_attempts"),
			)
			deadArgs := make([]any, 0, 4+len(queueArgs)+2)
			deadArgs = append(deadArgs, StateDead, "visibility timeout exceeded", nowText)
			deadArgs = append(deadArgs, queueArgs...)
			deadArgs = append(deadArgs, StateRunning, cutoffText)

			resDead, err := w.conn.Execute(txCtx, deadSQL, deadArgs...)
			if err != nil {
				return err
			}
			if n, nerr := resDead.RowsAffected(); nerr == nil {
				total += n
			}

			retrySQL := fmt.Sprintf(
				"UPDATE %s SET %s = ?, %s = ?, %s = NULL, %s = NULL, %s = ? "+
					"WHERE %s AND %s = ? AND %s IS NOT NULL AND %s <= ? AND %s < %s",
				qi(w.table),
				qi("state"), qi("run_at"), qi("locked_at"), qi("locked_by"), qi("modified"),
				queueClause, qi("state"), qi("locked_at"), qi("locked_at"),
				qi("attempt"), qi("max_attempts"),
			)
			retryArgs := make([]any, 0, 3+len(queueArgs)+2)
			retryArgs = append(retryArgs, StateRetryable, nowText, nowText)
			retryArgs = append(retryArgs, queueArgs...)
			retryArgs = append(retryArgs, StateRunning, cutoffText)

			resRetry, err := w.conn.Execute(txCtx, retrySQL, retryArgs...)
			if err != nil {
				return err
			}
			if n, nerr := resRetry.RowsAffected(); nerr == nil {
				total += n
			}
			return nil
		})
	})
	return total, err
}

func (w *Worker) claimBatch(ctx context.Context, limit int) ([]*Job, error) {
	if limit < 1 {
		return nil, nil
	}
	qi := w.conn.QuoteIdentifier
	queueClause, queueArgs := w.queuePredicate()
	selectBase := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s AND %s IN (?, ?) AND %s <= ? ORDER BY %s DESC, %s ASC, %s ASC LIMIT ?",
		jobSelectColumns(w.conn),
		qi(w.table),
		queueClause,
		qi("state"),
		qi("run_at"),
		qi("priority"),
		qi("run_at"),
		qi("id"),
	)
	if !isSQLite(w.conn) {
		selectBase += " FOR UPDATE SKIP LOCKED"
	}

	var claimed []*Job
	err := retrySQLiteBusy(ctx, w.conn, func() error {
		claimed = nil
		return w.conn.Transactional(ctx, func(txCtx context.Context) error {
			now := w.now().UTC()
			nowText := formatDBTime(now)

			selectArgs := make([]any, 0, len(queueArgs)+4)
			selectArgs = append(selectArgs, queueArgs...)
			selectArgs = append(selectArgs, StatePending, StateRetryable, nowText, limit)

			var err error
			claimed, err = w.scanJobs(txCtx, selectBase, selectArgs...)
			if err != nil {
				return err
			}
			if len(claimed) == 0 {
				return nil
			}

			placeholders := make([]string, len(claimed))
			updateArgs := make([]any, 0, 5+len(claimed)+2)
			updateArgs = append(updateArgs, StateRunning, nowText, w.id, nowText)
			for i, j := range claimed {
				placeholders[i] = "?"
				updateArgs = append(updateArgs, j.ID)
			}

			updateSQL := fmt.Sprintf(
				"UPDATE %s SET %s = ?, %s = %s + 1, %s = ?, %s = ?, %s = ? WHERE %s IN (%s)",
				qi(w.table),
				qi("state"),
				qi("attempt"), qi("attempt"),
				qi("locked_at"),
				qi("locked_by"),
				qi("modified"),
				qi("id"),
				strings.Join(placeholders, ", "),
			)
			if isSQLite(w.conn) {
				updateSQL += fmt.Sprintf(" AND %s IN (?, ?)", qi("state"))
				updateArgs = append(updateArgs, StatePending, StateRetryable)
			}

			res, err := w.conn.Execute(txCtx, updateSQL, updateArgs...)
			if err != nil {
				return err
			}
			if isSQLite(w.conn) {
				affected, affErr := res.RowsAffected()
				if affErr != nil {
					return affErr
				}
				if affected <= 0 {
					claimed = nil
					return nil
				}
				if affected < int64(len(claimed)) {
					verifySQL := fmt.Sprintf(
						"SELECT %s FROM %s WHERE %s IN (%s) AND %s = ? AND %s = ? ORDER BY %s DESC, %s ASC, %s ASC",
						jobSelectColumns(w.conn),
						qi(w.table),
						qi("id"),
						strings.Join(placeholders, ", "),
						qi("locked_by"),
						qi("state"),
						qi("priority"),
						qi("run_at"),
						qi("id"),
					)
					verifyArgs := make([]any, 0, len(claimed)+2)
					for _, j := range claimed {
						verifyArgs = append(verifyArgs, j.ID)
					}
					verifyArgs = append(verifyArgs, w.id, StateRunning)
					claimed, err = w.scanJobs(txCtx, verifySQL, verifyArgs...)
					return err
				}
			}

			lockedAt := now
			for _, j := range claimed {
				j.State = StateRunning
				j.Attempt++
				j.LockedAt = &lockedAt
				j.LockedBy = w.id
				j.Modified = now
			}
			return nil
		})
	})
	if err != nil {
		return nil, err
	}
	return claimed, nil
}

func (w *Worker) executeJob(ctx context.Context, job *Job) error {
	handlerErr := w.invokeHandler(ctx, job)

	// Persist final state even if outer Run context is draining during shutdown.
	persistCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), max(w.shutdownTimeout, 5*time.Second))
	defer cancel()

	if handlerErr == nil {
		return w.markCompleted(persistCtx, job.ID)
	}
	return w.markFailed(persistCtx, job, handlerErr)
}

func (w *Worker) invokeHandler(ctx context.Context, job *Job) (err error) {
	fn, ok := w.registry.lookup(job.Kind)
	if !ok {
		return Discard(fmt.Errorf("%w: %s", ErrUnknownKind, job.Kind))
	}
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("jobs: panic in handler %q: %v", job.Kind, r)
		}
	}()
	return fn(ctx, job.Payload)
}

func (w *Worker) scanJobs(ctx context.Context, query string, args ...any) ([]*Job, error) {
	rows, err := w.conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	var out []*Job
	for rows.Next() {
		job, scanErr := scanJob(rows)
		if scanErr != nil {
			_ = rows.Close()
			return nil, scanErr
		}
		out = append(out, job)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	return out, nil
}

func (w *Worker) execFencedUpdate(ctx context.Context, jobID int64, query string, args ...any) error {
	return retrySQLiteBusy(ctx, w.conn, func() error {
		res, err := w.conn.Execute(ctx, query, args...)
		if err != nil {
			return err
		}
		n, affErr := res.RowsAffected()
		if affErr != nil {
			return affErr
		}
		if n == 0 {
			w.logger.Warn("lost job lock before persisting outcome", "job_id", jobID, "worker_id", w.id)
		}
		return nil
	})
}

func (w *Worker) markCompleted(ctx context.Context, id int64) error {
	nowText := formatDBTime(w.now().UTC())
	qi := w.conn.QuoteIdentifier
	query := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = NULL, %s = NULL, %s = NULL, %s = ? WHERE %s = ? AND %s = ? AND %s = ?",
		qi(w.table), qi("state"), qi("locked_at"), qi("locked_by"), qi("last_error"), qi("modified"),
		qi("id"), qi("locked_by"), qi("state"),
	)
	return w.execFencedUpdate(ctx, id, query, StateCompleted, nowText, id, w.id, StateRunning)
}

func (w *Worker) markFailed(ctx context.Context, job *Job, jobErr error) error {
	now := w.now().UTC()
	nowText := formatDBTime(now)
	errMsg := sanitizeDBText(jobErr.Error())
	qi := w.conn.QuoteIdentifier

	if errors.Is(jobErr, ErrDiscard) || job.Attempt >= job.MaxAttempts {
		query := fmt.Sprintf(
			"UPDATE %s SET %s = ?, %s = NULL, %s = NULL, %s = ?, %s = ? WHERE %s = ? AND %s = ? AND %s = ?",
			qi(w.table), qi("state"), qi("locked_at"), qi("locked_by"), qi("last_error"), qi("modified"),
			qi("id"), qi("locked_by"), qi("state"),
		)
		return w.execFencedUpdate(ctx, job.ID, query, StateDead, errMsg, nowText, job.ID, w.id, StateRunning)
	}

	nextRunAt := now.Add(w.nextRetryDelay(job.Attempt))
	query := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = ?, %s = NULL, %s = NULL, %s = ?, %s = ? WHERE %s = ? AND %s = ? AND %s = ?",
		qi(w.table), qi("state"), qi("run_at"), qi("locked_at"), qi("locked_by"), qi("last_error"), qi("modified"),
		qi("id"), qi("locked_by"), qi("state"),
	)
	return w.execFencedUpdate(ctx, job.ID, query, StateRetryable, formatDBTime(nextRunAt), errMsg, nowText, job.ID, w.id, StateRunning)
}

func (w *Worker) nextRetryDelay(attempt int) time.Duration {
	base := w.baseBackoff
	if base <= 0 {
		return 0
	}
	maxBackoff := w.maxBackoff
	if maxBackoff <= 0 {
		maxBackoff = DefaultMaxBackoff
	}
	if maxBackoff < base {
		maxBackoff = base
	}

	shift := max(attempt-1, 0)
	delay := base
	for range shift {
		if delay >= maxBackoff/2 {
			delay = maxBackoff
			break
		}
		delay *= 2
	}
	if delay > maxBackoff {
		delay = maxBackoff
	}
	if w.jitterFraction > 0 && delay > 0 {
		maxJitter := time.Duration(float64(delay) * w.jitterFraction)
		if maxJitter > 0 {
			delay += time.Duration(cryptoRandInt64N(int64(maxJitter) + 1))
		}
	}
	if delay > maxBackoff {
		delay = maxBackoff
	}
	return delay
}

func (w *Worker) queuePredicate() (string, []any) {
	qCol := w.conn.QuoteIdentifier("queue")
	if len(w.queues) == 1 {
		return qCol + " = ?", []any{w.queues[0]}
	}
	placeholders := make([]string, len(w.queues))
	args := make([]any, len(w.queues))
	for i, q := range w.queues {
		placeholders[i] = "?"
		args[i] = q
	}
	return fmt.Sprintf("%s IN (%s)", qCol, strings.Join(placeholders, ", ")), args
}

func cryptoRandInt64N(n int64) int64 {
	if n <= 1 {
		return 0
	}
	v, err := rand.Int(rand.Reader, big.NewInt(n))
	if err != nil {
		return 0
	}
	return v.Int64()
}

func defaultWorkerID() string {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "worker"
	}
	var b [4]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("%s-%d-%x", host, os.Getpid(), b)
}
