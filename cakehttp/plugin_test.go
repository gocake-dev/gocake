package cakehttp_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// headerPlugin adds middleware that sets a header, as TestPlugin's
// middleware hook adds a middleware.
type headerPlugin struct{ *core.BasePlugin }

func (p headerPlugin) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return q.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		resp, err := next.Handle(req)
		if err != nil {
			return nil, err
		}
		resp.Header().Set("X-Plugin", p.Name())
		return resp, nil
	}))
}

// pluginApp is middlewareApp with plugins.
type pluginApp struct {
	middlewareApp
	plugins *core.PluginCollection
}

func (a *pluginApp) Plugins() *core.PluginCollection { return a.plugins }

// Ports: Core/BasePluginTest::testMiddleware
//
// A plugin without middleware leaves the application's queue as it is;
// one with middleware adds to it, unless its middleware hook is off.
func TestPluginMiddleware(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(core.NewBasePlugin(core.PluginOptions{Name: "Bare"})); err != nil {
		t.Fatal(err)
	}
	queue := cakehttp.NewMiddlewareQueue()
	if got := cakehttp.PluginMiddleware(plugins, queue); got != queue || got.Count() != 0 {
		t.Fatalf("a plugin without middleware changed the queue: %d middleware", got.Count())
	}
	audit := headerPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Audit"})}
	if err := plugins.Add(audit); err != nil {
		t.Fatal(err)
	}
	if n := cakehttp.PluginMiddleware(plugins, cakehttp.NewMiddlewareQueue()).Count(); n != 1 {
		t.Errorf("%d middleware, want the plugin's one", n)
	}
	audit.Disable(core.HookMiddleware)
	if n := cakehttp.PluginMiddleware(plugins, cakehttp.NewMiddlewareQueue()).Count(); n != 0 {
		t.Errorf("%d middleware with the hook off, want 0", n)
	}
}

// The server of an application with plugins runs the plugins' middleware
// after the application's, as CakePHP's Server::run does.
func TestServerRunsPluginMiddleware(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(headerPlugin{core.NewBasePlugin(core.PluginOptions{Name: "Audit"})}); err != nil {
		t.Fatal(err)
	}
	s := cakehttp.NewServer(&pluginApp{plugins: plugins}, cakehttp.ServerConfig{}, nil)
	resp := serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := resp.Header.Get("X-Plugin"); got != "Audit" {
		t.Errorf("X-Plugin = %q, want the plugin's middleware to run", got)
	}
	if got := resp.Header.Get("X-First"); got != "first" {
		t.Errorf("X-First = %q, want the application's middleware to run too", got)
	}
}

type eventPlugin struct {
	*core.BasePlugin
	eventName string
	called    bool
}

func (p *eventPlugin) Events(em *event.Manager) *event.Manager {
	em.On(p.eventName, event.Func(func(context.Context, *event.Event) error {
		p.called = true
		return nil
	}))
	return em
}

type eventPluginApp struct {
	event.Dispatcher
	plugins *core.PluginCollection
	mw      func(*cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue
}

func (a *eventPluginApp) Plugins() *core.PluginCollection { return a.plugins }

func (a *eventPluginApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	if a.mw != nil {
		return a.mw(q)
	}
	return q
}

func (a *eventPluginApp) Handle(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return cakehttp.NewResponse(), nil
}

// Ports: Core/BasePluginTest::testServerBuildMiddlewareEventIsCalledOnBootstrap
//
// A plugin's Events hook registers listeners before the server dispatches
// Server.buildMiddleware during startup.
func TestServerBuildMiddlewareEventCallsPluginListener(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	plug := &eventPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "BuildHook"}), eventName: "Server.buildMiddleware"}
	if err := plugins.Add(plug); err != nil {
		t.Fatal(err)
	}
	app := &eventPluginApp{plugins: plugins}
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	_ = serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	if !plug.called {
		t.Error("expected plugin Server.buildMiddleware listener to run")
	}
}

// Ports: Core/BasePluginTest::testMiddlewareEventIsCaughtByPluginEventsListener
//
// An event dispatched by application middleware reaches a listener
// attached by a plugin's Events hook.
func TestMiddlewareEventCaughtByPluginListener(t *testing.T) {
	plugins := core.NewPluginCollection(core.NewConfigure())
	plug := &eventPlugin{BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "MwHook"}), eventName: "Test.middlewareEvent"}
	if err := plugins.Add(plug); err != nil {
		t.Fatal(err)
	}
	app := &eventPluginApp{plugins: plugins}
	app.mw = func(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
		return q.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			if err := app.EventManager().Dispatch(req.Context(), event.New("Test.middlewareEvent", app, nil)); err != nil {
				return nil, err
			}
			return next.Handle(req)
		}))
	}
	s := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	_ = serve(t, s, httptest.NewRequest(http.MethodGet, "/", nil))
	if !plug.called {
		t.Error("expected plugin listener to catch Test.middlewareEvent from middleware")
	}
}
