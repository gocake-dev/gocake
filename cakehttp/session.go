package cakehttp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// DefaultSessionCookie is the name of the session cookie, CakePHP's.
const DefaultSessionCookie = "CAKEPHP"

// DefaultSessionTimeout is how long a session may stay idle, PHP's
// session.gc_maxlifetime default of 1440 seconds, which CakePHP's
// session uses when no timeout is configured.
const DefaultSessionTimeout = 24 * time.Minute

// ErrSessionKeyNotFound is returned by ReadOrFail for a key the session
// does not hold.
var ErrSessionKeyNotFound = errors.New("expected session key not found")

// ErrSessionStarted is returned by SetLifetime once the session has
// started.
var ErrSessionStarted = errors.New("can't modify session lifetime after session has already been started")

// SessionConfig configures sessions, CakePHP's Session config.
type SessionConfig struct {
	// Cookie is the cookie's name, DefaultSessionCookie when empty.
	Cookie string
	// CookiePath is the cookie's path, "/" when empty.
	CookiePath string
	// Timeout is how long a session may stay idle before its data is
	// thrown away, DefaultSessionTimeout when zero, never when negative
	// (CakePHP's `timeout` of 0).
	Timeout time.Duration
	// Secure makes the cookie Secure. Requests over HTTPS (TLS, or a
	// trusted proxy's X-Forwarded-Proto) always get a Secure cookie.
	Secure bool
	// SameSite is the cookie's SameSite attribute, Lax when zero, as
	// CakePHP's session presets set it.
	SameSite http.SameSite
	// Handler stores the sessions; when nil a MemorySessionHandler is
	// made. The store keeps each session for the timeout after it was
	// last written (Session.SetLifetime changes it for one session).
	Handler SessionHandler
}

// WithDefaults returns c with every zero field set to its default. The
// Server calls it once, so that every request shares the handler it
// makes.
func (c SessionConfig) WithDefaults() SessionConfig {
	c = c.withFieldDefaults()
	if c.Handler == nil {
		c.Handler = NewMemorySessionHandler()
	}
	return c
}

// WithDevCookieSuffix returns a copy of c with Cookie suffixed by "_<suffix>"
// when suffix is non-empty, isolating localhost dev session cookies across
// parallel worktrees.
func (c SessionConfig) WithDevCookieSuffix(suffix string) SessionConfig {
	clean := sanitizeCookieSuffix(suffix)
	if clean == "" {
		return c
	}
	base := c.Cookie
	if base == "" {
		base = DefaultSessionCookie
	}
	tag := "_" + clean
	if !strings.HasSuffix(base, tag) {
		c.Cookie = base + tag
	}
	return c
}

// withFieldDefaults is WithDefaults without the handler, which a Session
// makes only when it reaches the store (see Session.store).
func (c SessionConfig) withFieldDefaults() SessionConfig {
	if c.Cookie == "" {
		c.Cookie = DefaultSessionCookie
	}
	if c.CookiePath == "" {
		c.CookiePath = "/"
	}
	if c.Timeout == 0 {
		c.Timeout = DefaultSessionTimeout
	}
	if c.SameSite == 0 {
		c.SameSite = http.SameSiteLaxMode
	}
	return c
}

// Session is the session of one request, CakePHP's Session: data kept on
// the server between a client's requests, found again through the id in
// the session cookie. The request carries it (ServerRequest.Session).
//
// The session starts lazily: reading starts it only when the client sent a
// session cookie, writing always does. The data is stored when the request
// ends (Close), JSON-encoded: on later requests numbers read back as
// float64, lists as []any and maps as map[string]any, as encoding/json
// decodes them. Values written in a request read back as they were
// written until then. Maps and lists read from the session are shared:
// change a copy and write it back.
//
// Like PHP with session.use_strict_mode, which CakePHP turns on, an id the
// store does not know is never adopted: a new one is made. Reading and
// writing return no error; a failure of the store while starting lazily
// leaves the session empty and is returned by Err and by Close.
type Session struct {
	ctx      context.Context //nolint:containedctx // a Session lives for one request, as the request's context does
	config   SessionConfig
	lifetime time.Duration
	// storeLifetime is how long the store keeps the data after Close
	// writes it, PHP's session.gc_maxlifetime: the timeout, or what
	// SetLifetime set when it was not zero.
	storeLifetime time.Duration
	cookieID      string
	id            string
	data          map[string]any
	started       bool
	fresh         bool     // the id was made by Start, not found in the store
	loaded        bool     // the data under id was read from the store (SessionWrite.Loaded)
	stale         []string // ids replaced by Renew or Destroy, removed from the store on Close
	err           error
	startErr      error // Start's failure: the session stays failed for the request
	now           func() time.Time
}

// NewSession returns the session of a request whose session cookie holds
// cookieID ("" when it has none). ctx is the request's context; the store
// is called with it. Zero fields of config take their defaults, so give
// every request the same config.Handler. Without one, the session makes a
// MemorySessionHandler of its own the first time it reads or writes the
// store, so a request whose session is never used (NewServerRequest's,
// before the Server replaces it) costs no store.
func NewSession(ctx context.Context, config SessionConfig, cookieID string) *Session {
	config = config.withFieldDefaults()
	if !validSessionID(cookieID) {
		cookieID = ""
	}
	lifetime := max(config.Timeout, 0)
	return &Session{ctx: ctx, config: config, lifetime: lifetime, storeLifetime: lifetime, cookieID: cookieID, now: time.Now}
}

// validSessionID is PHP's session id check: 1 to 256 characters of
// [A-Za-z0-9,-].
func validSessionID(id string) bool {
	if id == "" || len(id) > 256 {
		return false
	}
	for _, c := range []byte(id) {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == ',' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// newSessionID returns a random id of 26 base32 characters (128 bits).
func newSessionID() string { return rand.Text() }

// Config returns the session's configuration, with defaults applied.
func (s *Session) Config() SessionConfig {
	s.store()
	return s.config
}

// store returns the session handler, making the memory store of a session
// configured without one.
func (s *Session) store() SessionHandler {
	if s.config.Handler == nil {
		s.config.Handler = NewMemorySessionHandler()
	}
	return s.config.Handler
}

// hasSession is Session::_hasSession: the client sent a session cookie.
func (s *Session) hasSession() bool { return s.cookieID != "" }

// Start starts the session, Session::start: it loads the data stored for
// the cookie's id, or begins an empty session under a new id. A session
// idle for longer than the timeout is destroyed and started anew. Starting
// a started session does nothing. A Start that failed is final for the
// request, as PHP's start() throws and stops it: later calls return the
// same error, so no Write or Renew can start the session under the id the
// client sent once the store recovers (REV-154).
func (s *Session) Start() error {
	if s.started {
		return nil
	}
	if s.startErr != nil {
		return s.startErr
	}
	s.data = map[string]any{}
	if s.id == "" {
		s.id = s.cookieID
	}
	found := false
	if s.id != "" {
		raw, ok, err := s.store().Read(s.ctx, s.id)
		if err != nil {
			s.startErr = fmt.Errorf("could not start the session: %w", err)
			return s.startErr
		}
		if ok {
			found = true
			if err := json.Unmarshal(raw, &s.data); err != nil || s.data == nil {
				s.data = map[string]any{}
			}
		}
	}
	if !found {
		s.id = newSessionID()
	}
	s.fresh = !found
	s.loaded = found
	s.started = true
	if s.timedOut() {
		s.Destroy()
		return s.Start()
	}
	return nil
}

// timedOut is Session::_timedOut: whether the last request was longer
// than the lifetime ago. It records this request's time in Config.time.
func (s *Session) timedOut() bool {
	now := s.now().Unix()
	last, ok := number(pathGet(s.data, "Config.time"))
	s.data = pathInsert(s.data, "Config.time", now)
	return ok && s.lifetime > 0 && now-last > int64(s.lifetime/time.Second)
}

// number reads a JSON or Go number as an int64.
func number(v any) (int64, bool) {
	switch n := v.(type) {
	case int64:
		return n, true
	case int:
		return int64(n), true
	case float64:
		return int64(n), true
	}
	return 0, false
}

// ensure starts the session for a read when the client has one.
func (s *Session) ensure() {
	if s.hasSession() && !s.started {
		s.record(s.Start())
	}
}

func (s *Session) record(err error) {
	if err != nil && s.err == nil {
		s.err = err
	}
}

// Err returns the first error of the store met while the session started
// lazily.
func (s *Session) Err() error { return s.err }

// Started reports whether the session has started.
func (s *Session) Started() bool { return s.started }

// ID returns the session's id: "" before it starts unless SetID set one.
func (s *Session) ID() string { return s.id }

// SetID sets the id the session starts with (Session::id($id)). It has
// no effect once the session has started.
func (s *Session) SetID(id string) {
	if !s.started {
		s.id = id
	}
}

// SetLifetime sets how long the session may stay idle, before it starts
// (Session::setSessionLifetime). Zero or less means no timeout. A
// positive lifetime is also how long the store keeps the data once it is
// written, as CakePHP sets session.gc_maxlifetime; with zero the store
// keeps it for the configured timeout.
func (s *Session) SetLifetime(lifetime time.Duration) error {
	if s.started {
		return ErrSessionStarted
	}
	s.lifetime = max(lifetime, 0)
	if lifetime > 0 {
		s.storeLifetime = lifetime
	}
	return nil
}

// Check reports whether the session holds a value at the dot path name;
// a nil value counts as absent.
func (s *Session) Check(name string) bool {
	s.ensure()
	return pathGet(s.data, name) != nil
}

// HasData reports whether the session holds anything (Session::check
// without a name).
func (s *Session) HasData() bool {
	s.ensure()
	return len(s.data) > 0
}

// Read returns the value at the dot path name ("Auth.User.id"), or nil.
func (s *Session) Read(name string) any {
	s.ensure()
	return pathGet(s.data, name)
}

// ReadAll returns all the session's data. Do not change it: use Write.
func (s *Session) ReadAll() map[string]any {
	s.ensure()
	if s.data == nil {
		return map[string]any{}
	}
	return s.data
}

// ReadOrFail returns the value at name, or ErrSessionKeyNotFound.
func (s *Session) ReadOrFail(name string) (any, error) {
	if !s.Check(name) {
		return nil, fmt.Errorf("%w: `%s`", ErrSessionKeyNotFound, name)
	}
	return s.Read(name), nil
}

// Consume returns the value at name and removes it from the session.
func (s *Session) Consume(name string) any {
	if name == "" {
		return nil
	}
	v := s.Read(name)
	if v != nil {
		s.data = pathRemove(s.data, name)
	}
	return v
}

// Write stores value at the dot path name, starting the session. Maps on
// the path are created; a value that is not a map is replaced by one.
//
// A name with "[" or "{" writes nothing. Those are Hash's matching tokens,
// which only ever write into keys that already match them (and never
// create one); the session's simple paths do not interpret them, so a
// name built from request input such as "a'] = 1; ..." cannot plant a key
// that a later Read of the same name finds (SessionTest::testKeyExploit).
func (s *Session) Write(name string, value any) {
	if !s.started {
		if err := s.Start(); err != nil {
			s.record(err)
			return
		}
	}
	if strings.ContainsAny(name, "[{") {
		return
	}
	s.data = pathInsert(s.data, name, value)
}

// WriteMany writes each name and value, as Session::write with an array.
func (s *Session) WriteMany(values map[string]any) {
	for name, v := range values {
		s.Write(name, v)
	}
}

// Delete removes the value at name. Its parents stay.
func (s *Session) Delete(name string) {
	if s.Check(name) {
		s.data = pathRemove(s.data, name)
	}
}

// Clear empties the session and, with renew, gives it a new id. A
// session not started yet is started first, so that its stored data does
// not come back on the next read and the empty data is stored on Close.
func (s *Session) Clear(renew bool) {
	s.ensure()
	s.data = map[string]any{}
	if renew {
		s.Renew()
	}
}

// Destroy throws the session away: its data is removed from the store and
// the session stops. Writing afterwards starts a new session under a new
// id.
func (s *Session) Destroy() {
	s.ensure()
	if s.started && s.id != "" {
		s.stale = append(s.stale, s.id)
	}
	s.data = map[string]any{}
	s.id = ""
	s.cookieID = ""
	s.started = false
}

// Renew gives the session a new id and keeps its data, as
// session_regenerate_id(true): call it when the user logs in or out, so
// that an id somebody else learned before is worthless. The old id is
// removed from the store. A client without a session has nothing to
// renew.
func (s *Session) Renew() {
	if !s.hasSession() {
		return
	}
	s.ensure()
	if !s.started {
		return
	}
	s.stale = append(s.stale, s.id)
	s.id = newSessionID()
	s.loaded = false
}

// sessionIdentifiedPath is where the session keeps whether it holds an
// identity, next to Config.time.
const sessionIdentifiedPath = "Config.identified"

// SetIdentified records whether the session holds an identity, a
// logged-in user; Authentication's session authenticator sets it when it
// stores the identity and clears it at logout. The store is told so with
// every write (SessionWrite.Identified): a store that has to evict
// sessions keeps identified ones, so that anonymous clients cannot log a
// user out by filling it. The mark is kept in the session's data, like
// Config.time, so it lasts until it is cleared or the session is
// destroyed or cleared. CakePHP has no counterpart.
func (s *Session) SetIdentified(identified bool) {
	if identified {
		s.Write(sessionIdentifiedPath, true)
	} else {
		s.Delete(sessionIdentifiedPath)
	}
}

// Identified reports whether SetIdentified marked the session as holding
// an identity.
func (s *Session) Identified() bool {
	s.ensure()
	return s.identified()
}

func (s *Session) identified() bool {
	v, _ := pathGet(s.data, sessionIdentifiedPath).(bool)
	return v
}

// Close stores a started session's data and stops it, Session::close; ids
// that Renew or Destroy replaced are removed from the store. It returns
// the error of any store operation of the request.
func (s *Session) Close() error {
	// The response is still to be sent when Close runs: a client that went
	// away, or an app that cancelled its context, must not leave the store
	// unwritten or a renewed id alive.
	ctx := context.WithoutCancel(s.ctx)
	for _, id := range s.stale {
		if err := s.store().Destroy(ctx, id); err != nil {
			s.record(fmt.Errorf("could not destroy the session: %w", err))
		}
	}
	s.stale = nil
	if s.started && s.unused() {
		s.started = false
	}
	if s.started {
		raw, err := json.Marshal(s.data)
		if err != nil {
			s.record(fmt.Errorf("could not encode the session: %w", err))
		} else if err := s.store().Write(ctx, s.id, raw, SessionWrite{Lifetime: s.storeLifetime, Loaded: s.loaded, Identified: s.identified()}); err != nil {
			s.record(fmt.Errorf("could not close the session: %w", err))
		}
		s.started = false
	}
	return s.err
}

// unused reports whether the session was begun by this request under a new
// id and holds nothing but Session's own Config.time. Such a session is
// neither stored nor sent: otherwise every request with a made-up session
// cookie (an unknown id is replaced, never adopted) would add a session to
// the store (REV-4).
func (s *Session) unused() bool {
	if !s.fresh || s.id == "" {
		return false
	}
	switch len(s.data) {
	case 0:
		return true
	case 1:
		config, ok := s.data["Config"].(map[string]any)
		_, timed := config["time"]
		return ok && len(config) == 1 && timed
	}
	return false
}

// Cookie returns the session cookie the response must set: the id, when
// the session has an id the client does not have yet and data worth
// storing, else nil. secure says whether the request came over HTTPS
// (ServerRequest.IsSecure), which makes the cookie Secure.
func (s *Session) Cookie(secure bool) *http.Cookie {
	if s.id == "" || s.id == s.cookieID || s.unused() {
		return nil
	}
	return &http.Cookie{ //nolint:gosec // Secure follows HTTPS or the config: a plain-HTTP development server cannot use a Secure cookie
		Name:     s.config.Cookie,
		Value:    s.id,
		Path:     s.config.CookiePath,
		HttpOnly: true,
		Secure:   s.config.Secure || secure,
		SameSite: s.config.SameSite,
	}
}
