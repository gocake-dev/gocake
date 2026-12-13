package cakehttp

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
)

// ErrMissingDatabaseTable is returned when DatabaseSessionHandler is created
// without a database connection or session table backend.
var ErrMissingDatabaseTable = errors.New("database session table or *sql.DB is required")

// DatabaseSessionTable is the persistence contract used by
// DatabaseSessionHandler (mirroring CakePHP's Sessions Table).
// Implementations are provided for *sql.DB (NewSQLSessionTable) and
// applications may supply an ORM-backed adapter.
type DatabaseSessionTable interface {
	Alias() string
	Table() string
	PrimaryKey() string
	FindSession(ctx context.Context, id string) (data []byte, found bool, err error)
	SaveSession(ctx context.Context, id string, data []byte, expires int64, loaded bool) error
	DeleteSession(ctx context.Context, id string) error
	DeleteExpired(ctx context.Context, beforeUnix int64) (int, error)
}

// SQLSessionTable implements DatabaseSessionTable over a standard *sql.DB.
type SQLSessionTable struct {
	db         *sql.DB
	alias      string
	table      string
	primaryKey string
	// Placeholder formats the n-th (1-based) query parameter ("?" by default,
	// or "$1", "$2" for PostgreSQL).
	Placeholder func(index int) string
}

// NewSQLSessionTable wraps db for the given table and primary key (defaulting
// to "sessions" and "id").
func NewSQLSessionTable(db *sql.DB, table, primaryKey string) *SQLSessionTable {
	if table == "" {
		table = "sessions"
	}
	if primaryKey == "" {
		primaryKey = "id"
	}
	return &SQLSessionTable{
		db:         db,
		alias:      "Sessions",
		table:      table,
		primaryKey: primaryKey,
		Placeholder: func(int) string {
			return "?"
		},
	}
}

// Alias returns the table alias ("Sessions" by default).
func (t *SQLSessionTable) Alias() string { return t.alias }

// Table returns the SQL table name.
func (t *SQLSessionTable) Table() string { return t.table }

// PrimaryKey returns the primary key column name.
func (t *SQLSessionTable) PrimaryKey() string { return t.primaryKey }

func (t *SQLSessionTable) ph(i int) string {
	if t.Placeholder != nil {
		return t.Placeholder(i)
	}
	return "?"
}

func (t *SQLSessionTable) joinSQL(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p)
	}
	return b.String()
}

// FindSession reads the data column for id.
func (t *SQLSessionTable) FindSession(ctx context.Context, id string) ([]byte, bool, error) {
	q := t.joinSQL("SELECT data FROM ", t.table, " WHERE ", t.primaryKey, " = ", t.ph(1))
	row := t.db.QueryRowContext(ctx, q, id) //nolint:gosec // table and primaryKey are caller-configured identifiers; id is parameterized
	var raw any
	if err := row.Scan(&raw); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, false, nil
		}
		return nil, false, err
	}
	switch v := raw.(type) {
	case nil:
		return nil, true, nil
	case []byte:
		return append([]byte(nil), v...), true, nil
	case string:
		return []byte(v), true, nil
	default:
		return nil, false, nil
	}
}

// SaveSession upserts the session row for id. When loaded is true, only an
// existing row is updated (preserving the SessionHandler contract).
func (t *SQLSessionTable) SaveSession(ctx context.Context, id string, data []byte, expires int64, loaded bool) error {
	updateSQL := t.joinSQL("UPDATE ", t.table, " SET data = ", t.ph(1), ", expires = ", t.ph(2), " WHERE ", t.primaryKey, " = ", t.ph(3))
	res, err := t.db.ExecContext(ctx, updateSQL, data, expires, id) //nolint:gosec // table and primaryKey are caller-configured identifiers; values are parameterized
	if err != nil {
		return err
	}
	if loaded {
		return nil
	}
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		return nil
	}
	insertSQL := t.joinSQL("INSERT INTO ", t.table, " (", t.primaryKey, ", data, expires) VALUES (", t.ph(1), ", ", t.ph(2), ", ", t.ph(3), ")")
	_, err = t.db.ExecContext(ctx, insertSQL, id, data, expires) //nolint:gosec // table and primaryKey are caller-configured identifiers; values are parameterized
	return err
}

// DeleteSession deletes the row for id.
func (t *SQLSessionTable) DeleteSession(ctx context.Context, id string) error {
	q := t.joinSQL("DELETE FROM ", t.table, " WHERE ", t.primaryKey, " = ", t.ph(1))
	_, err := t.db.ExecContext(ctx, q, id) //nolint:gosec // table and primaryKey are caller-configured identifiers; id is parameterized
	return err
}

// DeleteExpired deletes all rows with expires < beforeUnix.
func (t *SQLSessionTable) DeleteExpired(ctx context.Context, beforeUnix int64) (int, error) {
	q := t.joinSQL("DELETE FROM ", t.table, " WHERE expires < ", t.ph(1))
	res, err := t.db.ExecContext(ctx, q, beforeUnix)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return int(n), nil
}

// DatabaseSessionConfig configures DatabaseSessionHandler.
type DatabaseSessionConfig struct {
	// TableBackend is the persistence backend. If nil and DB is non-nil, a
	// SQLSessionTable is created automatically.
	TableBackend DatabaseSessionTable
	// DB is an optional *sql.DB used when TableBackend is nil.
	DB *sql.DB
	// Table is the database table name when using DB (default "sessions").
	Table string
	// PrimaryKey is the primary key column when using DB (default "id").
	PrimaryKey string
	// Timeout is the default session lifetime (default DefaultSessionTimeout).
	Timeout time.Duration
	// Now overrides time.Now for deterministic expiry and GC testing.
	Now func() time.Time
}

// DatabaseSessionHandler persists session data in a database table, porting
// CakePHP's Http\Session\DatabaseSession.
type DatabaseSessionHandler struct {
	backend DatabaseSessionTable
	mu      sync.RWMutex
	timeout time.Duration
	now     func() time.Time
}

var _ SessionHandler = (*DatabaseSessionHandler)(nil)

// NewDatabaseSessionHandler constructs a DatabaseSessionHandler from cfg.
func NewDatabaseSessionHandler(cfg DatabaseSessionConfig) (*DatabaseSessionHandler, error) {
	backend := cfg.TableBackend
	if backend == nil && cfg.DB != nil {
		backend = NewSQLSessionTable(cfg.DB, cfg.Table, cfg.PrimaryKey)
	}
	if backend == nil {
		return nil, ErrMissingDatabaseTable
	}
	timeout := cfg.Timeout
	if timeout == 0 {
		timeout = DefaultSessionTimeout
	}
	nowFn := cfg.Now
	if nowFn == nil {
		nowFn = time.Now
	}
	return &DatabaseSessionHandler{
		backend: backend,
		timeout: timeout,
		now:     nowFn,
	}, nil
}

// TableBackend returns the configured session table backend.
func (h *DatabaseSessionHandler) TableBackend() DatabaseSessionTable { return h.backend }

// Table returns the configured table name.
func (h *DatabaseSessionHandler) Table() string { return h.backend.Table() }

// SetTimeout updates the session lifetime used for expires calculations.
func (h *DatabaseSessionHandler) SetTimeout(d time.Duration) *DatabaseSessionHandler {
	h.mu.Lock()
	h.timeout = d
	h.mu.Unlock()
	return h
}

func (h *DatabaseSessionHandler) getTimeout() time.Duration {
	h.mu.RLock()
	d := h.timeout
	h.mu.RUnlock()
	return d
}

// Open implements AbstractSession::open and always returns true.
func (h *DatabaseSessionHandler) Open(_, _ string) bool { return true }

// Read fetches session bytes for id from the sessions table.
func (h *DatabaseSessionHandler) Read(ctx context.Context, id string) ([]byte, bool, error) {
	return h.backend.FindSession(ctx, id)
}

// Write inserts or updates session data and expires timestamp for id.
// Returns ErrEmptySessionID if id is empty. Respects SessionWrite.Loaded.
func (h *DatabaseSessionHandler) Write(ctx context.Context, id string, data []byte, w SessionWrite) error {
	if id == "" {
		return ErrEmptySessionID
	}
	lifetime := w.Lifetime
	if lifetime <= 0 {
		lifetime = h.getTimeout()
	}
	expires := h.now().UTC().Unix() + int64(lifetime/time.Second)
	return h.backend.SaveSession(ctx, id, data, expires, w.Loaded)
}

// Destroy deletes the session row for id.
func (h *DatabaseSessionHandler) Destroy(ctx context.Context, id string) error {
	return h.backend.DeleteSession(ctx, id)
}

// GC deletes all session rows whose expires timestamp is strictly before now.
func (h *DatabaseSessionHandler) GC(ctx context.Context, _ time.Duration) (int, error) {
	return h.backend.DeleteExpired(ctx, h.now().UTC().Unix())
}
