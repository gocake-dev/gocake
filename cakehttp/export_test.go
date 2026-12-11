package cakehttp

import "time"

// SetSessionClock makes s read the time from now.
func SetSessionClock(s *Session, now func() time.Time) { s.now = now }

// SetMemoryHandlerClock makes h read the time from now.
func SetMemoryHandlerClock(h *MemorySessionHandler, now func() time.Time) { h.now = now }

// CookieHeader is cookieHeader, the Set-Cookie value the Server writes.
var CookieHeader = cookieHeader

// SessionHasStore reports whether s has its handler yet.
func SessionHasStore(s *Session) bool { return s.config.Handler != nil }

// ParseQuery is parseQuery.
var ParseQuery = parseQuery
