package authentication

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
	"golang.org/x/crypto/bcrypt"
)

// Errors returned by CookieAuthenticator.
var (
	ErrInvalidSalt           = errors.New("salt must be a non-empty string")
	ErrInvalidCookieExpiry   = errors.New("invalid `cookie.expires` value")
	ErrMissingIdentityFields = errors.New("required fields cannot be found in entity")
)

// CookieConfig configures the remember-me cookie written by CookieAuthenticator.
type CookieConfig struct {
	// Name is the cookie name; "CookieAuth" when empty.
	Name string
	// Expires specifies when the cookie and token expire: a time.Time,
	// time.Duration (added to Now), int/int64 unix timestamp, or string
	// (relative such as "+7 days" or absolute datetime such as
	// "2030-01-01 00:00:00"). Defaults to "+7 days" when nil or "".
	Expires any
	// Path is the cookie path; "/" when empty.
	Path string
	// Domain is the cookie domain.
	Domain string
	// Secure marks the cookie Secure.
	Secure bool
	// HTTPOnly marks the cookie HttpOnly.
	HTTPOnly bool
	// SameSite sets the cookie SameSite attribute.
	SameSite http.SameSite
}

// CookieAuthenticatorConfig configures a CookieAuthenticator.
// The zero value matches CakePHP's defaults: cookie "CookieAuth" expiring in
// "+7 days", remember-me field "remember_me", username/password fields
// "username"/"password", HMAC key from utility.Salt(), legacy 2-part tokens
// accepted during grace period with max bcrypt cost 15.
type CookieAuthenticatorConfig struct {
	// LoginURL restricts PersistIdentity to matching URLs; nil accepts any URL.
	LoginURL []string
	// URLChecker compares the request with LoginURL; DefaultURLChecker when nil.
	URLChecker URLChecker
	// URLCheckOptions are passed to the URL checker.
	URLCheckOptions URLCheckOptions
	// RememberMeField is the POST body field that triggers PersistIdentity;
	// "remember_me" when empty.
	RememberMeField string
	// UsernameField and PasswordField are the identity fields used in the token;
	// "username" and "password" when empty.
	UsernameField string
	PasswordField string
	// Cookie configures the remember-me HTTP cookie.
	Cookie CookieConfig
	// PasswordHasher verifies legacy v1 tokens; DefaultPasswordHasher when nil.
	PasswordHasher PasswordHasher
	// Salt overrides the HMAC key for v2 tokens and legacy v1 HMAC salt.
	// When empty (and not explicitly set empty via SetSalt), falls back to utility.Salt().
	Salt string
	// DisableLegacySalt disables the SHA1 HMAC salt for legacy v1 tokens only
	// (CakePHP's salt => false). v2 tokens always use an HMAC key.
	DisableLegacySalt bool
	// DisableLegacyTokens rejects legacy 2-part tokens (CakePHP's legacyTokens => false).
	DisableLegacyTokens bool
	// LegacyMaxBcryptCost caps the bcrypt work factor accepted on legacy v1 tokens
	// to prevent CPU exhaustion from forged tokens; 15 when zero.
	LegacyMaxBcryptCost int
	// Now overrides the clock for expiry checks and token generation; time.Now when nil.
	Now func() time.Time
}

// CookieAuthenticator authenticates and persists a remember-me identity using
// a signed JSON token stored in an HTTP cookie, CakePHP's CookieAuthenticator.
type CookieAuthenticator struct {
	identifier   Identifier
	config       CookieAuthenticatorConfig
	explicitSalt bool
}

// NewCookieAuthenticator returns a CookieAuthenticator. A nil identifier
// panics, and so does an invalid LoginURL pattern under UseRegex.
func NewCookieAuthenticator(identifier Identifier, config CookieAuthenticatorConfig) *CookieAuthenticator {
	if identifier == nil {
		panic("authentication: a CookieAuthenticator needs an identifier")
	}
	if config.URLChecker == nil {
		config.URLChecker = DefaultURLChecker{}
	}
	if config.URLCheckOptions.UseRegex {
		mustCompileLoginURLs(config.LoginURL)
	}
	if config.RememberMeField == "" {
		config.RememberMeField = "remember_me"
	}
	if config.UsernameField == "" {
		config.UsernameField = CredentialUsername
	}
	if config.PasswordField == "" {
		config.PasswordField = CredentialPassword
	}
	if config.Cookie.Name == "" {
		config.Cookie.Name = "CookieAuth"
	}
	if config.Cookie.Path == "" {
		config.Cookie.Path = "/"
	}
	if config.Cookie.Expires == nil || config.Cookie.Expires == "" {
		config.Cookie.Expires = "+7 days"
	}
	if config.PasswordHasher == nil {
		config.PasswordHasher = DefaultPasswordHasher{}
	}
	if config.LegacyMaxBcryptCost <= 0 {
		config.LegacyMaxBcryptCost = 15
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &CookieAuthenticator{
		identifier:   identifier,
		config:       config,
		explicitSalt: config.Salt != "",
	}
}

// Identifier returns the identifier.
func (c *CookieAuthenticator) Identifier() Identifier { return c.identifier }

// SetIdentifier replaces the identifier.
func (c *CookieAuthenticator) SetIdentifier(id Identifier) { c.identifier = id }

// PasswordHasher returns the legacy password hasher.
func (c *CookieAuthenticator) PasswordHasher() PasswordHasher { return c.config.PasswordHasher }

// SetPasswordHasher sets the legacy password hasher.
func (c *CookieAuthenticator) SetPasswordHasher(h PasswordHasher) {
	if h == nil {
		h = DefaultPasswordHasher{}
	}
	c.config.PasswordHasher = h
}

// SetSalt sets an explicit HMAC salt string. Setting an empty string causes
// token creation and verification to return ErrInvalidSalt.
func (c *CookieAuthenticator) SetSalt(salt string) *CookieAuthenticator {
	c.config.Salt = salt
	c.explicitSalt = true
	return c
}

// Authenticate validates the remember-me cookie on req.
func (c *CookieAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	token, found, valid := c.readCookieToken(req)
	if !found {
		return NewResult(nil, StatusFailureCredentialsMissing, "Login credentials not found"), nil
	}
	if !valid {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token is invalid."), nil
	}
	if len(token) == 3 {
		return c.authenticateToken(req, token)
	}
	if len(token) == 2 && !c.config.DisableLegacyTokens {
		return c.authenticateLegacyToken(req, token)
	}
	return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token is invalid."), nil
}

func (c *CookieAuthenticator) readCookieToken(req *cakehttp.ServerRequest) (token []any, found bool, valid bool) {
	name := c.config.Cookie.Name
	if raw, ok := req.Cookie(name); ok {
		var parts []any
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.UseNumber()
		if err := dec.Decode(&parts); err != nil {
			return nil, true, false
		}
		return parts, true, true
	}
	// Support expanded indexed cookie form (e.g. CookieAuth[0], CookieAuth[1], CookieAuth[2]).
	cookies := req.Cookies()
	prefix := name + "["
	indexed := map[int]string{}
	maxIdx := -1
	for k, v := range cookies {
		if !strings.HasPrefix(k, prefix) || !strings.HasSuffix(k, "]") {
			continue
		}
		idxStr := k[len(prefix) : len(k)-1]
		idx, err := strconv.Atoi(idxStr)
		if err != nil || idx < 0 {
			continue
		}
		indexed[idx] = v
		if idx > maxIdx {
			maxIdx = idx
		}
	}
	if len(indexed) == 0 {
		return nil, false, false
	}
	parts := make([]any, 0, maxIdx+1)
	for i := 0; i <= maxIdx; i++ {
		v, ok := indexed[i]
		if !ok {
			return nil, true, false
		}
		parts = append(parts, v)
	}
	return parts, true, true
}

func (c *CookieAuthenticator) authenticateToken(req *cakehttp.ServerRequest, token []any) (*Result, error) {
	username, ok := token[0].(string)
	if !ok {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token is invalid."), nil
	}
	expires, ok := parseTokenExpires(token[1])
	if !ok {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token is invalid."), nil
	}
	tokenHash, ok := token[2].(string)
	if !ok {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token is invalid."), nil
	}
	if expires < c.config.Now().Unix() {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token has expired."), nil
	}
	identity, err := c.identifier.Identify(req.Context(), map[string]string{
		CredentialUsername: username,
	})
	if err != nil {
		return nil, err
	}
	if isEmpty(identity) {
		return NewResult(nil, StatusFailureIdentityNotFound, c.identifier.Errors()...), nil
	}
	key, err := c.hmacKey()
	if err != nil {
		return nil, err
	}
	uVal := fieldValue(identity, c.config.UsernameField)
	pVal := fieldValue(identity, c.config.PasswordField)
	plain := fmt.Sprint(uVal) + fmt.Sprint(pVal) + strconv.FormatInt(expires, 10)
	expected := hmacSHA256Hex(plain, key)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(tokenHash)) != 1 {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token does not match"), nil
	}
	return NewResult(identity, StatusSuccess), nil
}

func (c *CookieAuthenticator) authenticateLegacyToken(req *cakehttp.ServerRequest, token []any) (*Result, error) {
	username, ok1 := token[0].(string)
	tokenHash, ok2 := token[1].(string)
	if !ok1 || !ok2 {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token is invalid."), nil
	}
	if !c.validLegacyHash(tokenHash) {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token is invalid."), nil
	}
	identity, err := c.identifier.Identify(req.Context(), map[string]string{
		CredentialUsername: username,
	})
	if err != nil {
		return nil, err
	}
	if isEmpty(identity) {
		return NewResult(nil, StatusFailureIdentityNotFound, c.identifier.Errors()...), nil
	}
	plain, err := c.createLegacyPlainToken(identity)
	if err != nil {
		return nil, err
	}
	if !c.config.PasswordHasher.Check(plain, tokenHash) {
		return NewResult(nil, StatusFailureCredentialsInvalid, "Cookie token does not match"), nil
	}
	return NewResult(identity, StatusSuccess), nil
}

// validLegacyHash verifies that tokenHash is a known bcrypt hash ($2a$/$2b$/$2y$)
// within LegacyMaxBcryptCost, blocking forged DES-crypt hashes and CPU-exhausting
// high-cost hashes before password verification runs.
func (c *CookieAuthenticator) validLegacyHash(tokenHash string) bool {
	if !strings.HasPrefix(tokenHash, "$2a$") && !strings.HasPrefix(tokenHash, "$2b$") && !strings.HasPrefix(tokenHash, "$2y$") {
		return false
	}
	cost, err := bcrypt.Cost([]byte(tokenHash))
	if err != nil {
		return false
	}
	return cost <= c.config.LegacyMaxBcryptCost
}

func (c *CookieAuthenticator) createLegacyPlainToken(identity any) (string, error) {
	uVal := fieldValue(identity, c.config.UsernameField)
	pVal := fieldValue(identity, c.config.PasswordField)
	if uVal == nil || pVal == nil {
		return "", fmt.Errorf("%w: `%s`/`%s`", ErrMissingIdentityFields, c.config.UsernameField, c.config.PasswordField)
	}
	value := fmt.Sprint(uVal) + fmt.Sprint(pVal)
	if c.config.DisableLegacySalt {
		return value, nil
	}
	key, err := c.hmacKey()
	if err != nil {
		return "", err
	}
	return value + hmacSHA1Hex(value, key), nil
}

// PersistIdentity writes the v2 remember-me cookie to resp when the request
// matches LoginURL and its parsed body has a non-empty RememberMeField.
func (c *CookieAuthenticator) PersistIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response, identity any) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	if !c.config.URLChecker.Check(req, c.config.LoginURL, c.config.URLCheckOptions) {
		return req, resp, nil
	}
	body := req.ParsedBody()
	if isEmpty(body[c.config.RememberMeField]) {
		return req, resp, nil
	}
	expiresAt, err := parseCookieExpiry(c.config.Cookie.Expires, c.config.Now())
	if err != nil {
		return nil, nil, err
	}
	token, err := c.createToken(identity, expiresAt.Unix())
	if err != nil {
		return nil, nil, err
	}
	cookie := c.buildCookie(token, expiresAt)
	if err := resp.SetCookie(cookie); err != nil {
		return nil, nil, err
	}
	return req, resp, nil
}

// ClearIdentity writes an expired remember-me cookie to resp.
func (c *CookieAuthenticator) ClearIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	cookie := c.buildCookie("", time.Unix(1, 0).UTC()) //nolint:gosec // cookie attributes come from CookieConfig
	cookie.MaxAge = -1
	if err := resp.SetCookie(cookie); err != nil {
		return nil, nil, err
	}
	return req, resp, nil
}

func (c *CookieAuthenticator) createToken(identity any, expires int64) (string, error) {
	uVal := fieldValue(identity, c.config.UsernameField)
	pVal := fieldValue(identity, c.config.PasswordField)
	if uVal == nil || pVal == nil {
		return "", fmt.Errorf("%w: `%s`/`%s`", ErrMissingIdentityFields, c.config.UsernameField, c.config.PasswordField)
	}
	key, err := c.hmacKey()
	if err != nil {
		return "", err
	}
	username := fmt.Sprint(uVal)
	password := fmt.Sprint(pVal)
	plain := username + password + strconv.FormatInt(expires, 10)
	hash := hmacSHA256Hex(plain, key)
	encoded, err := json.Marshal([]any{username, expires, hash})
	if err != nil {
		return "", err
	}
	return string(encoded), nil
}

func (c *CookieAuthenticator) hmacKey() (string, error) {
	if c.explicitSalt {
		if c.config.Salt == "" {
			return "", ErrInvalidSalt
		}
		return c.config.Salt, nil
	}
	salt, err := utility.Salt()
	if err != nil || salt == "" {
		return "", ErrInvalidSalt
	}
	return salt, nil
}

func (c *CookieAuthenticator) buildCookie(value string, expires time.Time) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // Secure, HttpOnly, and SameSite are configured by the application via CookieConfig
		Name:     c.config.Cookie.Name,
		Value:    value,
		Path:     c.config.Cookie.Path,
		Domain:   c.config.Cookie.Domain,
		Expires:  expires.UTC(),
		Secure:   c.config.Cookie.Secure,
		HttpOnly: c.config.Cookie.HTTPOnly,
		SameSite: c.config.Cookie.SameSite,
	}
}

func hmacSHA256Hex(msg, key string) string {
	mac := hmac.New(sha256.New, []byte(key))
	_, _ = mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}

func parseTokenExpires(v any) (int64, bool) {
	switch n := v.(type) {
	case json.Number:
		if i, err := n.Int64(); err == nil {
			return i, true
		}
		f, err := n.Float64()
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, false
		}
		return int64(f), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return 0, false
		}
		return int64(n), true
	case int64:
		return n, true
	case int:
		return int64(n), true
	case string:
		i, err := strconv.ParseInt(n, 10, 64)
		if err != nil {
			return 0, false
		}
		return i, true
	default:
		return 0, false
	}
}

func parseCookieExpiry(raw any, now time.Time) (time.Time, error) {
	switch v := raw.(type) {
	case time.Time:
		if v.IsZero() {
			return time.Time{}, ErrInvalidCookieExpiry
		}
		return v.UTC(), nil
	case time.Duration:
		return now.Add(v).UTC(), nil
	case int:
		return time.Unix(int64(v), 0).UTC(), nil
	case int64:
		return time.Unix(v, 0).UTC(), nil
	case string:
		return parseExpiryString(v, now)
	default:
		return time.Time{}, ErrInvalidCookieExpiry
	}
}

func parseExpiryString(s string, now time.Time) (time.Time, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, ErrInvalidCookieExpiry
	}
	if ts, err := strconv.ParseInt(s, 10, 64); err == nil {
		return time.Unix(ts, 0).UTC(), nil
	}
	for _, layout := range []string{
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02",
		time.RFC1123,
		time.RFC1123Z,
	} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), nil
		}
	}
	if d, err := time.ParseDuration(s); err == nil {
		return now.Add(d).UTC(), nil
	}
	// PHP strtotime-style relative offsets: "+7 days", "-1 hour", "+2 weeks", "+1 month", "+1 year"
	parts := strings.Fields(strings.ToLower(s))
	if len(parts) == 2 {
		n, err := strconv.Atoi(parts[0])
		if err == nil {
			unit := strings.TrimSuffix(parts[1], "s")
			switch unit {
			case "second", "sec":
				return now.Add(time.Duration(n) * time.Second).UTC(), nil
			case "minute", "min":
				return now.Add(time.Duration(n) * time.Minute).UTC(), nil
			case "hour":
				return now.Add(time.Duration(n) * time.Hour).UTC(), nil
			case "day":
				return now.AddDate(0, 0, n).UTC(), nil
			case "week":
				return now.AddDate(0, 0, n*7).UTC(), nil
			case "month":
				return now.AddDate(0, n, 0).UTC(), nil
			case "year":
				return now.AddDate(n, 0, 0).UTC(), nil
			}
		}
	}
	return time.Time{}, ErrInvalidCookieExpiry
}
