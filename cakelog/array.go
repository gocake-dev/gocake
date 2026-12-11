package cakelog

import (
	"context"
	"log/slog"
	"slices"
	"sync"
)

// ArrayLog captures formatted messages in memory. Its zero value is ready to use.
// Set Formatter before sharing the engine between goroutines.
type ArrayLog struct {
	Formatter Formatter
	mu        sync.Mutex
	messages  []string
}

// Enabled accepts every severity. The facade applies configured level and scope filters.
func (*ArrayLog) Enabled(context.Context, slog.Level) bool { return true }

// Handle appends one formatted message to the capture.
func (a *ArrayLog) Handle(ctx context.Context, r slog.Record) error {
	f := a.Formatter
	if f == nil {
		f = DefaultFormatter{OmitDate: true}
	}
	s, err := formatRecord(ctx, f, r)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.messages = append(a.messages, s)
	return nil
}

// Read returns an independent snapshot in insertion order.
func (a *ArrayLog) Read() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.messages)
}

// Clear removes all captured messages.
func (a *ArrayLog) Clear() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.messages = nil
}
