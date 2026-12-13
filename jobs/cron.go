package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gocake-dev/gocake/database"
)

var errCronLockMissing = errors.New("jobs: cron lock row missing")

// CronSchedule represents a parsed 5-field cron expression, standard macro
// (@hourly, @daily, @midnight, @weekly, @monthly, @yearly, @annually), or
// @every <duration> interval evaluated in a configured time.Location.
type CronSchedule struct {
	expr        string
	loc         *time.Location
	every       time.Duration
	minutes     [60]bool
	hours       [24]bool
	dom         [32]bool
	months      [13]bool
	dow         [7]bool
	domWildcard bool
	dowWildcard bool
}

var monthNames = map[string]int{
	"jan": 1, "feb": 2, "mar": 3, "apr": 4,
	"may": 5, "jun": 6, "jul": 7, "aug": 8,
	"sep": 9, "oct": 10, "nov": 11, "dec": 12,
}

var dowNames = map[string]int{
	"sun": 0, "mon": 1, "tue": 2, "wed": 3,
	"thu": 4, "fri": 5, "sat": 6,
}

var maxDaysInMonth = [13]int{0, 31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31}

// ParseCron parses a standard 5-field cron expression ("minute hour dom month dow"),
// standard @macros (@hourly, @daily, @midnight, @weekly, @monthly, @yearly, @annually),
// or "@every <duration>". Optional loc defaults to time.UTC.
func ParseCron(expr string, loc ...*time.Location) (*CronSchedule, error) {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" {
		return nil, fmt.Errorf("%w: empty expression", ErrInvalidCron)
	}

	location := time.UTC
	if len(loc) > 0 && loc[0] != nil {
		location = loc[0]
	}

	sched := &CronSchedule{
		expr: trimmed,
		loc:  location,
	}

	if strings.HasPrefix(trimmed, "@") {
		if err := parseCronMacro(trimmed, sched); err != nil {
			return nil, err
		}
		return sched, nil
	}

	if err := parseFiveFieldCron(trimmed, sched); err != nil {
		return nil, err
	}
	return sched, nil
}

func parseCronMacro(expr string, sched *CronSchedule) error {
	fields := strings.Fields(expr)
	macro := strings.ToLower(fields[0])

	if macro == "@every" {
		if len(fields) != 2 {
			return fmt.Errorf("%w: %q requires a single duration argument", ErrInvalidCron, expr)
		}
		d, err := time.ParseDuration(fields[1])
		if err != nil {
			return fmt.Errorf("%w: invalid @every duration %q: %w", ErrInvalidCron, fields[1], err)
		}
		if d <= 0 {
			return fmt.Errorf("%w: @every duration must be positive, got %s", ErrInvalidCron, d)
		}
		sched.every = d
		return nil
	}

	if len(fields) != 1 {
		return fmt.Errorf("%w: unexpected arguments for macro %q", ErrInvalidCron, expr)
	}

	switch macro {
	case "@hourly":
		return parseFiveFieldCron("0 * * * *", sched)
	case "@daily", "@midnight":
		return parseFiveFieldCron("0 0 * * *", sched)
	case "@weekly":
		return parseFiveFieldCron("0 0 * * 0", sched)
	case "@monthly":
		return parseFiveFieldCron("0 0 1 * *", sched)
	case "@yearly", "@annually":
		return parseFiveFieldCron("0 0 1 1 *", sched)
	default:
		return fmt.Errorf("%w: unknown macro %q", ErrInvalidCron, expr)
	}
}

func parseFiveFieldCron(expr string, sched *CronSchedule) error {
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return fmt.Errorf("%w: expected 5 fields, got %d in %q", ErrInvalidCron, len(fields), expr)
	}

	if err := parseCronField(fields[0], 0, 59, nil, sched.minutes[:]); err != nil {
		return fmt.Errorf("%w: minute field %q: %w", ErrInvalidCron, fields[0], err)
	}
	if err := parseCronField(fields[1], 0, 23, nil, sched.hours[:]); err != nil {
		return fmt.Errorf("%w: hour field %q: %w", ErrInvalidCron, fields[1], err)
	}
	if err := parseCronField(fields[2], 1, 31, nil, sched.dom[:]); err != nil {
		return fmt.Errorf("%w: day-of-month field %q: %w", ErrInvalidCron, fields[2], err)
	}
	if err := parseCronField(fields[3], 1, 12, monthNames, sched.months[:]); err != nil {
		return fmt.Errorf("%w: month field %q: %w", ErrInvalidCron, fields[3], err)
	}

	var rawDow [8]bool
	if err := parseCronField(fields[4], 0, 7, dowNames, rawDow[:]); err != nil {
		return fmt.Errorf("%w: day-of-week field %q: %w", ErrInvalidCron, fields[4], err)
	}
	for i := range 7 {
		sched.dow[i] = rawDow[i]
	}
	if rawDow[7] {
		sched.dow[0] = true
	}

	sched.domWildcard = fields[2] == "*"
	sched.dowWildcard = fields[4] == "*"

	if !sched.domWildcard && sched.dowWildcard && !hasValidMonthDayCombo(sched) {
		return fmt.Errorf("%w: impossible calendar date in %q", ErrInvalidCron, expr)
	}
	return nil
}

func hasValidMonthDayCombo(sched *CronSchedule) bool {
	for m := 1; m <= 12; m++ {
		if !sched.months[m] {
			continue
		}
		for d := 1; d <= maxDaysInMonth[m]; d++ {
			if sched.dom[d] {
				return true
			}
		}
	}
	return false
}

func parseCronField(field string, minVal, maxVal int, names map[string]int, out []bool) error {
	if field == "" {
		return errors.New("empty field")
	}
	parts := strings.Split(field, ",")
	for _, part := range parts {
		if part == "" {
			return errors.New("empty list element")
		}
		if err := parseCronRange(part, minVal, maxVal, names, out); err != nil {
			return err
		}
	}
	return nil
}

func parseCronRange(expr string, minVal, maxVal int, names map[string]int, out []bool) error {
	rangePart, stepPart, hasStep := strings.Cut(expr, "/")
	step := 1
	if hasStep {
		if stepPart == "" {
			return errors.New("missing step value")
		}
		n, err := strconv.Atoi(stepPart)
		if err != nil || n <= 0 {
			return fmt.Errorf("invalid step %q", stepPart)
		}
		step = n
	}

	var start, end int
	switch {
	case rangePart == "*":
		start, end = minVal, maxVal
	case strings.Contains(rangePart, "-"):
		left, right, _ := strings.Cut(rangePart, "-")
		if left == "" || right == "" || strings.Contains(right, "-") {
			return fmt.Errorf("invalid range %q", rangePart)
		}
		var err error
		if start, err = parseCronAtom(left, minVal, maxVal, names); err != nil {
			return err
		}
		if end, err = parseCronAtom(right, minVal, maxVal, names); err != nil {
			return err
		}
		if start > end {
			return fmt.Errorf("range start %d exceeds end %d", start, end)
		}
	default:
		val, err := parseCronAtom(rangePart, minVal, maxVal, names)
		if err != nil {
			return err
		}
		start = val
		if hasStep {
			end = maxVal
		} else {
			end = val
		}
	}

	for v := start; v <= end; v += step {
		out[v] = true
	}
	return nil
}

func parseCronAtom(atom string, minVal, maxVal int, names map[string]int) (int, error) {
	if names != nil {
		if v, ok := names[strings.ToLower(atom)]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(atom)
	if err != nil {
		return 0, fmt.Errorf("invalid value %q", atom)
	}
	if v < minVal || v > maxVal {
		return 0, fmt.Errorf("value %d out of range [%d, %d]", v, minVal, maxVal)
	}
	return v, nil
}

// Next returns the earliest scheduled time strictly after after in the
// schedule's configured location. It returns the zero time if no match exists
// within 8 years (or if c is nil).
func (c *CronSchedule) Next(after time.Time) time.Time {
	if c == nil {
		return time.Time{}
	}
	loc := c.loc
	if loc == nil {
		loc = time.UTC
	}
	if c.every > 0 {
		return after.In(loc).Add(c.every)
	}

	t := after.In(loc)
	// Advance strictly past the current second/nanosecond to the next minute boundary.
	t = t.Add(time.Minute - time.Duration(t.Second())*time.Second - time.Duration(t.Nanosecond())*time.Nanosecond)
	maxYear := t.Year() + 8

	for t.Year() <= maxYear {
		if !c.months[int(t.Month())] {
			nextMonth := time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc)
			if !nextMonth.After(t) {
				nextMonth = t.Add(24 * time.Hour)
			}
			t = nextMonth
			continue
		}
		if !c.dayMatches(t) {
			nextDay := time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc)
			if !nextDay.After(t) {
				nextDay = t.Add(time.Hour)
			}
			t = nextDay
			continue
		}
		if !c.hours[t.Hour()] {
			t = t.Add(time.Duration(60-t.Minute()) * time.Minute)
			continue
		}
		if !c.minutes[t.Minute()] {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}

func (c *CronSchedule) dayMatches(t time.Time) bool {
	domOK := c.dom[t.Day()]
	dowOK := c.dow[int(t.Weekday())]
	if !c.domWildcard && !c.dowWildcard {
		return domOK || dowOK
	}
	return domOK && dowOK
}

// Location returns the schedule's configured time zone (time.UTC by default).
func (c *CronSchedule) Location() *time.Location {
	if c == nil || c.loc == nil {
		return time.UTC
	}
	return c.loc
}

// String returns the original cron expression string.
func (c *CronSchedule) String() string {
	if c == nil {
		return ""
	}
	return c.expr
}

// CronJobInfo describes a scheduled cron job and its optional distributed lock state.
type CronJobInfo struct {
	Name        string     `json:"name"`
	Expr        string     `json:"expr"`
	Kind        string     `json:"kind"`
	Queue       string     `json:"queue"`
	Timezone    string     `json:"timezone"`
	UniqueKey   string     `json:"unique_key,omitempty"`
	NextRunAt   *time.Time `json:"next_run_at,omitempty"`
	LockedUntil *time.Time `json:"locked_until,omitempty"`
	LockedBy    string     `json:"locked_by,omitempty"`
	LastRunAt   *time.Time `json:"last_run_at,omitempty"`
}

type cronConfig struct {
	loc         *time.Location
	queue       string
	uniqueKey   string
	priority    int
	hasPriority bool
	maxAttempts int
	hasMaxAtt   bool
}

// CronOption configures a scheduled cron job registered via Scheduler.Schedule.
type CronOption func(*cronConfig)

// WithTimezone sets the time.Location used to evaluate the cron expression
// (defaults to time.UTC).
func WithTimezone(loc *time.Location) CronOption {
	return func(c *cronConfig) {
		if loc != nil {
			c.loc = loc
		}
	}
}

// WithCronQueue sets the destination queue for jobs enqueued by this cron entry.
func WithCronQueue(queue string) CronOption {
	return func(c *cronConfig) {
		if queue != "" {
			c.queue = queue
		}
	}
}

// WithCronUniqueKey sets an optional unique_key passed when enqueueing the cron job.
// If an active job with the same key already exists, the tick is treated as skipped
// while still advancing next_run_at.
func WithCronUniqueKey(key string) CronOption {
	return func(c *cronConfig) {
		c.uniqueKey = key
	}
}

// WithCronPriority sets the job priority for enqueued runs of this cron job.
func WithCronPriority(priority int) CronOption {
	return func(c *cronConfig) {
		c.priority = priority
		c.hasPriority = true
	}
}

// WithCronMaxAttempts sets max_attempts for enqueued runs of this cron job.
func WithCronMaxAttempts(n int) CronOption {
	return func(c *cronConfig) {
		c.maxAttempts = n
		c.hasMaxAtt = true
	}
}

type scheduledCronJob struct {
	name           string
	expr           string
	kind           string
	payload        json.RawMessage
	schedule       *CronSchedule
	queue          string
	uniqueKey      string
	priority       int
	hasPriority    bool
	maxAttempts    int
	hasMaxAtt      bool
	initialNextRun time.Time
	seeded         atomic.Bool
}

func (j *scheduledCronJob) nextRunAfter(prevNextRun, now time.Time) time.Time {
	now = now.UTC().Truncate(time.Microsecond)
	if !prevNextRun.IsZero() {
		candidate := j.schedule.Next(prevNextRun).UTC().Truncate(time.Microsecond)
		if candidate.After(now) {
			return candidate
		}
	}
	next := j.schedule.Next(now).UTC().Truncate(time.Microsecond)
	if !next.IsZero() && !next.After(now) {
		next = now.Add(time.Microsecond)
	}
	return next
}

// Scheduler evaluates declarative cron schedules and uses distributed database
// lease locks in gocake_cron_locks so concurrent scheduler instances enqueue
// each due tick exactly once across SQLite, PostgreSQL, and MySQL/MariaDB.
type Scheduler struct {
	conn          *database.Connection
	queue         *Queue
	table         string
	id            string
	pollInterval  time.Duration
	leaseDuration time.Duration
	defaultLoc    *time.Location
	logger        *slog.Logger
	now           func() time.Time

	mu   sync.RWMutex
	jobs map[string]*scheduledCronJob
}

// SchedulerOption configures a Scheduler created with NewScheduler.
type SchedulerOption func(*Scheduler)

// WithSchedulerTable sets the cron locks table name (defaults to DefaultCronLocksTable).
func WithSchedulerTable(name string) SchedulerOption {
	return func(s *Scheduler) {
		if name != "" {
			s.table = name
		}
	}
}

// WithSchedulerID sets the scheduler instance identifier stored in locked_by.
func WithSchedulerID(id string) SchedulerOption {
	return func(s *Scheduler) {
		if id != "" {
			s.id = id
		}
	}
}

// WithSchedulerPollInterval sets how often Run evaluates schedules.
func WithSchedulerPollInterval(d time.Duration) SchedulerOption {
	return func(s *Scheduler) {
		if d > 0 {
			s.pollInterval = d
		}
	}
}

// WithSchedulerLeaseDuration sets the maximum lease duration written to locked_until.
func WithSchedulerLeaseDuration(d time.Duration) SchedulerOption {
	return func(s *Scheduler) {
		if d > 0 {
			s.leaseDuration = d
		}
	}
}

// WithSchedulerTimezone sets the default time.Location for schedules that omit WithTimezone.
func WithSchedulerTimezone(loc *time.Location) SchedulerOption {
	return func(s *Scheduler) {
		if loc != nil {
			s.defaultLoc = loc
		}
	}
}

// WithSchedulerLogger sets the logger used by Scheduler.Run for background errors.
func WithSchedulerLogger(l *slog.Logger) SchedulerOption {
	return func(s *Scheduler) {
		if l != nil {
			s.logger = l
		}
	}
}

// WithSchedulerClock overrides the clock used by Scheduler (intended for testing).
func WithSchedulerClock(fn func() time.Time) SchedulerOption {
	return func(s *Scheduler) {
		if fn != nil {
			s.now = fn
		}
	}
}

// NewScheduler constructs a declarative cron Scheduler backed by conn and queue.
// If queue is nil and conn is non-nil, NewQueue(conn) is used.
func NewScheduler(conn *database.Connection, queue *Queue, opts ...SchedulerOption) *Scheduler {
	if queue == nil && conn != nil {
		queue = NewQueue(conn)
	}
	s := &Scheduler{
		conn:          conn,
		queue:         queue,
		table:         DefaultCronLocksTable,
		id:            defaultWorkerID(),
		pollInterval:  DefaultSchedulerPollInterval,
		leaseDuration: DefaultCronLeaseDuration,
		defaultLoc:    time.UTC,
		logger:        slog.New(slog.DiscardHandler),
		now:           time.Now,
		jobs:          make(map[string]*scheduledCronJob),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	return s
}

// Schedule registers a named cron job on s. The job enqueues kind with payload
// whenever expr fires in the configured timezone (default UTC).
func (s *Scheduler) Schedule(name, expr, kind string, payload any, opts ...CronOption) error {
	if s == nil {
		return errors.New("jobs: scheduler is nil")
	}
	if name == "" {
		return errors.New("jobs: cron job name must not be empty")
	}
	if kind == "" {
		return errors.New("jobs: cron job kind must not be empty")
	}

	defaultQueue := DefaultQueue
	if s.queue != nil && s.queue.defaultQueue != "" {
		defaultQueue = s.queue.defaultQueue
	}
	cfg := cronConfig{
		loc:   s.defaultLoc,
		queue: defaultQueue,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	if cfg.hasMaxAtt && cfg.maxAttempts < 1 {
		return fmt.Errorf("jobs: max_attempts must be at least 1, got %d", cfg.maxAttempts)
	}

	sched, err := ParseCron(expr, cfg.loc)
	if err != nil {
		return err
	}
	rawPayload, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("jobs: marshal cron payload for %q: %w", name, err)
	}

	now := s.now().UTC().Truncate(time.Microsecond)
	initialNextRun := sched.Next(now).UTC().Truncate(time.Microsecond)
	if initialNextRun.IsZero() {
		return fmt.Errorf("%w: no future occurrence for %q", ErrInvalidCron, expr)
	}

	entry := &scheduledCronJob{
		name:           name,
		expr:           sched.String(),
		kind:           kind,
		payload:        json.RawMessage(rawPayload),
		schedule:       sched,
		queue:          cfg.queue,
		uniqueKey:      cfg.uniqueKey,
		priority:       cfg.priority,
		hasPriority:    cfg.hasPriority,
		maxAttempts:    cfg.maxAttempts,
		hasMaxAtt:      cfg.hasMaxAtt,
		initialNextRun: initialNextRun,
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.jobs[name]; exists {
		return fmt.Errorf("jobs: cron job %q is already scheduled", name)
	}
	s.jobs[name] = entry
	return nil
}

// Tick performs one deterministic evaluation of all scheduled cron jobs,
// returning the number of jobs enqueued. Concurrent Scheduler instances racing
// on the same tick coordinate via gocake_cron_locks so each due tick enqueues
// at most once.
func (s *Scheduler) Tick(ctx context.Context) (int, error) {
	if s == nil || s.conn == nil {
		return 0, ErrNilConnection
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}

	jobs := s.snapshotJobs()
	enqueued := 0
	var errs []error
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			errs = append(errs, err)
			break
		}
		ok, err := s.evaluateJob(ctx, job)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if ok {
			enqueued++
		}
	}
	return enqueued, errors.Join(errs...)
}

// Run evaluates scheduled cron jobs on a ticker until ctx is cancelled,
// returning nil on graceful cancellation.
func (s *Scheduler) Run(ctx context.Context) error {
	if s == nil || s.conn == nil {
		return ErrNilConnection
	}
	if ctx.Err() != nil {
		return nil
	}

	if _, err := s.Tick(ctx); err != nil && ctx.Err() == nil {
		s.logger.Warn("jobs: scheduler tick failed", slog.Any("error", err))
	}

	interval := s.effectivePollInterval()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if _, err := s.Tick(ctx); err != nil && ctx.Err() == nil {
				s.logger.Warn("jobs: scheduler tick failed", slog.Any("error", err))
			}
		}
	}
}

func (s *Scheduler) effectivePollInterval() time.Duration {
	interval := s.pollInterval
	if interval <= 0 {
		interval = DefaultSchedulerPollInterval
	}
	for _, job := range s.snapshotJobs() {
		if d := job.schedule.every; d > 0 && d/2 < interval {
			interval = max(d/2, 5*time.Millisecond)
		}
	}
	return interval
}

func (s *Scheduler) snapshotJobs() []*scheduledCronJob {
	s.mu.RLock()
	defer s.mu.RUnlock()
	names := make([]string, 0, len(s.jobs))
	for name := range s.jobs {
		names = append(names, name)
	}
	slices.Sort(names)
	out := make([]*scheduledCronJob, len(names))
	for i, name := range names {
		out[i] = s.jobs[name]
	}
	return out
}

// Jobs returns a sorted snapshot of all cron jobs registered on s.
func (s *Scheduler) Jobs() []CronJobInfo {
	if s == nil {
		return nil
	}
	snapshot := s.snapshotJobs()
	out := make([]CronJobInfo, len(snapshot))
	for i, j := range snapshot {
		next := j.initialNextRun
		out[i] = CronJobInfo{
			Name:      j.name,
			Expr:      j.expr,
			Kind:      j.kind,
			Queue:     j.queue,
			Timezone:  j.schedule.Location().String(),
			UniqueKey: j.uniqueKey,
			NextRunAt: &next,
		}
	}
	return out
}

// Status returns all registered cron jobs enriched with live lock metadata
// stored in gocake_cron_locks.
func (s *Scheduler) Status(ctx context.Context) ([]CronJobInfo, error) {
	if s == nil {
		return nil, nil
	}
	out := s.Jobs()
	if s.conn == nil || len(out) == 0 {
		return out, nil
	}
	locks, err := queryCronLocksMap(ctx, s.conn, s.table)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if lock, ok := locks[out[i].Name]; ok {
			out[i].NextRunAt = lock.NextRunAt
			out[i].LockedUntil = lock.LockedUntil
			out[i].LockedBy = lock.LockedBy
			out[i].LastRunAt = lock.LastRunAt
		}
	}
	return out, nil
}

func (s *Scheduler) evaluateJob(ctx context.Context, job *scheduledCronJob) (bool, error) {
	for range 2 {
		if !job.seeded.Load() {
			if err := s.seedLock(ctx, job); err != nil {
				return false, err
			}
			job.seeded.Store(true)
		}

		claimed, err := s.claimAndEnqueue(ctx, job)
		if errors.Is(err, errCronLockMissing) {
			job.seeded.Store(false)
			continue
		}
		return claimed, err
	}
	return false, fmt.Errorf("jobs: failed to seed cron lock for %q", job.name)
}

func (s *Scheduler) seedLock(ctx context.Context, job *scheduledCronJob) error {
	qi := s.conn.QuoteIdentifier
	nowText := formatDBTime(s.now().UTC())
	nextText := formatDBTime(job.initialNextRun)

	var query string
	switch {
	case isPostgres(s.conn):
		query = fmt.Sprintf(
			"INSERT INTO %s (%s, %s, %s, %s) VALUES (?, ?, ?, ?) ON CONFLICT (%s) DO NOTHING",
			qi(s.table), qi("name"), qi("next_run_at"), qi("created"), qi("modified"), qi("name"),
		)
	case isMysql(s.conn):
		query = fmt.Sprintf(
			"INSERT IGNORE INTO %s (%s, %s, %s, %s) VALUES (?, ?, ?, ?)",
			qi(s.table), qi("name"), qi("next_run_at"), qi("created"), qi("modified"),
		)
	default:
		query = fmt.Sprintf(
			"INSERT OR IGNORE INTO %s (%s, %s, %s, %s) VALUES (?, ?, ?, ?)",
			qi(s.table), qi("name"), qi("next_run_at"), qi("created"), qi("modified"),
		)
	}

	return retrySQLiteBusy(ctx, s.conn, func() error {
		_, err := s.conn.Execute(ctx, query, job.name, nextText, nowText, nowText)
		return err
	})
}

func (s *Scheduler) claimAndEnqueue(ctx context.Context, job *scheduledCronJob) (bool, error) {
	qi := s.conn.QuoteIdentifier
	selectSQL := fmt.Sprintf(
		"SELECT %s FROM %s WHERE %s = ?",
		qi("next_run_at"), qi(s.table), qi("name"),
	)
	if !isSQLite(s.conn) {
		selectSQL += " FOR UPDATE"
	}

	updateSQL := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = ?, %s = ?, %s = ?, %s = ? WHERE %s = ? AND %s <= ?",
		qi(s.table),
		qi("next_run_at"), qi("locked_until"), qi("locked_by"), qi("last_run_at"), qi("modified"),
		qi("name"), qi("next_run_at"),
	)

	enqueued := false
	err := retrySQLiteBusy(ctx, s.conn, func() error {
		enqueued = false
		return s.conn.Transactional(ctx, func(txCtx context.Context) error {
			now := s.now().UTC().Truncate(time.Microsecond)
			nextRunAt, found, err := readCronLockNextRun(txCtx, s.conn, selectSQL, job.name)
			if err != nil {
				return err
			}
			if !found {
				return errCronLockMissing
			}
			if nextRunAt.After(now) {
				return nil
			}

			nextNextRun := job.nextRunAfter(nextRunAt, now)
			if nextNextRun.IsZero() {
				return fmt.Errorf("%w: no future occurrence for %q", ErrInvalidCron, job.name)
			}

			lockedUntil := nextNextRun
			if s.leaseDuration > 0 {
				candidate := now.Add(s.leaseDuration)
				if candidate.Before(lockedUntil) {
					lockedUntil = candidate
				}
			}

			nowText := formatDBTime(now)
			res, err := s.conn.Execute(
				txCtx,
				updateSQL,
				formatDBTime(nextNextRun),
				formatDBTime(lockedUntil),
				s.id,
				nowText,
				nowText,
				job.name,
				nowText,
			)
			if err != nil {
				return err
			}
			if n, nerr := res.RowsAffected(); nerr == nil && n == 0 {
				return nil
			}

			q := s.txQueue()
			enqOpts := make([]EnqueueOption, 0, 5)
			enqOpts = append(enqOpts, WithRunAt(now))
			if job.queue != "" {
				enqOpts = append(enqOpts, WithQueue(job.queue))
			}
			if job.uniqueKey != "" {
				enqOpts = append(enqOpts, WithUniqueKey(job.uniqueKey))
			}
			if job.hasPriority {
				enqOpts = append(enqOpts, WithPriority(job.priority))
			}
			if job.hasMaxAtt {
				enqOpts = append(enqOpts, WithMaxAttempts(job.maxAttempts))
			}

			if _, err := q.Enqueue(txCtx, job.kind, job.payload, enqOpts...); err != nil {
				if errors.Is(err, ErrDuplicateJob) {
					return nil
				}
				return err
			}
			enqueued = true
			return nil
		})
	})
	return enqueued, err
}

func (s *Scheduler) txQueue() *Queue {
	if s.queue != nil && s.queue.conn == s.conn {
		return s.queue
	}
	table := DefaultTable
	defaultQueue := DefaultQueue
	defaultMaxAttempts := DefaultMaxAttempts
	if s.queue != nil {
		if s.queue.table != "" {
			table = s.queue.table
		}
		if s.queue.defaultQueue != "" {
			defaultQueue = s.queue.defaultQueue
		}
		if s.queue.defaultMaxAttempts > 0 {
			defaultMaxAttempts = s.queue.defaultMaxAttempts
		}
	}
	return NewQueue(
		s.conn,
		WithTable(table),
		WithDefaultQueue(defaultQueue),
		WithDefaultMaxAttempts(defaultMaxAttempts),
		WithClock(s.now),
	)
}

func readCronLockNextRun(ctx context.Context, conn *database.Connection, query, name string) (time.Time, bool, error) {
	rows, err := conn.Query(ctx, query, name)
	if err != nil {
		return time.Time{}, false, err
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		return time.Time{}, false, rows.Err()
	}
	var raw any
	if err := rows.Scan(&raw); err != nil {
		return time.Time{}, false, err
	}
	if err := rows.Err(); err != nil {
		return time.Time{}, false, err
	}
	tm, ok, err := parseDBTime(raw)
	if err != nil {
		return time.Time{}, false, err
	}
	if !ok {
		return time.Time{}, false, fmt.Errorf("jobs: cron lock %q has null next_run_at", name)
	}
	return tm, true, nil
}

type cronLockRow struct {
	Name        string
	NextRunAt   *time.Time
	LockedUntil *time.Time
	LockedBy    string
	LastRunAt   *time.Time
}

func queryCronLocksMap(ctx context.Context, conn *database.Connection, table string) (map[string]cronLockRow, error) {
	if table == "" {
		table = DefaultCronLocksTable
	}
	qi := conn.QuoteIdentifier
	query := fmt.Sprintf(
		"SELECT %s, %s, %s, %s, %s FROM %s ORDER BY %s ASC",
		qi("name"), qi("next_run_at"), qi("locked_until"), qi("locked_by"), qi("last_run_at"),
		qi(table), qi("name"),
	)
	rows, err := conn.Query(ctx, query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	out := make(map[string]cronLockRow)
	for rows.Next() {
		var (
			name       string
			nextRaw    any
			untilRaw   any
			lockedBy   *string
			lastRunRaw any
		)
		if err := rows.Scan(&name, &nextRaw, &untilRaw, &lockedBy, &lastRunRaw); err != nil {
			return nil, err
		}
		row := cronLockRow{Name: name}
		if lockedBy != nil {
			row.LockedBy = *lockedBy
		}
		if tm, ok, err := parseDBTime(nextRaw); err != nil {
			return nil, err
		} else if ok {
			row.NextRunAt = &tm
		}
		if tm, ok, err := parseDBTime(untilRaw); err != nil {
			return nil, err
		} else if ok {
			row.LockedUntil = &tm
		}
		if tm, ok, err := parseDBTime(lastRunRaw); err != nil {
			return nil, err
		} else if ok {
			row.LastRunAt = &tm
		}
		out[name] = row
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
