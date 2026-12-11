package authentication

import (
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
)

// TokenAuthenticatorConfig configures a TokenAuthenticator.
type TokenAuthenticatorConfig struct {
	// Header is the HTTP header carrying the token (e.g. "Token" or "Authorization").
	Header string
	// QueryParam is the query parameter carrying the token (e.g. "token").
	QueryParam string
	// TokenPrefix is an optional case-insensitive prefix stripped from the token
	// before trimming surrounding whitespace (e.g. "Bearer", "identity", "dipper_").
	TokenPrefix string
}

// TokenAuthenticator authenticates a request using a token in an HTTP header
// or query string parameter, CakePHP's TokenAuthenticator.
type TokenAuthenticator struct {
	identifier Identifier
	config     TokenAuthenticatorConfig
}

// NewTokenAuthenticator returns a TokenAuthenticator. A nil identifier panics.
func NewTokenAuthenticator(identifier Identifier, config TokenAuthenticatorConfig) *TokenAuthenticator {
	if identifier == nil {
		panic("authentication: a TokenAuthenticator needs an identifier")
	}
	return &TokenAuthenticator{identifier: identifier, config: config}
}

// Identifier returns the identifier.
func (t *TokenAuthenticator) Identifier() Identifier { return t.identifier }

// SetIdentifier replaces the identifier.
func (t *TokenAuthenticator) SetIdentifier(id Identifier) { t.identifier = id }

// Authenticate extracts the token from the configured header or query param and
// passes it to the identifier under CredentialToken.
func (t *TokenAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	token, ok := extractToken(req, t.config.Header, t.config.QueryParam, t.config.TokenPrefix)
	if !ok {
		return NewResult(nil, StatusFailureCredentialsMissing), nil
	}
	user, err := t.identifier.Identify(req.Context(), map[string]string{
		CredentialToken: token,
	})
	if err != nil {
		return nil, err
	}
	if isEmpty(user) {
		return NewResult(nil, StatusFailureIdentityNotFound, t.identifier.Errors()...), nil
	}
	return NewResult(user, StatusSuccess), nil
}

// UnauthorizedChallenge is a no-op for TokenAuthenticator, matching CakePHP.
func (t *TokenAuthenticator) UnauthorizedChallenge(_ *cakehttp.ServerRequest) error { return nil }

// extractToken reads a token from header (taking precedence) or queryParam,
// stripping prefix case-insensitively when configured.
func extractToken(req *cakehttp.ServerRequest, header, queryParam, prefix string) (string, bool) {
	var token string
	var found bool
	if header != "" {
		if h := req.HeaderLine(header); h != "" {
			token = h
			found = true
		}
	}
	if !found && queryParam != "" {
		if vals, ok := req.Query()[queryParam]; ok && len(vals) > 0 {
			token = vals[0]
			found = true
		}
	}
	if !found {
		return "", false
	}
	if prefix != "" {
		token = stripTokenPrefix(token, prefix)
	}
	return token, true
}

// stripTokenPrefix removes a case-insensitive leading prefix and trims whitespace.
func stripTokenPrefix(token, prefix string) string {
	lowerToken := strings.ToLower(token)
	lowerPrefix := strings.ToLower(prefix)
	if strings.HasPrefix(lowerToken, lowerPrefix) {
		token = token[len(prefix):]
	}
	return strings.TrimSpace(token)
}
