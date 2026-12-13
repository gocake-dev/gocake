// Package jobs provides a pure-Go, zero-Redis, database-backed background
// job queue supporting SQLite, MySQL/MariaDB, and PostgreSQL.
//
// It builds directly on GoCake's database and migrations packages:
//   - Schema & migrations via CreateJobsTable, CreateCronLocksTable, Migrations, MigrationSource, and EnsureSchema.
//   - Typed handler registration via Registry, NewRegistry, and Register.
//   - Transactional enqueueing via Queue.Enqueue, Queue.EnqueueTx, and database.Connection.Transactional.
//   - Dialect-aware atomic job claiming, exponential backoff with jitter, Discard dead-lettering,
//     stale-lock reaping (ReapStale), and graceful shutdown via Worker.
//   - Declarative cron scheduling with distributed DB lease locks via Scheduler.
//   - Worker/status/retry-dead CLI commands via AddCommands, single-binary coordination
//     via RunEmbedded, and deterministic test draining via RunAllPending.
package jobs
