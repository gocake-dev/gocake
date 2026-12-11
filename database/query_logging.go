package database

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
)

// queryLogScopes are the log scopes a logged query is written with
// (QueryLogger's default scopes), as the "scope" attribute.
var queryLogScopes = []string{"queriesLog", "cake.database.queries"}

// NewQueryLogger returns a *slog.Logger that forwards query records to h
// (defaulting to slog.Default().Handler()) with CakePHP's QueryLogger
// scopes ("queriesLog", "cake.database.queries") and connection prefix.
// Pass cakelog.SlogHandler() as h to route logged queries through cakelog's
// scoped engines.
func NewQueryLogger(h slog.Handler, connection string) *slog.Logger {
	if h == nil {
		h = slog.Default().Handler()
	}
	return slog.New(&queryLogHandler{next: h, connection: connection})
}

type queryLogHandler struct {
	next       slog.Handler
	connection string
	attrs      []slog.Attr
}

func (h *queryLogHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *queryLogHandler) Handle(ctx context.Context, r slog.Record) error {
	hasScope := false
	var lq *LoggedQuery
	for _, a := range h.attrs {
		if a.Key == "scope" {
			hasScope = true
		}
		if a.Key == "query" {
			if q, ok := a.Value.Any().(*LoggedQuery); ok {
				lq = q
			}
		}
	}
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "scope" {
			hasScope = true
		}
		if a.Key == "query" {
			if q, ok := a.Value.Any().(*LoggedQuery); ok {
				lq = q
			}
		}
		return true
	})

	msg := r.Message
	if lq != nil && !strings.HasPrefix(msg, "connection=") {
		connName := lq.ConnectionName()
		if connName == "" {
			connName = h.connection
		}
		role := ""
		if lq.Driver != nil {
			role = string(lq.Driver.Config().Role)
		}
		msg = fmt.Sprintf("connection=%s role=%s duration=%s rows=%d %s",
			connName, role, logDuration(lq.Took), lq.NumRows, lq.String())
	} else if msg != "" && h.connection != "" && strings.HasPrefix(msg, "connection= ") {
		msg = "connection=" + h.connection + " " + strings.TrimPrefix(msg, "connection= ")
	}

	out := slog.NewRecord(r.Time, r.Level, msg, r.PC)
	out.AddAttrs(h.attrs...)
	r.Attrs(func(a slog.Attr) bool {
		out.AddAttrs(a)
		return true
	})
	if !hasScope {
		out.AddAttrs(slog.Any("scope", slices.Clone(queryLogScopes)))
	}
	return h.next.Handle(ctx, out)
}

func (h *queryLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	return &queryLogHandler{
		next:       h.next,
		connection: h.connection,
		attrs:      append(slices.Clone(h.attrs), attrs...),
	}
}

func (h *queryLogHandler) WithGroup(name string) slog.Handler {
	return &queryLogHandler{
		next:       h.next.WithGroup(name),
		connection: h.connection,
		attrs:      slices.Clone(h.attrs),
	}
}

// SetLogger makes logger receive every statement the connection runs and
// turns query logging on (Driver::setLogger); nil removes the logger.
// Each statement is one debug record whose message is
// "connection=<name> role=<role> duration=<ms> rows=<n> <SQL with its
// values interpolated>", with the attributes "scope" (queriesLog and
// cake.database.queries) and "query" (the *LoggedQuery). The configuration
// key "log" does the same when the connection is created: true for
// slog.Default(), or a *slog.Logger.
//
// Values pass through the LoggedQuery redactor; still, query logging
// writes bound values, so leave it off in production unless the redactor
// removes secrets.
func (c *Connection) SetLogger(logger *slog.Logger) {
	c.logger.Store(logger)
	c.logQueries.Store(logger != nil)
}

// Logger returns the query logger, nil when there is none
// (Driver::getLogger).
func (c *Connection) Logger() *slog.Logger { return c.logger.Load() }

// EnableQueryLogging turns query logging back on after
// DisableQueryLogging; it has no effect without a logger.
func (c *Connection) EnableQueryLogging() { c.logQueries.Store(true) }

// DisableQueryLogging stops writing statements to the logger, which is
// kept (Driver::disableQueryLogging).
func (c *Connection) DisableQueryLogging() { c.logQueries.Store(false) }

// QueryLoggingEnabled reports whether statements are written to a logger
// now: a logger is set and logging is not disabled.
func (c *Connection) QueryLoggingEnabled() bool {
	return c.logQueries.Load() && c.logger.Load() != nil
}

// configLogger reads the "log" configuration key: false or absent for no
// logger, true for slog.Default(), or a *slog.Logger.
func configLogger(connection string, value any) (*slog.Logger, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case bool:
		if v {
			return slog.Default(), nil
		}
		return nil, nil
	case *slog.Logger:
		return v, nil
	default:
		return nil, fmt.Errorf("%w: connection `%s`: \"log\" must be true, false or a *slog.Logger, not %T", ErrInvalidConfig, connection, value)
	}
}

// logQuery writes q to the query logger, if logging is on
// (Driver::log and QueryLogger::log).
func (c *Connection) logQuery(ctx context.Context, q *LoggedQuery) {
	logger := c.logger.Load()
	if logger == nil || !c.logQueries.Load() {
		return
	}
	role := ""
	if q.Driver != nil {
		role = string(q.Driver.Config().Role)
	}
	message := fmt.Sprintf("connection=%s role=%s duration=%s rows=%d %s",
		q.ConnectionName(), role, logDuration(q.Took), q.NumRows, q.String())
	logger.LogAttrs(ctx, slog.LevelDebug, message,
		slog.Any("scope", queryLogScopes), slog.Any("query", q))
}

// logStatement writes a statement without values or timing, such as
// BEGIN, COMMIT and ROLLBACK (Driver::log with a string).
func (c *Connection) logStatement(ctx context.Context, sql string) {
	c.logQuery(ctx, &LoggedQuery{Driver: c.driver, Query: sql})
}

// logMessage writes a message that is not a statement, such as a
// reconnection, with the query log scopes (Driver::log with a message).
func (c *Connection) logMessage(ctx context.Context, message string) {
	logger := c.logger.Load()
	if logger == nil || !c.logQueries.Load() {
		return
	}
	logger.LogAttrs(ctx, slog.LevelDebug, message, slog.Any("scope", queryLogScopes))
}

// logDuration writes d in milliseconds rounded to one decimal, without a
// trailing ".0", as CakePHP formats "took".
func logDuration(d time.Duration) string {
	ms := math.Round(float64(d)/float64(time.Millisecond)*10) / 10
	return strconv.FormatFloat(ms, 'f', -1, 64)
}

// loggedArgs turns positional arguments into a logged query's params.
func loggedArgs(args []any) []LoggedParam {
	params := make([]LoggedParam, len(args))
	for i, a := range args {
		params[i] = LoggedParam{Value: a}
	}
	return params
}

// exec runs a statement that returns no rows on db with driver d's
// placeholders, logging it with its duration, the rows it changed and its
// error. query is written with "?" placeholders.
func (c *Connection) exec(ctx context.Context, db querier, d Driver, query string, args []any) (sql.Result, error) {
	start := time.Now()
	res, err := db.ExecContext(ctx, d.Rebind(query), args...)
	if c.QueryLoggingEnabled() {
		q := &LoggedQuery{Driver: d, Query: query, Params: loggedArgs(args), Error: err}
		if err == nil {
			q.Took = time.Since(start)
			if n, nerr := res.RowsAffected(); nerr == nil {
				q.NumRows = int(n)
			}
		}
		c.logQuery(ctx, q)
	}
	return res, err
}

// query runs a statement that returns rows, logging it as exec does. The
// rows are not read yet, so NumRows is 0.
func (c *Connection) query(ctx context.Context, db querier, d Driver, query string, args []any) (*sql.Rows, error) {
	start := time.Now()
	rows, err := db.QueryContext(ctx, d.Rebind(query), args...)
	if c.QueryLoggingEnabled() {
		q := &LoggedQuery{Driver: d, Query: query, Params: loggedArgs(args), Error: err}
		if err == nil {
			q.Took = time.Since(start)
		}
		c.logQuery(ctx, q)
	}
	return rows, err
}
