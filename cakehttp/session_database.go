package cakehttp

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ErrMissingDatabaseTable is returned when DatabaseSessionHandler is created
// without a database connection or session table backend.
var ErrMissingDatabaseTable = errors.New("database session table or *sql.DB is required")

// ErrInvalidSessionIdentifier is returned when a configured SQL table or column
// name on SQLSessionTable / DatabaseSessionConfig is not a valid SQL identifier
// (^[A-Za-z_][A-Za-z0-9_]*$).
var ErrInvalidSessionIdentifier = errors.New("invalid database session SQL identifier")

// ErrMissingUserIDColumn is returned by SQLSessionTable.DeleteByUserID when
// UserIDColumn is not configured.
var ErrMissingUserIDColumn = errors.New("database session table UserIDColumn is not configured")

// ErrUserSessionInvalidationUnsupported is returned by
// DatabaseSessionHandler.InvalidateByUserID when the underlying
// DatabaseSessionTable does not implement UserSessionDeleter.
var ErrUserSessionInvalidationUnsupported = errors.New("database session table does not support user session invalidation")

// UserSessionDeleter is an optional extension implemented by
// DatabaseSessionTable backends (such as *SQLSessionTable) that index sessions
// by user ID for bulk revocation on password reset or logout.
type UserSessionDeleter interface {
	DeleteByUserID(ctx context.Context, userID string) error
}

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
	// UserIDColumn is an optional column (for example "user_id") populated by
	// SaveSession when ExtractUserID is also configured, enabling DeleteByUserID.
	// The database column MUST allow NULL because anonymous and logged-out
	// sessions store NULL. Must match ^[A-Za-z_][A-Za-z0-9_]*$.
	UserIDColumn string
	// ExtractUserID extracts the authenticated user ID from serialized session
	// bytes when UserIDColumn is non-empty. An empty return value stores NULL.
	ExtractUserID func(data []byte) string
}

func validateSessionSQLIdentifier(kind, ident string) error {
	if !isValidSessionSQLIdentifier(ident) {
		return fmt.Errorf("%w: %s %q", ErrInvalidSessionIdentifier, kind, ident)
	}
	return nil
}

func isValidSessionSQLIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		isAlpha := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c == '_'
		isDigit := c >= '0' && c <= '9'
		if !isAlpha && (i == 0 || !isDigit) {
			return false
		}
	}
	return true
}

func (t *SQLSessionTable) validateIdentifiers(requireUserID bool) error {
	if err := validateSessionSQLIdentifier("table", t.table); err != nil {
		return err
	}
	if err := validateSessionSQLIdentifier("primaryKey", t.primaryKey); err != nil {
		return err
	}
	if requireUserID || t.UserIDColumn != "" {
		if err := validateSessionSQLIdentifier("userIDColumn", t.UserIDColumn); err != nil {
			return err
		}
	}
	return nil
}

// NewSQLSessionTable wraps db for the given table and primary key (defaulting
// to "sessions" and "id"). Panics if table or primaryKey is not a valid SQL
// identifier (^[A-Za-z_][A-Za-z0-9_]*$).
func NewSQLSessionTable(db *sql.DB, table, primaryKey string) *SQLSessionTable {
	if table == "" {
		table = "sessions"
	}
	if primaryKey == "" {
		primaryKey = "id"
	}
	if err := validateSessionSQLIdentifier("table", table); err != nil {
		panic("cakehttp: " + err.Error())
	}
	if err := validateSessionSQLIdentifier("primaryKey", primaryKey); err != nil {
		panic("cakehttp: " + err.Error())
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
	if err := t.validateIdentifiers(false); err != nil {
		return nil, false, err
	}
	q := t.joinSQL("SELECT data FROM ", t.table, " WHERE ", t.primaryKey, " = ", t.ph(1))
	row := t.db.QueryRowContext(ctx, q, id)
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
// existing row is updated (preserving the SessionHandler contract). When both
// UserIDColumn and ExtractUserID are set, the extracted user ID (or NULL when
// empty) is written alongside data and expires.
func (t *SQLSessionTable) SaveSession(ctx context.Context, id string, data []byte, expires int64, loaded bool) error {
	if err := t.validateIdentifiers(false); err != nil {
		return err
	}
	if t.UserIDColumn != "" && t.ExtractUserID != nil {
		var userID any
		if uid := t.ExtractUserID(data); uid != "" {
			userID = uid
		}
		updateSQL := t.joinSQL("UPDATE ", t.table, " SET data = ", t.ph(1), ", expires = ", t.ph(2), ", ", t.UserIDColumn, " = ", t.ph(3), " WHERE ", t.primaryKey, " = ", t.ph(4))
		res, err := t.db.ExecContext(ctx, updateSQL, data, expires, userID, id)
		if err != nil {
			return err
		}
		if loaded {
			return nil
		}
		if n, err := res.RowsAffected(); err == nil && n > 0 {
			return nil
		}
		insertSQL := t.joinSQL("INSERT INTO ", t.table, " (", t.primaryKey, ", data, expires, ", t.UserIDColumn, ") VALUES (", t.ph(1), ", ", t.ph(2), ", ", t.ph(3), ", ", t.ph(4), ")")
		_, err = t.db.ExecContext(ctx, insertSQL, id, data, expires, userID)
		return err
	}
	updateSQL := t.joinSQL("UPDATE ", t.table, " SET data = ", t.ph(1), ", expires = ", t.ph(2), " WHERE ", t.primaryKey, " = ", t.ph(3))
	res, err := t.db.ExecContext(ctx, updateSQL, data, expires, id)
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
	_, err = t.db.ExecContext(ctx, insertSQL, id, data, expires)
	return err
}

// DeleteByUserID deletes all session rows matching userID in UserIDColumn.
// It returns ErrMissingUserIDColumn if UserIDColumn is empty, and is a no-op
// when userID is empty.
func (t *SQLSessionTable) DeleteByUserID(ctx context.Context, userID string) error {
	if t.UserIDColumn == "" {
		return ErrMissingUserIDColumn
	}
	if err := t.validateIdentifiers(true); err != nil {
		return err
	}
	if userID == "" {
		return nil
	}
	q := t.joinSQL("DELETE FROM ", t.table, " WHERE ", t.UserIDColumn, " = ", t.ph(1))
	_, err := t.db.ExecContext(ctx, q, userID)
	return err
}

// DeleteSession deletes the row for id.
func (t *SQLSessionTable) DeleteSession(ctx context.Context, id string) error {
	if err := t.validateIdentifiers(false); err != nil {
		return err
	}
	q := t.joinSQL("DELETE FROM ", t.table, " WHERE ", t.primaryKey, " = ", t.ph(1))
	_, err := t.db.ExecContext(ctx, q, id)
	return err
}

// DeleteExpired deletes all rows with expires < beforeUnix.
func (t *SQLSessionTable) DeleteExpired(ctx context.Context, beforeUnix int64) (int, error) {
	if err := t.validateIdentifiers(false); err != nil {
		return 0, err
	}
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
	// UserIDColumn optionally names a nullable user ID column on the sessions
	// table written by SaveSession (when ExtractUserID is set) and targeted by
	// InvalidateByUserID. The column MUST allow NULL in the database schema so
	// anonymous and logged-out sessions can store NULL.
	UserIDColumn string
	// ExtractUserID extracts the authenticated user ID from serialized session
	// bytes when UserIDColumn is non-empty. An empty string stores NULL.
	ExtractUserID func(data []byte) string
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
	if cfg.Table != "" {
		if err := validateSessionSQLIdentifier("table", cfg.Table); err != nil {
			return nil, err
		}
	}
	if cfg.PrimaryKey != "" {
		if err := validateSessionSQLIdentifier("primaryKey", cfg.PrimaryKey); err != nil {
			return nil, err
		}
	}
	if cfg.UserIDColumn != "" {
		if err := validateSessionSQLIdentifier("userIDColumn", cfg.UserIDColumn); err != nil {
			return nil, err
		}
	}
	backend := cfg.TableBackend
	if backend == nil && cfg.DB != nil {
		backend = NewSQLSessionTable(cfg.DB, cfg.Table, cfg.PrimaryKey)
	}
	if st, ok := backend.(*SQLSessionTable); ok {
		if st.UserIDColumn == "" && cfg.UserIDColumn != "" {
			st.UserIDColumn = cfg.UserIDColumn
		}
		if st.ExtractUserID == nil && cfg.ExtractUserID != nil {
			st.ExtractUserID = cfg.ExtractUserID
		}
		if err := st.validateIdentifiers(false); err != nil {
			return nil, err
		}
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

// InvalidateByUserID deletes all persisted sessions belonging to userID when
// the underlying DatabaseSessionTable implements UserSessionDeleter. Its
// signature matches func(ctx context.Context, userID string) error
// (authentication.SessionInvalidatorFunc).
func (h *DatabaseSessionHandler) InvalidateByUserID(ctx context.Context, userID string) error {
	deleter, ok := h.backend.(UserSessionDeleter)
	if !ok {
		return ErrUserSessionInvalidationUnsupported
	}
	return deleter.DeleteByUserID(ctx, userID)
}
