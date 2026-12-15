package cakehttp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// ErrNonEventedApplication is returned by Server.SetEventManager when the
// application does not implement EventManagerSetter.
var ErrNonEventedApplication = errors.New("cannot set event manager on non-evented application")

// BootstrapApplication is an application with Bootstrap and PluginBootstrap hooks.
type BootstrapApplication interface {
	Bootstrap(ctx context.Context) error
	PluginBootstrap(ctx context.Context) error
}

// EventManagerSetter is implemented by applications whose event manager can be replaced.
type EventManagerSetter interface {
	event.DispatcherApplication
	SetEventManager(em *event.Manager)
}

// MiddlewareApplication ports CakePHP's Http\MiddlewareApplication: a minimal
// HTTP application whose fallback Handle returns a 404 "Not found" response.
type MiddlewareApplication struct {
	middlewareFn func(*MiddlewareQueue) *MiddlewareQueue
}

// NewMiddlewareApplication constructs a MiddlewareApplication with optional middleware hook.
func NewMiddlewareApplication(mw func(*MiddlewareQueue) *MiddlewareQueue) *MiddlewareApplication {
	return &MiddlewareApplication{middlewareFn: mw}
}

// Middleware configures the middleware queue.
func (a *MiddlewareApplication) Middleware(queue *MiddlewareQueue) *MiddlewareQueue {
	if a.middlewareFn != nil {
		return a.middlewareFn(queue)
	}
	return queue
}

// Handle answers 404 "Not found" when no middleware produced a response.
func (*MiddlewareApplication) Handle(*ServerRequest) (*Response, error) {
	return NewResponse().SetStatus(http.StatusNotFound).SetBody("Not found"), nil
}

// BaseApplication ports CakePHP's Http\BaseApplication, wiring plugins,
// service container, event listeners, middleware hooks, and request handling.
type BaseApplication struct {
	configDir        string
	plugins          *core.PluginCollection
	eventManager     *event.Manager
	containerMu      sync.Mutex
	container        *core.Container
	handler          Handler
	middlewareFn     func(*MiddlewareQueue) *MiddlewareQueue
	bootstrapFn      func(context.Context, *BaseApplication) error
	servicesFn       func(*core.Container)
	eventsFn         func(*event.Manager) *event.Manager
	eventListenerIDs []string
	onRequest        func(*ServerRequest)
	registeredEvents map[string]bool
}

var (
	_ Application                 = (*BaseApplication)(nil)
	_ core.PluginApplication      = (*BaseApplication)(nil)
	_ core.ContainerApplication   = (*BaseApplication)(nil)
	_ event.DispatcherApplication = (*BaseApplication)(nil)
	_ EventManagerSetter          = (*BaseApplication)(nil)
	_ BootstrapApplication        = (*BaseApplication)(nil)
)

// NewBaseApplication constructs a BaseApplication with configDir, optional
// event manager (defaulting to a fresh manager), and optional request handler.
func NewBaseApplication(configDir string, em *event.Manager, handler Handler) *BaseApplication {
	if em == nil {
		em = event.NewManager()
	}
	dir := strings.TrimRight(configDir, "/")
	if dir != "" {
		dir += "/"
	}
	return &BaseApplication{
		configDir:        dir,
		plugins:          core.NewPluginCollection(core.AppConfig()),
		eventManager:     em,
		handler:          handler,
		registeredEvents: map[string]bool{},
	}
}

// ConfigDir returns the normalized configuration directory path.
func (a *BaseApplication) ConfigDir() string { return a.configDir }

// Handler returns the fallback request handler configured on the application.
func (a *BaseApplication) Handler() Handler { return a.handler }

// SetMiddlewareHook sets the callback invoked by Middleware.
func (a *BaseApplication) SetMiddlewareHook(fn func(*MiddlewareQueue) *MiddlewareQueue) *BaseApplication {
	a.middlewareFn = fn
	return a
}

// SetBootstrapHook sets the callback invoked by Bootstrap.
func (a *BaseApplication) SetBootstrapHook(fn func(context.Context, *BaseApplication) error) *BaseApplication {
	a.bootstrapFn = fn
	return a
}

// SetServicesHook sets the callback invoked when building the DI container.
func (a *BaseApplication) SetServicesHook(fn func(*core.Container)) *BaseApplication {
	a.servicesFn = fn
	return a
}

// SetEventsHook sets the callback invoked by Bootstrap to attach application listeners.
func (a *BaseApplication) SetEventsHook(fn func(*event.Manager) *event.Manager) *BaseApplication {
	a.eventsFn = fn
	return a
}

// SetEventListeners sets container service IDs of event.Subscriber listeners to
// resolve and register on Bootstrap.
func (a *BaseApplication) SetEventListeners(ids ...string) *BaseApplication {
	a.eventListenerIDs = append([]string(nil), ids...)
	return a
}

// SetRequestContextHook sets a callback invoked with the request on Handle (e.g. Router.SetRequest).
func (a *BaseApplication) SetRequestContextHook(fn func(*ServerRequest)) *BaseApplication {
	a.onRequest = fn
	return a
}

// Plugins returns the application's PluginCollection.
func (a *BaseApplication) Plugins() *core.PluginCollection { return a.plugins }

// AddPlugin adds an existing Plugin instance to the application.
func (a *BaseApplication) AddPlugin(plugin core.Plugin) error {
	return a.plugins.Add(plugin)
}

// AddPluginByName creates a plugin by registered name (or fallback BasePlugin
// when a path exists) and adds it to the application.
func (a *BaseApplication) AddPluginByName(name string, opts core.PluginOptions) error {
	p, err := a.plugins.Create(name, opts)
	if err != nil {
		return err
	}
	return a.plugins.Add(p)
}

// AddOptionalPlugin loads name if available and ignores core.ErrMissingPlugin.
func (a *BaseApplication) AddOptionalPlugin(name string, opts core.PluginOptions) *BaseApplication {
	err := a.AddPluginByName(name, opts)
	if err != nil && !errors.Is(err, core.ErrMissingPlugin) {
		return a
	}
	return a
}

// EventManager returns the application's event manager.
func (a *BaseApplication) EventManager() *event.Manager { return a.eventManager }

// SetEventManager replaces the application's event manager.
func (a *BaseApplication) SetEventManager(em *event.Manager) {
	if em != nil {
		a.eventManager = em
	}
}

// Middleware configures the middleware queue via the registered hook.
func (a *BaseApplication) Middleware(queue *MiddlewareQueue) *MiddlewareQueue {
	if a.middlewareFn != nil {
		return a.middlewareFn(queue)
	}
	return queue
}

// PluginMiddleware applies middleware hooks of loaded plugins to queue.
func (a *BaseApplication) PluginMiddleware(queue *MiddlewareQueue) *MiddlewareQueue {
	return PluginMiddleware(a.plugins, queue)
}

// Bootstrap runs the application bootstrap hook and registers application events
// and DI-resolved event listeners.
func (a *BaseApplication) Bootstrap(ctx context.Context) error {
	if a.bootstrapFn != nil {
		if err := a.bootstrapFn(ctx, a); err != nil {
			return err
		}
	}
	return a.registerEvents(ctx)
}

func (a *BaseApplication) registerEvents(ctx context.Context) error {
	if len(a.eventListenerIDs) > 0 {
		c := a.ContainerContext(ctx)
		for _, id := range a.eventListenerIDs {
			svc, err := c.Get(ctx, id)
			if err != nil {
				return err
			}
			if sub, ok := svc.(event.Subscriber); ok {
				a.eventManager.Subscribe(sub)
			}
		}
	}
	if a.eventsFn != nil {
		a.eventsFn(a.eventManager)
	}
	return nil
}

// PluginBootstrap runs bootstrap hooks for all loaded plugins (including any
// plugins dynamically added during bootstrap) and registers their events.
func (a *BaseApplication) PluginBootstrap(ctx context.Context) error {
	if err := a.plugins.Bootstrap(ctx); err != nil {
		return err
	}
	// Register events for any plugin added during or after Bootstrap().
	for p := range a.plugins.With(core.HookEvents) {
		if a.registeredEvents[p.Name()] {
			continue
		}
		if ep, ok := p.(event.EventsPlugin); ok {
			ep.Events(a.eventManager)
			a.registeredEvents[p.Name()] = true
		}
	}
	return nil
}

// Container lazily builds and caches the application's DI container, invoking
// application and plugin service hooks and dispatching Application.buildContainer.
func (a *BaseApplication) Container() *core.Container {
	return a.ContainerContext(context.Background())
}

// ContainerContext is like Container, passing ctx to plugin Services hooks and
// the Application.buildContainer event. It is safe for concurrent use.
func (a *BaseApplication) ContainerContext(ctx context.Context) *core.Container {
	a.containerMu.Lock()
	defer a.containerMu.Unlock()
	if a.container != nil {
		return a.container
	}
	a.container = a.buildContainer(ctx)
	return a.container
}

func (a *BaseApplication) buildContainer(ctx context.Context) *core.Container {
	c := core.NewContainer(core.AppConfig())
	if a.servicesFn != nil {
		a.servicesFn(c)
	}
	_ = a.plugins.Services(ctx, c)

	ev := event.New("Application.buildContainer", a, map[string]any{"container": c})
	_ = a.eventManager.Dispatch(ctx, ev)
	if replaced, ok := ev.Result().(*core.Container); ok && replaced != nil {
		return replaced
	}
	return c
}

// Handle attaches the application's DI container to req (via WithContainer),
// registers the request and container in the DI container, updates the request
// context hook, and delegates to the application's handler.
func (a *BaseApplication) Handle(req *ServerRequest) (*Response, error) {
	c := a.ContainerContext(req.Context())
	c.Add("ServerRequest", req)
	c.Add("Container", c)
	if ContainerFromRequest(req) != c {
		req = WithContainer(req, c)
	}
	if a.onRequest != nil {
		a.onRequest(req)
	}
	if a.handler != nil {
		return a.handler.Handle(req)
	}
	return NewResponse().SetStatus(http.StatusNotFound).SetBody("Not found"), nil
}
