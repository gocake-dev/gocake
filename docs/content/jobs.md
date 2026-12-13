---
title: "Background Jobs"
linkTitle: "Jobs"
group: "Digging Deeper"
weight: 50
description: "Pure-Go, DB-backed background job queue across SQLite, PostgreSQL, and MySQL/MariaDB with typed handlers, transactional enqueueing, deduplication, retries, and stale-lock recovery."
---

The package `github.com/gocake-dev/gocake/jobs` provides a pure-Go, zero-Redis,
database-backed background job queue supporting SQLite, PostgreSQL, and
MySQL/MariaDB.

| Feature | API |
|---|---|
| Schema & migrations | `jobs.EnsureSchema`, `jobs.Migrations`, `jobs.MigrationSource` |
| Typed handler registry | `jobs.NewRegistry`, `jobs.Register[P]`, `Has`, `Kinds` |
| Enqueueing & transactions | `jobs.NewQueue`, `Queue.Enqueue`, `Queue.EnqueueTx`, `database.Connection.Transactional` |
| Enqueue options | `WithQueue`, `WithPriority`, `WithMaxAttempts`, `WithDelay`, `WithRunAt`, `WithUniqueKey` |
| Worker & lifecycle | `jobs.NewWorker`, `Worker.Run`, `ProcessOne`, `ProcessAll`, `ReapStale`, `jobs.Discard` |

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
