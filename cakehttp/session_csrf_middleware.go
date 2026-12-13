package cakehttp

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"net/http"
	"sync"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// SessionCsrfTokenLength is the raw byte length of a session CSRF token
// (SessionCsrfProtectionMiddleware::TOKEN_VALUE_LENGTH).
const SessionCsrfTokenLength = 32

// ErrMissingSessionAttribute is returned when SessionCsrfProtectionMiddleware
// processes a request with no attached session.
var ErrMissingSessionAttribute = errors.New("you must have a `session` attribute to use session based CSRF tokens")

// SessionCsrfConfig configures SessionCsrfProtectionMiddleware.
type SessionCsrfConfig struct {
	// Key is the session key and request attribute name (default "csrfToken").
	Key string
	// Field is the form field name (default "_csrfToken").
	Field string
	// SkipCheck, when returning true, skips CSRF validation for the request.
	SkipCheck func(*ServerRequest) bool
}

// SessionCsrfProtectionMiddleware implements CakePHP's synchronizer-token
// SessionCsrfProtectionMiddleware.
type SessionCsrfProtectionMiddleware struct {
	key       string
	field     string
	mu        sync.RWMutex
	skipCheck func(*ServerRequest) bool
}

// NewSessionCsrfProtectionMiddleware constructs a SessionCsrfProtectionMiddleware.
func NewSessionCsrfProtectionMiddleware(cfg SessionCsrfConfig) *SessionCsrfProtectionMiddleware {
	key := cfg.Key
	if key == "" {
		key = "csrfToken"
	}
	field := cfg.Field
	if field == "" {
		field = "_csrfToken"
	}
	return &SessionCsrfProtectionMiddleware{
		key:       key,
		field:     field,
		skipCheck: cfg.SkipCheck,
	}
}

// SkipCheckCallback sets the callback used to skip CSRF validation for a request.
func (m *SessionCsrfProtectionMiddleware) SkipCheckCallback(cb func(*ServerRequest) bool) *SessionCsrfProtectionMiddleware {
	m.mu.Lock()
	m.skipCheck = cb
	m.mu.Unlock()
	return m
}

func (m *SessionCsrfProtectionMiddleware) shouldSkip(req *ServerRequest) bool {
	m.mu.RLock()
	cb := m.skipCheck
	m.mu.RUnlock()
	return cb != nil && cb(req)
}

// Process ensures a CSRF token exists in the session, attaches a freshly
// salted token under the configured Key attribute (default "csrfToken"), and
// validates mutating requests against the session token.
func (m *SessionCsrfProtectionMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	method := req.Method()
	hasData := method == http.MethodPut ||
		method == http.MethodPost ||
		method == http.MethodDelete ||
		method == http.MethodPatch ||
		len(req.ParsedBody()) > 0

	if hasData && m.shouldSkip(req) {
		return next.Handle(req.WithoutData(m.field))
	}

	session := req.Session()
	if session == nil {
		return nil, ErrMissingSessionAttribute
	}

	var token string
	if raw := session.Read(m.key); raw != nil {
		token, _ = raw.(string)
	}
	if token == "" {
		token = m.CreateToken()
		session.Write(m.key, token)
	}
	req = req.WithAttribute(m.key, m.SaltToken(token))

	if method == http.MethodGet {
		return next.Handle(req)
	}

	if hasData {
		if err := m.validateToken(req, session); err != nil {
			return nil, err
		}
		req = req.WithoutData(m.field)
	}

	return next.Handle(req)
}

// CreateToken generates a new random base64-encoded CSRF token.
func (m *SessionCsrfProtectionMiddleware) CreateToken() string {
	b := make([]byte, SessionCsrfTokenLength)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

// SaltToken applies per-request XOR salting to token to mitigate BREACH.
func (m *SessionCsrfProtectionMiddleware) SaltToken(token string) string {
	decoded, err := base64.StdEncoding.DecodeString(token)
	if err != nil {
		decoded = []byte(token)
	}
	salt := make([]byte, len(decoded))
	_, _ = rand.Read(salt)
	salted := make([]byte, len(decoded)+len(salt))
	for i := range decoded {
		salted[i] = decoded[i] ^ salt[i]
	}
	copy(salted[len(decoded):], salt)
	return base64.StdEncoding.EncodeToString(salted)
}

func (m *SessionCsrfProtectionMiddleware) unsaltToken(token string) string {
	decoded, err := base64.StdEncoding.DecodeString(token)
	if err != nil || len(decoded) != SessionCsrfTokenLength*2 {
		return token
	}
	salted := decoded[:SessionCsrfTokenLength]
	salt := decoded[SessionCsrfTokenLength:]
	unsalted := make([]byte, SessionCsrfTokenLength)
	for i := range SessionCsrfTokenLength {
		unsalted[i] = salted[i] ^ salt[i]
	}
	return base64.StdEncoding.EncodeToString(unsalted)
}

func (m *SessionCsrfProtectionMiddleware) validateToken(req *ServerRequest, session *Session) error {
	raw := session.Read(m.key)
	token, ok := raw.(string)
	if !ok || token == "" {
		return NewHTTPError(http.StatusForbidden, "Missing or incorrect CSRF session key")
	}

	if body := req.ParsedBody(); len(body) > 0 {
		if v, ok := cakehash.Get(body, m.field, "").(string); ok && v != "" {
			post := m.unsaltToken(v)
			if subtle.ConstantTimeCompare([]byte(post), []byte(token)) == 1 {
				return nil
			}
		}
	}

	header := m.unsaltToken(req.HeaderLine("X-CSRF-Token"))
	if subtle.ConstantTimeCompare([]byte(header), []byte(token)) == 1 {
		return nil
	}

	return NewHTTPError(http.StatusForbidden, "CSRF token from either the request body or request headers did not match or is missing.")
}

// ReplaceSessionCsrfToken regenerates the session CSRF token and attaches the
// newly salted token to req under key (default "csrfToken"), porting
// SessionCsrfProtectionMiddleware::replaceToken.
func ReplaceSessionCsrfToken(req *ServerRequest, key string) *ServerRequest {
	if key == "" {
		key = "csrfToken"
	}
	m := NewSessionCsrfProtectionMiddleware(SessionCsrfConfig{Key: key})
	token := m.CreateToken()
	req.Session().Write(key, token)
	return req.WithAttribute(key, m.SaltToken(token))
}
