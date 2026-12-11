package connectiontest

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// openLogged opens a connection with a recording query logger and a table
// t (n INTEGER) holding three rows; what setting it up logged is dropped.
func openLogged(t *testing.T, dsn string) (*database.Connection, *dbtest.RecordingHandler) {
	t.Helper()
	c := dbtest.Open(t, dsn)
	ctx := context.Background()
	if _, err := c.Execute(ctx, "CREATE TABLE t (n INTEGER)"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Execute(ctx, "INSERT INTO t (n) VALUES (1), (2), (3)"); err != nil {
		t.Fatal(err)
	}
	h := &dbtest.RecordingHandler{}
	c.SetLogger(slog.New(h))
	return c, h
}

// Ports: Database/DriverTest::testGetLoggerDefault, Database/DriverTest::testSetLogger
//
// A connection logs nothing unless asked: "log" true in its configuration
// gives it the default logger, and SetLogger installs the one the
// application chooses (and turns logging on).
func TestQueryLoggerConfiguration(t *testing.T) {
	c, err := database.NewConnection(map[string]any{"driver": "Sqlite", "name": "test"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Logger() != nil || c.QueryLoggingEnabled() {
		t.Fatal("a connection without \"log\" has a logger")
	}
	c, err = database.NewConnection(map[string]any{"driver": "Sqlite", "name": "test", "log": true})
	if err != nil {
		t.Fatal(err)
	}
	if c.Logger() != slog.Default() || !c.QueryLoggingEnabled() {
		t.Fatal("\"log\": true does not log to slog.Default()")
	}
	logger := slog.New(&dbtest.RecordingHandler{})
	c.SetLogger(logger)
	if c.Logger() != logger {
		t.Fatal("Logger is not the logger SetLogger set")
	}
	c, err = database.NewConnection(map[string]any{"driver": "Sqlite", "name": "test", "log": logger})
	if err != nil {
		t.Fatal(err)
	}
	if c.Logger() != logger {
		t.Fatal("a *slog.Logger under \"log\" is not the logger")
	}
	_, err = database.NewConnection(map[string]any{"driver": "Sqlite", "name": "test", "log": "QueryLogger"})
	if !errors.Is(err, database.ErrInvalidConfig) {
		t.Fatalf("a class name under \"log\": %v, want ErrInvalidConfig", err)
	}
}

// Ports: Database/DriverTest::testDisableQueryLogging
//
// Each statement reaches the logger with its connection, role, duration,
// the rows it changed and its SQL with the values written in, so a
// developer can read what ran; DisableQueryLogging stops it without
// dropping the logger.
func TestQueryLoggingWritesStatements(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c, h := openLogged(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "UPDATE t SET n = ? WHERE n > ?", 5, 0); err != nil {
			t.Fatal(err)
		}
		func() {
			rows, err := c.Query(ctx, "SELECT n FROM t WHERE n = ?", 5)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			for rows.Next() {
			}
			if err := rows.Err(); err != nil {
				t.Fatal(err)
			}
		}()
		c.DisableQueryLogging()
		if _, err := c.Execute(ctx, "UPDATE t SET n = 1"); err != nil {
			t.Fatal(err)
		}
		messages := h.Messages()
		if len(messages) != 2 {
			t.Fatalf("logged %q, want two statements", messages)
		}
		want := []*regexp.Regexp{
			regexp.MustCompile(`^debug: connection=test role=write duration=[\d.]+ rows=3 UPDATE t SET n = 5 WHERE n > 0$`),
			regexp.MustCompile(`^debug: connection=test role=write duration=[\d.]+ rows=0 SELECT n FROM t WHERE n = 5$`),
		}
		for i, re := range want {
			if !re.MatchString(messages[i]) {
				t.Errorf("message %d = %q, want %s", i, messages[i], re)
			}
		}
		if scope, _ := h.Attr(0, "scope").([]string); !slices.Equal(scope, []string{"queriesLog", "cake.database.queries"}) {
			t.Errorf("scope = %v", h.Attr(0, "scope"))
		}
		q, _ := h.Attr(0, "query").(*database.LoggedQuery)
		if q == nil || q.NumRows != 3 || len(q.Params) != 2 || q.Error != nil {
			t.Errorf("query attribute = %#v", h.Attr(0, "query"))
		}
		if c.Logger() == nil {
			t.Error("DisableQueryLogging dropped the logger")
		}
		c.EnableQueryLogging()
		if _, err := c.Execute(ctx, "DELETE FROM t"); err != nil {
			t.Fatal(err)
		}
		if n := len(h.Messages()); n != 3 {
			t.Errorf("%d messages after EnableQueryLogging, want 3", n)
		}
	})
}

// Ports: Database/DriverTest::testExecuteWithError
//
// A statement that fails is logged too, with no rows and its error, so
// the log shows what was tried when something broke.
func TestQueryLoggingFailedStatement(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c, h := openLogged(t, dsn)
		_, err := c.Execute(context.Background(), "SELECT bar FROM foo")
		if err == nil {
			t.Fatal("selecting from a missing table succeeded")
		}
		messages := h.Messages()
		if len(messages) != 1 || !regexp.MustCompile(`^debug: connection=test role=write duration=\d+ rows=0 SELECT bar FROM foo$`).MatchString(messages[0]) {
			t.Fatalf("logged %q", messages)
		}
		if q, _ := h.Attr(0, "query").(*database.LoggedQuery); q == nil || q.Error == nil {
			t.Errorf("the logged query carries no error: %#v", h.Attr(0, "query"))
		}
	})
}

// Ports: Database/DriverTest::testLogTransaction
//
// The outermost transaction logs BEGIN and its COMMIT or ROLLBACK; a
// nested transaction without save points sends nothing, so logs nothing.
// With save points, their statements are logged as the queries they are.
func TestQueryLoggingTransactions(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c, h := openLogged(t, dsn)
		ctx := context.Background()
		failed := errors.New("failed")
		err := c.Transactional(ctx, func(ctx context.Context) error {
			_ = c.Transactional(ctx, func(context.Context) error { return nil })
			return failed
		})
		if !errors.Is(err, failed) {
			t.Fatal(err)
		}
		if err := c.Transactional(ctx, func(context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
		want := []string{
			"debug: connection=test role=write duration=0 rows=0 BEGIN",
			"debug: connection=test role=write duration=0 rows=0 ROLLBACK",
			"debug: connection=test role=write duration=0 rows=0 BEGIN",
			"debug: connection=test role=write duration=0 rows=0 COMMIT",
		}
		if got := h.Messages(); !slices.Equal(got, want) {
			t.Fatalf("logged %q, want %q", got, want)
		}

		c.EnableSavePoints(true)
		err = c.Transactional(ctx, func(ctx context.Context) error {
			return c.Transactional(ctx, func(context.Context) error { return nil })
		})
		if err != nil {
			t.Fatal(err)
		}
		// rows= is not checked: SQLite reports the last INSERT's count for
		// a statement that changes no rows, as PDO's rowCount does.
		got := h.Messages()[4:]
		pattern := []string{
			`BEGIN$`,
			` SAVEPOINT LEVEL1$`,
			` RELEASE SAVEPOINT LEVEL1$`,
			`COMMIT$`,
		}
		if len(got) != len(pattern) {
			t.Fatalf("logged %q with save points", got)
		}
		for i, p := range pattern {
			if !regexp.MustCompile(p).MatchString(got[i]) {
				t.Errorf("message %d = %q, want %s", i, got[i], p)
			}
		}
	})
}
