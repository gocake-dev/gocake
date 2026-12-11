package dbtest

import (
	"context"
	"log/slog"
	"sync"
)

// RecordingHandler keeps the records logged through it.
type RecordingHandler struct {
	Mu      sync.Mutex
	Records []slog.Record
}

func (h *RecordingHandler) Enabled(context.Context, slog.Level) bool { return true }

func (h *RecordingHandler) Handle(_ context.Context, r slog.Record) error {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	h.Records = append(h.Records, r.Clone())
	return nil
}

func (h *RecordingHandler) WithAttrs([]slog.Attr) slog.Handler { return h }

func (h *RecordingHandler) WithGroup(string) slog.Handler { return h }

// Messages returns the messages logged so far, prefixed with the level as
// CakePHP's ArrayLog writes them ("debug: ...").
func (h *RecordingHandler) Messages() []string {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	out := make([]string, len(h.Records))
	for i, r := range h.Records {
		if r.Level != slog.LevelDebug {
			out[i] = r.Level.String() + ": " + r.Message
			continue
		}
		out[i] = "debug: " + r.Message
	}
	return out
}

// Attr returns the attribute key of the record i.
func (h *RecordingHandler) Attr(i int, key string) any {
	h.Mu.Lock()
	defer h.Mu.Unlock()
	var v any
	h.Records[i].Attrs(func(a slog.Attr) bool {
		if a.Key == key {
			v = a.Value.Any()
			return false
		}
		return true
	})
	return v
}
