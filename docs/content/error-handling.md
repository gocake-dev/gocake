---
title: "Error Handling & Debugging"
linkTitle: "Error Handling"
group: "Digging Deeper"
weight: 30
description: "The cakeerror package: ErrorHandlerMiddleware, WebExceptionRenderer, ConsoleExceptionRenderer, ErrorTrap, ExceptionTrap, ErrorLogger, and Debugger."
---

The package `github.com/gocake-dev/gocake/cakeerror` ports CakePHP 5's
`Cake\Error`: HTTP and console exception renderers with per-error debug
templates, `ErrorHandlerMiddleware`, `ErrorTrap` and `ExceptionTrap`,
`ErrorLogger` over `cakelog`/`log/slog`, and `Debugger` with automatic
secret masking.

| CakePHP | gocake |
|---|---|
| `ErrorHandlerMiddleware` | `cakeerror.NewMiddleware(cakeerror.Config{...})` |
| `WebExceptionRenderer`, `ConsoleExceptionRenderer` | `NewWebExceptionRenderer`, `NewConsoleExceptionRenderer` |
| `ErrorTrap`, `ExceptionTrap` | `NewErrorTrap`, `NewExceptionTrap` |
| `ErrorLogger` | `NewErrorLogger` |
| `Debugger::exportVar`, `trace`, `excerpt`, `log` | `cakeerror.NewDebugger(cfg)` |

## HTTP error middleware and rendering

`NewMiddleware` catches errors returned by downstream middleware and
controllers, logs 5xx errors, and renders error templates (showing
per-error debug pages when `Debug: true` and generic messages in
production):

```go
// NewErrorMiddleware returns the HTTP error handler middleware using the
// application's templates and debug setting.
func NewErrorMiddleware(templates fs.FS, debug bool) *cakeerror.Middleware {
	return cakeerror.NewMiddleware(cakeerror.Config{
		Templates: view.NewTemplates(templates, debug),
		Debug:     debug,
	})
}
```

```go
// RenderErrorResponse renders err through WebExceptionRenderer for req.
func RenderErrorResponse(err error, req *cakehttp.ServerRequest, debug bool) (*cakehttp.Response, error) {
	r := cakeerror.NewWebExceptionRenderer(err, req, cakeerror.WebRendererConfig{Debug: &debug})
	out, rerr := r.Render(req.Context())
	if rerr != nil {
		return nil, rerr
	}
	return out.Response, nil
}
```

In a JSON response (a client that asks for JSON, or `RenderJSON: true`
in a headless API) the body holds `message`, `url`, `code` and the
request id. A client error that carries validation errors also lists
them by field under `errors`, in the shape the scaffold's own 422
response has, so a client shows field errors the same way whichever
action refused its input. Two errors carry them
(`validation.ErrorsCarrier`): a `*validation.FailedError`, which a
controller or model method returns for input it validated itself
(`validation.NewFailedError(errs)`, or `validation.NewFieldError(field,
rule, message)` for one field) and which is answered 422; and an
`*orm.PersistenceFailedError` nothing handled, which is a 422 when the
entity has validation errors and stays a 500 otherwise. A server error
never lists field errors.

## Masking secrets in debug output

`Debugger` masks keys like `password`, `salt`, and `token` by default and
merges any custom `OutputMask` entries:

```go
// SafeDebugDump exports a value while masking sensitive fields such as
// passwords and API keys.
func SafeDebugDump(v any) string {
	d := cakeerror.NewDebugger(cakeerror.DebuggerConfig{
		OutputMask: map[string]string{"api_key": "[redacted]"},
	})
	return d.ExportVar(v, 3)
}
```
