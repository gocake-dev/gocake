package realtime

import "errors"

var (
	// ErrEmptyTopic is returned when Publish, Subscribe, or ServeSSE is called
	// with an empty topic name.
	ErrEmptyTopic = errors.New("realtime: topic must not be empty")

	// ErrHubClosed is returned when operations are invoked on a closed Hub.
	ErrHubClosed = errors.New("realtime: hub is closed")

	// ErrBrokerClosed is returned when operations are invoked on a closed Broker.
	ErrBrokerClosed = errors.New("realtime: broker is closed")

	// ErrNilConnection is returned when a DBPollBroker or schema helper is
	// called with a nil *database.Connection.
	ErrNilConnection = errors.New("realtime: database connection is nil")

	// ErrNilRequest is returned when ServeSSE or ServeWebSocket is called with a nil request.
	ErrNilRequest = errors.New("realtime: request is nil")

	// ErrNilResponse is returned when ServeSSE or ServeWebSocket is called with a nil response.
	ErrNilResponse = errors.New("realtime: response is nil")

	// ErrNilHandler is returned when ServeWebSocket is called with a nil WebSocketHandler.
	ErrNilHandler = errors.New("realtime: websocket handler is nil")

	// ErrOriginNotAllowed is returned when a WebSocket handshake request's Origin
	// fails strict origin validation.
	ErrOriginNotAllowed = errors.New("realtime: websocket origin not allowed")

	// ErrInvalidWebSocketOption is returned when WebSocketOptions or App.fullBaseUrl
	// contains an invalid configuration value.
	ErrInvalidWebSocketOption = errors.New("realtime: invalid websocket option")

	// ErrPingTimeout is returned when a WebSocket peer fails to reply to a ping frame
	// within PongTimeout.
	ErrPingTimeout = errors.New("realtime: websocket ping timeout")

	// ErrMissingPostgresDSN is returned when NewPostgresBroker is called with an
	// empty DSN.
	ErrMissingPostgresDSN = errors.New("realtime: postgres DSN must not be empty")

	// ErrInvalidPostgresChannel is returned when the configured PostgreSQL
	// LISTEN/NOTIFY channel name is empty, too long, or contains unsafe characters.
	ErrInvalidPostgresChannel = errors.New("realtime: invalid postgres channel name")
)
