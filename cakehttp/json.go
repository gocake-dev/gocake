package cakehttp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"strings"
)

// DefaultMaxJSONBodyBytes is the default 1 MiB body limit enforced by BindJSON.
const DefaultMaxJSONBodyBytes int64 = 1 << 20

// ErrEmptyJSONBody is returned by BindJSON when the request has no JSON payload.
var ErrEmptyJSONBody = errors.New("cakehttp: empty JSON request body")

// ErrJSONBodyTooLarge is returned by BindJSON when the request body exceeds MaxBodyBytes.
var ErrJSONBodyTooLarge = errors.New("cakehttp: JSON request body exceeds size limit")

// bindJSONError wraps JSON binding failures with an HTTP client status code
// (400 Bad Request or 413 Request Entity Too Large) while preserving the
// underlying sentinel or decoder error for errors.Is / errors.As.
type bindJSONError struct {
	code    int
	message string
	cause   error
}

func (e *bindJSONError) Error() string   { return e.message }
func (e *bindJSONError) StatusCode() int { return e.code }
func (e *bindJSONError) Unwrap() error   { return e.cause }

type bindJSONConfig struct {
	maxBodyBytes          int64
	disallowUnknownFields bool
}

// BindJSONOption configures BindJSON.
type BindJSONOption func(*bindJSONConfig)

// WithMaxBodyBytes overrides DefaultMaxJSONBodyBytes for BindJSON.
func WithMaxBodyBytes(n int64) BindJSONOption {
	return func(cfg *bindJSONConfig) {
		if n > 0 {
			cfg.maxBodyBytes = n
		}
	}
}

// WithDisallowUnknownFields causes BindJSON to reject JSON payloads containing
// fields not declared on the destination struct T.
func WithDisallowUnknownFields() BindJSONOption {
	return func(cfg *bindJSONConfig) {
		cfg.disallowUnknownFields = true
	}
}

// BindJSON decodes the raw JSON wire body of req into a typed Go value T with
// true bounded reading (at most MaxBodyBytes+1 bytes are read from the wire).
// It works identically whether or not BodyParserMiddleware ran earlier because
// BodyParserMiddleware preserves the original raw bytes on req.
// Client failures carry HTTP status codes (400 or 413) via StatusCoder.
func BindJSON[T any](req *ServerRequest, opts ...BindJSONOption) (T, error) {
	var dst T
	if req == nil {
		return dst, &bindJSONError{code: http.StatusBadRequest, message: "empty JSON request body", cause: ErrEmptyJSONBody}
	}
	cfg := bindJSONConfig{maxBodyBytes: DefaultMaxJSONBodyBytes}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}

	raw, err := readBoundedJSONBody(req, cfg.maxBodyBytes)
	if err != nil {
		return dst, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return dst, &bindJSONError{code: http.StatusBadRequest, message: "empty JSON request body", cause: ErrEmptyJSONBody}
	}

	dec := json.NewDecoder(bytes.NewReader(raw))
	if cfg.disallowUnknownFields {
		dec.DisallowUnknownFields()
	}
	if err := dec.Decode(&dst); err != nil {
		return dst, &bindJSONError{code: http.StatusBadRequest, message: "invalid JSON request body", cause: err}
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return dst, &bindJSONError{code: http.StatusBadRequest, message: "unexpected trailing JSON data", cause: errors.New("cakehttp: unexpected trailing JSON data")}
	}
	return dst, nil
}

func readBoundedJSONBody(req *ServerRequest, maxBytes int64) ([]byte, error) {
	// If the raw body was already buffered (e.g. by BodyParserMiddleware or WithBody),
	// check its size directly without touching HTTPRequest().Body again.
	if req.body != nil {
		raw := req.body.Bytes()
		if int64(len(raw)) > maxBytes {
			return nil, &bindJSONError{
				code:    http.StatusRequestEntityTooLarge,
				message: fmt.Sprintf("JSON request body exceeds limit of %d bytes", maxBytes),
				cause:   ErrJSONBodyTooLarge,
			}
		}
		return raw, nil
	}
	hr := req.HTTPRequest()
	if hr == nil || hr.Body == nil {
		return nil, nil
	}
	readCap := maxBytes + 1
	if maxBytes == math.MaxInt64 {
		readCap = math.MaxInt64
	}
	raw, err := io.ReadAll(io.LimitReader(hr.Body, readCap))
	if err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, &bindJSONError{
				code:    http.StatusRequestEntityTooLarge,
				message: "JSON request body exceeds size limit",
				cause:   ErrJSONBodyTooLarge,
			}
		}
		return nil, err
	}
	if int64(len(raw)) > maxBytes {
		return nil, &bindJSONError{
			code:    http.StatusRequestEntityTooLarge,
			message: fmt.Sprintf("JSON request body exceeds limit of %d bytes", maxBytes),
			cause:   ErrJSONBodyTooLarge,
		}
	}
	return raw, nil
}
