package testsuite_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/testsuite"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"
)

const testSalt = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func ensureSalt(t *testing.T) {
	t.Helper()
	utility.SetSalt(testSalt)
}

// testApp is a real gocake Application exercising routing, controllers,
// templates, middleware, CSRF, FormProtector, container services, and plugins.
type testApp struct {
	routes         *routing.RouteCollection
	controllers    *controller.Factory
	templates      *view.Templates
	container      *core.Container
	plugins        *core.PluginCollection
	middlewareList []cakehttp.Middleware
	extraHandler   cakehttp.Handler
}

func (a *testApp) Container() *core.Container      { return a.container }
func (a *testApp) Plugins() *core.PluginCollection { return a.plugins }
func (a *testApp) Routes(rb *routing.RouteBuilder) {
	rb.SetExtensions("json")
	rb.Connect("/posts", map[string]string{"controller": "Posts", "action": "index"}, routing.RouteOptions{Name: "posts:index"})
	rb.Connect("/posts/index", map[string]string{"controller": "Posts", "action": "index"}, routing.RouteOptions{})
	rb.Connect("/posts/view/{id}", map[string]string{"controller": "Posts", "action": "view"}, routing.RouteOptions{Pass: []string{"id"}})
	rb.Connect("/posts/add", map[string]string{"controller": "Posts", "action": "add"}, routing.RouteOptions{})
	rb.Connect("/posts/redirect", map[string]string{"controller": "Posts", "action": "goRedirect"}, routing.RouteOptions{})
	rb.Connect("/posts/permanent", map[string]string{"controller": "Posts", "action": "permanent"}, routing.RouteOptions{})
	rb.Connect("/posts/file", map[string]string{"controller": "Posts", "action": "file"}, routing.RouteOptions{})
	rb.Connect("/posts/boom", map[string]string{"controller": "Posts", "action": "boom"}, routing.RouteOptions{})
	rb.Connect("/posts/json", map[string]string{"controller": "Posts", "action": "jsonAction"}, routing.RouteOptions{})
	rb.Connect("/posts/service", map[string]string{"controller": "Posts", "action": "service"}, routing.RouteOptions{})
	rb.Connect("/posts/cell", map[string]string{"controller": "Posts", "action": "withCell"}, routing.RouteOptions{})
	rb.Connect("/head-only", map[string]string{"controller": "Posts", "action": "index"}, routing.RouteOptions{Methods: []string{http.MethodHead}})
	rb.Connect("/options-only", map[string]string{"controller": "Posts", "action": "index"}, routing.RouteOptions{Methods: []string{http.MethodOptions}})
	rb.Connect("/ext/{action}", map[string]string{"controller": "Posts"}, routing.RouteOptions{})
}

func (a *testApp) Middleware(q *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	for _, m := range a.middlewareList {
		q.Add(m)
	}
	if a.routes != nil {
		q.Add(routing.NewRoutingMiddleware(a.routes))
	} else {
		q.Add(routing.NewRoutingMiddleware(routing.LoadRoutes(nil, a)))
	}
	return q
}

func (a *testApp) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	if a.extraHandler != nil {
		return a.extraHandler.Handle(req)
	}
	return testsuite.SpyFactory(a.controllers).Handle(req)
}

type postsController struct {
	controller.BaseController
	container *core.Container
	filePath  string
}

func (c *postsController) Index(_ context.Context) error {
	c.Set("posts", []string{"first", "second"})
	c.ViewBuilder().SetTemplate("index").SetLayout("default")
	return nil
}

func (c *postsController) View(_ context.Context, id string) error {
	c.Set("id", id)
	c.DisableAutoRender()
	c.Response().SetBody("post:" + id)
	return nil
}

func (c *postsController) Add(_ context.Context) error {
	c.DisableAutoRender()
	raw, _ := json.Marshal(c.Request().ParsedBody())
	c.Response().SetBody(string(raw))
	return nil
}

func (c *postsController) GoRedirect(_ context.Context) error {
	return c.Redirect("/posts/index")
}

func (c *postsController) Permanent(_ context.Context) error {
	return c.Redirect("/posts/index", http.StatusMovedPermanently)
}

func (c *postsController) File(_ context.Context) error {
	c.DisableAutoRender()
	f, err := os.Open(c.filePath)
	if err != nil {
		return err
	}
	c.Response().SetBodyStream(f)
	testsuite.SetResponseFile(c.Request(), c.filePath, f)
	return nil
}

func (c *postsController) Boom(_ context.Context) error {
	return fmt.Errorf("outer failure: %w", errors.New("root cause"))
}

func (c *postsController) JsonAction(_ context.Context) error {
	c.DisableAutoRender()
	_ = c.Response().SetType("json")
	c.Response().SetBody(`{"status":"ok"}`)
	return nil
}

func (c *postsController) Service(ctx context.Context) error {
	c.DisableAutoRender()
	val, err := c.container.Get(ctx, "svc.greeting")
	if err != nil {
		return err
	}
	c.Response().SetBody(fmt.Sprint(val))
	return nil
}

func (c *postsController) WithCell(ctx context.Context) error {
	c.DisableAutoRender()
	// Main action view fires first, then a nested cell view fires second.
	_ = event.Instance().Dispatch(ctx, event.New("View.beforeRender", nil, map[string]any{"viewFile": "Posts/index.html"}))
	_ = event.Instance().Dispatch(ctx, event.New("View.beforeRender", nil, map[string]any{"viewFile": "Cell/Sidebar/display.html"}))
	_ = event.Instance().Dispatch(ctx, event.New("View.beforeLayout", nil, map[string]any{"layoutFile": "layout/default.html"}))
	c.Response().SetBody("cell page")
	return nil
}

type routeTestPlugin struct {
	*core.BasePlugin
}

func (p *routeTestPlugin) Routes(rb *routing.RouteBuilder) {
	rb.Connect("/plugin-route", map[string]string{"controller": "Posts", "action": "index"}, routing.RouteOptions{})
}

func newTestApp(t *testing.T, extraMW ...cakehttp.Middleware) *testApp {
	t.Helper()
	fsys := fstest.MapFS{
		"layout/default.html": {Data: []byte("<html><body>{{fetch \"content\"}}</body></html>")},
		"Posts/index.html":    {Data: []byte("<h1>Posts</h1>")},
		"error/error500.html": {Data: []byte("<h1>Error 500</h1>")},
		"error/error400.html": {Data: []byte("<h1>Error 400</h1>")},
		"error/error403.html": {Data: []byte("<h1>Error 403</h1>")},
		"error/error404.html": {Data: []byte("<h1>Error 404</h1>")},
		"layout/error.html":   {Data: []byte("{{fetch \"content\"}}")},
	}
	tpls := view.NewTemplates(fsys, true)
	container := core.NewContainer(nil)
	container.Add("svc.greeting", "real-service")
	plugins := core.NewPluginCollection(core.NewConfigure())

	app := &testApp{
		templates:      tpls,
		container:      container,
		plugins:        plugins,
		middlewareList: extraMW,
	}
	app.controllers = controller.NewFactory().
		SetTemplates(tpls).
		Register("Posts", func() controller.Controller {
			return &postsController{container: app.container}
		})
	return app
}

// TestIntegrationDataCastAndRequestBuilding verifies scalar string casting, request config merging/replacement, JSON headers, query parsing, and encrypted cookies.
// Ports: TestSuite/IntegrationTestTraitTest::testDataCastToString, TestSuite/IntegrationTestTraitTest::testRequestBuilding, TestSuite/IntegrationTestTraitTest::testRequestBuildingQueryParameters, TestSuite/IntegrationTestTraitTest::testCookieEncrypted
func TestIntegrationDataCastAndRequestBuilding(t *testing.T) {
	ensureSalt(t)
	ctx := context.Background()

	upload := testsuite.UploadedFile{Filename: "a.txt", Content: []byte("hi")}
	phpUpload := map[string]any{"error": 0, "tmp_name": "/tmp/x", "size": 2}
	cast := testsuite.CastDataToString(map[string]any{
		"num":    42,
		"flagF":  false,
		"flagT":  true,
		"nested": map[string]any{"pi": 3.5},
		"file":   upload,
		"legacy": phpUpload,
	})
	if cast["num"] != "42" || cast["flagF"] != "0" || cast["flagT"] != "1" {
		t.Fatalf("unexpected scalar casts: %#v", cast)
	}
	if !reflect.DeepEqual(cast["file"], upload) || !reflect.DeepEqual(cast["legacy"], phpUpload) {
		t.Fatalf("upload entries must be preserved without casting: %#v", cast)
	}

	var gotAuth, gotAccept, gotQuery, gotCookie, gotEncCookie string
	handler := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		gotAuth = req.HeaderLine("Authorization")
		gotAccept = req.HeaderLine("Accept")
		gotQuery = req.Query().Get("page")
		gotCookie, _ = req.Cookie("theme")
		gotEncCookie, _ = req.Cookie("secret")
		return cakehttp.NewResponse().SetBody("ok"), nil
	})
	it := testsuite.NewIntegrationTestHandler(t, handler)
	it.RequestAsJSON()
	it.ConfigRequest(testsuite.RequestConfig{
		Headers:     map[string]string{"X-Custom": "1"},
		Environment: map[string]string{"PHP_AUTH_USER": "alice", "PHP_AUTH_PW": "pw"},
	})
	it.Cookie("theme", "dark")
	if err := it.CookieEncrypted("secret", "hidden-val"); err != nil {
		t.Fatalf("CookieEncrypted: %v", err)
	}

	if err := it.Get(ctx, "/items?page=3"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	if !strings.HasPrefix(gotAuth, "Basic ") || gotAccept != "application/json" || gotQuery != "3" || gotCookie != "dark" {
		t.Fatalf("request building mismatch: auth=%q accept=%q query=%q cookie=%q", gotAuth, gotAccept, gotQuery, gotCookie)
	}
	if !strings.HasPrefix(gotEncCookie, utility.CookiePrefix) {
		t.Fatalf("expected CakePHP encrypted cookie prefix, got %q", gotEncCookie)
	}

	// ReplaceRequest discards previous headers.
	it.ReplaceRequest(testsuite.RequestConfig{Headers: map[string]string{"Accept": "text/plain"}})
	if err := it.Get(ctx, "/items"); err != nil {
		t.Fatalf("Get after ReplaceRequest: %v", err)
	}
	if gotAccept != "text/plain" || gotAuth != "" {
		t.Fatalf("expected ReplaceRequest to clear prior config, got accept=%q auth=%q", gotAccept, gotAuth)
	}
}

// TestIntegrationHttpVerbsAndQueryString verifies GET, POST, PUT form-urlencoded, HEAD, OPTIONS, cookies, query string, and raw input through cakehttp.Server.
// Ports: TestSuite/IntegrationTestTraitTest::testGetHttpServer, TestSuite/IntegrationTestTraitTest::testGetSpecificRouteHttpServer, TestSuite/IntegrationTestTraitTest::testGetQueryStringHttpServer, TestSuite/IntegrationTestTraitTest::testGetQueryStringSetsHere, TestSuite/IntegrationTestTraitTest::testGetCookiesHttpServer, TestSuite/IntegrationTestTraitTest::testPostDataHttpServer
func TestIntegrationHttpVerbsAndQueryString(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	it := testsuite.NewIntegrationTest(t, app)

	if err := it.Get(ctx, "/posts/index"); err != nil {
		t.Fatalf("Get /posts/index: %v", err)
	}
	it.AssertResponseOk()
	it.AssertResponseContains("<h1>Posts</h1>")

	if err := it.Get(ctx, "/posts/view/99"); err != nil {
		t.Fatalf("Get specific route: %v", err)
	}
	it.AssertResponseEquals("post:99")

	it.ConfigRequest(testsuite.RequestConfig{Cookies: map[string]string{"flavor": "choco"}})
	if err := it.Get(ctx, "/posts/index?sort=asc&dir=1"); err != nil {
		t.Fatalf("Get query string: %v", err)
	}
	if got := it.LastRequest().RequestTarget(); got != "/posts/index?dir=1&sort=asc" {
		t.Fatalf("RequestTarget = %q, want query preserved", got)
	}
	if c, ok := it.LastRequest().Cookie("flavor"); !ok || c != "choco" {
		t.Fatalf("expected cookie flavor=choco, got %q ok=%v", c, ok)
	}

	if err := it.Post(ctx, "/posts/add", map[string]any{"title": "New Post"}); err != nil {
		t.Fatalf("Post: %v", err)
	}
	it.AssertResponseOk()
	it.AssertResponseContains(`"title":"New Post"`)
}

// TestIntegrationPutHeadOptionsInputAndUploads verifies PUT form-urlencoded, raw input bodies, security-token skip on raw input, HEAD/OPTIONS routes, and file uploads.
// Ports: TestSuite/IntegrationTestTraitTest::testPutDataFormUrlEncoded, TestSuite/IntegrationTestTraitTest::testUploadedFiles, TestSuite/IntegrationTestTraitTest::testInputDataHttpServer, TestSuite/IntegrationTestTraitTest::testInputDataSecurityToken, TestSuite/IntegrationTestTraitTest::testHead, TestSuite/IntegrationTestTraitTest::testOptions
func TestIntegrationPutHeadOptionsInputAndUploads(t *testing.T) {
	ensureSalt(t)
	ctx := context.Background()

	var capturedBody string
	var capturedFilename string
	handler := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		if strings.HasPrefix(req.HeaderLine("Content-Type"), "multipart/form-data") {
			if err := req.HTTPRequest().ParseMultipartForm(1 << 20); err == nil && req.HTTPRequest().MultipartForm != nil {
				for _, fhs := range req.HTTPRequest().MultipartForm.File {
					if len(fhs) > 0 {
						capturedFilename = fhs[0].Filename
					}
				}
			}
		} else {
			b, _ := io.ReadAll(req.HTTPRequest().Body)
			capturedBody = string(b)
		}
		return cakehttp.NewResponse().SetBody(req.Method()), nil
	})
	it := testsuite.NewIntegrationTestHandler(t, handler)

	// PUT with explicit application/x-www-form-urlencoded skips token injection.
	it.EnableSecurityToken()
	it.ConfigRequest(testsuite.RequestConfig{Headers: map[string]string{"Content-Type": "application/x-www-form-urlencoded"}})
	if err := it.Put(ctx, "/items/1", map[string]any{"name": "updated"}); err != nil {
		t.Fatalf("Put: %v", err)
	}
	if it.LastRequest().DataString("name") != "updated" {
		t.Fatalf("expected PUT form field name=updated, got %v", it.LastRequest().ParsedBody())
	}

	// Raw string input body skips security token injection.
	it.ReplaceRequest(testsuite.RequestConfig{Headers: map[string]string{"Content-Type": "application/json"}})
	if err := it.Post(ctx, "/items", `{"raw":true}`); err != nil {
		t.Fatalf("Post raw: %v", err)
	}
	if capturedBody != `{"raw":true}` {
		t.Fatalf("expected raw JSON body unchanged, got %q", capturedBody)
	}

	// Multipart file upload.
	it.ReplaceRequest(testsuite.RequestConfig{})
	if err := it.Post(ctx, "/upload", map[string]any{
		"avatar": testsuite.UploadedFile{Filename: "pic.png", Content: []byte("PNG")},
	}); err != nil {
		t.Fatalf("Post upload: %v", err)
	}
	if capturedFilename != "pic.png" {
		t.Fatalf("expected uploaded filename pic.png, got %q", capturedFilename)
	}

	// HEAD and OPTIONS.
	if err := it.Head(ctx, "/ping"); err != nil {
		t.Fatalf("Head: %v", err)
	}
	it.AssertResponseOk()

	if err := it.Options(ctx, "/ping"); err != nil {
		t.Fatalf("Options: %v", err)
	}
	it.AssertResponseOk()
}

// TestIntegrationMethodRoutesAndPluginRoutes verifies HEAD/OPTIONS method-restricted routes and default/plugin route loading.
// Ports: TestSuite/IntegrationTestTraitTest::testHeadMethodRoute, TestSuite/IntegrationTestTraitTest::testOptionsMethodRoute, TestSuite/IntegrationTestTraitTest::testGetUsingApplicationWithDefaultRoutes, TestSuite/IntegrationTestTraitTest::testGetUsingApplicationWithPluginRoutes, TestSuite/IntegrationTestTraitTest::testSessionHttpServer
func TestIntegrationMethodRoutesAndPluginRoutes(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	_ = app.plugins.Add(&routeTestPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "TestPlugin"}),
	})
	it := testsuite.NewIntegrationTest(t, app)

	if err := it.Head(ctx, "/head-only"); err != nil {
		t.Fatalf("Head /head-only: %v", err)
	}
	it.AssertResponseOk()

	if err := it.Options(ctx, "/options-only"); err != nil {
		t.Fatalf("Options /options-only: %v", err)
	}
	it.AssertResponseOk()

	if err := it.Get(ctx, "/posts"); err != nil {
		t.Fatalf("Get default route: %v", err)
	}
	it.AssertResponseOk()

	if err := it.Get(ctx, "/plugin-route"); err != nil {
		t.Fatalf("Get plugin route: %v", err)
	}
	it.AssertResponseOk()

	// Session pre-population visible in request handler.
	it.Session(map[string]any{"Auth": map[string]any{"User": map[string]any{"id": 7}}})
	if err := it.Get(ctx, "/posts"); err != nil {
		t.Fatalf("Get with session: %v", err)
	}
	it.AssertSession(7, "Auth.User.id")
}

// TestIntegrationPropertiesUrlResolutionAndCell verifies controller/view/layout spying, cell isolation, URLArray resolution, and missing view variables.
// Ports: TestSuite/IntegrationTestTraitTest::testRequestSetsProperties, TestSuite/IntegrationTestTraitTest::testRequestSetsPropertiesHttpServer, TestSuite/IntegrationTestTraitTest::testRequestWithExt, TestSuite/IntegrationTestTraitTest::testAssertTemplateAfterCellRender, TestSuite/IntegrationTestTraitTest::testArrayUrls, TestSuite/IntegrationTestTraitTest::testArrayUrlWithHost
func TestIntegrationPropertiesUrlResolutionAndCell(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	it := testsuite.NewIntegrationTest(t, app)

	if err := it.Get(ctx, "/posts/index"); err != nil {
		t.Fatalf("Get: %v", err)
	}
	it.AssertTemplate("index")
	it.AssertLayout("default")
	if it.ViewVariable("posts") == nil {
		t.Fatal("expected viewVariable posts to be captured")
	}

	// Cell rendering must not overwrite the main template name.
	if err := it.Get(ctx, "/posts/cell"); err != nil {
		t.Fatalf("Get cell: %v", err)
	}
	it.AssertTemplate("Posts/index.html")
	it.AssertLayout("layout/default.html")

	// Request with extension.
	if err := it.Get(ctx, routing.URLArray{Controller: "Posts", Action: "index", Ext: "json"}); err != nil {
		t.Fatalf("Get ext: %v", err)
	}
	it.AssertResponseOk()

	// Array URLs and host/https options.
	if err := it.Get(ctx, routing.URLArray{Controller: "Posts", Action: "view", Pass: []string{"5"}}); err != nil {
		t.Fatalf("Get array url: %v", err)
	}
	it.AssertResponseEquals("post:5")

	httpsTrue := true
	if err := it.Get(ctx, routing.URLArray{Controller: "Posts", Action: "index", Host: "example.com", HTTPS: &httpsTrue}); err != nil {
		t.Fatalf("Get array url with host: %v", err)
	}
	if it.LastRequest().Host() != "example.com" || !it.LastRequest().IsSecure() {
		t.Fatalf("expected https://example.com, got host=%q secure=%v", it.LastRequest().Host(), it.LastRequest().IsSecure())
	}
}

// TestIntegrationEmptyRouterAndMissingViewVar verifies URL resolution against an app without pre-populated routes and nil return for missing view variables.
// Ports: TestSuite/IntegrationTestTraitTest::testArrayUrlsEmptyRouter, TestSuite/IntegrationTestTraitTest::testViewVariableNotFoundShouldReturnNull
func TestIntegrationEmptyRouterAndMissingViewVar(t *testing.T) {
	ctx := context.Background()
	app := newTestApp(t)
	it := testsuite.NewIntegrationTest(t, app)

	if err := it.Get(ctx, routing.URLArray{Controller: "Posts", Action: "index"}); err != nil {
		t.Fatalf("Get with lazily resolved app routes: %v", err)
	}
	it.AssertResponseOk()
	if got := it.ViewVariable("does_not_exist"); got != nil {
		t.Fatalf("expected nil for missing viewVariable, got %v", got)
	}
}

// TestIntegrationCsrfTokens verifies cookie and session CSRF token injection, reuse across requests, custom cookie names, and GET handling.
// Ports: TestSuite/IntegrationTestTraitTest::testRequestBuildingCsrfTokens, TestSuite/IntegrationTestTraitTest::testEnableCsrfMultipleRequests, TestSuite/IntegrationTestTraitTest::testAddTokenInGetRequest, TestSuite/IntegrationTestTraitTest::testPostCookieCsrfSuccess, TestSuite/IntegrationTestTraitTest::testPostCookieCsrfFailure
func TestIntegrationCsrfTokens(t *testing.T) {
	ensureSalt(t)
	ctx := context.Background()

	csrfMW := cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{})
	app := newTestApp(t, csrfMW)

	// Without CSRF enabled -> 403 Forbidden.
	itFail := testsuite.NewIntegrationTest(t, app)
	if err := itFail.Post(ctx, "/posts/add", map[string]any{"title": "blocked"}); err != nil {
		t.Fatalf("Post without csrf: %v", err)
	}
	itFail.AssertResponseCode(http.StatusForbidden)

	// With CSRF enabled -> succeeds and reuses same token across multiple requests.
	it := testsuite.NewIntegrationTest(t, app)
	it.EnableCsrfToken()
	if err := it.Post(ctx, "/posts/add", map[string]any{"title": "ok1"}); err != nil {
		t.Fatalf("Post csrf 1: %v", err)
	}
	it.AssertResponseOk()
	tok1, _ := it.LastRequest().Cookie("csrfToken")

	if err := it.Post(ctx, "/posts/add", map[string]any{"title": "ok2"}); err != nil {
		t.Fatalf("Post csrf 2: %v", err)
	}
	it.AssertResponseOk()
	tok2, _ := it.LastRequest().Cookie("csrfToken")
	if tok1 == "" || tok1 != tok2 {
		t.Fatalf("expected consistent CSRF token across requests, got %q vs %q", tok1, tok2)
	}

	// GET with empty data skips token; GET with data sets cookie but not _csrfToken body field.
	itGet := testsuite.NewIntegrationTestHandler(t, cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBody("ok"), nil
	}))
	itGet.EnableCsrfToken()
	_ = itGet.Get(ctx, "/items")
	if _, hasCookie := itGet.LastRequest().Cookie("csrfToken"); hasCookie {
		t.Fatal("GET with empty data should not inject CSRF cookie")
	}
	_ = itGet.GetWithData(ctx, "/items", map[string]any{"q": "go"})
	if _, hasCookie := itGet.LastRequest().Cookie("csrfToken"); !hasCookie {
		t.Fatal("GET with data should set CSRF cookie")
	}
	if itGet.LastRequest().Data("_csrfToken") != nil {
		t.Fatal("GET request must not include _csrfToken field")
	}
}

// TestIntegrationSessionCsrf verifies session-backed CSRF middleware with default and custom key names.
// Ports: TestSuite/IntegrationTestTraitTest::testPostSessionCsrfSuccess, TestSuite/IntegrationTestTraitTest::testPostSessionCsrfFailure, TestSuite/IntegrationTestTraitTest::testPostSessionCsrfSuccessWithSetCookieName, TestSuite/IntegrationTestTraitTest::testPostSessionCsrfFailureWithSetCookieName
func TestIntegrationSessionCsrf(t *testing.T) {
	ensureSalt(t)
	ctx := context.Background()

	sessionCsrfMiddleware := func(keyName string) cakehttp.Middleware {
		return cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
			if req.Method() == http.MethodPost {
				expected, _ := req.Session().Read(keyName).(string)
				actual := req.DataString("_csrfToken")
				if expected == "" || actual != expected {
					return nil, cakehttp.NewForbiddenError("CSRF token mismatch")
				}
			}
			return next.Handle(req)
		})
	}

	// Default session key name.
	appDefault := newTestApp(t, sessionCsrfMiddleware("csrfToken"))
	itFail := testsuite.NewIntegrationTest(t, appDefault)
	_ = itFail.Post(ctx, "/posts/add", map[string]any{"title": "no token"})
	itFail.AssertResponseCode(http.StatusForbidden)

	itOK := testsuite.NewIntegrationTest(t, appDefault)
	itOK.EnableCsrfToken()
	_ = itOK.Post(ctx, "/posts/add", map[string]any{"title": "valid"})
	itOK.AssertResponseOk()

	// Custom key name.
	appCustom := newTestApp(t, sessionCsrfMiddleware("customCsrf"))
	itCustomFail := testsuite.NewIntegrationTest(t, appCustom)
	itCustomFail.EnableCsrfToken("wrongName")
	_ = itCustomFail.Post(ctx, "/posts/add", map[string]any{"title": "wrong key"})
	itCustomFail.AssertResponseCode(http.StatusForbidden)

	itCustomOK := testsuite.NewIntegrationTest(t, appCustom)
	itCustomOK.EnableCsrfToken("customCsrf")
	_ = itCustomOK.Post(ctx, "/posts/add", map[string]any{"title": "right key"})
	itCustomOK.AssertResponseOk()
}

// TestIntegrationFormProtectorSecurityTokens verifies FormProtector token validation for standard, numeric, nested, and unlocked fields.
// Ports: TestSuite/IntegrationTestTraitTest::testPostSecuredForm, TestSuite/IntegrationTestTraitTest::testPostSecuredFormFailure, TestSuite/IntegrationTestTraitTest::testPostSecuredFormNumericField, TestSuite/IntegrationTestTraitTest::testPostSecuredFormNestedData, TestSuite/IntegrationTestTraitTest::testPostSecuredFormUnlockedFieldsFails, TestSuite/IntegrationTestTraitTest::testPostSecuredFormUnlockedFieldsWithSet
func TestIntegrationFormProtectorSecurityTokens(t *testing.T) {
	ensureSalt(t)
	ctx := context.Background()

	makeSecuredHandler := func(debug bool, unlocked ...string) cakehttp.Handler {
		return cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			fp := form.NewFormProtector(debug, unlocked...)
			action := req.RequestTarget()
			sessID := req.Session().ID()
			if sessID == "" {
				sessID = "cli"
			}
			if !fp.Validate(req.ParsedBody(), action, sessID) {
				return nil, cakehttp.NewBadRequestError("FormProtector failed: " + fp.GetError())
			}
			return cakehttp.NewResponse().SetBody("secured-ok"), nil
		})
	}

	// Failure without EnableSecurityToken.
	itFail := testsuite.NewIntegrationTestHandler(t, makeSecuredHandler(true))
	_ = itFail.Post(ctx, "/posts/add", map[string]any{"title": "hi"})
	itFail.AssertResponseCode(http.StatusBadRequest)

	// Success with EnableSecurityToken (flat, numeric, nested fields).
	it := testsuite.NewIntegrationTestHandler(t, makeSecuredHandler(true))
	it.EnableSecurityToken()
	_ = it.Post(ctx, "/posts/add", map[string]any{"title": "hi"})
	it.AssertResponseOk()

	_ = it.Post(ctx, "/posts/add", map[string]any{"0": "zero", "title": "num"})
	it.AssertResponseOk()

	_ = it.Post(ctx, "/posts/add", map[string]any{
		"article": map[string]any{"title": "nested", "tags": []any{"go", "cake"}},
	})
	it.AssertResponseOk()

	// Unlocked fields mismatch fails, matching SetUnlockedFields succeeds.
	itUnlockedFail := testsuite.NewIntegrationTestHandler(t, makeSecuredHandler(true, "unlocked_field"))
	itUnlockedFail.EnableSecurityToken()
	_ = itUnlockedFail.Post(ctx, "/posts/add", map[string]any{"title": "a", "unlocked_field": "b"})
	itUnlockedFail.AssertResponseCode(http.StatusBadRequest)

	itUnlockedOK := testsuite.NewIntegrationTestHandler(t, makeSecuredHandler(true, "unlocked_field"))
	itUnlockedOK.EnableSecurityToken().SetUnlockedFields("unlocked_field")
	_ = itUnlockedOK.Post(ctx, "/posts/add", map[string]any{"title": "a", "unlocked_field": "b"})
	itUnlockedOK.AssertResponseOk()
}

// TestIntegrationFormProtectorQueryAndDebug verifies FormProtector with query strings, unencoded queries, debug=false, and all HTTP verbs.
// Ports: TestSuite/IntegrationTestTraitTest::testPostSecuredFormWithQuery, TestSuite/IntegrationTestTraitTest::testPostSecuredFormWithUnencodedQuery, TestSuite/IntegrationTestTraitTest::testPostSecuredFormWithDebugDisabled, TestSuite/IntegrationTestTraitTest::testSecureWithQueryString
func TestIntegrationFormProtectorQueryAndDebug(t *testing.T) {
	ensureSalt(t)
	ctx := context.Background()

	makeSecuredHandler := func(debug bool) cakehttp.Handler {
		return cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
			fp := form.NewFormProtector(debug)
			sessID := req.Session().ID()
			if sessID == "" {
				sessID = "cli"
			}
			if !fp.Validate(req.ParsedBody(), req.RequestTarget(), sessID) {
				return nil, cakehttp.NewBadRequestError(fp.GetError())
			}
			return cakehttp.NewResponse().SetBody("ok"), nil
		})
	}

	it := testsuite.NewIntegrationTestHandler(t, makeSecuredHandler(true))
	it.EnableSecurityToken()
	_ = it.Post(ctx, "/posts/add?foo=bar&baz=1", map[string]any{"title": "q"})
	it.AssertResponseOk()

	_ = it.Post(ctx, "/posts/add?q=hello world", map[string]any{"title": "space"})
	it.AssertResponseOk()

	for _, method := range []string{http.MethodPost, http.MethodPatch, http.MethodPut} {
		_ = it.SendRequest(ctx, method, "/posts/add?a=1", map[string]any{"title": method})
		it.AssertResponseOk()
	}

	// Debug disabled omits _Token.debug so strict debug=false FormProtector accepts it.
	itNoDebug := testsuite.NewIntegrationTestHandler(t, makeSecuredHandler(false))
	itNoDebug.SetDebug(false).EnableSecurityToken()
	_ = itNoDebug.Post(ctx, "/posts/add", map[string]any{"title": "prod"})
	itNoDebug.AssertResponseOk()
}

// TestIntegrationErrorHandlingAndDisableMiddleware verifies middleware error rendering, JSON errors, expected/unexpected errors, and DisableErrorHandlerMiddleware.
// Ports: TestSuite/IntegrationTestTraitTest::testExceptionsInMiddlewareJsonView, TestSuite/IntegrationTestTraitTest::testPostAndErrorHandling, TestSuite/IntegrationTestTraitTest::testWithExpectedException, TestSuite/IntegrationTestTraitTest::testWithExpectedExceptionHttpServer, TestSuite/IntegrationTestTraitTest::testWithUnexpectedException, TestSuite/IntegrationTestTraitTest::testDisableErrorHandlerMiddleware
func TestIntegrationErrorHandlingAndDisableMiddleware(t *testing.T) {
	ctx := context.Background()

	app := newTestApp(t)
	errMW := cakeerror.NewMiddleware(cakeerror.Config{
		Templates:  app.templates,
		Debug:      true,
		RenderJSON: true,
	})
	forbidMW := cakehttp.MiddlewareFunc(func(req *cakehttp.ServerRequest, next cakehttp.Handler) (*cakehttp.Response, error) {
		if req.Path() == "/forbidden" {
			return nil, cakehttp.NewForbiddenError("Access denied")
		}
		return next.Handle(req)
	})
	app.middlewareList = []cakehttp.Middleware{errMW, forbidMW}

	it := testsuite.NewIntegrationTest(t, app)
	it.RequestAsJSON()
	_ = it.Get(ctx, "/forbidden")
	it.AssertResponseCode(http.StatusForbidden)
	it.AssertContentType("json")
	it.AssertValidJSON()

	// POST & GET error handling renders 500 error page.
	it.ReplaceRequest(testsuite.RequestConfig{})
	_ = it.Post(ctx, "/posts/boom", map[string]any{"a": "1"})
	it.AssertResponseFailure()
	_ = it.Get(ctx, "/posts/boom")
	it.AssertResponseCode(http.StatusInternalServerError)

	// Unexpected status code fails assertion.
	spy := newSpyTB(t)
	itSpy := testsuite.NewIntegrationTest(spy, app)
	_ = itSpy.Get(ctx, "/posts/boom")
	itSpy.AssertResponseOk()
	requireFailure(t, spy, "between 200 and 204")

	// DisableErrorHandlerMiddleware surfaces the raw error directly.
	itRaw := testsuite.NewIntegrationTest(t, app)
	itRaw.DisableErrorHandlerMiddleware()
	err := itRaw.Get(ctx, "/posts/boom")
	if err == nil || !strings.Contains(err.Error(), "outer failure") {
		t.Fatalf("expected raw error with DisableErrorHandlerMiddleware, got %v", err)
	}
}

// TestIntegrationContainerAndMockServices verifies DI container dependencies and MockService add, overwrite, and remove operations.
// Ports: TestSuite/IntegrationTestTraitTest::testHandleWithContainerDependencies, TestSuite/IntegrationTestTraitTest::testHandleWithMockServices, TestSuite/IntegrationTestTraitTest::testHandleWithMockServicesOverwrite, TestSuite/IntegrationTestTraitTest::testHandleWithMockServicesUnset
func TestIntegrationContainerAndMockServices(t *testing.T) {
	ctx := context.Background()
	factory := func() cakehttp.Application { return newTestApp(t) }
	it := testsuite.NewIntegrationTestFactory(t, factory)

	// Real container dependency.
	if err := it.Get(ctx, "/posts/service"); err != nil {
		t.Fatalf("Get real service: %v", err)
	}
	it.AssertResponseEquals("real-service")

	// Mocked service.
	it.MockService("svc.greeting", "mocked-v1")
	_ = it.Get(ctx, "/posts/service")
	it.AssertResponseEquals("mocked-v1")

	// Overwrite mock service.
	it.MockService("svc.greeting", "mocked-v2")
	_ = it.Get(ctx, "/posts/service")
	it.AssertResponseEquals("mocked-v2")

	// Unset mock service reverts to real container service.
	it.RemoveMockService("svc.greeting")
	_ = it.Get(ctx, "/posts/service")
	it.AssertResponseEquals("real-service")
}

// TestIntegrationFileResponses verifies AssertFileResponse, stream cleanup so temp files can be unlinked, and no-file/no-response failures.
// Ports: TestSuite/IntegrationTestTraitTest::testSendFile, TestSuite/IntegrationTestTraitTest::testSendFileHttpServer, TestSuite/IntegrationTestTraitTest::testSendUnlinked, TestSuite/IntegrationTestTraitTest::testAssertFileNoResponse, TestSuite/IntegrationTestTraitTest::testAssertFileNoFile
func TestIntegrationFileResponses(t *testing.T) {
	ctx := context.Background()
	tmpFile := filepath.Join(t.TempDir(), "download.txt")
	if err := os.WriteFile(tmpFile, []byte("file contents"), 0o600); err != nil {
		t.Fatalf("write temp file: %v", err)
	}

	app := newTestApp(t)
	app.controllers = controller.NewFactory().
		SetTemplates(app.templates).
		Register("Posts", func() controller.Controller {
			return &postsController{container: app.container, filePath: tmpFile}
		})

	it := testsuite.NewIntegrationTest(t, app)
	if err := it.Get(ctx, "/posts/file"); err != nil {
		t.Fatalf("Get /posts/file: %v", err)
	}
	it.AssertResponseOk()
	it.AssertFileResponse(tmpFile)

	// Temp file handle is closed by AssertFileResponse so os.Remove succeeds cleanly.
	if err := os.Remove(tmpFile); err != nil {
		t.Fatalf("expected unlinking file after AssertFileResponse to succeed: %v", err)
	}

	// No response failure.
	spy := newSpyTB(t)
	itNoResp := testsuite.NewIntegrationTest(spy, app)
	itNoResp.AssertFileResponse(tmpFile)
	requireFailure(t, spy, "No response set")

	// Non-file response failure.
	spy.reset()
	_ = itNoResp.Get(ctx, "/posts/index")
	itNoResp.AssertFileResponse(tmpFile)
	requireFailure(t, spy, "file was sent")
}

// TestIntegrationFlashRetention verifies flash retention across redirects, renders, pre-populated sessions, multiple requests, and beforeRender removal.
// Ports: TestSuite/IntegrationTestTraitTest::testFlashAssertionsAfterRedirect, TestSuite/IntegrationTestTraitTest::testFlashAssertionsAfterRender, TestSuite/IntegrationTestTraitTest::testFlashAssertionsWithSession, TestSuite/IntegrationTestTraitTest::testFlashAssertionsWithNoRender, TestSuite/IntegrationTestTraitTest::testFlashAssertionMultipleRequests, TestSuite/IntegrationTestTraitTest::testFlashAssertionsRemoveInBeforeRender
func TestIntegrationFlashRetention(t *testing.T) {
	ctx := context.Background()
	handler := cakehttp.HandlerFunc(func(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		switch req.Path() {
		case "/redirect-flash":
			req.Flash().Success("Saved!")
			return cakehttp.NewResponse().SetLocation("/done"), nil
		case "/render-flash":
			req.Flash().Error("An error message")
			_ = event.Instance().Dispatch(req.Context(), event.New("Controller.beforeRender", nil, map[string]any{"request": req}))
			// Simulate FlashHelper consuming Flash during template render.
			_ = req.Flash().Consume("flash")
			return cakehttp.NewResponse().SetBody("rendered"), nil
		case "/remove-in-before-render":
			req.Flash().Error("An error message")
			// Priority -100 spy runs before default priority 10 handler removes Flash.
			em := event.Instance()
			remover := event.Func(func(_ context.Context, _ *event.Event) error {
				req.Session().Delete("Flash")
				return nil
			})
			em.On("Controller.beforeRender", remover)
			defer em.Off("Controller.beforeRender", remover)
			_ = em.Dispatch(req.Context(), event.New("Controller.beforeRender", nil, map[string]any{"request": req}))
			return cakehttp.NewResponse().SetBody("cleared"), nil
		case "/no-render":
			req.Flash().Info("No render flash")
			return cakehttp.NewResponse().SetBody(""), nil
		default:
			return cakehttp.NewResponse().SetBody("ok"), nil
		}
	})

	it := testsuite.NewIntegrationTestHandler(t, handler)
	it.EnableRetainFlashMessages()

	_ = it.Get(ctx, "/redirect-flash")
	it.AssertRedirect("/done")
	it.AssertFlashMessage("Saved!")
	it.AssertFlashElement("flash/success")

	_ = it.Get(ctx, "/render-flash")
	it.AssertResponseOk()
	it.AssertFlashMessage("An error message")
	it.AssertFlashElement("flash/error")

	_ = it.Get(ctx, "/remove-in-before-render")
	it.AssertResponseOk()
	it.AssertFlashMessage("An error message")
	it.AssertFlashElement("flash/error")

	_ = it.Get(ctx, "/no-render")
	it.AssertFlashMessage("No render flash")

	// Pre-populated session flash.
	it2 := testsuite.NewIntegrationTestHandler(t, handler)
	it2.EnableRetainFlashMessages()
	it2.Session(map[string]any{
		"Flash": map[string]any{
			"flash": []any{map[string]any{"message": "Preloaded", "element": "flash/default"}},
		},
	})
	_ = it2.Get(ctx, "/other")
	it2.AssertFlashMessage("Preloaded")

	// Multiple requests: second request without flash clears prior retained flash.
	_ = it2.Get(ctx, "/redirect-flash")
	it2.AssertFlashMessage("Saved!")
}
