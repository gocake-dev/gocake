// Package jobs provides a pure-Go, zero-Redis, database-backed background
// job queue supporting SQLite, MySQL/MariaDB, and PostgreSQL.
//
// It builds directly on GoCake's database and migrations packages:
//   - Schema & migrations via CreateJobsTable, Migrations, MigrationSource, and EnsureSchema.
//   - Typed handler registration via Registry, NewRegistry, and Register.
//   - Transactional enqueueing via Queue.Enqueue, Queue.EnqueueTx, and database.Connection.Transactional.
//   - Dialect-aware atomic job claiming, exponential backoff with jitter, Discard dead-lettering,
//     stale-lock reaping (ReapStale), and graceful shutdown via Worker.
package jobs
