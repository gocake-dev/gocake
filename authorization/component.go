package authorization

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
)

// DefaultAuthorizationEvent is the default controller lifecycle event that
// triggers AuthorizationComponent.AuthorizeAction.
const DefaultAuthorizationEvent = "Controller.startup"

// Controller is what AuthorizationComponent needs from its controller.
// *controller.BaseController satisfies it.
type Controller interface {
	Request() *cakehttp.ServerRequest
}

// TableFetcher is optionally implemented by a controller to provide its default
// repository/table when ComponentConfig.AuthorizeModel checks the current action
// (CakePHP's Controller::fetchTable).
type TableFetcher interface {
	FetchTable() (any, error)
}

// ComponentConfig configures an AuthorizationComponent. Its zero value matches
// CakePHP's defaults.
type ComponentConfig struct {
	// IdentityAttribute is the request attribute holding the identity (default "identity").
	IdentityAttribute string
	// ServiceAttribute is the request attribute holding the AuthorizationService (default "authorization").
	ServiceAttribute string
	// AuthorizationEvent is the event name returned by ImplementedEvents (default "Controller.startup").
	AuthorizationEvent string
	// SkipAuthorization lists controller actions whose authorization is skipped in AuthorizeAction.
	SkipAuthorization []string
	// AuthorizeModel lists controller actions whose model is authorized in AuthorizeAction.
	AuthorizeModel []string
	// ActionMap maps controller action names to policy action names.
	ActionMap map[string]string
	// Model optionally supplies the model/table resource for AuthorizeModel actions.
	// When nil, AuthorizeAction falls back to TableFetcher on the controller.
	Model func() (any, error)
}

// AuthorizationComponent integrates authorization checks into a controller
// (CakePHP's AuthorizationComponent).
type AuthorizationComponent struct {
	ctrl Controller
	cfg  ComponentConfig
}

// NewComponent constructs an AuthorizationComponent bound to ctrl.
func NewComponent(ctrl Controller, cfg ...ComponentConfig) *AuthorizationComponent {
	var c ComponentConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	if c.IdentityAttribute == "" {
		c.IdentityAttribute = DefaultIdentityAttribute
	}
	if c.ServiceAttribute == "" {
		c.ServiceAttribute = ServiceAttribute
	}
	if c.AuthorizationEvent == "" {
		c.AuthorizationEvent = DefaultAuthorizationEvent
	}
	c.SkipAuthorization = slices.Clone(c.SkipAuthorization)
	c.AuthorizeModel = slices.Clone(c.AuthorizeModel)
	if c.ActionMap != nil {
		c.ActionMap = maps.Clone(c.ActionMap)
	} else {
		c.ActionMap = make(map[string]string)
	}
	return &AuthorizationComponent{ctrl: ctrl, cfg: c}
}

// Authorize checks permission for resource and returns ForbiddenError when denied.
// When action is omitted or empty, the current request's action (mapped via
// ActionMap) is used.
func (c *AuthorizationComponent) Authorize(ctx context.Context, resource any, action ...string) error {
	req, err := c.request()
	if err != nil {
		return err
	}
	act := c.resolveAction(req, action...)
	result, err := c.CanResult(ctx, resource, act)
	if err != nil {
		return err
	}
	if result.Status() {
		return nil
	}
	return &ForbiddenError{
		Action:   act,
		Resource: resource,
		Result:   result,
	}
}

// Can checks whether the current request's identity may perform action on resource.
func (c *AuthorizationComponent) Can(ctx context.Context, resource any, action ...string) (bool, error) {
	req, err := c.request()
	if err != nil {
		return false, err
	}
	act := c.resolveAction(req, action...)
	identity, err := c.identity(req)
	if err != nil {
		return false, err
	}
	if identity == nil {
		svc, err := c.service(req)
		if err != nil {
			return false, err
		}
		return svc.Can(ctx, nil, act, resource)
	}
	return identity.Can(ctx, act, resource)
}

// CanResult checks permission and returns the full Result.
func (c *AuthorizationComponent) CanResult(ctx context.Context, resource any, action ...string) (Result, error) {
	req, err := c.request()
	if err != nil {
		return Result{}, err
	}
	act := c.resolveAction(req, action...)
	identity, err := c.identity(req)
	if err != nil {
		return Result{}, err
	}
	if identity == nil {
		svc, err := c.service(req)
		if err != nil {
			return Result{}, err
		}
		return svc.CanResult(ctx, nil, act, resource)
	}
	return identity.CanResult(ctx, act, resource)
}

// ApplyScope applies the policy scope for action (or the request's default
// action when action is "") to resource with optional extra arguments.
func (c *AuthorizationComponent) ApplyScope(ctx context.Context, resource any, action string, args ...any) (any, error) {
	req, err := c.request()
	if err != nil {
		return nil, err
	}
	if action == "" {
		action = c.defaultAction(req)
	}
	identity, err := c.identity(req)
	if err != nil {
		return nil, err
	}
	if identity == nil {
		svc, err := c.service(req)
		if err != nil {
			return nil, err
		}
		return svc.ApplyScope(ctx, nil, action, resource, args...)
	}
	return identity.ApplyScope(ctx, action, resource, args...)
}

// SkipAuthorization marks authorization as checked on the request's service.
func (c *AuthorizationComponent) SkipAuthorization() error {
	req, err := c.request()
	if err != nil {
		return err
	}
	svc, err := c.service(req)
	if err != nil {
		return err
	}
	svc.SkipAuthorization()
	return nil
}

// VerifyAuthorization returns AuthorizationRequiredError if no authorization
// check has been performed or skipped on the request's service.
func (c *AuthorizationComponent) VerifyAuthorization() error {
	req, err := c.request()
	if err != nil {
		return err
	}
	svc, err := c.service(req)
	if err != nil {
		return err
	}
	if !svc.AuthorizationChecked() {
		return &AuthorizationRequiredError{URL: req.RequestTarget()}
	}
	return nil
}

// AuthorizeAction applies SkipAuthorization and AuthorizeModel rules for the
// current request's action (CakePHP's AuthorizationComponent::authorizeAction).
func (c *AuthorizationComponent) AuthorizeAction(ctx context.Context) error {
	req, err := c.request()
	if err != nil {
		return err
	}
	action := ""
	if p, ok := routing.RequestParams(req); ok {
		action = p.Action
	}
	if slices.Contains(c.cfg.SkipAuthorization, action) {
		return c.SkipAuthorization()
	}
	if slices.Contains(c.cfg.AuthorizeModel, action) {
		model, err := c.fetchModel()
		if err != nil {
			return err
		}
		return c.Authorize(ctx, model)
	}
	return nil
}

// AuthorizeModel appends actions to the list of actions whose controller model
// is automatically authorized in AuthorizeAction.
func (c *AuthorizationComponent) AuthorizeModel(actions ...string) *AuthorizationComponent {
	c.cfg.AuthorizeModel = append(c.cfg.AuthorizeModel, actions...)
	return c
}

// AuthorizedModels returns a copy of the configured AuthorizeModel action list.
func (c *AuthorizationComponent) AuthorizedModels() []string {
	return slices.Clone(c.cfg.AuthorizeModel)
}

// MapAction maps controllerAction to policyAction for implicit action lookup.
func (c *AuthorizationComponent) MapAction(controllerAction, policyAction string) *AuthorizationComponent {
	if c.cfg.ActionMap == nil {
		c.cfg.ActionMap = make(map[string]string)
	}
	c.cfg.ActionMap[controllerAction] = policyAction
	return c
}

// MapActions merges actions into the action map, or replaces it when overwrite
// is true.
func (c *AuthorizationComponent) MapActions(actions map[string]string, overwrite ...bool) *AuthorizationComponent {
	if len(overwrite) > 0 && overwrite[0] {
		c.cfg.ActionMap = maps.Clone(actions)
		if c.cfg.ActionMap == nil {
			c.cfg.ActionMap = make(map[string]string)
		}
		return c
	}
	if c.cfg.ActionMap == nil {
		c.cfg.ActionMap = make(map[string]string)
	}
	maps.Copy(c.cfg.ActionMap, actions)
	return c
}

// ActionMap returns a copy of the configured action map.
func (c *AuthorizationComponent) ActionMap() map[string]string {
	return maps.Clone(c.cfg.ActionMap)
}

// ImplementedEvents implements event.Subscriber, binding the configured
// AuthorizationEvent (default "Controller.startup") to AuthorizeAction.
func (c *AuthorizationComponent) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind(c.cfg.AuthorizationEvent, event.Func(func(ctx context.Context, _ *event.Event) error {
			return c.AuthorizeAction(ctx)
		})),
	}
}

func (c *AuthorizationComponent) request() (*cakehttp.ServerRequest, error) {
	if c == nil || nilReference(c.ctrl) {
		return nil, errors.New("authorization: component has no controller")
	}
	req := c.ctrl.Request()
	if req == nil {
		return nil, errors.New("authorization: controller has no request")
	}
	return req, nil
}

func (c *AuthorizationComponent) service(req *cakehttp.ServerRequest) (*AuthorizationService, error) {
	raw, ok := req.Attribute(c.cfg.ServiceAttribute)
	if !ok {
		return nil, fmt.Errorf("%w: expected `%s` to be *AuthorizationService, got nil", ErrMissingService, c.cfg.ServiceAttribute)
	}
	svc, ok := raw.(*AuthorizationService)
	if !ok || svc == nil {
		return nil, fmt.Errorf("%w: expected `%s` to be *AuthorizationService, got `%T`", ErrMissingService, c.cfg.ServiceAttribute, raw)
	}
	return svc, nil
}

func (c *AuthorizationComponent) identity(req *cakehttp.ServerRequest) (Identity, error) {
	raw, ok := req.Attribute(c.cfg.IdentityAttribute)
	if !ok || nilReference(raw) {
		return nil, nil
	}
	id, ok := raw.(Identity)
	if !ok {
		return nil, fmt.Errorf("%w: expected `%s` to implement authorization.Identity, got `%T`", ErrInvalidIdentity, c.cfg.IdentityAttribute, raw)
	}
	return id, nil
}

func (c *AuthorizationComponent) resolveAction(req *cakehttp.ServerRequest, action ...string) string {
	if len(action) > 0 && action[0] != "" {
		return action[0]
	}
	return c.defaultAction(req)
}

func (c *AuthorizationComponent) defaultAction(req *cakehttp.ServerRequest) string {
	action := ""
	if p, ok := routing.RequestParams(req); ok {
		action = p.Action
	}
	if mapped, ok := c.cfg.ActionMap[action]; ok && mapped != "" {
		return mapped
	}
	return action
}

func (c *AuthorizationComponent) fetchModel() (any, error) {
	if c.cfg.Model != nil {
		return c.cfg.Model()
	}
	if fetcher, ok := c.ctrl.(TableFetcher); ok {
		return fetcher.FetchTable()
	}
	return nil, errors.New("authorization: controller does not implement TableFetcher and ComponentConfig.Model is nil")
}
