package controller_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// Ports: Controller/ControllerTest::testName, Controller/ControllerTest::testPlugin, Controller/ControllerTest::testRequest, Controller/ControllerTest::testResponse
// BaseController getters and setters manage controller name, plugin, request (updating plugin from route params), and response.
func TestControllerGettersSetters(t *testing.T) {
	c := &PostsController{}
	if err := controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts"); err != nil {
		t.Fatal(err)
	}

	if c.Name() != "Posts" {
		t.Errorf("Name() = %q, want Posts", c.Name())
	}
	c.SetName("Articles")
	if c.Name() != "Articles" {
		t.Errorf("after SetName: %q, want Articles", c.Name())
	}

	if c.Plugin() != "" {
		t.Errorf("Plugin() = %q, want empty", c.Plugin())
	}
	c.SetPlugin("Articles")
	if c.Plugin() != "Articles" {
		t.Errorf("after SetPlugin: %q, want Articles", c.Plugin())
	}

	req := request(routing.Params{Plugin: "Posts", Pass: []string{"foo", "bar"}})
	c.SetRequest(req)
	if c.Request() != req || c.Plugin() != "Posts" {
		t.Errorf("SetRequest did not update request/plugin: plugin=%q", c.Plugin())
	}
	if p, ok := routing.RequestParams(c.Request()); !ok || !slices.Equal(p.Pass, []string{"foo", "bar"}) {
		t.Errorf("request pass = %v", p)
	}

	if c.Response() == nil {
		t.Fatal("initial Response() is nil")
	}
	resp := cakehttp.NewResponse().SetBody("custom")
	c.SetResponse(resp)
	if c.Response() != resp {
		t.Error("SetResponse did not replace response")
	}
}

// Ports: Controller/ControllerTest::testBeforeRenderCallbackChangingViewClass, Controller/ControllerTest::testBeforeRenderEventCancelsRender, Controller/ControllerTest::testBeforeRenderTemplateAndLayout, Controller/ControllerTest::testBeforeRenderViewVariables
// Controller.beforeRender listeners can switch the view class, cancel rendering, inspect/modify template and layout, and set view variables.
func TestControllerBeforeRenderEvents(t *testing.T) {
	ctx := context.Background()

	// Change view class to JSON in beforeRender
	t.Run("change view class", func(t *testing.T) {
		c := &PostsController{}
		_ = controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts")
		c.EventManager().On("Controller.beforeRender", event.Func(func(_ context.Context, e *event.Event) error {
			e.Subject().(*PostsController).ViewBuilder().SetClass(view.JSONView)
			return nil
		}))
		c.Set("test", "value")
		c.ViewBuilder().SetOption("serialize", []string{"test"})
		if err := c.Render(ctx, "index"); err != nil {
			t.Fatal(err)
		}
		if got := string(c.Response().Body()); got != `{"test":"value"}` {
			t.Errorf("body = %q, want {\"test\":\"value\"}", got)
		}
	})

	// Cancel render by stopping beforeRender event
	t.Run("cancel render", func(t *testing.T) {
		c := &PostsController{}
		_ = controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts")
		c.EventManager().On("Controller.beforeRender", event.Func(func(_ context.Context, e *event.Event) error {
			e.StopPropagation()
			return nil
		}))
		// No templates set; would fail with view.ErrNoTemplates if rendering were not cancelled.
		if err := c.Render(ctx, "index"); err != nil {
			t.Fatalf("cancelled render errored: %v", err)
		}
		if c.Response() == nil {
			t.Fatal("expected non-nil response")
		}
	})

	// Template and layout passed to RenderWithLayout are visible and modifiable in beforeRender
	t.Run("template and layout", func(t *testing.T) {
		c := &PostsController{}
		_ = controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts")
		c.SetTemplates(templates())
		c.EventManager().On("Controller.beforeRender", event.Func(func(_ context.Context, e *event.Event) error {
			vb := e.Subject().(*PostsController).ViewBuilder()
			if vb.Template() != "/element/test_element" {
				t.Errorf("template in beforeRender = %q", vb.Template())
			}
			if vb.Layout() != "default" {
				t.Errorf("layout in beforeRender = %q", vb.Layout())
			}
			vb.SetTemplatePath("Posts").SetTemplate("index")
			return nil
		}))
		if err := c.RenderWithLayout(ctx, "/element/test_element", "default"); err != nil {
			t.Fatal(err)
		}
		if body := string(c.Response().Body()); !strings.Contains(body, "posts index") {
			t.Errorf("body = %q, want 'posts index'", body)
		}
	})

	// View variables set in beforeRender appear on CreateView
	t.Run("view variables", func(t *testing.T) {
		c := &PostsController{}
		_ = controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts")
		c.EventManager().On("Controller.beforeRender", event.Func(func(_ context.Context, e *event.Event) error {
			e.Subject().(*PostsController).Set("testVariable", "test")
			return nil
		}))
		if _, err := c.DispatchEvent(ctx, "Controller.beforeRender", nil, c); err != nil {
			t.Fatal(err)
		}
		v := c.CreateView()
		if val, ok := v.Var("testVariable"); !ok || val != "test" {
			t.Errorf("testVariable = %v (%v), want test", val, ok)
		}
	})
}

// Ports: Controller/ControllerTest::testRedirectBeforeRedirectModifyingUrl, Controller/ControllerTest::testRedirectBeforeRedirectModifyingStatusCode, Controller/ControllerTest::testRedirectBeforeRedirectListenerReturnResponse
// Controller.beforeRedirect listeners can override the redirect Location, change the status code, or replace the entire response.
func TestControllerBeforeRedirectEvents(t *testing.T) {
	t.Run("modify url", func(t *testing.T) {
		c := &PostsController{}
		_ = controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts")
		c.EventManager().On("Controller.beforeRedirect", event.Func(func(_ context.Context, e *event.Event) error {
			resp := e.Data("response").(*cakehttp.Response)
			resp.SetLocation("https://book.cakephp.org")
			return nil
		}))
		if err := c.Redirect("http://cakephp.org", 301); err != nil {
			t.Fatal(err)
		}
		if got := c.Response().Header().Get("Location"); got != "https://book.cakephp.org" {
			t.Errorf("Location = %q, want https://book.cakephp.org", got)
		}
		if got := c.Response().StatusCode(); got != 301 {
			t.Errorf("status = %d, want 301", got)
		}
	})

	t.Run("modify status", func(t *testing.T) {
		c := &PostsController{}
		_ = controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts")
		c.EventManager().On("Controller.beforeRedirect", event.Func(func(_ context.Context, e *event.Event) error {
			resp := e.Data("response").(*cakehttp.Response)
			resp.SetStatus(302)
			return nil
		}))
		if err := c.Redirect("http://cakephp.org", 301); err != nil {
			t.Fatal(err)
		}
		if got := c.Response().Header().Get("Location"); got != "http://cakephp.org" {
			t.Errorf("Location = %q", got)
		}
		if got := c.Response().StatusCode(); got != 302 {
			t.Errorf("status = %d, want 302", got)
		}
	})

	t.Run("return replacement response", func(t *testing.T) {
		c := &PostsController{}
		_ = controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts")
		replacement := cakehttp.NewResponse().SetBody("replaced")
		c.EventManager().On("Controller.beforeRedirect", event.Func(func(_ context.Context, e *event.Event) error {
			e.SetResult(replacement)
			return nil
		}))
		if err := c.Redirect("http://cakephp.org"); err != nil {
			t.Fatal(err)
		}
		if c.Response() != replacement {
			t.Errorf("response was not replaced by listener result")
		}
	})
}

// Ports: Controller/ControllerTest::testReferer, Controller/ControllerTest::testRefererSlash
// Referer returns a host-stripped local path when on the same base URL, respects local=false for full URLs, and avoids doubling the mount base path.
func TestControllerReferer(t *testing.T) {
	if err := routing.SetFullBaseURL("http://localhost"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = routing.SetFullBaseURL("") })

	makeReq := func(ref string) *cakehttp.ServerRequest {
		hr := httptest.NewRequest(http.MethodGet, "/", nil)
		if ref != "" {
			hr.Header.Set("Referer", ref)
		}
		return cakehttp.NewServerRequest(hr)
	}

	c := &PostsController{}
	c.SetRequest(makeReq("http://localhost/posts/index"))
	if got := c.Referer(""); got != "/posts/index" {
		t.Errorf("local referer = %q, want /posts/index", got)
	}
	if got := c.Referer("/posts/index", true); got != "/posts/index" {
		t.Errorf("local referer with default = %q, want /posts/index", got)
	}
	if got := c.Referer("", false); got != "http://localhost/posts/index" {
		t.Errorf("non-local referer = %q, want http://localhost/posts/index", got)
	}

	cNoRef := &PostsController{}
	cNoRef.SetRequest(makeReq(""))
	if got := cNoRef.Referer("/", false); got != "http://localhost/" {
		t.Errorf("default non-local referer = %q, want http://localhost/", got)
	}

	// testRefererSlash: base attribute must not be doubled
	cBase := &PostsController{}
	cBase.SetRequest(makeReq("").WithAttribute(routing.BaseAttribute, "/base"))
	if got := cBase.Referer("/", true); got != "/" {
		t.Errorf("referer('/') with base = %q, want /", got)
	}
	if got := cBase.Referer("/some/path", true); got != "/some/path" {
		t.Errorf("referer('/some/path') with base = %q, want /some/path", got)
	}
	if got := cBase.Referer("/base/some/path", true); got != "/some/path" {
		t.Errorf("referer('/base/some/path') with base = %q, want /some/path", got)
	}
}

type abortingController struct {
	controller.BaseController
	actionCalled bool
}

func (c *abortingController) Index(_ context.Context) error {
	c.actionCalled = true
	c.DisableAutoRender()
	c.Response().SetBody("Hello Jane")
	return nil
}

func (c *abortingController) StartupProcess(ctx context.Context) (*cakehttp.Response, error) {
	if resp, err := c.BaseController.StartupProcess(ctx); err != nil || resp != nil {
		return resp, err
	}
	if p, ok := routing.RequestParams(c.Request()); ok && p.Named["stop"] == "startup" {
		return c.Response().SetBody("startup stop"), nil
	}
	return nil, nil
}

func (c *abortingController) ShutdownProcess(ctx context.Context) (*cakehttp.Response, error) {
	if resp, err := c.BaseController.ShutdownProcess(ctx); err != nil || resp != nil {
		return resp, err
	}
	if p, ok := routing.RequestParams(c.Request()); ok && p.Named["stop"] == "shutdown" {
		return c.Response().SetBody("shutdown stop"), nil
	}
	return nil, nil
}

// Ports: Controller/ControllerTest::testStartupProcess, Controller/ControllerTest::testShutdownProcess, Controller/ControllerFactoryTest::testStartupProcessAbort, Controller/ControllerFactoryTest::testShutdownProcessResponse
// StartupProcess dispatches Controller.initialize and Controller.startup (aborting before the action if a response is returned) and ShutdownProcess dispatches Controller.shutdown (able to replace the response).
func TestControllerStartupAndShutdownProcess(t *testing.T) {
	ctx := context.Background()

	// Verify exact events dispatched by StartupProcess and ShutdownProcess
	c := &PostsController{}
	em := event.NewManager()
	list := event.NewList()
	em.SetEventList(list)
	c.SetEventManager(em)
	if _, err := c.StartupProcess(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ShutdownProcess(ctx); err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, ev := range list.Events() {
		names = append(names, ev.Name())
	}
	if !slices.Equal(names, []string{"Controller.initialize", "Controller.startup", "Controller.shutdown"}) {
		t.Errorf("dispatched events = %v, want [Controller.initialize Controller.startup Controller.shutdown]", names)
	}

	// StartupProcessAbort via Invoke
	ac := &abortingController{}
	f := controller.NewFactory().Register("Cakes", func() controller.Controller { return ac })
	resp, err := f.Handle(request(routing.Params{
		Controller: "Cakes",
		Action:     "index",
		Named:      map[string]string{"stop": "startup"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.Body()) != "startup stop" || ac.actionCalled {
		t.Errorf("startup abort: body=%q, actionCalled=%v", resp.Body(), ac.actionCalled)
	}

	// ShutdownProcessResponse via Invoke
	ac2 := &abortingController{}
	f2 := controller.NewFactory().Register("Cakes", func() controller.Controller { return ac2 })
	resp, err = f2.Handle(request(routing.Params{
		Controller: "Cakes",
		Action:     "index",
		Named:      map[string]string{"stop": "shutdown"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if string(resp.Body()) != "shutdown stop" || !ac2.actionCalled {
		t.Errorf("shutdown response: body=%q, actionCalled=%v", resp.Body(), ac2.actionCalled)
	}
}

type middlewareController struct {
	controller.BaseController
}

func (c *middlewareController) Initialize() error {
	c.Middleware(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		return next.Handle(req.WithAttribute("for-all", true))
	}))
	c.Middleware(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		return next.Handle(req.WithAttribute("index-only", true))
	}), controller.MiddlewareOnly("index"))
	c.Middleware(cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		return next.Handle(req.WithAttribute("all-except-index", true))
	}), controller.MiddlewareExcept("index"))
	return nil
}

func (c *middlewareController) Index(_ context.Context) error {
	c.DisableAutoRender()
	return nil
}

func (c *middlewareController) Get(_ context.Context) error {
	c.DisableAutoRender()
	return nil
}

// Ports: Controller/ControllerFactoryTest::testMiddleware
// Controller-level middleware runs before actions respecting MiddlewareOnly and MiddlewareExcept action filters.
func TestControllerMiddleware(t *testing.T) {
	f := controller.NewFactory().Register("Posts", func() controller.Controller { return &middlewareController{} })

	ctrl, err := f.Create(request(routing.Params{Controller: "Posts", Action: "index"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Invoke(context.Background(), ctrl); err != nil {
		t.Fatal(err)
	}
	req := ctrl.(*middlewareController).Request()
	if v, _ := req.Attribute("for-all"); v != true {
		t.Errorf("index for-all = %v, want true", v)
	}
	if v, _ := req.Attribute("index-only"); v != true {
		t.Errorf("index index-only = %v, want true", v)
	}
	if v, ok := req.Attribute("all-except-index"); ok || v != nil {
		t.Errorf("index all-except-index = %v, want absent", v)
	}

	ctrl2, err := f.Create(request(routing.Params{Controller: "Posts", Action: "get"}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := controller.Invoke(context.Background(), ctrl2); err != nil {
		t.Fatal(err)
	}
	req2 := ctrl2.(*middlewareController).Request()
	if v, _ := req2.Attribute("for-all"); v != true {
		t.Errorf("get for-all = %v, want true", v)
	}
	if v, ok := req2.Attribute("index-only"); ok || v != nil {
		t.Errorf("get index-only = %v, want absent", v)
	}
	if v, _ := req2.Attribute("all-except-index"); v != true {
		t.Errorf("get all-except-index = %v, want true", v)
	}
}

// Ports: Controller/ControllerTest::testComponents, Controller/ControllerTest::testConstructClassesWithComponents, Controller/ControllerTest::testLoadComponent, Controller/ControllerTest::testLoadComponentDuplicate
// Controllers lazily create a single ComponentRegistry, load built-in and plugin components, and reject duplicate loads with conflicting config.
func TestControllerComponents(t *testing.T) {
	c := &PostsController{}
	_ = controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Posts")

	reg := c.Components()
	if reg == nil || c.Components() != reg {
		t.Fatal("Components() did not return stable ComponentRegistry")
	}

	// Plugin component
	reg.Register("TestPlugin.Other", newOtherPluginComponent)
	other, err := c.LoadComponent("TestPlugin.Other", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := other.(*otherPluginComponent); !ok {
		t.Fatalf("Other = %T, want *otherPluginComponent", other)
	}

	// Built-in FormProtection
	fp, err := c.LoadComponent("FormProtection", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := fp.(*controller.FormProtectionComponent); !ok || !reg.Has("FormProtection") {
		t.Fatalf("FormProtection = %T, has=%v", fp, reg.Has("FormProtection"))
	}

	// Duplicate with empty config succeeds; differing config errors
	if again, err := c.LoadComponent("FormProtection", nil); err != nil || again != fp {
		t.Fatalf("repeat LoadComponent(FormProtection) = %v, %v", again, err)
	}
	if _, err := c.LoadComponent("FormProtection", map[string]any{"bad": "settings"}); err == nil || !strings.Contains(err.Error(), "The `FormProtection` alias has already been loaded") {
		t.Errorf("duplicate differing config err = %v", err)
	}
}

type stubRepo struct {
	alias string
}

func (r *stubRepo) Alias() string        { return r.alias }
func (r *stubRepo) HasField(string) bool { return true }

func newMapLocator(repos map[string]datasource.Repository) datasource.Locator {
	loc := datasource.NewRepositoryLocator[struct{}](func(string, struct{}) (datasource.Repository, error) {
		return nil, nil
	})
	for alias, repo := range repos {
		loc.Set(alias, repo)
	}
	return loc
}

// Ports: Controller/ControllerTest::testAutoLoadModelUsingDefaultTable, Controller/ControllerTest::testGetTable, Controller/ControllerTest::testGetTableInPlugins, Controller/ControllerTest::testConstructSetDefaultTable
// BaseController embeds datasource.ModelAware and sets its default model class from plugin and controller name so FetchModel resolves default, explicit, and plugin repositories.
func TestControllerModelAwareAndTables(t *testing.T) {
	articlesRepo := &stubRepo{alias: "Articles"}
	postsRepo := &stubRepo{alias: "Posts"}
	pluginCommentsRepo := &stubRepo{alias: "TestPluginComments"}
	commentsRepo := &stubRepo{alias: "Comments"}

	loc := newMapLocator(map[string]datasource.Repository{
		"Articles":                      articlesRepo,
		"Posts":                         postsRepo,
		"TestPlugin.TestPluginComments": pluginCommentsRepo,
		"TestPlugin.Comments":           commentsRepo,
	})

	// Explicit FetchModel("Articles", "")
	c := &PostsController{}
	c.ModelFactory(datasource.DefaultModelType, loc)
	got, err := c.FetchModel("Articles", "")
	if err != nil || got != articlesRepo {
		t.Errorf("FetchModel(Articles) = %v, %v", got, err)
	}

	// Default model class explicitly set before InitController (??= keeps it)
	cDefault := &PostsController{}
	cDefault.ModelFactory(datasource.DefaultModelType, loc)
	cDefault.SetDefaultModelClass("Posts")
	_ = controller.InitController(cDefault, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/", nil)), "Other")
	got, err = cDefault.FetchModel("", "")
	if err != nil || got != postsRepo {
		t.Errorf("default model class FetchModel = %v, %v", got, err)
	}

	// Plugin repository fetch
	cPlug := &PostsController{}
	cPlug.ModelFactory(datasource.DefaultModelType, loc)
	cPlug.SetPlugin("TestPlugin")
	got, err = cPlug.FetchModel("TestPlugin.TestPluginComments", "")
	if err != nil || got != pluginCommentsRepo {
		t.Errorf("plugin FetchModel = %v, %v", got, err)
	}

	// Factory sets default model class for plain, prefixed, and plugin controllers
	f := controller.NewFactory().
		Register("Posts", func() controller.Controller {
			pc := &PostsController{}
			pc.ModelFactory(datasource.DefaultModelType, loc)
			return pc
		}).
		Register("Admin/Posts", func() controller.Controller {
			pc := &PostsController{}
			pc.ModelFactory(datasource.DefaultModelType, loc)
			return pc
		}).
		Register("TestPlugin.Admin/Comments", func() controller.Controller {
			pc := &PostsController{}
			pc.ModelFactory(datasource.DefaultModelType, loc)
			return pc
		})

	for _, tc := range []struct {
		params routing.Params
		want   datasource.Repository
	}{
		{routing.Params{Controller: "Posts", Action: "index"}, postsRepo},
		{routing.Params{Prefix: "Admin", Controller: "Posts", Action: "index"}, postsRepo},
		{routing.Params{Plugin: "TestPlugin", Prefix: "Admin", Controller: "Comments", Action: "index"}, commentsRepo},
	} {
		ctrl, err := f.Create(request(tc.params))
		if err != nil {
			t.Fatal(err)
		}
		got, err := ctrl.(*PostsController).FetchModel("", "")
		if err != nil || got != tc.want {
			t.Errorf("params %+v: FetchModel = %v, %v; want %v", tc.params, got, err, tc.want)
		}
	}
}

type findablePostsTable struct {
	postsTable
}

func (findablePostsTable) Find() *postsQuery { return &postsQuery{} }

// Ports: Controller/ControllerTest::testPaginateUsesModelClass
// PaginateModel uses the controller's default model class when no explicit alias is passed, and PaginateSimple omits pageCount.
func TestControllerPaginateUsesModelClass(t *testing.T) {
	ctx := context.Background()
	c := &PostsController{}
	c.ModelFactory(datasource.DefaultModelType, newMapLocator(map[string]datasource.Repository{"Posts": findablePostsTable{}}))
	if err := controller.InitController(c, cakehttp.NewServerRequest(httptest.NewRequest(http.MethodGet, "/posts/index", nil)), "Posts"); err != nil {
		t.Fatal(err)
	}

	res, err := controller.PaginateModel[string, *postsQuery](ctx, c, "", paging.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Count() != 3 || res.CurrentPage() != 1 {
		t.Errorf("PaginateModel = count:%d page:%d", res.Count(), res.CurrentPage())
	}

	simple, err := controller.PaginateSimple[string, *postsQuery](ctx, c, findablePostsTable{}.Find(), paging.Settings{})
	if err != nil {
		t.Fatal(err)
	}
	if simple.PageCount() != 0 {
		t.Errorf("SimplePaginator PageCount = %v, want 0", simple.PageCount())
	}
}

// Ports: Controller/ControllerTest::testRenderViewClassesContentNegotiationMatchAllType
// When a TypeMatchAll view class like NegotiationRequiredView is added and Accept matches no specific class, it runs and sets HTTP 406 with an empty body.
func TestRenderViewClassesMatchAllNegotiationRequired(t *testing.T) {
	resp, err := contentTypesRender(t, "text/html", routing.Params{Action: "all"}, func(c *ContentTypesController) {
		c.AddViewClasses(controller.NegotiationRequiredView)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Header().Get("Content-Type"); got != "text/html; charset=UTF-8" {
		t.Errorf("Content-Type = %q, want text/html; charset=UTF-8", got)
	}
	if len(resp.Body()) != 0 {
		t.Errorf("body = %q, want empty", resp.Body())
	}
	if got := resp.StatusCode(); got != http.StatusNotAcceptable {
		t.Errorf("status = %d, want 406", got)
	}
}

type visibilityController struct {
	controller.BaseController
}

func (c *visibilityController) privateM(_ context.Context) error { return nil }

func (c *visibilityController) Returner(_ context.Context) error {
	c.DisableAutoRender()
	c.SetResponse(cakehttp.NewResponse().SetBody("I am from the controller."))
	return nil
}

// Ports: Controller/ControllerTest::testGetActionPrivate, Controller/ControllerTest::testInvokeActionReturnValue
// Unexported controller methods cannot be invoked as URL actions, while actions that set their own response return that response directly.
func TestControllerActionVisibilityAndReturn(t *testing.T) {
	c := &visibilityController{}
	_ = c.privateM(context.Background()) // keep unexported method referenced for static analysis
	_ = controller.InitController(c, request(routing.Params{Controller: "Test", Action: "privateM"}), "Test")

	_, err := controller.GetAction(c, "privateM")
	var missing *controller.MissingActionError
	if !errors.As(err, &missing) || err.Error() != "Action `TestController::privateM()` could not be found, or is not accessible." {
		t.Errorf("unexported method err = %v", err)
	}

	c2 := &visibilityController{}
	_ = controller.InitController(c2, request(routing.Params{Controller: "Test", Action: "returner"}), "Test")
	resp, err := controller.Invoke(context.Background(), c2)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(resp.Body()); got != "I am from the controller." {
		t.Errorf("body = %q, want 'I am from the controller.'", got)
	}
}

// Ports: Controller/ControllerFactoryTest::testGetControllerClassNoControllerName, Controller/ControllerFactoryTest::testInvokeInjectPassedParametersSpread
// ControllerName resolves vendored plugin names cleanly, and variadic actions receive all passed URL arguments in order.
func TestFactoryNameAndSpread(t *testing.T) {
	name, ok := controller.ControllerName(&routing.Params{
		Plugin:     "Company/TestPluginThree",
		Controller: "Ovens",
		Action:     "index",
	})
	if !ok || name != "Company/TestPluginThree.Ovens" {
		t.Errorf("ControllerName = %q, %v; want Company/TestPluginThree.Ovens", name, ok)
	}

	resp, err := newFactory().Handle(request(routing.Params{
		Controller: "Dependencies",
		Action:     "variadic",
		Pass:       []string{"one", "two"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	if body := strings.TrimSpace(string(resp.Body())); body != `{"args":["one","two"]}` {
		t.Errorf("spread body = %s, want {\"args\":[\"one\",\"two\"]}", body)
	}
}

// ErrorController advertises JSONView for content negotiation and maps
// template paths to "Error" (preserving routing prefixes for error400/error500).
func TestErrorController(t *testing.T) {
	ctx := context.Background()
	tmpl := view.NewTemplates(fstest.MapFS{
		"layout/default.html":       {Data: []byte(`{{fetch "content"}}`)},
		"Error/error400.html":       {Data: []byte(`plain 400`)},
		"Admin/Error/error400.html": {Data: []byte(`admin 400`)},
		"Error/missing_action.html": {Data: []byte(`missing action`)},
	}, false)

	// Unprefixed error400
	ec := controller.NewErrorController(request(routing.Params{Controller: "Error", Action: "error400"}), tmpl)
	if !reflect.DeepEqual(ec.ViewClasses(), []view.Class{view.JSONView}) {
		t.Errorf("ViewClasses = %v, want [JSONView]", ec.ViewClasses())
	}
	if err := ec.Render(ctx, "error400"); err != nil {
		t.Fatal(err)
	}
	if got := string(ec.Response().Body()); got != "plain 400" {
		t.Errorf("unprefixed body = %q, want 'plain 400'", got)
	}

	// Prefixed error400 uses Admin/Error
	ecAdmin := controller.NewErrorController(request(routing.Params{Prefix: "Admin", Controller: "Posts", Action: "index"}), tmpl)
	if err := ecAdmin.Render(ctx, "error400"); err != nil {
		t.Fatal(err)
	}
	if got := string(ecAdmin.Response().Body()); got != "admin 400" {
		t.Errorf("prefixed error400 body = %q, want 'admin 400'", got)
	}
	if ecAdmin.ViewBuilder().TemplatePath() != "Admin/Error" {
		t.Errorf("TemplatePath = %q, want Admin/Error", ecAdmin.ViewBuilder().TemplatePath())
	}

	// Prefixed non-error400/500 template stays under Error
	ecOther := controller.NewErrorController(request(routing.Params{Prefix: "Admin", Controller: "Posts", Action: "index"}), tmpl)
	if err := ecOther.Render(ctx, "missing_action"); err != nil {
		t.Fatal(err)
	}
	if got := string(ecOther.Response().Body()); got != "missing action" {
		t.Errorf("prefixed missing_action body = %q, want 'missing action'", got)
	}
	if ecOther.ViewBuilder().TemplatePath() != "Error" {
		t.Errorf("TemplatePath = %q, want Error", ecOther.ViewBuilder().TemplatePath())
	}
}
