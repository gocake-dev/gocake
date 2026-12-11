package migrations_test

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

type slowCreateWidgets struct {
	migrations.BaseMigration
	runs          *atomic.Int64
	active        *atomic.Int64
	maxConcurrent *atomic.Int64
	hold          time.Duration
	started       chan struct{}
	startOnce     *sync.Once
}

func (m *slowCreateWidgets) Change(ctx context.Context) error {
	cur := m.active.Add(1)
	defer m.active.Add(-1)
	for {
		prev := m.maxConcurrent.Load()
		if cur <= prev || m.maxConcurrent.CompareAndSwap(prev, cur) {
			break
		}
	}
	if m.startOnce != nil && m.started != nil {
		m.startOnce.Do(func() { close(m.started) })
	}
	time.Sleep(m.hold)
	m.runs.Add(1)
	return m.Table("widgets", nil).
		AddColumn("name", migrations.TypeString, migrations.Options{"limit": 50, "null": false}).
		Create(ctx)
}

type failingMigration struct {
	migrations.BaseMigration
	shouldFail *atomic.Bool
}

func (m *failingMigration) Change(ctx context.Context) error {
	if m.shouldFail.Load() {
		return errors.New("intentional migration failure")
	}
	return m.Table("recovered_items", nil).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 50, "null": false}).
		Create(ctx)
}

func lockTestDSN(t *testing.T, kind, dsn string) string {
	t.Helper()
	if kind == "sqlite" {
		return "sqlite:///" + filepath.Join(t.TempDir(), "concurrent_migrations.sqlite")
	}
	return dsn
}

func newTestIO() *console.ConsoleIo {
	var out, errBuf bytes.Buffer
	return console.NewConsoleIo(console.NewConsoleOutput(&out), console.NewConsoleOutput(&errBuf), nil)
}

func openLockConn(t *testing.T, name, dsn string) *database.Connection {
	t.Helper()
	conn, err := database.Open(name, dsn)
	if err != nil {
		t.Fatalf("database.Open(%s): %v", name, err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func TestMigrationConcurrentSerialization(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, rawDSN string) {
		dsn := lockTestDSN(t, kind, rawDSN)
		ctx := context.Background()

		conn1 := openLockConn(t, "mig_lock_1_"+kind, dsn)
		conn2 := openLockConn(t, "mig_lock_2_"+kind, dsn)

		var runs, active, maxConcurrent atomic.Int64
		var startOnce sync.Once
		started := make(chan struct{})

		makeSource := func() *migrations.Source {
			return migrations.NewSource().Add(20260101000001, &slowCreateWidgets{
				runs:          &runs,
				active:        &active,
				maxConcurrent: &maxConcurrent,
				hold:          150 * time.Millisecond,
				started:       started,
				startOnce:     &startOnce,
			})
		}

		// Two independent adapters/managers racing from a cold empty database
		// (both Connect and Migrate must serialize cleanly).
		errCh := make(chan error, 2)
		var wg sync.WaitGroup
		wg.Add(2)

		runOne := func(conn *database.Connection) {
			defer wg.Done()
			adapter, err := migrations.NewAdapter(conn, "")
			if err != nil {
				errCh <- err
				return
			}
			if err := adapter.Connect(ctx); err != nil {
				errCh <- err
				return
			}
			mgr := migrations.NewManager(adapter, makeSource(), newTestIO())
			errCh <- mgr.Migrate(ctx, migrations.MigrateOptions{})
		}

		go runOne(conn1)
		// Wait until the first migration has actually entered Change (or a short bound)
		// so the second runner genuinely contends on the held database lock.
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: first migration did not start in time", kind)
		}
		go runOne(conn2)

		wg.Wait()
		close(errCh)
		for err := range errCh {
			if err != nil {
				t.Fatalf("%s: concurrent Migrate failed: %v", kind, err)
			}
		}

		if got := maxConcurrent.Load(); got != 1 {
			t.Errorf("%s: maxConcurrent = %d, want 1 (runs overlapped!)", kind, got)
		}
		if got := runs.Load(); got != 1 {
			t.Errorf("%s: migration ran %d times, want 1", kind, got)
		}

		// Verify phinxlog has exactly 1 row and the widgets table exists.
		adapter, err := migrations.NewAdapter(conn1, "")
		if err != nil {
			t.Fatal(err)
		}
		log, err := adapter.VersionLog(ctx)
		if err != nil {
			t.Fatalf("%s: VersionLog: %v", kind, err)
		}
		if len(log) != 1 || log[0].Version != 20260101000001 {
			t.Fatalf("%s: VersionLog = %+v, want [20260101000001]", kind, log)
		}
		hasWidgets, err := adapter.HasTable(ctx, "widgets")
		if err != nil || !hasWidgets {
			t.Fatalf("%s: HasTable(widgets) = %v, %v", kind, hasWidgets, err)
		}
	})
}

func TestMigrationLockReleasedOnFailureAndCancel(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, rawDSN string) {
		dsn := lockTestDSN(t, kind, rawDSN)
		ctx := context.Background()

		conn1 := openLockConn(t, "mig_fail_1_"+kind, dsn)
		conn2 := openLockConn(t, "mig_fail_2_"+kind, dsn)

		a1, err := migrations.NewAdapter(conn1, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := a1.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		a2, err := migrations.NewAdapter(conn2, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := a2.Connect(ctx); err != nil {
			t.Fatal(err)
		}

		// 1. A failing migration must release its lock in defer so the next run succeeds immediately.
		var shouldFail atomic.Bool
		shouldFail.Store(true)
		src1 := migrations.NewSource().Add(20260102000001, &failingMigration{shouldFail: &shouldFail})
		if err := migrations.NewManager(a1, src1, newTestIO()).Migrate(ctx, migrations.MigrateOptions{}); err == nil {
			t.Fatalf("%s: expected failing migration error", kind)
		}

		shouldFail.Store(false)
		src2 := migrations.NewSource().Add(20260102000001, &failingMigration{shouldFail: &shouldFail})
		retryCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if err := migrations.NewManager(a2, src2, newTestIO()).Migrate(retryCtx, migrations.MigrateOptions{}); err != nil {
			t.Fatalf("%s: second run after failure failed (lock leaked?): %v", kind, err)
		}

		// 2. A waiter whose context expires while another run holds the lock returns context error cleanly.
		var runs, active, maxConcurrent atomic.Int64
		var startOnce sync.Once
		started := make(chan struct{})
		holdSrc := migrations.NewSource().Add(20260102000002, &slowCreateWidgets{
			runs:          &runs,
			active:        &active,
			maxConcurrent: &maxConcurrent,
			hold:          300 * time.Millisecond,
			started:       started,
			startOnce:     &startOnce,
		})
		done := make(chan error, 1)
		go func() {
			done <- migrations.NewManager(a1, holdSrc, newTestIO()).Migrate(ctx, migrations.MigrateOptions{})
		}()
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: holder did not start", kind)
		}

		shortCtx, shortCancel := context.WithTimeout(ctx, 60*time.Millisecond)
		defer shortCancel()
		waitErr := migrations.NewManager(a2, holdSrc, newTestIO()).Migrate(shortCtx, migrations.MigrateOptions{})
		if waitErr == nil {
			t.Errorf("%s: waiter with 60ms timeout succeeded while lock was held for 300ms", kind)
		}
		if holderErr := <-done; holderErr != nil {
			t.Fatalf("%s: holder failed: %v", kind, holderErr)
		}
	})
}
