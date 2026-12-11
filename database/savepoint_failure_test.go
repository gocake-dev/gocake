package database

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/internal/testdb"
)

// releaseFails is a driver whose RELEASE SAVEPOINT names a save point that
// does not exist, so every release fails on the server.
type releaseFails struct{ Driver }

func (releaseFails) ReleaseSavePointSQL(name string) string {
	return "RELEASE SAVEPOINT MISSING" + name
}

// openSavePoints connects to dsn with save points enabled, the driver
// wrapped by wrap (if not nil), and a table t1 holding the rows 1 and 2.
func openSavePoints(t *testing.T, dsn string, wrap func(Driver) Driver) *Connection {
	t.Helper()
	c, err := Open("test", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if wrap != nil {
		c.driver = wrap(c.driver)
	}
	c.EnableSavePoints(true)
	ctx := context.Background()
	for _, q := range []string{
		"DROP TABLE IF EXISTS t1",
		"CREATE TABLE t1 (n INTEGER PRIMARY KEY)",
		"INSERT INTO t1 (n) VALUES (1)",
		"INSERT INTO t1 (n) VALUES (2)",
	} {
		if _, err := c.Execute(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// countT1 counts the rows of t1 outside any transaction.
func countT1(t *testing.T, c *Connection) int {
	t.Helper()
	rows, err := c.Query(context.Background(), "SELECT COUNT(*) FROM t1")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var n int
	if !rows.Next() {
		t.Fatal("no row")
	}
	if err := rows.Scan(&n); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return n
}

// A nested call whose work cannot be released has not been kept, whatever
// its function returned: committing the outer transaction would claim work
// the database may not hold, so the transaction becomes rollback-only and
// the outer call fails with ErrNestedTransactionRollback.
func TestSavePointThatCannotBeReleasedMarksRollbackOnly(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := openSavePoints(t, dsn, func(d Driver) Driver { return releaseFails{d} })
		var nestedErr error
		err := c.Transactional(context.Background(), func(ctx context.Context) error {
			nestedErr = c.Transactional(ctx, func(ctx context.Context) error {
				_, err := c.Execute(ctx, "DELETE FROM t1 WHERE n = ?", 2)
				return err
			})
			return nil
		})
		if nestedErr == nil {
			t.Error("nested call returned nil, want the release error")
		}
		if !errors.Is(err, ErrNestedTransactionRollback) {
			t.Errorf("outer call = %v, want ErrNestedTransactionRollback", err)
		}
		if n := countT1(t, c); n != 2 {
			t.Errorf("%d rows, want 2 (nothing committed)", n)
		}
	})
}

// ROLLBACK TO keeps the save point it returns to. A nested call that fails
// releases it too, so a loop of failing nested calls inside one
// transaction does not pile up save points (subtransactions on
// PostgreSQL) until the transaction ends.
func TestFailedSavePointIsReleased(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := openSavePoints(t, dsn, nil)
		refused := errors.New("refused")
		var released error
		err := c.Transactional(context.Background(), func(ctx context.Context) error {
			for range 3 {
				if err := c.Transactional(ctx, func(ctx context.Context) error {
					if _, err := c.Execute(ctx, "DELETE FROM t1 WHERE n = ?", 2); err != nil {
						return err
					}
					return refused
				}); !errors.Is(err, refused) {
					t.Fatalf("nested call = %v, want its function's error", err)
				}
			}
			// The level-1 save point must be gone: releasing it again fails.
			_, released = c.Execute(ctx, c.driver.ReleaseSavePointSQL("1"))
			return nil
		})
		if released == nil {
			t.Error("the failed nested call's save point still exists after it returned")
		}
		// PostgreSQL aborts a transaction on any failed statement, the
		// refused RELEASE included; the others commit.
		if (err != nil) != (kind == "postgres") {
			t.Errorf("outer call = %v", err)
		}
		if n := countT1(t, c); n != 2 {
			t.Errorf("%d rows, want 2", n)
		}
	})
}
