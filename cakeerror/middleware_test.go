package cakeerror_test

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/view"
)

// run passes a GET of target through the middleware to a handler that
// does what fail says, and returns the response, the log and the error.
func run(t *testing.T, config cakeerror.Config, target, accept string, fail func() (*cakehttp.Response, error)) (*cakehttp.Response, string, error) {
	t.Helper()
	var log bytes.Buffer
	config.Logger = slog.New(slog.NewTextHandler(&log, nil))
	if config.Templates == nil {
		config.Templates = view.NewTemplates(fstest.MapFS{}, false)
	}
	r := httptest.NewRequest(http.MethodGet, target, nil)
	if accept != "" {
		r.Header.Set("Accept", accept)
	}
	req, err := cakehttp.ReadServerRequest(r, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := cakeerror.NewMiddleware(config).Process(req, cakehttp.HandlerFunc(func(*cakehttp.ServerRequest) (*cakehttp.Response, error) {
		return fail()
	}))
	return resp, log.String(), err
}

func body(t *testing.T, resp *cakehttp.Response, err error) string {
	t.Helper()
	if err != nil {
		t.Fatalf("want a rendered page, got error %v", err)
	}
	return string(resp.Body())
}

// A request that succeeds passes through untouched and nothing is logged:
// the middleware costs nothing on the normal path.
//
// Ports: Error/Middleware/ErrorHandlerMiddlewareTest::testNoErrorResponse
func TestNoErrorResponse(t *testing.T) {
	ok := cakehttp.NewResponse().SetBody("fine")
	resp, log, err := run(t, cakeerror.Config{}, "/", "", func() (*cakehttp.Response, error) { return ok, nil })
	if err != nil || resp != ok {
		t.Fatalf("got %v, %v; want the handler's response", resp, err)
	}
	if log != "" {
		t.Errorf("logged %q for a request that succeeded", log)
	}
}

// A not-found error becomes a 404 page in the default look: CakePHP's
// wording with the request target, one h1, the embedded Bootstrap
// stylesheet and the application's theme stylesheet after it (the
// bootstrap template set's error layout), so an application's error pages
// need no template of its own.
//
// Ports: Error/Middleware/ErrorHandlerMiddlewareTest::testHandleException, Error/Renderer/WebExceptionRendererTest::testError400
func TestHandleNotFound(t *testing.T) {
	templates := view.NewTemplates(fstest.MapFS{}, false).UseTemplateSet(view.TemplateSetBootstrap)
	resp, log, err := run(t, cakeerror.Config{Templates: templates}, "/posts/view/1000", "", func() (*cakehttp.Response, error) {
		return nil, cakehttp.NewNotFoundError("Custom message")
	})
	page := body(t, resp, err)
	if resp.StatusCode() != 404 {
		t.Errorf("status %d, want 404", resp.StatusCode())
	}
	for _, want := range []string{
		`<h1 class="h2">Custom message</h1>`,
		"<strong>'/posts/view/1000'</strong> was not found on this server.",
		`<link rel="stylesheet" href="` + view.BootstrapCSS + `">
  <link rel="stylesheet" href="/css/style.css">`,
		`<html lang="en">`,
		`<title>Custom message</title>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q:\n%s", want, page)
		}
	}
	if n := strings.Count(page, "<h1"); n != 1 {
		t.Errorf("%d h1 elements, want 1", n)
	}
	if strings.Contains(page, "Details") {
		t.Errorf("a production page shows the debug details:\n%s", page)
	}
	if log != "" {
		t.Errorf("a client error was logged: %q", log)
	}
	if got := resp.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options %q, want nosniff", got)
	}
}

// The request target is user input written into the page; it must come
// out escaped, or a crafted URL is a script on the error page.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testError400NoInjection
func TestError400NoInjection(t *testing.T) {
	target := "/pages/%3Cspan%20id=333%3Epink%3C/span%3E%3Cscript%3Ewindow.alert(t);%3C/script%3E"
	resp, _, err := run(t, cakeerror.Config{}, target, "", func() (*cakehttp.Response, error) {
		return nil, cakehttp.NewNotFoundError("Custom message")
	})
	page := body(t, resp, err)
	if strings.Contains(page, "<script>") || strings.Contains(page, "alert(t);</script>") {
		t.Errorf("the request target reached the page unescaped:\n%s", page)
	}
}

// A server error shows CakePHP's generic sentence and nothing of the
// error itself in production, and the error is logged for the operator.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testError500Message, Error/Renderer/WebExceptionRendererTest::testUnknownExceptionInProduction
func TestServerErrorInProduction(t *testing.T) {
	resp, log, err := run(t, cakeerror.Config{}, "/", "", func() (*cakehttp.Response, error) {
		return nil, errors.New("foul ball")
	})
	page := body(t, resp, err)
	if resp.StatusCode() != 500 {
		t.Errorf("status %d, want 500", resp.StatusCode())
	}
	if !strings.Contains(page, `<h1 class="h2">An Internal Error Has Occurred.</h1>`) ||
		!strings.Contains(page, "An Internal Error Has Occurred.</p>") {
		t.Errorf("page lacks the generic message:\n%s", page)
	}
	if strings.Contains(page, "foul ball") {
		t.Errorf("the error's text reached a production page:\n%s", page)
	}
	if !strings.Contains(log, "foul ball") {
		t.Errorf("the server error was not logged: %q", log)
	}
}

// With debug on, the developer sees the error itself and the chain of
// errors it wraps, with their types, on the styled page.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testUnknownExceptionTypeWithNoCodeIsA500
func TestServerErrorInDebug(t *testing.T) {
	cause := &fs.PathError{Op: "open", Path: "x.db", Err: fs.ErrNotExist}
	resp, _, err := run(t, cakeerror.Config{Debug: true}, "/", "", func() (*cakehttp.Response, error) {
		return nil, fmt.Errorf("foul ball: %w", cause)
	})
	page := body(t, resp, err)
	if resp.StatusCode() != 500 {
		t.Errorf("status %d, want 500", resp.StatusCode())
	}
	for _, want := range []string{"foul ball: open x.db: file does not exist", "<code>*fmt.wrapError</code>", "<code>*fs.PathError</code>", "Details"} {
		if !strings.Contains(page, want) {
			t.Errorf("debug page lacks %q:\n%s", want, page)
		}
	}
	if strings.Contains(page, "style=") || strings.Contains(page, "<style") {
		t.Errorf("the debug page has inline styles:\n%s", page)
	}
}

// The headers an HTTP error carries (Allow for 405) are sent with its page.
//
// Ports: Error/Renderer/WebExceptionRendererTest::testExceptionResponseHeader
func TestExceptionResponseHeader(t *testing.T) {
	resp, _, err := run(t, cakeerror.Config{}, "/", "", func() (*cakehttp.Response, error) {
		e := cakehttp.NewHTTPError(405, "Only allowing POST and DELETE")
		e.Headers = http.Header{"Allow": {"POST, DELETE"}}
		return nil, e
	})
	page := body(t, resp, err)
	if got := resp.Header().Get("Allow"); got != "POST, DELETE" {
		t.Errorf("Allow %q, want the error's header", got)
	}
	if !strings.Contains(page, "<strong>Error: </strong>Only allowing POST and DELETE</p>") {
		t.Errorf("a client error other than 404 shows its message:\n%s", page)
	}
}

// The headers of an HTTPError are sent even when it has no message, and
// a server error raised as an HTTPError shows its own message in
// production: it was written for the client (WebExceptionRenderer replaces
// only the messages of other exceptions). The page gets copies of the
// header values, so changing the response leaves the error as it was.
func TestHTTPErrorHeadersAndServerMessage(t *testing.T) {
	allow := &cakehttp.HTTPError{Code: 405, Headers: http.Header{"Allow": make([]string, 1, 4)}}
	allow.Headers["Allow"][0] = "GET"
	resp, _, err := run(t, cakeerror.Config{}, "/", "", func() (*cakehttp.Response, error) { return nil, allow })
	page := body(t, resp, err)
	if resp.StatusCode() != 405 || resp.Header().Get("Allow") != "GET" {
		t.Errorf("got %d, Allow %q; want 405 with the error's Allow", resp.StatusCode(), resp.Header().Get("Allow"))
	}
	if !strings.Contains(page, "Method Not Allowed") {
		t.Errorf("a 405 without a message shows the status text:\n%s", page)
	}
	resp.Header().Add("Allow", "POST")
	if got := allow.Headers["Allow"][:cap(allow.Headers["Allow"])][1]; got != "" || len(allow.Headers["Allow"]) != 1 {
		t.Errorf("adding to the response changed the error's header: %q", got)
	}

	down := cakehttp.NewHTTPError(503, "Down for maintenance")
	down.Headers = http.Header{"Retry-After": {"120"}}
	resp, _, err = run(t, cakeerror.Config{}, "/", "", func() (*cakehttp.Response, error) { return nil, down })
	page = body(t, resp, err)
	if resp.StatusCode() != 503 || resp.Header().Get("Retry-After") != "120" {
		t.Errorf("got %d, Retry-After %q; want 503 with 120", resp.StatusCode(), resp.Header().Get("Retry-After"))
	}
	if !strings.Contains(page, `<h1 class="h2">Down for maintenance</h1>`) {
		t.Errorf("a 503 HTTPError shows its message in production:\n%s", page)
	}
}

// A panic is a 500 page, logged with its stack; the stack is on the page
// only with debug on.
func TestPanicIsAServerErrorPage(t *testing.T) {
	for _, debug := range []bool{false, true} {
		resp, log, err := run(t, cakeerror.Config{Debug: debug}, "/", "", func() (*cakehttp.Response, error) {
			panic("kaboom")
		})
		page := body(t, resp, err)
		if resp.StatusCode() != 500 {
			t.Errorf("debug %v: status %d, want 500", debug, resp.StatusCode())
		}
		if !strings.Contains(log, "kaboom") || !strings.Contains(log, "goroutine") {
			t.Errorf("debug %v: the panic and its stack were not logged: %q", debug, log)
		}
		if got := strings.Contains(page, "goroutine"); got != debug {
			t.Errorf("debug %v: stack on the page %v:\n%s", debug, got, page)
		}
	}
}

// A client that asks for JSON gets the error back, for the server's JSON
// page; the HTML templates are not for it.
func TestJSONClientsGetTheErrorBack(t *testing.T) {
	want := cakehttp.NewNotFoundError("gone")
	resp, _, err := run(t, cakeerror.Config{}, "/", "application/json", func() (*cakehttp.Response, error) { return nil, want })
	if resp != nil || !errors.Is(err, want) {
		t.Errorf("got %v, %v; want the error back", resp, err)
	}
}

// The application's own templates win over the core ones, so a project
// restyles its error pages by adding files, never by editing the framework.
func TestApplicationTemplatesWin(t *testing.T) {
	app := fstest.MapFS{
		"layout/error.html":   {Data: []byte(`<main>{{fetch "content"}}</main>`)},
		"Error/error400.html": {Data: []byte(`<h1>Lost: {{.url}}</h1>`)},
	}
	resp, _, err := run(t, cakeerror.Config{Templates: view.NewTemplates(app, false)}, "/x", "", func() (*cakehttp.Response, error) {
		return nil, cakehttp.NewNotFoundError("")
	})
	if page := body(t, resp, err); page != "<main><h1>Lost: /x</h1></main>" {
		t.Errorf("page %q, want the application's templates", page)
	}
}

// When the error page itself cannot be rendered, the original error goes
// back up for the server's minimal page, and the rendering failure is
// logged; the client still gets the right status.
func TestRenderingFailsReturnsTheError(t *testing.T) {
	app := fstest.MapFS{"Error/error500.html": {Data: []byte(`{{element "no_such_element"}}`)}}
	want := errors.New("db down")
	resp, log, err := run(t, cakeerror.Config{Templates: view.NewTemplates(app, false)}, "/", "", func() (*cakehttp.Response, error) {
		return nil, want
	})
	if resp != nil || !errors.Is(err, want) {
		t.Errorf("got %v, %v; want the original error back", resp, err)
	}
	if !strings.Contains(log, "error rendering the error page") {
		t.Errorf("the rendering failure was not logged: %q", log)
	}
}

// The bootstrap set's error layout links the stylesheet view.Assets
// serves; a Bootstrap upgrade that changes the path must change the layout
// too.
func TestBootstrapErrorLayoutLinksTheEmbeddedBootstrap(t *testing.T) {
	templates := view.NewTemplates(fstest.MapFS{}, false).UseTemplateSet(view.TemplateSetBootstrap)
	resp, _, err := run(t, cakeerror.Config{Templates: templates}, "/", "", func() (*cakehttp.Response, error) {
		return nil, errors.New("boom")
	})
	if page := body(t, resp, err); !strings.Contains(page, `href="`+view.BootstrapCSS+`"`) {
		t.Errorf("the error page does not link %s:\n%s", view.BootstrapCSS, page)
	}
	if _, err := fs.Stat(view.Assets(), strings.TrimPrefix(view.BootstrapCSS, "/")); err != nil {
		t.Errorf("view.Assets has no %s: %v", view.BootstrapCSS, err)
	}
}

// An application that opts out of the default look (it serves no
// view.Assets and keeps the default template set) gets error pages that
// link no stylesheet at all: nothing points at Bootstrap files it does
// not serve, and its own layout/error.html is the place to add its look.
func TestDefaultSetErrorPagesLinkNoBootstrap(t *testing.T) {
	for _, code := range []int{404, 500} {
		resp, _, err := run(t, cakeerror.Config{}, "/x", "", func() (*cakehttp.Response, error) {
			if code == 404 {
				return nil, cakehttp.NewNotFoundError("")
			}
			return nil, errors.New("boom")
		})
		page := body(t, resp, err)
		if resp.StatusCode() != code {
			t.Errorf("status %d, want %d", resp.StatusCode(), code)
		}
		if strings.Contains(page, "<link") || strings.Contains(page, "bootstrap") {
			t.Errorf("a %d page of the default set links a stylesheet:\n%s", code, page)
		}
		if !strings.Contains(page, "<main>") {
			t.Errorf("a %d page is not in the plain core layout:\n%s", code, page)
		}
	}
}
