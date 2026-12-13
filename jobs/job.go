package jobs

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// Job states stored in the gocake_jobs.state column.
const (
	StatePending   = "pending"
	StateRunning   = "running"
	StateCompleted = "completed"
	StateRetryable = "retryable"
	StateDead      = "dead"
)

// Default configuration values for queues, workers, schedulers, and migrations.
const (
	DefaultTable                 = "gocake_jobs"
	DefaultCronLocksTable        = "gocake_cron_locks"
	DefaultQueue                 = "default"
	DefaultMaxAttempts           = 3
	DefaultConcurrency           = 4
	DefaultBatchSize             = 10
	DefaultPollInterval          = 250 * time.Millisecond
	DefaultSchedulerPollInterval = 1 * time.Second
	DefaultCronLeaseDuration     = 30 * time.Second
	DefaultVisibilityTimeout     = 5 * time.Minute
	DefaultReapInterval          = 30 * time.Second
	DefaultShutdownTimeout       = 30 * time.Second
	DefaultBaseBackoff           = 1 * time.Second
	DefaultMaxBackoff            = 1 * time.Hour
	DefaultBackoffJitter         = 0.25
)

const dbTimeLayout = "2006-01-02 15:04:05.000000"

// Job represents a row in the gocake_jobs table.
type Job struct {
	ID          int64
	Queue       string
	Kind        string
	Payload     json.RawMessage
	State       string
	Priority    int
	Attempt     int
	MaxAttempts int
	RunAt       time.Time
	LockedAt    *time.Time
	LockedBy    string
	LastError   string
	UniqueKey   string
	Created     time.Time
	Modified    time.Time
}

func formatDBTime(t time.Time) string {
	return t.UTC().Format(dbTimeLayout)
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
		return time.Time{}, false, fmt.Errorf("jobs: unexpected timestamp type %T", v)
	}
}

var dbTimeLayouts = []string{
	dbTimeLayout,
	"2006-01-02 15:04:05.999999999",
	"2006-01-02 15:04:05",
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05",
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
	return time.Time{}, false, fmt.Errorf("jobs: cannot parse timestamp %q", s)
}

type rowScanner interface {
	Scan(dest ...any) error
}

func jobSelectColumns(conn *database.Connection) string {
	cols := []string{
		"id", "queue", "kind", "payload", "state", "priority",
		"attempt", "max_attempts", "run_at", "locked_at", "locked_by",
		"last_error", "unique_key", "created", "modified",
	}
	quoted := make([]string, len(cols))
	for i, c := range cols {
		quoted[i] = conn.QuoteIdentifier(c)
	}
	return strings.Join(quoted, ", ")
}

func scanJob(s rowScanner) (*Job, error) {
	var (
		j         Job
		payload   sql.NullString
		runAtRaw  any
		lockedRaw any
		lockedBy  sql.NullString
		lastError sql.NullString
		uniqueKey sql.NullString
		created   any
		modified  any
	)
	if err := s.Scan(
		&j.ID, &j.Queue, &j.Kind, &payload, &j.State, &j.Priority,
		&j.Attempt, &j.MaxAttempts, &runAtRaw, &lockedRaw, &lockedBy,
		&lastError, &uniqueKey, &created, &modified,
	); err != nil {
		return nil, err
	}
	if payload.Valid {
		j.Payload = json.RawMessage(payload.String)
	}
	if tm, ok, err := parseDBTime(runAtRaw); err != nil {
		return nil, err
	} else if ok {
		j.RunAt = tm
	}
	if tm, ok, err := parseDBTime(lockedRaw); err != nil {
		return nil, err
	} else if ok {
		j.LockedAt = &tm
	}
	if lockedBy.Valid {
		j.LockedBy = lockedBy.String
	}
	if lastError.Valid {
		j.LastError = lastError.String
	}
	if uniqueKey.Valid {
		j.UniqueKey = uniqueKey.String
	}
	if tm, ok, err := parseDBTime(created); err != nil {
		return nil, err
	} else if ok {
		j.Created = tm
	}
	if tm, ok, err := parseDBTime(modified); err != nil {
		return nil, err
	} else if ok {
		j.Modified = tm
	}
	return &j, nil
}

func sanitizeDBText(s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	return strings.ToValidUTF8(s, "\ufffd")
}

func isSQLite(conn *database.Connection) bool {
	return conn != nil && conn.Driver().Name() == "Sqlite"
}

func isPostgres(conn *database.Connection) bool {
	return conn != nil && conn.Driver().Name() == "Postgres"
}

func isMysql(conn *database.Connection) bool {
	return conn != nil && conn.Driver().Name() == "Mysql"
}

func isSQLiteBusy(err error) bool {
	codeStr, ok := database.DriverErrorCode(err)
	if !ok {
		return false
	}
	code, convErr := strconv.Atoi(codeStr)
	if convErr != nil {
		return false
	}
	base := code & 0xff
	return base == 5 || base == 6 // SQLITE_BUSY or SQLITE_LOCKED
}

func retrySQLiteBusy(ctx context.Context, conn *database.Connection, fn func() error) error {
	if !isSQLite(conn) {
		return fn()
	}
	const maxTries = 25
	wait := 5 * time.Millisecond
	for attempt := 0; ; attempt++ {
		err := fn()
		if err == nil || attempt >= maxTries || !isSQLiteBusy(err) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return err
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		wait = min(wait*2, 50*time.Millisecond)
	}
}
