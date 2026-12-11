package authentication

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync/atomic"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
)

// ErrNoAuthenticators is returned by Authenticate when the service has no
// authenticator.
var ErrNoAuthenticators = errors.New("no authenticators loaded. You need to load at least one authenticator")

// ErrNoResult is returned by Authenticate when an authenticator returns
// neither a result nor an error, which PHP's return type forbids.
var ErrNoResult = errors.New("authenticator returned no result")

// ErrServiceReused is returned by the middleware when its ServiceProvider
// hands out a Service, or a PasswordIdentifier, that an earlier request
// already used. Both keep the result of one request, so a shared one
// would show one visitor's identity to another.
var ErrServiceReused = errors.New("authentication: the ServiceProvider must build a new Service and identifiers for every request")

// ErrNoImpersonationProvider is returned by Service impersonation methods when
// no authenticator succeeded or the successful authenticator does not implement
// ImpersonationAuthenticator.
var ErrNoImpersonationProvider = errors.New("authentication: provider does not implement ImpersonationAuthenticator")

// RedirectValidation limits the login redirect target taken from the
// query string, CakePHP's `redirectValidation` config.
type RedirectValidation struct {
	// Enabled turns the checks on.
	Enabled bool
	// MaxDepth is how many "redirect=" the decoded target may contain
	// without being refused; 1 when zero.
	MaxDepth int
	// MaxEncodingLevels is how many "%25" (an encoded percent sign) it
	// may contain without being refused; 1 when zero.
	MaxEncodingLevels int
	// MaxLength is its longest length; 2000 when zero.
	MaxLength int
}

// ServiceConfig configures a Service, CakePHP's AuthenticationService
// config.
type ServiceConfig struct {
	// IdentityAttribute is the request attribute holding the identity;
	// "identity" when empty.
	IdentityAttribute string
	// IdentityBuilder makes the Identity from identity data (CakePHP's
	// `identityClass`); NewIdentity with no field map when nil.
	IdentityBuilder func(data any) Identity
	// QueryParam is the query parameter that carries the page to return
	// to after logging in ("redirect"); none when empty.
	QueryParam string
	// UnauthenticatedRedirect is where an unauthenticated visitor of a
	// protected page is sent (the login page); when empty they get the
	// error instead.
	UnauthenticatedRedirect string
	// UnauthenticatedRedirectRoute is a routed URL array used when
	// UnauthenticatedRedirect is empty, resolved through Routes or
	// routing.RoutesAttribute on the request.
	UnauthenticatedRedirectRoute *routing.URLArray
	// Routes is the RouteCollection used to resolve UnauthenticatedRedirectRoute.
	Routes *routing.RouteCollection
	// RedirectValidation limits the return target.
	RedirectValidation RedirectValidation
}

// Service authenticates a request with its authenticators in turn,
// CakePHP's AuthenticationService. A Service holds the result of one
// request, so a ServiceProvider makes one per request.
type Service struct {
	config         ServiceConfig
	authenticators []Authenticator
	identifiers    *IdentifierCollection
	successful     Authenticator
	result         *Result
	claimed        atomic.Bool
}

// perRequest is an object that keeps one request's state (a Service, a
// PasswordIdentifier). claim reports whether it was unused, and marks it
// used.
type perRequest interface {
	claim() bool
}

func (s *Service) claim() bool { return s.claimed.CompareAndSwap(false, true) }

// claimForRequest marks the service and the per-request identifiers of
// its authenticators as used by one request, or returns ErrServiceReused
// when one of them already was. An identifier shared by several of the
// service's authenticators counts once.
func (s *Service) claimForRequest() error {
	if !s.claim() {
		return ErrServiceReused
	}
	seen := map[perRequest]bool{}
	for _, a := range s.authenticators {
		if pa, ok := a.(perRequest); ok && !seen[pa] {
			seen[pa] = true
			if !pa.claim() {
				return ErrServiceReused
			}
		}
		if a.Identifier() == nil {
			continue
		}
		p, ok := a.Identifier().(perRequest)
		if !ok || seen[p] {
			continue
		}
		seen[p] = true
		if !p.claim() {
			return ErrServiceReused
		}
	}
	return nil
}

// NewService returns a service with no authenticators.
func NewService(config ServiceConfig) *Service {
	if config.IdentityAttribute == "" {
		config.IdentityAttribute = "identity"
	}
	v := &config.RedirectValidation
	if v.MaxDepth == 0 {
		v.MaxDepth = 1
	}
	if v.MaxEncodingLevels == 0 {
		v.MaxEncodingLevels = 1
	}
	if v.MaxLength == 0 {
		v.MaxLength = 2000
	}
	return &Service{config: config}
}

// AddAuthenticator adds an authenticator; they are tried in the order
// they are added (AuthenticationService::loadAuthenticator).
func (s *Service) AddAuthenticator(a Authenticator) *Service {
	s.authenticators = append(s.authenticators, a)
	return s
}

// Authenticators returns the service's authenticators in order.
func (s *Service) Authenticators() []Authenticator {
	return append([]Authenticator(nil), s.authenticators...)
}

// Identifiers returns the service's IdentifierCollection, creating an empty one
// on first access.
func (s *Service) Identifiers() *IdentifierCollection {
	if s.identifiers == nil {
		s.identifiers = NewIdentifierCollection()
	}
	return s.identifiers
}

// Authenticate tries each authenticator until one succeeds and returns
// its result, or the last authenticator's failure. If a StatelessAuthenticator
// fails and its UnauthorizedChallenge returns an error (such as
// *AuthenticationRequiredError), Authenticate stops and returns that error.
func (s *Service) Authenticate(req *cakehttp.ServerRequest) (*Result, error) {
	if len(s.authenticators) == 0 {
		return nil, ErrNoAuthenticators
	}
	var result *Result
	for _, a := range s.authenticators {
		r, err := a.Authenticate(req)
		if err != nil {
			return nil, err
		}
		if r == nil {
			return nil, fmt.Errorf("%T: %w", a, ErrNoResult)
		}
		result = r
		if r.IsValid() {
			s.successful = a
			s.result = r
			return r, nil
		}
		if sa, ok := a.(StatelessAuthenticator); ok {
			if err := sa.UnauthorizedChallenge(req); err != nil {
				s.successful = nil
				s.result = result
				return nil, err
			}
		}
	}
	s.successful = nil
	s.result = result
	return result, nil
}

// ClearIdentity makes every persisting authenticator forget the identity
// (logging out) and returns the request without the identity attribute.
// Any active impersonation session is stopped first.
func (s *Service) ClearIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	for _, a := range s.authenticators {
		if p, ok := a.(PersistenceAuthenticator); ok {
			var err error
			if imp, ok := a.(ImpersonationAuthenticator); ok && imp.IsImpersonating(req) {
				if req, resp, err = imp.StopImpersonating(req, resp); err != nil {
					return nil, nil, err
				}
			}
			if req, resp, err = p.ClearIdentity(req, resp); err != nil {
				return nil, nil, err
			}
		}
	}
	s.successful = nil
	return req.WithoutAttribute(s.config.IdentityAttribute), resp, nil
}

// PersistIdentity makes every persisting authenticator store identity
// (logging in) and returns the request with the identity attribute.
func (s *Service) PersistIdentity(req *cakehttp.ServerRequest, resp *cakehttp.Response, identity any) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	for _, a := range s.authenticators {
		if p, ok := a.(PersistenceAuthenticator); ok {
			var err error
			if req, resp, err = p.PersistIdentity(req, resp, identity); err != nil {
				return nil, nil, err
			}
		}
	}
	return req.WithAttribute(s.config.IdentityAttribute, s.BuildIdentity(identity)), resp, nil
}

// AuthenticationProvider returns the authenticator that succeeded, or
// nil.
func (s *Service) AuthenticationProvider() Authenticator { return s.successful }

// IdentificationProvider returns the identifier of the authenticator that
// succeeded, or nil. When the authenticator uses an IdentifierCollection, the
// collection's successful identifier is returned.
func (s *Service) IdentificationProvider() Identifier {
	if s.successful == nil {
		return nil
	}
	id := s.successful.Identifier()
	if ic, ok := id.(*IdentifierCollection); ok {
		return ic.IdentificationProvider()
	}
	return id
}

// Result returns the result of the last Authenticate, or nil.
func (s *Service) Result() *Result { return s.result }

// Identity returns the identity the last Authenticate found, or nil.
func (s *Service) Identity() Identity {
	if s.result == nil || !s.result.IsValid() || s.result.Data() == nil {
		return nil
	}
	return s.BuildIdentity(s.result.Data())
}

// IdentityAttribute returns the name of the request attribute holding the
// identity.
func (s *Service) IdentityAttribute() string { return s.config.IdentityAttribute }

// BuildIdentity wraps data in an Identity; data that is one already is
// returned as it is.
func (s *Service) BuildIdentity(data any) Identity {
	if id, ok := data.(Identity); ok {
		return id
	}
	if s.config.IdentityBuilder != nil {
		return s.config.IdentityBuilder(data)
	}
	return NewIdentity(data, IdentityConfig{})
}

// UnauthenticatedRedirectURL returns where to send an unauthenticated
// visitor: the configured target (or UnauthenticatedRedirectRoute resolved
// via Routes) with, for a GET and a configured QueryParam, the page they
// asked for in the query string. It returns "" when no target is configured.
func (s *Service) UnauthenticatedRedirectURL(req *cakehttp.ServerRequest) string {
	target := s.config.UnauthenticatedRedirect
	if target == "" && s.config.UnauthenticatedRedirectRoute != nil {
		routes := s.config.Routes
		if routes == nil {
			if v, ok := req.Attribute(routing.RoutesAttribute); ok {
				routes, _ = v.(*routing.RouteCollection)
			}
		}
		if routes != nil {
			if u, err := routes.URL(*s.config.UnauthenticatedRedirectRoute, routing.RequestContext(req)); err == nil {
				target = u
			}
		}
	}
	if target == "" {
		return ""
	}
	if req.Method() != "GET" || s.config.QueryParam == "" {
		return target
	}
	u := req.HTTPRequest().URL
	redirect := u.EscapedPath()
	if u.RawQuery != "" {
		redirect += "?" + u.RawQuery
	}
	query := utility.URLEncode(s.config.QueryParam) + "=" + utility.URLEncode(redirect)
	path, rawQuery, fragment := splitURL(target)
	if rawQuery != "" {
		rawQuery += "&" + query
	} else {
		rawQuery = query
	}
	if fragment != "" {
		fragment = "#" + fragment
	}
	if path == "" {
		path = "/"
	}
	return path + "?" + rawQuery + fragment
}

// splitURL returns the path, query and fragment of a URL as written.
// LoginRedirect has already refused a scheme or host, so the path is
// everything before "?" or "#", "://" inside it included, as PHP's
// parse_url leaves it.
func splitURL(raw string) (path, query, fragment string) {
	raw, fragment, _ = strings.Cut(raw, "#")
	path, query, _ = strings.Cut(raw, "?")
	return path, query, fragment
}

// LoginRedirect returns the local page to go to after logging in, from
// the QueryParam in the request's query string, or "" when there is none
// or it is not a local path. Backslashes count as slashes, as browsers
// treat them in a Location, and a target with a scheme or host, or
// starting with "//", is refused so the parameter cannot send the user
// off-site.
func (s *Service) LoginRedirect(req *cakehttp.ServerRequest) string {
	param := s.config.QueryParam
	if param == "" {
		return ""
	}
	value := req.Query().Get(param)
	if value == "" {
		return ""
	}
	normalized := strings.ReplaceAll(value, "\\", "/")
	if strings.HasPrefix(normalized, "//") {
		return ""
	}
	// Only the scheme and host matter here, so percent signs are escaped
	// first: parse_url accepts "/articles/100%", url.Parse does not.
	parsed, err := url.Parse(strings.ReplaceAll(normalized, "%", "%25"))
	if err != nil || parsed.Scheme != "" || parsed.Host != "" || parsed.Opaque != "" {
		return ""
	}
	path, query, _ := splitURL(normalized)
	if path == "" {
		path = "/"
	}
	if path[0] != '/' {
		path = "/" + path
	}
	if strings.HasPrefix(path, "//") {
		return ""
	}
	if query != "" {
		query = "?" + query
	}
	return s.validateRedirect(path + query)
}

// validateRedirect applies RedirectValidation to a login redirect.
func (s *Service) validateRedirect(redirect string) string {
	v := s.config.RedirectValidation
	if !v.Enabled {
		return redirect
	}
	decoded := utility.URLDecode(redirect)
	if strings.Count(decoded, "redirect=") >= v.MaxDepth ||
		strings.Count(redirect, "%25") >= v.MaxEncodingLevels ||
		len(redirect) > v.MaxLength {
		return ""
	}
	return redirect
}

// Impersonate delegates impersonation to the authenticator that succeeded, or
// returns ErrNoImpersonationProvider if it does not support impersonation.
func (s *Service) Impersonate(req *cakehttp.ServerRequest, resp *cakehttp.Response, impersonator, impersonated any) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	provider, err := s.impersonationProvider()
	if err != nil {
		return nil, nil, err
	}
	return provider.Impersonate(req, resp, impersonator, impersonated)
}

// StopImpersonating stops an active impersonation via the successful authenticator.
func (s *Service) StopImpersonating(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error) {
	provider, err := s.impersonationProvider()
	if err != nil {
		return nil, nil, err
	}
	return provider.StopImpersonating(req, resp)
}

// IsImpersonating reports whether the successful authenticator has an active
// impersonation session.
func (s *Service) IsImpersonating(req *cakehttp.ServerRequest) (bool, error) {
	provider, err := s.impersonationProvider()
	if err != nil {
		return false, err
	}
	return provider.IsImpersonating(req), nil
}

func (s *Service) impersonationProvider() (ImpersonationAuthenticator, error) {
	if s.successful == nil {
		return nil, fmt.Errorf("%w: no AuthenticationProvider present", ErrNoImpersonationProvider)
	}
	imp, ok := s.successful.(ImpersonationAuthenticator)
	if !ok {
		return nil, fmt.Errorf("%w: %T must implement ImpersonationAuthenticator", ErrNoImpersonationProvider, s.successful)
	}
	return imp, nil
}
