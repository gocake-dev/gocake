package jobs

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
)

// AddCommands registers `jobs work`, `jobs status`, and `jobs retry-dead`
// commands on c and returns c for fluent chaining. sched is optional.
func AddCommands(c *console.CommandCollection, conn *database.Connection, reg *Registry, sched ...*Scheduler) *console.CommandCollection {
	if c == nil {
		return nil
	}
	var scheduler *Scheduler
	for _, s := range sched {
		if s != nil {
			scheduler = s
			break
		}
	}
	return c.
		Add("jobs work", NewWorkCommand(conn, reg, scheduler)).
		Add("jobs status", NewStatusCommand(conn, scheduler)).
		Add("jobs retry-dead", NewRetryDeadCommand(conn))
}

func resolveCommandConn(conn *database.Connection) (*database.Connection, error) {
	if conn != nil {
		return conn, nil
	}
	raw, err := datasource.Get("default")
	if err != nil {
		return nil, ErrNilConnection
	}
	resolved, ok := raw.(*database.Connection)
	if !ok || resolved == nil {
		return nil, ErrNilConnection
	}
	return resolved, nil
}

// WorkCommand runs the background job worker (and optional cron scheduler)
// via `cake jobs work`.
type WorkCommand struct {
	console.BaseCommand
	conn      *database.Connection
	registry  *Registry
	scheduler *Scheduler
	table     string
}

// NewWorkCommand creates a WorkCommand using conn, reg, and optional sched.
func NewWorkCommand(conn *database.Connection, reg *Registry, sched *Scheduler) *WorkCommand {
	return &WorkCommand{
		conn:      conn,
		registry:  reg,
		scheduler: sched,
		table:     DefaultTable,
	}
}

// Description describes the command in the help listing.
func (c *WorkCommand) Description() string {
	return "Run background job worker and optional cron scheduler."
}

// BuildOptionParser defines --queues, --concurrency, --poll, and --once.
func (c *WorkCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name:    "queues",
			Default: DefaultQueue,
			Help:    "Comma-separated queue names to poll.",
		},
		console.OptionConfig{
			Name:    "concurrency",
			Short:   "c",
			Default: strconv.Itoa(DefaultConcurrency),
			Help:    "Maximum number of concurrent jobs.",
		},
		console.OptionConfig{
			Name:    "poll",
			Short:   "p",
			Default: "1s",
			Help:    "Poll interval when queues are empty.",
		},
		console.OptionConfig{
			Name:    "once",
			Boolean: true,
			Help:    "Evaluate due cron ticks once (if configured), process all ready jobs once, and exit.",
		},
	)
}

// Execute runs the worker once (--once) or continuously until ctx is cancelled.
func (c *WorkCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	queuesRaw, err := args.Option("queues")
	if err != nil {
		return console.CodeError, err
	}
	queues := parseCommaList(queuesRaw)
	if len(queues) == 0 {
		io.Error("Option `--queues` must specify at least one queue.")
		return console.CodeError, nil
	}

	concRaw, err := args.Option("concurrency")
	if err != nil {
		return console.CodeError, err
	}
	concurrency, err := strconv.Atoi(concRaw)
	if err != nil || concurrency < 1 {
		io.Error(fmt.Sprintf("Invalid `--concurrency` value %q: must be a positive integer.", concRaw))
		return console.CodeError, nil
	}

	pollRaw, err := args.Option("poll")
	if err != nil {
		return console.CodeError, err
	}
	pollInterval, err := time.ParseDuration(pollRaw)
	if err != nil || pollInterval <= 0 {
		io.Error(fmt.Sprintf("Invalid `--poll` duration %q: must be a positive duration.", pollRaw))
		return console.CodeError, nil
	}

	once, err := args.BooleanOption("once")
	if err != nil {
		return console.CodeError, err
	}

	conn, err := resolveCommandConn(c.conn)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}

	table := c.table
	if table == "" {
		table = DefaultTable
	}
	workerOpts := []WorkerOption{
		WithWorkerTable(table),
		WithWorkerQueues(queues...),
		WithConcurrency(concurrency),
		WithPollInterval(pollInterval),
	}

	if once {
		if c.scheduler != nil {
			if _, err := c.scheduler.Tick(ctx); err != nil {
				io.Error(err.Error())
				return console.CodeError, nil
			}
		}
		processed, err := NewWorker(conn, c.registry, workerOpts...).ProcessAll(ctx)
		if err != nil {
			io.Error(err.Error())
			return console.CodeError, nil
		}
		io.Out(fmt.Sprintf("Processed %d job(s).", processed))
		return console.CodeSuccess, nil
	}

	io.Info(fmt.Sprintf("Starting jobs worker (queues=%s, concurrency=%d, poll=%s)...",
		strings.Join(queues, ","), concurrency, pollInterval))
	if err := RunEmbedded(ctx, conn, c.registry, c.scheduler, workerOpts...); err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}
	return console.CodeSuccess, nil
}

// QueueStatus summarizes job counts per state for a single queue.
type QueueStatus struct {
	Queue     string `json:"queue"`
	Pending   int64  `json:"pending"`
	Running   int64  `json:"running"`
	Retryable int64  `json:"retryable"`
	Completed int64  `json:"completed"`
	Dead      int64  `json:"dead"`
	Total     int64  `json:"total"`
}

// StatusReport represents the structured output of `jobs status`.
type StatusReport struct {
	Queues []QueueStatus `json:"queues"`
	Cron   []CronJobInfo `json:"cron"`
}

// StatusCommand displays job queue counts by state and scheduled cron jobs
// via `cake jobs status`.
type StatusCommand struct {
	console.BaseCommand
	conn      *database.Connection
	scheduler *Scheduler
	table     string
	cronTable string
}

// NewStatusCommand creates a StatusCommand inspecting conn and optional sched.
func NewStatusCommand(conn *database.Connection, sched *Scheduler) *StatusCommand {
	cronTable := DefaultCronLocksTable
	if sched != nil && sched.table != "" {
		cronTable = sched.table
	}
	return &StatusCommand{
		conn:      conn,
		scheduler: sched,
		table:     DefaultTable,
		cronTable: cronTable,
	}
}

// Description describes the command in the help listing.
func (c *StatusCommand) Description() string {
	return "Show job queue counts by state and scheduled cron jobs."
}

// BuildOptionParser defines --queue and --json.
func (c *StatusCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name: "queue",
			Help: "Filter job counts to a single queue.",
		},
		console.OptionConfig{
			Name:    "json",
			Boolean: true,
			Help:    "Output status report as JSON.",
		},
	)
}

// Execute collects queue/cron status and prints a table or JSON report.
func (c *StatusCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	queueFilter, err := args.Option("queue")
	if err != nil {
		return console.CodeError, err
	}
	asJSON, err := args.BooleanOption("json")
	if err != nil {
		return console.CodeError, err
	}

	conn, err := resolveCommandConn(c.conn)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}

	report, err := c.collectStatus(ctx, conn, queueFilter)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}

	if asJSON {
		verbose, _ := args.BooleanOption("verbose")
		if err := writeJSONReport(io, report, verbose); err != nil {
			io.Error(err.Error())
			return console.CodeError, nil
		}
		return console.CodeSuccess, nil
	}

	if err := renderStatusTables(io, report); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}

func (c *StatusCommand) collectStatus(ctx context.Context, conn *database.Connection, queueFilter string) (StatusReport, error) {
	table := c.table
	if table == "" {
		table = DefaultTable
	}
	cronTable := c.cronTable
	if cronTable == "" {
		cronTable = DefaultCronLocksTable
	}

	queues, err := queryQueueStatuses(ctx, conn, table, queueFilter)
	if err != nil {
		return StatusReport{}, err
	}

	cronJobs, err := c.collectCronStatus(ctx, conn, cronTable)
	if err != nil {
		return StatusReport{}, err
	}

	return StatusReport{
		Queues: queues,
		Cron:   cronJobs,
	}, nil
}

func (c *StatusCommand) collectCronStatus(ctx context.Context, conn *database.Connection, cronTable string) ([]CronJobInfo, error) {
	hasCronTable := false
	if adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable); err == nil {
		if exists, hErr := adapter.HasTable(ctx, cronTable); hErr == nil {
			hasCronTable = exists
		}
	}

	if c.scheduler != nil {
		if hasCronTable {
			list, err := c.scheduler.Status(ctx)
			if err != nil {
				return nil, err
			}
			if list == nil {
				return []CronJobInfo{}, nil
			}
			return list, nil
		}
		list := c.scheduler.Jobs()
		if list == nil {
			return []CronJobInfo{}, nil
		}
		return list, nil
	}

	if !hasCronTable {
		return []CronJobInfo{}, nil
	}

	locks, err := queryCronLocksMap(ctx, conn, cronTable)
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(locks))
	for name := range locks {
		names = append(names, name)
	}
	slices.Sort(names)

	out := make([]CronJobInfo, 0, len(names))
	for _, name := range names {
		row := locks[name]
		out = append(out, CronJobInfo{
			Name:        row.Name,
			NextRunAt:   row.NextRunAt,
			LockedUntil: row.LockedUntil,
			LockedBy:    row.LockedBy,
			LastRunAt:   row.LastRunAt,
		})
	}
	return out, nil
}

func queryQueueStatuses(ctx context.Context, conn *database.Connection, table, queueFilter string) ([]QueueStatus, error) {
	qi := conn.QuoteIdentifier
	var (
		query string
		args  []any
	)
	if queueFilter != "" {
		query = fmt.Sprintf(
			"SELECT %s, %s, COUNT(*) FROM %s WHERE %s = ? GROUP BY %s, %s ORDER BY %s ASC",
			qi("queue"), qi("state"), qi(table), qi("queue"), qi("queue"), qi("state"), qi("queue"),
		)
		args = []any{queueFilter}
	} else {
		query = fmt.Sprintf(
			"SELECT %s, %s, COUNT(*) FROM %s GROUP BY %s, %s ORDER BY %s ASC",
			qi("queue"), qi("state"), qi(table), qi("queue"), qi("state"), qi("queue"),
		)
	}

	rows, err := conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	byQueue := make(map[string]*QueueStatus)
	for rows.Next() {
		var (
			qName string
			state string
			count int64
		)
		if err := rows.Scan(&qName, &state, &count); err != nil {
			return nil, err
		}
		entry, ok := byQueue[qName]
		if !ok {
			entry = &QueueStatus{Queue: qName}
			byQueue[qName] = entry
		}
		switch state {
		case StatePending:
			entry.Pending += count
		case StateRunning:
			entry.Running += count
		case StateRetryable:
			entry.Retryable += count
		case StateCompleted:
			entry.Completed += count
		case StateDead:
			entry.Dead += count
		}
		entry.Total += count
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	if queueFilter != "" && len(byQueue) == 0 {
		return []QueueStatus{{Queue: queueFilter}}, nil
	}

	names := make([]string, 0, len(byQueue))
	for name := range byQueue {
		names = append(names, name)
	}
	slices.Sort(names)

	out := make([]QueueStatus, len(names))
	for i, name := range names {
		out[i] = *byQueue[name]
	}
	return out, nil
}

func writeJSONReport(io *console.ConsoleIo, report StatusReport, indent bool) error {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if indent {
		enc.SetIndent("", "  ")
	}
	if err := enc.Encode(report); err != nil {
		return err
	}
	io.SetOutputAs(console.Raw)
	io.Out(strings.TrimSuffix(buf.String(), "\n"))
	return nil
}

func renderStatusTables(io *console.ConsoleIo, report StatusReport) error {
	if len(report.Queues) == 0 {
		io.Out("No jobs found.")
	} else {
		rows := make([][]string, 0, len(report.Queues)+1)
		rows = append(rows, []string{"Queue", "Pending", "Running", "Retryable", "Completed", "Dead", "Total"})
		for _, q := range report.Queues {
			rows = append(rows, []string{
				q.Queue,
				strconv.FormatInt(q.Pending, 10),
				strconv.FormatInt(q.Running, 10),
				strconv.FormatInt(q.Retryable, 10),
				strconv.FormatInt(q.Completed, 10),
				strconv.FormatInt(q.Dead, 10),
				strconv.FormatInt(q.Total, 10),
			})
		}
		if err := console.NewTableHelper(io).Output(rows); err != nil {
			return err
		}
	}

	io.Out("")
	if len(report.Cron) == 0 {
		io.Out("No scheduled cron jobs.")
		return nil
	}

	cronRows := make([][]string, 0, len(report.Cron)+1)
	cronRows = append(cronRows, []string{"Name", "Schedule", "Kind", "Queue", "Timezone", "Next Run", "Last Run", "Locked By"})
	for _, cj := range report.Cron {
		cronRows = append(cronRows, []string{
			cj.Name,
			nonEmptyOrDash(cj.Expr),
			nonEmptyOrDash(cj.Kind),
			nonEmptyOrDash(cj.Queue),
			nonEmptyOrDash(cj.Timezone),
			formatOptTime(cj.NextRunAt),
			formatOptTime(cj.LastRunAt),
			nonEmptyOrDash(cj.LockedBy),
		})
	}
	return console.NewTableHelper(io).Output(cronRows)
}

func nonEmptyOrDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func formatOptTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return "-"
	}
	return t.UTC().Format(time.RFC3339)
}

// RetryDeadCommand resets dead jobs back to state 'pending' (attempt = 0,
// run_at = now) via `cake jobs retry-dead`.
type RetryDeadCommand struct {
	console.BaseCommand
	conn  *database.Connection
	table string
	now   func() time.Time
}

// NewRetryDeadCommand creates a RetryDeadCommand operating on conn.
func NewRetryDeadCommand(conn *database.Connection) *RetryDeadCommand {
	return &RetryDeadCommand{
		conn:  conn,
		table: DefaultTable,
		now:   time.Now,
	}
}

// Description describes the command in the help listing.
func (c *RetryDeadCommand) Description() string {
	return "Reset dead jobs back to pending for retry."
}

// BuildOptionParser defines --queue, --id, and --all.
func (c *RetryDeadCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).AddOptions(
		console.OptionConfig{
			Name: "queue",
			Help: "Retry dead jobs only in the specified queue.",
		},
		console.OptionConfig{
			Name: "id",
			Help: "Retry a specific dead job by ID.",
		},
		console.OptionConfig{
			Name:    "all",
			Boolean: true,
			Help:    "Retry all dead jobs.",
		},
	)
}

// Execute resets matching dead jobs back to pending.
func (c *RetryDeadCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	queue, err := args.Option("queue")
	if err != nil {
		return console.CodeError, err
	}
	idStr, err := args.Option("id")
	if err != nil {
		return console.CodeError, err
	}
	all, err := args.BooleanOption("all")
	if err != nil {
		return console.CodeError, err
	}

	if idStr != "" && all {
		io.Error("Cannot combine `--id` and `--all`.")
		return console.CodeError, nil
	}
	if idStr == "" && !all && queue == "" {
		io.Error("Specify `--id=<id>`, `--queue=<queue>`, or `--all` to retry dead jobs.")
		return console.CodeError, nil
	}

	var id int64
	if idStr != "" {
		id, err = strconv.ParseInt(idStr, 10, 64)
		if err != nil || id <= 0 {
			io.Error(fmt.Sprintf("Invalid `--id` value %q: must be a positive integer.", idStr))
			return console.CodeError, nil
		}
	}

	conn, err := resolveCommandConn(c.conn)
	if err != nil {
		io.Error(err.Error())
		return console.CodeError, nil
	}

	affected, err := c.requeueDead(ctx, conn, queue, id)
	if err != nil {
		if database.IsUniqueViolation(err) {
			io.Error("Cannot retry dead job(s): an active job with the same unique_key already exists.")
			return console.CodeError, nil
		}
		io.Error(err.Error())
		return console.CodeError, nil
	}
	io.Success(fmt.Sprintf("Requeued %d dead job(s).", affected))
	return console.CodeSuccess, nil
}

func (c *RetryDeadCommand) requeueDead(ctx context.Context, conn *database.Connection, queue string, id int64) (int64, error) {
	table := c.table
	if table == "" {
		table = DefaultTable
	}
	clock := c.now
	if clock == nil {
		clock = time.Now
	}
	nowText := formatDBTime(clock().UTC())

	qi := conn.QuoteIdentifier
	var where []string
	args := []any{StatePending, 0, nowText, nowText, StateDead}
	where = append(where, qi("state")+" = ?")
	if id > 0 {
		where = append(where, qi("id")+" = ?")
		args = append(args, id)
	}
	if queue != "" {
		where = append(where, qi("queue")+" = ?")
		args = append(args, queue)
	}

	query := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = ?, %s = ?, %s = NULL, %s = NULL, %s = NULL, %s = ? WHERE %s",
		qi(table),
		qi("state"), qi("attempt"), qi("run_at"),
		qi("locked_at"), qi("locked_by"), qi("last_error"), qi("modified"),
		strings.Join(where, " AND "),
	)

	var res sql.Result
	err := retrySQLiteBusy(ctx, conn, func() error {
		var execErr error
		res, execErr = conn.Execute(ctx, query, args...)
		return execErr
	})
	if err != nil {
		return 0, err
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return 0, nil
	}
	return affected, nil
}

func parseCommaList(raw string) []string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}
