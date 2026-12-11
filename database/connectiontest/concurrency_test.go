package connectiontest

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Two transactions that each read before they write must both commit when
// they run side by side, as two requests saving an article do (the save
// looks up tags and slugs, then inserts). On SQLite a deferred transaction
// that has read cannot take the write lock while another reader holds it,
// and SQLite fails it at once instead of waiting, so the driver begins
// transactions IMMEDIATE: the second one waits at BEGIN for the first.
func TestConcurrentReadThenWriteTransactionsBothCommit(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		if _, err := c.Execute(ctx, "CREATE TABLE t1 (n INTEGER)"); err != nil {
			t.Fatal(err)
		}
		readOnce := func(ctx context.Context) error {
			_, err := c.Execute(ctx, "SELECT COUNT(*) FROM t1")
			return err
		}
		aRead := make(chan struct{})
		bRead := make(chan struct{})
		errs := make([]error, 2)
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			errs[0] = c.Transactional(ctx, func(ctx context.Context) error {
				if err := readOnce(ctx); err != nil {
					return err
				}
				close(aRead)
				// Give the other transaction the chance to read too; where
				// it waits at BEGIN instead, go on after a while.
				select {
				case <-bRead:
				case <-time.After(300 * time.Millisecond):
				}
				_, err := c.Execute(ctx, "INSERT INTO t1 (n) VALUES (?)", 1)
				return err
			})
		}()
		go func() {
			defer wg.Done()
			<-aRead
			errs[1] = c.Transactional(ctx, func(ctx context.Context) error {
				if err := readOnce(ctx); err != nil {
					return err
				}
				close(bRead)
				_, err := c.Execute(ctx, "INSERT INTO t1 (n) VALUES (?)", 2)
				return err
			})
		}()
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Fatalf("transaction %d: %v", i+1, err)
			}
		}
		if n := dbtest.CountRows(t, ctx, c); n != 2 {
			t.Fatalf("%d rows committed, want 2", n)
		}
	})
}
