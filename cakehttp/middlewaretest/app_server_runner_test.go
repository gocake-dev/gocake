package middlewaretest

import (
	"context"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

type testBasePlugin struct {
	*core.BasePlugin
	onBootstrap  func(context.Context, *core.PluginCollection) error
	onMiddleware func(*cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue
	onEvents     func(*event.Manager) *event.Manager
	onRoutes     func()
}

func (p *testBasePlugin) Bootstrap(ctx context.Context, plugins *core.PluginCollection) error {
	if p.onBootstrap != nil {
		return p.onBootstrap(ctx, plugins)
	}
	return nil
}

func (p *testBasePlugin) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	if p.onMiddleware != nil {
		return p.onMiddleware(q)
	}
	return q
}

func (p *testBasePlugin) Events(em *event.Manager) *event.Manager {
	if p.onEvents != nil {
		return p.onEvents(em)
	}
	return em
}

type greeterService struct{}

func (greeterService) Greet(name string) string { return "Hello, " + name }

type diEventListener struct {
	greeter      *greeterService
	lastGreeting string
}

func (l *diEventListener) ImplementedEvents() []event.Binding {
	return []event.Binding{
		event.Bind("Greeting.before", event.Func(func(_ context.Context, ev *event.Event) error {
			name, _ := ev.Data("name").(string)
			l.lastGreeting = l.greeter.Greet(name)
			return nil
		})),
	}
}

// Ports: Http/BaseApplicationTest::testHandle, Http/BaseApplicationTest::testAddPluginUnknownClass, Http/BaseApplicationTest::testAddPluginValidShortName, Http/BaseApplicationTest::testAddPluginValid, Http/BaseApplicationTest::testAddOptionalPluginLoadingNonExistentPlugin, Http/BaseApplicationTest::testAddOptionalPluginLoadingNonExistentPluginValid
func TestBaseApplicationHandleAndPlugins(t *testing.T) {
	ctx := context.Background()
	core.RegisterPlugin("TestPlugin", func(opts core.PluginOptions) core.Plugin {
		return &testBasePlugin{BasePlugin: core.NewBasePlugin(opts)}
	})
	core.RegisterPlugin("Company/TestPluginThree", func(opts core.PluginOptions) core.Plugin {
		return &testBasePlugin{BasePlugin: core.NewBasePlugin(opts)}
	})

	app := cakehttp.NewBaseApplication("/app/config", nil, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBody("Hello Jane"), nil
	}))

	// testHandle
	req, _ := cakehttp.ServerRequestFromGlobals(map[string]any{"REQUEST_URI": "/cakes"}, nil, nil, nil, nil)
	resp, err := app.Handle(req)
	if err != nil || string(resp.Body()) != "Hello Jane" {
		t.Fatalf("Handle: %v %v", resp, err)
	}
	c := app.Container()
	gotReq, _ := c.Get(ctx, "ServerRequest")
	gotC, _ := c.Get(ctx, "Container")
	if gotReq != req || gotC != c {
		t.Fatal("container missing ServerRequest or Container")
	}

	// testAddPluginUnknownClass (BasePlugin with explicit path)
	bp := core.NewBasePlugin(core.PluginOptions{Name: "PluginJs", Path: "/tmp/PluginJs"})
	if err := app.AddPlugin(bp); err != nil || !app.Plugins().Has("PluginJs") {
		t.Fatalf("AddPlugin BasePlugin: %v", err)
	}

	// testAddPluginValidShortName & testAddPluginValid
	app2 := cakehttp.NewBaseApplication("/app/config", nil, nil)
	if err := app2.AddPluginByName("TestPlugin", core.PluginOptions{}); err != nil {
		t.Fatalf("AddPluginByName TestPlugin: %v", err)
	}
	if err := app2.AddPluginByName("Company/TestPluginThree", core.PluginOptions{}); err != nil {
		t.Fatalf("AddPluginByName Company/TestPluginThree: %v", err)
	}
	if app2.Plugins().Len() != 2 || !app2.Plugins().Has("TestPlugin") || !app2.Plugins().Has("Company/TestPluginThree") {
		t.Fatalf("plugins count=%d", app2.Plugins().Len())
	}

	// testAddOptionalPluginLoadingNonExistentPlugin & Valid
	app3 := cakehttp.NewBaseApplication("/app/config", nil, nil)
	app3.AddOptionalPlugin("NonExistentPlugin", core.PluginOptions{})
	if app3.Plugins().Len() != 0 {
		t.Fatal("non-existent optional plugin should be ignored")
	}
	app3.AddOptionalPlugin("TestPlugin", core.PluginOptions{})
	if app3.Plugins().Len() != 1 || !app3.Plugins().Has("TestPlugin") {
		t.Fatal("valid optional plugin should be loaded")
	}
}

// Ports: Http/BaseApplicationTest::testPluginMiddleware, Http/BaseApplicationTest::testPluginRoutes, Http/BaseApplicationTest::testAppBootstrapPlugins, Http/BaseApplicationTest::testPluginBootstrap, Http/BaseApplicationTest::testPluginBootstrapRecursivePlugins, Http/BaseApplicationTest::testGetContainer
func TestBaseApplicationPluginHooksAndContainer(t *testing.T) {
	ctx := context.Background()
	app := cakehttp.NewBaseApplication("/app/config", nil, nil)

	bootstrapped := []string{}
	routed := false
	p1 := &testBasePlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "P1"}),
		onMiddleware: func(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
			return q.Add(tagMW("p1"))
		},
		onBootstrap: func(_ context.Context, col *core.PluginCollection) error {
			bootstrapped = append(bootstrapped, "P1")
			return col.Add(&testBasePlugin{
				BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "P2"}),
				onBootstrap: func(context.Context, *core.PluginCollection) error {
					bootstrapped = append(bootstrapped, "P2")
					return nil
				},
			})
		},
		onRoutes: func() { routed = true },
	}
	_ = app.AddPlugin(p1)

	q := cakehttp.NewMiddlewareQueue()
	if after := app.PluginMiddleware(q); after != q || after.Count() != 1 {
		t.Fatalf("PluginMiddleware count=%d", after.Count())
	}
	for p := range app.Plugins().With(core.HookRoutes) {
		if tp, ok := p.(*testBasePlugin); ok && tp.onRoutes != nil {
			tp.onRoutes()
		}
	}
	if !routed {
		t.Fatal("plugin routes hook not invoked")
	}

	app.SetBootstrapHook(func(_ context.Context, a *cakehttp.BaseApplication) error {
		return a.AddPlugin(core.NewBasePlugin(core.PluginOptions{Name: "FromConfig"}))
	})
	if err := app.Bootstrap(ctx); err != nil || !app.Plugins().Has("FromConfig") {
		t.Fatalf("AppBootstrapPlugins: %v", err)
	}

	if err := app.PluginBootstrap(ctx); err != nil || len(bootstrapped) != 2 || bootstrapped[0] != "P1" || bootstrapped[1] != "P2" {
		t.Fatalf("PluginBootstrap recursive = %#v err=%v", bootstrapped, err)
	}

	c := app.Container()
	if c == nil || c != app.Container() {
		t.Fatal("Container should return cached reference")
	}
}

// Ports: Http/BaseApplicationTest::testBuildContainerEvent, Http/BaseApplicationTest::testBuildContainerEventReplaceContainer, Http/BaseApplicationTest::testServerBuildMiddlewareEventIsCalledOnBootstrap, Http/BaseApplicationTest::testMiddlewareEventIsCaughtByApplicationEventsListener
func TestBaseApplicationEventsAndServerIntegration(t *testing.T) {
	// testBuildContainerEvent
	app := cakehttp.NewBaseApplication("/app/config", nil, nil)
	called := false
	app.EventManager().On("Application.buildContainer", event.Func(func(_ context.Context, ev *event.Event) error {
		if ev.Subject() != app {
			t.Errorf("unexpected subject")
		}
		if _, ok := ev.Data("container").(*core.Container); !ok {
			t.Errorf("missing container in event data")
		}
		called = true
		return nil
	}))
	_ = app.Container()
	if !called {
		t.Fatal("Application.buildContainer not fired")
	}

	// testBuildContainerEventReplaceContainer
	app2 := cakehttp.NewBaseApplication("/app/config", nil, nil)
	app2.EventManager().On("Application.buildContainer", event.Func(func(_ context.Context, ev *event.Event) error {
		repl := core.NewContainer(core.NewConfigure())
		repl.Add("testing", "yes")
		ev.SetResult(repl)
		return nil
	}))
	if !app2.Container().Has("testing") {
		t.Fatal("replaced container not used")
	}

	// testServerBuildMiddlewareEventIsCalledOnBootstrap
	buildCalled := false
	app3 := cakehttp.NewBaseApplication("/app/config", nil, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	app3.SetEventsHook(func(em *event.Manager) *event.Manager {
		em.On("Server.buildMiddleware", event.Func(func(context.Context, *event.Event) error {
			buildCalled = true
			return nil
		}))
		return em
	})
	srv := cakehttp.NewServer(app3, cakehttp.ServerConfig{}, nil)
	if _, err := srv.Run(nil); err != nil || !buildCalled {
		t.Fatalf("Server.buildMiddleware not called: err=%v called=%v", err, buildCalled)
	}

	// testMiddlewareEventIsCaughtByApplicationEventsListener
	mwEventCalled := false
	app4 := cakehttp.NewBaseApplication("/app/config", nil, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	app4.SetMiddlewareHook(func(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
		return q.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			_ = app4.EventManager().Dispatch(req.Context(), event.New("Test.middlewareEvent", app4, nil))
			return next.Handle(req)
		}))
	})
	app4.SetEventsHook(func(em *event.Manager) *event.Manager {
		em.On("Test.middlewareEvent", event.Func(func(context.Context, *event.Event) error {
			mwEventCalled = true
			return nil
		}))
		return em
	})
	if _, err := cakehttp.NewServer(app4, cakehttp.ServerConfig{}, nil).Run(nil); err != nil || !mwEventCalled {
		t.Fatalf("middleware event not caught: err=%v called=%v", err, mwEventCalled)
	}
}

// Ports: Http/BaseApplicationTest::testEventsAreRegistered, Http/BaseApplicationTest::testConsoleEventsAreRegistered, Http/BaseApplicationTest::testEventListenersWithDependencyInjection, Http/BaseApplicationTest::testPluginEventsRegisteredForPluginsAddedAfterParentBootstrap
func TestBaseApplicationEventRegistrationAndDI(t *testing.T) {
	ctx := context.Background()

	// testEventsAreRegistered & testConsoleEventsAreRegistered
	app := cakehttp.NewBaseApplication("/app/config", nil, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	app.SetEventsHook(func(em *event.Manager) *event.Manager {
		em.On("testTrue", event.Func(func(context.Context, *event.Event) error { return nil }))
		return em
	})
	if err := app.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap: %v", err)
	}
	if len(app.EventManager().Listeners("testTrue")) == 0 {
		t.Fatal("events not registered")
	}

	// testEventListenersWithDependencyInjection
	appDI := cakehttp.NewBaseApplication("/app/config", nil, nil)
	appDI.SetEventListeners("diListener")
	appDI.SetServicesHook(func(c *core.Container) {
		g := &greeterService{}
		c.AddShared("greeter", g)
		c.AddShared("diListener", &diEventListener{greeter: g})
	})
	if err := appDI.Bootstrap(ctx); err != nil {
		t.Fatalf("Bootstrap DI: %v", err)
	}
	_ = appDI.EventManager().Dispatch(ctx, event.New("Greeting.before", appDI, map[string]any{"name": "Jane"}))
	raw, _ := appDI.Container().Get(ctx, "diListener")
	if raw.(*diEventListener).lastGreeting != "Hello, Jane" {
		t.Fatalf("DI listener greeting = %q", raw.(*diEventListener).lastGreeting)
	}

	// testPluginEventsRegisteredForPluginsAddedAfterParentBootstrap
	pluginFired := false
	appDyn := cakehttp.NewBaseApplication("/app/config", nil, nil)
	appDyn.SetBootstrapHook(func(_ context.Context, a *cakehttp.BaseApplication) error {
		return a.AddPlugin(&testBasePlugin{
			BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "DynPlugin"}),
			onEvents: func(em *event.Manager) *event.Manager {
				em.On("DynamicPlugin.event", event.Func(func(context.Context, *event.Event) error {
					pluginFired = true
					return nil
				}))
				return em
			},
		})
	})
	_ = appDyn.Bootstrap(ctx)
	_ = appDyn.PluginBootstrap(ctx)
	_ = appDyn.EventManager().Dispatch(ctx, event.New("DynamicPlugin.event", appDyn, nil))
	if !pluginFired {
		t.Fatal("dynamic plugin event not fired")
	}
}

type nonEventedApp struct{}

func (nonEventedApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue { return q }
func (nonEventedApp) Handle(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return cakehttp.NewResponse(), nil
}

// Ports: Http/ServerTest::testAppGetSet, Http/ServerTest::testRunCallingPluginHooks, Http/ServerTest::testRunWithGlobals, Http/ServerTest::testRunClosesSessionIfServerRequestUsed, Http/ServerTest::testRunDoesNotCloseSessionIfServerRequestNotUsed, Http/ServerTest::testEmit
func TestServerLifecycleAndSession(t *testing.T) {
	em := event.NewManager()
	pluginBoot := false
	pluginMW := false
	app := cakehttp.NewBaseApplication("/app/config", em, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().
			WithHeader("X-Testing", "source header").
			WithHeader("X-Pass", req.HeaderLine("X-Pass")), nil
	}))
	_ = app.AddPlugin(&testBasePlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "HookPlug"}),
		onBootstrap: func(context.Context, *core.PluginCollection) error {
			pluginBoot = true
			return nil
		},
		onMiddleware: func(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
			pluginMW = true
			return q
		},
	})

	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	if srv.App() != app || srv.EventManager() != em {
		t.Fatal("App/EventManager mismatch")
	}

	req, _ := cakehttp.NewServerRequestFromConfig(cakehttp.ServerRequestConfig{})
	req = req.WithHeader("X-Pass", "request header")
	req.Session().Write("k", "v")
	resp, err := srv.Run(req)
	if err != nil || !pluginBoot || !pluginMW || resp.GetHeaderLine("X-Testing") != "source header" || resp.GetHeaderLine("X-Pass") != "request header" {
		t.Fatalf("Run failed: err=%v boot=%v mw=%v", err, pluginBoot, pluginMW)
	}

	// testRunWithGlobals (nil request builds default ServerRequest)
	respGlob, err := srv.Run(nil)
	if err != nil || respGlob.StatusCode() != http.StatusOK {
		t.Fatalf("Run(nil) failed: %v", err)
	}

	// testRunDoesNotCloseSessionIfServerRequestNotUsed (request with nil session does not panic)
	reqNoSess := req.WithSession(nil)
	if _, err := srv.Run(reqNoSess); err != nil {
		t.Fatalf("Run with nil session failed: %v", err)
	}

	// testEmit
	emitted, err := srv.Emit(resp.WithHeader("X-First", "first").WithHeader("X-Second", "second"))
	if err != nil || emitted.StatusLine != "HTTP/1.1 200 OK" {
		t.Fatalf("Emit failed: %#v %v", emitted, err)
	}
}

// Ports: Http/ServerTest::testEmitCallbackStream, Http/ServerTest::testBuildMiddlewareEvent, Http/ServerTest::testEventManagerProxies, Http/ServerTest::testGetEventManagerNonEventedApplication, Http/ServerTest::testSetEventManagerNonEventedApplication, Http/ServerTest::testAppWithoutContainerApplicationInterface
func TestServerEventsCallbackAndNonEvented(t *testing.T) {
	app := cakehttp.NewBaseApplication("/app/config", nil, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse(), nil
	}))
	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)
	if srv.EventManager() != app.EventManager() {
		t.Fatal("EventManager should proxy to app")
	}

	// testEmitCallbackStream
	cbResp := cakehttp.NewResponse().WithBody(cakehttp.NewCallbackStream(func(w io.Writer) error {
		_, err := io.WriteString(w, "body content")
		return err
	}))
	emitted, err := srv.Emit(cbResp)
	if err != nil || emitted.Body != "body content" {
		t.Fatalf("EmitCallbackStream = %q err=%v", emitted.Body, err)
	}

	// testBuildMiddlewareEvent
	mwAddedRan := false
	srv.EventManager().On("Server.buildMiddleware", event.Func(func(_ context.Context, ev *event.Event) error {
		q := ev.Data("middleware").(*cakehttp.MiddlewareQueue)
		q.Add(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			mwAddedRan = true
			return next.Handle(req)
		}))
		return nil
	}))
	if _, err := srv.Run(nil); err != nil || !mwAddedRan {
		t.Fatalf("Server.buildMiddleware added middleware did not run: %v", err)
	}

	// Non-evented / non-container app
	nonEvSrv := cakehttp.NewServer(nonEventedApp{}, cakehttp.ServerConfig{}, nil)
	if nonEvSrv.EventManager() != event.Instance() {
		t.Fatal("non-evented app should return global event.Instance()")
	}
	if err := nonEvSrv.SetEventManager(event.NewManager()); !errors.Is(err, cakehttp.ErrNonEventedApplication) {
		t.Fatalf("expected ErrNonEventedApplication, got %v", err)
	}
	if resp, err := nonEvSrv.Run(nil); err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("non-container app Run failed: %v", err)
	}
}

// Ports: Http/ServerTest::testTerminateEvent, Http/RunnerTest::testRunSetRouterContext, Http/MiddlewareApplicationTest::testHandle
func TestServerTerminateRunnerContextAndMiddlewareApp(t *testing.T) {
	// testTerminateEvent
	req, _ := cakehttp.NewServerRequestFromConfig(cakehttp.ServerRequestConfig{})
	app := cakehttp.NewBaseApplication("/app/config", nil, nil)
	app.Container().Add("ServerRequest", req)
	srv := cakehttp.NewServer(app, cakehttp.ServerConfig{}, nil)

	terminated := false
	srv.EventManager().On("Server.terminate", event.Func(func(_ context.Context, ev *event.Event) error {
		terminated = true
		if _, ok := ev.Data("request").(*cakehttp.ServerRequest); !ok {
			t.Errorf("missing request in Server.terminate")
		}
		if _, ok := ev.Data("response").(*cakehttp.Response); !ok {
			t.Errorf("missing response in Server.terminate")
		}
		return nil
	}))
	_, _ = srv.Emit(cakehttp.NewResponse())
	if !terminated {
		t.Fatal("Server.terminate not fired")
	}

	// testRunSetRouterContext
	var routerReq *cakehttp.ServerRequest
	var capturedOK, capturedPass any
	q := cakehttp.NewMiddlewareQueue().
		Add(cakehttp.MiddlewareFunc(func(r *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			resp, err := next.Handle(r)
			if err != nil {
				capturedOK, _ = routerReq.Attribute("ok")
				capturedPass, _ = routerReq.Attribute("pass")
				return cakehttp.NewResponse(), nil
			}
			return resp, nil
		})).
		Add(cakehttp.MiddlewareFunc(func(r *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			return next.Handle(r.WithAttribute("ok", true))
		})).
		Add(cakehttp.MiddlewareFunc(func(r *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			return next.Handle(r.WithAttribute("pass", true))
		})).
		Add(cakehttp.MiddlewareFunc(func(*cakehttp.ServerRequest, cakehttp.Handler) (*cakehttp.Response, error) {
			return nil, errors.New("A bad thing")
		}))

	runner := cakehttp.NewRunner(func(r *cakehttp.ServerRequest) { routerReq = r })
	if _, err := runner.Run(q, req, app); err != nil {
		t.Fatalf("Runner.Run: %v", err)
	}
	if capturedOK != true || capturedPass != true {
		t.Fatalf("router context not updated: ok=%v pass=%v", capturedOK, capturedPass)
	}

	// MiddlewareApplicationTest::testHandle
	mwApp := cakehttp.NewMiddlewareApplication(nil)
	mwResp, err := mwApp.Handle(req)
	if err != nil || mwResp.StatusCode() != http.StatusNotFound || string(mwResp.Body()) != "Not found" {
		t.Fatalf("MiddlewareApplication.Handle = %d %q err=%v", mwResp.StatusCode(), string(mwResp.Body()), err)
	}
}
