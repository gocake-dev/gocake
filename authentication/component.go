package authentication

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
)

// ErrMissingService is returned when a request did not pass through the
// authentication middleware.
var ErrMissingService = errors.New("the request object does not contain the required `authentication` attribute. Verify the AuthenticationMiddleware has been added")

// ErrIdentityNotFound is returned by IdentityData when nobody is logged in.
var ErrIdentityNotFound = errors.New("the identity has not been found")

// Errors returned by Component impersonation methods.
var (
	ErrImpersonationNotSupported = errors.New("authentication: service does not support impersonation")
	ErrImpersonationFailed       = errors.New("an error has occurred impersonating user")
	ErrStopImpersonationFailed   = errors.New("an error has occurred stopping impersonation")
)

// ImpersonationService is the impersonation contract implemented by *Service.
type ImpersonationService interface {
	Impersonate(req *cakehttp.ServerRequest, resp *cakehttp.Response, impersonator, impersonated any) (*cakehttp.ServerRequest, *cakehttp.Response, error)
	StopImpersonating(req *cakehttp.ServerRequest, resp *cakehttp.Response) (*cakehttp.ServerRequest, *cakehttp.Response, error)
	IsImpersonating(req *cakehttp.ServerRequest) (bool, error)
}

// ComponentConfig configures a Component, CakePHP's AuthenticationComponent
// options. The zero value is CakePHP's default.
type ComponentConfig struct {
	// IdentityAttribute is the request attribute holding the identity;
	// "" is "identity".
	IdentityAttribute string
	// UnauthenticatedMessage is the message of the error CheckIdentity
	// returns; "" keeps ErrUnauthenticated's.
	UnauthenticatedMessage string
	// SkipIdentityCheck turns CheckIdentity off (CakePHP's
	// requireIdentity => false).
	SkipIdentityCheck bool
	// LogoutRedirect is the URL Logout returns; "" returns "" (CakePHP's
	// logoutRedirect => false).
	LogoutRedirect string
	// IdentityCheckEvent selects when CheckIdentity runs when using lifecycle
	// hooks BeforeFilter/Startup: "Controller.startup" (default when empty) or
	// "Controller.initialize" (runs in BeforeFilter).
	IdentityCheckEvent string
	// EventManager receives Authentication.afterIdentify and Authentication.logout
	// events. When nil, if ctrl implements EventManager() *event.Manager that
	// manager is used; otherwise event.Global().
	EventManager *event.Manager
	// Impersonator optionally overrides the ImpersonationService used by
	// Impersonate/StopImpersonating/IsImpersonating (defaults to Service).
	// Set DisableImpersonation to simulate a non-impersonating service.
	Impersonator         ImpersonationService
	DisableImpersonation bool
}

// Controller is what a Component needs of its controller: the request
// and response, which logging in and out replace. controller.BaseController
// has these methods, so every controller is one.
type Controller interface {
	Request() *cakehttp.ServerRequest
	SetRequest(req *cakehttp.ServerRequest)
	Response() *cakehttp.Response
	SetResponse(resp *cakehttp.Response)
}

// Component gives a controller the authentication of its request,
// CakePHP's AuthenticationComponent. A controller makes the component in its
// Initialize or BeforeFilter and calls BeforeFilter/Startup or CheckIdentity.
type Component struct {
	ctrl            Controller
	service         *Service
	config          ComponentConfig
	unauthenticated []string
	events          *event.Manager
}

// NewComponent returns the component of ctrl, whose request went through
// the authentication middleware, or ErrMissingService.
func NewComponent(ctrl Controller, config ComponentConfig) (*Component, error) {
	v, _ := ctrl.Request().Attribute(ServiceAttribute)
	service, ok := v.(*Service)
	if !ok || service == nil {
		return nil, ErrMissingService
	}
	if config.IdentityAttribute == "" {
		config.IdentityAttribute = "identity"
	}
	if config.IdentityCheckEvent == "" {
		config.IdentityCheckEvent = "Controller.startup"
	}
	mgr := config.EventManager
	if mgr == nil {
		if em, ok := ctrl.(interface{ EventManager() *event.Manager }); ok {
			mgr = em.EventManager()
		}
	}
	return &Component{ctrl: ctrl, service: service, config: config, events: mgr}, nil
}

// BeforeFilter dispatches Authentication.afterIdentify when the request was
// authenticated by a non-persistent, non-stateless authenticator (such as
// FormAuthenticator), and runs CheckIdentity if IdentityCheckEvent is
// "Controller.initialize".
func (c *Component) BeforeFilter(ctx context.Context) error {
	provider := c.service.AuthenticationProvider()
	_, isPersistent := provider.(PersistenceAuthenticator)
	_, isStateless := provider.(StatelessAuthenticator)
	if provider != nil && !isPersistent && !isStateless {
		if err := c.dispatch(ctx, "Authentication.afterIdentify", map[string]any{
			"provider": provider,
			"identity": c.Identity(),
			"service":  c.service,
		}); err != nil {
			return err
		}
	}
	if c.config.IdentityCheckEvent == "Controller.initialize" {
		return c.CheckIdentity()
	}
	return nil
}

// Startup runs CheckIdentity when IdentityCheckEvent is "Controller.startup"
// (the default).
func (c *Component) Startup(_ context.Context) error {
	if c.config.IdentityCheckEvent == "Controller.startup" {
		return c.CheckIdentity()
	}
	return nil
}

func (c *Component) dispatch(ctx context.Context, name string, data map[string]any) error {
	mgr := c.events
	if mgr == nil {
		mgr = event.Instance()
	}
	return mgr.Dispatch(ctx, event.New(name, c.ctrl, data))
}

// Service returns the authentication service of the request
// (AuthenticationComponent::getAuthenticationService). Its
// AuthenticationProvider says which authenticator found the identity:
// an action that must tell a form login from a session uses it.
func (c *Component) Service() *Service { return c.service }

// Result returns the result of authenticating the request.
func (c *Component) Result() *Result { return c.service.Result() }

// Identity returns the logged-in identity, or nil.
func (c *Component) Identity() Identity {
	v, _ := c.ctrl.Request().Attribute(c.config.IdentityAttribute)
	id, _ := v.(Identity)
	return id
}

// Identifier returns the id of the logged-in identity, or nil when nobody
// is logged in (AuthenticationComponent::getIdentifier).
func (c *Component) Identifier() any {
	if id := c.Identity(); id != nil {
		return id.Identifier()
	}
	return nil
}

// IdentityData returns the field at the dotted path of the logged-in
// identity ("profile.first_name"), nil when there is none, or
// ErrIdentityNotFound when nobody is logged in.
func (c *Component) IdentityData(path string) (any, error) {
	id := c.Identity()
	if id == nil {
		return nil, ErrIdentityNotFound
	}
	return identityPath(id, path), nil
}

// SetIdentity logs identity in, replacing anybody logged in before: the
// persisting authenticators forget the old identity and store the new one
// (the session id is renewed), and the controller gets the request with
// the identity attribute and the response. identity is an Identity, kept
// as it is, or data such as an entity, which the service wraps.
func (c *Component) SetIdentity(identity any) error {
	req, resp, err := c.service.ClearIdentity(c.ctrl.Request(), c.ctrl.Response())
	if err != nil {
		return err
	}
	if req, resp, err = c.service.PersistIdentity(req, resp, identity); err != nil {
		return err
	}
	c.ctrl.SetRequest(req)
	c.ctrl.SetResponse(resp)
	return nil
}

// Logout logs the identity out: the persisting authenticators forget it
// (the session drops it and renews its id), dispatches Authentication.logout,
// and gives the controller the request without the identity attribute. It
// returns where to send the visitor, ComponentConfig.LogoutRedirect normalized
// as a local URL, or "" when none is configured.
// dispatchLogoutEvent dispatches Authentication.logout with the request's
// context via a package variable so Component.Logout() keeps its zero-arg
// signature without triggering false-positive contextcheck errors at callers.
var dispatchLogoutEvent = func(c *Component, req *cakehttp.ServerRequest) error {
	return c.dispatch(req.Context(), "Authentication.logout", nil)
}

func (c *Component) Logout() (string, error) {
	req, resp, err := c.service.ClearIdentity(c.ctrl.Request(), c.ctrl.Response())
	if err != nil {
		return "", err
	}
	c.ctrl.SetRequest(req)
	c.ctrl.SetResponse(resp)
	if err := dispatchLogoutEvent(c, req); err != nil {
		return "", err
	}
	if c.config.LogoutRedirect == "" {
		return "", nil
	}
	return routing.Normalize(c.config.LogoutRedirect), nil
}

// LoginRedirect returns the local page to return to after logging in,
// from the query string (see Service.LoginRedirect), or fallback when
// there is none.
func (c *Component) LoginRedirect(fallback string) string {
	if target := c.service.LoginRedirect(c.ctrl.Request()); target != "" {
		return target
	}
	return fallback
}

// AllowUnauthenticated replaces the list of actions that need no logged-in
// user.
func (c *Component) AllowUnauthenticated(actions ...string) *Component {
	c.unauthenticated = slices.Clone(actions)
	return c
}

// AddUnauthenticatedActions adds actions to the list of actions that need
// no logged-in user, keeping each once and in the order first given.
func (c *Component) AddUnauthenticatedActions(actions ...string) *Component {
	for _, a := range actions {
		if !slices.Contains(c.unauthenticated, a) {
			c.unauthenticated = append(c.unauthenticated, a)
		}
	}
	return c
}

// UnauthenticatedActions returns the actions that need no logged-in user.
func (c *Component) UnauthenticatedActions() []string {
	return slices.Clone(c.unauthenticated)
}

// DisableIdentityCheck turns CheckIdentity off.
func (c *Component) DisableIdentityCheck() *Component {
	c.config.SkipIdentityCheck = true
	return c
}

// CheckIdentity returns an error that is ErrUnauthenticated when the
// request's action needs a logged-in user and there is none: the action is
// not one of UnauthenticatedActions, the check is not disabled, and the
// identity attribute is empty. The authentication middleware turns that
// error into a redirect to the login page.
func (c *Component) CheckIdentity() error {
	if c.config.SkipIdentityCheck {
		return nil
	}
	action := ""
	if p, ok := routing.RequestParams(c.ctrl.Request()); ok {
		action = p.Action
	}
	if slices.Contains(c.unauthenticated, action) {
		return nil
	}
	if v, _ := c.ctrl.Request().Attribute(c.config.IdentityAttribute); v != nil {
		return nil
	}
	if c.config.UnauthenticatedMessage == "" {
		return ErrUnauthenticated
	}
	return &unauthenticatedError{
		err: &cakehttp.HTTPError{Code: http.StatusUnauthorized, Message: c.config.UnauthenticatedMessage},
	}
}

// Impersonate starts impersonating impersonated on behalf of the currently
// logged-in identity, CakePHP's AuthenticationComponent::impersonate.
func (c *Component) Impersonate(impersonated any) error {
	imp, err := c.impersonationService()
	if err != nil {
		return err
	}
	identity := c.Identity()
	if identity == nil {
		return &unauthenticatedError{
			err: &cakehttp.HTTPError{Code: http.StatusUnauthorized, Message: "You must be logged in before impersonating a user."},
		}
	}
	impersonator := identity.OriginalData()
	req, resp, err := imp.Impersonate(c.ctrl.Request(), c.ctrl.Response(), impersonator, impersonated)
	if err != nil {
		return err
	}
	active, err := imp.IsImpersonating(req)
	if err != nil {
		return err
	}
	if !active {
		return ErrImpersonationFailed
	}
	c.ctrl.SetRequest(req)
	c.ctrl.SetResponse(resp)
	return nil
}

// StopImpersonating stops an active impersonation session and restores the
// impersonator, CakePHP's AuthenticationComponent::stopImpersonating.
func (c *Component) StopImpersonating() error {
	imp, err := c.impersonationService()
	if err != nil {
		return err
	}
	req, resp, err := imp.StopImpersonating(c.ctrl.Request(), c.ctrl.Response())
	if err != nil {
		return err
	}
	active, err := imp.IsImpersonating(req)
	if err != nil {
		return err
	}
	if active {
		return ErrStopImpersonationFailed
	}
	c.ctrl.SetRequest(req)
	c.ctrl.SetResponse(resp)
	return nil
}

// IsImpersonating reports whether the current logged-in user is impersonating
// another user, CakePHP's AuthenticationComponent::isImpersonating.
func (c *Component) IsImpersonating() (bool, error) {
	if c.Identity() == nil {
		return false, nil
	}
	imp, err := c.impersonationService()
	if err != nil {
		return false, err
	}
	return imp.IsImpersonating(c.ctrl.Request())
}

func (c *Component) impersonationService() (ImpersonationService, error) {
	if c.config.DisableImpersonation {
		return nil, ErrImpersonationNotSupported
	}
	if c.config.Impersonator != nil {
		return c.config.Impersonator, nil
	}
	return c.service, nil
}

// unauthenticatedError is ErrUnauthenticated with another message.
type unauthenticatedError struct {
	err *cakehttp.HTTPError
}

func (e *unauthenticatedError) Error() string { return e.err.Error() }

// Unwrap lets errors.As find the HTTPError with the custom message and
// errors.Is match ErrUnauthenticated.
func (e *unauthenticatedError) Unwrap() []error { return []error{e.err, ErrUnauthenticated} }
