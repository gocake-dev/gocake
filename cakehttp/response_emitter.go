package cakehttp

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var contentRangeRe = regexp.MustCompile(`^(\w+)\s+(\d+)-(\d+)/(\d+|\*)$`)

// EmittedResponse captures the emitted status line, headers, cookies, and body
// produced by ResponseEmitter.EmitCaptured.
type EmittedResponse struct {
	StatusLine string
	Headers    []string
	Cookies    []map[string]any
	Body       string
}

// ResponseEmitter ports CakePHP's Http\ResponseEmitter, handling status lines,
// headers, cookies, PSR-13 Link headers, 204/304 empty bodies, callback
// streams, and Content-Range slicing.
type ResponseEmitter struct {
	maxBufferLength int
}

// NewResponseEmitter creates a ResponseEmitter with optional chunk buffer size (default 8192).
func NewResponseEmitter(maxBufferLength ...int) *ResponseEmitter {
	bufLen := 8192
	if len(maxBufferLength) > 0 && maxBufferLength[0] > 0 {
		bufLen = maxBufferLength[0]
	}
	return &ResponseEmitter{maxBufferLength: bufLen}
}

// Emit writes resp to an http.ResponseWriter.
// Call EmitRequest when an *http.Request is available so connection upgrades
// (such as WebSockets) receive the handshake request and context.
func (e *ResponseEmitter) Emit(resp *Response, w http.ResponseWriter) error {
	return e.emit(context.Background(), resp, w, nil)
}

// EmitRequest writes resp to w, forwarding r and r.Context() to streaming and
// connection upgrade handoffs when r is non-nil.
func (e *ResponseEmitter) EmitRequest(resp *Response, w http.ResponseWriter, r *http.Request) error {
	if r == nil {
		return e.Emit(resp, w) //nolint:contextcheck // r is nil so no request context exists; Emit falls back to context.Background()
	}
	return e.emit(r.Context(), resp, w, r)
}

func (e *ResponseEmitter) emit(ctx context.Context, resp *Response, w http.ResponseWriter, r *http.Request) error {
	if resp == nil {
		return ErrNoResponse
	}
	h := w.Header()
	for k, vals := range resp.Header() {
		if strings.EqualFold(k, "Set-Cookie") {
			continue
		}
		h[k] = slices.Clone(vals)
	}
	for _, c := range resp.CookieCollection().All() {
		h.Add("Set-Cookie", c.ToHeaderValue())
	}
	for _, raw := range resp.Header().Values("Set-Cookie") {
		h.Add("Set-Cookie", raw)
	}
	for _, link := range resp.Links().Links() {
		h.Add("Link", FormatLinkHeader(link))
	}
	if resp.DisableWriteTimeout() {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}
	if upgradeFn := resp.Upgrade(); upgradeFn != nil {
		err := upgradeFn(ctx, w, r)
		_ = resp.Close()
		return err
	}
	w.WriteHeader(resp.StatusCode())
	if streamFn := resp.StreamHandler(); streamFn != nil {
		_ = http.NewResponseController(w).Flush()
		err := streamFn(ctx, w)
		_ = resp.Close()
		return err
	}
	if resp.DisableWriteTimeout() && resp.bodyStream != nil && resp.bodyStream.IsCallback() {
		_ = http.NewResponseController(w).Flush()
	}
	err := e.emitBody(resp, w)
	_ = resp.Close()
	return err
}

// EmitCaptured emits resp into an EmittedResponse snapshot for inspection/testing,
// matching CakePHP's ResponseEmitterTest assertions.
func (e *ResponseEmitter) EmitCaptured(resp *Response) *EmittedResponse {
	reason := resp.ReasonPhrase()
	statusLine := fmt.Sprintf("HTTP/%s %d", resp.ProtocolVersion(), resp.StatusCode())
	if reason != "" {
		statusLine += " " + reason
	}
	out := &EmittedResponse{
		StatusLine: statusLine,
		Headers:    []string{statusLine},
	}

	var cookies []*Cookie
	cookies = append(cookies, resp.CookieCollection().All()...)

	keys := slices.Sorted(maps.Keys(resp.Header()))
	for _, name := range keys {
		vals := resp.Header()[name]
		if strings.EqualFold(name, "Set-Cookie") {
			emptyPath := ""
			for _, raw := range vals {
				if c, err := CreateCookieFromHeaderString(raw, CookieOptions{Path: &emptyPath}); err == nil {
					cookies = append(cookies, c)
				}
			}
			continue
		}
		for _, v := range vals {
			out.Headers = append(out.Headers, fmt.Sprintf("%s: %s", name, v))
		}
	}

	for _, c := range cookies {
		out.Cookies = append(out.Cookies, c.ToArray())
	}

	for _, link := range resp.Links().Links() {
		out.Headers = append(out.Headers, "Link: "+FormatLinkHeader(link))
	}

	var bodyBuf bytes.Buffer
	_ = e.emitBody(resp, &bodyBuf)
	out.Body = bodyBuf.String()
	return out
}

func (e *ResponseEmitter) emitBody(resp *Response, w io.Writer) error {
	if resp.StatusCode() == http.StatusNoContent || resp.StatusCode() == http.StatusNotModified {
		return nil
	}
	first, last, hasRange := parseContentRange(resp.GetHeaderLine("Content-Range"))
	if hasRange {
		return e.emitBodyRange(resp, first, last, w)
	}
	if resp.bodyStream != nil {
		if resp.bodyStream.IsSeekable() {
			resp.bodyStream.Rewind()
		}
		if resp.bodyStream.IsCallback() {
			return resp.bodyStream.callback(w)
		}
		_, err := resp.bodyStream.WriteTo(w)
		return err
	}
	_, err := resp.WriteTo(w)
	return err
}

func (e *ResponseEmitter) emitBodyRange(resp *Response, first, last int, w io.Writer) error {
	var data []byte
	if resp.bodyStream != nil {
		if resp.bodyStream.IsSeekable() {
			resp.bodyStream.Rewind()
		}
		data = resp.bodyStream.Bytes()
	} else {
		var buf bytes.Buffer
		_, _ = resp.WriteTo(&buf)
		data = buf.Bytes()
	}
	if first < 0 || first >= len(data) || last < first {
		return nil
	}
	end := min(last+1, len(data))
	slice := data[first:end]
	for len(slice) > 0 {
		chunk := min(len(slice), e.maxBufferLength)
		if _, err := w.Write(slice[:chunk]); err != nil {
			return err
		}
		slice = slice[chunk:]
	}
	return nil
}

func parseContentRange(header string) (first, last int, ok bool) {
	m := contentRangeRe.FindStringSubmatch(strings.TrimSpace(header))
	if len(m) != 5 {
		return 0, 0, false
	}
	f, err1 := strconv.Atoi(m[2])
	l, err2 := strconv.Atoi(m[3])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return f, l, true
}

// FormatLinkHeader formats a PSR-13 LinkInterface into an RFC 8288 Link header
// value, porting ResponseEmitter::formatLink.
func FormatLinkHeader(link LinkInterface) string {
	parts := []string{"<" + link.Href() + ">"}
	if rels := link.Rels(); len(rels) > 0 {
		parts = append(parts, `rel="`+strings.Join(rels, " ")+`"`)
	}
	attrs := link.Attributes()
	for _, k := range slices.Sorted(maps.Keys(attrs)) {
		val := attrs[k]
		switch v := val.(type) {
		case bool:
			if v {
				parts = append(parts, k)
			}
		case []string:
			for _, item := range v {
				parts = append(parts, fmt.Sprintf(`%s="%s"`, k, escapeLinkHeaderValue(item)))
			}
		case []any:
			for _, item := range v {
				parts = append(parts, fmt.Sprintf(`%s="%s"`, k, escapeLinkHeaderValue(fmt.Sprint(item))))
			}
		default:
			parts = append(parts, fmt.Sprintf(`%s="%s"`, k, escapeLinkHeaderValue(fmt.Sprint(v))))
		}
	}
	return strings.Join(parts, "; ")
}

func escapeLinkHeaderValue(v string) string {
	v = strings.ReplaceAll(v, `\`, `\\`)
	v = strings.ReplaceAll(v, `"`, `\"`)
	return v
}
