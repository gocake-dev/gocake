package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/jobs"
)

type cliTestApp struct {
	setup func(c *console.CommandCollection)
}

func (a cliTestApp) Console(c *console.CommandCollection) *console.CommandCollection {
	a.setup(c)
	return c
}

func runCLI(t *testing.T, ctx context.Context, cmds *console.CommandCollection, argv []string) (int, string, string, error) {
	t.Helper()
	out := consoletest.NewStubOutput()
	errOut := consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())
	runner := console.NewCommandRunner(cliTestApp{
		setup: func(c *console.CommandCollection) {
			for name, cmd := range cmds.All() {
				c.Add(name, cmd)
			}
		},
	}, "cake")
	code, err := runner.Run(ctx, append([]string{"cake"}, argv...), io)
	return code, out.Output(), errOut.Output(), err
}

func TestCommandsWorkOnceStatusAndRetryDead(t *testing.T) {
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
		advance := func(d time.Duration) {
			mu.Lock()
			defer mu.Unlock()
			now = now.Add(d)
		}

		reg := jobs.NewRegistry()
		var processed []string
		jobs.Register(reg, "email.send", func(_ context.Context, addr string) error {
			if addr == "dead@example.com" {
				return jobs.Discard(errors.New("bounced"))
			}
			processed = append(processed, addr)
			return nil
		})
		jobs.Register(reg, "cron.ping", func(_ context.Context, msg string) error {
			processed = append(processed, "cron:"+msg)
			return nil
		})

		q := jobs.NewQueue(conn, jobs.WithClock(clock))
		sched := jobs.NewScheduler(conn, q, jobs.WithSchedulerClock(clock))
		if err := sched.Schedule("heartbeat", "* * * * *", "cron.ping", "beat"); err != nil {
			t.Fatal(err)
		}

		cmds := console.NewCommandCollection()
		if got := jobs.AddCommands(cmds, conn, reg, sched); got != cmds {
			t.Fatal("AddCommands did not return collection for chaining")
		}
		for _, name := range []string{"jobs work", "jobs status", "jobs retry-dead"} {
			if !cmds.Has(name) {
				t.Fatalf("missing registered command %q", name)
			}
		}

		// Seed jobs in various states/queues.
		if _, err := q.Enqueue(ctx, "email.send", "ok@example.com"); err != nil {
			t.Fatal(err)
		}
		if _, err := q.Enqueue(ctx, "email.send", "mailer@example.com", jobs.WithQueue("mailers")); err != nil {
			t.Fatal(err)
		}
		deadDefaultID, err := q.Enqueue(ctx, "email.send", "dead@example.com", jobs.WithMaxAttempts(1))
		if err != nil {
			t.Fatal(err)
		}
		deadMailerID, err := q.Enqueue(ctx, "email.send", "dead@example.com", jobs.WithQueue("mailers"), jobs.WithMaxAttempts(1))
		if err != nil {
			t.Fatal(err)
		}
		// Advance clock past 12:01 so `jobs work --once` ticks the cron job too.
		advance(1 * time.Minute)

		// 1. `jobs work --once` runs cron tick + drains configured queues.
		code, stdout, stderr, err := runCLI(t, ctx, cmds, []string{"jobs", "work", "--queues=default,mailers", "--concurrency=2", "--poll=50ms", "--once"})
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("jobs work --once = (%d, %v) stdout=%q stderr=%q", code, err, stdout, stderr)
		}
		if !strings.Contains(stdout, "Processed 5 job(s).") {
			t.Fatalf("unexpected jobs work --once output: %q", stdout)
		}

		// 2. `jobs status` (table) and `jobs status --json`.
		code, stdout, stderr, err = runCLI(t, ctx, cmds, []string{"jobs", "status"})
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("jobs status = (%d, %v) stderr=%q", code, err, stderr)
		}
		if !strings.Contains(stdout, "default") || !strings.Contains(stdout, "mailers") || !strings.Contains(stdout, "heartbeat") {
			t.Fatalf("jobs status table missing expected entries:\n%s", stdout)
		}

		code, stdout, stderr, err = runCLI(t, ctx, cmds, []string{"jobs", "status", "--json"})
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("jobs status --json = (%d, %v) stderr=%q", code, err, stderr)
		}
		var report jobs.StatusReport
		if err := json.Unmarshal([]byte(stdout), &report); err != nil {
			t.Fatalf("unmarshal jobs status --json: %v\nraw:\n%s", err, stdout)
		}
		if len(report.Queues) != 2 || len(report.Cron) != 1 {
			t.Fatalf("unexpected report lengths: queues=%d cron=%d", len(report.Queues), len(report.Cron))
		}
		if report.Queues[0].Queue != "default" || report.Queues[0].Completed != 2 || report.Queues[0].Dead != 1 {
			t.Fatalf("unexpected default queue status: %+v", report.Queues[0])
		}
		if report.Queues[1].Queue != "mailers" || report.Queues[1].Completed != 1 || report.Queues[1].Dead != 1 {
			t.Fatalf("unexpected mailers queue status: %+v", report.Queues[1])
		}
		if report.Cron[0].Name != "heartbeat" || report.Cron[0].LastRunAt == nil {
			t.Fatalf("unexpected cron status: %+v", report.Cron[0])
		}

		// `jobs status --queue=mailers --json` filters queues.
		code, stdout, _, err = runCLI(t, ctx, cmds, []string{"jobs", "status", "--queue=mailers", "--json"})
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("jobs status --queue=mailers --json = (%d, %v)", code, err)
		}
		var filtered jobs.StatusReport
		if err := json.Unmarshal([]byte(stdout), &filtered); err != nil {
			t.Fatal(err)
		}
		if len(filtered.Queues) != 1 || filtered.Queues[0].Queue != "mailers" {
			t.Fatalf("filtered queues = %+v, want only mailers", filtered.Queues)
		}

		// 3. `jobs retry-dead` validation errors.
		code, _, stderr, _ = runCLI(t, ctx, cmds, []string{"jobs", "retry-dead"})
		if code != console.CodeError || stderr == "" {
			t.Fatalf("expected CodeError without flags, got code=%d stderr=%q", code, stderr)
		}
		code, _, stderr, _ = runCLI(t, ctx, cmds, []string{"jobs", "retry-dead", "--id=1", "--all"})
		if code != console.CodeError || stderr == "" {
			t.Fatalf("expected CodeError with --id and --all, got code=%d stderr=%q", code, stderr)
		}

		// 4. `jobs retry-dead --id=...` resets single dead job with attempt=0.
		code, stdout, stderr, err = runCLI(t, ctx, cmds, []string{"jobs", "retry-dead", fmt.Sprintf("--id=%d", deadDefaultID)})
		if err != nil || code != console.CodeSuccess || !strings.Contains(stdout, "Requeued 1 dead job(s).") {
			t.Fatalf("retry-dead --id = (%d, %v) out=%q err=%q", code, err, stdout, stderr)
		}
		requeuedDefault, err := q.Get(ctx, deadDefaultID)
		if err != nil {
			t.Fatal(err)
		}
		if requeuedDefault.State != jobs.StatePending || requeuedDefault.Attempt != 0 || requeuedDefault.LastError != "" {
			t.Fatalf("requeued default job = %+v, want pending / attempt 0", requeuedDefault)
		}
		stillDead, err := q.Get(ctx, deadMailerID)
		if err != nil || stillDead.State != jobs.StateDead {
			t.Fatalf("expected mailers dead job to stay dead, got %+v, %v", stillDead, err)
		}

		// 5. `jobs retry-dead --queue=mailers` resets mailers dead job.
		code, stdout, stderr, err = runCLI(t, ctx, cmds, []string{"jobs", "retry-dead", "--queue=mailers"})
		if err != nil || code != console.CodeSuccess || !strings.Contains(stdout, "Requeued 1 dead job(s).") {
			t.Fatalf("retry-dead --queue = (%d, %v) out=%q err=%q", code, err, stdout, stderr)
		}
		requeuedMailer, err := q.Get(ctx, deadMailerID)
		if err != nil || requeuedMailer.State != jobs.StatePending || requeuedMailer.Attempt != 0 {
			t.Fatalf("requeued mailer job = %+v, err=%v", requeuedMailer, err)
		}

		// 6. `jobs retry-dead --all` resets remaining dead jobs.
		deadAllID, err := q.Enqueue(ctx, "email.send", "dead@example.com", jobs.WithMaxAttempts(1))
		if err != nil {
			t.Fatal(err)
		}
		_, _ = jobs.RunAllPending(ctx, conn, reg, jobs.WithWorkerClock(clock))
		code, stdout, stderr, err = runCLI(t, ctx, cmds, []string{"jobs", "retry-dead", "--all"})
		if err != nil || code != console.CodeSuccess || !strings.Contains(stdout, "Requeued 1 dead job(s).") {
			t.Fatalf("retry-dead --all = (%d, %v) out=%q err=%q", code, err, stdout, stderr)
		}
		requeuedAll, err := q.Get(ctx, deadAllID)
		if err != nil || requeuedAll.State != jobs.StatePending || requeuedAll.Attempt != 0 {
			t.Fatalf("requeued --all job = %+v, err=%v", requeuedAll, err)
		}
	})
}

func TestRunEmbeddedShutdownAndWorkCommand(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)
		q := jobs.NewQueue(conn)

		started := make(chan struct{}, 1)
		release := make(chan struct{})
		var slowDone atomic.Bool
		var cronRuns atomic.Int32

		reg := jobs.NewRegistry()
		jobs.Register(reg, "slow.task", func(_ context.Context, _ int) error {
			select {
			case started <- struct{}{}:
			default:
			}
			<-release
			slowDone.Store(true)
			return nil
		})
		jobs.Register(reg, "cron.tick", func(_ context.Context, _ int) error {
			cronRuns.Add(1)
			return nil
		})

		slowID, err := q.Enqueue(ctx, "slow.task", 1)
		if err != nil {
			t.Fatal(err)
		}

		schedConn := dbtest.Open(t, dsn)
		sched := jobs.NewScheduler(schedConn, jobs.NewQueue(schedConn), jobs.WithSchedulerPollInterval(15*time.Millisecond))
		if err := sched.Schedule("fast-cron", "@every 25ms", "cron.tick", 1); err != nil {
			t.Fatal(err)
		}

		embCtx, cancelEmb := context.WithCancel(ctx)
		embErr := make(chan error, 1)
		go func() {
			embErr <- jobs.RunEmbedded(embCtx, conn, reg, sched,
				jobs.WithConcurrency(2),
				jobs.WithPollInterval(15*time.Millisecond),
				jobs.WithShutdownTimeout(3*time.Second),
			)
		}()

		select {
		case <-started:
		case <-time.After(5 * time.Second):
			cancelEmb()
			t.Fatal("timed out waiting for slow job to start")
		}
		deadline := time.Now().Add(5 * time.Second)
		for cronRuns.Load() == 0 && time.Now().Before(deadline) {
			time.Sleep(15 * time.Millisecond)
		}
		if cronRuns.Load() == 0 {
			cancelEmb()
			t.Fatal("expected embedded cron scheduler to trigger at least once")
		}

		// Cancel context while slow.task is in flight: RunEmbedded must drain cleanly.
		cancelEmb()
		time.Sleep(25 * time.Millisecond)
		close(release)

		if err := <-embErr; err != nil {
			t.Fatalf("RunEmbedded err = %v, want nil", err)
		}
		if !slowDone.Load() {
			t.Fatal("slow job did not finish before RunEmbedded returned")
		}
		slowJob, err := q.Get(ctx, slowID)
		if err != nil || slowJob.State != jobs.StateCompleted {
			t.Fatalf("slow job = %+v, err=%v; want completed", slowJob, err)
		}

		// Test `jobs work` continuous mode exits cleanly on cancellation.
		cmds := console.NewCommandCollection()
		jobs.AddCommands(cmds, conn, reg)
		workCtx, cancelWork := context.WithCancel(ctx)
		workDone := make(chan int, 1)
		go func() {
			code, _, _, _ := runCLI(t, workCtx, cmds, []string{"jobs", "work", "--poll=15ms", "--concurrency=1"})
			workDone <- code
		}()
		if _, err := q.Enqueue(ctx, "cron.tick", 2); err != nil {
			t.Fatal(err)
		}
		before := cronRuns.Load()
		deadline = time.Now().Add(5 * time.Second)
		for cronRuns.Load() == before && time.Now().Before(deadline) {
			time.Sleep(15 * time.Millisecond)
		}
		cancelWork()
		select {
		case code := <-workDone:
			if code != console.CodeSuccess {
				t.Fatalf("jobs work exit code = %d, want 0", code)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("jobs work did not exit on cancellation")
		}
	})
}

func TestRunAllPendingDeterministic(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)
		q := jobs.NewQueue(conn)

		var order []string
		reg := jobs.NewRegistry()
		jobs.Register(reg, "step.one", func(ctx context.Context, name string) error {
			order = append(order, "1:"+name)
			_, err := q.Enqueue(ctx, "step.two", name)
			return err
		})
		jobs.Register(reg, "step.two", func(_ context.Context, name string) error {
			order = append(order, "2:"+name)
			return nil
		})

		if _, err := q.Enqueue(ctx, "step.one", "alpha"); err != nil {
			t.Fatal(err)
		}
		futureID, err := q.Enqueue(ctx, "step.two", "later", jobs.WithDelay(10*time.Minute))
		if err != nil {
			t.Fatal(err)
		}

		n, err := jobs.RunAllPending(ctx, conn, reg)
		if err != nil || n != 2 {
			t.Fatalf("RunAllPending = (%d, %v), want (2, nil)", n, err)
		}
		if fmt.Sprint(order) != "[1:alpha 2:alpha]" {
			t.Fatalf("execution order = %v, want [1:alpha 2:alpha]", order)
		}
		futureJob, err := q.Get(ctx, futureID)
		if err != nil || futureJob.State != jobs.StatePending {
			t.Fatalf("future job = %+v, err=%v; want pending", futureJob, err)
		}
	})
}

func TestCommandsEdgeCasesAndAllStatesStatus(t *testing.T) {
	if _, err := jobs.RunAllPending(context.Background(), nil, jobs.NewRegistry()); !errors.Is(err, jobs.ErrNilConnection) {
		t.Fatalf("RunAllPending(nil) err = %v, want ErrNilConnection", err)
	}
	if err := jobs.RunEmbedded(context.Background(), nil, jobs.NewRegistry(), nil); !errors.Is(err, jobs.ErrNilConnection) {
		t.Fatalf("RunEmbedded(nil) err = %v, want ErrNilConnection", err)
	}

	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)
		reg := jobs.NewRegistry()

		if err := jobs.RunEmbedded(canceledCtx, conn, reg, nil); err != nil {
			t.Fatalf("RunEmbedded(canceled) = %v, want nil", err)
		}

		// Empty DB status table & JSON without scheduler.
		cmdsNoSched := console.NewCommandCollection()
		jobs.AddCommands(cmdsNoSched, conn, reg)
		code, stdout, stderr, err := runCLI(t, ctx, cmdsNoSched, []string{"jobs", "status"})
		if err != nil || code != console.CodeSuccess || !strings.Contains(stdout, "No jobs found.") || !strings.Contains(stdout, "No scheduled cron jobs.") {
			t.Fatalf("empty jobs status = (%d, %v) out=%q err=%q", code, err, stdout, stderr)
		}
		code, stdout, _, err = runCLI(t, ctx, cmdsNoSched, []string{"jobs", "status", "--json"})
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("empty jobs status --json = (%d, %v)", code, err)
		}
		var emptyReport jobs.StatusReport
		if err := json.Unmarshal([]byte(stdout), &emptyReport); err != nil || len(emptyReport.Queues) != 0 || len(emptyReport.Cron) != 0 {
			t.Fatalf("empty JSON report = %+v, err=%v", emptyReport, err)
		}

		// Invalid work / retry-dead flags.
		for _, bad := range [][]string{
			{"jobs", "work", "--queues= , "},
			{"jobs", "work", "--concurrency=0"},
			{"jobs", "work", "--poll=notaduration"},
			{"jobs", "retry-dead", "--id=notanint"},
		} {
			code, _, stderr, _ = runCLI(t, ctx, cmdsNoSched, bad)
			if code != console.CodeError || stderr == "" {
				t.Errorf("%v: expected CodeError + stderr, got code=%d stderr=%q", bad, code, stderr)
			}
		}

		// Seed all 5 states plus a cron lock row, and query status without scheduler.
		q := jobs.NewQueue(conn)
		pendID, _ := q.Enqueue(ctx, "job.k", nil)
		runID, _ := q.Enqueue(ctx, "job.k", nil)
		retryID, _ := q.Enqueue(ctx, "job.k", nil)
		compID, _ := q.Enqueue(ctx, "job.k", nil)
		deadID, _ := q.Enqueue(ctx, "job.k", nil, jobs.WithUniqueKey("uq-collision"))
		qi := conn.QuoteIdentifier
		updState := fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?", qi(jobs.DefaultTable), qi("state"), qi("id"))
		for id, st := range map[int64]string{
			pendID:  jobs.StatePending,
			runID:   jobs.StateRunning,
			retryID: jobs.StateRetryable,
			compID:  jobs.StateCompleted,
			deadID:  jobs.StateDead,
		} {
			if _, err := conn.Execute(ctx, updState, st, id); err != nil {
				t.Fatal(err)
			}
		}

		sched := jobs.NewScheduler(conn, q)
		if err := sched.Schedule("db-cron", "* * * * *", "job.k", nil); err != nil {
			t.Fatal(err)
		}
		// Force row into gocake_cron_locks by ticking once.
		_, _ = sched.Tick(ctx)

		code, stdout, _, err = runCLI(t, ctx, cmdsNoSched, []string{"jobs", "status", "--json"})
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("status without scheduler err=%v code=%d", err, code)
		}
		var rep jobs.StatusReport
		if err := json.Unmarshal([]byte(stdout), &rep); err != nil {
			t.Fatal(err)
		}
		if len(rep.Queues) != 1 || rep.Queues[0].Pending != 1 || rep.Queues[0].Running != 1 ||
			rep.Queues[0].Retryable != 1 || rep.Queues[0].Completed != 1 || rep.Queues[0].Dead != 1 || rep.Queues[0].Total != 5 {
			t.Fatalf("unexpected 5-state counts: %+v", rep.Queues)
		}
		if len(rep.Cron) != 1 || rep.Cron[0].Name != "db-cron" {
			t.Fatalf("expected DB cron lock row without scheduler, got %+v", rep.Cron)
		}

		// Unique key collision when retrying dead job on SQLite/Postgres.
		if kind != "mysql" {
			if _, err := q.Enqueue(ctx, "job.k", nil, jobs.WithUniqueKey("uq-collision")); err != nil {
				t.Fatal(err)
			}
			code, _, stderr, _ = runCLI(t, ctx, cmdsNoSched, []string{"jobs", "retry-dead", fmt.Sprintf("--id=%d", deadID)})
			if code != console.CodeError || !strings.Contains(stderr, "unique_key") {
				t.Fatalf("expected unique_key collision error on %s, got code=%d stderr=%q", kind, code, stderr)
			}
		}
	})
}
