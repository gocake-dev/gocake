package database

import (
	"context"
	"database/sql/driver"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/jackc/pgx/v5/pgconn"
	"modernc.org/sqlite"

	"github.com/gocake-dev/gocake/core"
)

// disconnectCauses are the parts of an error message that say the server
// connection was lost (ReconnectStrategy::$causes): CakePHP's list, for
// the messages PDO passes on from the servers, followed by what the Go
// drivers and database/sql say when a connection breaks.
var disconnectCauses = []string{
	"gone away",
	"Lost connection",
	"Transaction() on null",
	"closed the connection unexpectedly",
	"closed unexpectedly",
	"deadlock avoided",
	"decryption failed or bad record mac",
	"is dead or not enabled",
	"no connection to the server",
	"query_wait_timeout",
	"reset by peer",
	"terminate due to client_idle_limit",
	"while sending",
	"writing data to the connection",

	"invalid connection",     // go-sql-driver/mysql ErrInvalidConn
	"bad connection",         // database/sql/driver ErrBadConn
	"broken pipe",            // a write to a closed socket
	"unexpected EOF",         // the server closed the socket mid-reply
	"conn closed",            // pgx after the connection was lost
	"terminating connection", // PostgreSQL's pg_terminate_backend, shutdown and crash
}

// lostConnectionCodes are the error numbers with which MySQL and MariaDB
// report that the server ended the connection: shutdown (1053), an
// aborted connection (1152), network read and write failures
// (1158-1161), a KILL of the connection (1927) and an idle client timed
// out (4031).
var lostConnectionCodes = []uint16{1053, 1152, 1158, 1159, 1160, 1161, 1927, 4031}

// lostConnection reports whether err says the server connection was lost.
// An error the server sent is judged by its code: PostgreSQL's class 08
// (connection exception) and 57P01-57P03 (the server is shutting down or
// terminated the backend), MySQL's lostConnectionCodes, and never for
// SQLite, which has no connection to lose. Any other error is judged by
// its message, the driver's own and not a QueryError's (which carries the
// statement with its values interpolated): it names one of the
// disconnectCauses, or it is a failed dial.
func lostConnection(err error) bool {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return strings.HasPrefix(pgErr.Code, "08") || slices.Contains([]string{"57P01", "57P02", "57P03"}, pgErr.Code)
	}
	if mysqlErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return slices.Contains(lostConnectionCodes, mysqlErr.Number)
	}
	if _, ok := errors.AsType[*sqlite.Error](err); ok {
		return false
	}
	if opErr, ok := errors.AsType[*net.OpError](err); ok && opErr.Op == "dial" {
		return true
	}
	message := err.Error()
	if queryErr, ok := errors.AsType[*QueryError](err); ok && queryErr.Err != nil {
		message = queryErr.Err.Error()
	}
	for _, cause := range disconnectCauses {
		if strings.Contains(message, cause) {
			return true
		}
	}
	return false
}

// notSent reports whether err says the statement never reached the
// server: database/sql's driver.ErrBadConn (a driver returns it only
// before sending) or a failed dial.
func notSent(err error) bool {
	if errors.Is(err, driver.ErrBadConn) {
		return true
	}
	opErr, ok := errors.AsType[*net.OpError](err)
	return ok && opErr.Op == "dial"
}

// resendable reports whether query may be sent a second time after it may
// have run once: a plain read (SELECT, SHOW, DESCRIBE, DESC, VALUES).
// Anything else may have changed data before the connection was lost, so
// sending it again could, say, insert a row twice. A SELECT that calls a
// function with side effects is the caller's to guard.
func resendable(query string) bool {
	q := strings.TrimLeft(query, " \t\r\n(")
	end := strings.IndexFunc(q, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z')
	})
	if end < 0 {
		end = len(q)
	}
	switch strings.ToUpper(q[:end]) {
	case "SELECT", "SHOW", "DESCRIBE", "DESC", "VALUES":
		return true
	}
	return false
}

// ReconnectStrategy retries a statement that failed because the server
// connection was lost (CakePHP's ReconnectStrategy): when the error says
// the connection was lost (see lostConnection) and it is safe to send the
// statement again, it makes sure the server can be reached and says yes.
//
// A Connection runs every statement outside a transaction through it
// (Execute, Query and the queries built on them, and the BEGIN of
// Transactional), with one retry; a statement that is not a plain read is
// sent again only when the error shows it never reached the server. The
// pool has already discarded the broken server connection, so
// "reconnecting" is asking the pool for a working one
// (Connection.Connect). It is not safe inside a transaction, whose work
// died with the connection, nor in a Session, whose per-connection
// settings did.
type ReconnectStrategy struct {
	conn *Connection
}

// NewReconnectStrategy returns the strategy for conn.
func NewReconnectStrategy(conn *Connection) *ReconnectStrategy {
	return &ReconnectStrategy{conn: conn}
}

// ShouldRetry implements core.RetryStrategy.
func (s *ReconnectStrategy) ShouldRetry(ctx context.Context, err error, _ int) bool {
	return lostConnection(err) && s.reconnect(ctx)
}

// reconnect reports whether a working server connection could be had,
// logging "connection=<name> [RECONNECT]" when it could.
func (s *ReconnectStrategy) reconnect(ctx context.Context) bool {
	c := s.conn
	if c.InTransaction(ctx) || c.sessionFrom(ctx) != nil {
		return false
	}
	if err := c.Connect(ctx); err != nil {
		// The retry handler returns the statement's own error.
		return false
	}
	c.logMessage(ctx, "connection="+c.ConfigName()+" [RECONNECT]")
	return true
}

// sendGuard is the ReconnectStrategy of one statement: once the statement
// was handed to the driver and is not resendable, only an error that
// shows it never reached the server is retried.
type sendGuard struct {
	strategy *ReconnectStrategy
	resend   bool
	sent     bool
}

// ShouldRetry implements core.RetryStrategy.
func (g *sendGuard) ShouldRetry(ctx context.Context, err error, retryCount int) bool {
	if g.sent && !g.resend && !notSent(err) {
		return false
	}
	return g.strategy.ShouldRetry(ctx, err, retryCount)
}

// retrying runs a statement as every statement outside a transaction
// runs: retried once when ReconnectStrategy agrees
// (Connection::getDisconnectRetry). prepare gets what the statement runs
// on (a pool); a failure there is before sending. send runs it; after
// send failed, the statement is run again only if resend is true or the
// error shows it was never sent.
func retrying[P, T any](ctx context.Context, c *Connection, resend bool, prepare func() (P, error), send func(P) (T, error)) (T, error) {
	var v T
	guard := &sendGuard{strategy: NewReconnectStrategy(c), resend: resend}
	err := core.NewCommandRetry(guard, 1).Run(ctx, func() error {
		guard.sent = false
		p, err := prepare()
		if err != nil {
			return err
		}
		guard.sent = true
		v, err = send(p)
		return err
	})
	return v, err
}

// ErrorCodeWaitStrategy retries an action that failed with one of the
// given database error codes, after waiting a while (CakePHP's
// ErrorCodeWaitStrategy): for errors that pass, such as a deadlock or a
// lock wait timeout. Codes are as DriverErrorCode reports them.
//
//	retry := core.NewCommandRetry(database.NewErrorCodeWaitStrategy([]string{"1213"}, time.Second), 3)
//	err := retry.Run(ctx, func() error { return conn.Transactional(ctx, work) })
type ErrorCodeWaitStrategy struct {
	codes    []string
	interval time.Duration
}

// NewErrorCodeWaitStrategy returns a strategy that retries the error
// codes after waiting interval (0 for no wait).
func NewErrorCodeWaitStrategy(codes []string, interval time.Duration) *ErrorCodeWaitStrategy {
	return &ErrorCodeWaitStrategy{codes: slices.Clone(codes), interval: interval}
}

// ShouldRetry implements core.RetryStrategy. It gives up when ctx is done
// before the wait is over.
func (s *ErrorCodeWaitStrategy) ShouldRetry(ctx context.Context, err error, _ int) bool {
	code, ok := DriverErrorCode(err)
	if !ok || !slices.Contains(s.codes, code) {
		return false
	}
	if s.interval <= 0 {
		return true
	}
	timer := time.NewTimer(s.interval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// DriverErrorCode returns the database's own code for err, or an error it
// wraps (PDO's errorInfo[1]): MySQL's and MariaDB's error number and
// SQLite's extended result code in decimal, PostgreSQL's SQLSTATE.
// It reports false for an error that did not come from the database.
func DriverErrorCode(err error) (string, bool) {
	if sqliteErr, ok := errors.AsType[*sqlite.Error](err); ok {
		return strconv.Itoa(sqliteErr.Code()), true
	}
	if mysqlErr, ok := errors.AsType[*mysql.MySQLError](err); ok {
		return strconv.Itoa(int(mysqlErr.Number)), true
	}
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		return pgErr.Code, true
	}
	return "", false
}
