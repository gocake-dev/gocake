package connectiontest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/ConnectionTest::testAutomaticReconnect2
//
// A server that drops an idle connection (a restart, wait_timeout, a
// proxy) must not turn the next request into an error page: the statement
// is sent again on a working connection. The connection is killed from a
// second connection, as the server would. SQLite is a file, not a server,
// so it has no connection to lose and the test runs on the two servers.
func TestConnectionReconnectsAfterLostConnection(t *testing.T) {
	for _, kind := range []string{"mysql", "postgres"} {
		t.Run(kind, func(t *testing.T) {
			dsn := testdb.New(t, kind)
			c := dbtest.Open(t, dsn)
			killer := dbtest.Open(t, dsn)
			ctx := context.Background()
			idQuery, kill := "SELECT CONNECTION_ID()", "KILL %d"
			if kind == "postgres" {
				idQuery, kill = "SELECT pg_backend_pid()", "SELECT pg_terminate_backend(%d, 5000)"
			}
			// Statements run one after another use the pool's one connection.
			id := dbtest.QueryInt(t, ctx, c, idQuery)
			if _, err := killer.Execute(ctx, fmt.Sprintf(kill, id)); err != nil {
				t.Fatal(err)
			}
			if got := dbtest.QueryInt(t, ctx, c, "SELECT 1"); got != 1 {
				t.Fatalf("SELECT 1 = %d", got)
			}
			if again := dbtest.QueryInt(t, ctx, c, idQuery); again == id {
				t.Fatalf("still on the killed connection %d", id)
			}
		})
	}
}

// Ports: Database/ConnectionTest::testNoAutomaticReconnect
//
// Inside a transaction a lost connection took the transaction's work with
// it; sending the statement again on another connection would commit half
// of it, so the strategy refuses. Outside one it reconnects, logs the
// reconnection, and errors that are not a lost connection are left alone.
func TestReconnectStrategyNotInTransaction(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		h := &dbtest.RecordingHandler{}
		c.SetLogger(slog.New(h))
		ctx := context.Background()
		strategy := database.NewReconnectStrategy(c)
		gone := errors.New("server gone away")
		if !strategy.ShouldRetry(ctx, gone, 0) {
			t.Fatal("a lost connection outside a transaction is not retried")
		}
		if want := []string{"debug: connection=test [RECONNECT]"}; !slices.Equal(h.Messages(), want) {
			t.Fatalf("logged %q, want %q", h.Messages(), want)
		}
		if strategy.ShouldRetry(ctx, errors.New("syntax error"), 0) {
			t.Fatal("an error that is not a lost connection is retried")
		}
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if strategy.ShouldRetry(ctx, gone, 0) {
				t.Error("a lost connection inside a transaction is retried")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		err = c.Session(ctx, func(ctx context.Context) error {
			if strategy.ShouldRetry(ctx, gone, 0) {
				t.Error("a lost connection inside a Session is retried")
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}

// The connection's own retries stop at one: a server that stays away is
// reported, with the statement's own error, instead of retried forever.
func TestReconnectStrategyGivesUpWhenServerUnreachable(t *testing.T) {
	c, err := database.Open("gone", "postgres://nobody@127.0.0.1:1/gocake_none?connect_timeout=2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	ctx := context.Background()
	if database.NewReconnectStrategy(c).ShouldRetry(ctx, errors.New("server gone away"), 0) {
		t.Fatal("reconnecting to a server that cannot be reached reports success")
	}
}

// A deadlock or a lock wait passes: ErrorCodeWaitStrategy retries an
// action that failed with one of its codes after waiting, refuses other
// errors, and gives up when the caller's context ends during the wait.
func TestErrorCodeWaitStrategy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "CREATE TABLE u (id INTEGER PRIMARY KEY)"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Execute(ctx, "INSERT INTO u (id) VALUES (1)"); err != nil {
			t.Fatal(err)
		}
		_, dup := c.Execute(ctx, "INSERT INTO u (id) VALUES (1)")
		code, ok := database.DriverErrorCode(dup)
		want := map[string]string{"sqlite": "1555", "mysql": "1062", "postgres": "23505"}[kind]
		if !ok || code != want {
			t.Fatalf("DriverErrorCode = %q, %v; want %q", code, ok, want)
		}
		if _, ok := database.DriverErrorCode(errors.New("plain")); ok {
			t.Fatal("a plain error has a driver code")
		}

		attempts := 0
		retry := core.NewCommandRetry(database.NewErrorCodeWaitStrategy([]string{code}, time.Millisecond), 2)
		err := retry.Run(ctx, func() error {
			attempts++
			if attempts == 1 {
				_, err := c.Execute(ctx, "INSERT INTO u (id) VALUES (1)")
				return err
			}
			_, err := c.Execute(ctx, "INSERT INTO u (id) VALUES (2)")
			return err
		})
		if err != nil || attempts != 2 || retry.Retries() != 1 {
			t.Fatalf("Run = %v after %d attempts, %d retries", err, attempts, retry.Retries())
		}

		other := database.NewErrorCodeWaitStrategy([]string{"40001"}, 0)
		if other.ShouldRetry(ctx, dup, 0) {
			t.Fatal("a code not in the list is retried")
		}
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		if database.NewErrorCodeWaitStrategy([]string{code}, time.Hour).ShouldRetry(cancelled, dup, 0) {
			t.Fatal("a retry is granted after the context ended")
		}
	})
}
