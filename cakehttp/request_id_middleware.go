package cakehttp

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"strings"
)

// DefaultRequestIDHeader is the HTTP header name read and written by
// RequestIDMiddleware.
const DefaultRequestIDHeader = "X-Request-ID"

// DefaultRequestIDAttribute is the ServerRequest attribute storing the
// request ID.
const DefaultRequestIDAttribute = "requestId"

const defaultRequestIDMaxLen = 128

type requestIDContextKey struct{}

// RequestID returns the request correlation ID stored in ctx by
// RequestIDMiddleware (or WithRequestID), or "" if absent.
func RequestID(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDContextKey{}).(string)
	return id
}

// RequestIDFromRequest returns the request correlation ID attached to req
// via DefaultRequestIDAttribute (populated automatically by RequestIDMiddleware,
// NewServerRequest, and ServerRequest.WithContext), or "" if absent.
func RequestIDFromRequest(req *ServerRequest) string {
	if req == nil {
		return ""
	}
	if attr, ok := req.Attribute(DefaultRequestIDAttribute); ok {
		if id, ok := attr.(string); ok && id != "" {
			return id
		}
	}
	return ""
}

// WithRequestID returns a derived context carrying id as its request ID.
func WithRequestID(ctx context.Context, id string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, requestIDContextKey{}, id)
}

// RequestIDLogAttr returns slog.String("request_id", RequestID(ctx)) for
// structured logging integration.
func RequestIDLogAttr(ctx context.Context) slog.Attr {
	return slog.String("request_id", RequestID(ctx))
}

// RequestIDConfig configures RequestIDMiddleware.
type RequestIDConfig struct {
	// Header is the HTTP header name used for the request ID (default "X-Request-ID").
	Header string
	// Attribute is the ServerRequest attribute key (default "requestId").
	Attribute string
	// TrustIncoming accepts a sanitized incoming Header value instead of always
	// generating a fresh ID. Defaults to false.
	TrustIncoming bool
	// MaxLength bounds accepted incoming request IDs (default 128).
	MaxLength int
	// Generator optionally overrides the default CSPRNG UUIDv4 generator.
	Generator func() string
}

// RequestIDMiddleware assigns a correlation ID to each request, attaches it to
// req.Context() (readable via RequestID(ctx)) and req.Attribute("requestId"),
// and writes the X-Request-ID response header. It is safe for concurrent use.
type RequestIDMiddleware struct {
	header        string
	attribute     string
	trustIncoming bool
	maxLength     int
	generator     func() string
}

// NewRequestIDMiddleware constructs a RequestIDMiddleware from cfg.
func NewRequestIDMiddleware(cfg RequestIDConfig) *RequestIDMiddleware {
	header := cfg.Header
	if header == "" {
		header = DefaultRequestIDHeader
	}
	attr := cfg.Attribute
	if attr == "" {
		attr = DefaultRequestIDAttribute
	}
	maxLen := cfg.MaxLength
	if maxLen <= 0 {
		maxLen = defaultRequestIDMaxLen
	}
	gen := cfg.Generator
	if gen == nil {
		gen = generateRequestID
	}
	return &RequestIDMiddleware{
		header:        header,
		attribute:     attr,
		trustIncoming: cfg.TrustIncoming,
		maxLength:     maxLen,
		generator:     gen,
	}
}

// Process ensures every request has a request ID in its context, attributes,
// and response header.
func (m *RequestIDMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	id := ""
	if m.trustIncoming {
		if candidate, ok := sanitizeRequestID(req.HeaderLine(m.header), m.maxLength); ok {
			id = candidate
		}
	}
	if id == "" {
		id = m.generator()
	}

	req = req.WithContext(WithRequestID(req.Context(), id)).WithAttribute(m.attribute, id)
	resp, err := next.Handle(req)
	if resp != nil {
		resp.Header().Set(m.header, id)
	}
	return resp, err
}

func sanitizeRequestID(raw string, maxLen int) (string, bool) {
	s := strings.TrimSpace(raw)
	if s == "" || len(s) > maxLen {
		return "", false
	}
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == ':' {
			continue
		}
		return "", false
	}
	return s, true
}

func generateRequestID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	// Format as RFC 4122 UUID v4.
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	var out [36]byte
	hex.Encode(out[0:8], b[0:4])
	out[8] = '-'
	hex.Encode(out[9:13], b[4:6])
	out[13] = '-'
	hex.Encode(out[14:18], b[6:8])
	out[18] = '-'
	hex.Encode(out[19:23], b[8:10])
	out[23] = '-'
	hex.Encode(out[24:36], b[10:16])
	return string(out[:])
}
