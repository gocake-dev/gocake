package authentication

import (
	"errors"
	"net/http"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/routing"
)

// The request attributes the middleware sets besides the identity.
const (
	ServiceAttribute = "authentication"
	ResultAttribute  = "authenticationResult"
	// ServiceContainerKey is the service id under which the middleware
	// registers the per-request *Service in a *core.Container when configured.
	ServiceContainerKey = "authentication.Service"
)

// ErrUnauthenticated is returned by an action (or the component) when a
// page needs a logged-in user, CakePHP's UnauthenticatedException. The
// middleware turns it into a redirect to the login page when the service
// has an UnauthenticatedRedirect; otherwise it is a 401.
var ErrUnauthenticated = &cakehttp.HTTPError{Code: http.StatusUnauthorized, Message: "Authentication is required to continue"}

// ServiceProvider builds the authentication service for a request,
// CakePHP's AuthenticationServiceProviderInterface. It runs for every
// request, because a Service holds that request's result: it must build
// a new Service, and new PasswordIdentifiers, every time. The middleware
// refuses a request whose service or identifier was used before with
// ErrServiceReused. Stateless parts (resolvers, tables, hashers, URL
// checkers) may be shared.
type ServiceProvider func(req *cakehttp.ServerRequest) *Service

// ServiceProviderApp is an application that builds a per-request *Service,
// CakePHP's AuthenticationServiceProviderInterface.
type ServiceProviderApp interface {
	AuthenticationService(req *cakehttp.ServerRequest) *Service
}

// ContainerApp is an application exposing a dependency injection container,
// CakePHP's ContainerApplicationInterface.
type ContainerApp interface {
	Container() *core.Container
}

// Middleware authenticates each request before the application sees it,
// CakePHP's AuthenticationMiddleware. The request carries the service
// (ServiceAttribute), the result (ResultAttribute) and the identity (the
// service's IdentityAttribute, nil when nobody is logged in). A
// successful non-stateless authentication is persisted after the handler ran,
// so a login form's identity reaches the session or remember-me cookie.
type Middleware struct {
	provider  ServiceProvider
	container *core.Container
	app       any
}

// NewMiddleware returns the middleware. A nil provider panics.
func NewMiddleware(provider ServiceProvider) *Middleware {
	if provider == nil {
		panic("authentication: the middleware needs a ServiceProvider")
	}
	return &Middleware{provider: provider}
}

// NewMiddlewareWithContainer returns a middleware that also registers the
// per-request *Service in container under ServiceContainerKey.
func NewMiddlewareWithContainer(provider ServiceProvider, container *core.Container) *Middleware {
	m := NewMiddleware(provider)
	m.container = container
	return m
}

// NewMiddlewareForApp returns a middleware bound to an application implementing
// ServiceProviderApp. If app also implements ContainerApp (or a custom
// container is passed), the middleware injects the per-request *Service into
// that container under ServiceContainerKey.
func NewMiddlewareForApp(app ServiceProviderApp, container ...*core.Container) *Middleware {
	if app == nil {
		panic("authentication: the middleware needs a ServiceProviderApp")
	}
	m := &Middleware{
		provider: app.AuthenticationService,
		app:      app,
	}
	if len(container) > 0 {
		m.container = container[0]
	}
	return m
}

// Process authenticates req and passes it on.
func (m *Middleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
	service := m.provider(req)
	if service == nil {
		return nil, errors.New("authentication: the ServiceProvider returned no Service")
	}
	if err := service.claimForRequest(); err != nil {
		return nil, err
	}
	if c := m.resolveContainer(); c != nil {
		c.Add(ServiceContainerKey, service)
	}
	result, err := service.Authenticate(req)
	if err != nil {
		var authReq *AuthenticationRequiredError
		if errors.As(err, &authReq) {
			resp := challengeResponse(authReq)
			if cerr := clearOAuth2StateCookies(service, req, resp); cerr != nil {
				return nil, cerr
			}
			return resp, nil
		}
		return nil, wrapWithOAuth2CookieClearing(service, req, err)
	}
	var identity any
	if id := service.Identity(); id != nil {
		identity = id
	}
	req = req.WithAttribute(service.IdentityAttribute(), identity).
		WithAttribute(ServiceAttribute, service).
		WithAttribute(ResultAttribute, result)
	if profile, ok := result.metaValue(oauth2MetaProfileKey); ok && profile != nil {
		req = req.WithAttribute(OAuth2ProfileAttribute, profile)
	}
	if redirect, ok := result.metaValue(oauth2MetaRedirectKey); ok {
		if target, ok := redirect.(string); ok && target != "" {
			req = req.WithAttribute(OAuth2RedirectAttribute, target)
		}
	}
	resp, err := next.Handle(req)
	if err != nil {
		if errors.Is(err, ErrUnauthenticated) {
			if target := service.UnauthenticatedRedirectURL(req); target != "" {
				redir := cakehttp.NewResponse().SetStatus(http.StatusFound).SetLocation(routing.URL(target, true))
				if cerr := clearOAuth2StateCookies(service, req, redir); cerr != nil {
					return nil, cerr
				}
				return redir, nil
			}
		}
		return nil, wrapWithOAuth2CookieClearing(service, req, err)
	}
	if resp != nil {
		if cerr := clearOAuth2StateCookies(service, req, resp); cerr != nil {
			return nil, cerr
		}
	}
	provider := service.AuthenticationProvider()
	_, isStateless := provider.(StatelessAuthenticator)
	if provider != nil && !isStateless && result.Data() != nil {
		if _, resp, err = service.PersistIdentity(req, resp, result.Data()); err != nil {
			return nil, err
		}
	}
	return resp, nil
}

type oauth2StateClearer interface {
	shouldClearOAuth2State(req *cakehttp.ServerRequest) bool
	clearOAuth2StateCookie(req *cakehttp.ServerRequest, resp *cakehttp.Response) error
}

func clearOAuth2StateCookies(service *Service, req *cakehttp.ServerRequest, resp *cakehttp.Response) error {
	for _, a := range service.Authenticators() {
		if c, ok := a.(oauth2StateClearer); ok && c.shouldClearOAuth2State(req) {
			if err := c.clearOAuth2StateCookie(req, resp); err != nil {
				return err
			}
		}
	}
	return nil
}

type oauth2CookieClearingError struct {
	cause   error
	httpErr *cakehttp.HTTPError
}

func (e *oauth2CookieClearingError) Error() string { return e.cause.Error() }

func (e *oauth2CookieClearingError) Unwrap() []error { return []error{e.httpErr, e.cause} }

func wrapWithOAuth2CookieClearing(service *Service, req *cakehttp.ServerRequest, err error) error {
	if err == nil {
		return nil
	}
	scratch := cakehttp.NewResponse()
	if cerr := clearOAuth2StateCookies(service, req, scratch); cerr != nil {
		return errors.Join(err, cerr)
	}
	cookies := scratch.Cookies()
	if len(cookies) == 0 {
		return err
	}

	status := cakehttp.ErrorStatus(err)
	var msg string
	var headers http.Header
	if existing, ok := errors.AsType[*cakehttp.HTTPError](err); ok && existing.Code == status {
		msg = existing.Message
		if existing.Headers != nil {
			headers = existing.Headers.Clone()
		}
	}
	if headers == nil {
		headers = make(http.Header, len(cookies))
	}
	for _, c := range cookies {
		headers.Add("Set-Cookie", c.String())
	}
	return &oauth2CookieClearingError{
		cause: err,
		httpErr: &cakehttp.HTTPError{
			Code:    status,
			Message: msg,
			Headers: headers,
		},
	}
}

func (m *Middleware) resolveContainer() *core.Container {
	if app, ok := m.app.(ContainerApp); ok {
		if c := app.Container(); c != nil {
			return c
		}
	}
	return m.container
}

func challengeResponse(e *AuthenticationRequiredError) *cakehttp.Response {
	code := e.Code
	if code == 0 {
		code = http.StatusUnauthorized
	}
	resp := cakehttp.NewResponse().SetStatus(code).SetBody(e.Body)
	for k, vals := range e.Headers {
		for _, v := range vals {
			resp.Header().Add(k, v)
		}
	}
	return resp
}
