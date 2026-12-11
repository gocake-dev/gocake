package cakehttp

import (
	"maps"
	"strings"

	"github.com/gocake-dev/gocake/utility"
)

// Cookie returns the value of the request cookie name
// (ServerRequest::getCookie) as PHP's $_COOKIE holds it: see Cookies.
// It reads back what Response.SetCookie wrote.
func (r *ServerRequest) Cookie(name string) (string, bool) {
	v, ok := r.Cookies()[name]
	return v, ok
}

// Cookies returns the request cookies (ServerRequest::getCookieParams)
// parsed as PHP builds $_COOKIE, not with net/http's strict parser: every
// Cookie header is split on ";", a pair without a name is skipped, the
// value is rawurldecoded ("%20" is a space, "+" stays "+") and otherwise
// kept as sent (quotes, backslashes, JSON and raw UTF-8 included), and
// the name is not decoded but has "." and " " turned into "_" before any
// "[" (php_register_variable_ex); a name that becomes __Host- or __Secure-
// only that way is dropped. The first cookie of a name wins. A
// request made by WithCookies has those cookies instead. The map is new on
// each call.
func (r *ServerRequest) Cookies() map[string]string {
	if r.cookies != nil {
		return maps.Clone(r.cookies)
	}
	out := map[string]string{}
	count := 0
	for _, line := range r.r.Header.Values("Cookie") {
		for pair := range strings.SplitSeq(line, ";") {
			if pair == "" {
				continue
			}
			name, value, _ := strings.Cut(pair, "=")
			name = strings.TrimLeft(name, " \t\n\r\v\f")
			if name == "" {
				continue
			}
			count++
			if count > DefaultMaxInputVars {
				return out
			}
			raw := strings.TrimLeft(name, " ")
			name = phpCookieName(name)
			if name == "" || mangledIntoPrefix(raw, name) {
				continue
			}
			if _, seen := out[name]; seen {
				continue
			}
			out[name] = utility.RawURLDecode(value)
		}
	}
	return out
}

// WithCookies returns a copy of the request whose cookies are cookies
// (ServerRequest::withCookieParams), in place of those its Cookie headers
// hold; the headers are unchanged. Middleware that rewrites cookie values,
// as EncryptedCookieMiddleware decrypts them, passes them on this way.
func (r *ServerRequest) WithCookies(cookies map[string]string) *ServerRequest {
	c := *r
	c.cookies = maps.Clone(cookies)
	if c.cookies == nil {
		c.cookies = map[string]string{}
	}
	return &c
}

// mangledIntoPrefix reports whether the cookie name raw became a __Host-
// or __Secure- name only through phpCookieName, as "..Host-x" becomes
// "__Host-x". PHP drops such a cookie (the fix for CVE-2022-31629): the
// browser does not hold it to the prefix's rules, so anyone who can set a
// cookie for the site could pass it off as the protected one.
func mangledIntoPrefix(raw, name string) bool {
	for _, prefix := range []string{"__Host-", "__Secure-"} {
		if strings.HasPrefix(name, prefix) && !strings.HasPrefix(raw, prefix) {
			return true
		}
	}
	return false
}

// phpCookieName maps a cookie name as php_register_variable_ex does for a
// name it keeps flat: leading spaces dropped, "." and " " before the first
// "[" become "_". Bracketed names are not built into arrays (see
// specs/http.md); the brackets stay in the name.
func phpCookieName(name string) string {
	name = strings.TrimLeft(name, " ")
	end := strings.IndexByte(name, '[')
	if end < 0 {
		end = len(name)
	}
	head := strings.Map(func(c rune) rune {
		if c == '.' || c == ' ' {
			return '_'
		}
		return c
	}, name[:end])
	return head + name[end:]
}
