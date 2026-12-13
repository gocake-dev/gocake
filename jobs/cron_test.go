package jobs_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/jobs"
)

func TestParseCronExpressionsAndNext(t *testing.T) {
	base := time.Date(2026, 6, 1, 12, 10, 30, 0, time.UTC) // Monday

	cases := []struct {
		name  string
		expr  string
		after time.Time
		want  time.Time
	}{
		{
			name:  "every minute",
			expr:  "* * * * *",
			after: base,
			want:  time.Date(2026, 6, 1, 12, 11, 0, 0, time.UTC),
		},
		{
			name:  "step minutes",
			expr:  "*/15 * * * *",
			after: base,
			want:  time.Date(2026, 6, 1, 12, 15, 0, 0, time.UTC),
		},
		{
			name:  "list and range",
			expr:  "5,15-17,45 12-14 * * 1-5",
			after: time.Date(2026, 6, 1, 12, 15, 0, 0, time.UTC),
			want:  time.Date(2026, 6, 1, 12, 16, 0, 0, time.UTC),
		},
		{
			name:  "stepped range with names",
			expr:  "0 9 1-15/7 jun mon-fri",
			after: time.Date(2026, 6, 1, 8, 59, 0, 0, time.UTC),
			want:  time.Date(2026, 6, 1, 9, 0, 0, 0, time.UTC),
		},
		{
			name:  "dow 7 equals sunday",
			expr:  "0 8 * * 7",
			after: base, // Monday 2026-06-01 -> next Sunday 2026-06-07
			want:  time.Date(2026, 6, 7, 8, 0, 0, 0, time.UTC),
		},
		{
			name:  "dom and dow both restricted uses OR",
			expr:  "0 9 15 * 3", // 15th OR Wednesday (2026-06-03 is Wednesday)
			after: base,
			want:  time.Date(2026, 6, 3, 9, 0, 0, 0, time.UTC),
		},
		{
			name:  "hourly macro",
			expr:  "@hourly",
			after: base,
			want:  time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC),
		},
		{
			name:  "daily macro",
			expr:  "@daily",
			after: base,
			want:  time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "midnight macro",
			expr:  "@midnight",
			after: base,
			want:  time.Date(2026, 6, 2, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "weekly macro",
			expr:  "@weekly",
			after: base,
			want:  time.Date(2026, 6, 7, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "monthly macro",
			expr:  "@monthly",
			after: base,
			want:  time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC),
		},
		{
			name:  "every duration",
			expr:  "@every 45s",
			after: base,
			want:  base.Add(45 * time.Second),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sched, err := jobs.ParseCron(tc.expr)
			if err != nil {
				t.Fatalf("ParseCron(%q): %v", tc.expr, err)
			}
			got := sched.Next(tc.after)
			if !got.Equal(tc.want) {
				t.Fatalf("Next(%s) = %s, want %s", tc.after, got, tc.want)
			}
		})
	}

	invalid := []string{
		"",
		"   ",
		"* * *",
		"* * * * * *",
		"60 * * * *",
		"* 24 * * *",
		"* * 0 * *",
		"* * 32 * *",
		"* * * 0 *",
		"* * * 13 *",
		"* * * * 8",
		"*/0 * * * *",
		"1-5/-2 * * * *",
		"10-5 * * * *",
		"1,,2 * * * *",
		",1 * * * *",
		"@unknown",
		"@every",
		"@every 0s",
		"@every -10s",
		"@every notaduration",
		"0 0 30 2 *",
		"0 0 31 4 *",
	}
	for _, expr := range invalid {
		if _, err := jobs.ParseCron(expr); !errors.Is(err, jobs.ErrInvalidCron) {
			t.Errorf("ParseCron(%q) err = %v, want ErrInvalidCron", expr, err)
		}
	}
}

func TestCronTimezonesAndDST(t *testing.T) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatalf("LoadLocation: %v", err)
	}
	sched, err := jobs.ParseCron("30 2 * * *", ny)
	if err != nil {
		t.Fatal(err)
	}

	// Spring-forward: 2026-03-08 02:00 jumps to 03:00 EDT, so 02:30 does not exist that day.
	beforeSpring := time.Date(2026, 3, 8, 1, 0, 0, 0, ny)
	gotSpring := sched.Next(beforeSpring)
	wantSpring := time.Date(2026, 3, 9, 2, 30, 0, 0, ny)
	if !gotSpring.Equal(wantSpring) {
		t.Fatalf("spring-forward Next = %s, want %s", gotSpring, wantSpring)
	}

	// Fall-back: 2026-11-01 01:30 occurs in EDT then repeats in EST.
	schedHourly, err := jobs.ParseCron("30 1 * * *", ny)
	if err != nil {
		t.Fatal(err)
	}
	atFirst := time.Date(2026, 11, 1, 1, 30, 0, 0, ny).Add(-time.Hour) // 00:30 EDT
	first := schedHourly.Next(atFirst)
	second := schedHourly.Next(first)
	if !second.After(first) {
		t.Fatalf("expected fall-back second occurrence %s > first %s", second, first)
	}

	// 3-DB scheduler timezone test: 0 9 * * * in America/New_York during EDT (UTC-4 -> 13:00 UTC).
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := openJobsDB(t, dsn)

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

		q := jobs.NewQueue(conn, jobs.WithClock(clock))
		s := jobs.NewScheduler(conn, q, jobs.WithSchedulerClock(clock))
		if err := s.Schedule("ny-morning", "0 9 * * *", "report.daily", map[string]string{"tz": "ny"},
			jobs.WithTimezone(ny),
			jobs.WithCronQueue("reports"),
		); err != nil {
			t.Fatal(err)
		}

		// 12:30 UTC (08:30 EDT): not yet 09:00 EDT.
		setNow(time.Date(2026, 6, 1, 12, 30, 0, 0, time.UTC))
		n, err := s.Tick(ctx)
		if err != nil || n != 0 {
			t.Fatalf("Tick before target = (%d, %v), want (0, nil)", n, err)
		}

		// 13:00 UTC (09:00 EDT): fires once onto "reports" queue.
		setNow(time.Date(2026, 6, 1, 13, 0, 0, 0, time.UTC))
		n, err = s.Tick(ctx)
		if err != nil || n != 1 {
			t.Fatalf("Tick at 09:00 EDT = (%d, %v), want (1, nil)", n, err)
		}

		var gotTZ string
		reg := jobs.NewRegistry()
		jobs.Register(reg, "report.daily", func(_ context.Context, p struct {
			TZ string `json:"tz"`
		}) error {
			gotTZ = p.TZ
			return nil
		})
		ran, err := jobs.RunAllPending(ctx, conn, reg, jobs.WithWorkerQueue("reports"), jobs.WithWorkerClock(clock))
		if err != nil || ran != 1 || gotTZ != "ny" {
			t.Fatalf("RunAllPending = (%d, %v) tz=%q, want (1, nil) tz=ny", ran, err, gotTZ)
		}
	})
}

func TestSchedulerEveryUniqueKeyAndRun(t *testing.T) {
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

		q := jobs.NewQueue(conn, jobs.WithClock(clock))
		s := jobs.NewScheduler(conn, q, jobs.WithSchedulerClock(clock))
		if err := s.Schedule("cleanup", "@every 10s", "cleanup.run", "sweep",
			jobs.WithCronUniqueKey("singleton-cleanup"),
		); err != nil {
			t.Fatal(err)
		}

		// Before 10s: nothing enqueued.
		advance(9 * time.Second)
		if n, err := s.Tick(ctx); err != nil || n != 0 {
			t.Fatalf("Tick at 9s = (%d, %v), want (0, nil)", n, err)
		}

		// At 10s: 1 job enqueued.
		advance(1 * time.Second)
		if n, err := s.Tick(ctx); err != nil || n != 1 {
			t.Fatalf("Tick at 10s = (%d, %v), want (1, nil)", n, err)
		}

		// At 20s while first job is still pending: unique_key prevents overlapping enqueue,
		// while still advancing next_run_at cleanly without error.
		advance(10 * time.Second)
		if n, err := s.Tick(ctx); err != nil || n != 0 {
			t.Fatalf("Tick at 20s with active unique job = (%d, %v), want (0, nil)", n, err)
		}

		var runs int
		reg := jobs.NewRegistry()
		jobs.Register(reg, "cleanup.run", func(_ context.Context, s string) error {
			if s == "sweep" {
				runs++
			}
			return nil
		})
		if n, err := jobs.RunAllPending(ctx, conn, reg, jobs.WithWorkerClock(clock)); err != nil || n != 1 || runs != 1 {
			t.Fatalf("RunAllPending = (%d, %v) runs=%d, want (1, nil) runs=1", n, err, runs)
		}

		// At 30s after previous job completed: unique_key allows enqueueing again.
		advance(10 * time.Second)
		if n, err := s.Tick(ctx); err != nil || n != 1 {
			t.Fatalf("Tick at 30s after completion = (%d, %v), want (1, nil)", n, err)
		}
		if n, err := jobs.RunAllPending(ctx, conn, reg, jobs.WithWorkerClock(clock)); err != nil || n != 1 || runs != 2 {
			t.Fatalf("RunAllPending #2 = (%d, %v) runs=%d, want (1, nil) runs=2", n, err, runs)
		}

		// Verify Scheduler.Run fires real @every ticks and exits cleanly on ctx.Done().
		runConn := dbtest.Open(t, dsn)
		sLive := jobs.NewScheduler(runConn, jobs.NewQueue(runConn), jobs.WithSchedulerPollInterval(15*time.Millisecond))
		if err := sLive.Schedule("live-beat", "@every 25ms", "live.kind", nil, jobs.WithCronQueue("live")); err != nil {
			t.Fatal(err)
		}
		runCtx, cancel := context.WithCancel(ctx)
		runErr := make(chan error, 1)
		go func() {
			runErr <- sLive.Run(runCtx)
		}()
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			statuses, err := sLive.Status(ctx)
			if err == nil && len(statuses) == 1 && statuses[0].LastRunAt != nil {
				break
			}
			time.Sleep(15 * time.Millisecond)
		}
		cancel()
		if err := <-runErr; err != nil {
			t.Fatalf("Scheduler.Run err = %v, want nil", err)
		}
		statuses, err := sLive.Status(ctx)
		if err != nil || len(statuses) != 1 || statuses[0].LastRunAt == nil {
			t.Fatalf("live Status = %+v, err=%v; want non-nil LastRunAt", statuses, err)
		}
	})
}

func TestMultiSchedulerRaceExactlyOnce(t *testing.T) {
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

		const numSchedulers = 4
		schedulers := make([]*jobs.Scheduler, numSchedulers)
		for i := range numSchedulers {
			sConn := dbtest.Open(t, dsn)
			s := jobs.NewScheduler(
				sConn,
				jobs.NewQueue(sConn, jobs.WithClock(clock)),
				jobs.WithSchedulerID(fmt.Sprintf("sched-%d", i)),
				jobs.WithSchedulerClock(clock),
			)
			if err := s.Schedule("minute-digest", "* * * * *", "digest.send", map[string]int{"batch": 1}); err != nil {
				t.Fatalf("scheduler %d Schedule: %v", i, err)
			}
			schedulers[i] = s
		}

		runConcurrentTick := func() int {
			t.Helper()
			var (
				wg    sync.WaitGroup
				total atomic.Int32
				errs  = make(chan error, numSchedulers)
				start = make(chan struct{})
			)
			for i := range numSchedulers {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					<-start
					n, err := schedulers[idx].Tick(ctx)
					if err != nil {
						errs <- fmt.Errorf("scheduler %d Tick: %w", idx, err)
						return
					}
					total.Add(int32(n))
				}(i)
			}
			close(start)
			wg.Wait()
			close(errs)
			for err := range errs {
				t.Fatal(err)
			}
			return int(total.Load())
		}

		countJobs := func() int {
			t.Helper()
			rows, err := conn.Query(ctx, "SELECT COUNT(*) FROM "+conn.QuoteIdentifier(jobs.DefaultTable)+" WHERE "+conn.QuoteIdentifier("kind")+" = ?", "digest.send")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = rows.Close() }()
			if !rows.Next() {
				t.Fatalf("expected row: %v", rows.Err())
			}
			var cnt int
			if err := rows.Scan(&cnt); err != nil {
				t.Fatal(err)
			}
			return cnt
		}

		// Advance across 5 consecutive minute ticks; each tick must enqueue EXACTLY once
		// across all 4 racing schedulers, and a repeat race on the same tick enqueues 0.
		for tick := 1; tick <= 5; tick++ {
			tickTime := time.Date(2026, 6, 1, 12, tick, 0, 0, time.UTC)
			setNow(tickTime)

			if got := runConcurrentTick(); got != 1 {
				t.Fatalf("tick %d (%s): total enqueued = %d, want 1", tick, kind, got)
			}
			if cnt := countJobs(); cnt != tick {
				t.Fatalf("tick %d (%s): DB job count = %d, want %d", tick, kind, cnt, tick)
			}
			// Racing again during the same minute enqueues 0.
			if got := runConcurrentTick(); got != 0 {
				t.Fatalf("repeat race tick %d (%s): total enqueued = %d, want 0", tick, kind, got)
			}
		}

		statuses, err := schedulers[0].Status(ctx)
		if err != nil || len(statuses) != 1 {
			t.Fatalf("Status = %+v, err=%v", statuses, err)
		}
		if statuses[0].LockedBy == "" || statuses[0].LastRunAt == nil || statuses[0].NextRunAt == nil {
			t.Fatalf("expected populated lock metadata, got %+v", statuses[0])
		}
		wantNext := time.Date(2026, 6, 1, 12, 6, 0, 0, time.UTC)
		if !statuses[0].NextRunAt.Equal(wantNext) {
			t.Fatalf("NextRunAt = %s, want %s", statuses[0].NextRunAt, wantNext)
		}
	})
}

func TestSchedulerValidationAndEdgeCases(t *testing.T) {
	var nilSched *jobs.Scheduler
	if err := nilSched.Schedule("a", "* * * * *", "k", nil); err == nil {
		t.Fatal("expected error for nil Scheduler.Schedule")
	}
	if _, err := nilSched.Tick(context.Background()); !errors.Is(err, jobs.ErrNilConnection) {
		t.Fatalf("nil Scheduler.Tick err = %v, want ErrNilConnection", err)
	}
	if err := nilSched.Run(context.Background()); !errors.Is(err, jobs.ErrNilConnection) {
		t.Fatalf("nil Scheduler.Run err = %v, want ErrNilConnection", err)
	}

	s := jobs.NewScheduler(nil, nil)
	if err := s.Schedule("", "* * * * *", "k", nil); err == nil {
		t.Fatal("expected error for empty name")
	}
	if err := s.Schedule("n", "* * * * *", "", nil); err == nil {
		t.Fatal("expected error for empty kind")
	}
	if err := s.Schedule("n", "* * * * *", "k", nil, jobs.WithCronMaxAttempts(0)); err == nil {
		t.Fatal("expected error for max_attempts=0")
	}
	if err := s.Schedule("n", "* * * * *", "k", func() {}); err == nil {
		t.Fatal("expected error for unmarshalable payload")
	}
	if err := s.Schedule("n", "bad", "k", nil); !errors.Is(err, jobs.ErrInvalidCron) {
		t.Fatalf("expected ErrInvalidCron, got %v", err)
	}
	if err := s.Schedule("n", "@daily", "k", nil, jobs.WithCronPriority(5)); err != nil {
		t.Fatalf("valid Schedule failed: %v", err)
	}
	if err := s.Schedule("n", "@hourly", "k", nil); err == nil {
		t.Fatal("expected error for duplicate cron job name")
	}
	if list := s.Jobs(); len(list) != 1 || list[0].Name != "n" || list[0].Expr != "@daily" {
		t.Fatalf("unexpected Jobs(): %+v", list)
	}
}
