package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
)

// SSEOptions configures a Server-Sent Events stream served by Hub.ServeSSE.
type SSEOptions struct {
	// Heartbeat controls how often an idle stream sends `: keepalive\n\n`.
	// Zero uses the Hub's configured heartbeat; negative values disable
	// heartbeats for this stream.
	Heartbeat time.Duration

	// Retry sets the initial client reconnection delay sent as `retry: <ms>`.
	Retry time.Duration

	// Replay is invoked when the request supplies a non-empty Last-Event-ID
	// header, allowing the application to send missed events before live
	// delivery begins.
	Replay func(ctx context.Context, lastEventID string) ([]Event, error)

	// BufferSize optionally overrides the subscriber buffer capacity for this
	// stream (zero uses the Hub default).
	BufferSize int
}

var sseFieldSanitizer = strings.NewReplacer("\r", "", "\n", "", "\x00", "")

// ServeSSE configures resp for Server-Sent Events streaming on topic using
// cakehttp's post-middleware SetStreamHandler handoff. It subscribes immediately
// before headers are flushed so live events published after headers arrive are
// never missed, reads Last-Event-ID for optional Replay, flushes after every
// frame, emits periodic `: keepalive` heartbeats, and exits cleanly on client
// disconnect or server shutdown.
func (h *Hub) ServeSSE(req *cakehttp.ServerRequest, resp *cakehttp.Response, topic string, opts ...SSEOptions) error {
	if h == nil || h.closed.Load() {
		return ErrHubClosed
	}
	if req == nil {
		return ErrNilRequest
	}
	if resp == nil {
		return ErrNilResponse
	}
	if topic == "" {
		return ErrEmptyTopic
	}

	opt := mergeSSEOptions(opts)
	heartbeat := h.resolveHeartbeat(opt.Heartbeat)
	bufSize := h.bufferSize
	if opt.BufferSize > 0 {
		bufSize = opt.BufferSize
	}
	lastEventID := strings.TrimSpace(req.HeaderLine("Last-Event-ID"))

	ch, unsub, err := h.subscribeWithBuffer(req.Context(), topic, bufSize)
	if err != nil {
		return err
	}

	resp.Header().Set("Content-Type", "text/event-stream")
	resp.Header().Set("Cache-Control", "no-cache")
	resp.Header().Set("X-Accel-Buffering", "no")
	resp.SetDisableWriteTimeout(true)
	// Attach an io.Closer so Server releases the subscription even if post-middleware errors.
	resp.SetBodyStream(&unsubCloser{unsub: unsub})

	resp.SetStreamHandler(func(ctx context.Context, w http.ResponseWriter) error {
		defer unsub()
		return h.streamSSE(ctx, w, ch, opt, heartbeat, lastEventID)
	})
	return nil
}

// ServeSSEHandler creates a new *cakehttp.Response configured for SSE
// streaming on topic via ServeSSE.
func (h *Hub) ServeSSEHandler(req *cakehttp.ServerRequest, topic string, opts ...SSEOptions) (*cakehttp.Response, error) {
	resp := cakehttp.NewResponse()
	if err := h.ServeSSE(req, resp, topic, opts...); err != nil {
		return nil, err
	}
	return resp, nil
}

// SSEHandler returns a cakehttp.HandlerFunc that streams events for topic over SSE.
func (h *Hub) SSEHandler(topic string, opts ...SSEOptions) cakehttp.HandlerFunc {
	return func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return h.ServeSSEHandler(req, topic, opts...)
	}
}

func (h *Hub) resolveHeartbeat(override time.Duration) time.Duration {
	if override < 0 {
		return 0
	}
	if override > 0 {
		return override
	}
	return h.heartbeat
}

func mergeSSEOptions(opts []SSEOptions) SSEOptions {
	var merged SSEOptions
	for _, o := range opts {
		if o.Heartbeat != 0 {
			merged.Heartbeat = o.Heartbeat
		}
		if o.Retry != 0 {
			merged.Retry = o.Retry
		}
		if o.Replay != nil {
			merged.Replay = o.Replay
		}
		if o.BufferSize > 0 {
			merged.BufferSize = o.BufferSize
		}
	}
	return merged
}

func (h *Hub) streamSSE(
	ctx context.Context,
	w http.ResponseWriter,
	ch <-chan Event,
	opt SSEOptions,
	heartbeat time.Duration,
	lastEventID string,
) error {
	if opt.Retry > 0 {
		if err := writeSSERetry(w, opt.Retry); err != nil {
			return ignoreCancelledError(ctx, err)
		}
	}

	var seenIDs map[string]struct{}
	if lastEventID != "" && opt.Replay != nil {
		replayed, err := opt.Replay(ctx, lastEventID)
		if err != nil {
			return ignoreCancelledError(ctx, err)
		}
		if len(replayed) > 0 {
			seenIDs = make(map[string]struct{}, len(replayed))
			for _, ev := range replayed {
				if ctx.Err() != nil {
					return nil
				}
				if ev.ID != "" {
					seenIDs[ev.ID] = struct{}{}
				}
				if err := writeSSEEvent(w, ev); err != nil {
					return ignoreCancelledError(ctx, err)
				}
			}
		}
	}

	var (
		timer      *time.Timer
		heartbeatC <-chan time.Time
	)
	if heartbeat > 0 {
		timer = time.NewTimer(heartbeat)
		defer timer.Stop()
		heartbeatC = timer.C
	}

	for {
		select {
		case <-ctx.Done():
			return nil
		case ev, ok := <-ch:
			if !ok || ctx.Err() != nil {
				return nil
			}
			if ev.ID != "" && len(seenIDs) > 0 {
				if _, dup := seenIDs[ev.ID]; dup {
					delete(seenIDs, ev.ID)
					continue
				}
			}
			if err := writeSSEEvent(w, ev); err != nil {
				return ignoreCancelledError(ctx, err)
			}
			if timer != nil {
				timer.Reset(heartbeat)
			}
		case <-heartbeatC:
			if ctx.Err() != nil {
				return nil
			}
			if err := writeSSEComment(w, "keepalive"); err != nil {
				return ignoreCancelledError(ctx, err)
			}
			timer.Reset(heartbeat)
		}
	}
}

func ignoreCancelledError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return nil
	}
	return err
}

// FormatEvent encodes ev into a valid Server-Sent Events wire frame terminated
// by a blank line (\n\n).
func FormatEvent(ev Event) ([]byte, error) {
	var buf bytes.Buffer
	if ev.ID != "" {
		buf.WriteString("id: ")
		buf.WriteString(sseFieldSanitizer.Replace(ev.ID))
		buf.WriteByte('\n')
	}
	if ev.Name != "" {
		buf.WriteString("event: ")
		buf.WriteString(sseFieldSanitizer.Replace(ev.Name))
		buf.WriteByte('\n')
	}
	if ev.Retry > 0 {
		buf.WriteString("retry: ")
		buf.WriteString(strconv.FormatInt(max(ev.Retry.Milliseconds(), 1), 10))
		buf.WriteByte('\n')
	}

	payload, err := encodeEventData(ev.Data)
	if err != nil {
		return nil, err
	}
	normalized := strings.ReplaceAll(strings.ReplaceAll(payload, "\r\n", "\n"), "\r", "\n")
	for line := range strings.SplitSeq(normalized, "\n") {
		buf.WriteString("data: ")
		buf.WriteString(line)
		buf.WriteByte('\n')
	}
	buf.WriteByte('\n')
	return buf.Bytes(), nil
}

func encodeEventData(data any) (string, error) {
	switch v := data.(type) {
	case nil:
		return "", nil
	case string:
		return v, nil
	case []byte:
		return string(v), nil
	case json.RawMessage:
		return string(v), nil
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return "", err
		}
		return string(raw), nil
	}
}

func writeSSEEvent(w http.ResponseWriter, ev Event) error {
	frame, err := FormatEvent(ev)
	if err != nil {
		return err
	}
	if _, err := w.Write(frame); err != nil {
		return err
	}
	return flushResponseWriter(w)
}

func writeSSERetry(w http.ResponseWriter, retry time.Duration) error {
	line := "retry: " + strconv.FormatInt(max(retry.Milliseconds(), 1), 10) + "\n\n"
	if _, err := io.WriteString(w, line); err != nil {
		return err
	}
	return flushResponseWriter(w)
}

func writeSSEComment(w http.ResponseWriter, text string) error {
	line := ": " + sseFieldSanitizer.Replace(text) + "\n\n"
	if _, err := io.WriteString(w, line); err != nil {
		return err
	}
	return flushResponseWriter(w)
}

func flushResponseWriter(w http.ResponseWriter) error {
	err := http.NewResponseController(w).Flush()
	if errors.Is(err, http.ErrNotSupported) {
		if fl, ok := w.(http.Flusher); ok {
			fl.Flush()
		}
		return nil
	}
	return err
}

type unsubCloser struct {
	unsub func()
}

func (u *unsubCloser) Read([]byte) (int, error) { return 0, io.EOF }

func (u *unsubCloser) Close() error {
	if u.unsub != nil {
		u.unsub()
	}
	return nil
}
