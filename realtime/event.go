package realtime

import "time"

// Event represents a message published through a Broker/Hub and optionally
// streamed over Server-Sent Events (SSE).
type Event struct {
	ID        string        `json:"id,omitempty"`
	Name      string        `json:"name,omitempty"`
	Data      any           `json:"data,omitempty"`
	Retry     time.Duration `json:"retry,omitempty"`
	Timestamp time.Time     `json:"timestamp,omitempty"`
}
