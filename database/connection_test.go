package database_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/ConnectionTest::testNoDriver, Database/ConnectionTest::testMissingDriver, Database/ConnectionTest::testEmptyDriver
//
// A configuration without a usable driver fails when the connection is
// created, naming the driver and the connection, instead of at first query.
func TestConnectionMissingDriver(t *testing.T) {
	cases := map[string]struct {
		config map[string]any
		msg    string
	}{
		"no driver":      {map[string]any{}, "could not find driver `` for connection ``"},
		"unknown driver": {map[string]any{"driver": `\Foo\InvalidDriver`}, "could not find driver `\\Foo\\InvalidDriver` for connection ``"},
		"not a string":   {map[string]any{"driver": false}, "could not find driver `` for connection ``"},
	}
	for name, c := range cases {
		_, err := database.NewConnection(c.config)
		if !errors.Is(err, database.ErrMissingDriver) || !strings.Contains(err.Error(), c.msg) {
			t.Errorf("%s: error = %v, want ErrMissingDriver with %q", name, err, c.msg)
		}
	}
}

// Ports: Database/ConnectionTest::testWrongCredentials
//
// A database that cannot be opened is reported as a missing connection that
// names the driver and wraps the server's reason.
func TestConnectionWrongCredentials(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		config["database"] = "/dev/nonexistent/gocake"
		if kind != "sqlite" {
			config["password"] = "wrong password"
		}
		c, err := database.NewConnection(config)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = c.Close() }()
		err = c.Connect(context.Background())
		if !errors.Is(err, database.ErrMissingConnection) {
			t.Fatalf("Connect error = %v, want ErrMissingConnection", err)
		}
		prefix := "missing database connection: connection to " + c.Driver().Name() + " could not be established:"
		if !strings.HasPrefix(err.Error(), prefix) {
			t.Fatalf("error %q does not start with %q", err, prefix)
		}
	})
}

// Ports: Database/ConnectionTest::testExecuteWithNoParams
//
// A plain statement runs on every database and returns its row.
func TestConnectionExecuteWithNoParams(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		rows, err := c.Query(context.Background(), "SELECT 1")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var n int
		if !rows.Next() {
			t.Fatal("no row")
		}
		if err := rows.Scan(&n); err != nil || n != 1 {
			t.Fatalf("SELECT 1 = %d, %v", n, err)
		}
		if rows.Next() {
			t.Fatal("more than one row")
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	})
}

// Placeholders are written "?" on every database, values travel separately
// from the SQL, and identifiers are quoted by the driver, so a reserved
// word works as a column name.
func TestConnectionPlaceholdersAndQuoting(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		table, col := c.QuoteIdentifier("things"), c.QuoteIdentifier("order")
		if _, err := c.Execute(ctx, "CREATE TABLE "+table+" ("+col+" INTEGER, title VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		hostile := "x'); DROP TABLE things; --?"
		if _, err := c.Execute(ctx, "INSERT INTO "+table+" ("+col+", title) VALUES (?, ?)", 7, hostile); err != nil {
			t.Fatal(err)
		}
		rows, err := c.Query(ctx, "SELECT "+col+", title FROM "+table+" WHERE "+col+" = ? AND title = ?", 7, hostile)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var n int
		var title string
		if !rows.Next() {
			t.Fatalf("row not found: %v", rows.Err())
		}
		if err := rows.Scan(&n, &title); err != nil || n != 7 || title != hostile {
			t.Fatalf("got %d, %q, %v", n, title, err)
		}
	})
}

// A cancelled context stops a query: cancelling a request must cancel its
// database work.
func TestConnectionHonoursContext(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := dbtest.QueryFailure(c.Query(ctx, "SELECT 1")); !errors.Is(err, context.Canceled) {
			t.Fatalf("Query with a cancelled context: %v, want context.Canceled", err)
		}
		ctx, cancel = context.WithTimeout(context.Background(), time.Nanosecond)
		defer cancel()
		<-ctx.Done()
		if _, err := c.Execute(ctx, "SELECT 1"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Execute after the deadline: %v, want context.DeadlineExceeded", err)
		}
	})
}

// Ports: Database/DriverTest::testQueryException
//
// A statement the database refuses is a QueryError carrying the SQL, its
// values and the connection, so a log line says what failed and where.
func TestConnectionQueryError(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		_, err := c.Execute(context.Background(), "SELECT * FROM no_such_table WHERE id = ?", 7)
		qe, ok := errors.AsType[*database.QueryError](err)
		if !ok {
			t.Fatalf("error = %v, want a QueryError", err)
		}
		if got := qe.QueryString(); got != "SELECT * FROM no_such_table WHERE id = 7" {
			t.Errorf("QueryString() = %q", got)
		}
		if qe.ConnectionName() != "test" || !strings.HasPrefix(err.Error(), "[test] ") {
			t.Errorf("ConnectionName() = %q, Error() = %q; want the connection named", qe.ConnectionName(), err.Error())
		}
		if errors.Unwrap(err) == nil || !strings.Contains(err.Error(), errors.Unwrap(err).Error()) {
			t.Errorf("Error() = %q does not carry the driver's error", err.Error())
		}
		err = dbtest.QueryFailure(c.Query(context.Background(), "SELECT * FROM no_such_table"))
		if qe, ok := errors.AsType[*database.QueryError](err); !ok || qe.QueryString() != "SELECT * FROM no_such_table" {
			t.Errorf("Query error = %v, want a QueryError", err)
		}
	})
}

// The connection manager builds database connections from a DSN, which is
// how an application turns DATABASE_URL into its default connection.
func TestConnectionManagerBuildsDatabaseConnections(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := "manager_" + kind
		if err := datasource.SetConfig(name, map[string]any{"url": dsn}); err != nil {
			t.Fatal(err)
		}
		defer datasource.Drop(name)
		got, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		c, ok := got.(*database.Connection)
		if !ok {
			t.Fatalf("Get returned %T", got)
		}
		if c.ConfigName() != name {
			t.Fatalf("ConfigName() = %q", c.ConfigName())
		}
		if err := c.Connect(context.Background()); err != nil {
			t.Fatal(err)
		}
	})
}

// Closing a connection makes later use an error, not a panic.
func TestConnectionClosed(t *testing.T) {
	c, err := database.Open("test", "sqlite:///:memory:")
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if err := dbtest.QueryFailure(c.Query(context.Background(), "SELECT 1")); !errors.Is(err, database.ErrMissingConnection) {
		t.Fatalf("Query after Close: %v", err)
	}
}

// Ports: Database/ConnectionTest::testTransactionalSuccess
//
// Statements run through the transaction's context are committed together
// when the function succeeds, and nested calls join the same transaction.
func TestConnectionTransactionalSuccess(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "CREATE TABLE t1 (n INTEGER)"); err != nil {
			t.Fatal(err)
		}
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if !c.InTransaction(ctx) {
				t.Fatal("the context carries no transaction")
			}
			if _, err := c.Execute(ctx, "INSERT INTO t1 (n) VALUES (?)", 1); err != nil {
				return err
			}
			return c.Transactional(ctx, func(inner context.Context) error {
				_, err := c.Execute(inner, "INSERT INTO t1 (n) VALUES (?)", 2)
				return err
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if c.InTransaction(ctx) {
			t.Fatal("the outer context is in a transaction")
		}
		if n := dbtest.CountRows(t, ctx, c); n != 2 {
			t.Fatalf("%d rows committed, want 2", n)
		}
	})
}

// Ports: Database/ConnectionTest::testTransactionalFail, Database/ConnectionTest::testTransactionalWithException
//
// A function that fails, or panics, leaves nothing behind: the transaction
// is rolled back and the error (or panic) reaches the caller.
func TestConnectionTransactionalRollsBack(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "CREATE TABLE t1 (n INTEGER)"); err != nil {
			t.Fatal(err)
		}
		failure := errors.New("refused")
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if _, err := c.Execute(ctx, "INSERT INTO t1 (n) VALUES (?)", 1); err != nil {
				return err
			}
			return failure
		})
		if !errors.Is(err, failure) {
			t.Fatalf("err = %v, want the function's error", err)
		}
		if n := dbtest.CountRows(t, ctx, c); n != 0 {
			t.Fatalf("%d rows after a failed transaction", n)
		}

		func() {
			defer func() {
				if r := recover(); r != "boom" {
					t.Fatalf("recovered %v, want the function's panic", r)
				}
			}()
			_ = c.Transactional(ctx, func(ctx context.Context) error {
				if _, err := c.Execute(ctx, "INSERT INTO t1 (n) VALUES (?)", 1); err != nil {
					return err
				}
				panic("boom")
			})
		}()
		if n := dbtest.CountRows(t, ctx, c); n != 0 {
			t.Fatalf("%d rows after a panicking transaction", n)
		}
	})
}

// Ports: Database/ConnectionTest::testNestedTransactionRollbackExceptionNotThrown
//
// Nested transactions that succeed, or an outer one that fails on its own,
// end without the nested-rollback error and leave no transaction open.
func TestConnectionNestedTransactionRollbackNotReported(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		refused := errors.New("refused")
		ok := func(context.Context) error { return nil }
		fail := func(context.Context) error { return refused }
		for i, tc := range []struct {
			inner, outer func(context.Context) error
			want         error
		}{
			{ok, ok, nil},
			{ok, fail, refused},
		} {
			err := c.Transactional(ctx, func(ctx context.Context) error {
				if err := c.Transactional(ctx, tc.inner); err != nil {
					return err
				}
				return tc.outer(ctx)
			})
			if !errors.Is(err, tc.want) || errors.Is(err, database.ErrNestedTransactionRollback) {
				t.Errorf("case %d: err = %v, want %v", i, err, tc.want)
			}
		}
		// Both fail: the outer function's own error is returned.
		err := c.Transactional(ctx, func(ctx context.Context) error {
			_ = c.Transactional(ctx, fail)
			return refused
		})
		if !errors.Is(err, refused) || errors.Is(err, database.ErrNestedTransactionRollback) {
			t.Errorf("both failing: err = %v, want the outer error", err)
		}
		if c.InTransaction(ctx) {
			t.Error("a transaction is still open")
		}
	})
}

// A nested transaction that fails cannot be ignored: even when the outer
// function returns nil, nothing is committed (not even rows written before
// or after the nested call, or by nested calls that succeeded) and the
// caller gets ErrNestedTransactionRollback. Otherwise a Save that returned
// false inside an application's transaction would commit half its work.
//
// Ports: Database/ConnectionTest::testNestedTransactionRollbackExceptionThrown
func TestConnectionNestedTransactionRollbackReported(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "CREATE TABLE t1 (n INTEGER)"); err != nil {
			t.Fatal(err)
		}
		insert := func(n int) func(context.Context) error {
			return func(ctx context.Context) error {
				_, err := c.Execute(ctx, "INSERT INTO t1 (n) VALUES (?)", n)
				return err
			}
		}
		refused := errors.New("refused")
		var innerErr error
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if err := insert(1)(ctx); err != nil {
				return err
			}
			if err := c.Transactional(ctx, insert(2)); err != nil {
				return err
			}
			// A middle transaction ignores its own nested failure.
			if err := c.Transactional(ctx, func(ctx context.Context) error {
				innerErr = c.Transactional(ctx, func(context.Context) error { return refused })
				return insert(3)(ctx)
			}); err != nil {
				return err
			}
			return insert(4)(ctx)
		})
		if !errors.Is(innerErr, refused) {
			t.Errorf("nested error = %v, want its function's error", innerErr)
		}
		if !errors.Is(err, database.ErrNestedTransactionRollback) {
			t.Fatalf("err = %v, want ErrNestedTransactionRollback", err)
		}
		if n := dbtest.CountRows(t, ctx, c); n != 0 {
			t.Fatalf("%d rows committed after a nested rollback", n)
		}
		if c.InTransaction(ctx) {
			t.Error("a transaction is still open")
		}

		// A nested panic marks the transaction too, and the next
		// transaction starts clean.
		err = c.Transactional(ctx, func(ctx context.Context) error {
			func() {
				defer func() { _ = recover() }()
				_ = c.Transactional(ctx, func(context.Context) error { panic("boom") })
			}()
			return insert(5)(ctx)
		})
		if !errors.Is(err, database.ErrNestedTransactionRollback) {
			t.Fatalf("after a nested panic: err = %v", err)
		}
		if err := c.Transactional(ctx, insert(6)); err != nil {
			t.Fatal(err)
		}
		if n := dbtest.CountRows(t, ctx, c); n != 1 {
			t.Fatalf("%d rows, want only the last transaction's", n)
		}
	})
}

// The rollback-only mark is the state of one transaction: it is clear
// until a nested Transactional fails, stays set for the rest of that
// transaction (a later successful nested call does not clear it), and
// is gone once the outermost Transactional has rolled back. A stale mark
// would make the next, unrelated transaction fail to commit. CakePHP's
// case also checks that the exception's trace points at the nested
// rollback; a Go error carries no stack, so the error is checked instead.
//
// Ports: Database/ConnectionTest::testNestedTransactionStates
func TestConnectionNestedTransactionStates(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		refused := errors.New("refused")
		var states []bool
		push := func(ctx context.Context) { states = append(states, c.WasNestedTransactionRolledBack(ctx)) }
		err := c.Transactional(ctx, func(ctx context.Context) error {
			push(ctx)
			_ = c.Transactional(ctx, func(context.Context) error { return nil })
			_ = c.Transactional(ctx, func(ctx context.Context) error {
				push(ctx)
				_ = c.Transactional(ctx, func(context.Context) error { return refused })
				push(ctx)
				return nil
			})
			_ = c.Transactional(ctx, func(context.Context) error { return refused })
			push(ctx)
			return nil
		})
		if !errors.Is(err, database.ErrNestedTransactionRollback) {
			t.Fatalf("err = %v, want ErrNestedTransactionRollback", err)
		}
		push(ctx)
		if want := []bool{false, false, true, true, false}; !slices.Equal(states, want) {
			t.Errorf("states = %v, want %v", states, want)
		}
		if c.InTransaction(ctx) {
			t.Error("a transaction is still open")
		}
	})
}

// Without save points a nested transaction cannot be undone on its own:
// a failure of the innermost of three marks the whole transaction
// rollback-only, and the outermost call rolls it back even when the outer
// functions carry on, so the deleted row is back afterwards. Until then
// the outer functions still run in the transaction and see the delete, as
// in Connection::transactional, whose nested failure is rollback(false).
// ConnectionTest::testVirtualNestedTransaction2 calls the bare rollback(),
// which without save points goes to the beginning at once; gocake has no
// bare rollback (specs/database.md, Transactions), so that case is
// declared in specs/deviations/Database.tsv.
func TestConnectionVirtualNestedTransactionRollback(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		for _, q := range []string{"CREATE TABLE t1 (n INTEGER)", "INSERT INTO t1 (n) VALUES (1)", "INSERT INTO t1 (n) VALUES (2)"} {
			if _, err := c.Execute(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		rolledBack := errors.New("roll back")
		inside, afterInner := -1, -1
		var innerErr error
		// The outer two ignore the innermost failure: the rollback still
		// reaches the beginning.
		err := c.Transactional(ctx, func(ctx context.Context) error {
			return c.Transactional(ctx, func(ctx context.Context) error {
				innerErr = c.Transactional(ctx, func(ctx context.Context) error {
					if _, err := c.Execute(ctx, "DELETE FROM t1 WHERE n = 1"); err != nil {
						return err
					}
					inside = dbtest.CountRows(t, ctx, c)
					return rolledBack
				})
				// Straight after the innermost failure, still inside the
				// outer two: the transaction goes on until the outermost
				// call rolls it back, so the delete is still seen.
				afterInner = dbtest.CountRows(t, ctx, c)
				return nil
			})
		})
		if !errors.Is(innerErr, rolledBack) {
			t.Fatalf("innermost err = %v, want its function's error", innerErr)
		}
		if !errors.Is(err, database.ErrNestedTransactionRollback) {
			t.Fatalf("err = %v, want ErrNestedTransactionRollback", err)
		}
		if inside != 1 {
			t.Errorf("%d rows inside the transaction after the delete, want 1", inside)
		}
		if afterInner != 1 {
			t.Errorf("%d rows inside the outer transactions after the innermost failure, want 1", afterInner)
		}
		if n := dbtest.CountRows(t, ctx, c); n != 2 {
			t.Errorf("%d rows after the rollback, want 2", n)
		}
	})
}
