package jobssamples

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/jobs"
)

func TestJobsSamples(t *testing.T) {
	ctx := context.Background()
	conn, err := database.Open("test", "sqlite:///"+filepath.Join(t.TempDir(), "jobs.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })

	var delivered []WelcomeEmail
	n, err := SetupAndProcessJobs(ctx, conn, func(_ context.Context, payload WelcomeEmail) error {
		delivered = append(delivered, payload)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 || len(delivered) != 1 || delivered[0].Email != "ada@example.com" {
		t.Fatalf("unexpected result: count=%d delivered=%+v", n, delivered)
	}

	var mu sync.Mutex
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC) // 08:00 EDT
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

	sched, err := SetupCronScheduler(conn, clock)
	if err != nil {
		t.Fatal(err)
	}

	// Advance 1 hour to 13:00 UTC (09:00 EDT): both daily-digest and heartbeat are due.
	setNow(time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC))
	ticked, err := sched.Tick(ctx)
	if err != nil || ticked != 2 {
		t.Fatalf("Tick = (%d, %v), want (2, nil)", ticked, err)
	}

	reg := jobs.NewRegistry()
	var editions []string
	var pings int
	jobs.Register(reg, "digest.send", func(_ context.Context, p DigestPayload) error {
		editions = append(editions, p.Edition)
		return nil
	})
	jobs.Register(reg, "health.ping", func(context.Context, any) error {
		pings++
		return nil
	})

	cmds := RegisterJobsCLI(console.NewCommandCollection(), conn, reg, sched)
	for _, name := range []string{"jobs work", "jobs status", "jobs retry-dead"} {
		if !cmds.Has(name) {
			t.Fatalf("missing CLI command %q", name)
		}
	}

	drained, err := jobs.RunAllPending(ctx, conn, reg,
		jobs.WithWorkerQueues("default", "mailers"),
		jobs.WithWorkerClock(clock),
	)
	if err != nil || drained != 2 || len(editions) != 1 || editions[0] != "morning" || pings != 1 {
		t.Fatalf("drained=%d err=%v editions=%v pings=%d", drained, err, editions, pings)
	}

	// Verify RunEmbedded starts and shuts down cleanly, and DrainPendingInTest runs.
	embCtx, cancel := context.WithCancel(ctx)
	errCh := make(chan error, 1)
	go func() {
		errCh <- RunEmbeddedWorker(embCtx, conn, reg, sched)
	}()
	time.Sleep(30 * time.Millisecond)
	cancel()
	if err := <-errCh; err != nil {
		t.Fatalf("RunEmbeddedWorker err = %v", err)
	}

	appCtx, cancelApp := context.WithCancel(ctx)
	appErr := make(chan error, 1)
	go func() {
		appErr <- (&Application{conn: conn, jobs: reg}).RunBackground(appCtx)
	}()
	time.Sleep(30 * time.Millisecond)
	cancelApp()
	if err := <-appErr; err != nil {
		t.Fatalf("Application.RunBackground err = %v", err)
	}

	if extra, err := DrainPendingInTest(ctx, conn, reg); err != nil || extra != 0 {
		t.Fatalf("DrainPendingInTest = (%d, %v), want (0, nil)", extra, err)
	}
}
