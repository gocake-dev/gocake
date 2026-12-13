package cakehttp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"maps"
	"net/http"
	"slices"

	"github.com/gocake-dev/gocake/core"
)

// ErrInvalidStreamOption is returned when streaming options (flushEvery, format)
// fail validation.
var ErrInvalidStreamOption = errors.New("invalid stream option")

const (
	// JsonStreamFormatJSON streams a standard JSON array (or object with root/envelope).
	JsonStreamFormatJSON = "json"
	// JsonStreamFormatNDJSON streams newline-delimited JSON objects.
	JsonStreamFormatNDJSON = "ndjson"
)

// StreamOptions configures AbstractStreamResponse-style streaming behavior.
type StreamOptions struct {
	// FlushEvery flushes after every N streamed items (default 1 when HasFlushEvery is false).
	FlushEvery    int
	HasFlushEvery bool
	// OnFlush is invoked whenever a flush occurs (optional, useful for testing or http.Flusher).
	OnFlush func()
	// Logger receives formatted encoding errors (optional).
	Logger func(message string)
	// DisableWriteTimeout clears the HTTP write deadline before streaming
	// (defaults to true when nil).
	DisableWriteTimeout *bool
}

func normalizeBaseStreamOptions(opts StreamOptions) (StreamOptions, error) {
	if !opts.HasFlushEvery && opts.FlushEvery == 0 {
		opts.FlushEvery = 1
		opts.HasFlushEvery = true
	}
	if opts.FlushEvery < 1 {
		return opts, fmt.Errorf("%w: `flushEvery` must be an integer greater than or equal to 1", ErrInvalidStreamOption)
	}
	return opts, nil
}

// StreamResponse ports CakePHP's Http\Response\AbstractStreamResponse, managing
// streaming headers, flush batching, error logging, and immutable option updates.
type StreamResponse struct {
	*Response
	contentTypeFn func(StreamOptions) string
	streamFn      func(s *StreamResponse, w io.Writer) error
	options       StreamOptions
	rowsSince     int
	className     string
}

// NewStreamResponse constructs a StreamResponse with custom content-type and write callbacks.
func NewStreamResponse(
	className string,
	contentTypeFn func(StreamOptions) string,
	streamFn func(s *StreamResponse, w io.Writer) error,
	opts StreamOptions,
) (*StreamResponse, error) {
	norm, err := normalizeBaseStreamOptions(opts)
	if err != nil {
		return nil, err
	}
	sr := &StreamResponse{
		Response:      NewResponse(),
		contentTypeFn: contentTypeFn,
		streamFn:      streamFn,
		options:       norm,
		className:     className,
	}
	disableTimeout := true
	if norm.DisableWriteTimeout != nil {
		disableTimeout = *norm.DisableWriteTimeout
	}
	sr.SetDisableWriteTimeout(disableTimeout)
	sr.applyStreamingHeaders()
	sr.rebuildBody()
	return sr, nil
}

func (s *StreamResponse) applyStreamingHeaders() {
	charset, _ := core.AppConfig().Read("App.encoding").(string)
	if charset == "" {
		charset = "UTF-8"
	}
	ct := s.contentTypeFn(s.options) + "; charset=" + charset
	s.Response.Header().Set("Content-Type", ct)
	s.Response.Header().Set("X-Accel-Buffering", "no")
}

func (s *StreamResponse) rebuildBody() {
	s.Response = s.WithBody(NewCallbackStream(func(w io.Writer) error {
		s.rowsSince = 0
		return s.streamFn(s, w)
	}))
}

// Output writes data to w without flushing.
func (s *StreamResponse) Output(w io.Writer, data string) error {
	_, err := io.WriteString(w, data)
	return err
}

// OutputAndFlush writes data to w and flushes when the FlushEvery threshold is
// reached or force is true.
func (s *StreamResponse) OutputAndFlush(w io.Writer, data string, force bool) error {
	if _, err := io.WriteString(w, data); err != nil {
		return err
	}
	s.rowsSince++
	if force || s.rowsSince >= s.options.FlushEvery {
		s.Flush(w)
	}
	return nil
}

// Flush flushes w (via ResponseController or http.Flusher) and calls OnFlush if set.
func (s *StreamResponse) Flush(w io.Writer) {
	if rw, ok := w.(http.ResponseWriter); ok {
		_ = http.NewResponseController(rw).Flush()
	} else if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	if s.options.OnFlush != nil {
		s.options.OnFlush()
	}
	s.rowsSince = 0
}

// LogStreamError records an encoding error including subclass name and item index.
func (s *StreamResponse) LogStreamError(message string, index int) {
	if s.options.Logger != nil {
		name := s.className
		if name == "" {
			name = "StreamResponse"
		}
		s.options.Logger(fmt.Sprintf("%s encoding failed at index %d: %s", name, index, message))
	}
}

// StreamOptions returns the active StreamOptions.
func (s *StreamResponse) StreamOptions() StreamOptions { return s.options }

// WithStreamOptions returns a cloned StreamResponse with updated options and a
// rebuilt streaming callback.
func (s *StreamResponse) WithStreamOptions(opts StreamOptions) (*StreamResponse, error) {
	merged := s.options
	if opts.HasFlushEvery || opts.FlushEvery != 0 {
		merged.FlushEvery = opts.FlushEvery
		merged.HasFlushEvery = true
	}
	if opts.OnFlush != nil {
		merged.OnFlush = opts.OnFlush
	}
	if opts.Logger != nil {
		merged.Logger = opts.Logger
	}
	if opts.DisableWriteTimeout != nil {
		merged.DisableWriteTimeout = opts.DisableWriteTimeout
	}
	norm, err := normalizeBaseStreamOptions(merged)
	if err != nil {
		return nil, err
	}
	cp := &StreamResponse{
		Response:      s.clone(),
		contentTypeFn: s.contentTypeFn,
		streamFn:      s.streamFn,
		options:       norm,
		className:     s.className,
	}
	if opts.DisableWriteTimeout != nil {
		cp.SetDisableWriteTimeout(*opts.DisableWriteTimeout)
	}
	cp.applyStreamingHeaders()
	cp.rebuildBody()
	return cp, nil
}

// JsonStreamOptions configures JsonStreamResponse, porting CakePHP's
// Http\Response\JsonStreamResponse options.
type JsonStreamOptions struct {
	Root                string
	HasRoot             bool
	Envelope            map[string]any
	DataKey             string
	Format              string
	Transform           func(any) any
	PrettyPrint         *bool
	EscapeHTML          *bool
	FlushEvery          int
	HasFlushEvery       bool
	OnFlush             func()
	Logger              func(message string)
	DisableWriteTimeout *bool
}

// JsonStreamResponse ports CakePHP's Http\Response\JsonStreamResponse,
// streaming an iterable sequence of items as JSON or NDJSON.
type JsonStreamResponse struct {
	*Response
	seq     iter.Seq[any]
	opts    JsonStreamOptions
	rows    int
	flushed int
}

// NewJsonStreamResponse creates a JsonStreamResponse from a slice of items.
func NewJsonStreamResponse(items []any, opts JsonStreamOptions) (*JsonStreamResponse, error) {
	return NewJsonStreamResponseSeq(slices.Values(items), opts)
}

// NewJsonStreamResponseSeq creates a JsonStreamResponse from an iter.Seq[any] generator.
func NewJsonStreamResponseSeq(seq iter.Seq[any], opts JsonStreamOptions) (*JsonStreamResponse, error) {
	norm, err := normalizeJsonStreamOptions(opts, opts)
	if err != nil {
		return nil, err
	}
	r := &JsonStreamResponse{
		Response: NewResponse(),
		seq:      seq,
		opts:     norm,
	}
	disableTimeout := true
	if norm.DisableWriteTimeout != nil {
		disableTimeout = *norm.DisableWriteTimeout
	}
	r.SetDisableWriteTimeout(disableTimeout)
	r.applyHeaders()
	r.rebuildBody()
	return r, nil
}

func normalizeJsonStreamOptions(merged, explicit JsonStreamOptions) (JsonStreamOptions, error) {
	if merged.Format == "" {
		merged.Format = JsonStreamFormatJSON
	}
	if merged.Format != JsonStreamFormatJSON && merged.Format != JsonStreamFormatNDJSON {
		return merged, fmt.Errorf("%w: Invalid format `%s`. Supported formats are: %s, %s",
			ErrInvalidStreamOption, merged.Format, JsonStreamFormatJSON, JsonStreamFormatNDJSON)
	}
	if merged.DataKey == "" {
		merged.DataKey = "data"
	}
	if !merged.HasFlushEvery && merged.FlushEvery == 0 {
		merged.FlushEvery = 1
		merged.HasFlushEvery = true
	}
	if merged.FlushEvery < 1 {
		return merged, fmt.Errorf("%w: `flushEvery` must be an integer greater than or equal to 1", ErrInvalidStreamOption)
	}
	if explicit.PrettyPrint == nil && merged.PrettyPrint == nil {
		if debugOn, _ := core.AppConfig().Read("debug").(bool); debugOn {
			t := true
			merged.PrettyPrint = &t
		}
	}
	if merged.Envelope != nil {
		merged.Envelope = cloneAnyMap(merged.Envelope)
	}
	return merged, nil
}

func (r *JsonStreamResponse) contentType() string {
	if r.opts.Format == JsonStreamFormatNDJSON {
		return "application/x-ndjson"
	}
	return "application/json"
}

func (r *JsonStreamResponse) applyHeaders() {
	charset, _ := core.AppConfig().Read("App.encoding").(string)
	if charset == "" {
		charset = "UTF-8"
	}
	r.Response.Header().Set("Content-Type", r.contentType()+"; charset="+charset)
	r.Response.Header().Set("X-Accel-Buffering", "no")
}

func (r *JsonStreamResponse) rebuildBody() {
	r.Response = r.WithBody(NewCallbackStream(func(w io.Writer) error {
		return r.StreamTo(w)
	}))
}

// StreamOptions returns the active JsonStreamOptions.
func (r *JsonStreamResponse) StreamOptions() JsonStreamOptions { return r.opts }

// WithStreamOptions returns an immutable copy with updated options, rebuilt
// Content-Type header, and rebuilt stream callback.
func (r *JsonStreamResponse) WithStreamOptions(opts JsonStreamOptions) (*JsonStreamResponse, error) {
	merged := r.opts
	if opts.Root != "" || opts.HasRoot {
		merged.Root = opts.Root
		merged.HasRoot = true
	}
	if opts.Envelope != nil {
		merged.Envelope = cloneAnyMap(opts.Envelope)
	}
	if opts.DataKey != "" {
		merged.DataKey = opts.DataKey
	}
	if opts.Format != "" {
		merged.Format = opts.Format
	}
	if opts.Transform != nil {
		merged.Transform = opts.Transform
	}
	if opts.PrettyPrint != nil {
		merged.PrettyPrint = opts.PrettyPrint
	}
	if opts.EscapeHTML != nil {
		merged.EscapeHTML = opts.EscapeHTML
	}
	if opts.HasFlushEvery || opts.FlushEvery != 0 {
		merged.FlushEvery = opts.FlushEvery
		merged.HasFlushEvery = true
	}
	if opts.OnFlush != nil {
		merged.OnFlush = opts.OnFlush
	}
	if opts.Logger != nil {
		merged.Logger = opts.Logger
	}
	if opts.DisableWriteTimeout != nil {
		merged.DisableWriteTimeout = opts.DisableWriteTimeout
	}
	norm, err := normalizeJsonStreamOptions(merged, opts)
	if err != nil {
		return nil, err
	}
	cp := &JsonStreamResponse{
		Response: r.clone(),
		seq:      r.seq,
		opts:     norm,
	}
	if opts.DisableWriteTimeout != nil {
		cp.SetDisableWriteTimeout(*opts.DisableWriteTimeout)
	}
	cp.applyHeaders()
	cp.rebuildBody()
	return cp, nil
}

// StreamTo streams the JSON or NDJSON payload to w.
func (r *JsonStreamResponse) StreamTo(w io.Writer) error {
	r.rows = 0
	r.flushed = 0
	if r.opts.Format == JsonStreamFormatNDJSON {
		return r.streamNDJSON(w)
	}
	return r.streamJSON(w)
}

func (r *JsonStreamResponse) encodeValue(v any) (string, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	escapeHTML := true
	if r.opts.EscapeHTML != nil {
		escapeHTML = *r.opts.EscapeHTML
	}
	enc.SetEscapeHTML(escapeHTML)
	if r.opts.PrettyPrint != nil && *r.opts.PrettyPrint {
		enc.SetIndent("", "    ")
	}
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return string(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}

func (r *JsonStreamResponse) encodeItem(item any, index int) (string, error) {
	if r.opts.Transform != nil {
		item = r.opts.Transform(item)
	}
	encoded, err := r.encodeValue(item)
	if err != nil {
		if r.opts.Logger != nil {
			r.opts.Logger(fmt.Sprintf("JsonStreamResponse encoding failed at index %d: %s", index, err.Error()))
		}
		return "", err
	}
	return encoded, nil
}

func (r *JsonStreamResponse) outputAndFlush(w io.Writer, data string, force bool) error {
	if _, err := io.WriteString(w, data); err != nil {
		return err
	}
	r.rows++
	if force || r.rows >= r.opts.FlushEvery {
		r.flush(w)
	}
	return nil
}

func (r *JsonStreamResponse) flush(w io.Writer) {
	if rw, ok := w.(http.ResponseWriter); ok {
		_ = http.NewResponseController(rw).Flush()
	} else if fl, ok := w.(http.Flusher); ok {
		fl.Flush()
	}
	if r.opts.OnFlush != nil {
		r.opts.OnFlush()
	}
	r.flushed++
	r.rows = 0
}

func (r *JsonStreamResponse) writeJSONPrefix(w io.Writer, hasWrapper bool) error {
	if !hasWrapper {
		return nil
	}
	if len(r.opts.Envelope) > 0 {
		if _, err := io.WriteString(w, "{"); err != nil {
			return err
		}
		keys := slices.Sorted(maps.Keys(r.opts.Envelope))
		for i, k := range keys {
			if i > 0 {
				if _, err := io.WriteString(w, ","); err != nil {
					return err
				}
			}
			ek, err := r.encodeValue(k)
			if err != nil {
				return err
			}
			ev, err := r.encodeValue(r.opts.Envelope[k])
			if err != nil {
				return err
			}
			if _, err := io.WriteString(w, ek+":"+ev); err != nil {
				return err
			}
		}
		dataKey := r.opts.DataKey
		if r.opts.Root != "" {
			dataKey = r.opts.Root
		}
		ek, err := r.encodeValue(dataKey)
		if err != nil {
			return err
		}
		_, err = io.WriteString(w, ","+ek+":")
		return err
	}
	ek, err := r.encodeValue(r.opts.Root)
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, "{"+ek+":")
	return err
}

func buildStreamErrorMarker(message string, index int) string {
	b, _ := json.Marshal(map[string]any{
		"__streamError": map[string]any{
			"message": message,
			"index":   index,
		},
	})
	return string(b)
}

func (r *JsonStreamResponse) streamJSON(w io.Writer) error {
	hasWrapper := r.opts.Root != "" || len(r.opts.Envelope) > 0
	hasItems := false
	index := 0

	if r.seq != nil {
		for item := range r.seq {
			if !hasItems {
				encoded, err := r.encodeItem(item, index)
				if err != nil {
					// First item failure: emit no partial JSON and propagate error.
					return err
				}
				if err := r.writeJSONPrefix(w, hasWrapper); err != nil {
					return err
				}
				if _, err := io.WriteString(w, "["); err != nil {
					return err
				}
				if err := r.outputAndFlush(w, encoded, false); err != nil {
					return err
				}
				hasItems = true
				index++
				continue
			}

			encoded, err := r.encodeItem(item, index)
			if err != nil {
				if _, werr := io.WriteString(w, ","); werr != nil {
					return werr
				}
				if werr := r.outputAndFlush(w, buildStreamErrorMarker(err.Error(), index), true); werr != nil {
					return werr
				}
				break
			}
			if _, err := io.WriteString(w, ","); err != nil {
				return err
			}
			if err := r.outputAndFlush(w, encoded, false); err != nil {
				return err
			}
			index++
		}
	}

	if !hasItems {
		if err := r.writeJSONPrefix(w, hasWrapper); err != nil {
			return err
		}
		if _, err := io.WriteString(w, "[]"); err != nil {
			return err
		}
		if hasWrapper {
			if _, err := io.WriteString(w, "}"); err != nil {
				return err
			}
		}
		return nil
	}

	if _, err := io.WriteString(w, "]"); err != nil {
		return err
	}
	if hasWrapper {
		if _, err := io.WriteString(w, "}"); err != nil {
			return err
		}
	}
	r.flush(w)
	return nil
}

func (r *JsonStreamResponse) streamNDJSON(w io.Writer) error {
	hasItems := false
	index := 0
	if r.seq != nil {
		for item := range r.seq {
			encoded, err := r.encodeItem(item, index)
			if err != nil {
				if werr := r.outputAndFlush(w, buildStreamErrorMarker(err.Error(), index)+"\n", false); werr != nil {
					return werr
				}
				break
			}
			if err := r.outputAndFlush(w, encoded+"\n", false); err != nil {
				return err
			}
			hasItems = true
			index++
		}
	}
	if hasItems {
		r.flush(w)
	}
	return nil
}
