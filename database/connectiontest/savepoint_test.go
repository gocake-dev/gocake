package connectiontest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// openWithThings connects to a fresh database with save points enabled and
// a table t1 holding the rows 1 and 2, as ConnectionTest's things fixture.
func openWithThings(t *testing.T, dsn string) *database.Connection {
	t.Helper()
	c := dbtest.Open(t, dsn)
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

// deleteRow deletes row n of t1 in the transaction ctx carries.
func deleteRow(c *database.Connection, n int) func(context.Context) error {
	return func(ctx context.Context) error {
		_, err := c.Execute(ctx, "DELETE FROM t1 WHERE n = ?", n)
		return err
	}
}

// Ports: Database/ConnectionTest::testSavePoints, Database/ConnectionTest::testSavePoints2
//
// With save points a nested transaction that fails undoes only its own
// work: the outer transaction sees its earlier statements and can still
// commit them (testSavePoints2) or roll everything back (testSavePoints).
// Without this a caller could not try something inside a transaction and
// carry on when it fails.
func TestConnectionSavePoints(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		refused := errors.New("refused")
		for _, commitOuter := range []bool{false, true} {
			c := openWithThings(t, dsn)
			var innerErr error
			err := c.Transactional(ctx, func(ctx context.Context) error {
				if err := deleteRow(c, 1)(ctx); err != nil {
					return err
				}
				if n := dbtest.CountRows(t, ctx, c); n != 1 {
					t.Fatalf("%d rows after the outer delete, want 1", n)
				}
				innerErr = c.Transactional(ctx, func(ctx context.Context) error {
					if err := deleteRow(c, 2)(ctx); err != nil {
						return err
					}
					if n := dbtest.CountRows(t, ctx, c); n != 0 {
						t.Fatalf("%d rows after the nested delete, want 0", n)
					}
					return refused
				})
				if n := dbtest.CountRows(t, ctx, c); n != 1 {
					t.Fatalf("%d rows after the nested rollback, want 1", n)
				}
				if commitOuter {
					return nil
				}
				return refused
			})
			if !errors.Is(innerErr, refused) {
				t.Errorf("nested error = %v, want its function's error", innerErr)
			}
			want, wantErr := 2, refused
			if commitOuter {
				want, wantErr = 1, nil
			}
			if !errors.Is(err, wantErr) || errors.Is(err, database.ErrNestedTransactionRollback) {
				t.Fatalf("commit %v: err = %v, want %v", commitOuter, err, wantErr)
			}
			if n := dbtest.CountRows(t, ctx, c); n != want {
				t.Fatalf("commit %v: %d rows, want %d", commitOuter, n, want)
			}
		}
	})
}

// Ports: Database/ConnectionTest::testInTransactionWithSavePoints
//
// Save points are off until enabled, and a nested transaction that rolls
// back to its save point leaves the outer one open.
func TestConnectionInTransactionWithSavePoints(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if c.SavePointsEnabled() {
			t.Fatal("save points are enabled by default")
		}
		c.EnableSavePoints(true)
		if !c.SavePointsEnabled() {
			t.Fatal("save points were not enabled")
		}
		for _, fail := range []bool{false, true} {
			err := c.Transactional(ctx, func(ctx context.Context) error {
				if !c.InTransaction(ctx) {
					t.Fatal("not in a transaction")
				}
				_ = c.Transactional(ctx, func(ctx context.Context) error {
					if !c.InTransaction(ctx) {
						t.Fatal("not in a transaction when nested")
					}
					if fail {
						return errors.New("refused")
					}
					return nil
				})
				if !c.InTransaction(ctx) {
					t.Fatal("the nested transaction ended the outer one")
				}
				return nil
			})
			if err != nil {
				t.Fatalf("fail %v: %v", fail, err)
			}
		}
		if c.InTransaction(ctx) {
			t.Fatal("still in a transaction")
		}
		c.EnableSavePoints(false)
		if c.SavePointsEnabled() {
			t.Fatal("save points were not disabled")
		}
	})
}

// A statement the database refuses inside a save point is undone with it:
// on PostgreSQL it would otherwise abort the whole transaction. This is
// how a caller retries a statement that lost a unique race without
// starting the transaction again. Three levels deep, each save point has
// its own name, and a nested panic rolls back only its level before it
// continues.
func TestConnectionSavePointUndoesRefusedStatement(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := openWithThings(t, dsn)
		ctx := context.Background()
		insert := func(n int) func(context.Context) error {
			return func(ctx context.Context) error {
				_, err := c.Execute(ctx, "INSERT INTO t1 (n) VALUES (?)", n)
				return err
			}
		}
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if err := c.Transactional(ctx, insert(1)); !database.IsUniqueViolation(err) {
				t.Fatalf("duplicate insert: %v, want a unique violation", err)
			}
			if err := insert(3)(ctx); err != nil {
				return err
			}
			return c.Transactional(ctx, func(ctx context.Context) error {
				if err := insert(4)(ctx); err != nil {
					return err
				}
				func() {
					defer func() {
						if r := recover(); r != "boom" {
							t.Fatalf("recovered %v, want the nested panic", r)
						}
					}()
					_ = c.Transactional(ctx, func(ctx context.Context) error {
						if err := insert(5)(ctx); err != nil {
							return err
						}
						panic("boom")
					})
				}()
				return insert(6)(ctx)
			})
		})
		if err != nil {
			t.Fatal(err)
		}
		if n := dbtest.CountRows(t, ctx, c); n != 5 {
			t.Fatalf("%d rows, want 1, 2, 3, 4 and 6", n)
		}
		rows, err := c.Query(ctx, "SELECT COUNT(*) FROM t1 WHERE n = 5")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var five int
		if !rows.Next() || rows.Scan(&five) != nil || five != 0 {
			t.Fatalf("the panicking level's row was committed (%d)", five)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	})
}

// The drivers write CakePHP's save point statements, named after the
// nesting level.
func TestDriverSavePointSQL(t *testing.T) {
	for _, name := range []string{"Sqlite", "Mysql", "Postgres"} {
		d, err := database.NewDriver(name, map[string]any{})
		if err != nil {
			t.Fatal(err)
		}
		if got := d.SavePointSQL("2"); got != "SAVEPOINT LEVEL2" {
			t.Errorf("%s create: %q", name, got)
		}
		if got := d.ReleaseSavePointSQL("2"); got != "RELEASE SAVEPOINT LEVEL2" {
			t.Errorf("%s release: %q", name, got)
		}
		if got := d.RollbackSavePointSQL("2"); got != "ROLLBACK TO SAVEPOINT LEVEL2" {
			t.Errorf("%s rollback: %q", name, got)
		}
	}
}
