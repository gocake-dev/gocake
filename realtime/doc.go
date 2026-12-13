// Package realtime provides pub/sub event delivery and pure-Go Server-Sent
// Events (SSE) streaming on top of GoCake's cakehttp post-middleware streaming
// handoff.
//
// It includes:
//   - Event and Broker abstractions alongside Hub fan-out management.
//   - Three built-in brokers: MemoryBroker (in-process bounded buffers),
//     PostgresBroker (pgx LISTEN/NOTIFY with reconnect and JSON topic framing),
//     and DBPollBroker (database-backed polling across SQLite, MySQL/MariaDB,
//     and PostgreSQL via EnsureSchema and migrations).
//   - Pure-Go SSE streaming via Hub.ServeSSE and Hub.ServeSSEHandler with
//     Last-Event-ID replay, multi-line data framing, keepalive heartbeats,
//     and graceful context/server shutdown handling.
package realtime
