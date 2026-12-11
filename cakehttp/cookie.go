package cakehttp

import (
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/utility/cakehash"
)

// CookieExpiresFormat matches CakePHP's CookieInterface::EXPIRES_FORMAT.
const CookieExpiresFormat = "Mon, 02-Jan-2006 15:04:05 MST"

// SameSite represents CakePHP's SameSiteEnum cookie attribute.
type SameSite string

const (
	// SameSiteEmpty represents an unset SameSite attribute.
	SameSiteEmpty SameSite = ""
	// SameSiteLax corresponds to SameSite=Lax.
	SameSiteLax SameSite = "Lax"
	// SameSiteStrict corresponds to SameSite=Strict.
	SameSiteStrict SameSite = "Strict"
	// SameSiteNone corresponds to SameSite=None.
	SameSiteNone SameSite = "None"
)

// ErrInvalidSameSite is returned when a SameSite attribute value is invalid.
var ErrInvalidSameSite = errors.New("invalid SameSite value")

// ErrCookieNotFound is returned by CookieCollection.Get when a cookie does not exist.
var ErrCookieNotFound = errors.New("cookie not found")

var gmtZone = time.FixedZone("GMT", 0)

// ParseSameSite resolves a case-insensitive SameSite string ("lax", "STRICT",
// "None", or ""). An unknown non-empty string returns ErrInvalidSameSite.
func ParseSameSite(v string) (SameSite, error) {
	if v == "" {
		return SameSiteEmpty, nil
	}
	switch strings.ToLower(v) {
	case "lax":
		return SameSiteLax, nil
	case "strict":
		return SameSiteStrict, nil
	case "none":
		return SameSiteNone, nil
	default:
		return SameSiteEmpty, fmt.Errorf("%w: %q", ErrInvalidSameSite, v)
	}
}

// CookieOptions configures Cookie creation and defaults, porting CakePHP's
// Cookie::create and Cookie::setDefaults option keys.
type CookieOptions struct {
	Expires     *time.Time
	HasExpires  bool
	Path        *string
	Domain      *string
	Secure      *bool
	HTTPOnly    *bool
	SameSite    *SameSite
	SameSiteRaw *string
}

type cookieDefaultsState struct {
	expires  *time.Time
	path     string
	domain   string
	secure   bool
	httpOnly bool
	sameSite SameSite
}

var (
	cookieDefaultsMu sync.RWMutex
	cookieDefaults   = cookieDefaultsState{
		path: "/",
	}
)

// SetCookieDefaults sets global defaults for newly created Cookies, porting
// CakePHP's Cookie::setDefaults. Returns an error if SameSiteRaw is invalid.
func SetCookieDefaults(opts CookieOptions) error {
	var ss *SameSite
	if opts.SameSiteRaw != nil {
		parsed, err := ParseSameSite(*opts.SameSiteRaw)
		if err != nil {
			return err
		}
		ss = &parsed
	} else if opts.SameSite != nil {
		if *opts.SameSite != SameSiteEmpty {
			parsed, err := ParseSameSite(string(*opts.SameSite))
			if err != nil {
				return err
			}
			ss = &parsed
		} else {
			empty := SameSiteEmpty
			ss = &empty
		}
	}

	cookieDefaultsMu.Lock()
	defer cookieDefaultsMu.Unlock()
	if opts.HasExpires || opts.Expires != nil {
		if opts.Expires == nil {
			cookieDefaults.expires = nil
		} else {
			t := opts.Expires.In(gmtZone)
			cookieDefaults.expires = &t
		}
	}
	if opts.Path != nil {
		cookieDefaults.path = *opts.Path
	}
	if opts.Domain != nil {
		cookieDefaults.domain = *opts.Domain
	}
	if opts.Secure != nil {
		cookieDefaults.secure = *opts.Secure
	}
	if opts.HTTPOnly != nil {
		cookieDefaults.httpOnly = *opts.HTTPOnly
	}
	if ss != nil {
		cookieDefaults.sameSite = *ss
	}
	return nil
}

// ResetCookieDefaults restores Cookie defaults to CakePHP's initial values.
func ResetCookieDefaults() {
	cookieDefaultsMu.Lock()
	defer cookieDefaultsMu.Unlock()
	cookieDefaults = cookieDefaultsState{path: "/"}
}

func snapshotCookieDefaults() cookieDefaultsState {
	cookieDefaultsMu.RLock()
	defer cookieDefaultsMu.RUnlock()
	d := cookieDefaults
	if d.expires != nil {
		t := *d.expires
		d.expires = &t
	}
	return d
}

// Cookie is an immutable HTTP cookie porting CakePHP's Http\Cookie\Cookie.
type Cookie struct {
	name       string
	mu         sync.Mutex
	value      any // string or map[string]any / []any
	isExpanded bool
	expiresAt  *time.Time
	path       string
	domain     string
	secure     bool
	httpOnly   bool
	sameSite   SameSite
}

// NewCookie creates a Cookie with CakePHP's validation and global defaults.
// value may be a string, scalar, map[string]any, or []any.
func NewCookie(name string, value any, opts ...CookieOptions) (*Cookie, error) {
	var opt CookieOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	return CreateCookie(name, value, opt)
}

// CreateCookie creates a Cookie from name, value, and options, applying
// Cookie defaults for unset fields.
func CreateCookie(name string, value any, opts CookieOptions) (*Cookie, error) {
	if err := validateCakeCookieName(name); err != nil {
		return nil, err
	}
	def := snapshotCookieDefaults()

	c := &Cookie{
		name:     name,
		path:     def.path,
		domain:   def.domain,
		secure:   def.secure,
		httpOnly: def.httpOnly,
		sameSite: def.sameSite,
	}
	if def.expires != nil {
		t := *def.expires
		c.expiresAt = &t
	}
	c.setValue(value)

	if opts.Path != nil {
		c.path = *opts.Path
	}
	if opts.Domain != nil {
		c.domain = *opts.Domain
	}
	if opts.Secure != nil {
		c.secure = *opts.Secure
	}
	if opts.HTTPOnly != nil {
		c.httpOnly = *opts.HTTPOnly
	}
	if opts.HasExpires || opts.Expires != nil {
		if opts.Expires == nil {
			c.expiresAt = nil
		} else {
			t := opts.Expires.In(gmtZone)
			c.expiresAt = &t
		}
	}
	if opts.SameSiteRaw != nil {
		ss, err := ParseSameSite(*opts.SameSiteRaw)
		if err != nil {
			return nil, err
		}
		c.sameSite = ss
	} else if opts.SameSite != nil {
		ss, err := ParseSameSite(string(*opts.SameSite))
		if err != nil {
			return nil, err
		}
		c.sameSite = ss
	}
	return c, nil
}

func validateCakeCookieName(name string) error {
	if strings.ContainsAny(name, "=,;\t\r\n\v\f") {
		return fmt.Errorf("%w: the cookie name `%s` contains invalid characters", ErrInvalidCookie, name)
	}
	if name == "" {
		return fmt.Errorf("%w: the cookie name cannot be empty", ErrInvalidCookie)
	}
	return nil
}

func (c *Cookie) setValue(value any) {
	switch v := value.(type) {
	case nil:
		c.isExpanded = false
		c.value = ""
	case string:
		c.isExpanded = false
		c.value = v
	case map[string]any, []any:
		c.isExpanded = true
		c.value = deepCloneCookieValue(v)
	case bool:
		c.isExpanded = false
		if v {
			c.value = "1"
		} else {
			c.value = ""
		}
	default:
		c.isExpanded = false
		c.value = fmt.Sprint(v)
	}
}

func deepCloneCookieValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = deepCloneCookieValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = deepCloneCookieValue(val)
		}
		return out
	default:
		return v
	}
}

var cookieDateLayouts = []string{
	time.RFC1123,
	time.RFC1123Z,
	"Mon, 02-Jan-2006 15:04:05 MST",
	"Mon, 02-Jan-2006 15:04:05 -0700",
	"Mon, 02-Jan-2006 15:04:05",
	"Mon, 02 Jan 2006 15:04:05 MST",
	"Mon, 02 Jan 2006 15:04:05",
	"Monday, 02-Jan-06 15:04:05 MST",
	"Mon, 2-Jan-2006 15:04:05 MST",
	"Mon, 2-Jan-2006 15:04:05",
	time.RFC850,
	time.ANSIC,
}

func parseCookieDate(s string) (*time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil, false
	}
	if sec, err := strconv.ParseInt(s, 10, 64); err == nil {
		t := time.Unix(sec, 0).In(gmtZone)
		return &t, true
	}
	for _, layout := range cookieDateLayouts {
		if t, err := time.ParseInLocation(layout, s, gmtZone); err == nil {
			t = t.In(gmtZone)
			return &t, true
		}
	}
	return nil, false
}

// CreateCookieFromHeaderString parses a Set-Cookie header string into a Cookie,
// porting CakePHP's Cookie::createFromHeaderString.
func CreateCookieFromHeaderString(header string, defaults CookieOptions) (*Cookie, error) {
	const placeholder = "{__cookie_replace__}"
	var parts []string
	if strings.Contains(header, `";"`) {
		replaced := strings.ReplaceAll(header, `";"`, placeholder)
		for _, p := range strings.Split(replaced, ";") {
			parts = append(parts, strings.ReplaceAll(p, placeholder, `";"`))
		}
	} else {
		for _, p := range strings.Split(header, ";") {
			parts = append(parts, strings.TrimLeft(p, " \t"))
		}
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("%w: the cookie name cannot be empty", ErrInvalidCookie)
	}
	first := parts[0]
	parts = parts[1:]

	rawName, rawVal, _ := strings.Cut(first, "=")
	name, err := url.QueryUnescape(rawName)
	if err != nil {
		name = rawName
	}
	value, err := url.QueryUnescape(rawVal)
	if err != nil {
		value = rawVal
	}

	opts := defaults
	hasMaxAge := false
	for _, part := range parts {
		if part == "" {
			continue
		}
		k, v, hasEq := strings.Cut(part, "=")
		key := strings.ToLower(k)
		switch key {
		case "path":
			if !hasEq {
				return nil, fmt.Errorf("%w: invalid path attribute", ErrInvalidCookie)
			}
			val := v
			opts.Path = &val
		case "domain":
			if !hasEq {
				return nil, fmt.Errorf("%w: invalid domain attribute", ErrInvalidCookie)
			}
			val := v
			opts.Domain = &val
		case "secure":
			// CakePHP passes a non-bool string to bool $secure and throws TypeError when Secure=true is used.
			if hasEq {
				return nil, fmt.Errorf("%w: secure attribute must not have a value", ErrInvalidCookie)
			}
			b := true
			opts.Secure = &b
		case "httponly":
			if hasEq {
				return nil, fmt.Errorf("%w: httponly attribute must not have a value", ErrInvalidCookie)
			}
			b := true
			opts.HTTPOnly = &b
		case "expires":
			if !hasMaxAge {
				if t, ok := parseCookieDate(v); ok {
					opts.Expires = t
					opts.HasExpires = true
				} else {
					opts.Expires = nil
					opts.HasExpires = true
				}
			}
		case "max-age":
			secs, _ := strconv.Atoi(strings.TrimSpace(v))
			t := time.Now().UTC().Add(time.Duration(secs) * time.Second).In(gmtZone)
			opts.Expires = &t
			opts.HasExpires = true
			hasMaxAge = true
		case "samesite":
			if ss, err := ParseSameSite(v); err == nil {
				opts.SameSite = &ss
				opts.SameSiteRaw = nil
			} else {
				// RFC draft-west-first-party-cookies-07: ignore invalid SameSite in headers.
				empty := SameSiteEmpty
				opts.SameSite = &empty
				opts.SameSiteRaw = nil
			}
		}
	}

	return CreateCookie(name, value, opts)
}

func (c *Cookie) clone() *Cookie {
	c.mu.Lock()
	defer c.mu.Unlock()
	cp := &Cookie{
		name:       c.name,
		value:      deepCloneCookieValue(c.value),
		isExpanded: c.isExpanded,
		path:       c.path,
		domain:     c.domain,
		secure:     c.secure,
		httpOnly:   c.httpOnly,
		sameSite:   c.sameSite,
	}
	if c.expiresAt != nil {
		t := *c.expiresAt
		cp.expiresAt = &t
	}
	return cp
}

// Name returns the cookie name.
func (c *Cookie) Name() string { return c.name }

// ID returns CakePHP's unique cookie identifier "name;domain;path".
func (c *Cookie) ID() string { return c.name + ";" + c.domain + ";" + c.path }

// WithName returns a copy with the name changed, validating the new name.
func (c *Cookie) WithName(name string) (*Cookie, error) {
	if err := validateCakeCookieName(name); err != nil {
		return nil, err
	}
	cp := c.clone()
	cp.name = name
	return cp, nil
}

// Value returns the cookie value (string or expanded map/slice).
func (c *Cookie) Value() any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return deepCloneCookieValue(c.value)
}

// ScalarValue returns the value as a string, JSON-encoding expanded complex values.
func (c *Cookie) ScalarValue() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.scalarValueLocked()
}

func (c *Cookie) scalarValueLocked() string {
	if c.isExpanded {
		if s, ok := c.value.(string); ok {
			return s
		}
		data, err := json.Marshal(c.value)
		if err != nil {
			return ""
		}
		return string(data)
	}
	s, _ := c.value.(string)
	return s
}

// WithValue returns a copy with value replaced.
func (c *Cookie) WithValue(value any) *Cookie {
	cp := c.clone()
	cp.setValue(value)
	return cp
}

// Path returns the cookie path.
func (c *Cookie) Path() string { return c.path }

// WithPath returns a copy with path set.
func (c *Cookie) WithPath(path string) *Cookie {
	cp := c.clone()
	cp.path = path
	return cp
}

// Domain returns the cookie domain.
func (c *Cookie) Domain() string { return c.domain }

// WithDomain returns a copy with domain set.
func (c *Cookie) WithDomain(domain string) *Cookie {
	cp := c.clone()
	cp.domain = domain
	return cp
}

// IsSecure reports whether the Secure flag is set.
func (c *Cookie) IsSecure() bool { return c.secure }

// WithSecure returns a copy with the Secure flag set.
func (c *Cookie) WithSecure(secure bool) *Cookie {
	cp := c.clone()
	cp.secure = secure
	return cp
}

// IsHTTPOnly reports whether the HttpOnly flag is set.
func (c *Cookie) IsHTTPOnly() bool { return c.httpOnly }

// WithHTTPOnly returns a copy with the HttpOnly flag set.
func (c *Cookie) WithHTTPOnly(httpOnly bool) *Cookie {
	cp := c.clone()
	cp.httpOnly = httpOnly
	return cp
}

// Expiry returns the expiration time (in GMT), or nil for a session cookie.
func (c *Cookie) Expiry() *time.Time {
	if c.expiresAt == nil {
		return nil
	}
	t := *c.expiresAt
	return &t
}

// ExpiresTimestamp returns the Unix timestamp of the expiry and true, or (0, false).
func (c *Cookie) ExpiresTimestamp() (int64, bool) {
	if c.expiresAt == nil {
		return 0, false
	}
	return c.expiresAt.Unix(), true
}

// FormattedExpires returns the formatted Expires header value, or "".
func (c *Cookie) FormattedExpires() string {
	if c.expiresAt == nil {
		return ""
	}
	return c.expiresAt.In(gmtZone).Format(CookieExpiresFormat)
}

// WithExpiry returns a copy with expiry set (converted to GMT).
func (c *Cookie) WithExpiry(t time.Time) *Cookie {
	cp := c.clone()
	gmt := t.In(gmtZone)
	cp.expiresAt = &gmt
	return cp
}

// WithNeverExpire returns a copy expiring on 2038-01-01 00:00:00 GMT.
func (c *Cookie) WithNeverExpire() *Cookie {
	cp := c.clone()
	t := time.Date(2038, 1, 1, 0, 0, 0, 0, gmtZone)
	cp.expiresAt = &t
	return cp
}

// WithExpired returns a copy expired at Unix timestamp 1 (1970-01-01 00:00:01 GMT).
func (c *Cookie) WithExpired() *Cookie {
	cp := c.clone()
	t := time.Unix(1, 0).In(gmtZone)
	cp.expiresAt = &t
	return cp
}

// IsExpired reports whether the cookie is expired relative to now (or time.Now().UTC()).
func (c *Cookie) IsExpired(now ...time.Time) bool {
	if c.expiresAt == nil {
		return false
	}
	ref := time.Now().UTC()
	if len(now) > 0 {
		ref = now[0].UTC()
	}
	return c.expiresAt.Before(ref)
}

// SameSite returns the SameSite attribute.
func (c *Cookie) SameSite() SameSite { return c.sameSite }

// WithSameSite returns a copy with the SameSite attribute set.
func (c *Cookie) WithSameSite(sameSite string) (*Cookie, error) {
	ss, err := ParseSameSite(sameSite)
	if err != nil {
		return nil, err
	}
	cp := c.clone()
	cp.sameSite = ss
	return cp, nil
}

// IsExpanded reports whether a complex JSON/legacy value has been expanded.
func (c *Cookie) IsExpanded() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.isExpanded
}

func (c *Cookie) expandLocked() {
	if c.isExpanded {
		return
	}
	c.isExpanded = true
	s, ok := c.value.(string)
	if !ok {
		return
	}
	c.value = expandCookieString(s)
}

func expandCookieString(s string) any {
	if len(s) > 0 && (s[0] == '{' || s[0] == '[') {
		var decoded any
		if err := json.Unmarshal([]byte(s), &decoded); err == nil && decoded != nil {
			return decoded
		}
		return s
	}
	m := map[string]any{}
	for pair := range strings.SplitSeq(s, ",") {
		k, v, ok := strings.Cut(pair, "|")
		if !ok {
			return k
		}
		m[k] = v
	}
	return m
}

// Check reports whether path exists in the cookie's expanded data.
func (c *Cookie) Check(path string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expandLocked()
	return cakehash.Check(c.value, path)
}

// Read returns the cookie's expanded data (when path == "") or the value at path.
func (c *Cookie) Read(path string) any {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.expandLocked()
	if path == "" {
		return deepCloneCookieValue(c.value)
	}
	return deepCloneCookieValue(cakehash.Get(c.value, path, nil))
}

// WithAddedValue returns a copy with value inserted at dot path in the cookie's data.
func (c *Cookie) WithAddedValue(path string, value any) *Cookie {
	cp := c.clone()
	cp.expandLocked()
	if _, ok := cp.value.(map[string]any); !ok {
		if _, ok := cp.value.([]any); !ok {
			cp.value = map[string]any{}
		}
	}
	updated, err := cakehash.Insert(cp.value, path, value)
	if err == nil {
		cp.value = updated
	}
	return cp
}

// WithoutAddedValue returns a copy with path removed from the cookie's data.
func (c *Cookie) WithoutAddedValue(path string) *Cookie {
	cp := c.clone()
	cp.expandLocked()
	updated, err := cakehash.Remove(cp.value, path)
	if err == nil {
		cp.value = updated
	}
	return cp
}

// ToHeaderValue renders the Set-Cookie header value, porting CakePHP's
// Cookie::toHeaderValue.
func (c *Cookie) ToHeaderValue() string {
	c.mu.Lock()
	val := c.scalarValueLocked()
	c.mu.Unlock()

	parts := []string{fmt.Sprintf("%s=%s", c.name, utility.RawURLEncode(val))}
	if c.expiresAt != nil {
		parts = append(parts, fmt.Sprintf("expires=%s", c.FormattedExpires()))
	}
	if c.path != "" {
		parts = append(parts, fmt.Sprintf("path=%s", c.path))
	}
	if c.domain != "" {
		parts = append(parts, fmt.Sprintf("domain=%s", c.domain))
	}
	if c.sameSite != SameSiteEmpty {
		parts = append(parts, fmt.Sprintf("samesite=%s", c.sameSite))
	}
	if c.secure {
		parts = append(parts, "secure")
	}
	if c.httpOnly {
		parts = append(parts, "httponly")
	}
	return strings.Join(parts, "; ")
}

// Options returns the cookie's attributes as a map matching Cookie::getOptions.
func (c *Cookie) Options() map[string]any {
	ts, _ := c.ExpiresTimestamp()
	opts := map[string]any{
		"expires":  ts,
		"path":     c.path,
		"domain":   c.domain,
		"secure":   c.secure,
		"httponly": c.httpOnly,
	}
	if c.sameSite != SameSiteEmpty {
		opts["samesite"] = string(c.sameSite)
	}
	return opts
}

// ToArray returns the cookie as a map matching Cookie::toArray.
func (c *Cookie) ToArray() map[string]any {
	out := c.Options()
	out["name"] = c.name
	out["value"] = c.ScalarValue()
	return out
}

// ToHTTPCookie converts this Cookie into a net/http *http.Cookie.
func (c *Cookie) ToHTTPCookie() *http.Cookie {
	hc := &http.Cookie{ //nolint:gosec // G124: mirrors this Cookie's configured attributes faithfully
		Name:     c.name,
		Value:    c.ScalarValue(),
		Path:     c.path,
		Domain:   c.domain,
		Secure:   c.secure,
		HttpOnly: c.httpOnly,
	}
	if c.expiresAt != nil {
		hc.Expires = *c.expiresAt
	}
	switch c.sameSite {
	case SameSiteLax:
		hc.SameSite = http.SameSiteLaxMode
	case SameSiteStrict:
		hc.SameSite = http.SameSiteStrictMode
	case SameSiteNone:
		hc.SameSite = http.SameSiteNoneMode
	}
	return hc
}

// CookieFromHTTPCookie converts a net/http *http.Cookie into a CakePHP *Cookie.
func CookieFromHTTPCookie(hc *http.Cookie) (*Cookie, error) {
	path := hc.Path
	if path == "" {
		path = "/"
	}
	domain := hc.Domain
	secure := hc.Secure
	httpOnly := hc.HttpOnly
	opts := CookieOptions{
		Path:     &path,
		Domain:   &domain,
		Secure:   &secure,
		HTTPOnly: &httpOnly,
	}
	if !hc.Expires.IsZero() {
		t := hc.Expires.In(gmtZone)
		opts.Expires = &t
		opts.HasExpires = true
	}
	var ss SameSite
	switch hc.SameSite {
	case http.SameSiteLaxMode:
		ss = SameSiteLax
	case http.SameSiteStrictMode:
		ss = SameSiteStrict
	case http.SameSiteNoneMode:
		ss = SameSiteNone
	}
	if ss != SameSiteEmpty {
		opts.SameSite = &ss
	}
	return CreateCookie(hc.Name, hc.Value, opts)
}

// CookiePair is an ordered name/value pair for Cookie headers.
type CookiePair struct {
	Name  string
	Value string
}

// CookieCollection is an immutable, ordered collection of Cookie values,
// porting CakePHP's Http\Cookie\CookieCollection.
type CookieCollection struct {
	cookies []*Cookie
}

// NewCookieCollection creates a CookieCollection from cookies, deduplicating
// by Cookie.ID() (later cookies with the same ID overwrite earlier ones).
func NewCookieCollection(cookies ...*Cookie) *CookieCollection {
	cc := &CookieCollection{}
	for _, c := range cookies {
		if c == nil {
			continue
		}
		cc.setInPlace(c)
	}
	return cc
}

// CreateCookieCollectionFromHeader parses Set-Cookie headers into a
// CookieCollection, applying domain matching when defaults.Domain is non-empty
// and skipping invalid cookies.
func CreateCookieCollectionFromHeader(headers []string, defaults CookieOptions) *CookieCollection {
	var sourceDomain string
	if defaults.Domain != nil {
		sourceDomain = *defaults.Domain
	}
	var parsed []*Cookie
	for _, h := range headers {
		c, err := CreateCookieFromHeaderString(h, defaults)
		if err != nil {
			continue
		}
		if sourceDomain != "" {
			cd := c.Domain()
			if cd != sourceDomain &&
				!strings.HasSuffix(sourceDomain, "."+cd) &&
				!strings.HasSuffix(cd, "."+sourceDomain) {
				continue
			}
		}
		parsed = append(parsed, c)
	}
	return NewCookieCollection(parsed...)
}

// CreateCookieCollectionFromServerRequest builds a CookieCollection from req's cookies.
func CreateCookieCollectionFromServerRequest(req *ServerRequest) *CookieCollection {
	raw := req.Cookies()
	keys := make([]string, 0, len(raw))
	for k := range raw {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var cookies []*Cookie
	for _, name := range keys {
		if c, err := NewCookie(name, raw[name]); err == nil {
			cookies = append(cookies, c)
		}
	}
	return NewCookieCollection(cookies...)
}

func (cc *CookieCollection) setInPlace(c *Cookie) {
	id := c.ID()
	for i, existing := range cc.cookies {
		if existing.ID() == id {
			cc.cookies[i] = c
			return
		}
	}
	cc.cookies = append(cc.cookies, c)
}

func (cc *CookieCollection) clone() *CookieCollection {
	return &CookieCollection{cookies: slices.Clone(cc.cookies)}
}

// Count returns the number of cookies in the collection.
func (cc *CookieCollection) Count() int {
	if cc == nil {
		return 0
	}
	return len(cc.cookies)
}

// Add returns a new CookieCollection with c added (replacing any cookie with the same ID).
func (cc *CookieCollection) Add(c *Cookie) *CookieCollection {
	if cc == nil {
		return NewCookieCollection(c)
	}
	cp := cc.clone()
	if c != nil {
		cp.setInPlace(c)
	}
	return cp
}

// Lookup returns the first cookie matching name case-insensitively, or nil.
func (cc *CookieCollection) Lookup(name string) *Cookie {
	if cc == nil {
		return nil
	}
	for _, c := range cc.cookies {
		if strings.EqualFold(c.Name(), name) {
			return c
		}
	}
	return nil
}

// Has reports whether a cookie with name (case-insensitive) exists.
func (cc *CookieCollection) Has(name string) bool {
	return cc.Lookup(name) != nil
}

// Get returns the first cookie matching name case-insensitively, or an error
// wrapping ErrCookieNotFound.
func (cc *CookieCollection) Get(name string) (*Cookie, error) {
	if c := cc.Lookup(name); c != nil {
		return c, nil
	}
	return nil, fmt.Errorf("%w: cookie `%s` not found; use `Has()` to check first for existence", ErrCookieNotFound, name)
}

// Remove returns a new CookieCollection with all cookies matching name
// (case-insensitively) removed.
func (cc *CookieCollection) Remove(name string) *CookieCollection {
	if cc == nil {
		return NewCookieCollection()
	}
	out := make([]*Cookie, 0, len(cc.cookies))
	for _, c := range cc.cookies {
		if !strings.EqualFold(c.Name(), name) {
			out = append(out, c)
		}
	}
	return &CookieCollection{cookies: out}
}

// All returns a slice copy of all cookies in insertion order.
func (cc *CookieCollection) All() []*Cookie {
	if cc == nil {
		return nil
	}
	return slices.Clone(cc.cookies)
}

// Iter iterates over all cookies in insertion order.
func (cc *CookieCollection) Iter() iter.Seq[*Cookie] {
	return func(yield func(*Cookie) bool) {
		if cc == nil {
			return
		}
		for _, c := range cc.cookies {
			if !yield(c) {
				return
			}
		}
	}
}

// BuildCookieHeader computes the Cookie request header value for a request to
// (scheme, host, path) merged with extra cookies (which take precedence and
// appear first, matching CakePHP's `$extraCookies + $cookies`). It also returns
// any size-limit warnings for cookies exceeding 4096 bytes.
func (cc *CookieCollection) BuildCookieHeader(scheme, host, path string, extra ...CookiePair) (string, []string) {
	if path == "" {
		path = "/"
	}
	matched := cc.findMatchingCookies(scheme, host, path)
	seen := make(map[string]bool, len(extra)+len(matched))
	pairs := make([]CookiePair, 0, len(extra)+len(matched))
	for _, e := range extra {
		if !seen[e.Name] {
			seen[e.Name] = true
			pairs = append(pairs, e)
		}
	}
	for _, m := range matched {
		if !seen[m.Name] {
			seen[m.Name] = true
			pairs = append(pairs, m)
		}
	}
	if len(pairs) == 0 {
		return "", nil
	}
	encoded := make([]string, 0, len(pairs))
	var warnings []string
	for _, p := range pairs {
		item := fmt.Sprintf("%s=%s", utility.RawURLEncode(p.Name), utility.RawURLEncode(p.Value))
		if len(item) > 4096 {
			warnings = append(warnings, fmt.Sprintf("The cookie `%s` exceeds the recommended maximum cookie length of 4096 bytes.", p.Name))
		}
		encoded = append(encoded, item)
	}
	return strings.Join(encoded, "; "), warnings
}

func (cc *CookieCollection) findMatchingCookies(scheme, host, path string) []CookiePair {
	if cc == nil {
		return nil
	}
	now := time.Now().UTC()
	var out []CookiePair
	idxByName := map[string]int{}
	for _, c := range cc.cookies {
		if strings.EqualFold(scheme, "http") && c.IsSecure() {
			continue
		}
		if !strings.HasPrefix(path, c.Path()) {
			continue
		}
		if c.IsExpired(now) {
			continue
		}
		domain := strings.TrimLeft(c.Domain(), ".")
		if host == domain || strings.HasSuffix(host, "."+domain) {
			name := c.Name()
			val := c.ScalarValue()
			if idx, ok := idxByName[name]; ok {
				out[idx].Value = val
			} else {
				idxByName[name] = len(out)
				out = append(out, CookiePair{Name: name, Value: val})
			}
		}
	}
	return out
}

// AddFromHeaders returns a new CookieCollection updated with Set-Cookie
// headers from a response to a request for (host, path), removing any cookies
// for matching host and path that are now expired.
func (cc *CookieCollection) AddFromHeaders(setCookies []string, host, path string) *CookieCollection {
	if path == "" {
		path = "/"
	}
	h, p := host, path
	incoming := CreateCookieCollectionFromHeader(setCookies, CookieOptions{
		Domain: &h,
		Path:   &p,
	})
	var next *CookieCollection
	if cc == nil {
		next = NewCookieCollection()
	} else {
		next = cc.clone()
	}
	for _, c := range incoming.cookies {
		next.setInPlace(c)
	}
	next.removeExpired(host, path)
	return next
}

// AddFromResponse extracts Set-Cookie headers from resp using req's host and path.
func (cc *CookieCollection) AddFromResponse(resp *Response, req *ServerRequest) *CookieCollection {
	host := req.Host()
	if h, _, ok := strings.Cut(host, ":"); ok {
		host = h
	}
	path := req.Path()
	if path == "" {
		path = "/"
	}
	setCookies := slices.Clone(resp.Header().Values("Set-Cookie"))
	for _, hc := range resp.Cookies() {
		if v := cookieHeader(hc); v != "" {
			setCookies = append(setCookies, v)
		}
	}
	return cc.AddFromHeaders(setCookies, host, path)
}

func (cc *CookieCollection) removeExpired(host, path string) {
	now := time.Now().UTC()
	out := make([]*Cookie, 0, len(cc.cookies))
	for _, c := range cc.cookies {
		if c.IsExpired(now) && strings.HasPrefix(path, c.Path()) && strings.HasSuffix(c.Domain(), host) {
			continue
		}
		out = append(out, c)
	}
	cc.cookies = out
}
