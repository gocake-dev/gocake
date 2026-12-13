package cakehttp

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // CakePHP's token format is an HMAC-SHA1; HMAC-SHA1 is not broken
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/utility"
)

// The lengths of a CSRF token, CsrfProtectionMiddleware's constants: the
// random part, and the random part with its hexadecimal HMAC.
const (
	CsrfTokenValueLength        = 16
	CsrfTokenWithChecksumLength = 56
)

// CsrfAttribute is the request attribute that holds the salted token for
// forms (FormHelper writes it into the `_csrfToken` field).
const CsrfAttribute = "csrfToken"

// ErrCsrfAppliedTwice is returned when a request already has a CSRF token
// attribute: the middleware was added twice.
var ErrCsrfAppliedTwice = errors.New("a CSRF token is already set in the request; " +
	"ensure you do not have the CSRF middleware applied more than once")

// CsrfConfig configures CsrfProtectionMiddleware. Zero fields take
// CakePHP's defaults.
type CsrfConfig struct {
	// CookieName is the cookie that holds the token; "" is "csrfToken".
	CookieName string
	// Field is the body field forms send the token in; "" is "_csrfToken".
	Field string
	// Expiry is the cookie's lifetime; 0 is a session cookie. (CakePHP
	// also accepts strtotime strings such as "+1 hour".)
	Expiry time.Duration
	// Secure and HTTPOnly are the cookie's flags. The cookie of a request
	// over HTTPS (ServerRequest.IsSecure) is Secure whatever Secure says;
	// CakePHP leaves that to the 'secure' option.
	Secure   bool
	HTTPOnly bool
	// SameSite is the cookie's SameSite attribute, Lax when zero, as the
	// session cookie's (CakePHP sends none by default);
	// http.SameSiteDefaultMode sends none.
	SameSite http.SameSite
	// HostPrefix names the cookie "__Host-" followed by CookieName, and
	// sends it Secure, with Path "/" and no Domain, as browsers require of
	// such a cookie: a subdomain or a plain-HTTP response can then not
	// plant a token of its own choosing. The browser keeps a __Host-
	// cookie only from an HTTPS response. (Not in CakePHP, whose token is
	// not bound to the session either; see the http spec.)
	HostPrefix bool
	// SkipCheck, when it returns true for a request with data, lets the
	// request through without a token check (skipCheckCallback).
	SkipCheck func(req *ServerRequest) bool
}

// CsrfProtectionMiddleware protects unsafe requests against cross-site
// request forgery with a double-submit cookie, CakePHP's
// CsrfProtectionMiddleware. A GET without the cookie gets a new token in
// it; a request with data (PUT, POST, DELETE, PATCH, or a parsed body)
// must send the token back in the body field or the X-CSRF-Token header,
// else it is refused with 403. Tokens are HMACs of the salt
// (utility.SetSalt), and each request sees a freshly salted copy, so a
// token in a page does not reveal the cookie (BREACH).
type CsrfProtectionMiddleware struct {
	config CsrfConfig
}

// hostCookiePrefix is the cookie name prefix browsers keep only on a
// Secure cookie with Path "/" and no Domain.
const hostCookiePrefix = "__Host-"

// DevCookieSuffixEnv is the environment variable used by `cake dev` to isolate
// CSRF and session cookie names across parallel worktrees on localhost.
const DevCookieSuffixEnv = "GOCAKE_DEV_COOKIE_SUFFIX"

// sanitizeCookieSuffix restricts a cookie suffix to valid, predictable token
// characters ([A-Za-z0-9_-]) capped at 48 bytes.
func sanitizeCookieSuffix(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if isAlphaNum || c == '-' || c == '_' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	clean := strings.Trim(b.String(), "_-")
	if len(clean) > 48 {
		clean = strings.TrimRight(clean[:48], "_-")
	}
	return clean
}

// WithDevCookieSuffix returns a copy of c with CookieName suffixed by
// "_<suffix>" when suffix is non-empty, preventing localhost CSRF cookie
// collisions across parallel worktrees.
func (c CsrfConfig) WithDevCookieSuffix(suffix string) CsrfConfig {
	clean := sanitizeCookieSuffix(suffix)
	if clean == "" {
		return c
	}
	base := c.CookieName
	if base == "" {
		base = "csrfToken"
	}
	tag := "_" + clean
	if !strings.HasSuffix(base, tag) {
		c.CookieName = base + tag
	}
	return c
}

// DevCsrfConfig returns c isolated with the GOCAKE_DEV_COOKIE_SUFFIX
// environment variable when set.
func DevCsrfConfig(c CsrfConfig) CsrfConfig {
	return c.WithDevCookieSuffix(os.Getenv(DevCookieSuffixEnv))
}

// NewCsrfProtectionMiddleware returns the middleware for config.
func NewCsrfProtectionMiddleware(config CsrfConfig) *CsrfProtectionMiddleware {
	if config.CookieName == "" {
		config.CookieName = "csrfToken"
		if suffix := os.Getenv(DevCookieSuffixEnv); suffix != "" {
			config = config.WithDevCookieSuffix(suffix)
		}
	}
	if strings.HasPrefix(config.CookieName, hostCookiePrefix) {
		config.HostPrefix = true
	} else if config.HostPrefix {
		config.CookieName = hostCookiePrefix + config.CookieName
	}
	if config.Field == "" {
		config.Field = "_csrfToken"
	}
	if config.SameSite == 0 {
		config.SameSite = http.SameSiteLaxMode
	}
	return &CsrfProtectionMiddleware{config: config}
}

// Process implements Middleware.
func (m *CsrfProtectionMiddleware) Process(req *ServerRequest, next Handler) (*Response, error) {
	method := req.Method()
	hasData := method == http.MethodPut || method == http.MethodPost ||
		method == http.MethodDelete || method == http.MethodPatch || len(req.ParsedBody()) > 0

	if hasData && m.config.SkipCheck != nil && m.config.SkipCheck(req) {
		return next.Handle(req.WithoutData(m.config.Field))
	}
	if v, ok := req.Attribute(CsrfAttribute); ok && v != nil && v != "" {
		return nil, ErrCsrfAppliedTwice
	}

	// An empty cookie counts as one: a GET does not replace it, and the
	// request gets no token (CakePHP compares the cookie data with null).
	// A cookie that is not a token is treated as missing.
	cookie, hasCookie := req.Cookie(m.config.CookieName)
	if hasCookie && cookie != "" {
		salted, err := m.SaltToken(cookie)
		if err != nil {
			hasCookie = false
		} else {
			req = req.WithAttribute(CsrfAttribute, salted)
		}
	}

	if method == http.MethodGet && !hasCookie {
		token, err := m.CreateToken()
		if err != nil {
			return nil, err
		}
		salted, err := m.SaltToken(token)
		if err != nil {
			return nil, err
		}
		req = req.WithAttribute(CsrfAttribute, salted)
		resp, err := next.Handle(req)
		if err != nil {
			return resp, err
		}
		if resp == nil {
			return nil, ErrNoResponse
		}
		if err := resp.SetCookie(m.cookie(token, req)); err != nil {
			_ = resp.Close() // the response is not sent; its stream is released
			return nil, err
		}
		return resp, nil
	}

	if hasData {
		if err := m.validateToken(req); err != nil {
			return nil, err
		}
		req = req.WithoutData(m.config.Field)
	}
	return next.Handle(req)
}

var hexToken = regexp.MustCompile(`^[a-f0-9]{56}$`)

// CreateToken returns a new token for the cookie: random bytes and their
// HMAC under the salt, base64-encoded.
func (m *CsrfProtectionMiddleware) CreateToken() (string, error) {
	salt, err := utility.Salt()
	if err != nil {
		return "", err
	}
	value, err := utility.RandomBytes(CsrfTokenValueLength)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(append(value, hmacHex(value, salt)...)), nil
}

// SaltToken returns token XORed with random bytes, followed by those
// bytes, base64-encoded: a different string for every request that
// UnsaltToken turns back into token. Old-style hexadecimal tokens are
// returned as they are; a token that is not base64 is an error.
func (m *CsrfProtectionMiddleware) SaltToken(token string) (string, error) {
	if hexToken.MatchString(token) {
		return token, nil
	}
	decoded, ok := utility.Base64Decode(token)
	if !ok {
		return "", errors.New("invalid token data")
	}
	salt, err := utility.RandomBytes(max(len(decoded), 1))
	if err != nil {
		return "", err
	}
	salt = salt[:len(decoded)]
	salted := make([]byte, 0, 2*len(decoded))
	for i := range decoded {
		salted = append(salted, decoded[i]^salt[i])
	}
	return base64.StdEncoding.EncodeToString(append(salted, salt...)), nil
}

// UnsaltToken reverses SaltToken. A token that is not a salted token is
// returned unchanged.
func (m *CsrfProtectionMiddleware) UnsaltToken(token string) string {
	if hexToken.MatchString(token) {
		return token
	}
	decoded, ok := utility.Base64Decode(token)
	if !ok || len(decoded) != CsrfTokenWithChecksumLength*2 {
		return token
	}
	salted, salt := decoded[:CsrfTokenWithChecksumLength], decoded[CsrfTokenWithChecksumLength:]
	out := make([]byte, CsrfTokenWithChecksumLength)
	for i := range out {
		out[i] = salted[i] ^ salt[i]
	}
	return base64.StdEncoding.EncodeToString(out)
}

// verifyToken reports whether token carries a valid HMAC of its random
// part under the salt.
func (m *CsrfProtectionMiddleware) verifyToken(token string) bool {
	var decoded []byte
	if hexToken.MatchString(token) {
		decoded = []byte(token)
	} else {
		var ok bool
		if decoded, ok = utility.Base64Decode(token); !ok {
			return false
		}
	}
	if len(decoded) <= CsrfTokenValueLength {
		return false
	}
	salt, err := utility.Salt()
	if err != nil {
		return false
	}
	key, mac := decoded[:CsrfTokenValueLength], decoded[CsrfTokenValueLength:]
	return hmac.Equal(mac, hmacHex(key, salt))
}

// hmacHex is PHP's hash_hmac('sha1', value, salt): the hexadecimal digest.
func hmacHex(value []byte, salt string) []byte {
	h := hmac.New(sha1.New, []byte(salt))
	h.Write(value)
	return []byte(hex.EncodeToString(h.Sum(nil)))
}

// validateToken is _validateToken: the cookie must be a valid token, and
// the body field or the X-CSRF-Token header must match it.
func (m *CsrfProtectionMiddleware) validateToken(req *ServerRequest) error {
	cookie, ok := req.Cookie(m.config.CookieName)
	if !ok || cookie == "" {
		return NewForbiddenError("Missing or incorrect CSRF cookie type.")
	}
	if !m.verifyToken(cookie) {
		e := NewForbiddenError("Missing or invalid CSRF cookie.")
		expired := m.cookie("", req) //nolint:gosec // the configured flags, on a cookie that is being deleted
		expired.MaxAge = -1
		expired.Expires = time.Unix(1, 0)
		e.Headers = http.Header{"Set-Cookie": {cookieHeader(expired)}}
		return e
	}
	post := m.UnsaltToken(req.DataString(m.config.Field))
	if subtle.ConstantTimeCompare([]byte(post), []byte(cookie)) == 1 {
		return nil
	}
	header := m.UnsaltToken(req.HeaderLine("X-CSRF-Token"))
	if subtle.ConstantTimeCompare([]byte(header), []byte(cookie)) == 1 {
		return nil
	}
	return NewForbiddenError("CSRF token from either the request body or request headers did not match or is missing.")
}

// cookie is _createCookie. Its path is the request's "webroot" attribute,
// "/" when there is none or HostPrefix is set.
func (m *CsrfProtectionMiddleware) cookie(value string, req *ServerRequest) *http.Cookie {
	path := "/"
	if w, ok := req.Attribute("webroot"); ok && !m.config.HostPrefix {
		if s, ok := w.(string); ok && s != "" {
			path = s
		}
	}
	c := &http.Cookie{ //nolint:gosec // Secure follows HTTPS or the config, the other flags are the application's choice (CsrfConfig)
		Name:     m.config.CookieName,
		Value:    value,
		Path:     path,
		Secure:   m.config.Secure || m.config.HostPrefix || req.IsSecure(),
		HttpOnly: m.config.HTTPOnly,
		SameSite: m.config.SameSite,
	}
	if m.config.Expiry > 0 {
		c.Expires = time.Now().Add(m.config.Expiry)
	}
	return c
}
