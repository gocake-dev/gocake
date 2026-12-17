// Package cakeerror ports CakePHP 5's Error package: ErrorHandlerMiddleware,
// WebExceptionRenderer, ConsoleExceptionRenderer, TextExceptionRenderer,
// ErrorController, ExceptionTrap, ErrorTrap, ErrorLogger, Debugger (with
// node tree, formatters, masking, traces, excerpts, and editor URLs), and
// debug helper functions.
//
// The middleware turns an error returned along the middleware queue, or a
// panic, into a page rendered from templates: Error/error400.html for a
// client error and Error/error500.html for a server error, in the layout
// layout/error.html. The package ships all core error templates (see
// view.AddCoreTemplates), so an application has styled error pages without
// writing any, and replaces any of them by putting a file of the same name
// in its own templates/ directory.
//
// An application adds it near the front of its queue, after the middleware
// whose headers every response should carry:
//
//	queue.Add(
//		cakehttp.NewSecurityHeadersMiddleware()...,
//		cakeerror.NewMiddleware(cakeerror.Config{Templates: templates, Debug: debug}),
//		...
//	)
//
// What it does not render reaches cakehttp.Server, whose minimal page is
// the last resort: an error page asked for as JSON (unless RenderJSON or a
// Trap/RendererFactory is configured), a page whose template fails, or a
// panic in middleware before it.
package cakeerror

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"runtime/debug"
	"slices"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

//go:embed templates
var embedded embed.FS

// Templates are the core error templates: Error/error400.html,
// Error/error500.html, per-error debug templates (missing_route,
// missing_controller, missing_action, missing_template, missing_layout,
// invalid_parameter, pdo_error, etc.), layout/error.html (plain HTML, no
// stylesheet) and element/dev_error_details.html (what a debug page adds).
// The bootstrap template set has its own layout/error.html, in the default
// look, which views find before this one; an application with the default
// set (one that opts out of Bootstrap) gets the plain layout.
var Templates fs.FS = mustSub(embedded, "templates")

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		// dir is a valid path embedded above; Sub cannot fail.
		panic(err)
	}
	return sub
}

func init() { view.AddCoreTemplates(Templates) }

// ErrPanic is the error of a request whose handling panicked; the
// middleware renders it as a 500.
var ErrPanic = errors.New("panic serving request")

// Config configures the middleware.
type Config struct {
	// Templates are the application's templates, the ones its controllers
	// render; the error templates are looked up there first. Required unless
	// Trap or RendererFactory is provided.
	Templates *view.Templates
	// Debug shows what went wrong on the page: the error's own message for
	// a server error, the chain of wrapped errors with their types, and
	// the stack of a panic. Never turn it on in production.
	Debug bool
	// Logger receives server errors and panics via log/slog; slog.Default()
	// when nil.
	Logger *slog.Logger
	// Trap optionally supplies an ExceptionTrap used to log and render errors
	// (CakePHP's ErrorHandlerMiddleware($exceptionTrap)).
	Trap *ExceptionTrap
	// RendererFactory overrides the exception renderer used by the middleware.
	RendererFactory ExceptionRendererFactory
	// ErrorLogger overrides the ErrorLoggerInterface used when Log is enabled.
	ErrorLogger ErrorLoggerInterface
	// Log controls CakePHP-style exception logging via ErrorLogger / cakelog.
	// When nil and no Trap/ErrorLogger/SkipLog/Trace is set, the middleware
	// uses slog for 5xx errors and panics only.
	Log *bool
	// Trace includes stack traces in ErrorLogger output when logging errors.
	Trace bool
	// SkipLog lists sentinel errors or prototype error values whose types are
	// excluded from ErrorLogger logging.
	SkipLog []error
	// SkipLogPredicates lists custom predicates to skip logging.
	SkipLogPredicates []SkipPredicate
	// RouteLoader is called before rendering an error page if routes need to
	// be loaded (CakePHP's ErrorHandlerMiddleware::loadRoutes).
	RouteLoader func() error
	// RenderJSON makes the middleware render JSON error responses directly via
	// WebExceptionRenderer instead of returning the error to cakehttp.Server.
	RenderJSON bool
}

// Middleware renders error pages; NewMiddleware makes one.
type Middleware struct {
	event.Dispatcher
	templates       *view.Templates
	debug           bool
	logger          *slog.Logger
	trap            *ExceptionTrap
	rendererFactory ExceptionRendererFactory
	errorLogger     ErrorLoggerInterface
	log             *bool
	trace           bool
	skipLog         []error
	skipLogPreds    []SkipPredicate
	routeLoader     func() error
	renderJSON      bool
	useTrapLogging  bool
	useTrapRender   bool
}

// NewMiddleware returns the error page middleware. It panics when Templates,
// Trap, and RendererFactory are all nil and RenderJSON is false: a start-up
// programming error. When RenderJSON is true, Templates may be nil for pure
// headless JSON API applications.
func NewMiddleware(config Config) *Middleware {
	if config.Templates == nil && config.Trap == nil && config.RendererFactory == nil && !config.RenderJSON {
		panic("cakeerror: NewMiddleware without Templates")
	}
	logger := config.Logger
	if logger == nil {
		logger = slog.Default()
	}
	useTrapLogging := config.Trap != nil || config.Log != nil || config.ErrorLogger != nil || config.Trace || len(config.SkipLog) > 0 || len(config.SkipLogPredicates) > 0
	useTrapRender := config.Trap != nil || config.RendererFactory != nil || config.RenderJSON
	return &Middleware{
		templates:       config.Templates,
		debug:           config.Debug,
		logger:          logger,
		trap:            config.Trap,
		rendererFactory: config.RendererFactory,
		errorLogger:     config.ErrorLogger,
		log:             config.Log,
		trace:           config.Trace,
		skipLog:         config.SkipLog,
		skipLogPreds:    config.SkipLogPredicates,
		routeLoader:     config.RouteLoader,
		renderJSON:      config.RenderJSON,
		useTrapLogging:  useTrapLogging,
		useTrapRender:   useTrapRender,
	}
}

// NewMiddlewareWithTrap creates a Middleware backed by trap and optional extra
// Config settings (such as RouteLoader or Templates).
func NewMiddlewareWithTrap(trap *ExceptionTrap, extra ...Config) *Middleware {
	var cfg Config
	if len(extra) > 0 {
		cfg = extra[0]
	}
	cfg.Trap = trap
	return NewMiddleware(cfg)
}

func (m *Middleware) exceptionTrap() *ExceptionTrap {
	if m.trap != nil {
		return m.trap
	}
	dbg := m.debug
	return NewExceptionTrap(ExceptionTrapConfig{
		RendererFactory:   m.rendererFactory,
		DefaultWeb:        true,
		ForceJSON:         m.renderJSON && m.templates == nil,
		Templates:         m.templates,
		Logger:            m.errorLogger,
		Log:               m.log,
		SkipLog:           m.skipLog,
		SkipLogPredicates: m.skipLogPreds,
		Trace:             m.trace,
		Debug:             &dbg,
	})
}

// Process passes req on and renders the error page of an error or panic
// that comes back, ErrorHandlerMiddleware::process. RedirectErrors are turned
// directly into redirect responses without logging. A client that prefers
// JSON (cakehttp.WantsJSONError) gets the error back unrendered in default
// mode, for the server's JSON page.
func (m *Middleware) Process(req *cakehttp.ServerRequest, next cakehttp.Handler) (resp *cakehttp.Response, err error) {
	var trace string
	defer func() {
		p := recover()
		if p == nil {
			return
		}
		if p == http.ErrAbortHandler { //nolint:errorlint,err113 // net/http's sentinel panic value is compared as it documents
			panic(p)
		}
		trace = string(debug.Stack())
		m.logger.Error("panic serving request", "method", req.Method(), "target", req.RequestTarget(),
			"panic", fmt.Sprint(p), "stack", trace)
		perr := fmt.Errorf("%w: %v", ErrPanic, p)
		if e, ok := p.(error); ok {
			// panic(cakehttp.NewNotFoundError(..)) renders the 404 it
			// carries, and errors.Is sees the cause.
			perr = fmt.Errorf("%w: %w", ErrPanic, e)
		}
		resp, err = m.handleError(req, perr, trace, true)
	}()
	resp, err = next.Handle(req)
	if err == nil {
		return resp, nil
	}
	if resp != nil {
		// The response that came with the error is not sent; its stream
		// must still be released.
		_ = resp.Close()
	}
	if re, ok := errors.AsType[*routing.RedirectError](err); ok {
		return handleRedirect(re), nil
	}
	if ctxErr := req.Context().Err(); ctxErr != nil && errors.Is(err, ctxErr) {
		// The client is gone: nobody reads a page, and it is no server
		// error. The error goes on to the server unrendered.
		m.logger.Debug("request cancelled", "method", req.Method(), "target", req.RequestTarget(), "error", err.Error())
		return nil, err
	}
	return m.handleError(req, err, trace, false)
}

// HandleException logs, fires "Exception.beforeRender", and renders err for
// req (CakePHP's ErrorHandlerMiddleware::handleException).
func (m *Middleware) HandleException(req *cakehttp.ServerRequest, err error) (*cakehttp.Response, error) {
	if re, ok := errors.AsType[*routing.RedirectError](err); ok {
		return handleRedirect(re), nil
	}
	return m.handleError(req, err, "", false)
}

func handleRedirect(re *routing.RedirectError) *cakehttp.Response {
	status := re.Status
	if status < 300 || status > 399 {
		status = http.StatusFound
	}
	resp := cakehttp.NewResponse().SetStatus(status)
	h := resp.Header()
	for k, v := range re.Headers {
		h[k] = slices.Clone(v)
	}
	resp.SetLocation(re.Location)
	return resp
}

func (m *Middleware) handleError(req *cakehttp.ServerRequest, err error, panicTrace string, alreadyLogged bool) (*cakehttp.Response, error) {
	if m.routeLoader != nil {
		if lerr := m.routeLoader(); lerr != nil {
			m.logger.Warn("exception loading routes when rendering an error page", "error", lerr.Error())
		}
	}

	trap := m.exceptionTrap()
	if !alreadyLogged {
		if m.useTrapLogging {
			_ = trap.LogException(req.Context(), err, req)
		} else if status := cakehttp.ErrorStatus(err); status >= 500 {
			m.logger.Error("error serving request", "method", req.Method(), "target", req.RequestTarget(), "error", err.Error())
		}
	}

	ev, dispatchErr := m.DispatchEvent(req.Context(), "Exception.beforeRender", map[string]any{
		"exception": err,
		"request":   req,
	}, trap)
	if dispatchErr == nil && ev != nil {
		if replaced, ok := ev.Data("exception").(error); ok && replaced != nil {
			err = replaced
		}
		switch res := ev.Result().(type) {
		case *cakehttp.Response:
			if res != nil {
				return res, nil
			}
		case *RenderOutput:
			if res != nil {
				if res.Response != nil {
					return res.Response, nil
				}
				return cakehttp.NewResponse().SetStatus(http.StatusInternalServerError).SetBody(res.Text), nil
			}
		case string:
			if res != "" {
				return cakehttp.NewResponse().SetStatus(http.StatusInternalServerError).SetBody(res), nil
			}
		}
	}

	if m.useTrapRender {
		renderer := trap.Renderer(err, req)
		out, rerr := renderer.Render(req.Context())
		if rerr != nil {
			_ = trap.LogException(req.Context(), rerr, req)
			return cakehttp.NewResponse().
				SetStatus(http.StatusInternalServerError).
				SetBody("An Internal Server Error Occurred"), nil
		}
		if out != nil && out.Response != nil {
			return out.Response, nil
		}
		body := ""
		if out != nil {
			body = out.String()
		}
		return cakehttp.NewResponse().SetStatus(http.StatusInternalServerError).SetBody(body), nil
	}

	return m.render(req, err, panicTrace)
}

// ChainLink is one error of the chain a debug page shows: the error's Go
// type and its message.
type ChainLink struct {
	Type    string
	Message string
}

// render renders the page of err, or returns err when the client wants
// JSON or the page cannot be rendered (the server's page follows).
func (m *Middleware) render(req *cakehttp.ServerRequest, err error, trace string) (*cakehttp.Response, error) {
	if cakehttp.WantsJSONError(req.HTTPRequest()) {
		return nil, err
	}
	status, message, header := cakehttp.PublicError(err)
	vars := map[string]any{
		"message": message,
		"url":     req.RequestTarget(),
		"code":    status,
		"debug":   m.debug,
	}
	if m.debug {
		vars["message"] = err.Error()
		vars["chain"] = errorChain(err)
		vars["trace"] = trace
	}
	template := "error400"
	if status >= 500 {
		template = "error500"
	}
	out, rerr := view.NewBuilder().
		SetTemplatePath("Error").
		SetTemplate(template).
		SetLayout("error").
		SetVars(vars, false).
		Build(m.templates, req).
		Render(req.Context())
	if rerr != nil {
		m.logger.Error("error rendering the error page", "target", req.RequestTarget(), "error", rerr.Error())
		return nil, err
	}
	resp := cakehttp.NewResponse().SetStatus(status).SetBody(out)
	h := resp.Header()
	for k, v := range header {
		h[k] = slices.Clone(v)
	}
	h.Set("X-Content-Type-Options", "nosniff")
	if status == http.StatusRequestEntityTooLarge {
		// The rest of an oversized body is not read; the connection
		// cannot be reused.
		h.Set("Connection", "close")
	}
	return resp, nil
}

// errorChain lists err and the errors it wraps, depth first, as a debug
// page shows them.
func errorChain(err error) []ChainLink {
	var chain []ChainLink
	var walk func(error)
	walk = func(e error) {
		if e == nil || len(chain) >= 32 {
			return
		}
		chain = append(chain, ChainLink{Type: fmt.Sprintf("%T", e), Message: e.Error()})
		switch u := e.(type) { //nolint:errorlint // the wrapping interfaces are inspected one level at a time on purpose
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, w := range u.Unwrap() {
				walk(w)
			}
		}
	}
	walk(err)
	return chain
}
