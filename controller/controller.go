package controller

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"
)

// Controller is an application controller: a struct that embeds
// BaseController. The unexported method keeps other types out.
type Controller interface {
	baseController() *BaseController
}

// Initializer is optionally implemented by a controller to run constructor
// initialization logic (loading components, registering controller middleware,
// configuring default tables), CakePHP's Controller::initialize.
type Initializer interface {
	Controller
	Initialize() error
}

// BeforeRenderer is optionally implemented by a controller to listen to
// Controller.beforeRender, CakePHP's Controller::beforeRender.
type BeforeRenderer interface {
	Controller
	BeforeRender(ctx context.Context, e *event.Event) error
}

// BeforeRedirecter is optionally implemented by a controller to listen to
// Controller.beforeRedirect, CakePHP's Controller::beforeRedirect.
type BeforeRedirecter interface {
	Controller
	BeforeRedirect(ctx context.Context, e *event.Event) error
}

// AfterFilterer is optionally implemented by a controller to listen to
// Controller.shutdown, CakePHP's Controller::afterFilter.
type AfterFilterer interface {
	Controller
	AfterFilter(ctx context.Context, e *event.Event) error
}

// StartupProcessor runs the controller's startup lifecycle
// (Controller.initialize and Controller.startup). BaseController implements it;
// a controller may override it to customize startup behavior.
type StartupProcessor interface {
	StartupProcess(ctx context.Context) (*cakehttp.Response, error)
}

// ShutdownProcessor runs the controller's shutdown lifecycle
// (Controller.shutdown). BaseController implements it; a controller may
// override it to customize shutdown behavior.
type ShutdownProcessor interface {
	ShutdownProcess(ctx context.Context) (*cakehttp.Response, error)
}

// ResponseModifier is an optional interface a view.Class may implement to
// adjust the controller's response during Render (for example, setting a 406
// Not Acceptable status on a TypeMatchAll fallback view).
type ResponseModifier interface {
	ModifyResponse(resp *cakehttp.Response)
}

// NegotiationRequiredView is a view.Class matching any Accept type
// (view.TypeMatchAll) that sets HTTP 406 Not Acceptable with an empty body,
// CakePHP's NegotiationRequiredView.
var NegotiationRequiredView view.Class = negotiationRequiredView{}

type negotiationRequiredView struct{}

func (negotiationRequiredView) ContentType() string { return view.TypeMatchAll }

func (negotiationRequiredView) ModifyResponse(resp *cakehttp.Response) {
	if resp != nil {
		resp.SetStatus(http.StatusNotAcceptable)
	}
}

func (negotiationRequiredView) Render(_ context.Context, _ *view.View) (string, error) {
	return "", nil
}

// MiddlewareOption configures which actions a controller middleware runs on.
type MiddlewareOption func(*controllerMiddleware)

type controllerMiddleware struct {
	middleware cakehttp.Middleware
	only       []string
	except     []string
}

// MiddlewareOnly restricts a controller middleware to the named actions.
func MiddlewareOnly(actions ...string) MiddlewareOption {
	return func(m *controllerMiddleware) {
		m.only = append(m.only, actions...)
	}
}

// MiddlewareExcept excludes the named actions from a controller middleware.
func MiddlewareExcept(actions ...string) MiddlewareOption {
	return func(m *controllerMiddleware) {
		m.except = append(m.except, actions...)
	}
}

// BaseController is embedded by every controller, CakePHP's Controller. It
// holds the request being handled, the response being built, the view builder,
// event dispatcher, component registry, and model locator (datasource.ModelAware).
type BaseController struct {
	event.Dispatcher
	datasource.ModelAware

	self             Controller
	name             string
	plugin           string
	request          *cakehttp.ServerRequest
	response         *cakehttp.Response
	container        *core.Container
	templates        *view.Templates
	viewBuilder      *view.Builder
	noAutoRender     bool
	redirected       bool
	viewClasses      []view.Class
	components       *ComponentRegistry
	middlewares      []controllerMiddleware
	subscribed       bool
	paginateSettings paging.Settings
}

func (c *BaseController) baseController() *BaseController { return c }

func (c *BaseController) subject() Controller {
	if c.self != nil {
		return c.self
	}
	return c
}

// InitController initializes a controller constructed directly (outside
// Factory.Create) with req and optional name: sets request, response, name,
// plugin, default model class, runs Initialize if implemented, and subscribes
// its lifecycle hooks.
func InitController(c Controller, req *cakehttp.ServerRequest, name string) error {
	b := c.baseController()
	b.self = c
	if name != "" {
		b.name = name
	} else if req != nil {
		if p, ok := routing.RequestParams(req); ok && p != nil && p.Controller != "" {
			b.name = p.Controller
		}
	}
	if req != nil {
		b.SetRequest(req)
	}
	if b.response == nil {
		b.response = cakehttp.NewResponse()
	}
	b.initDefaultModelClass()
	if init, ok := c.(Initializer); ok {
		if err := init.Initialize(); err != nil {
			return err
		}
	}
	b.ensureSubscribed()
	return nil
}

func (c *BaseController) initDefaultModelClass() {
	if c.name == "" {
		return
	}
	alias := c.name
	if c.plugin != "" {
		alias = c.plugin + "." + alias
	}
	c.SetDefaultModelClass(alias)
}

// SetEventManager replaces the controller's event manager, keeping its
// ComponentRegistry synchronized and re-subscribing lifecycle hooks on the
// next event dispatch.
func (c *BaseController) SetEventManager(m *event.Manager) {
	c.Dispatcher.SetEventManager(m)
	c.subscribed = false
	if c.components != nil {
		c.components.SetEventManager(m)
	}
}

func (c *BaseController) ensureSubscribed() {
	if c.subscribed {
		return
	}
	c.subscribed = true
	sub := c.subject()
	var bindings []event.Binding
	if f, ok := sub.(BeforeFilterer); ok {
		bindings = append(bindings, event.Bind("Controller.initialize", event.Func(func(ctx context.Context, _ *event.Event) error {
			return f.BeforeFilter(ctx)
		})))
	}
	if r, ok := sub.(BeforeRenderer); ok {
		bindings = append(bindings, event.Bind("Controller.beforeRender", event.Func(r.BeforeRender)))
	}
	if r, ok := sub.(BeforeRedirecter); ok {
		bindings = append(bindings, event.Bind("Controller.beforeRedirect", event.Func(r.BeforeRedirect)))
	}
	if a, ok := sub.(AfterFilterer); ok {
		bindings = append(bindings, event.Bind("Controller.shutdown", event.Func(a.AfterFilter)))
	}
	if len(bindings) > 0 {
		c.EventManager().Subscribe(controllerSubscriber{bindings: bindings})
	}
}

type controllerSubscriber struct {
	bindings []event.Binding
}

func (s controllerSubscriber) ImplementedEvents() []event.Binding { return s.bindings }

// Name returns the controller's name without the "Controller" suffix, as it
// was registered ("Articles").
func (c *BaseController) Name() string { return c.name }

// SetName sets the controller's name and returns c, Controller::setName.
func (c *BaseController) SetName(name string) *BaseController {
	c.name = name
	return c
}

// Plugin returns the plugin of the controller, "" for the application's.
func (c *BaseController) Plugin() string { return c.plugin }

// SetPlugin sets the controller's plugin name and returns c,
// Controller::setPlugin.
func (c *BaseController) SetPlugin(plugin string) *BaseController {
	c.plugin = plugin
	return c
}

// Request returns the request being handled.
func (c *BaseController) Request() *cakehttp.ServerRequest { return c.request }

// SetRequest replaces the request being handled, Controller::setRequest.
// Components that change the request (logging out removes the identity)
// hand the new one back here, so that the view renders with it. If r carries
// routing parameters, the controller's plugin is updated from them.
func (c *BaseController) SetRequest(r *cakehttp.ServerRequest) {
	c.request = r
	if r != nil {
		if p, ok := routing.RequestParams(r); ok && p != nil {
			c.plugin = p.Plugin
		}
	}
}

// Response returns the response being built.
func (c *BaseController) Response() *cakehttp.Response { return c.response }

// SetResponse replaces the response being built.
func (c *BaseController) SetResponse(r *cakehttp.Response) { c.response = r }

// Container returns the application's DI container, preferring any container
// explicitly bound via SetContainer and falling back to
// cakehttp.ContainerFromRequest(c.request).
func (c *BaseController) Container() *core.Container {
	if c.container != nil {
		return c.container
	}
	return cakehttp.ContainerFromRequest(c.request)
}

// SetContainer explicitly binds container to this controller (useful in unit
// tests invoking a controller outside cakehttp.BaseApplication).
func (c *BaseController) SetContainer(container *core.Container) *BaseController {
	c.container = container
	return c
}

// Components returns the ComponentRegistry for this controller, creating it
// on first use, Controller::components.
func (c *BaseController) Components() *ComponentRegistry {
	if c.components == nil {
		c.components = NewComponentRegistry(c.subject())
	}
	return c.components
}

// SetComponents replaces the controller's ComponentRegistry and binds it to
// this controller.
func (c *BaseController) SetComponents(reg *ComponentRegistry) {
	c.components = reg
	if reg != nil {
		reg.SetController(c.subject())
	}
}

// LoadComponent loads a component into the controller's ComponentRegistry,
// Controller::loadComponent.
func (c *BaseController) LoadComponent(name string, config map[string]any) (Component, error) {
	return c.Components().Load(name, config)
}

// Flash returns the FlashComponent, which queues messages for the next
// page in the session of the request. If a Flash component was loaded into
// Components, it returns that instance.
func (c *BaseController) Flash() *FlashComponent {
	if c.components != nil && c.components.Has("Flash") {
		if comp, err := c.components.Get("Flash"); err == nil {
			if fc, ok := comp.(*FlashComponent); ok {
				return fc
			}
		}
	}
	return NewFlashComponent(c.request)
}

// Middleware registers controller-level middleware that runs before
// StartupProcess for matching actions, Controller::middleware.
func (c *BaseController) Middleware(m cakehttp.Middleware, opts ...MiddlewareOption) {
	entry := controllerMiddleware{middleware: m}
	for _, opt := range opts {
		opt(&entry)
	}
	c.middlewares = append(c.middlewares, entry)
}

// Middlewares returns the controller middleware matching the current request's
// action, Controller::getMiddleware.
func (c *BaseController) Middlewares() []cakehttp.Middleware {
	action := ""
	if p := c.params(); p != nil {
		action = p.Action
	}
	var matching []cakehttp.Middleware
	for _, entry := range c.middlewares {
		if len(entry.only) > 0 {
			if slices.Contains(entry.only, action) {
				matching = append(matching, entry.middleware)
			}
			continue
		}
		if len(entry.except) > 0 && slices.Contains(entry.except, action) {
			continue
		}
		matching = append(matching, entry.middleware)
	}
	return matching
}

// StartupProcess runs the controller's startup lifecycle: dispatches
// Controller.initialize then Controller.startup, Controller::startupProcess.
// If any listener sets a *cakehttp.Response result or calls Redirect, startup
// stops and returns that response so Invoke skips the action.
func (c *BaseController) StartupProcess(ctx context.Context) (*cakehttp.Response, error) {
	c.ensureSubscribed()
	e, err := c.DispatchEvent(ctx, "Controller.initialize", nil, c.subject())
	if err != nil {
		return nil, err
	}
	if resp, ok := e.Result().(*cakehttp.Response); ok && resp != nil {
		return resp, nil
	}
	if c.redirected {
		return c.response, nil
	}

	e, err = c.DispatchEvent(ctx, "Controller.startup", nil, c.subject())
	if err != nil {
		return nil, err
	}
	if resp, ok := e.Result().(*cakehttp.Response); ok && resp != nil {
		return resp, nil
	}
	if c.redirected {
		return c.response, nil
	}
	return nil, nil
}

// ShutdownProcess runs the controller's shutdown lifecycle by dispatching
// Controller.shutdown, Controller::shutdownProcess. If a listener sets a
// *cakehttp.Response result, it is returned.
func (c *BaseController) ShutdownProcess(ctx context.Context) (*cakehttp.Response, error) {
	c.ensureSubscribed()
	e, err := c.DispatchEvent(ctx, "Controller.shutdown", nil, c.subject())
	if err != nil {
		return nil, err
	}
	if resp, ok := e.Result().(*cakehttp.Response); ok && resp != nil {
		return resp, nil
	}
	return nil, nil
}

// PaginateSettings returns the default pagination settings configured on this
// controller, CakePHP's Controller::$paginate.
func (c *BaseController) PaginateSettings() paging.Settings { return c.paginateSettings }

// SetPaginateSettings sets default pagination settings used by Paginate.
func (c *BaseController) SetPaginateSettings(s paging.Settings) { c.paginateSettings = s }

// ViewBuilder returns the builder of the view this controller renders.
func (c *BaseController) ViewBuilder() *view.Builder {
	if c.viewBuilder == nil {
		c.viewBuilder = view.NewBuilder()
	}
	return c.viewBuilder
}

// CreateView builds a *view.View from the controller's ViewBuilder, templates,
// and request, Controller::createView.
func (c *BaseController) CreateView() *view.View {
	return c.ViewBuilder().Build(c.templates, c.request)
}

// Set sets the view variable name to value, for the template.
func (c *BaseController) Set(name string, value any) {
	c.ViewBuilder().SetVar(name, value)
}

// IsAutoRenderEnabled reports whether the action's template is rendered
// after an action that rendered nothing itself.
func (c *BaseController) IsAutoRenderEnabled() bool { return !c.noAutoRender }

// EnableAutoRender turns automatic rendering on.
func (c *BaseController) EnableAutoRender() { c.noAutoRender = false }

// DisableAutoRender turns automatic rendering off: the action builds the
// response itself.
func (c *BaseController) DisableAutoRender() { c.noAutoRender = true }

// ErrInvalidRedirectStatus is returned by Redirect for a status that is
// not a 3xx.
var ErrInvalidRedirectStatus = errors.New("invalid status code; must be in the range 300-399")

// Redirect makes the response a redirect to url and turns automatic
// rendering off, Controller::redirect. The status is 302 unless one is
// given, and must be a 3xx. Controller.beforeRedirect is dispatched before
// setting Location: a listener may modify the response's Location or status,
// return a replacement *cakehttp.Response via Event.SetResult, or stop the
// event to cancel setting Location. The Location is routing.URL(url, true): a
// local path is prefixed with the configured full base URL
// (routing.SetFullBaseURL), never with the request's Host. A Location the
// response already has is kept. An action ends with it:
//
//	return c.Redirect("/users/login")
//
// A redirect from BeforeFilter ends the request before the action.
// dispatchRedirectEvent dispatches Controller.beforeRedirect using the
// request's context (or context.Background() in direct unit tests without a
// ServerRequest). Invoked via a package variable so Redirect's ergonomic
// signature c.Redirect(url) does not trigger false-positive contextcheck
// warnings at every controller call site.
var dispatchRedirectEvent = func(c *BaseController, url string) (*event.Event, error) {
	ctx := context.Background()
	if c.request != nil {
		ctx = c.request.Context()
	}
	return c.DispatchEvent(ctx, "Controller.beforeRedirect", map[string]any{
		"url":      url,
		"response": c.response,
	}, c.subject())
}

func (c *BaseController) Redirect(url string, status ...int) error {
	c.noAutoRender = true
	code := http.StatusFound
	if len(status) > 0 {
		code = status[0]
	}
	if code < 300 || code > 399 {
		return fmt.Errorf("%w: %d", ErrInvalidRedirectStatus, code)
	}
	if c.response == nil {
		c.response = cakehttp.NewResponse()
	}
	c.response.SetStatus(code)

	c.ensureSubscribed()
	e, err := dispatchRedirectEvent(c, url)
	if err != nil {
		return err
	}
	if resp, ok := e.Result().(*cakehttp.Response); ok && resp != nil {
		c.response = resp
		c.redirected = true
		return nil
	}
	if e.IsStopped() {
		return nil
	}

	c.redirected = true
	if c.response.Header().Get("Location") == "" {
		c.response.SetLocation(routing.URL(url, true))
	}
	return nil
}

// Referer returns the referring URL for the current request, or defaultURL
// (default "/") if no matching referer header is present, Controller::referer.
// When local is true (the default), external referers are ignored and local
// referers have the configured full base URL stripped.
func (c *BaseController) Referer(defaultURL string, local ...bool) string {
	isLocal := true
	if len(local) > 0 {
		isLocal = local[0]
	}
	if defaultURL == "" {
		defaultURL = "/"
	}
	if ref, ok := requestReferer(c.request, isLocal); ok {
		return ref
	}
	u := routing.URL(defaultURL, !isLocal)
	if isLocal && c.request != nil {
		if base, ok := c.request.Attribute(routing.BaseAttribute); ok {
			if bs, ok := base.(string); ok && bs != "" && strings.HasPrefix(u, bs) {
				u = strings.TrimPrefix(u, bs)
				if !strings.HasPrefix(u, "/") {
					return "/" + u
				}
				return u
			}
		}
	}
	return u
}

func requestReferer(req *cakehttp.ServerRequest, local bool) (string, bool) {
	if req == nil {
		return "", false
	}
	ref := req.HeaderLine("Referer")
	if ref == "" {
		return "", false
	}
	webroot := "/"
	if w, ok := req.Attribute("webroot"); ok {
		if ws, ok := w.(string); ok && ws != "" {
			webroot = ws
		}
	}
	base := routing.FullBaseURL() + webroot
	if base == "" {
		return "", false
	}
	if local && strings.HasPrefix(ref, base) {
		rel := strings.TrimPrefix(ref, base)
		if rel == "" || strings.HasPrefix(rel, "//") {
			rel = "/"
		}
		if !strings.HasPrefix(rel, "/") {
			return "/" + rel, true
		}
		return rel, true
	}
	if local {
		return "", false
	}
	return ref, true
}

// AddViewClasses adds view classes the controller may render with,
// Controller::addViewClasses. When it has any, Render chooses among them
// by the request's extension (/articles.json) or Accept header; a
// controller adds them in Initialize or BeforeFilter:
//
//	c.AddViewClasses(view.JSONView)
func (c *BaseController) AddViewClasses(classes ...view.Class) {
	c.viewClasses = append(c.viewClasses, classes...)
}

// ViewClasses returns the view classes added with AddViewClasses.
func (c *BaseController) ViewClasses() []view.Class { return slices.Clone(c.viewClasses) }

// Render renders template (by default the builder's template, or else the
// action's) with the chosen view class and makes it the response body,
// Controller::render. The template path defaults to the controller's name
// below its camelized prefixes ("Admin/Articles"). Controller.beforeRender is
// dispatched before view class negotiation and template rendering; a listener
// may modify the view builder, supply a *cakehttp.Response result, or stop
// propagation to cancel rendering. The response takes the view's content type
// unless it already has one other than HTML. Rendering turns automatic
// rendering off. A request extension that no view class renders is a 404.
func (c *BaseController) Render(ctx context.Context, template string) error {
	return c.render(ctx, template, "")
}

// RenderWithLayout renders template inside layout, Controller::render($template, $layout).
func (c *BaseController) RenderWithLayout(ctx context.Context, template, layout string) error {
	return c.render(ctx, template, layout)
}

func (c *BaseController) render(ctx context.Context, template, layout string) error {
	b := c.ViewBuilder()
	if b.TemplatePath() == "" {
		b.SetTemplatePath(c.templatePath())
	}
	c.noAutoRender = true
	if template != "" {
		b.SetTemplate(template)
	}
	if layout != "" {
		b.SetLayout(layout)
	}
	if c.response == nil {
		c.response = cakehttp.NewResponse()
	}

	c.ensureSubscribed()
	e, err := c.DispatchEvent(ctx, "Controller.beforeRender", nil, c.subject())
	if err != nil {
		return err
	}
	if resp, ok := e.Result().(*cakehttp.Response); ok && resp != nil {
		c.response = resp
		return nil
	}
	if e.IsStopped() {
		return nil
	}

	if params := c.params(); b.Template() == "" && params != nil {
		b.SetTemplate(params.Action)
	}
	if b.Name() == "" {
		b.SetName(c.name)
	}
	if b.Plugin() == "" {
		b.SetPlugin(c.plugin)
	}
	class, err := c.chooseViewClass()
	if err != nil {
		return err
	}
	if class != nil {
		b.SetClass(class)
	}
	if chosen := b.Class(); chosen != nil {
		if rm, ok := chosen.(ResponseModifier); ok {
			rm.ModifyResponse(c.response)
		}
	}
	v := c.CreateView()
	out, err := v.Render(ctx)
	if err != nil {
		return err
	}
	// View::setContentType: the view's type replaces none or HTML only.
	if ct := v.ContentType(); ct != "" {
		if t := c.response.Type(); t == "" || strings.HasPrefix(t, "text/html") {
			if err := c.response.SetType(ct); err != nil {
				return err
			}
		}
	}
	c.response.SetBody(out)
	return nil
}

// chooseViewClass is Controller::chooseViewClass: nil when the controller
// has no view classes or the builder has a class already; else the class
// for the request's extension (a 404 when none renders it), or for the
// type the Accept header prefers, unless the client prefers HTML; else
// a TypeMatchAll class, or nil for the HTML view.
func (c *BaseController) chooseViewClass() (view.Class, error) {
	if len(c.viewClasses) == 0 || c.ViewBuilder().Class() != nil {
		return nil, nil
	}
	var types []string
	byType := map[string]view.Class{}
	for _, class := range c.viewClasses {
		ct := class.ContentType()
		if _, ok := byType[ct]; ct != "" && !ok {
			byType[ct] = class
			types = append(types, ct)
		}
	}
	if c.request == nil {
		return byType[view.TypeMatchAll], nil
	}
	if params := c.params(); params != nil && params.Ext != "" {
		for _, t := range cakehttp.MimeTypes(params.Ext) {
			if class, ok := byType[t]; ok {
				return class, nil
			}
		}
		return nil, cakehttp.NewNotFoundError(fmt.Sprintf("View class for `%s` extension not found", params.Ext))
	}
	if preferred := cakehttp.PreferredType(c.request, types...); preferred != "" {
		// A type outside the client's first choices loses to HTML when
		// HTML is among them (a browser's */* must not pick JSON).
		if groups := cakehttp.ParseAcceptHeader(c.request); len(groups) > 0 {
			top := groups[0].Values
			if !slices.Contains(top, preferred) && (slices.Contains(top, "text/html") || slices.Contains(top, "application/xhtml+xml")) {
				return nil, nil
			}
		}
		return byType[preferred], nil
	}
	return byType[view.TypeMatchAll], nil
}

// TemplatePath returns the directory of the controller's templates
// under the templates root: the view builder's when set, else the
// controller's name below its camelized routing prefixes
// ("Admin/Suppliers"), Controller::_templatePath.
func (c *BaseController) TemplatePath() string {
	if p := c.ViewBuilder().TemplatePath(); p != "" {
		return p
	}
	return c.templatePath()
}

// Templates returns the templates the controller renders with, those of
// its Factory (nil when it has none).
func (c *BaseController) Templates() *view.Templates { return c.templates }

// SetTemplates sets the templates the controller renders with.
func (c *BaseController) SetTemplates(t *view.Templates) { c.templates = t }

// templatePath is Controller::_templatePath.
func (c *BaseController) templatePath() string {
	params := c.params()
	if params == nil || params.Prefix == "" {
		return c.name
	}
	parts := strings.Split(params.Prefix, "/")
	for i, p := range parts {
		parts[i] = utility.Camelize(p, "_")
	}
	return strings.Join(parts, "/") + "/" + c.name
}

// params returns the request's routing parameters, nil when there are
// none.
func (c *BaseController) params() *routing.Params {
	if c.request == nil {
		return nil
	}
	p, _ := routing.RequestParams(c.request)
	return p
}
