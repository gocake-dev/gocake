package cakeerror_test

import (
	"context"
	"errors"
	"html/template"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

type missingWidgetThing struct{ msg string }

func (e *missingWidgetThing) Error() string { return e.msg }

type missingWidgetThingException struct{ msg string }

func (e *missingWidgetThingException) Error() string   { return e.msg }
func (e *missingWidgetThingException) StatusCode() int { return http.StatusNotFound }

type xmlException struct{ msg string }

func (e *xmlException) Error() string { return e.msg }

type typeError struct{ msg string }

func (e *typeError) Error() string { return e.msg }

type missingHelperError struct {
	class  string
	plugin string
}

func (e *missingHelperError) Error() string {
	return "Helper class `" + e.class + "` could not be found."
}
func (e *missingHelperError) Attributes() map[string]any {
	return map[string]any{"class": e.class, "plugin": e.plugin}
}

type missingBehaviorError struct{ class string }

func (e *missingBehaviorError) Error() string {
	return "Behavior class `" + e.class + "` could not be found."
}
func (e *missingBehaviorError) Attributes() map[string]any {
	return map[string]any{"class": e.class}
}

type missingComponentError struct{ class string }

func (e *missingComponentError) Error() string {
	return "Component class `" + e.class + "` could not be found."
}
func (e *missingComponentError) Attributes() map[string]any {
	return map[string]any{"class": e.class}
}

type missingDatasourceError struct {
	class  string
	plugin string
}

func (e *missingDatasourceError) Error() string {
	return "Datasource class `" + e.class + "` could not be found."
}
func (e *missingDatasourceError) Attributes() map[string]any {
	return map[string]any{"class": e.class, "plugin": e.plugin}
}

type missingDatasourceConfigError struct{ name string }

func (e *missingDatasourceConfigError) Error() string {
	return "Datasource config `" + e.name + "` was not found."
}
func (e *missingDatasourceConfigError) Attributes() map[string]any {
	return map[string]any{"name": e.name}
}

type missingMailerActionError struct {
	class  string
	action string
}

func (e *missingMailerActionError) Error() string {
	return "Mailer action `" + e.class + "::" + e.action + "()` could not be found."
}
func (e *missingMailerActionError) Attributes() map[string]any {
	return map[string]any{"class": e.class, "action": e.action}
}

type invalidParameterError struct {
	class  string
	action string
	msg    string
}

func (e *invalidParameterError) Error() string   { return e.msg }
func (e *invalidParameterError) StatusCode() int { return http.StatusNotFound }
func (e *invalidParameterError) Attributes() map[string]any {
	return map[string]any{"class": e.class, "action": e.action}
}

// WebExceptionRenderer resolves prefixed and plugin-prefixed ErrorControllers
// (falling back from plugin+prefix to plugin-only), constructs default
// ErrorController, inherits routing params from RouterRequest, and renders even
// with no request.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testConstruction, Error/Renderer/WebExceptionRendererTest::testControllerInstanceForPrefixedRequest, Error/Renderer/WebExceptionRendererTest::testControllerInstanceForPluginPrefixedRequest, Error/Renderer/WebExceptionRendererTest::testRenderWithNoRequest, Error/Renderer/WebExceptionRendererTest::testRenderInheritRoutingParams
func TestWebRendererControllerResolutionAndRequestHandling(t *testing.T) {
	ctx := context.Background()

	// Default construction builds an ErrorController holding the error.
	nf := cakehttp.NewNotFoundError("Page not found")
	base := cakeerror.NewWebExceptionRenderer(nf, nil)
	if base.Controller() == nil || !errors.Is(base.Error(), nf) {
		t.Fatalf("construction failed: ctrl=%v err=%v", base.Controller(), base.Error())
	}

	// Prefixed request resolves Admin ErrorController; plugin+prefix falls back to plugin ErrorController.
	resolver := cakeerror.NewErrorControllerResolver()
	resolver.Register("", "Admin", func(req *cakehttp.ServerRequest, tmpl *view.Templates) (*cakeerror.ErrorController, error) {
		c := cakeerror.NewErrorController(req, tmpl)
		c.Name = "AdminError"
		return c, nil
	})
	resolver.Register("TestPlugin", "", func(req *cakehttp.ServerRequest, tmpl *view.Templates) (*cakeerror.ErrorController, error) {
		c := cakeerror.NewErrorController(req, tmpl)
		c.Name = "TestPluginError"
		return c, nil
	})

	reqPrefix := makeReq(t, "/admin/articles", nil).WithAttribute("params", &routing.Params{
		Controller: "Articles",
		Prefix:     "Admin",
	})
	rPrefix := cakeerror.NewWebExceptionRenderer(nf, reqPrefix, cakeerror.WebRendererConfig{
		ControllerResolver: resolver,
	})
	if rPrefix.Controller().Name != "AdminError" {
		t.Errorf("prefixed controller = %q, want AdminError", rPrefix.Controller().Name)
	}

	reqPluginPrefix := makeReq(t, "/admin/test-plugin/comments", nil).WithAttribute("params", &routing.Params{
		Controller: "Comments",
		Plugin:     "TestPlugin",
		Prefix:     "Admin",
	})
	rPlugin := cakeerror.NewWebExceptionRenderer(nf, reqPluginPrefix, cakeerror.WebRendererConfig{
		ControllerResolver: resolver,
	})
	if rPlugin.Controller().Name != "TestPluginError" {
		t.Errorf("plugin+prefix controller = %q, want TestPluginError", rPlugin.Controller().Name)
	}

	// Render with nil request produces a valid 500 HTML page.
	dbgFalse := false
	rNoReq := cakeerror.NewWebExceptionRenderer(errors.New("Terrible"), nil, cakeerror.WebRendererConfig{Debug: &dbgFalse})
	out, err := rNoReq.Render(ctx)
	if err != nil || out.Response.StatusCode() != 500 || !strings.Contains(string(out.Response.Body()), "Internal Error") {
		t.Fatalf("render with no request failed: err=%v out=%v", err, out)
	}

	// Request without routing params inherits params from RouterRequest.
	routerReq := makeReq(t, "/articles.json", nil).WithAttribute("params", &routing.Params{
		Controller: "Articles",
		Action:     "index",
		Ext:        "json",
	})
	bareReq := makeReq(t, "/", nil)
	rInherit := cakeerror.NewWebExceptionRenderer(errors.New("Terrible"), bareReq, cakeerror.WebRendererConfig{
		RouterRequest: routerReq,
	})
	params, ok := rInherit.Controller().Request.Attribute("params")
	p, _ := params.(*routing.Params)
	if !ok || p == nil || p.Controller != "Articles" || p.Action != "index" || p.Ext != "json" {
		t.Errorf("routing params not inherited: %+v", params)
	}
}

// WebExceptionRenderer chooses Error vs <Prefix>/Error template paths based on
// debug mode and template kind, and falls back to error400 (preserving 404)
// when a prefix lacks its own error400 template.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testTemplatePath, Error/Renderer/WebExceptionRendererTest::testNotFoundExceptionWithPrefixWithoutPrefixTemplate
func TestWebRendererTemplatePathAndPrefixFallback(t *testing.T) {
	ctx := context.Background()
	dbgTrue, dbgFalse := true, false

	// Case A: debug=true, no prefix, NotFoundError -> error400 in Error.
	rA := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("x"), makeReq(t, "/", nil), cakeerror.WebRendererConfig{Debug: &dbgTrue})
	if _, err := rA.Render(ctx); err != nil {
		t.Fatal(err)
	}
	if rA.Template() != "error400" || rA.Controller().ViewBuilder.TemplatePath() != "Error" {
		t.Errorf("Case A: template=%q path=%q", rA.Template(), rA.Controller().ViewBuilder.TemplatePath())
	}

	// Case B: debug=true, prefix=Admin, MissingActionError -> missingAction in Error (no prefix).
	reqAdmin := makeReq(t, "/admin/posts", nil).WithAttribute("params", &routing.Params{Prefix: "Admin"})
	rB := cakeerror.NewWebExceptionRenderer(&controller.MissingActionError{Controller: "PostsController", Action: "foo"}, reqAdmin, cakeerror.WebRendererConfig{Debug: &dbgTrue})
	if _, err := rB.Render(ctx); err != nil {
		t.Fatal(err)
	}
	if rB.Template() != "missingAction" || rB.Controller().ViewBuilder.TemplatePath() != "Error" {
		t.Errorf("Case B: template=%q path=%q", rB.Template(), rB.Controller().ViewBuilder.TemplatePath())
	}

	// Case C: debug=false, prefix=Admin (with Admin/Error/error400 template) -> error400 in Admin/Error.
	adminFS := fstest.MapFS{
		"Admin/Error/error400.html": {Data: []byte(`<h1>Admin 400: {{.message}}</h1>`)},
	}
	rC := cakeerror.NewWebExceptionRenderer(&controller.MissingActionError{Controller: "PostsController", Action: "foo"}, reqAdmin, cakeerror.WebRendererConfig{
		Templates: view.NewTemplates(adminFS, false),
		Debug:     &dbgFalse,
	})
	if _, err := rC.Render(ctx); err != nil {
		t.Fatal(err)
	}
	if rC.Template() != "error400" || rC.Controller().ViewBuilder.TemplatePath() != "Admin/Error" {
		t.Errorf("Case C: template=%q path=%q", rC.Template(), rC.Controller().ViewBuilder.TemplatePath())
	}

	// Missing prefix template falls back to core error400 with 404 status.
	reqCustom := makeReq(t, "/custom/x", nil).WithAttribute("params", &routing.Params{Prefix: "CustomPrefix"})
	rFallback := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("Page not found"), reqCustom, cakeerror.WebRendererConfig{Debug: &dbgFalse})
	out, err := rFallback.Render(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if out.Response.StatusCode() != 404 || rFallback.Controller().ViewBuilder.Template() != "error400" {
		t.Errorf("prefix fallback: status=%d template=%q", out.Response.StatusCode(), rFallback.Controller().ViewBuilder.Template())
	}
}

// Custom renderer handlers run before debug/template coercion in both debug
// and production modes without mangling names lacking an Exception/Error suffix,
// while framework errors without custom handlers coerce to Not Found when debug=false.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testSubclassMethodsNotBeingConvertedToError, Error/Renderer/WebExceptionRendererTest::testSubclassMethodsNotBeingConvertedDebug0, Error/Renderer/WebExceptionRendererTest::testSubclassConvertingFrameworkErrors, Error/Renderer/WebExceptionRendererTest::testExceptionNameMangling, Error/Renderer/WebExceptionRendererTest::testRenderShutdownEvents, Error/Renderer/WebExceptionRendererTest::testSubclassTriggerShutdownEvents
func TestWebRendererCustomHandlersManglingAndShutdown(t *testing.T) {
	ctx := context.Background()
	dbgTrue, dbgFalse := true, false

	customHandlers := map[string]cakeerror.CustomExceptionHandler{
		"missingWidgetThing": func(context.Context, error) (*cakehttp.Response, string, error) {
			return nil, "widget thing is missing", nil
		},
	}

	var shutdownCount int
	shutdownListener := event.Func(func(context.Context, *event.Event) error {
		shutdownCount++
		return nil
	})
	event.Instance().On("Controller.shutdown", shutdownListener)
	t.Cleanup(func() { event.Instance().Off("Controller.shutdown", shutdownListener) })

	// Custom handler in debug=true and debug=false.
	for _, dbg := range []*bool{&dbgTrue, &dbgFalse} {
		r := cakeerror.NewWebExceptionRenderer(&missingWidgetThingException{msg: "gone"}, nil, cakeerror.WebRendererConfig{
			Debug:          dbg,
			CustomHandlers: customHandlers,
		})
		out, err := r.Render(ctx)
		if err != nil || string(out.Response.Body()) != "widget thing is missing" || r.Method() != "missingWidgetThing" {
			t.Fatalf("debug=%v custom handler: method=%q body=%q err=%v", *dbg, r.Method(), out.Response.Body(), err)
		}
	}
	if shutdownCount != 2 {
		t.Errorf("subclass shutdown count = %d, want 2", shutdownCount)
	}

	// Name not ending in Exception/Error is not mangled.
	rNoSuffix := cakeerror.NewWebExceptionRenderer(&missingWidgetThing{msg: "plain"}, nil, cakeerror.WebRendererConfig{
		Debug:              &dbgFalse,
		CustomHandlers:     customHandlers,
		ExceptionHTTPCodes: map[reflect.Type]int{reflect.TypeFor[*missingWidgetThing](): 404},
	})
	out, err := rNoSuffix.Render(ctx)
	if err != nil || string(out.Response.Body()) != "widget thing is missing" {
		t.Fatalf("unmangled custom error failed: body=%q err=%v", out.Response.Body(), err)
	}

	// Framework error without custom handler coerces to Not Found in debug=false.
	rFramework := cakeerror.NewWebExceptionRenderer(&controller.MissingControllerError{Controller: "PostsController"}, nil, cakeerror.WebRendererConfig{
		Debug:          &dbgFalse,
		CustomHandlers: customHandlers,
	})
	out, err = rFramework.Render(ctx)
	if err != nil || !strings.Contains(string(out.Response.Body()), "Not Found") {
		t.Fatalf("framework error in debug=false: body=%q err=%v", out.Response.Body(), err)
	}

	// Standard render path also dispatches Controller.shutdown.
	before := shutdownCount
	rStd := cakeerror.NewWebExceptionRenderer(errors.New("Terrible"), nil, cakeerror.WebRendererConfig{Debug: &dbgFalse})
	if _, err := rStd.Render(ctx); err != nil {
		t.Fatal(err)
	}
	if shutdownCount != before+1 {
		t.Errorf("standard render did not fire Controller.shutdown")
	}
}

// Production mode coerces non-HTTPError messages to generic status messages
// while preserving HTTPError messages, 4xx codes on custom errors, and >500
// HTTP status codes.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testExceptionMessageCoercion, Error/Renderer/WebExceptionRendererTest::testError400OnlyChangingCakeException, Error/Renderer/WebExceptionRendererTest::testUnknownExceptionTypeWithExceptionThatHasA400Code, Error/Renderer/WebExceptionRendererTest::testUnknownExceptionTypeWithCodeHigherThan500
func TestWebRendererMessageCoercionAndStatusCodes(t *testing.T) {
	ctx := context.Background()
	dbgTrue, dbgFalse := true, false

	// MissingActionError in production hides internal detail behind "Not Found".
	rCoerce := cakeerror.NewWebExceptionRenderer(&controller.MissingActionError{
		Controller: "PostsController",
		Action:     "secret_action",
	}, nil, cakeerror.WebRendererConfig{Debug: &dbgFalse})
	out, err := rCoerce.Render(ctx)
	if err != nil {
		t.Fatal(err)
	}
	body := string(out.Response.Body())
	if rCoerce.Template() != "error400" || !strings.Contains(body, "Not Found") || strings.Contains(body, "secret_action") {
		t.Errorf("coercion failed: template=%q body=%s", rCoerce.Template(), body)
	}

	// HTTPError keeps its message in production while MissingActionError becomes Not Found.
	rHTTP := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("Custom message"), nil, cakeerror.WebRendererConfig{Debug: &dbgFalse})
	outHTTP, err := rHTTP.Render(ctx)
	if err != nil || !strings.Contains(string(outHTTP.Response.Body()), "Custom message") {
		t.Errorf("HTTPError message lost in production: %v", err)
	}

	// Unknown error type with 404 StatusCode renders 404 with its message in debug.
	r404 := cakeerror.NewWebExceptionRenderer(&missingWidgetThingException{msg: "coding fail."}, nil, cakeerror.WebRendererConfig{Debug: &dbgTrue})
	out404, err := r404.Render(ctx)
	if err != nil || out404.Response.StatusCode() != 404 || !strings.Contains(string(out404.Response.Body()), "coding fail.") {
		t.Errorf("custom 404 failed: status=%d body=%s err=%v", out404.Response.StatusCode(), out404.Response.Body(), err)
	}

	// HTTPError with status > 500 keeps exact status code (501).
	r501 := cakeerror.NewWebExceptionRenderer(cakehttp.NewHTTPError(501, "foul ball."), nil, cakeerror.WebRendererConfig{Debug: &dbgTrue})
	out501, err := r501.Render(ctx)
	if err != nil || out501.Response.StatusCode() != 501 || !strings.Contains(string(out501.Response.Body()), "foul ball.") {
		t.Errorf("501 failed: status=%d body=%s err=%v", out501.Response.StatusCode(), out501.Response.Body(), err)
	}
}

// Debug mode renders dedicated per-error templates for missing controllers
// (including lowercase camelization), actions, templates, layouts, parameters,
// helpers, behaviors, components, datasources, mailers, and database queries.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testMissingController, Error/Renderer/WebExceptionRendererTest::testMissingControllerLowerCase, Error/Renderer/WebExceptionRendererTest::testCakeExceptionHandling, Error/Renderer/WebExceptionRendererTest::testPDOException
func TestWebRendererDebugTemplatesAndPDOError(t *testing.T) {
	ctx := context.Background()
	dbgTrue := true

	// MissingController (upper and lower case both camelize to PostsController).
	for _, ctrlName := range []string{"Posts", "posts"} {
		r := cakeerror.NewWebExceptionRenderer(&controller.MissingControllerError{Controller: ctrlName}, nil, cakeerror.WebRendererConfig{Debug: &dbgTrue})
		out, err := r.Render(ctx)
		if err != nil {
			t.Fatal(err)
		}
		body := string(out.Response.Body())
		if r.Template() != "missingController" || !strings.Contains(body, "Missing Controller") || !strings.Contains(body, "<em>PostsController</em>") {
			t.Errorf("MissingController(%q): template=%q body=%s", ctrlName, r.Template(), body)
		}
	}

	cases := []struct {
		name   string
		err    error
		status int
		wants  []string
	}{
		{
			name:   "MissingAction",
			err:    &controller.MissingActionError{Controller: "PostsController", Action: "index"},
			status: 404,
			wants:  []string{"Missing Method in PostsController", "<em>PostsController::index()</em>"},
		},
		{
			name:   "InvalidParameter",
			err:    &invalidParameterError{class: "TestController", action: "checkAge", msg: "bad param"},
			status: 404,
			wants:  []string{"The passed parameter or parameter type is invalid in <em>TestController::checkAge()</em>"},
		},
		{
			name:   "MissingTemplate",
			err:    &view.MissingTemplateError{File: "posts/about.html"},
			status: 500,
			wants:  []string{"Missing Template", "posts/about.html"},
		},
		{
			name:   "MissingLayout",
			err:    &view.MissingTemplateError{File: "layout/my_layout.html", Layout: true},
			status: 500,
			wants:  []string{"Missing Layout", "layout/my_layout.html"},
		},
		{
			name:   "MissingHelper",
			err:    &missingHelperError{class: "MyCustomHelper"},
			status: 500,
			wants:  []string{"Missing Helper", "<em>MyCustomHelper</em> could not be found.", "Create the class <em>MyCustomHelper</em> below in file:"},
		},
		{
			name:   "MissingBehavior",
			err:    &missingBehaviorError{class: "MyCustomBehavior"},
			status: 500,
			wants:  []string{"Missing Behavior", "Create the class <em>MyCustomBehavior</em> below in file:"},
		},
		{
			name:   "MissingComponent",
			err:    &missingComponentError{class: "SideboxComponent"},
			status: 500,
			wants:  []string{"Missing Component", "Create the class <em>SideboxComponent</em> below in file:"},
		},
		{
			name:   "MissingDatasourceConfig",
			err:    &missingDatasourceConfigError{name: "MyDatasourceConfig"},
			status: 500,
			wants:  []string{"Missing Datasource Configuration", "<em>MyDatasourceConfig</em> was not found"},
		},
		{
			name:   "MissingDatasource",
			err:    &missingDatasourceError{class: "MyDatasource", plugin: "MyPlugin"},
			status: 500,
			wants:  []string{"Missing Datasource", "<em>MyPlugin.MyDatasource</em> could not be found."},
		},
		{
			name:   "MissingMailerAction",
			err:    &missingMailerActionError{class: "UserMailer", action: "welcome"},
			status: 500,
			wants:  []string{"Missing Method in UserMailer", "<em>UserMailer::welcome()</em>"},
		},
		{
			name:   "GenericError",
			err:    errors.New("boom"),
			status: 500,
			wants:  []string{"An Internal Error Has Occurred."},
		},
		{
			name:   "HTTP511",
			err:    cakehttp.NewHTTPError(511, "Network Authentication Required"),
			status: 511,
			wants:  []string{"Network Authentication Required"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := cakeerror.NewWebExceptionRenderer(tc.err, nil, cakeerror.WebRendererConfig{Debug: &dbgTrue})
			out, err := r.Render(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if out.Response.StatusCode() != tc.status {
				t.Errorf("status = %d, want %d", out.Response.StatusCode(), tc.status)
			}
			body := string(out.Response.Body())
			for _, w := range tc.wants {
				if !strings.Contains(body, w) {
					t.Errorf("body missing %q:\n%s", w, body)
				}
			}
		})
	}

	// Database QueryError renders pdo_error.html with HTML-escaped SQL query.
	qErr := &database.QueryError{
		Query: &database.LoggedQuery{
			Query:  "SELECT * FROM poo_query WHERE x < 5 AND y = :seven",
			Params: []database.LoggedParam{{Name: "seven", Value: 7}},
		},
		Err: errors.New("syntax error"),
	}
	rPDO := cakeerror.NewWebExceptionRenderer(qErr, nil, cakeerror.WebRendererConfig{Debug: &dbgTrue})
	outPDO, err := rPDO.Render(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pdoBody := string(outPDO.Response.Body())
	if outPDO.Response.StatusCode() != 500 ||
		!strings.Contains(pdoBody, "Database Error") ||
		!strings.Contains(pdoBody, "SQL Query") ||
		!strings.Contains(pdoBody, "SELECT * FROM poo_query WHERE x &lt; 5 AND y = 7") {
		t.Errorf("PDO error page unexpected:\n%s", pdoBody)
	}
}

type bananaHelper struct{}

func (bananaHelper) Peel() template.HTML { return "<b>peeled</b>" }

// ErrorController keeps custom view helpers available during error rendering
// and invokes matching controller methods (returning custom responses or
// rendering custom templates).
//
// Ports: Error/Renderer/WebExceptionRendererTest::testCakeErrorHelpersNotLost, Error/Renderer/WebExceptionRendererTest::testExceptionWithMatchingControllerMethod
func TestWebRendererHelpersAndControllerMethods(t *testing.T) {
	ctx := context.Background()
	dbgTrue := true

	// Custom helper on application templates is preserved when rendering error layout.
	appFS := fstest.MapFS{
		"layout/banana.html":              {Data: []byte(`<div>{{(banana).Peel}}{{fetch "content"}}</div>`)},
		"Error/missing_widget_thing.html": {Data: []byte(`<p>template for {{.widgetType}} was rendered</p>`)},
	}
	templates := view.NewTemplates(appFS, false)
	templates.AddHelper("banana", func(*view.View) any { return bananaHelper{} })

	ctrl := cakeerror.NewErrorController(makeReq(t, "/", nil), templates)
	ctrl.ViewBuilder.SetLayout("banana")
	rHelper := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("oops"), nil, cakeerror.WebRendererConfig{
		Templates:  templates,
		Controller: ctrl,
		Debug:      &dbgTrue,
	})
	out, err := rHelper.Render(ctx)
	if err != nil || !strings.Contains(string(out.Response.Body()), "<b>peeled</b>") {
		t.Fatalf("helper lost during error render: body=%q err=%v", out.Response.Body(), err)
	}

	// Matching controller method rendering a template.
	ctrlMethods := cakeerror.NewErrorController(makeReq(t, "/", nil), templates)
	ctrlMethods.Methods["missingWidgetThing"] = func(_ context.Context, c *cakeerror.ErrorController, e error) (*cakehttp.Response, error) {
		c.Set("widgetType", reflect.TypeOf(e).String())
		c.ViewBuilder.SetLayout("error")
		return nil, nil
	}
	ctrlMethods.Methods["xml"] = func(context.Context, *cakeerror.ErrorController, error) (*cakehttp.Response, error) {
		return cakehttp.NewResponse().SetBody("<xml>rendered xml exception</xml>"), nil
	}

	rWidget := cakeerror.NewWebExceptionRenderer(&missingWidgetThingException{msg: "gone"}, nil, cakeerror.WebRendererConfig{
		Templates:  templates,
		Controller: ctrlMethods,
		Debug:      &dbgTrue,
	})
	outWidget, err := rWidget.Render(ctx)
	if err != nil || !strings.Contains(string(outWidget.Response.Body()), "template for *cakeerror_test.missingWidgetThingException was rendered") {
		t.Fatalf("controller method template render failed: body=%q err=%v", outWidget.Response.Body(), err)
	}

	rXML := cakeerror.NewWebExceptionRenderer(&xmlException{msg: "bad xml"}, nil, cakeerror.WebRendererConfig{
		Templates:  templates,
		Controller: ctrlMethods,
		Debug:      &dbgTrue,
	})
	outXML, err := rXML.Render(ctx)
	if err != nil || string(outXML.Response.Body()) != "<xml>rendered xml exception</xml>" {
		t.Fatalf("controller method response failed: body=%q err=%v", outXML.Response.Body(), err)
	}
}

// WebExceptionRenderer logs warnings only when required templates or nested
// templates are missing (not optional per-exception templates), and recovers
// safely via outputMessageSafe when helpers, beforeRender, layouts, or plugins
// fail.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testRenderMissingOptionalTemplateNotLogged, Error/Renderer/WebExceptionRendererTest::testRenderMissingRequiredTemplateLogged, Error/Renderer/WebExceptionRendererTest::testRenderMissingTemplateInOptionalTemplateLogged, Error/Renderer/WebExceptionRendererTest::testMissingRenderSafe, Error/Renderer/WebExceptionRendererTest::testRenderExceptionInBeforeRender
func TestWebRendererOptionalLoggingAndSafeRecovery(t *testing.T) {
	ctx := context.Background()
	dbgTrue, dbgFalse := true, false

	cakelog.Reset()
	t.Cleanup(cakelog.Reset)
	arr := &cakelog.ArrayLog{}
	if err := cakelog.SetConfig("cake_err", cakelog.Config{Engine: arr, Scopes: []string{"cake.error"}}); err != nil {
		t.Fatal(err)
	}

	// Missing optional template (type_error.html) is NOT logged.
	rOpt := cakeerror.NewWebExceptionRenderer(&typeError{msg: "Bad type"}, nil, cakeerror.WebRendererConfig{Debug: &dbgTrue})
	out, err := rOpt.Render(ctx)
	if err != nil || out.Response.StatusCode() != 500 || !strings.Contains(string(out.Response.Body()), "Bad type") {
		t.Fatalf("optional template render failed: status=%d err=%v", out.Response.StatusCode(), err)
	}
	if len(arr.Read()) != 0 {
		t.Errorf("missing optional template was logged: %v", arr.Read())
	}

	// Missing required template (CustomPrefix/Error/error400) IS logged.
	arr.Clear()
	reqCustom := makeReq(t, "/custom", nil).WithAttribute("params", &routing.Params{Prefix: "CustomPrefix"})
	rReq := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("Page not found"), reqCustom, cakeerror.WebRendererConfig{Debug: &dbgFalse})
	outReq, err := rReq.Render(ctx)
	if err != nil || outReq.Response.StatusCode() != 404 {
		t.Fatalf("missing required template render failed: status=%d err=%v", outReq.Response.StatusCode(), err)
	}
	if msgs := arr.Read(); len(msgs) != 1 || !strings.Contains(msgs[0], "Failed to render error template `error400`") {
		t.Errorf("missing required template log = %v", msgs)
	}

	// Missing sub-template referenced inside optional template IS logged.
	arr.Clear()
	ctrlParentMissing := cakeerror.NewErrorController(makeReq(t, "/", nil), view.NewTemplates(fstest.MapFS{}, false))
	ctrlParentMissing.RenderFunc = func(_ context.Context, _ *cakeerror.ErrorController, tmpl string) (*cakehttp.Response, error) {
		if tmpl == "type" {
			return nil, &view.MissingTemplateError{File: "Error/parent.html"}
		}
		return cakehttp.NewResponse().SetStatus(500).SetBody("fallback Bad type"), nil
	}
	rNested := cakeerror.NewWebExceptionRenderer(&typeError{msg: "Bad type"}, nil, cakeerror.WebRendererConfig{
		Controller: ctrlParentMissing,
		Debug:      &dbgTrue,
	})
	outNested, err := rNested.Render(ctx)
	if err != nil || !strings.Contains(string(outNested.Response.Body()), "Bad type") {
		t.Fatalf("nested missing template failed: err=%v", err)
	}
	if msgs := arr.Read(); len(msgs) != 1 || !strings.Contains(msgs[0], "Failed to render error template `type`") || !strings.Contains(msgs[0], "Error/parent.html") {
		t.Errorf("nested missing template log = %v", msgs)
	}

	// Missing helper error during render falls back cleanly via outputMessageSafe and clears helpers.
	helperErr := &missingHelperError{class: "Fail"}
	ctrlFailHelper := cakeerror.NewErrorController(makeReq(t, "/", nil), view.NewTemplates(fstest.MapFS{}, false))
	ctrlFailHelper.Helpers = []string{"Fail"}
	ctrlFailHelper.RenderFunc = func(context.Context, *cakeerror.ErrorController, string) (*cakehttp.Response, error) {
		return nil, helperErr
	}
	rSafeHelper := cakeerror.NewWebExceptionRenderer(helperErr, nil, cakeerror.WebRendererConfig{
		Controller: ctrlFailHelper,
		Debug:      &dbgTrue,
	})
	outHelper, err := rSafeHelper.Render(ctx)
	if err != nil || len(ctrlFailHelper.Helpers) != 0 || !strings.Contains(string(outHelper.Response.Body()), "Helper class `Fail`") {
		t.Fatalf("safe helper recovery failed: helpers=%v body=%q err=%v", ctrlFailHelper.Helpers, outHelper.Response.Body(), err)
	}

	// Exception thrown inside BeforeRender falls back safely via outputMessageSafe.
	ctrlBadBR := cakeerror.NewErrorController(makeReq(t, "/", nil), view.NewTemplates(fstest.MapFS{}, false))
	ctrlBadBR.BeforeRenderFunc = func(context.Context, *cakeerror.ErrorController) error {
		return cakehttp.NewNotFoundError("Not there, sorry")
	}
	rBR := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("Not there, sorry"), nil, cakeerror.WebRendererConfig{
		Controller: ctrlBadBR,
		Debug:      &dbgTrue,
	})
	outBR, err := rBR.Render(ctx)
	if err != nil || !strings.Contains(string(outBR.Response.Body()), "Not there, sorry") {
		t.Fatalf("beforeRender exception recovery failed: body=%q err=%v", outBR.Response.Body(), err)
	}
}

// WebExceptionRenderer resets broken layout paths, missing layouts, and
// missing controller plugins in outputMessageSafe while preserving a working
// controller's plugin templates when a different plugin is missing.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testMissingLayoutPathRenderSafe, Error/Renderer/WebExceptionRendererTest::testMissingLayoutRenderSafe, Error/Renderer/WebExceptionRendererTest::testMissingPluginRenderSafe, Error/Renderer/WebExceptionRendererTest::testMissingPluginRenderSafeWithPlugin
func TestWebRendererSafeLayoutAndPluginFallback(t *testing.T) {
	ctx := context.Background()
	dbgTrue := true

	// Missing layoutPath resets layoutPath="" and templatePath="Error".
	ctrlBadLayoutPath := cakeerror.NewErrorController(makeReq(t, "/", nil), view.NewTemplates(fstest.MapFS{}, false))
	ctrlBadLayoutPath.Helpers = []string{"Fail", "Boom"}
	called := false
	ctrlBadLayoutPath.EventManager().On("Controller.beforeRender", event.Func(func(_ context.Context, _ *event.Event) error {
		called = true
		ctrlBadLayoutPath.ViewBuilder.SetLayoutPath("boom")
		return nil
	}))
	rLP := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("Not Found"), nil, cakeerror.WebRendererConfig{
		Controller: ctrlBadLayoutPath,
		Debug:      &dbgTrue,
	})
	outLP, err := rLP.Render(ctx)
	if err != nil || !called ||
		!strings.Contains(outLP.Response.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(string(outLP.Response.Body()), "Not Found") ||
		ctrlBadLayoutPath.ViewBuilder.LayoutPath() != "" ||
		ctrlBadLayoutPath.ViewBuilder.TemplatePath() != "Error" {
		t.Fatalf("missing layoutPath recovery failed: called=%v lp=%q tp=%q err=%v", called, ctrlBadLayoutPath.ViewBuilder.LayoutPath(), ctrlBadLayoutPath.ViewBuilder.TemplatePath(), err)
	}

	// Missing layout name resets to core layout="error".
	ctrlBadLayout := cakeerror.NewErrorController(makeReq(t, "/", nil), view.NewTemplates(fstest.MapFS{}, false))
	calledLayout := false
	ctrlBadLayout.EventManager().On("Controller.beforeRender", event.Func(func(_ context.Context, _ *event.Event) error {
		calledLayout = true
		ctrlBadLayout.ViewBuilder.SetTemplatePath("Error").SetLayout("does-not-exist")
		return nil
	}))
	rL := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("Not Found"), nil, cakeerror.WebRendererConfig{
		Controller: ctrlBadLayout,
		Debug:      &dbgTrue,
	})
	outL, err := rL.Render(ctx)
	if err != nil || !calledLayout ||
		!strings.Contains(outL.Response.Header().Get("Content-Type"), "text/html") ||
		!strings.Contains(string(outL.Response.Body()), "Not Found") ||
		ctrlBadLayout.ViewBuilder.LayoutPath() != "" ||
		ctrlBadLayout.ViewBuilder.TemplatePath() != "Error" {
		t.Fatalf("missing layout recovery failed: called=%v err=%v", calledLayout, err)
	}

	// Plugin templates for TestPlugin.
	pluginTemplates := map[string]*view.Templates{
		"TestPlugin": view.NewTemplates(fstest.MapFS{
			"Error/error500.html": {Data: []byte(`<p>test plugin error500: {{.message}}</p>`)},
		}, false),
	}

	// MissingPlugin matching controller's plugin clears plugin and renders core error500.
	ctrlSamePlugin := cakeerror.NewErrorController(makeReq(t, "/", nil), view.NewTemplates(fstest.MapFS{}, false))
	ctrlSamePlugin.SetPlugin("TestPlugin")
	ctrlSamePlugin.RenderFunc = func(context.Context, *cakeerror.ErrorController, string) (*cakehttp.Response, error) {
		return nil, &cakeerror.MissingPluginError{Plugin: "TestPlugin"}
	}
	rSameP := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("Not Found"), nil, cakeerror.WebRendererConfig{
		Controller:      ctrlSamePlugin,
		PluginTemplates: pluginTemplates,
		Debug:           &dbgTrue,
	})
	outSameP, err := rSameP.Render(ctx)
	if err != nil || strings.Contains(string(outSameP.Response.Body()), "test plugin error500") || !strings.Contains(string(outSameP.Response.Body()), "Not Found") {
		t.Fatalf("same missing plugin recovery failed: body=%q err=%v", outSameP.Response.Body(), err)
	}

	// MissingPlugin for a DIFFERENT plugin preserves controller's plugin templates.
	ctrlOtherPlugin := cakeerror.NewErrorController(makeReq(t, "/", nil), view.NewTemplates(fstest.MapFS{}, false))
	ctrlOtherPlugin.SetPlugin("TestPlugin")
	ctrlOtherPlugin.RenderFunc = func(context.Context, *cakeerror.ErrorController, string) (*cakehttp.Response, error) {
		return nil, &cakeerror.MissingPluginError{Plugin: "TestPluginTwo"}
	}
	rOtherP := cakeerror.NewWebExceptionRenderer(cakehttp.NewNotFoundError("Not Found"), nil, cakeerror.WebRendererConfig{
		Controller:      ctrlOtherPlugin,
		PluginTemplates: pluginTemplates,
		Debug:           &dbgTrue,
	})
	outOtherP, err := rOtherP.Render(ctx)
	if err != nil || !strings.Contains(string(outOtherP.Response.Body()), "test plugin error500") || !strings.Contains(string(outOtherP.Response.Body()), "Not Found") {
		t.Fatalf("other missing plugin recovery failed: body=%q err=%v", outOtherP.Response.Body(), err)
	}
}
