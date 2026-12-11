package authentication

import (
	"fmt"
	"maps"
	"net/http"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
)

// ServerParamsAttribute is the request attribute used to supply CGI/server
// environment variables (such as REMOTE_USER, USER_ID, SERVER_NAME,
// PHP_AUTH_USER, PHP_AUTH_DIGEST) for Environment, HttpBasic, and HttpDigest
// authenticators.
const ServerParamsAttribute = "serverParams"

// WithServerParams returns a copy of req carrying params as server parameters.
func WithServerParams(req *cakehttp.ServerRequest, params map[string]string) *cakehttp.ServerRequest {
	return req.WithAttribute(ServerParamsAttribute, maps.Clone(params))
}

// ServerParams returns the server parameters attached to req, or nil.
func ServerParams(req *cakehttp.ServerRequest) map[string]string {
	v, _ := req.Attribute(ServerParamsAttribute)
	m, _ := v.(map[string]string)
	return m
}

// AuthenticationRequiredError is returned by a StatelessAuthenticator's
// UnauthorizedChallenge when credentials are missing or invalid, CakePHP's
// AuthenticationRequiredException. The middleware converts it into an HTTP
// response carrying Code, Headers (such as WWW-Authenticate), and Body.
type AuthenticationRequiredError struct {
	Code    int
	Message string
	Headers http.Header
	Body    string
}

// NewAuthenticationRequiredError returns an AuthenticationRequiredError with
// status 401 and the default message unless overridden.
func NewAuthenticationRequiredError(headers http.Header, body string, code ...int) *AuthenticationRequiredError {
	status := http.StatusUnauthorized
	if len(code) > 0 && code[0] != 0 {
		status = code[0]
	}
	hdr := http.Header{}
	for k, vals := range headers {
		for _, v := range vals {
			hdr.Add(k, v)
		}
	}
	return &AuthenticationRequiredError{
		Code:    status,
		Message: "Authentication is required to continue",
		Headers: hdr,
		Body:    body,
	}
}

// Error implements error.
func (e *AuthenticationRequiredError) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return "Authentication is required to continue"
}

// ErrAlreadyImpersonating is returned when Impersonate is called while an
// impersonation session is already active.
var ErrAlreadyImpersonating = &cakehttp.HTTPError{
	Code:    http.StatusUnauthorized,
	Message: "You are impersonating a user already. Stop the current impersonation before impersonating another user.",
}

// StatelessAuthenticator is an authenticator that does not persist identities
// and may issue an authentication challenge on failure, CakePHP's
// StatelessInterface.
type StatelessAuthenticator interface {
	Authenticator
	// UnauthorizedChallenge returns an *AuthenticationRequiredError to
	// challenge the client, or nil to let authentication fall through.
	UnauthorizedChallenge(req *cakehttp.ServerRequest) error
}

// ImpersonationAuthenticator is an authenticator that supports impersonating
// another user, CakePHP's ImpersonationInterface.
type ImpersonationAuthenticator interface {
	Impersonate(req *cakehttp.ServerRequest, resp *cakehttp.Response, impersonator, impersonated any) (*cakehttp.ServerRequest, *cakehttp.Response, error)
	StopImpersonating(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error)
	IsImpersonating(req *cakehttp.ServerRequest) bool
}

// Authenticator authenticates a request, CakePHP's AuthenticatorInterface.
// An error is a failure to try (a database error); a failed login is a
// Result whose IsValid is false.
type Authenticator interface {
	Authenticate(req *cakehttp.ServerRequest) (*Result, error)
	// Identifier returns the identifier the authenticator asks.
	Identifier() Identifier
}

// PersistenceAuthenticator is an authenticator that keeps an identity
// between requests, CakePHP's PersistenceInterface (the Session
// authenticator).
type PersistenceAuthenticator interface {
	Authenticator
	// PersistIdentity stores identity for later requests.
	PersistIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response, identity any) (*cakehttp.ServerRequest, *cakehttp.Response, error)
	// ClearIdentity forgets the stored identity.
	ClearIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error)
}

// FormAuthenticatorConfig configures a FormAuthenticator.
type FormAuthenticatorConfig struct {
	// LoginURL lists the URLs the form is posted to; nil accepts any URL.
	LoginURL []string
	// URLChecker compares the request with LoginURL; DefaultURLChecker
	// when nil.
	URLChecker URLChecker
	// URLCheckOptions are passed to the URL checker.
	URLCheckOptions URLCheckOptions
	// UsernameField and PasswordField are the form fields holding the
	// credentials; "username" and "password" when empty.
	UsernameField, PasswordField string
}

// FormAuthenticator authenticates the username and password posted by a
// login form, CakePHP's FormAuthenticator.
type FormAuthenticator struct {
	identifier Identifier
	config     FormAuthenticatorConfig
}

// NewFormAuthenticator returns the authenticator. CakePHP loads a
// Password identifier when none is given; gocake needs one, because the
// identifier needs a table to look in. A nil identifier panics, and so
// does a login URL that is not a valid regular expression under UseRegex.
func NewFormAuthenticator(identifier Identifier, config FormAuthenticatorConfig) *FormAuthenticator {
	if identifier == nil {
		panic("authentication: a FormAuthenticator needs an identifier")
	}
	if config.URLChecker == nil {
		config.URLChecker = DefaultURLChecker{}
	}
	if config.URLCheckOptions.UseRegex {
		mustCompileLoginURLs(config.LoginURL)
	}
	if config.UsernameField == "" {
		config.UsernameField = CredentialUsername
	}
	if config.PasswordField == "" {
		config.PasswordField = CredentialPassword
	}
	return &FormAuthenticator{identifier: identifier, config: config}
}

// Identifier returns the identifier.
func (f *FormAuthenticator) Identifier() Identifier { return f.identifier }

// SetIdentifier replaces the identifier.
func (f *FormAuthenticator) SetIdentifier(id Identifier) {
	if id == nil {
		panic("authentication: a FormAuthenticator needs an identifier")
	}
	f.identifier = id
}

// Authenticate checks the posted credentials when the request is for a
// login URL. A request for another URL fails with StatusFailureOther; a
// form without both fields as non-empty strings with
// StatusFailureCredentialsMissing; credentials the identifier rejects
// with StatusFailureIdentityNotFound.
func (f *FormAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	if !f.config.URLChecker.Check(req, f.config.LoginURL, f.config.URLCheckOptions) {
		return NewResult(nil, StatusFailureOther, fmt.Sprintf("Login URL `%s` did not match `%s`.",
			requestURL(req, f.config.URLCheckOptions.CheckFullURL), strings.Join(f.config.LoginURL, "` or `"))), nil
	}
	credentials, ok := f.data(req)
	if !ok {
		return NewResult(nil, StatusFailureCredentialsMissing, "Login credentials not found"), nil
	}
	user, err := f.identifier.Identify(req.Context(), credentials)
	if err != nil {
		return nil, err
	}
	if isEmpty(user) {
		return NewResult(nil, StatusFailureIdentityNotFound, f.identifier.Errors()...), nil
	}
	return NewResult(user, StatusSuccess), nil
}

// data returns the credentials from the request body: both fields must
// be non-empty strings.
func (f *FormAuthenticator) data(req *cakehttp.ServerRequest) (map[string]string, bool) {
	body := req.ParsedBody()
	credentials := map[string]string{}
	for key, field := range map[string]string{CredentialUsername: f.config.UsernameField, CredentialPassword: f.config.PasswordField} {
		value, ok := body[field].(string)
		if !ok || value == "" {
			return nil, false
		}
		credentials[key] = value
	}
	return credentials, true
}

// SessionAuthenticatorConfig configures a SessionAuthenticator.
type SessionAuthenticatorConfig struct {
	// SessionKey is where the identity is kept in the session; "Auth"
	// when empty.
	SessionKey string
	// ImpersonateSessionKey is where the impersonator is kept in the session
	// during impersonation; "AuthImpersonate" when empty.
	ImpersonateSessionKey string
	// Identify asks the identifier again on every request with the
	// stored identity's Fields, so that a deleted user is logged out.
	Identify bool
	// Fields maps credential keys to the identity's fields for Identify;
	// {"username": "username"} when nil.
	Fields map[string]string
	// IdentityAttribute is the request attribute ClearIdentity removes;
	// "identity" when empty.
	IdentityAttribute string
}

// SessionAuthenticator authenticates the identity kept in the session,
// CakePHP's SessionAuthenticator.
//
// Important Go note: cakehttp.Session serializes values as JSON, so a typed
// Go struct (such as *model.User) stored via SessionAuthenticator comes back
// on subsequent requests as map[string]any rather than *model.User, breaking
// type assertions like identity.OriginalData().(*model.User) and storing any
// JSON-exported fields in the session store.
//
// For ORM-backed GoCake applications, prefer PrimaryKeySessionAuthenticator:
// it stores only the user's primary key in the session and reloads the fresh,
// typed entity on each request via the identifier. When using
// SessionAuthenticator directly with entities, ensure sensitive fields carry
// `json:"-"` or enable Identify: true so the identifier re-fetches a typed
// entity on every request.
type SessionAuthenticator struct {
	identifier Identifier
	config     SessionAuthenticatorConfig
}

// NewSessionAuthenticator returns the authenticator. The identifier is
// used only with Identify and may then not be nil.
func NewSessionAuthenticator(identifier Identifier, config SessionAuthenticatorConfig) *SessionAuthenticator {
	if config.SessionKey == "" {
		config.SessionKey = "Auth"
	}
	if config.ImpersonateSessionKey == "" {
		config.ImpersonateSessionKey = "AuthImpersonate"
	}
	if config.Fields == nil {
		config.Fields = map[string]string{CredentialUsername: "username"}
	}
	if config.IdentityAttribute == "" {
		config.IdentityAttribute = "identity"
	}
	if config.Identify && identifier == nil {
		panic("authentication: a SessionAuthenticator with Identify needs an identifier")
	}
	return &SessionAuthenticator{identifier: identifier, config: config}
}

// Identifier returns the identifier.
func (s *SessionAuthenticator) Identifier() Identifier { return s.identifier }

// SetIdentifier replaces the identifier.
func (s *SessionAuthenticator) SetIdentifier(id Identifier) { s.identifier = id }

// Authenticate returns the identity stored in the session.
func (s *SessionAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	user := req.Session().Read(s.config.SessionKey)
	if isEmpty(user) {
		return NewResult(nil, StatusFailureIdentityNotFound), nil
	}
	if s.config.Identify {
		credentials := map[string]string{}
		for key, field := range s.config.Fields {
			if v := fieldValue(user, field); v != nil {
				credentials[key] = credential(v)
			}
		}
		found, err := s.identifier.Identify(req.Context(), credentials)
		if err != nil {
			return nil, err
		}
		if isEmpty(found) {
			return NewResult(nil, StatusFailureCredentialsInvalid), nil
		}
		user = found
	}
	return NewResult(user, StatusSuccess), nil
}

// PersistIdentity stores identity in the session unless it holds one
// already, renewing the session id first so that an id somebody learned
// before the login is worthless, and marks the session identified
// (Session.SetIdentified) so that a full session store keeps it.
func (s *SessionAuthenticator) PersistIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response, identity any) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	session := req.Session()
	if !session.Check(s.config.SessionKey) {
		session.Renew()
		session.Write(s.config.SessionKey, identity)
		session.SetIdentified(true)
	}
	return req, resp, session.Err()
}

// ClearIdentity removes the identity from the session and renews its id.
func (s *SessionAuthenticator) ClearIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	session := req.Session()
	session.Delete(s.config.SessionKey)
	session.SetIdentified(false)
	session.Renew()
	return req.WithoutAttribute(s.config.IdentityAttribute), resp, session.Err()
}

// Impersonate stores impersonator under ImpersonateSessionKey and writes
// impersonated under SessionKey, CakePHP's SessionAuthenticator::impersonate.
// If an impersonation session is already active it returns ErrAlreadyImpersonating.
func (s *SessionAuthenticator) Impersonate(req *cakehttp.ServerRequest, resp *cakehttp.Response, impersonator, impersonated any) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	session := req.Session()
	if session.Check(s.config.ImpersonateSessionKey) {
		return nil, nil, ErrAlreadyImpersonating
	}
	session.Write(s.config.ImpersonateSessionKey, impersonator)
	session.Write(s.config.SessionKey, impersonated)
	return req, resp, session.Err()
}

// StopImpersonating restores the impersonator from ImpersonateSessionKey back
// to SessionKey and deletes ImpersonateSessionKey.
func (s *SessionAuthenticator) StopImpersonating(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	session := req.Session()
	if session.Check(s.config.ImpersonateSessionKey) {
		identity := session.Read(s.config.ImpersonateSessionKey)
		session.Delete(s.config.ImpersonateSessionKey)
		session.Write(s.config.SessionKey, identity)
	}
	return req, resp, session.Err()
}

// IsImpersonating reports whether an impersonation session is currently active.
func (s *SessionAuthenticator) IsImpersonating(req *cakehttp.ServerRequest) bool {
	return req.Session().Check(s.config.ImpersonateSessionKey)
}
