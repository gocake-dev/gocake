// Package realtime provides pub/sub event delivery, pure-Go Server-Sent
// Events (SSE) streaming, and RFC 6455 WebSocket support on top of GoCake's
// cakehttp post-middleware streaming and upgrade handoffs.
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
//   - Hardened WebSockets via Hub.ServeWebSocket, Hub.ServeWebSocketHandler,
//     and Hub.WebSocketHandler backed by github.com/coder/websocket, featuring
//     strict CSWSH Origin validation, bounded message sizes, mutex-serialized
//     JSON writes, Hub topic subscriptions, automatic ping/pong keepalives,
//     and graceful StatusGoingAway shutdown draining.
package realtime
