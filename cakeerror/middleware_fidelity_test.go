package cakeerror_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

type stubRenderer struct {
	resp *cakehttp.Response
	err  error
}

func (s *stubRenderer) Render(context.Context) (*cakeerror.RenderOutput, error) {
	if s.err != nil {
		return nil, s.err
	}
	return &cakeerror.RenderOutput{Response: s.resp}, nil
}

func (s *stubRenderer) Write(context.Context, *cakeerror.RenderOutput) error { return nil }

func makeReq(t *testing.T, target string, headers map[string]string) *cakehttp.ServerRequest {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, target, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	return req
}

// Middleware supports a custom renderer factory, an explicit ExceptionTrap,
// and RedirectError responses with custom status codes and headers.
//
// Ports: Error/Middleware/ErrorHandlerMiddlewareTest::testRendererFactory, Error/Middleware/ErrorHandlerMiddlewareTest::testHandleExceptionWithExceptionTrap, Error/Middleware/ErrorHandlerMiddlewareTest::testHandleRedirectException, Error/Middleware/ErrorHandlerMiddlewareTest::testHandleRedirectExceptionHeaders
func TestMiddlewareTrapFactoryAndRedirects(t *testing.T) {
	// Renderer factory receives the error.
	var factoryErr error
	logFalse := false
	trap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Log: &logFalse,
		RendererFactory: func(err error, _ *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
			factoryErr = err
			return &stubRenderer{resp: cakehttp.NewResponse().SetStatus(http.StatusTeapot).SetBody("custom")}
		},
	})
	mw := cakeerror.NewMiddlewareWithTrap(trap)
	wantErr := errors.New("Something bad")
	resp, err := mw.Process(makeReq(t, "/", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, wantErr
	}))
	if err != nil || !errors.Is(factoryErr, wantErr) || resp.StatusCode() != http.StatusTeapot {
		t.Fatalf("factory test failed: resp=%v err=%v factoryErr=%v", resp, err, factoryErr)
	}

	// Explicit ExceptionTrap with WebExceptionRenderer.
	webTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		DefaultWeb: true,
		Log:        &logFalse,
	})
	mwWeb := cakeerror.NewMiddlewareWithTrap(webTrap)
	resp, err = mwWeb.Process(makeReq(t, "/missing", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, cakehttp.NewNotFoundError("whoops")
	}))
	if err != nil || resp.StatusCode() != 404 || !strings.Contains(string(resp.Body()), "was not found") {
		t.Fatalf("trap web render failed: status=%d err=%v body=%s", resp.StatusCode(), err, resp.Body())
	}

	// RedirectError default 302 and empty body.
	resp, err = mwWeb.Process(makeReq(t, "/", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, &routing.RedirectError{Location: "http://example.org/login"}
	}))
	if err != nil || resp.StatusCode() != 302 || len(resp.Body()) != 0 || resp.Header().Get("Location") != "http://example.org/login" {
		t.Fatalf("redirect 302 failed: status=%d loc=%q body=%q err=%v", resp.StatusCode(), resp.Header().Get("Location"), resp.Body(), err)
	}

	// RedirectError with custom 301 status and extra headers.
	resp, err = mwWeb.Process(makeReq(t, "/", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, &routing.RedirectError{
			Location: "http://example.org/login",
			Status:   301,
			Headers:  http.Header{"X-Constructor": {"yes"}, "X-Method": {"yes"}},
		}
	}))
	if err != nil || resp.StatusCode() != 301 || len(resp.Body()) != 0 ||
		resp.Header().Get("Location") != "http://example.org/login" ||
		resp.Header().Get("X-Constructor") != "yes" || resp.Header().Get("X-Method") != "yes" {
		t.Fatalf("redirect 301 headers failed: status=%d headers=%v err=%v", resp.StatusCode(), resp.Header(), err)
	}
}

// Middleware preserves the request headers for content negotiation (JSON),
// logs traces, wrapped previous causes, debug attributes, and honors SkipLog.
//
// Ports: Error/Middleware/ErrorHandlerMiddlewareTest::testHandleExceptionPreserveRequest, Error/Middleware/ErrorHandlerMiddlewareTest::testHandleExceptionLogAndTrace, Error/Middleware/ErrorHandlerMiddlewareTest::testHandleExceptionLogAndTraceWithPrevious, Error/Middleware/ErrorHandlerMiddlewareTest::testHandleExceptionSkipLog, Error/Middleware/ErrorHandlerMiddlewareTest::testHandleExceptionLogAttributes
func TestMiddlewareLoggingTraceAttributesAndJSON(t *testing.T) {
	setAppDebug(t, true)
	cakelog.Reset()
	t.Cleanup(cakelog.Reset)
	arr := &cakelog.ArrayLog{}
	if err := cakelog.SetConfig("mw_test", arr); err != nil {
		t.Fatal(err)
	}

	logTrue := true
	templates := view.NewTemplates(fstest.MapFS{}, false)

	// Preserves Accept: application/json header when RenderJSON is enabled.
	mwJSON := cakeerror.NewMiddleware(cakeerror.Config{
		Templates:  templates,
		RenderJSON: true,
		Log:        &logTrue,
	})
	resp, err := mwJSON.Process(makeReq(t, "/api/item", map[string]string{"Accept": "application/json"}), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, cakehttp.NewNotFoundError("whoops")
	}))
	if err != nil || resp.StatusCode() != 404 ||
		!strings.Contains(resp.Header().Get("Content-Type"), "application/json") ||
		!strings.Contains(string(resp.Body()), `"message": "whoops"`) {
		t.Fatalf("JSON preserve request failed: status=%d ct=%q body=%s err=%v", resp.StatusCode(), resp.Header().Get("Content-Type"), resp.Body(), err)
	}

	// Logs exception with trace, Request URL, and Referer URL (no Caused by).
	arr.Clear()
	mwTrace := cakeerror.NewMiddleware(cakeerror.Config{
		Templates: templates,
		Log:       &logTrue,
		Trace:     true,
	})
	req := makeReq(t, "/target/url", map[string]string{"Referer": "/other/path"})
	resp, err = mwTrace.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, cakeerror.WithTrace(cakehttp.NewNotFoundError("Kaboom!"))
	}))
	if err != nil || resp.StatusCode() != 404 {
		t.Fatalf("trace test status=%d err=%v", resp.StatusCode(), err)
	}
	msgs := arr.Read()
	if len(msgs) != 1 ||
		!strings.Contains(msgs[0], "Kaboom!") ||
		!strings.Contains(msgs[0], "Stack Trace:") ||
		!strings.Contains(msgs[0], "Request URL: /target/url") ||
		!strings.Contains(msgs[0], "Referer URL: /other/path") ||
		strings.Contains(msgs[0], "Caused by:") {
		t.Errorf("log and trace unexpected:\n%v", msgs)
	}

	// Logs previous wrapped exception cause.
	arr.Clear()
	prevCause := errors.New("Previous logged")
	wrapped := fmt.Errorf("Kaboom!: %w", prevCause)
	_, _ = mwTrace.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, cakeerror.WithTrace(wrapped)
	}))
	msgs = arr.Read()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Caused by:") || !strings.Contains(msgs[0], "Previous logged") {
		t.Errorf("log with previous unexpected:\n%v", msgs)
	}

	// SkipLog skips matching error type.
	arr.Clear()
	mwSkip := cakeerror.NewMiddleware(cakeerror.Config{
		Templates:         templates,
		Log:               &logTrue,
		SkipLogPredicates: []cakeerror.SkipPredicate{cakeerror.SkipErrorType[*cakehttp.HTTPError]()},
	})
	resp, err = mwSkip.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, cakehttp.NewNotFoundError("Kaboom!")
	}))
	if err != nil || resp.StatusCode() != 404 || len(arr.Read()) != 0 {
		t.Errorf("skipLog failed: status=%d logs=%v err=%v", resp.StatusCode(), arr.Read(), err)
	}

	// Logs exception attributes in debug mode.
	arr.Clear()
	mwAttrs := cakeerror.NewMiddleware(cakeerror.Config{
		Templates: templates,
		Debug:     true,
		Log:       &logTrue,
	})
	resp, err = mwAttrs.Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, &controller.MissingControllerError{Controller: "Articles"}
	}))
	if err != nil || resp.StatusCode() != 404 {
		t.Fatalf("attributes test status=%d err=%v", resp.StatusCode(), err)
	}
	msgs = arr.Read()
	if len(msgs) != 1 ||
		!strings.Contains(msgs[0], "Controller class `Articles` could not be found.") ||
		!strings.Contains(msgs[0], "Exception Attributes:") ||
		!strings.Contains(msgs[0], "'controller' => 'Articles'") ||
		!strings.Contains(msgs[0], "Request URL:") {
		t.Errorf("log attributes unexpected:\n%v", msgs)
	}
}

// Middleware dispatches Exception.beforeRender to allow response overrides,
// returns a 500 fallback when custom rendering fails, and invokes RouteLoader
// before rendering error pages.
//
// Ports: Error/Middleware/ErrorHandlerMiddlewareTest::testExceptionBeforeRenderEvent, Error/Middleware/ErrorHandlerMiddlewareTest::testHandleExceptionRenderingFails, Error/Middleware/ErrorHandlerMiddlewareTest::testRoutesLoading
func TestMiddlewareBeforeRenderFallbackAndRoutes(t *testing.T) {
	logFalse := false

	// Global Exception.beforeRender listener overrides response body.
	listener := event.Func(func(_ context.Context, ev *event.Event) error {
		ev.SetResult("Response string from event")
		return nil
	})
	event.Instance().On("Exception.beforeRender", listener)
	t.Cleanup(func() { event.Instance().Off("Exception.beforeRender", listener) })

	webTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		DefaultWeb: true,
		Log:        &logFalse,
	})
	mw := cakeerror.NewMiddlewareWithTrap(webTrap)
	resp, err := mw.Process(makeReq(t, "/", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, cakehttp.NewNotFoundError("whoops")
	}))
	if err != nil || string(resp.Body()) != "Response string from event" {
		t.Fatalf("beforeRender override failed: body=%q err=%v", resp.Body(), err)
	}
	event.Instance().Off("Exception.beforeRender", listener)

	// Failing custom renderer returns 500 "An Internal Server Error Occurred".
	failTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Log: &logFalse,
		RendererFactory: func(error, *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
			return &stubRenderer{err: errors.New("Rendering failed")}
		},
	})
	mwFail := cakeerror.NewMiddlewareWithTrap(failTrap)
	resp, err = mwFail.Process(makeReq(t, "/", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, cakehttp.NewHTTPError(http.StatusServiceUnavailable, "whoops")
	}))
	if err != nil || resp.StatusCode() != 500 || string(resp.Body()) != "An Internal Server Error Occurred" {
		t.Fatalf("failing renderer fallback = status:%d body:%q err:%v", resp.StatusCode(), resp.Body(), err)
	}

	// RouteLoader runs when an error is handled so error templates can build URLs.
	routesLoaded := false
	mwRoutes := cakeerror.NewMiddlewareWithTrap(webTrap, cakeerror.Config{
		RouteLoader: func() error {
			routesLoaded = true
			return nil
		},
	})
	_, err = mwRoutes.Process(makeReq(t, "/nope", nil), cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return nil, &routing.MissingRouteError{URL: "/nope"}
	}))
	if err != nil || !routesLoaded {
		t.Fatalf("RouteLoader not invoked: loaded=%v err=%v", routesLoaded, err)
	}
}
