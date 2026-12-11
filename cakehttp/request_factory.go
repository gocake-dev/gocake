package cakehttp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"strings"
)

// ReadServerRequest makes the ServerRequest for r, CakePHP's
// ServerRequestFactory::fromGlobals: it reads and parses a form body and
// applies a method override.
//
// The query string is read within limits.MaxInputVars pairs (see Query).
//
// A body of type application/x-www-form-urlencoded is parsed with
// ParseForm for every method but GET and HEAD (PHP parses it for POST into
// $_POST, CakePHP for PUT, PATCH and DELETE). Other bodies are left
// unread for the middleware that understands them. Reading stops at the
// limit the Server set on r.Body; the *http.MaxBytesError is returned and
// answers 413.
//
// A `_method` body field, or else an X-Http-Method-Override header,
// replaces the request method, which OriginalMethod keeps; `_method` is
// removed from the body, and an override to a method other than PUT,
// POST, DELETE or PATCH empties the body.
//
// The override is upper-cased, where CakePHP keeps it as sent. CakePHP's
// router upper-cases the method but its CSRF middleware does not, so a
// form with `_method=delete` reaches a DELETE route there without a CSRF
// check (only allowMethod stops it). Upper-casing here makes every layer
// see "DELETE" and the CSRF middleware check the request.
func ReadServerRequest(r *http.Request, limits FormLimits) (*ServerRequest, error) {
	limits = limits.withDefaults()
	req := newServerRequest(r, limits)
	var body map[string]any
	if r.Method != http.MethodGet && r.Method != http.MethodHead && isFormEncoded(r.Header.Get("Content-Type")) && r.Body != nil {
		raw, err := readRequestBody(r.Body)
		if err != nil {
			return nil, err
		}
		body = ParseForm(string(raw), limits)
	}
	override := false
	if h := r.Header.Get("X-Http-Method-Override"); h != "" {
		if body == nil {
			body = map[string]any{}
		}
		body["_method"] = h
	}
	if m, ok := body["_method"].(string); ok {
		delete(body, "_method")
		req.method = strings.ToUpper(m)
		override = true
	} else {
		// An array is not a method; PHP would fail on it, gocake drops it.
		delete(body, "_method")
	}
	if override {
		switch req.method {
		case http.MethodPut, http.MethodPost, http.MethodDelete, http.MethodPatch:
		default:
			body = map[string]any{}
		}
	}
	req.parsedBody = body
	return req, nil
}

// isFormEncoded reports whether a Content-Type is
// application/x-www-form-urlencoded.
func isFormEncoded(contentType string) bool {
	mt, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		mt = strings.ToLower(strings.TrimSpace(strings.Split(contentType, ";")[0]))
	}
	return mt == "application/x-www-form-urlencoded"
}

// readRequestBody reads a request body to its end. The body limit's
// *http.MaxBytesError is returned as it is and answers 413, and so is a
// cancelled or expired context. Every other read error (a body that ends
// before the declared length, a malformed chunk, a read timeout) is the
// client's, so it is a 400 wrapping the cause: a client can provoke it at
// will, and it must not be logged as the server's fault.
func readRequestBody(body io.Reader) ([]byte, error) {
	raw, err := io.ReadAll(body)
	if err == nil {
		return raw, nil
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return nil, err
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return nil, err
	}
	message := "The request body could not be read."
	if errors.Is(err, io.ErrUnexpectedEOF) {
		message = "The request body ended early."
	}
	return nil, fmt.Errorf("%w: %w", NewBadRequestError(message), err)
}
