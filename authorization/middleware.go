package authorization

import (
	"errors"
	"fmt"
	"reflect"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

const (
	// ServiceAttribute is the default request attribute holding the AuthorizationService.
	ServiceAttribute = "authorization"
	// DefaultIdentityAttribute is the default request attribute holding the identity.
	DefaultIdentityAttribute = "identity"
	// DefaultRequestAction is the default policy action checked by RequestAuthorizationMiddleware.
	DefaultRequestAction = "access"
)

// ServiceContainerID is the service ID under which AuthorizationMiddleware
// registers the per-request AuthorizationService in a core.Container.
var ServiceContainerID = typeServiceID(reflect.TypeFor[AuthorizationService]())

// ServiceProvider builds a per-request AuthorizationService (CakePHP's
// AuthorizationServiceProviderInterface). Implementations should construct a
// fresh AuthorizationService per request while sharing stateless resolvers.
type ServiceProvider interface {
	AuthorizationService(req *cakehttp.ServerRequest) (*AuthorizationService, error)
}

// ServiceProviderFunc adapts a function to ServiceProvider.
type ServiceProviderFunc func(req *cakehttp.ServerRequest) (*AuthorizationService, error)

// AuthorizationService implements ServiceProvider.
func (f ServiceProviderFunc) AuthorizationService(req *cakehttp.ServerRequest) (*AuthorizationService, error) {
	return f(req)
}

// ContainerProvider is optionally implemented by a ServiceProvider (such as an
// Application) to expose its DI container so AuthorizationMiddleware can
// register the request's AuthorizationService in it.
type ContainerProvider interface {
	Container() *core.Container
}

// IdentityDecoratorFunc wraps or transforms a non-nil request identity. When
// set on MiddlewareConfig, it is always called even if the value already
// implements Identity. Its return value must implement Identity.
type IdentityDecoratorFunc func(service *AuthorizationService, identity any) (any, error)

// MiddlewareConfig configures AuthorizationMiddleware. Its zero value matches
// CakePHP's defaults (identityAttribute "identity", authorization check
// required, ExceptionHandler).
type MiddlewareConfig struct {
	// IdentityAttribute is the request attribute holding the identity (default "identity").
	IdentityAttribute string
	// IdentityDecorator optionally overrides default identity wrapping.
	IdentityDecorator IdentityDecoratorFunc
	// SkipAuthorizationCheck disables the post-handler check that returns
	// AuthorizationRequiredError when no authorization check ran
	// (CakePHP's requireAuthorizationCheck => false).
	SkipAuthorizationCheck bool
	// UnauthorizedHandler handles AuthorizationError values (default ExceptionHandler).
	UnauthorizedHandler UnauthorizedHandler
	// Container optionally receives the request's AuthorizationService when the
	// ServiceProvider does not implement ContainerProvider.
	Container *core.Container
}

// AuthorizationMiddleware attaches an AuthorizationService to each request,
// decorates any authenticated identity, enforces that authorization was
// checked, and routes authorization errors through an UnauthorizedHandler
// (CakePHP's AuthorizationMiddleware).
type AuthorizationMiddleware struct {
	provider ServiceProvider
	cfg      MiddlewareConfig
}

// NewAuthorizationMiddleware constructs an AuthorizationMiddleware. A nil
// provider panics.
func NewAuthorizationMiddleware(provider ServiceProvider, cfg ...MiddlewareConfig) *AuthorizationMiddleware {
	if nilReference(provider) {
		panic("authorization: the middleware needs a ServiceProvider")
	}
	var c MiddlewareConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.IdentityAttribute == "" {
		c.IdentityAttribute = DefaultIdentityAttribute
	}
	if c.UnauthorizedHandler == nil {
		c.UnauthorizedHandler = ExceptionHandler{}
	}
	return &AuthorizationMiddleware{provider: provider, cfg: c}
}

// Process implements cakehttp.Middleware.
func (m *AuthorizationMiddleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	service, err := m.provider.AuthorizationService(req)
	if err != nil {
		return nil, err
	}
	if service == nil {
		return nil, errors.New("authorization: the ServiceProvider returned no AuthorizationService")
	}
	if err := service.claimForRequest(); err != nil {
		return nil, err
	}

	req = req.WithAttribute(ServiceAttribute, service)

	if cp, ok := m.provider.(ContainerProvider); ok && cp.Container() != nil {
		cp.Container().Add(ServiceContainerID, service)
	} else if m.cfg.Container != nil {
		m.cfg.Container.Add(ServiceContainerID, service)
	}

	if rawID, ok := req.Attribute(m.cfg.IdentityAttribute); ok && !nilReference(rawID) {
		decorated, err := m.buildIdentity(service, rawID)
		if err != nil {
			return nil, err
		}
		req = req.WithAttribute(m.cfg.IdentityAttribute, decorated)
	}

	resp, err := next.Handle(req)
	if err == nil && !m.cfg.SkipAuthorizationCheck && !service.AuthorizationChecked() {
		err = &AuthorizationRequiredError{URL: req.RequestTarget()}
	}
	if err != nil {
		if isAuthorizationError(err) {
			return m.cfg.UnauthorizedHandler.Handle(err, req)
		}
		return nil, err
	}
	return resp, nil
}

func (m *AuthorizationMiddleware) buildIdentity(service *AuthorizationService, raw any) (Identity, error) {
	if m.cfg.IdentityDecorator != nil {
		decorated, err := m.cfg.IdentityDecorator(service, raw)
		if err != nil {
			return nil, err
		}
		id, ok := decorated.(Identity)
		if !ok || nilReference(id) {
			return nil, fmt.Errorf("%w: `%T` does not implement authorization.Identity", ErrInvalidIdentity, decorated)
		}
		return id, nil
	}

	if id, ok := raw.(Identity); ok {
		return id, nil
	}
	if authID, ok := raw.(authentication.Identity); ok {
		return NewIdentityDecorator(service, authID), nil
	}
	return nil, fmt.Errorf("%w: `%T` does not implement authentication.Identity", ErrInvalidIdentity, raw)
}

// RequestMiddlewareConfig configures RequestAuthorizationMiddleware.
type RequestMiddlewareConfig struct {
	// AuthorizationAttribute is the request attribute holding the AuthorizationService (default "authorization").
	AuthorizationAttribute string
	// IdentityAttribute is the request attribute holding the identity (default "identity").
	IdentityAttribute string
	// Method is the policy action checked against the request (default "access").
	Method string
	// UnauthorizedHandler handles AuthorizationError values (default ExceptionHandler).
	UnauthorizedHandler UnauthorizedHandler
}

// RequestAuthorizationMiddleware authorizes the incoming ServerRequest itself
// before invoking downstream handlers (CakePHP's RequestAuthorizationMiddleware).
type RequestAuthorizationMiddleware struct {
	cfg RequestMiddlewareConfig
}

// NewRequestAuthorizationMiddleware constructs a RequestAuthorizationMiddleware.
func NewRequestAuthorizationMiddleware(cfg ...RequestMiddlewareConfig) *RequestAuthorizationMiddleware {
	var c RequestMiddlewareConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.AuthorizationAttribute == "" {
		c.AuthorizationAttribute = ServiceAttribute
	}
	if c.IdentityAttribute == "" {
		c.IdentityAttribute = DefaultIdentityAttribute
	}
	if c.Method == "" {
		c.Method = DefaultRequestAction
	}
	if c.UnauthorizedHandler == nil {
		c.UnauthorizedHandler = ExceptionHandler{}
	}
	return &RequestAuthorizationMiddleware{cfg: c}
}

// Process implements cakehttp.Middleware.
func (m *RequestAuthorizationMiddleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	service, err := m.serviceFromRequest(req)
	if err != nil {
		return nil, err
	}

	var user authentication.Identity
	if rawID, ok := req.Attribute(m.cfg.IdentityAttribute); ok && !nilReference(rawID) {
		id, ok := rawID.(authentication.Identity)
		if !ok {
			return nil, fmt.Errorf("%w: request attribute `%s` is `%T`, not authentication.Identity", ErrInvalidIdentity, m.cfg.IdentityAttribute, rawID)
		}
		user = id
	}

	result, err := service.CanResult(req.Context(), user, m.cfg.Method, req)
	if err == nil && !result.Status() {
		err = &ForbiddenError{
			Action:   m.cfg.Method,
			Resource: req.RequestTarget(),
			Result:   result,
		}
	}
	if err != nil {
		if isAuthorizationError(err) {
			return m.cfg.UnauthorizedHandler.Handle(err, req)
		}
		return nil, err
	}
	return next.Handle(req)
}

func (m *RequestAuthorizationMiddleware) serviceFromRequest(req *cakehttp.ServerRequest) (*AuthorizationService, error) {
	if req == nil {
		return nil, fmt.Errorf("%w: could not find authorization service in request attribute `%s`", ErrMissingService, m.cfg.AuthorizationAttribute)
	}
	raw, ok := req.Attribute(m.cfg.AuthorizationAttribute)
	if !ok {
		return nil, fmt.Errorf("%w: could not find authorization service in request attribute `%s`", ErrMissingService, m.cfg.AuthorizationAttribute)
	}
	service, ok := raw.(*AuthorizationService)
	if !ok || service == nil {
		return nil, fmt.Errorf("%w: expected `%s` to be *AuthorizationService, got `%T`", ErrMissingService, m.cfg.AuthorizationAttribute, raw)
	}
	return service, nil
}
