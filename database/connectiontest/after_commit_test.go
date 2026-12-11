package connectiontest

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// record returns an AfterCommit callback that appends name to *order.
func record(order *[]string, name string) func(context.Context) error {
	return func(context.Context) error {
		*order = append(*order, name)
		return nil
	}
}

// Ports: Database/ConnectionTest::testAfterCommitCallbackFiredOnCommit, Database/ConnectionTest::testAfterCommitCallbacksFireInRegistrationOrder, Database/ConnectionTest::testAfterCommitExecutesImmediatelyOutsideTransaction
//
// Work that must only happen once the data is durable (a mail, a cache
// purge) is registered inside the transaction and runs after the commit,
// in the order it was registered; outside a transaction there is nothing
// to wait for, so it runs at once.
func TestConnectionAfterCommitRunsAfterCommit(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		var order []string
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if err := c.AfterCommit(ctx, record(&order, "first")); err != nil {
				return err
			}
			if err := c.AfterCommit(ctx, record(&order, "second")); err != nil {
				return err
			}
			if len(order) != 0 {
				t.Errorf("callbacks ran before the commit: %v", order)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(order, []string{"first", "second"}) {
			t.Fatalf("callbacks ran as %v, want [first second]", order)
		}
		order = nil
		if err := c.AfterCommit(ctx, record(&order, "now")); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(order, []string{"now"}) {
			t.Fatalf("outside a transaction: %v, want [now]", order)
		}
		refused := errors.New("refused")
		if err := c.AfterCommit(ctx, func(context.Context) error { return refused }); !errors.Is(err, refused) {
			t.Fatalf("outside a transaction the callback's error is returned; got %v", err)
		}
	})
}

// Ports: Database/ConnectionTest::testAfterCommitCallbackDiscardedOnRollback, Database/ConnectionTest::testAfterCommitCallbacksDiscardedOnNestedRollbackToBeginning
//
// A rolled-back transaction never happened, so its callbacks must not run,
// neither then nor with a later transaction; without save points a failed
// nested transaction rolls the whole one back, callbacks included.
func TestConnectionAfterCommitDiscardedOnRollback(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		var order []string
		refused := errors.New("refused")
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if err := c.AfterCommit(ctx, record(&order, "rolled back")); err != nil {
				return err
			}
			return refused
		})
		if !errors.Is(err, refused) {
			t.Fatalf("err = %v, want refused", err)
		}
		if err := c.Transactional(ctx, func(context.Context) error { return nil }); err != nil {
			t.Fatal(err)
		}
		err = c.Transactional(ctx, func(ctx context.Context) error {
			_ = c.Transactional(ctx, func(ctx context.Context) error {
				if err := c.AfterCommit(ctx, record(&order, "nested")); err != nil {
					return err
				}
				return refused
			})
			return nil
		})
		if !errors.Is(err, database.ErrNestedTransactionRollback) {
			t.Fatalf("err = %v, want ErrNestedTransactionRollback", err)
		}
		if len(order) != 0 {
			t.Fatalf("callbacks of rolled-back transactions ran: %v", order)
		}
	})
}

// Ports: Database/ConnectionTest::testAfterCommitCallbacksFiredAfterNestedCommit, Database/ConnectionTest::testAfterCommitCallbacksSurviveSavepointRollback
//
// Only the outermost commit makes data durable, so callbacks of nested
// transactions wait for it. A callback registered in a save point that
// was rolled back still runs, as in CakePHP: the outer transaction
// committed.
func TestConnectionAfterCommitWaitsForOutermostCommit(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		for _, savePoints := range []bool{false, true} {
			c := dbtest.Open(t, dsn)
			c.EnableSavePoints(savePoints)
			ctx := context.Background()
			var order []string
			err := c.Transactional(ctx, func(ctx context.Context) error {
				if err := c.AfterCommit(ctx, record(&order, "outer")); err != nil {
					return err
				}
				nestedErr := c.Transactional(ctx, func(ctx context.Context) error {
					if err := c.AfterCommit(ctx, record(&order, "inner")); err != nil {
						return err
					}
					if savePoints {
						return errors.New("roll back the save point")
					}
					return nil
				})
				if (nestedErr != nil) != savePoints {
					t.Errorf("save points %v: nested err = %v", savePoints, nestedErr)
				}
				if len(order) != 0 {
					t.Errorf("save points %v: callbacks ran before the outermost commit: %v", savePoints, order)
				}
				return nil
			})
			if err != nil {
				t.Fatalf("save points %v: %v", savePoints, err)
			}
			if !slices.Equal(order, []string{"outer", "inner"}) {
				t.Fatalf("save points %v: callbacks ran as %v, want [outer inner]", savePoints, order)
			}
		}
	})
}

// Ports: Database/ConnectionTest::testAfterCommitCallbackExceptionStopsExecution
//
// A failing callback stops the ones after it and the event. The data is
// committed by then, so the caller gets an error it can tell apart from a
// rollback (ErrAfterCommit) and the row is there.
func TestConnectionAfterCommitErrorStopsTheRest(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "CREATE TABLE t1 (n INTEGER)"); err != nil {
			t.Fatal(err)
		}
		events := 0
		c.EventManager().On(database.EventAfterCommit, event.Func(func(context.Context, *event.Event) error {
			events++
			return nil
		}))
		failed := errors.New("callback failed")
		var order []string
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if _, err := c.Execute(ctx, "INSERT INTO t1 (n) VALUES (1)"); err != nil {
				return err
			}
			_ = c.AfterCommit(ctx, func(context.Context) error { return failed })
			return c.AfterCommit(ctx, record(&order, "second"))
		})
		if !errors.Is(err, failed) || !errors.Is(err, database.ErrAfterCommit) {
			t.Fatalf("err = %v, want the callback's error wrapping ErrAfterCommit", err)
		}
		if len(order) != 0 || events != 0 {
			t.Fatalf("after a failed callback: callbacks %v and %d events ran", order, events)
		}
		if n := dbtest.CountRows(t, ctx, c); n != 1 {
			t.Fatalf("%d rows, want the committed 1", n)
		}
	})
}

// Ports: Database/ConnectionTest::testAfterCommitEventFiresOnOuterCommit, Database/ConnectionTest::testAfterCommitEventNotFiredOnRollback, Database/ConnectionTest::testAfterCommitEventFiresOnceForNestedTransactions, Database/ConnectionTest::testAfterCommitEventSubjectIsConnection, Database/ConnectionTest::testAfterCommitEventFiresAfterCallbacks
//
// Listeners of Connection.afterCommit react to every committed
// transaction of the connection without registering per transaction: once
// per outermost commit, never for a rollback, after the callbacks, with
// the connection as subject.
func TestConnectionAfterCommitEvent(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		var order []string
		var subject any
		c.EventManager().On(database.EventAfterCommit, event.Func(func(_ context.Context, e *event.Event) error {
			order = append(order, "event")
			subject = e.Subject()
			return nil
		}))
		err := c.Transactional(ctx, func(ctx context.Context) error {
			if err := c.Transactional(ctx, func(ctx context.Context) error {
				return c.AfterCommit(ctx, record(&order, "callback"))
			}); err != nil {
				return err
			}
			if len(order) != 0 {
				t.Errorf("event fired before the outermost commit: %v", order)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(order, []string{"callback", "event"}) {
			t.Fatalf("ran as %v, want [callback event]", order)
		}
		if subject != c {
			t.Fatalf("subject = %v, want the connection", subject)
		}
		order = nil
		_ = c.Transactional(ctx, func(context.Context) error { return errors.New("refused") })
		if len(order) != 0 {
			t.Fatalf("event fired for a rollback: %v", order)
		}
	})
}

// Ports: Database/ConnectionTest::testInTransaction, Database/ConnectionTest::testSimpleTransactions, Database/ConnectionTest::testVirtualNestedTransaction, Database/ConnectionTest::testVirtualNestedTransaction3
//
// Statements run through the transaction's context see its writes; a
// rollback undoes them and a commit keeps them, however deeply the
// transactions nest. Only the context inside a transaction reports one.
func TestConnectionTransactionsCommitAndRollBack(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		for _, q := range []string{"CREATE TABLE t1 (n INTEGER)", "INSERT INTO t1 (n) VALUES (1)", "INSERT INTO t1 (n) VALUES (2)"} {
			if _, err := c.Execute(ctx, q); err != nil {
				t.Fatal(err)
			}
		}
		refused := errors.New("refused")
		// Three levels deep; the innermost deletes, and the outermost
		// decides.
		run := func(commit bool) error {
			return c.Transactional(ctx, func(ctx context.Context) error {
				err := c.Transactional(ctx, func(ctx context.Context) error {
					return c.Transactional(ctx, func(ctx context.Context) error {
						if !c.InTransaction(ctx) {
							t.Error("not in a transaction three levels deep")
						}
						if _, err := c.Execute(ctx, "DELETE FROM t1 WHERE n = 1"); err != nil {
							return err
						}
						if n := dbtest.CountRows(t, ctx, c); n != 1 {
							t.Errorf("%d rows inside the transaction, want 1", n)
						}
						return nil
					})
				})
				if err != nil {
					return err
				}
				if !c.InTransaction(ctx) {
					t.Error("a nested commit ended the transaction")
				}
				if commit {
					return nil
				}
				return refused
			})
		}
		if err := run(false); !errors.Is(err, refused) {
			t.Fatalf("rollback: err = %v", err)
		}
		if c.InTransaction(ctx) {
			t.Fatal("the outer context reports a transaction")
		}
		if n := dbtest.CountRows(t, ctx, c); n != 2 {
			t.Fatalf("%d rows after the rollback, want 2", n)
		}
		if err := run(true); err != nil {
			t.Fatal(err)
		}
		if n := dbtest.CountRows(t, ctx, c); n != 1 {
			t.Fatalf("%d rows after the commit, want 1", n)
		}
	})
}
