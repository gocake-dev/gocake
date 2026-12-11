package cakehttp

import (
	"container/list"
	"context"
	"slices"
	"sync"
	"time"
)

// SessionHandler stores session data on the server, PHP's
// SessionHandlerInterface that CakePHP's session engines implement. The
// data is the session encoded by the Session; a handler stores it as it
// is. A handler serves concurrent requests.
//
// Requests of one client run concurrently and are not locked against each
// other (PHP's file handler locks a session for a whole request; gocake
// does not), so the last writer wins, with one exception every handler
// must keep: a Write that writes back a session the request read
// (SessionWrite.Loaded) is ignored when the handler no longer holds the
// id. Otherwise a request that read the session before a logout (which
// destroys or renews the id) would write it back when it ends, and the
// old id would log the user in again. A new session is written under an
// id nobody has used (random ids are never reused), so a handler needs no
// memory of destroyed ids: a write-back updates, only a new session
// inserts.
type SessionHandler interface {
	// Read returns the data stored under id; found is false when there is
	// none, or when it has expired.
	Read(ctx context.Context, id string) (data []byte, found bool, err error)
	// Write stores data under id, see SessionWrite. A loaded Write to an
	// id the handler does not hold is ignored and returns nil.
	Write(ctx context.Context, id string, data []byte, w SessionWrite) error
	// Destroy removes the data stored under id.
	Destroy(ctx context.Context, id string) error
	// GC removes data not written for longer than maxLifetime and returns
	// how many sessions it removed.
	GC(ctx context.Context, maxLifetime time.Duration) (int, error)
}

// SessionWrite says how a SessionHandler stores one Write.
type SessionWrite struct {
	// Lifetime is how long to keep the data after this write (the
	// session's timeout, PHP's session.gc_maxlifetime); not positive:
	// until Destroy.
	Lifetime time.Duration
	// Loaded is whether the request read the session under this id from
	// the store, so that this Write writes it back. A handler ignores a
	// loaded Write to an id it no longer holds: destroyed, expired or
	// evicted while the request ran.
	Loaded bool
	// Identified is whether the session holds an identity, a logged-in
	// user (Session.SetIdentified). A handler that has to evict sessions
	// evicts an identified one only when no other is left.
	Identified bool
}

// DefaultMaxSessions is how many sessions a MemorySessionHandler holds
// unless SetMaxSessions says otherwise.
const DefaultMaxSessions = 100_000

// MemorySessionHandler keeps sessions in the process's memory: they are
// lost when it stops and are not shared between processes. It is the
// default handler, the counterpart of PHP's file sessions for a server
// that runs as one process. A session not written or read for longer than
// the lifetime its last Write gave is expired, and swept out as sessions
// are written.
//
// The store is bounded: beyond its maximum number of sessions one is
// evicted. Anonymous sessions go first, and of those a session whose
// client has not come back yet (written, never read) before one that has
// been read back, each kind the least recently used first; when the new
// session is the only one never read back, the least recently used
// returned one goes instead. A session holding an identity
// (SessionWrite.Identified) is evicted only when every other session
// holds one too, and an anonymous session never pushes one out: when the
// store is full of them, the new anonymous session itself is dropped. So
// neither a flood of requests without a cookie that write a session (a
// failed login's flash message, REV-13) nor clients that echo their
// cookie back (SEC-04) can log a user out; only logins evict logins.
// One account logging in repeatedly can still evict other users'
// identified sessions, so login endpoints should be rate-limited.
// Sessions are kept in the order they were used, so expiring them walks
// only the expired ones; a session with a longer lifetime holds back the
// expiry of those used after it until it expires, is evicted or GC
// removes them.
type MemorySessionHandler struct {
	mu          sync.Mutex
	maxSessions int
	sessions    map[string]*list.Element // of *memorySession
	fresh       *list.List               // anonymous sessions never read back, least recently used first
	returned    *list.List               // anonymous sessions read back at least once, likewise
	identified  *list.List               // sessions holding an identity, likewise
	lastSweep   time.Time
	now         func() time.Time
}

type memorySession struct {
	id       string
	data     []byte
	written  time.Time // last written or read
	lifetime time.Duration
	// list is the list the session is in: fresh, returned or identified.
	list *list.List
}

// NewMemorySessionHandler returns an empty in-memory store. It holds at
// most DefaultMaxSessions sessions.
func NewMemorySessionHandler() *MemorySessionHandler {
	return &MemorySessionHandler{
		maxSessions: DefaultMaxSessions,
		sessions:    map[string]*list.Element{},
		fresh:       list.New(),
		returned:    list.New(),
		identified:  list.New(),
		now:         time.Now,
	}
}

// SetMaxSessions sets how many sessions the store holds at most (at least
// one). When a write goes beyond it, sessions are evicted, see
// MemorySessionHandler.
func (h *MemorySessionHandler) SetMaxSessions(n int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.maxSessions = max(n, 1)
	h.evict(nil)
}

// Read implements SessionHandler.
func (h *MemorySessionHandler) Read(_ context.Context, id string) ([]byte, bool, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	e, ok := h.sessions[id]
	if !ok {
		return nil, false, nil
	}
	s := e.Value.(*memorySession)
	if h.expired(s) {
		return nil, false, nil
	}
	// The client came back with its cookie. A read counts as a write: the
	// request that reads the session writes it back when it ends anyway
	// (Session.Close), and the session must not expire or be swept while
	// that request runs, or the write-back would be ignored. An anonymous
	// session moves to those evicted after the ones never read back.
	s.written = h.now()
	to := s.list
	if to == h.fresh {
		to = h.returned
	}
	h.place(e, s, to)
	return slices.Clone(s.data), true, nil
}

// Write implements SessionHandler.
func (h *MemorySessionHandler) Write(_ context.Context, id string, data []byte, w SessionWrite) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	lifetime := max(w.Lifetime, 0)
	e, ok := h.sessions[id]
	if ok && h.expired(e.Value.(*memorySession)) {
		h.remove(e)
		ok = false
	}
	switch {
	case ok:
		s := e.Value.(*memorySession)
		s.data, s.written, s.lifetime = slices.Clone(data), now, lifetime
		to := h.identified
		if !w.Identified {
			to = h.returned
			if s.list == h.fresh {
				to = h.fresh
			}
		}
		h.place(e, s, to)
	case !w.Loaded:
		s := &memorySession{id: id, data: slices.Clone(data), written: now, lifetime: lifetime, list: h.fresh}
		if w.Identified {
			s.list = h.identified
		}
		elem := s.list.PushBack(s)
		h.sessions[id] = elem
		var keepFresh *list.Element
		if !w.Identified {
			keepFresh = elem
		}
		h.evict(keepFresh)
	}
	// Sweep at most every quarter of this session's lifetime.
	if now.Sub(h.lastSweep) > orDefaultTimeout(lifetime)/4 {
		h.lastSweep = now
		h.sweep()
	}
	return nil
}

// place moves the session s, held in e, to the back of the list to.
func (h *MemorySessionHandler) place(e *list.Element, s *memorySession, to *list.List) {
	if s.list == to {
		to.MoveToBack(e)
		return
	}
	s.list.Remove(e)
	s.list = to
	h.sessions[s.id] = to.PushBack(s)
}

// evict removes sessions beyond the maximum, see MemorySessionHandler.
// When keepFresh is non-nil (a newly inserted anonymous session), it is
// kept while another anonymous one can go: evicting it would refuse every
// new session once the store is full of returned ones. Any other fresh
// session goes before returned ones.
func (h *MemorySessionHandler) evict(keepFresh *list.Element) {
	for h.fresh.Len()+h.returned.Len()+h.identified.Len() > h.maxSessions {
		switch {
		case h.fresh.Len() > 0 && (h.fresh.Front() != keepFresh || h.returned.Len() == 0):
			h.remove(h.fresh.Front())
		case h.returned.Len() > 0:
			h.remove(h.returned.Front())
		default:
			h.remove(h.identified.Front())
		}
	}
}

func (h *MemorySessionHandler) remove(e *list.Element) {
	s := e.Value.(*memorySession)
	delete(h.sessions, s.id)
	s.list.Remove(e)
}

// orDefaultTimeout is lifetime, or DefaultSessionTimeout when it is not
// positive.
func orDefaultTimeout(lifetime time.Duration) time.Duration {
	if lifetime > 0 {
		return lifetime
	}
	return DefaultSessionTimeout
}

// Destroy implements SessionHandler.
func (h *MemorySessionHandler) Destroy(_ context.Context, id string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if e, ok := h.sessions[id]; ok {
		h.remove(e)
	}
	return nil
}

// GC implements SessionHandler.
func (h *MemorySessionHandler) GC(_ context.Context, maxLifetime time.Duration) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	// The lists are in use order: the old sessions are at the front.
	n := 0
	for _, l := range h.lists() {
		for e := l.Front(); e != nil && maxLifetime > 0 && h.now().Sub(e.Value.(*memorySession).written) > maxLifetime; e = l.Front() {
			h.remove(e)
			n++
		}
	}
	return n, nil
}

// Len returns the number of sessions held, expired ones included until
// they are swept.
func (h *MemorySessionHandler) Len() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.sessions)
}

func (h *MemorySessionHandler) lists() []*list.List {
	return []*list.List{h.fresh, h.returned, h.identified}
}

// sweep removes the expired sessions at the front of the lists, stopping
// at the first live one.
func (h *MemorySessionHandler) sweep() {
	for _, l := range h.lists() {
		for e := l.Front(); e != nil && h.expired(e.Value.(*memorySession)); e = l.Front() {
			h.remove(e)
		}
	}
}

// expired reports whether s was last used longer than its lifetime ago.
func (h *MemorySessionHandler) expired(s *memorySession) bool {
	return s.lifetime > 0 && h.now().Sub(s.written) > s.lifetime
}
