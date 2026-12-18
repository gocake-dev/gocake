package cakeerror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"reflect"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// CustomExceptionHandler handles a specific exception method on a
// WebExceptionRenderer (Go equivalent of subclassing WebExceptionRenderer and
// defining a method matching the mangled exception name).
type CustomExceptionHandler func(ctx context.Context, err error) (*cakehttp.Response, string, error)

// WebRendererConfig configures a WebExceptionRenderer.
type WebRendererConfig struct {
	// Templates provides application templates (core error templates are
	// always available as fallback). When nil, an empty template set backed by
	// core templates is used.
	Templates *view.Templates
	// Debug overrides core.AppConfig().Read("debug") when non-nil.
	Debug *bool
	// Stdout is the writer used by Write() (defaults to os.Stdout).
	Stdout io.Writer
	// Controller explicitly supplies the ErrorController to use.
	Controller *ErrorController
	// ControllerResolver resolves plugin/prefix ErrorControllers.
	ControllerResolver *ErrorControllerResolver
	// RouterRequest is a fallback request (or routing params source) when req
	// is nil or has no routing params attribute.
	RouterRequest *cakehttp.ServerRequest
	// CustomHandlers maps mangled exception method names (e.g.
	// "missingWidgetThing") to custom renderer functions.
	CustomHandlers map[string]CustomExceptionHandler
	// ExceptionHTTPCodes optionally maps non-StatusCoder error types to HTTP
	// status codes.
	ExceptionHTTPCodes map[reflect.Type]int
	// PluginTemplates maps plugin names to their view.Templates sets.
	PluginTemplates map[string]*view.Templates
	// Trace carries an optional pre-captured panic stack string for templates.
	Trace string
	// ForceJSON always renders JSON error responses regardless of the request's
	// Accept header (used by headless API middleware when RenderJSON is true
	// and Templates is nil).
	ForceJSON bool
	// Log is the cakelog.Log instance for internal rendering warnings (scope
	// "cake.error"); defaults to the global cakelog facade.
	Log *cakelog.Log
}

// WebExceptionRenderer renders exceptions as HTTP responses using an
// ErrorController, HTML/JSON views, per-error debug templates, and safe
// fallbacks (CakePHP's Cake\Error\Renderer\WebExceptionRenderer).
type WebExceptionRenderer struct {
	err        error
	request    *cakehttp.ServerRequest
	controller *ErrorController
	templates  *view.Templates
	template   string
	method     string
	config     WebRendererConfig
}

// NewWebExceptionRenderer creates a WebExceptionRenderer for err and req.
func NewWebExceptionRenderer(err error, req *cakehttp.ServerRequest, cfg ...WebRendererConfig) *WebExceptionRenderer {
	var c WebRendererConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	debug := isDebugEnabled()
	if c.Debug != nil {
		debug = *c.Debug
	}
	templates := c.Templates
	if templates == nil {
		templates = view.NewTemplates(emptyFS{}, debug)
	}

	resolvedReq := resolveWebRequest(req, c.RouterRequest)

	r := &WebExceptionRenderer{
		err:       err,
		request:   resolvedReq,
		templates: templates,
		config:    c,
	}
	r.controller = r.buildController(resolvedReq)
	return r
}

func resolveWebRequest(req, routerReq *cakehttp.ServerRequest) *cakehttp.ServerRequest {
	if req == nil {
		if routerReq != nil {
			req = routerReq
		} else {
			req, _ = cakehttp.NewServerRequestFromConfig(cakehttp.ServerRequestConfig{
				Method: http.MethodGet,
				URL:    "/",
			})
		}
	}
	if !requestHasControllerParam(req) && routerReq != nil {
		if params, ok := routerReq.Attribute("params"); ok && params != nil {
			req = req.WithAttribute("params", params)
		}
	}
	return req
}

func (r *WebExceptionRenderer) buildController(req *cakehttp.ServerRequest) *ErrorController {
	if r.config.Controller != nil {
		ctrl := r.config.Controller
		if ctrl.Request == nil {
			ctrl.Request = req
		}
		if ctrl.Templates == nil {
			ctrl.Templates = r.templates
		}
		if ctrl.ViewBuilder == nil {
			ctrl.ViewBuilder = view.NewBuilder().SetTemplatePath("Error").SetLayout("error")
		}
		if ctrl.Response == nil {
			ctrl.Response = cakehttp.NewResponse()
		}
		return ctrl
	}
	if r.config.ControllerResolver != nil {
		ctrl, err := r.config.ControllerResolver.Resolve(req, r.templates)
		if err == nil && ctrl != nil {
			if serr := ctrl.StartupProcess(req.Context()); serr == nil {
				return ctrl
			} else {
				r.logWarning(req.Context(), fmt.Sprintf("Failed to construct or call startup() on the resolved ErrorController: %v", serr))
			}
		} else if err != nil {
			r.logWarning(req.Context(), fmt.Sprintf("Failed to construct or call startup() on the resolved ErrorController: %v", err))
		}
	}
	return NewErrorController(req, r.templates)
}

func (r *WebExceptionRenderer) debugMode() bool {
	if r.config.Debug != nil {
		return *r.config.Debug
	}
	return isDebugEnabled()
}

// Controller returns the ErrorController instance used by this renderer.
func (r *WebExceptionRenderer) Controller() *ErrorController { return r.controller }

// SetController replaces the ErrorController instance.
func (r *WebExceptionRenderer) SetController(c *ErrorController) { r.controller = c }

// Error returns the error being rendered.
func (r *WebExceptionRenderer) Error() error { return r.err }

// Request returns the resolved ServerRequest.
func (r *WebExceptionRenderer) Request() *cakehttp.ServerRequest { return r.request }

// Template returns the resolved template name after Render (or "" before).
func (r *WebExceptionRenderer) Template() string { return r.template }

// Method returns the mangled exception method name after Render (or "" before).
func (r *WebExceptionRenderer) Method() string { return r.method }

// HTTPCode resolves the HTTP status code for err (CakePHP's
// WebExceptionRenderer::getHttpCode).
func (r *WebExceptionRenderer) HTTPCode(err error) int {
	if err == nil {
		return http.StatusInternalServerError
	}
	if sc, ok := errors.AsType[cakehttp.StatusCoder](err); ok {
		if code := sc.StatusCode(); code > 0 {
			return code
		}
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return http.StatusRequestEntityTooLarge
	}
	if len(r.config.ExceptionHTTPCodes) > 0 {
		for _, cur := range unwrapChain(err) {
			if code, ok := r.config.ExceptionHTTPCodes[reflect.TypeOf(cur)]; ok {
				return code
			}
		}
	}
	return http.StatusInternalServerError
}

// MethodName derives the camelCase exception method name from err's Go type
// without mangling names that do not end in "Exception" or "Error"
// (CakePHP's WebExceptionRenderer::_method).
func (r *WebExceptionRenderer) MethodName(err error) string {
	if err == nil {
		return "error500"
	}
	if mt, ok := errors.AsType[*view.MissingTemplateError](err); ok && mt.Layout {
		return "missingLayout"
	}
	target := err
	if te, ok := err.(*TracedError); ok && te.Err != nil { //nolint:errorlint // unwrap outer trace wrapper
		target = te.Err
	}
	name := fmt.Sprintf("%T", target)
	name = strings.TrimPrefix(name, "*")
	if dot := strings.LastIndex(name, "."); dot >= 0 {
		name = name[dot+1:]
	}
	// Standard library generic error structs have no specific template name.
	if name == "errorString" || name == "wrapError" || name == "joinError" {
		return "error500"
	}
	if strings.HasSuffix(name, "Exception") {
		name = strings.TrimSuffix(name, "Exception")
	} else if strings.HasSuffix(name, "Error") {
		name = strings.TrimSuffix(name, "Error")
	}
	if name == "" {
		return "error500"
	}
	return utility.Variable(name)
}

// Message returns the display message for err and code according to debug mode
// (CakePHP's WebExceptionRenderer::_message).
func (r *WebExceptionRenderer) Message(err error, code int) string {
	if err == nil {
		return cakehttp.GenericErrorMessage
	}
	if r.debugMode() {
		return err.Error()
	}
	if he, ok := errors.AsType[*cakehttp.HTTPError](err); ok && he.Code == code {
		if he.Message != "" {
			return he.Message
		}
		return http.StatusText(code)
	}
	if code < 500 {
		if code == http.StatusNotFound {
			return "Not Found"
		}
		if text := http.StatusText(code); text != "" {
			return text
		}
		return "Not Found"
	}
	return cakehttp.GenericErrorMessage
}

// TemplateName chooses the template name for err, method, and code (CakePHP's
// WebExceptionRenderer::_template).
func (r *WebExceptionRenderer) TemplateName(err error, method string, code int) string {
	if _, isHTTP := errors.AsType[*cakehttp.HTTPError](err); isHTTP || !r.debugMode() {
		if code < 500 {
			r.template = "error400"
		} else {
			r.template = "error500"
		}
		return r.template
	}
	if _, isQuery := errors.AsType[*database.QueryError](err); isQuery {
		r.template = "pdo_error"
		return r.template
	}
	r.template = method
	return r.template
}

// Render builds the HTTP error response for r.err (CakePHP's
// WebExceptionRenderer::render).
func (r *WebExceptionRenderer) Render(ctx context.Context) (*RenderOutput, error) {
	code := r.HTTPCode(r.err)
	method := r.MethodName(r.err)
	r.method = method
	template := r.TemplateName(r.err, method, code)

	// Subclass / custom handler methods run BEFORE debug/template coercion and
	// still fire Controller.shutdown (CakePHP's _customMethod).
	if handler, ok := r.config.CustomHandlers[method]; ok && handler != nil {
		resp, body, err := handler(ctx, r.err)
		if err != nil {
			return nil, err
		}
		if resp == nil {
			resp = r.controller.Response.SetStatus(code).SetBody(body)
		}
		r.controller.Response = resp
		_ = r.controller.ShutdownProcess(ctx)
		return &RenderOutput{Response: r.controller.Response}, nil
	}

	resp := cakehttp.NewResponse().SetStatus(code)
	if he, ok := errors.AsType[*cakehttp.HTTPError](r.err); ok && he.Code == code {
		h := resp.Header()
		for k, v := range he.Headers {
			h[k] = slices.Clone(v)
		}
	}
	resp.Header().Set("X-Content-Type-Options", "nosniff")
	if code == http.StatusRequestEntityTooLarge {
		resp.Header().Set("Connection", "close")
	}
	r.controller.Response = resp

	message := r.Message(r.err, code)
	urlTarget := "/"
	if r.request != nil {
		urlTarget = r.request.RequestTarget()
	}
	debug := r.debugMode()

	// JSON response path when client negotiates JSON (Accept: application/json or _ext=json)
	// or when configured in template-free headless JSON API mode (Templates == nil).
	if r.wantsJSON() {
		payload := map[string]any{
			"message": message,
			"url":     urlTarget,
			"code":    code,
		}
		if r.request != nil {
			if reqID := cakehttp.RequestID(r.request.Context()); reqID != "" {
				payload["request_id"] = reqID
			}
		}
		// A client error that carries validation errors (a
		// validation.FailedError, an unhandled orm.PersistenceFailedError)
		// lists them by field, as the scaffold's 422 does.
		if code >= 400 && code < 500 {
			if carrier, ok := errors.AsType[validation.ErrorsCarrier](r.err); ok {
				if errs := carrier.ValidationErrors(); len(errs) > 0 {
					payload["errors"] = errs
				}
			}
		}
		if debug {
			file, line := ErrorFileLine(r.err)
			if file != "" {
				payload["file"] = file
				payload["line"] = line
			}
		}
		encoded, jerr := json.MarshalIndent(payload, "", "    ")
		if jerr != nil {
			return nil, jerr
		}
		r.controller.Response.Header().Set("Content-Type", "application/json")
		r.controller.Response.SetBody(string(encoded))
		_ = r.controller.ShutdownProcess(ctx)
		return &RenderOutput{Response: r.controller.Response}, nil
	}

	vars := map[string]any{
		"message": message,
		"url":     urlTarget,
		"code":    code,
		"debug":   debug,
		"error":   r.err,
	}
	if debug {
		vars["chain"] = errorChain(r.err)
		vars["trace"] = r.config.Trace
		file, line := ErrorFileLine(r.err)
		if file != "" {
			vars["file"] = file
			vars["line"] = line
		}
		r.populateDebugVars(vars)
	}
	r.controller.ViewBuilder.SetVars(vars, true)

	outResp, err := r.outputMessage(ctx, template, false)
	if err != nil {
		return nil, err
	}
	return &RenderOutput{Response: outResp}, nil
}

func (r *WebExceptionRenderer) wantsJSON() bool {
	if r.config.ForceJSON {
		return true
	}
	if r.request == nil {
		return false
	}
	if requestExt(r.request) == "json" {
		return true
	}
	if r.request.HTTPRequest() != nil && cakehttp.WantsJSONError(r.request.HTTPRequest()) {
		return true
	}
	return false
}

func (r *WebExceptionRenderer) populateDebugVars(vars map[string]any) {
	if attrs := ExtractAttributes(r.err); len(attrs) > 0 {
		maps.Copy(vars, attrs)
	}
	if mc, ok := errors.AsType[*controller.MissingControllerError](r.err); ok {
		className := utility.Camelize(mc.Controller, "_")
		if !strings.HasSuffix(className, "Controller") {
			className += "Controller"
		}
		vars["controllerClass"] = className
		if mc.Plugin != "" {
			vars["pluginDot"] = mc.Plugin + "."
		}
	}
	if ma, ok := errors.AsType[*controller.MissingActionError](r.err); ok {
		vars["class"] = ma.Controller
		vars["action"] = ma.Action
	}
	if qe, ok := errors.AsType[*database.QueryError](r.err); ok {
		vars["query"] = qe.QueryString()
	}
	if plugin, ok := vars["plugin"].(string); ok && plugin != "" {
		vars["pluginDot"] = plugin + "."
	}
}

func (r *WebExceptionRenderer) outputMessage(ctx context.Context, template string, skipControllerCheck bool) (*cakehttp.Response, error) {
	ctrl := r.controller

	// Check matching method on ErrorController first.
	if !skipControllerCheck && ctrl.Methods != nil {
		if fn, ok := ctrl.Methods[r.method]; ok && fn != nil {
			ctrl.ViewBuilder.SetTemplate(r.method)
			resp, err := fn(ctx, ctrl, r.err)
			if err != nil {
				return r.handleRenderError(ctx, r.method, false, err)
			}
			if resp != nil {
				ctrl.Response = resp
				_ = ctrl.ShutdownProcess(ctx)
				return ctrl.Response, nil
			}
			return r.renderControllerTemplate(ctx, ctrl.ViewBuilder.Template(), false)
		}
	}

	isOptional := template == r.method && template != "error400" && template != "error500"
	return r.renderControllerTemplate(ctx, template, isOptional)
}

func (r *WebExceptionRenderer) renderControllerTemplate(ctx context.Context, template string, isOptional bool) (*cakehttp.Response, error) {
	ctrl := r.controller
	ctrl.ViewBuilder.SetTemplate(template)

	if err := ctrl.BeforeRender(ctx); err != nil {
		return r.handleRenderError(ctx, template, isOptional, err)
	}

	var rendered string
	var err error
	if ctrl.RenderFunc != nil {
		var resp *cakehttp.Response
		resp, err = ctrl.RenderFunc(ctx, ctrl, template)
		if err == nil && resp != nil {
			ctrl.Response = resp
			_ = ctrl.ShutdownProcess(ctx)
			return ctrl.Response, nil
		}
	} else {
		fileTmpl := templateFileName(template)
		ctrl.ViewBuilder.SetTemplate(fileTmpl)
		templates := r.templatesForController(ctrl)
		rendered, err = ctrl.ViewBuilder.Build(templates, r.request).Render(ctx)
		// Restore logical template name on ViewBuilder so callers inspecting
		// ViewBuilder.Template() see "error400"/"missingAction"/etc.
		ctrl.ViewBuilder.SetTemplate(template)
	}

	if err != nil {
		return r.handleRenderError(ctx, template, isOptional, err)
	}

	ctrl.Response.SetBody(rendered)
	if ctrl.Response.Header().Get("Content-Type") == "" {
		ctrl.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
	}
	_ = ctrl.ShutdownProcess(ctx)
	return ctrl.Response, nil
}

func (r *WebExceptionRenderer) handleRenderError(ctx context.Context, template string, isOptional bool, err error) (*cakehttp.Response, error) {
	ctrl := r.controller

	if mt, ok := errors.AsType[*view.MissingTemplateError](err); ok {
		underscored := utility.Underscore(template)
		isOptionalMissing := isOptional && !mt.Layout && strings.Contains(mt.File, underscored)
		if !isOptionalMissing {
			r.logWarning(ctx, fmt.Sprintf("MissingTemplateException - Failed to render error template `%s`. Error: %s", template, mt.Error()))
		}
		if mt.Layout || strings.Contains(mt.File, "error500") {
			return r.outputMessageSafe(ctx, "error500")
		}
		_, prefix := requestPluginPrefix(r.request)
		if (template == "error400" || template == "error500") && (prefix != "" || ctrl.Plugin != "") {
			return r.outputMessageSafe(ctx, template)
		}
		return r.outputMessage(ctx, "error500", true)
	}

	if mp, ok := errors.AsType[*MissingPluginError](err); ok {
		r.logWarning(ctx, fmt.Sprintf("MissingPluginException - Failed to render error template `%s`. Error: %s", template, mp.Error()))
		if mp.Plugin != "" && mp.Plugin == ctrl.Plugin {
			ctrl.SetPlugin("")
		}
		return r.outputMessageSafe(ctx, "error500")
	}

	r.logWarning(ctx, fmt.Sprintf("Failed to render error template `%s`. Error: %v", template, err))
	safeResp, safeErr := r.outputMessageSafe(ctx, "error500")
	if safeErr != nil {
		return nil, err
	}
	return safeResp, nil
}

func (r *WebExceptionRenderer) outputMessageSafe(ctx context.Context, template string) (*cakehttp.Response, error) {
	ctrl := r.controller
	ctrl.Helpers = nil
	ctrl.ViewBuilder.SetLayoutPath("").SetTemplatePath("Error").SetLayout("error").SetTemplate(template)

	templates := r.safeTemplatesForController(ctrl)
	rendered, err := ctrl.ViewBuilder.Build(templates, r.request).Render(ctx)
	if err != nil {
		return nil, err
	}
	ctrl.Response.Header().Set("Content-Type", "text/html; charset=utf-8")
	ctrl.Response.SetBody(rendered)
	_ = ctrl.ShutdownProcess(ctx)
	return ctrl.Response, nil
}

func (r *WebExceptionRenderer) templatesForController(ctrl *ErrorController) *view.Templates {
	if ctrl.Plugin != "" && r.config.PluginTemplates != nil {
		if pt, ok := r.config.PluginTemplates[ctrl.Plugin]; ok && pt != nil {
			return pt
		}
	}
	if ctrl.Templates != nil {
		return ctrl.Templates
	}
	return r.templates
}

func (r *WebExceptionRenderer) safeTemplatesForController(ctrl *ErrorController) *view.Templates {
	if ctrl.Plugin != "" && r.config.PluginTemplates != nil {
		if pt, ok := r.config.PluginTemplates[ctrl.Plugin]; ok && pt != nil {
			return pt
		}
	}
	// Core embedded templates (Error/error400.html, Error/error500.html,
	// layout/error.html) without custom helpers that might have caused the error.
	return view.NewTemplates(emptyFS{}, r.debugMode())
}

func (r *WebExceptionRenderer) logWarning(ctx context.Context, msg string) {
	scope := cakelog.Scope("cake.error")
	if r.config.Log != nil {
		_, _ = r.config.Log.Warning(ctx, msg, scope)
		return
	}
	_, _ = cakelog.Warning(ctx, msg, scope)
}

// Write outputs the rendered response body to the configured stdout writer
// (CakePHP's WebExceptionRenderer::write).
func (r *WebExceptionRenderer) Write(ctx context.Context, output *RenderOutput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if output == nil {
		return nil
	}
	w := r.config.Stdout
	if w == nil {
		w = os.Stdout
	}
	_, err := io.WriteString(w, output.String())
	return err
}

func templateFileName(name string) string {
	switch name {
	case "error400", "error500", "pdo_error":
		return name
	default:
		return utility.Underscore(name)
	}
}

type emptyFS struct{}

func (emptyFS) Open(string) (fs.File, error) { return nil, fs.ErrNotExist }
