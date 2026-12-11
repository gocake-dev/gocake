package cakeerror

import (
	"context"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// ErrorControllerMethod handles a specific exception on an ErrorController.
// If it returns a non-nil Response, that response is used directly; otherwise
// WebExceptionRenderer renders the controller's configured template.
type ErrorControllerMethod func(ctx context.Context, c *ErrorController, err error) (*cakehttp.Response, error)

// ErrorController renders error pages for WebExceptionRenderer (CakePHP's
// Cake\Controller\ErrorController).
type ErrorController struct {
	event.Dispatcher
	Name             string
	Plugin           string
	Prefix           string
	Request          *cakehttp.ServerRequest
	Response         *cakehttp.Response
	Templates        *view.Templates
	ViewBuilder      *view.Builder
	Helpers          []string
	Methods          map[string]ErrorControllerMethod
	BeforeRenderFunc func(ctx context.Context, c *ErrorController) error
	RenderFunc       func(ctx context.Context, c *ErrorController, template string) (*cakehttp.Response, error)
}

// NewErrorController creates an ErrorController for req and templates.
func NewErrorController(req *cakehttp.ServerRequest, templates *view.Templates) *ErrorController {
	plugin, prefix := requestPluginPrefix(req)
	return &ErrorController{
		Name:        "Error",
		Plugin:      plugin,
		Prefix:      prefix,
		Request:     req,
		Response:    cakehttp.NewResponse(),
		Templates:   templates,
		ViewBuilder: view.NewBuilder().SetTemplatePath("Error").SetLayout("error"),
		Methods:     map[string]ErrorControllerMethod{},
	}
}

// Set sets a view variable on the controller's ViewBuilder.
func (c *ErrorController) Set(name string, value any) {
	c.ViewBuilder.SetVar(name, value)
}

// SetVars merges view variables into the controller's ViewBuilder.
func (c *ErrorController) SetVars(vars map[string]any) {
	c.ViewBuilder.SetVars(vars, true)
}

// SetPlugin updates the controller's plugin name.
func (c *ErrorController) SetPlugin(plugin string) {
	c.Plugin = plugin
	c.ViewBuilder.SetPlugin(plugin)
}

// StartupProcess dispatches "Controller.startup" (CakePHP's Controller::startupProcess).
func (c *ErrorController) StartupProcess(ctx context.Context) error {
	_, err := c.DispatchEvent(ctx, "Controller.startup", nil, c)
	return err
}

// BeforeRender configures the template path (applying prefix for error400 and
// error500 only, matching CakePHP's ErrorController::beforeRender), dispatches
// "Controller.beforeRender", and runs BeforeRenderFunc if set.
func (c *ErrorController) BeforeRender(ctx context.Context) error {
	tmpl := c.ViewBuilder.Template()
	prefix := c.Prefix
	if prefix == "" {
		_, prefix = requestPluginPrefix(c.Request)
	}
	if prefix != "" && (tmpl == "error400" || tmpl == "error500") {
		c.ViewBuilder.SetTemplatePath(strings.TrimSuffix(prefix, "/") + "/Error")
	} else if c.ViewBuilder.TemplatePath() == "" {
		c.ViewBuilder.SetTemplatePath("Error")
	}

	if _, err := c.DispatchEvent(ctx, "Controller.beforeRender", nil, c); err != nil {
		return err
	}
	if c.BeforeRenderFunc != nil {
		return c.BeforeRenderFunc(ctx, c)
	}
	return nil
}

// ShutdownProcess dispatches "Controller.shutdown" (CakePHP's
// Controller::shutdownProcess).
func (c *ErrorController) ShutdownProcess(ctx context.Context) error {
	_, err := c.DispatchEvent(ctx, "Controller.shutdown", nil, c)
	return err
}

// ErrorControllerFactory constructs an ErrorController for a request.
type ErrorControllerFactory func(req *cakehttp.ServerRequest, templates *view.Templates) (*ErrorController, error)

type controllerKey struct {
	plugin string
	prefix string
}

// ErrorControllerResolver resolves an ErrorController for a request's plugin
// and prefix routing parameters (CakePHP's WebExceptionRenderer::_getController).
type ErrorControllerResolver struct {
	mu        sync.RWMutex
	factories map[controllerKey]ErrorControllerFactory
}

// NewErrorControllerResolver creates an empty ErrorControllerResolver.
func NewErrorControllerResolver() *ErrorControllerResolver {
	return &ErrorControllerResolver{
		factories: map[controllerKey]ErrorControllerFactory{},
	}
}

// Register binds factory to the given (plugin, prefix) pair. Use "" for
// application-level or unprefixed controllers.
func (r *ErrorControllerResolver) Register(plugin, prefix string, factory ErrorControllerFactory) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.factories[controllerKey{plugin: plugin, prefix: prefix}] = factory
}

// Resolve finds the best matching controller factory for req:
//  1. (plugin, prefix)
//  2. (plugin, "") when both plugin and prefix are set
//  3. ("", "")
//  4. Default NewErrorController
func (r *ErrorControllerResolver) Resolve(req *cakehttp.ServerRequest, templates *view.Templates) (*ErrorController, error) {
	plugin, prefix := requestPluginPrefix(req)
	r.mu.RLock()
	factory, ok := r.factories[controllerKey{plugin: plugin, prefix: prefix}]
	if !ok && plugin != "" && prefix != "" {
		factory, ok = r.factories[controllerKey{plugin: plugin, prefix: ""}]
	}
	if !ok {
		factory, ok = r.factories[controllerKey{}]
	}
	r.mu.RUnlock()

	if ok && factory != nil {
		return factory(req, templates)
	}
	return NewErrorController(req, templates), nil
}

func requestPluginPrefix(req *cakehttp.ServerRequest) (plugin, prefix string) {
	if req == nil {
		return "", ""
	}
	raw, ok := req.Attribute("params")
	if !ok || raw == nil {
		return "", ""
	}
	switch p := raw.(type) {
	case *routing.Params:
		if p != nil {
			return p.Plugin, p.Prefix
		}
	case routing.Params:
		return p.Plugin, p.Prefix
	case map[string]string:
		return p["plugin"], p["prefix"]
	case map[string]any:
		pl, _ := p["plugin"].(string)
		pr, _ := p["prefix"].(string)
		return pl, pr
	}
	return "", ""
}

func requestExt(req *cakehttp.ServerRequest) string {
	if req == nil {
		return ""
	}
	raw, ok := req.Attribute("params")
	if !ok || raw == nil {
		return ""
	}
	switch p := raw.(type) {
	case *routing.Params:
		if p != nil {
			return p.Ext
		}
	case routing.Params:
		return p.Ext
	case map[string]string:
		return p["_ext"]
	case map[string]any:
		ext, _ := p["_ext"].(string)
		return ext
	}
	return ""
}

func requestHasControllerParam(req *cakehttp.ServerRequest) bool {
	if req == nil {
		return false
	}
	raw, ok := req.Attribute("params")
	if !ok || raw == nil {
		return false
	}
	switch p := raw.(type) {
	case *routing.Params:
		return p != nil && p.Controller != ""
	case routing.Params:
		return p.Controller != ""
	case map[string]string:
		return p["controller"] != ""
	case map[string]any:
		c, _ := p["controller"].(string)
		return c != ""
	}
	return false
}
