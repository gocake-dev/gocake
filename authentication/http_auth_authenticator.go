package authentication

import (
	"crypto/hmac"
	"crypto/md5"  //nolint:gosec // RFC 2617 HTTP Digest authentication specifies MD5
	"crypto/sha1" //nolint:gosec // CakePHP HttpDigestAuthenticator signs nonces with HMAC-SHA1
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/utility"
)

// ErrEmptySecret is returned by NewHttpDigestAuthenticator when neither
// Config.Secret nor utility.Salt() provides a non-empty secret key.
var ErrEmptySecret = errors.New("secret key must be a non-empty string")

// HttpBasicAuthenticatorConfig configures an HttpBasicAuthenticator.
type HttpBasicAuthenticatorConfig struct {
	// Realm is the HTTP Basic authentication realm; defaults to the request's
	// SERVER_NAME server param or Host name when empty.
	Realm string
	// SkipChallenge suppresses the 401 WWW-Authenticate challenge on failure.
	SkipChallenge bool
	// UsernameField and PasswordField are metadata matching CakePHP's fields config.
	UsernameField string
	PasswordField string
}

// HttpBasicAuthenticator authenticates requests via HTTP Basic Authentication
// (Authorization: Basic ... or PHP_AUTH_USER / PHP_AUTH_PW server parameters),
// CakePHP's HttpBasicAuthenticator.
type HttpBasicAuthenticator struct {
	identifier Identifier
	config     HttpBasicAuthenticatorConfig
}

// NewHttpBasicAuthenticator returns an HttpBasicAuthenticator. A nil
// identifier panics.
func NewHttpBasicAuthenticator(identifier Identifier, config HttpBasicAuthenticatorConfig) *HttpBasicAuthenticator {
	if identifier == nil {
		panic("authentication: an HttpBasicAuthenticator needs an identifier")
	}
	if config.UsernameField == "" {
		config.UsernameField = CredentialUsername
	}
	if config.PasswordField == "" {
		config.PasswordField = CredentialPassword
	}
	return &HttpBasicAuthenticator{identifier: identifier, config: config}
}

// Config returns a copy of the authenticator's configuration.
func (h *HttpBasicAuthenticator) Config() HttpBasicAuthenticatorConfig { return h.config }

// Identifier returns the identifier.
func (h *HttpBasicAuthenticator) Identifier() Identifier { return h.identifier }

// SetIdentifier replaces the identifier.
func (h *HttpBasicAuthenticator) SetIdentifier(id Identifier) { h.identifier = id }

// Authenticate extracts HTTP Basic credentials from req and asks the identifier.
func (h *HttpBasicAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	username, password := basicCredentials(req)
	if username == "" || password == "" {
		return NewResult(nil, StatusFailureCredentialsMissing), nil
	}
	user, err := h.identifier.Identify(req.Context(), map[string]string{
		CredentialUsername: username,
		CredentialPassword: password,
	})
	if err != nil {
		return nil, err
	}
	if isEmpty(user) {
		return NewResult(nil, StatusFailureIdentityNotFound), nil
	}
	return NewResult(user, StatusSuccess), nil
}

// UnauthorizedChallenge returns a 401 AuthenticationRequiredError carrying a
// WWW-Authenticate Basic challenge header unless SkipChallenge is set.
func (h *HttpBasicAuthenticator) UnauthorizedChallenge(req *cakehttp.ServerRequest) error {
	if h.config.SkipChallenge {
		return nil
	}
	realm := resolveRealm(h.config.Realm, req)
	headers := http.Header{}
	headers.Set("WWW-Authenticate", fmt.Sprintf(`Basic realm="%s"`, realm))
	return NewAuthenticationRequiredError(headers, "")
}

func basicCredentials(req *cakehttp.ServerRequest) (string, string) {
	if u, p, ok := req.HTTPRequest().BasicAuth(); ok {
		return u, p
	}
	params := ServerParams(req)
	return params["PHP_AUTH_USER"], params["PHP_AUTH_PW"]
}

func resolveRealm(configured string, req *cakehttp.ServerRequest) string {
	if configured != "" {
		return configured
	}
	if params := ServerParams(req); params["SERVER_NAME"] != "" {
		return params["SERVER_NAME"]
	}
	host := req.HTTPRequest().Host
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return host
}

// HttpDigestAuthenticatorConfig configures an HttpDigestAuthenticator.
type HttpDigestAuthenticatorConfig struct {
	// Realm is the Digest realm; defaults to SERVER_NAME or request Host.
	Realm string
	// Qop is the quality of protection; "auth" when empty.
	Qop string
	// NonceLifetime is how long generated nonces stay valid; 300s when zero.
	NonceLifetime time.Duration
	// Opaque is returned unchanged by clients; md5(realm) when empty.
	Opaque string
	// Secret signs nonces with HMAC-SHA1; falls back to utility.Salt() when empty.
	Secret string
	// PasswordField is the identity field holding the RFC 2617 digest hash
	// (DigestPassword(user, pass, realm)); "password" when empty.
	PasswordField string
	// UsernameField is metadata matching CakePHP's fields config; "username" when empty.
	UsernameField string
	// SkipChallenge suppresses the 401 WWW-Authenticate challenge on failure.
	SkipChallenge bool
	// Now overrides the clock for nonce generation and validation; time.Now when nil.
	Now func() time.Time
}

// HttpDigestAuthenticator authenticates requests using HTTP Digest
// Authentication (RFC 2617), CakePHP's HttpDigestAuthenticator.
type HttpDigestAuthenticator struct {
	identifier Identifier
	config     HttpDigestAuthenticatorConfig
}

// NewHttpDigestAuthenticator returns an HttpDigestAuthenticator. It returns
// ErrEmptySecret if neither config.Secret nor utility.Salt() is non-empty.
// A nil identifier panics.
func NewHttpDigestAuthenticator(identifier Identifier, config HttpDigestAuthenticatorConfig) (*HttpDigestAuthenticator, error) {
	if identifier == nil {
		panic("authentication: an HttpDigestAuthenticator needs an identifier")
	}
	if config.Qop == "" {
		config.Qop = "auth"
	}
	if config.NonceLifetime <= 0 {
		config.NonceLifetime = 300 * time.Second
	}
	if config.UsernameField == "" {
		config.UsernameField = CredentialUsername
	}
	if config.PasswordField == "" {
		config.PasswordField = CredentialPassword
	}
	if config.Secret == "" {
		if s, err := utility.Salt(); err == nil {
			config.Secret = s
		}
	}
	if config.Secret == "" {
		return nil, ErrEmptySecret
	}
	if config.Now == nil {
		config.Now = time.Now
	}
	return &HttpDigestAuthenticator{identifier: identifier, config: config}, nil
}

// Config returns a copy of the authenticator's configuration.
func (d *HttpDigestAuthenticator) Config() HttpDigestAuthenticatorConfig { return d.config }

// Identifier returns the identifier.
func (d *HttpDigestAuthenticator) Identifier() Identifier { return d.identifier }

// SetIdentifier replaces the identifier.
func (d *HttpDigestAuthenticator) SetIdentifier(id Identifier) { d.identifier = id }

// DigestPassword computes the RFC 2617 HA1 digest password hash:
// md5(username + ":" + realm + ":" + password).
func DigestPassword(username, password, realm string) string {
	return md5Hex(username + ":" + realm + ":" + password)
}

var digestParamPattern = regexp.MustCompile(`(\w+)=(?:'([a-zA-Z0-9:#%?&@=./_-]+)'|"([a-zA-Z0-9:#%?&@=./_-]+)"|([a-zA-Z0-9:#%?&@=./_-]+))`)

// ParseAuthData parses an HTTP Digest Authorization header value into a map of
// its parameters, returning nil if any required key (nonce, nc, cnonce, qop,
// username, uri, response) is missing.
func (d *HttpDigestAuthenticator) ParseAuthData(digest string) map[string]string {
	digest = strings.TrimPrefix(digest, "Digest ")
	required := map[string]bool{
		"nonce":    true,
		"nc":       true,
		"cnonce":   true,
		"qop":      true,
		"username": true,
		"uri":      true,
		"response": true,
	}
	matches := digestParamPattern.FindAllStringSubmatch(digest, -1)
	keys := make(map[string]string, len(matches))
	for _, m := range matches {
		val := m[2]
		if val == "" {
			val = m[3]
		}
		if val == "" {
			val = m[4]
		}
		keys[m[1]] = val
		delete(required, m[1])
	}
	if len(required) > 0 {
		return nil
	}
	return keys
}

// GenerateResponseHash computes the expected RFC 2617 Digest response hash.
func (d *HttpDigestAuthenticator) GenerateResponseHash(digest map[string]string, password, method string) string {
	ha2 := md5Hex(method + ":" + digest["uri"])
	return md5Hex(password + ":" + digest["nonce"] + ":" + digest["nc"] + ":" + digest["cnonce"] + ":" + digest["qop"] + ":" + ha2)
}

// Authenticate validates the HTTP Digest Authorization header on req.
func (d *HttpDigestAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	digest := d.getDigest(req)
	if digest == nil {
		return NewResult(nil, StatusFailureCredentialsMissing), nil
	}
	user, err := d.identifier.Identify(req.Context(), map[string]string{
		CredentialUsername: digest["username"],
	})
	if err != nil {
		return nil, err
	}
	if isEmpty(user) {
		return NewResult(nil, StatusFailureIdentityNotFound), nil
	}
	if !d.ValidNonce(digest["nonce"]) {
		return NewResult(nil, StatusFailureCredentialsInvalid), nil
	}
	stored, _ := fieldValue(user, d.config.PasswordField).(string)
	method := req.OriginalMethod()
	if method == "" {
		method = req.Method()
	}
	expected := d.GenerateResponseHash(digest, stored, method)
	if subtle.ConstantTimeCompare([]byte(expected), []byte(digest["response"])) == 1 {
		return NewResult(user, StatusSuccess), nil
	}
	return NewResult(nil, StatusFailureCredentialsInvalid), nil
}

// UnauthorizedChallenge returns a 401 AuthenticationRequiredError with a
// WWW-Authenticate Digest challenge header, including stale=true when the
// request carried a stale/invalid nonce.
func (d *HttpDigestAuthenticator) UnauthorizedChallenge(req *cakehttp.ServerRequest) error {
	if d.config.SkipChallenge {
		return nil
	}
	realm := resolveRealm(d.config.Realm, req)
	opaque := d.config.Opaque
	if opaque == "" {
		opaque = md5Hex(realm)
	}
	parts := []string{
		fmt.Sprintf(`realm="%s"`, realm),
		fmt.Sprintf(`qop="%s"`, d.config.Qop),
		fmt.Sprintf(`nonce="%s"`, d.GenerateNonce()),
		fmt.Sprintf(`opaque="%s"`, opaque),
	}
	if digest := d.getDigest(req); digest != nil {
		if nonce, ok := digest["nonce"]; ok && !d.ValidNonce(nonce) {
			parts = append(parts, "stale=true")
		}
	}
	headers := http.Header{}
	headers.Set("WWW-Authenticate", "Digest "+strings.Join(parts, ","))
	return NewAuthenticationRequiredError(headers, "")
}

// GenerateNonce creates a base64-encoded HMAC-SHA1-signed expiring nonce.
func (d *HttpDigestAuthenticator) GenerateNonce() string {
	expiry := float64(d.config.Now().UnixNano())/1e9 + d.config.NonceLifetime.Seconds()
	expiryStr := strconv.FormatFloat(expiry, 'f', 4, 64)
	sig := hmacSHA1Hex(expiryStr+":"+d.config.Secret, d.config.Secret)
	return base64.StdEncoding.EncodeToString([]byte(expiryStr + ":" + sig))
}

// ValidNonce checks that nonce is properly formatted, unexpired, and carries a
// valid HMAC-SHA1 signature.
func (d *HttpDigestAuthenticator) ValidNonce(nonce string) bool {
	raw, err := base64.StdEncoding.DecodeString(nonce)
	if err != nil {
		return false
	}
	parts := strings.Split(string(raw), ":")
	if len(parts) != 2 {
		return false
	}
	expires, err := strconv.ParseFloat(parts[0], 64)
	if err != nil {
		return false
	}
	now := float64(d.config.Now().UnixNano()) / 1e9
	if expires < now {
		return false
	}
	expected := hmacSHA1Hex(parts[0]+":"+d.config.Secret, d.config.Secret)
	return subtle.ConstantTimeCompare([]byte(expected), []byte(parts[1])) == 1
}

func (d *HttpDigestAuthenticator) getDigest(req *cakehttp.ServerRequest) map[string]string {
	raw := ServerParams(req)["PHP_AUTH_DIGEST"]
	if raw == "" {
		if auth := req.HeaderLine("Authorization"); strings.HasPrefix(auth, "Digest ") {
			raw = auth[len("Digest "):]
		}
	}
	if raw == "" {
		return nil
	}
	return d.ParseAuthData(raw)
}

func md5Hex(s string) string {
	sum := md5.Sum([]byte(s)) //nolint:gosec // RFC 2617 HTTP Digest requires MD5
	return hex.EncodeToString(sum[:])
}

func hmacSHA1Hex(msg, key string) string {
	mac := hmac.New(sha1.New, []byte(key))
	_, _ = mac.Write([]byte(msg))
	return hex.EncodeToString(mac.Sum(nil))
}
