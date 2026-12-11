package authentication

import (
	"github.com/gocake-dev/gocake/cakehttp"
)

// PrimaryKeySessionAuthenticatorConfig configures a PrimaryKeySessionAuthenticator.
type PrimaryKeySessionAuthenticatorConfig struct {
	// SessionKey is where the primary key is stored in the session; "Auth" when empty.
	SessionKey string
	// ImpersonateSessionKey is where the impersonator's primary key is stored
	// while impersonating; "AuthImpersonate" when empty.
	ImpersonateSessionKey string
	// IdentifierKey is the credentials key passed to the identifier; "key" when empty.
	IdentifierKey string
	// IDField is the identity field read when persisting or impersonating; "id" when empty.
	IDField string
	// IdentityAttribute is the request attribute ClearIdentity removes; "identity" when empty.
	IdentityAttribute string
}

// PrimaryKeySessionAuthenticator stores only the identity's primary key in the
// session and fetches a fresh user record through its identifier on every
// request, CakePHP's PrimaryKeySessionAuthenticator.
type PrimaryKeySessionAuthenticator struct {
	identifier Identifier
	config     PrimaryKeySessionAuthenticatorConfig
}

// NewPrimaryKeySessionAuthenticator returns a PrimaryKeySessionAuthenticator.
// A nil identifier panics.
func NewPrimaryKeySessionAuthenticator(identifier Identifier, config PrimaryKeySessionAuthenticatorConfig) *PrimaryKeySessionAuthenticator {
	if identifier == nil {
		panic("authentication: a PrimaryKeySessionAuthenticator needs an identifier")
	}
	if config.SessionKey == "" {
		config.SessionKey = "Auth"
	}
	if config.ImpersonateSessionKey == "" {
		config.ImpersonateSessionKey = "AuthImpersonate"
	}
	if config.IdentifierKey == "" {
		config.IdentifierKey = "key"
	}
	if config.IDField == "" {
		config.IDField = "id"
	}
	if config.IdentityAttribute == "" {
		config.IdentityAttribute = "identity"
	}
	return &PrimaryKeySessionAuthenticator{identifier: identifier, config: config}
}

// Identifier returns the identifier.
func (p *PrimaryKeySessionAuthenticator) Identifier() Identifier { return p.identifier }

// SetIdentifier replaces the identifier.
func (p *PrimaryKeySessionAuthenticator) SetIdentifier(id Identifier) { p.identifier = id }

// Authenticate reads the primary key from the session and resolves the fresh
// user through the identifier.
func (p *PrimaryKeySessionAuthenticator) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	userID := req.Session().Read(p.config.SessionKey)
	if isEmpty(userID) {
		return NewResult(nil, StatusFailureIdentityNotFound), nil
	}
	user, err := p.identifier.Identify(req.Context(), map[string]string{
		p.config.IdentifierKey: credential(userID),
	})
	if err != nil {
		return nil, err
	}
	if isEmpty(user) {
		return NewResult(nil, StatusFailureIdentityNotFound), nil
	}
	return NewResult(user, StatusSuccess), nil
}

// PersistIdentity writes the identity's primary key to the session unless one
// is already stored, renewing the session id first.
func (p *PrimaryKeySessionAuthenticator) PersistIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response, identity any) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	session := req.Session()
	if !session.Check(p.config.SessionKey) {
		session.Renew()
		session.Write(p.config.SessionKey, fieldValue(identity, p.config.IDField))
		session.SetIdentified(true)
	}
	return req, resp, session.Err()
}

// ClearIdentity removes the primary key from the session and renews its id.
func (p *PrimaryKeySessionAuthenticator) ClearIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	session := req.Session()
	session.Delete(p.config.SessionKey)
	session.SetIdentified(false)
	session.Renew()
	return req.WithoutAttribute(p.config.IdentityAttribute), resp, session.Err()
}

// Impersonate stores the impersonator's primary key under ImpersonateSessionKey
// and writes the impersonated user's primary key under SessionKey.
func (p *PrimaryKeySessionAuthenticator) Impersonate(req *cakehttp.ServerRequest, resp *cakehttp.Response, impersonator, impersonated any) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	session := req.Session()
	if session.Check(p.config.ImpersonateSessionKey) {
		return nil, nil, ErrAlreadyImpersonating
	}
	session.Write(p.config.ImpersonateSessionKey, fieldValue(impersonator, p.config.IDField))
	session.Write(p.config.SessionKey, fieldValue(impersonated, p.config.IDField))
	return req, resp, session.Err()
}

// StopImpersonating restores the impersonator's key to SessionKey and removes
// ImpersonateSessionKey.
func (p *PrimaryKeySessionAuthenticator) StopImpersonating(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	session := req.Session()
	if session.Check(p.config.ImpersonateSessionKey) {
		impersonator := session.Read(p.config.ImpersonateSessionKey)
		session.Delete(p.config.ImpersonateSessionKey)
		session.Write(p.config.SessionKey, impersonator)
	}
	return req, resp, session.Err()
}

// IsImpersonating reports whether an impersonation session is active.
func (p *PrimaryKeySessionAuthenticator) IsImpersonating(req *cakehttp.ServerRequest) bool {
	return req.Session().Check(p.config.ImpersonateSessionKey)
}
