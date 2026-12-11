package connectiontest

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/DriverTest::testIsConnected, Database/Driver/MysqlTest::testIsConnected
//
// Health checks and long-running workers ask whether the server is still
// reachable and drop the pool to start over: IsConnected must not open a
// pool by asking, Disconnect must leave the connection usable, and the
// next statement (or transaction) must connect again by itself.
func TestConnectionIsConnectedAndDisconnect(t *testing.T) {
	ctx := context.Background()
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c, err := database.Open("test", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		if c.IsConnected(ctx) {
			t.Fatal("a connection that ran nothing reports connected")
		}
		if c.IsConnected(ctx) {
			t.Fatal("IsConnected opened a pool")
		}
		if err := c.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if !c.IsConnected(ctx) {
			t.Fatal("not connected after Connect")
		}
		before, err := c.ServerVersion(ctx)
		if err != nil {
			t.Fatal(err)
		}

		if err := c.Disconnect(); err != nil {
			t.Fatal(err)
		}
		if c.IsConnected(ctx) {
			t.Fatal("still connected after Disconnect")
		}
		if _, err := c.Execute(ctx, "SELECT 1"); err != nil {
			t.Fatalf("statement after Disconnect: %v", err)
		}
		if !c.IsConnected(ctx) {
			t.Fatal("a statement after Disconnect did not connect")
		}
		after, err := c.ServerVersion(ctx)
		if err != nil || after != before {
			t.Fatalf("ServerVersion after Disconnect = %q, %v; want %q", after, err, before)
		}

		// A transaction connects as well (MysqlTest's *TransactionAutoConnect
		// in the form gocake has, see specs/deviations/Database.tsv).
		if err := c.Disconnect(); err != nil {
			t.Fatal(err)
		}
		if err := c.Transactional(ctx, func(ctx context.Context) error {
			_, err := c.Execute(ctx, "SELECT 1")
			return err
		}); err != nil {
			t.Fatal(err)
		}
		if !c.IsConnected(ctx) {
			t.Fatal("a transaction after Disconnect did not connect")
		}
	})
}

// Ports: Database/DriverTest::testDestructor
//
// Close is the end of a connection's life: afterwards it reports
// disconnected and refuses statements instead of quietly reopening.
func TestConnectionCloseDisconnects(t *testing.T) {
	ctx := context.Background()
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c, err := database.Open("test", dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if err := c.Close(); err != nil {
			t.Fatal(err)
		}
		if c.IsConnected(ctx) {
			t.Fatal("connected after Close")
		}
		if _, err := c.Execute(ctx, "SELECT 1"); !errors.Is(err, database.ErrMissingConnection) {
			t.Fatalf("statement after Close: %v, want ErrMissingConnection", err)
		}
	})
}

// Ports: Database/ConnectionTest::testDestructorWithUncommittedTransaction
//
// Closing a connection while a transaction is still open loses that
// transaction's writes; the warning in the log is the only trace an
// operator gets of why they vanished. A Close with no transaction open
// stays quiet.
func TestConnectionCloseWarnsAboutActiveTransaction(t *testing.T) {
	ctx := context.Background()
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		var buf bytes.Buffer
		logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}))

		quiet, err := database.Open("quiet", dsn)
		if err != nil {
			t.Fatal(err)
		}
		quiet.SetLogger(logger)
		if err := quiet.Transactional(ctx, func(ctx context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
		if err := quiet.Close(); err != nil {
			t.Fatal(err)
		}
		if buf.Len() != 0 {
			t.Fatalf("Close without a transaction logged %q", buf.String())
		}

		c, err := database.Open("test", dsn)
		if err != nil {
			t.Fatal(err)
		}
		c.SetLogger(logger)
		errStop := errors.New("stop")
		err = c.Transactional(ctx, func(ctx context.Context) error {
			if !c.InTransaction(ctx) {
				t.Fatal("not in a transaction")
			}
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			return errStop
		})
		if !errors.Is(err, errStop) {
			t.Fatalf("Transactional = %v", err)
		}
		out := buf.String()
		if !strings.Contains(out, "level=WARN") || !strings.Contains(out, database.ActiveTransactionWarning) ||
			!strings.Contains(out, "connection=test") {
			t.Fatalf("log = %q, want the active transaction warning", out)
		}
		if strings.Count(out, "\n") != 1 {
			t.Fatalf("log = %q, want one record", out)
		}
	})
}
