package jobs_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/migrations"
)

type testEmailPayload struct {
	To      string `json:"to"`
	Subject string `json:"subject"`
	Index   int    `json:"index"`
}

func openJobsDB(t *testing.T, dsn string) *database.Connection {
	t.Helper()
	conn := dbtest.Open(t, dsn)
	if err := jobs.EnsureSchema(context.Background(), conn); err != nil {
		t.Fatalf("EnsureSchema: %v", err)
	}
	return conn
}

func assertPanics(t *testing.T, name string, fn func()) {
	t.Helper()
	defer func() {
		if r := recover(); r == nil {
			t.Fatalf("%s: expected panic, got none", name)
		}
	}()
	fn()
}

func TestRegistryValidationAndLookup(t *testing.T) {
	reg := jobs.NewRegistry()
	if reg.Has("email.send") {
		t.Fatal("expected empty registry not to have email.send")
	}
	if kinds := reg.Kinds(); len(kinds) != 0 {
		t.Fatalf("expected no kinds, got %v", kinds)
	}

	assertPanics(t, "nil registry", func() {
		jobs.Register(nil, "a", func(context.Context, testEmailPayload) error { return nil })
	})
	assertPanics(t, "empty kind", func() {
		jobs.Register(reg, "", func(context.Context, testEmailPayload) error { return nil })
	})
	assertPanics(t, "nil handler", func() {
		var fn func(context.Context, testEmailPayload) error
		jobs.Register(reg, "email.send", fn)
	})

	jobs.Register(reg, "z.job", func(context.Context, string) error { return nil })
	jobs.Register(reg, "a.job", func(context.Context, int) error { return nil })
	assertPanics(t, "duplicate kind", func() {
		jobs.Register(reg, "a.job", func(context.Context, int) error { return nil })
	})

	if !reg.Has("a.job") || !reg.Has("z.job") || reg.Has("missing") {
		t.Fatalf("unexpected Has results: a=%v z=%v missing=%v", reg.Has("a.job"), reg.Has("z.job"), reg.Has("missing"))
	}
	wantKinds := []string{"a.job", "z.job"}
	gotKinds := reg.Kinds()
	if len(gotKinds) != 2 || gotKinds[0] != wantKinds[0] || gotKinds[1] != wantKinds[1] {
		t.Fatalf("Kinds() = %v, want %v", gotKinds, wantKinds)
	}
}

func TestMigrationsUpRollbackAndEnsureSchema(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := dbtest.Open(t, dsn)

		migs := jobs.Migrations()
		if len(migs) != 2 {
			t.Fatalf("len(Migrations()) = %d, want 2", len(migs))
		}
		src := jobs.MigrationSource()
		adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
		if err != nil {
			t.Fatal(err)
		}
		if err := adapter.Connect(ctx); err != nil {
			t.Fatal(err)
		}

		out := consoletest.NewStubOutput()
		io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
		mgr := migrations.NewManager(adapter, src, io)
		if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
			t.Fatalf("Migrate up: %v", err)
		}
		for _, tbl := range []string{jobs.DefaultTable, jobs.DefaultCronLocksTable} {
			has, err := adapter.HasTable(ctx, tbl)
			if err != nil || !has {
				t.Fatalf("HasTable(%q) after migrate = %v, %v; want true", tbl, has, err)
			}
		}

		// Idempotent EnsureSchema succeeds when tables already exist.
		if err := jobs.EnsureSchema(ctx, conn); err != nil {
			t.Fatalf("EnsureSchema existing tables: %v", err)
		}

		// Reversible Change migrations roll back cleanly.
		if err := mgr.Rollback(ctx, "0", false, true, false); err != nil {
			t.Fatalf("Rollback: %v", err)
		}
		for _, tbl := range []string{jobs.DefaultTable, jobs.DefaultCronLocksTable} {
			has, err := adapter.HasTable(ctx, tbl)
			if err != nil || has {
				t.Fatalf("HasTable(%q) after rollback = %v, %v; want false", tbl, has, err)
			}
		}

		// EnsureSchema creates both tables cleanly when absent.
		if err := jobs.EnsureSchema(ctx, conn); err != nil {
			t.Fatalf("EnsureSchema fresh: %v", err)
		}
		for _, tbl := range []string{jobs.DefaultTable, jobs.DefaultCronLocksTable} {
			has, err := adapter.HasTable(ctx, tbl)
			if err != nil || !has {
				t.Fatalf("HasTable(%q) after EnsureSchema = %v, %v; want true", tbl, has, err)
			}
		}
	})
}

func TestEnqueueAndProcessOnePriorityAndDelay(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)

		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		var mu sync.Mutex
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			mu.Lock()
			defer mu.Unlock()
			now = now.Add(d)
		}

		var order []string
		reg := jobs.NewRegistry()
		jobs.Register(reg, "email.send", func(_ context.Context, p testEmailPayload) error {
			order = append(order, p.To)
			return nil
		})

		q := jobs.NewQueue(conn, jobs.WithClock(clock))
		w := jobs.NewWorker(conn, reg, jobs.WithWorkerClock(clock))

		idLow, err := q.Enqueue(ctx, "email.send", testEmailPayload{To: "low"}, jobs.WithPriority(1))
		if err != nil {
			t.Fatal(err)
		}
		idHigh, err := q.Enqueue(ctx, "email.send", testEmailPayload{To: "high"}, jobs.WithPriority(10))
		if err != nil {
			t.Fatal(err)
		}
		idDelayed, err := q.Enqueue(ctx, "email.send", testEmailPayload{To: "delayed"}, jobs.WithPriority(100), jobs.WithDelay(30*time.Second))
		if err != nil {
			t.Fatal(err)
		}
		idOtherQ, err := q.Enqueue(ctx, "email.send", testEmailPayload{To: "other"}, jobs.WithQueue("billing"))
		if err != nil {
			t.Fatal(err)
		}

		// First ProcessOne claims highest-priority ready job ("high"), skipping delayed and other queue.
		ok, err := w.ProcessOne(ctx)
		if err != nil || !ok {
			t.Fatalf("ProcessOne #1 = %v, %v; want true, nil", ok, err)
		}
		// Second ProcessOne claims "low".
		ok, err = w.ProcessOne(ctx)
		if err != nil || !ok {
			t.Fatalf("ProcessOne #2 = %v, %v; want true, nil", ok, err)
		}
		// Third ProcessOne sees no ready jobs yet because "delayed" is in the future.
		ok, err = w.ProcessOne(ctx)
		if err != nil || ok {
			t.Fatalf("ProcessOne #3 = %v, %v; want false, nil", ok, err)
		}

		// Advance past delay and ProcessAll.
		advance(31 * time.Second)
		n, err := w.ProcessAll(ctx)
		if err != nil || n != 1 {
			t.Fatalf("ProcessAll = %d, %v; want 1, nil", n, err)
		}

		wantOrder := []string{"high", "low", "delayed"}
		if fmt.Sprint(order) != fmt.Sprint(wantOrder) {
			t.Fatalf("execution order = %v, want %v", order, wantOrder)
		}

		for _, id := range []int64{idLow, idHigh, idDelayed} {
			job, err := q.Get(ctx, id)
			if err != nil {
				t.Fatalf("Get(%d): %v", id, err)
			}
			if job.State != jobs.StateCompleted || job.Attempt != 1 || job.LockedAt != nil || job.LockedBy != "" {
				t.Fatalf("job %d unexpected state: %+v", id, job)
			}
		}

		otherJob, err := q.Get(ctx, idOtherQ)
		if err != nil {
			t.Fatal(err)
		}
		if otherJob.State != jobs.StatePending {
			t.Fatalf("other queue job state = %q, want pending", otherJob.State)
		}
	})
}

func TestTransactionalEnqueueAndRollback(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)
		q := jobs.NewQueue(conn)

		// 1. Connection.Transactional rollback must roll back Enqueue(txCtx, ...).
		var rolledBackID int64
		sentinel := errors.New("abort business tx")
		err := conn.Transactional(ctx, func(txCtx context.Context) error {
			var enqErr error
			rolledBackID, enqErr = q.Enqueue(txCtx, "tx.test", map[string]string{"v": "rolled-back"})
			if enqErr != nil {
				return enqErr
			}
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("Transactional err = %v, want sentinel", err)
		}
		if _, err := q.Get(ctx, rolledBackID); !errors.Is(err, jobs.ErrJobNotFound) {
			t.Fatalf("expected rolled-back job %d not to exist, got err=%v", rolledBackID, err)
		}

		// 2. Connection.Transactional commit persists job, and duplicate UniqueKey does not poison outer tx.
		var committedID int64
		err = conn.Transactional(ctx, func(txCtx context.Context) error {
			var enqErr error
			committedID, enqErr = q.Enqueue(txCtx, "tx.test", map[string]string{"v": "ok"}, jobs.WithUniqueKey("tx-uq-1"))
			if enqErr != nil {
				return enqErr
			}
			dupID, dupErr := q.Enqueue(txCtx, "tx.test", map[string]string{"v": "dup"}, jobs.WithUniqueKey("tx-uq-1"))
			if !errors.Is(dupErr, jobs.ErrDuplicateJob) || dupID != committedID {
				return fmt.Errorf("expected ErrDuplicateJob with id=%d, got id=%d err=%w", committedID, dupID, dupErr)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("Transactional commit with handled duplicate failed: %v", err)
		}
		if job, err := q.Get(ctx, committedID); err != nil || job.State != jobs.StatePending {
			t.Fatalf("committed job = %+v, err=%v", job, err)
		}

		// 3. Explicit *sql.Tx EnqueueTx rollback vs commit.
		connector, err := conn.Driver().Connector()
		if err != nil {
			t.Fatal(err)
		}
		rawDB := sql.OpenDB(connector)
		t.Cleanup(func() { _ = rawDB.Close() })

		tx1, err := rawDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		txRolledBackID, err := q.EnqueueTx(ctx, tx1, "tx.raw", "rollback")
		if err != nil {
			_ = tx1.Rollback()
			t.Fatal(err)
		}
		if err := tx1.Rollback(); err != nil {
			t.Fatal(err)
		}
		if _, err := q.Get(ctx, txRolledBackID); !errors.Is(err, jobs.ErrJobNotFound) {
			t.Fatalf("expected EnqueueTx rolled-back job %d not to exist, got err=%v", txRolledBackID, err)
		}

		tx2, err := rawDB.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		txCommittedID, err := q.EnqueueTx(ctx, tx2, "tx.raw", "commit")
		if err != nil {
			_ = tx2.Rollback()
			t.Fatal(err)
		}
		if err := tx2.Commit(); err != nil {
			t.Fatal(err)
		}
		if job, err := q.Get(ctx, txCommittedID); err != nil || job.State != jobs.StatePending {
			t.Fatalf("EnqueueTx committed job = %+v, err=%v", job, err)
		}
	})
}

func TestRetryExponentialBackoffAndDeadLetter(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)

		var mu sync.Mutex
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time {
			mu.Lock()
			defer mu.Unlock()
			return now
		}
		setNow := func(tm time.Time) {
			mu.Lock()
			defer mu.Unlock()
			now = tm
		}

		attempts := 0
		reg := jobs.NewRegistry()
		jobs.Register(reg, "flaky", func(context.Context, any) error {
			attempts++
			return fmt.Errorf("transient failure #%d", attempts)
		})

		q := jobs.NewQueue(conn, jobs.WithClock(clock))
		w := jobs.NewWorker(conn, reg,
			jobs.WithWorkerClock(clock),
			jobs.WithBaseBackoff(10*time.Second),
			jobs.WithMaxBackoff(15*time.Second),
			jobs.WithBackoffJitter(0.2),
		)

		id, err := q.Enqueue(ctx, "flaky", nil, jobs.WithMaxAttempts(3))
		if err != nil {
			t.Fatal(err)
		}

		// Attempt 1 fails -> backoff in [10s, 12s].
		if ok, err := w.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("attempt 1 ProcessOne = %v, %v", ok, err)
		}
		job, err := q.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if job.State != jobs.StateRetryable || job.Attempt != 1 {
			t.Fatalf("after attempt 1: state=%q attempt=%d", job.State, job.Attempt)
		}
		delay1 := job.RunAt.Sub(now)
		if delay1 < 10*time.Second || delay1 > 12*time.Second {
			t.Fatalf("attempt 1 backoff = %s, want in [10s, 12s]", delay1)
		}
		if job.LastError != "transient failure #1" {
			t.Fatalf("last_error = %q", job.LastError)
		}

		// Before run_at, worker does not claim it.
		setNow(job.RunAt.Add(-time.Millisecond))
		if ok, err := w.ProcessOne(ctx); err != nil || ok {
			t.Fatalf("expected no claim before run_at, got %v, %v", ok, err)
		}

		// Attempt 2 fails -> 10*2^1 = 20s, capped at MaxBackoff=15s.
		setNow(job.RunAt)
		if ok, err := w.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("attempt 2 ProcessOne = %v, %v", ok, err)
		}
		job, err = q.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if job.State != jobs.StateRetryable || job.Attempt != 2 {
			t.Fatalf("after attempt 2: state=%q attempt=%d", job.State, job.Attempt)
		}
		delay2 := job.RunAt.Sub(clock())
		if delay2 != 15*time.Second {
			t.Fatalf("attempt 2 capped backoff = %s, want 15s", delay2)
		}

		// Attempt 3 fails -> exhausted (attempt == max_attempts == 3) -> state = 'dead'.
		setNow(job.RunAt)
		if ok, err := w.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("attempt 3 ProcessOne = %v, %v", ok, err)
		}
		job, err = q.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if job.State != jobs.StateDead || job.Attempt != 3 {
			t.Fatalf("after attempt 3: state=%q attempt=%d, want dead / 3", job.State, job.Attempt)
		}
		if job.LastError != "transient failure #3" {
			t.Fatalf("last_error = %q", job.LastError)
		}
	})
}

func TestDiscardMovesStraightToDead(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)

		reg := jobs.NewRegistry()
		calls := 0
		jobs.Register(reg, "perm", func(context.Context, any) error {
			calls++
			return jobs.Discard(errors.New("invalid account"))
		})

		q := jobs.NewQueue(conn)
		w := jobs.NewWorker(conn, reg, jobs.WithBaseBackoff(0), jobs.WithBackoffJitter(0))

		id, err := q.Enqueue(ctx, "perm", nil, jobs.WithMaxAttempts(5))
		if err != nil {
			t.Fatal(err)
		}
		unknownID, err := q.Enqueue(ctx, "unregistered.kind", nil, jobs.WithMaxAttempts(5))
		if err != nil {
			t.Fatal(err)
		}

		n, err := w.ProcessAll(ctx)
		if err != nil || n != 2 {
			t.Fatalf("ProcessAll = %d, %v; want 2, nil", n, err)
		}
		if calls != 1 {
			t.Fatalf("calls = %d, want 1 (no retry after Discard)", calls)
		}

		job, err := q.Get(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if job.State != jobs.StateDead || job.Attempt != 1 {
			t.Fatalf("discarded job = %+v, want dead / attempt 1", job)
		}
		if job.LastError == "" {
			t.Fatal("expected non-empty last_error on discarded job")
		}

		unk, err := q.Get(ctx, unknownID)
		if err != nil {
			t.Fatal(err)
		}
		if unk.State != jobs.StateDead || unk.Attempt != 1 {
			t.Fatalf("unknown-kind job = %+v, want dead / attempt 1", unk)
		}
	})
}

func TestUniqueKeyDeduplication(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)

		shouldFail := true
		reg := jobs.NewRegistry()
		jobs.Register(reg, "sync.user", func(context.Context, any) error {
			if shouldFail {
				return errors.New("temporary")
			}
			return nil
		})

		q := jobs.NewQueue(conn)
		w := jobs.NewWorker(conn, reg, jobs.WithBaseBackoff(0), jobs.WithBackoffJitter(0))

		// Pending state deduplicates.
		id1, err := q.Enqueue(ctx, "sync.user", nil, jobs.WithUniqueKey("user:42"), jobs.WithMaxAttempts(3))
		if err != nil {
			t.Fatal(err)
		}
		dupID, err := q.Enqueue(ctx, "sync.user", nil, jobs.WithUniqueKey("user:42"))
		if !errors.Is(err, jobs.ErrDuplicateJob) || dupID != id1 {
			t.Fatalf("pending dup = (%d, %v), want (%d, ErrDuplicateJob)", dupID, err, id1)
		}

		// Retryable state deduplicates.
		if ok, err := w.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("ProcessOne retryable = %v, %v", ok, err)
		}
		job, err := q.Get(ctx, id1)
		if err != nil || job.State != jobs.StateRetryable {
			t.Fatalf("job state = %v, %v; want retryable", job, err)
		}
		dupID, err = q.Enqueue(ctx, "sync.user", nil, jobs.WithUniqueKey("user:42"))
		if !errors.Is(err, jobs.ErrDuplicateJob) || dupID != id1 {
			t.Fatalf("retryable dup = (%d, %v), want (%d, ErrDuplicateJob)", dupID, err, id1)
		}

		// Completed state allows re-enqueue with the same unique_key.
		shouldFail = false
		if ok, err := w.ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("ProcessOne complete = %v, %v", ok, err)
		}
		id2, err := q.Enqueue(ctx, "sync.user", nil, jobs.WithUniqueKey("user:42"))
		if err != nil || id2 == id1 {
			t.Fatalf("re-enqueue after completed = (%d, %v), want new ID", id2, err)
		}

		// Running state deduplicates while in-flight.
		inFlightStarted := make(chan struct{})
		inFlightRelease := make(chan struct{})
		regRun := jobs.NewRegistry()
		jobs.Register(regRun, "inflight", func(context.Context, any) error {
			close(inFlightStarted)
			<-inFlightRelease
			return nil
		})
		inFlightID, err := q.Enqueue(ctx, "inflight", nil, jobs.WithUniqueKey("inflight:1"), jobs.WithQueue("uq-run"))
		if err != nil {
			t.Fatal(err)
		}
		wRun := jobs.NewWorker(conn, regRun, jobs.WithWorkerQueue("uq-run"))
		procDone := make(chan error, 1)
		go func() {
			_, procErr := wRun.ProcessOne(ctx)
			procDone <- procErr
		}()
		<-inFlightStarted
		dupRunID, dupRunErr := q.Enqueue(ctx, "inflight", nil, jobs.WithUniqueKey("inflight:1"), jobs.WithQueue("uq-run"))
		close(inFlightRelease)
		if procErr := <-procDone; procErr != nil {
			t.Fatal(procErr)
		}
		if !errors.Is(dupRunErr, jobs.ErrDuplicateJob) || dupRunID != inFlightID {
			t.Fatalf("running dup = (%d, %v), want (%d, ErrDuplicateJob)", dupRunID, dupRunErr, inFlightID)
		}

		// Dead state allows re-enqueue with the same unique_key.
		regDead := jobs.NewRegistry()
		jobs.Register(regDead, "die", func(context.Context, any) error {
			return jobs.Discard(nil)
		})
		deadID, err := q.Enqueue(ctx, "die", nil, jobs.WithUniqueKey("dead:1"), jobs.WithQueue("uq-dead"))
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := jobs.NewWorker(conn, regDead, jobs.WithWorkerQueue("uq-dead")).ProcessOne(ctx); err != nil || !ok {
			t.Fatalf("ProcessOne dead = %v, %v", ok, err)
		}
		if deadJob, err := q.Get(ctx, deadID); err != nil || deadJob.State != jobs.StateDead {
			t.Fatalf("dead job = %+v, err=%v", deadJob, err)
		}
		reID, err := q.Enqueue(ctx, "die", nil, jobs.WithUniqueKey("dead:1"), jobs.WithQueue("uq-dead"))
		if err != nil || reID == deadID {
			t.Fatalf("re-enqueue after dead = (%d, %v), want new ID", reID, err)
		}

		// Concurrent Enqueue race with the same unique_key: exactly 1 succeeds.
		const callers = 10
		var wg sync.WaitGroup
		var okCount atomic.Int32
		var dupCount atomic.Int32
		var winnerID atomic.Int64
		errs := make(chan error, callers)

		start := make(chan struct{})
		for range callers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				id, enqErr := q.Enqueue(ctx, "sync.user", nil, jobs.WithUniqueKey("concurrent:key"))
				if enqErr == nil {
					okCount.Add(1)
					winnerID.Store(id)
					return
				}
				if errors.Is(enqErr, jobs.ErrDuplicateJob) && id > 0 {
					dupCount.Add(1)
					return
				}
				errs <- fmt.Errorf("unexpected enqueue result (%d, %w)", id, enqErr)
			}()
		}
		close(start)
		wg.Wait()
		close(errs)
		for e := range errs {
			t.Fatal(e)
		}
		if okCount.Load() != 1 || dupCount.Load() != callers-1 || winnerID.Load() == 0 {
			t.Fatalf("concurrent unique enqueue: ok=%d dup=%d winner=%d", okCount.Load(), dupCount.Load(), winnerID.Load())
		}
	})
}

func TestReapStale(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)

		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }

		var ran []int64
		reg := jobs.NewRegistry()
		jobs.Register(reg, "task", func(_ context.Context, id int) error {
			ran = append(ran, int64(id))
			return nil
		})

		q := jobs.NewQueue(conn, jobs.WithClock(clock))
		w := jobs.NewWorker(conn, reg,
			jobs.WithWorkerClock(clock),
			jobs.WithVisibilityTimeout(5*time.Minute),
		)

		retryableID, err := q.Enqueue(ctx, "task", 1, jobs.WithMaxAttempts(3))
		if err != nil {
			t.Fatal(err)
		}
		exhaustedID, err := q.Enqueue(ctx, "task", 2, jobs.WithMaxAttempts(2))
		if err != nil {
			t.Fatal(err)
		}
		freshID, err := q.Enqueue(ctx, "task", 3, jobs.WithMaxAttempts(3))
		if err != nil {
			t.Fatal(err)
		}

		// Simulate jobs stuck in 'running' with old/fresh locked_at.
		staleAt := now.Add(-10 * time.Minute).Format("2006-01-02 15:04:05.000000")
		freshAt := now.Add(-1 * time.Minute).Format("2006-01-02 15:04:05.000000")
		qi := conn.QuoteIdentifier
		upd := fmt.Sprintf("UPDATE %s SET %s = ?, %s = ?, %s = ?, %s = ? WHERE %s = ?",
			qi(jobs.DefaultTable), qi("state"), qi("attempt"), qi("locked_at"), qi("locked_by"), qi("id"))
		if _, err := conn.Execute(ctx, upd, jobs.StateRunning, 1, staleAt, "dead-worker", retryableID); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Execute(ctx, upd, jobs.StateRunning, 2, staleAt, "dead-worker", exhaustedID); err != nil {
			t.Fatal(err)
		}
		if _, err := conn.Execute(ctx, upd, jobs.StateRunning, 1, freshAt, "live-worker", freshID); err != nil {
			t.Fatal(err)
		}

		reaped, err := w.ReapStale(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if reaped != 2 {
			t.Fatalf("reaped = %d, want 2", reaped)
		}

		jRetry, err := q.Get(ctx, retryableID)
		if err != nil {
			t.Fatal(err)
		}
		if jRetry.State != jobs.StateRetryable || jRetry.LockedAt != nil || jRetry.LockedBy != "" {
			t.Fatalf("reaped retryable job = %+v", jRetry)
		}

		jDead, err := q.Get(ctx, exhaustedID)
		if err != nil {
			t.Fatal(err)
		}
		if jDead.State != jobs.StateDead || jDead.LockedAt != nil || jDead.LockedBy != "" {
			t.Fatalf("reaped exhausted job = %+v", jDead)
		}

		jFresh, err := q.Get(ctx, freshID)
		if err != nil {
			t.Fatal(err)
		}
		if jFresh.State != jobs.StateRunning || jFresh.LockedBy != "live-worker" {
			t.Fatalf("fresh job modified unexpectedly = %+v", jFresh)
		}

		// Reaped retryable job can now be claimed and completed.
		n, err := w.ProcessAll(ctx)
		if err != nil || n != 1 {
			t.Fatalf("ProcessAll after reap = %d, %v; want 1, nil", n, err)
		}
		if len(ran) != 1 || ran[0] != 1 {
			t.Fatalf("ran = %v, want [1]", ran)
		}
	})
}

func TestWorkerRunGracefulShutdownAndTimeout(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)
		q := jobs.NewQueue(conn)

		// 1. Graceful drain completes in-flight job and stops claiming new ones.
		started := make(chan struct{}, 1)
		release := make(chan struct{})
		reg := jobs.NewRegistry()
		jobs.Register(reg, "slow", func(_ context.Context, _ int) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			return nil
		})

		firstID, err := q.Enqueue(ctx, "slow", 1)
		if err != nil {
			t.Fatal(err)
		}

		w := jobs.NewWorker(conn, reg,
			jobs.WithConcurrency(1),
			jobs.WithPollInterval(10*time.Millisecond),
			jobs.WithShutdownTimeout(2*time.Second),
		)

		runCtx, cancelRun := context.WithCancel(ctx)
		runDone := make(chan error, 1)
		go func() {
			runDone <- w.Run(runCtx)
		}()

		select {
		case <-started:
		case <-time.After(5 * time.Second):
			cancelRun()
			t.Fatal("timed out waiting for job to start")
		}

		cancelRun()
		// Enqueue another job after cancellation; worker must NOT claim it.
		unclaimedID, err := q.Enqueue(ctx, "slow", 2)
		if err != nil {
			t.Fatal(err)
		}
		time.Sleep(30 * time.Millisecond)
		close(release)

		if err := <-runDone; err != nil {
			t.Fatalf("Run graceful shutdown err = %v, want nil", err)
		}

		firstJob, err := q.Get(ctx, firstID)
		if err != nil {
			t.Fatal(err)
		}
		if firstJob.State != jobs.StateCompleted {
			t.Fatalf("in-flight job state = %q, want completed", firstJob.State)
		}
		unclaimedJob, err := q.Get(ctx, unclaimedID)
		if err != nil {
			t.Fatal(err)
		}
		if unclaimedJob.State != jobs.StatePending {
			t.Fatalf("post-cancel job state = %q, want pending", unclaimedJob.State)
		}

		// 2. ShutdownTimeout cancels stuck jobs and returns DeadlineExceeded.
		reg2 := jobs.NewRegistry()
		stuckStarted := make(chan struct{}, 1)
		stuckExited := make(chan struct{})
		jobs.Register(reg2, "stuck", func(jobCtx context.Context, _ int) error {
			select {
			case stuckStarted <- struct{}{}:
			default:
			}
			<-jobCtx.Done()
			close(stuckExited)
			return jobCtx.Err()
		})
		if _, err := q.Enqueue(ctx, "stuck", 1, jobs.WithQueue("timeout-q")); err != nil {
			t.Fatal(err)
		}
		w2 := jobs.NewWorker(conn, reg2,
			jobs.WithWorkerQueue("timeout-q"),
			jobs.WithConcurrency(1),
			jobs.WithPollInterval(10*time.Millisecond),
			jobs.WithShutdownTimeout(50*time.Millisecond),
		)
		runCtx2, cancel2 := context.WithCancel(ctx)
		runDone2 := make(chan error, 1)
		go func() {
			runDone2 <- w2.Run(runCtx2)
		}()

		select {
		case <-stuckStarted:
		case <-time.After(5 * time.Second):
			cancel2()
			t.Fatal("timed out waiting for stuck job to start")
		}
		cancel2()
		if err := <-runDone2; !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Run timeout err = %v, want DeadlineExceeded", err)
		}
		select {
		case <-stuckExited:
		case <-time.After(2 * time.Second):
			t.Fatal("stuck handler did not see context cancellation after ShutdownTimeout")
		}
	})
}

func TestConcurrentMultiWorkerClaimExactlyOnce(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)
		q := jobs.NewQueue(conn)

		const totalJobs = 30
		const numWorkers = 4

		var mu sync.Mutex
		counts := make([]int, totalJobs)
		var completed atomic.Int32
		allDone := make(chan struct{})

		reg := jobs.NewRegistry()
		jobs.Register(reg, "work.item", func(_ context.Context, idx int) error {
			// Small sleep increases overlap across concurrent workers.
			time.Sleep(2 * time.Millisecond)
			mu.Lock()
			counts[idx]++
			mu.Unlock()
			if completed.Add(1) == totalJobs {
				close(allDone)
			}
			return nil
		})

		jobIDs := make([]int64, totalJobs)
		for i := range totalJobs {
			id, err := q.Enqueue(ctx, "work.item", i)
			if err != nil {
				t.Fatalf("Enqueue(%d): %v", i, err)
			}
			jobIDs[i] = id
		}

		runCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()

		var wg sync.WaitGroup
		errCh := make(chan error, numWorkers)
		for i := range numWorkers {
			workerConn := dbtest.Open(t, dsn)
			w := jobs.NewWorker(workerConn, reg,
				jobs.WithWorkerID(fmt.Sprintf("worker-%d", i)),
				jobs.WithConcurrency(2),
				jobs.WithBatchSize(3),
				jobs.WithPollInterval(10*time.Millisecond),
			)
			wg.Add(1)
			go func() {
				defer wg.Done()
				if err := w.Run(runCtx); err != nil {
					errCh <- err
				}
			}()
		}

		select {
		case <-allDone:
			cancel()
		case <-runCtx.Done():
			t.Fatalf("timed out waiting for %d jobs to complete (completed=%d)", totalJobs, completed.Load())
		}
		wg.Wait()
		close(errCh)
		for err := range errCh {
			t.Fatalf("worker Run failed: %v", err)
		}

		mu.Lock()
		defer mu.Unlock()
		for i, c := range counts {
			if c != 1 {
				t.Errorf("job index %d executed %d times, want 1", i, c)
			}
		}
		for _, id := range jobIDs {
			job, err := q.Get(ctx, id)
			if err != nil {
				t.Fatalf("Get(%d): %v", id, err)
			}
			if job.State != jobs.StateCompleted || job.Attempt != 1 {
				t.Errorf("job %d state=%q attempt=%d, want completed / 1", id, job.State, job.Attempt)
			}
		}
	})
}

func TestPanicRecoveryMultiQueueRunAtAndDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)

		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time { return now }

		reg := jobs.NewRegistry()
		jobs.Register(reg, "boom", func(context.Context, any) error {
			panic("unexpected nil pointer")
		})
		var processed []string
		jobs.Register(reg, "ok", func(_ context.Context, s string) error {
			processed = append(processed, s)
			return nil
		})

		q := jobs.NewQueue(conn, jobs.WithClock(clock))
		w := jobs.NewWorker(conn, reg,
			jobs.WithWorkerClock(clock),
			jobs.WithWorkerQueues("q1", "q2"),
			jobs.WithBaseBackoff(0),
			jobs.WithBackoffJitter(0),
		)

		panicID, err := q.Enqueue(ctx, "boom", nil, jobs.WithQueue("q1"), jobs.WithMaxAttempts(1))
		if err != nil {
			t.Fatal(err)
		}
		futureID, err := q.Enqueue(ctx, "ok", "future", jobs.WithQueue("q2"), jobs.WithRunAt(now.Add(time.Minute)))
		if err != nil {
			t.Fatal(err)
		}
		readyID, err := q.Enqueue(ctx, "ok", "ready", jobs.WithQueue("q2"), jobs.WithRunAt(now.Add(-time.Second)))
		if err != nil {
			t.Fatal(err)
		}
		delID, err := q.Enqueue(ctx, "ok", "deleted", jobs.WithQueue("q1"))
		if err != nil {
			t.Fatal(err)
		}
		if err := q.Delete(ctx, delID); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if err := q.Delete(ctx, delID); !errors.Is(err, jobs.ErrJobNotFound) {
			t.Fatalf("Delete missing err = %v, want ErrJobNotFound", err)
		}

		n, err := w.ProcessAll(ctx)
		if err != nil || n != 2 {
			t.Fatalf("ProcessAll = %d, %v; want 2, nil", n, err)
		}
		if len(processed) != 1 || processed[0] != "ready" {
			t.Fatalf("processed = %v, want [ready]", processed)
		}

		panicJob, err := q.Get(ctx, panicID)
		if err != nil {
			t.Fatal(err)
		}
		if panicJob.State != jobs.StateDead || panicJob.Attempt != 1 {
			t.Fatalf("panic job = %+v, want dead / 1", panicJob)
		}
		futureJob, err := q.Get(ctx, futureID)
		if err != nil {
			t.Fatal(err)
		}
		if futureJob.State != jobs.StatePending {
			t.Fatalf("future job = %+v, want pending", futureJob)
		}
		readyJob, err := q.Get(ctx, readyID)
		if err != nil {
			t.Fatal(err)
		}
		if readyJob.State != jobs.StateCompleted {
			t.Fatalf("ready job = %+v, want completed", readyJob)
		}
	})
}

func TestWorkerLockOwnershipFence3DB(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)

		var nowMu sync.Mutex
		now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
		clock := func() time.Time {
			nowMu.Lock()
			defer nowMu.Unlock()
			return now
		}
		advance := func(d time.Duration) {
			nowMu.Lock()
			now = now.Add(d)
			nowMu.Unlock()
		}

		q := jobs.NewQueue(conn, jobs.WithClock(clock))

		for _, tc := range []struct {
			name    string
			slowErr error
		}{
			{name: "slow_complete", slowErr: nil},
			{name: "slow_retry_fail", slowErr: errors.New("stale worker failure")},
			{name: "slow_discard", slowErr: jobs.Discard(errors.New("stale worker discard"))},
		} {
			t.Run(tc.name, func(t *testing.T) {
				slowStarted := make(chan struct{})
				releaseSlow := make(chan struct{})
				fastStarted := make(chan struct{})
				releaseFast := make(chan struct{})

				var invocations atomic.Int32
				slowReg := jobs.NewRegistry()
				jobs.Register(slowReg, "fenced", func(context.Context, string) error {
					if invocations.Add(1) == 1 {
						close(slowStarted)
						<-releaseSlow
						return tc.slowErr
					}
					return errors.New("unexpected second call on slow worker")
				})

				fastReg := jobs.NewRegistry()
				jobs.Register(fastReg, "fenced", func(context.Context, string) error {
					close(fastStarted)
					<-releaseFast
					return nil
				})

				wSlow := jobs.NewWorker(conn, slowReg,
					jobs.WithWorkerID("worker-slow"),
					jobs.WithWorkerQueue(tc.name),
					jobs.WithWorkerClock(clock),
					jobs.WithVisibilityTimeout(100*time.Millisecond),
					jobs.WithBaseBackoff(0),
					jobs.WithBackoffJitter(0),
				)
				wFast := jobs.NewWorker(conn, fastReg,
					jobs.WithWorkerID("worker-fast"),
					jobs.WithWorkerQueue(tc.name),
					jobs.WithWorkerClock(clock),
					jobs.WithVisibilityTimeout(100*time.Millisecond),
					jobs.WithBaseBackoff(0),
					jobs.WithBackoffJitter(0),
				)

				jobID, err := q.Enqueue(ctx, "fenced", "payload", jobs.WithQueue(tc.name), jobs.WithMaxAttempts(3))
				if err != nil {
					t.Fatal(err)
				}

				slowErrCh := make(chan error, 1)
				go func() {
					_, pErr := wSlow.ProcessOne(ctx)
					slowErrCh <- pErr
				}()

				<-slowStarted

				// Advance past VisibilityTimeout, reap stale lock, and let wFast claim the job.
				advance(time.Minute)
				reaped, err := wFast.ReapStale(ctx)
				if err != nil || reaped != 1 {
					t.Fatalf("ReapStale = (%d, %v), want (1, nil)", reaped, err)
				}

				fastErrCh := make(chan error, 1)
				go func() {
					_, pErr := wFast.ProcessOne(ctx)
					fastErrCh <- pErr
				}()

				<-fastStarted

				// Now wSlow finishes while wFast holds the lock; wSlow must NOT clobber wFast!
				close(releaseSlow)
				if slowErr := <-slowErrCh; slowErr != nil {
					t.Fatalf("slow worker ProcessOne returned error on lost lock: %v", slowErr)
				}

				mid, err := q.Get(ctx, jobID)
				if err != nil {
					t.Fatal(err)
				}
				if mid.State != jobs.StateRunning || mid.LockedBy != "worker-fast" || mid.Attempt != 2 {
					t.Fatalf("stale worker clobbered active job: %+v", mid)
				}
				if mid.LastError != "" {
					t.Fatalf("stale worker overwrote last_error = %q", mid.LastError)
				}

				close(releaseFast)
				if fastErr := <-fastErrCh; fastErr != nil {
					t.Fatalf("fast worker ProcessOne: %v", fastErr)
				}

				done, err := q.Get(ctx, jobID)
				if err != nil {
					t.Fatal(err)
				}
				if done.State != jobs.StateCompleted || done.Attempt != 2 {
					t.Fatalf("final job state = %+v, want completed attempt 2", done)
				}
			})
		}
	})
}
