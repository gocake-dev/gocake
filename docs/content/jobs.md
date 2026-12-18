---
title: "Background Jobs"
linkTitle: "Jobs"
group: "Digging Deeper"
weight: 50
description: "Pure-Go, DB-backed background job queue across SQLite, PostgreSQL, and MySQL/MariaDB with typed handlers, transactional enqueueing, declarative cron scheduling, distributed DB lease locks, CLI commands, and embedded worker mode."
---

The package `github.com/gocake-dev/gocake/jobs` provides a pure-Go, zero-Redis,
database-backed background job queue and cron scheduler supporting SQLite,
PostgreSQL, and MySQL/MariaDB.

| Feature | API |
|---|---|
| Schema & migrations | `jobs.EnsureSchema`, `jobs.Migrations`, `jobs.MigrationSource`, `jobs.RegisterMigrations`, `jobs.CreateCronLocksTable` |
| Typed handler registry | `jobs.NewRegistry`, `jobs.Register[P]`, `Has`, `Kinds` |
| Enqueueing & transactions | `jobs.NewQueue`, `Queue.Enqueue`, `Queue.EnqueueTx`, `database.Connection.Transactional` |
| Enqueue options | `WithQueue`, `WithPriority`, `WithMaxAttempts`, `WithDelay`, `WithRunAt`, `WithUniqueKey` |
| Worker & lifecycle | `jobs.NewWorker`, `Worker.Run`, `ProcessOne`, `ProcessAll`, `ReapStale`, `jobs.Discard` |
| Declarative cron scheduler | `jobs.NewScheduler`, `Scheduler.Schedule`, `Tick`, `Run`, `WithTimezone`, `WithCronQueue`, `WithCronUniqueKey` |
| CLI commands | `jobs.AddCommands` (`jobs work`, `jobs status`, `jobs retry-dead`) |
| Embedded & test helpers | `jobs.RunEmbedded`, `jobs.RunAllPending` |

An application that keeps one migration source registers the job tables
in it with `jobs.RegisterMigrations(src)`, beside
`authentication.RegisterTokenMigrations` and
`realtime.RegisterMigrations`: the versions of the packages' migrations
are distinct, so one source holds them all.

## Registering handlers, enqueueing, and processing jobs

Handlers are registered with a typed payload struct using `jobs.Register`.
Calls to `Queue.Enqueue` inside `conn.Transactional` commit or roll back
atomically with your business writes, and `Worker.ProcessAll` (or `Worker.Run`)
claims ready jobs atomically using dialect-appropriate locking (`FOR UPDATE SKIP LOCKED`
on PostgreSQL and MySQL/MariaDB, serialized immediate transactions on SQLite):

```go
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
```

## Declarative cron scheduling

`jobs.Scheduler` supports standard 5-field cron expressions (`minute hour dom
month dow` with `*`, `*/N`, ranges `A-B`, and lists `1,2,3`), macros (`@hourly`,
`@daily`, `@midnight`, `@weekly`, `@monthly`), and interval schedules (`@every
<duration>`).

Before enqueueing a tick, `Scheduler` atomically claims and advances the
corresponding row in `gocake_cron_locks` inside a database transaction
(`BEGIN IMMEDIATE` on SQLite, `SELECT ... FOR UPDATE` on PostgreSQL and
MySQL/MariaDB), so concurrent scheduler instances racing on the same tick
enqueue the job **exactly once**:

```go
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
```

## Worker CLI commands and embedded mode

Register `jobs work`, `jobs status`, and `jobs retry-dead` on your application's
`console.CommandCollection` using `jobs.AddCommands` (or `command.AddJobsCommands`):

```go
// RegisterJobsCLI attaches `jobs work`, `jobs status`, and `jobs retry-dead`
// to a console CommandCollection.
func RegisterJobsCLI(commands *console.CommandCollection, conn *database.Connection, reg *jobs.Registry, sched *jobs.Scheduler) *console.CommandCollection {
	return jobs.AddCommands(commands, conn, reg, sched)
}
```

Run workers from the command line or inspect/requeue dead jobs:

```shell
# Run worker and optional cron scheduler until SIGINT/SIGTERM
cake jobs work --queues=default,mailers --concurrency=4 --poll=1s

# Evaluate due cron ticks and drain ready jobs once (useful in scripts/CI)
cake jobs work --once

# Inspect queue counts and scheduled cron jobs (table or JSON)
cake jobs status
cake jobs status --queue=mailers --json

# Reset dead jobs back to pending (attempt=0, run_at=now)
cake jobs retry-dead --id=42
cake jobs retry-dead --queue=mailers
cake jobs retry-dead --all
```

For single-binary deployments that run workers and cron scheduling alongside
your HTTP server without a separate worker process, call `jobs.RunEmbedded`:

```go
// RunEmbeddedWorker runs the job worker and optional cron scheduler together
// inside a single binary and drains in-flight jobs on ctx cancellation.
func RunEmbeddedWorker(ctx context.Context, conn *database.Connection, reg *jobs.Registry, sched *jobs.Scheduler) error {
	return jobs.RunEmbedded(ctx, conn, reg, sched,
		jobs.WithWorkerQueues("default", "mailers"),
		jobs.WithConcurrency(4),
		jobs.WithPollInterval(500*time.Millisecond),
	)
}
```

To have `cake server` (and `cake dev`) run them, implement
`command.BackgroundRunner` on the application. The server command calls
`RunBackground` in its own goroutine, cancels its context when the server
stops, and waits for it to return, so in-flight jobs drain. An error it returns
while the server runs stops the server and fails the command:

```go
// RunBackground runs the job worker beside the HTTP server of `cake server`.
func (a *Application) RunBackground(ctx context.Context) error {
	return jobs.RunEmbedded(ctx, a.conn, a.jobs, nil, jobs.WithPollInterval(time.Second))
}
```

## Deterministic test helper

In integration tests, use `jobs.RunAllPending` to drain all currently ready jobs
synchronously without starting background polling goroutines:

```go
// DrainPendingInTest drains all currently ready jobs synchronously in tests.
func DrainPendingInTest(ctx context.Context, conn *database.Connection, reg *jobs.Registry) (int, error) {
	return jobs.RunAllPending(ctx, conn, reg, jobs.WithWorkerQueues("default", "mailers"))
}
```
