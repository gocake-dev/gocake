// Package jobssamples holds compiled and tested samples for the jobs documentation page.
package jobssamples

import (
	"context"
	"errors"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/jobs"
)

// WelcomeEmail is the typed JSON payload for welcome email jobs.
type WelcomeEmail struct {
	UserID int64  `json:"user_id"`
	Email  string `json:"email"`
}

// SetupAndProcessJobs ensures the jobs schema, registers a typed handler,
// enqueues a deduplicated job, and drains the queue synchronously.
func SetupAndProcessJobs(ctx context.Context, conn *database.Connection, send func(context.Context, WelcomeEmail) error) (int, error) {
	if err := jobs.EnsureSchema(ctx, conn); err != nil {
		return 0, err
	}

	reg := jobs.NewRegistry()
	jobs.Register(reg, "email.welcome", func(ctx context.Context, payload WelcomeEmail) error {
		if payload.Email == "" {
			return jobs.Discard(errors.New("missing recipient email"))
		}
		return send(ctx, payload)
	})

	queue := jobs.NewQueue(conn)
	err := conn.Transactional(ctx, func(txCtx context.Context) error {
		_, err := queue.Enqueue(txCtx, "email.welcome", WelcomeEmail{
			UserID: 42,
			Email:  "ada@example.com",
		}, jobs.WithPriority(10), jobs.WithUniqueKey("welcome:42"))
		return err
	})
	if err != nil {
		return 0, err
	}

	worker := jobs.NewWorker(conn, reg,
		jobs.WithConcurrency(4),
		jobs.WithVisibilityTimeout(5*time.Minute),
	)
	return worker.ProcessAll(ctx)
}

// DigestPayload is the typed payload enqueued by the daily digest cron job.
type DigestPayload struct {
	Edition string `json:"edition"`
}

// SetupCronScheduler configures a Scheduler with timezone-aware cron and
// interval schedules backed by distributed DB locks in gocake_cron_locks.
func SetupCronScheduler(conn *database.Connection, clock func() time.Time) (*jobs.Scheduler, error) {
	ny, err := time.LoadLocation("America/New_York")
	if err != nil {
		return nil, err
	}

	sched := jobs.NewScheduler(conn, jobs.NewQueue(conn, jobs.WithClock(clock)),
		jobs.WithSchedulerClock(clock),
	)
	if err := sched.Schedule(
		"daily-digest",
		"0 9 * * *",
		"digest.send",
		DigestPayload{Edition: "morning"},
		jobs.WithTimezone(ny),
		jobs.WithCronQueue("mailers"),
		jobs.WithCronUniqueKey("digest:morning"),
	); err != nil {
		return nil, err
	}
	if err := sched.Schedule("heartbeat", "@every 30s", "health.ping", nil); err != nil {
		return nil, err
	}
	return sched, nil
}

// RegisterJobsCLI attaches `jobs work`, `jobs status`, and `jobs retry-dead`
// to a console CommandCollection.
func RegisterJobsCLI(commands *console.CommandCollection, conn *database.Connection, reg *jobs.Registry, sched *jobs.Scheduler) *console.CommandCollection {
	return jobs.AddCommands(commands, conn, reg, sched)
}

// RunEmbeddedWorker runs the job worker and optional cron scheduler together
// inside a single binary and drains in-flight jobs on ctx cancellation.
func RunEmbeddedWorker(ctx context.Context, conn *database.Connection, reg *jobs.Registry, sched *jobs.Scheduler) error {
	return jobs.RunEmbedded(ctx, conn, reg, sched,
		jobs.WithWorkerQueues("default", "mailers"),
		jobs.WithConcurrency(4),
		jobs.WithPollInterval(500*time.Millisecond),
	)
}

// DrainPendingInTest drains all currently ready jobs synchronously in tests.
func DrainPendingInTest(ctx context.Context, conn *database.Connection, reg *jobs.Registry) (int, error) {
	return jobs.RunAllPending(ctx, conn, reg, jobs.WithWorkerQueues("default", "mailers"))
}

// Application is an application whose `cake server` runs the job worker.
type Application struct {
	cakehttp.BaseApplication
	conn *database.Connection
	jobs *jobs.Registry
}

// RunBackground runs the job worker beside the HTTP server of `cake server`.
func (a *Application) RunBackground(ctx context.Context) error {
	return jobs.RunEmbedded(ctx, a.conn, a.jobs, nil, jobs.WithPollInterval(time.Second))
}

var _ command.BackgroundRunner = (*Application)(nil)
