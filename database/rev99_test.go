package database_test

import (
	"context"
	"database/sql/driver"
	"errors"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/go-sql-driver/mysql"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/jackc/pgx/v5/pgconn"
)

// reconnects counts the [RECONNECT] lines h recorded.
func reconnects(h *dbtest.RecordingHandler) int {
	n := 0
	for _, m := range h.Messages() {
		if strings.Contains(m, "[RECONNECT]") {
			n++
		}
	}
	return n
}

// A statement's values are not the server's verdict: a unique-key
// violation on a value that reads "server has gone away" is an error to
// report, not a lost connection to retry. Retrying it would send a write
// twice and log a reconnection that never happened.
func TestReconnectIgnoresValuesInTheStatement(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "CREATE TABLE notes (title VARCHAR(100) NOT NULL UNIQUE)"); err != nil {
			t.Fatal(err)
		}
		insert := "INSERT INTO notes (title) VALUES (?)"
		if _, err := c.Execute(ctx, insert, "server has gone away"); err != nil {
			t.Fatal(err)
		}
		h := &dbtest.RecordingHandler{}
		c.SetLogger(slog.New(h))
		_, err := c.Execute(ctx, insert, "server has gone away")
		if err == nil {
			t.Fatal("a duplicate title was inserted")
		}
		if n := reconnects(h); n != 0 {
			t.Fatalf("logged %d reconnections for %v", n, err)
		}
		if database.NewReconnectStrategy(c).ShouldRetry(ctx, err, 0) {
			t.Fatalf("the duplicate is retried: %v", err)
		}
		if n := dbtest.QueryInt(t, ctx, c, "SELECT COUNT(*) FROM notes"); n != 1 {
			t.Fatalf("%d notes, want 1", n)
		}
	})
}

// Which errors mean the connection was lost: a server error by its code,
// any other error by the driver's message, never by the SQL a QueryError
// carries.
func TestReconnectStrategyJudgesTheDriverError(t *testing.T) {
	c := dbtest.Open(t, testdb.New(t, "sqlite"))
	ctx := context.Background()
	strategy := database.NewReconnectStrategy(c)
	inStatement := &database.QueryError{
		Query: &database.LoggedQuery{Query: "INSERT INTO notes (title) VALUES ('server has gone away')"},
		Err:   errors.New("syntax error"),
	}
	dialFailed := &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}
	for _, tc := range []struct {
		err  error
		want bool
	}{
		{inStatement, false},
		{&database.QueryError{Query: inStatement.Query, Err: io.ErrUnexpectedEOF}, true},
		{&mysql.MySQLError{Number: 1062, Message: "Duplicate entry 'server has gone away' for key 'title'"}, false},
		{&mysql.MySQLError{Number: 1927, Message: "Connection was killed"}, true},
		{&pgconn.PgError{Code: "23505", Message: "duplicate key value violates unique constraint", Detail: "gone away"}, false},
		{&pgconn.PgError{Code: "57P01", Message: "terminating connection due to administrator command"}, true},
		{&pgconn.PgError{Code: "08006", Message: "connection failure"}, true},
		{driver.ErrBadConn, true},
		{dialFailed, true},
		{errors.New("syntax error"), false},
	} {
		if got := strategy.ShouldRetry(ctx, tc.err, 0); got != tc.want {
			t.Errorf("ShouldRetry(%v) = %v, want %v", tc.err, got, tc.want)
		}
	}
}

// A write whose connection broke after it was sent may have run: sending
// it again could insert a row twice, so it is reported instead. A read is
// sent again, and so is any statement whose error shows it never left
// (a connection that could not be had, database/sql's ErrBadConn), and
// BEGIN, which changes nothing.
func TestReconnectDoesNotResendAWriteThatMayHaveRun(t *testing.T) {
	c := dbtest.Open(t, testdb.New(t, "sqlite"))
	ctx := context.Background()
	afterSending := []error{
		io.ErrUnexpectedEOF,
		errors.New("write tcp 127.0.0.1:1->127.0.0.1:2: write: broken pipe"),
		errors.New("invalid connection"),
		errors.New("conn closed"),
		&pgconn.PgError{Severity: "FATAL", Code: "57P01", Message: "terminating connection due to administrator command"},
	}
	insert := "INSERT INTO notes (title) VALUES (?)"
	for _, sendErr := range afterSending {
		sends, err := database.RetryStatement(ctx, c, database.Resendable(insert), nil, []error{sendErr})
		if sends != 1 || !errors.Is(err, sendErr) {
			t.Errorf("an INSERT failing with %q: sent %d times, err %v; want once and the error", sendErr, sends, err)
		}
		sends, err = database.RetryStatement(ctx, c, database.Resendable("SELECT 1"), nil, []error{sendErr})
		if sends != 2 || err != nil {
			t.Errorf("a SELECT failing with %q: sent %d times, err %v; want twice and no error", sendErr, sends, err)
		}
	}
	sends, err := database.RetryStatement(ctx, c, false, nil, []error{driver.ErrBadConn})
	if sends != 2 || err != nil {
		t.Errorf("an INSERT failing with ErrBadConn: sent %d times, err %v; want twice and no error", sends, err)
	}
	sends, err = database.RetryStatement(ctx, c, false, []error{errors.New("invalid connection")}, nil)
	if sends != 1 || err != nil {
		t.Errorf("an INSERT whose connection could not be had: sent %d times, err %v; want once and no error", sends, err)
	}
	// Transactional runs BEGIN with resend true.
	sends, err = database.RetryStatement(ctx, c, true, nil, []error{io.ErrUnexpectedEOF})
	if sends != 2 || err != nil {
		t.Errorf("a BEGIN failing with unexpected EOF: sent %d times, err %v; want twice and no error", sends, err)
	}
}

// Only a plain read is resendable; anything that may write is not.
func TestResendableStatements(t *testing.T) {
	for query, want := range map[string]bool{
		"SELECT 1":                               true,
		"  select * from notes":                  true,
		"(SELECT 1) UNION (SELECT 2)":            true,
		"SHOW TABLES":                            true,
		"DESCRIBE notes":                         true,
		"VALUES (1)":                             true,
		"INSERT INTO notes VALUES (1)":           false,
		"UPDATE notes SET title = 'x'":           false,
		"DELETE FROM notes":                      false,
		"WITH d AS (DELETE FROM notes) SELECT 1": false,
		"EXPLAIN ANALYZE DELETE FROM notes":      false,
		"SELECTED":                               false,
		"":                                       false,
	} {
		if got := database.Resendable(query); got != want {
			t.Errorf("Resendable(%q) = %v, want %v", query, got, want)
		}
	}
}
