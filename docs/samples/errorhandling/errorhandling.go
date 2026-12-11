// Package errorhandling is the sample for the error handling documentation
// page: ErrorHandlerMiddleware, WebExceptionRenderer, ExceptionTrap, and Debugger.
package errorhandling

import (
	"io/fs"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/view"
)

// NewErrorMiddleware returns the HTTP error handler middleware using the
// application's templates and debug setting.
func NewErrorMiddleware(templates fs.FS, debug bool) *cakeerror.Middleware {
	return cakeerror.NewMiddleware(cakeerror.Config{
		Templates: view.NewTemplates(templates, debug),
		Debug:     debug,
	})
}

// SafeDebugDump exports a value while masking sensitive fields such as
// passwords and API keys.
func SafeDebugDump(v any) string {
	d := cakeerror.NewDebugger(cakeerror.DebuggerConfig{
		OutputMask: map[string]string{"api_key": "[redacted]"},
	})
	return d.ExportVar(v, 3)
}

// RenderErrorResponse renders err through WebExceptionRenderer for req.
func RenderErrorResponse(err error, req *cakehttp.ServerRequest, debug bool) (*cakehttp.Response, error) {
	r := cakeerror.NewWebExceptionRenderer(err, req, cakeerror.WebRendererConfig{Debug: &debug})
	out, rerr := r.Render(req.Context())
	if rerr != nil {
		return nil, rerr
	}
	return out.Response, nil
}
