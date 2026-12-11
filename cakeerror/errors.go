package cakeerror

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"runtime"
	"strings"

	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"
)

// ErrorLevel identifies the severity of a RuntimeError handled by ErrorTrap.
type ErrorLevel int

const (
	// ErrorLevelError represents a runtime error severity.
	ErrorLevelError ErrorLevel = iota + 1
	// ErrorLevelWarning represents a non-fatal warning.
	ErrorLevelWarning
	// ErrorLevelNotice represents a notice.
	ErrorLevelNotice
	// ErrorLevelDeprecated represents a deprecation notice.
	ErrorLevelDeprecated
	// ErrorLevelStrict represents a strict standards notice.
	ErrorLevelStrict
	// ErrorLevelFatal represents a fatal error promoted to FatalError by ErrorTrap.
	ErrorLevelFatal
)

// Label returns the CakePHP label string for the error level.
func (l ErrorLevel) Label() string {
	switch l {
	case ErrorLevelWarning:
		return "warning"
	case ErrorLevelNotice:
		return "notice"
	case ErrorLevelDeprecated:
		return "deprecated"
	case ErrorLevelStrict:
		return "strict"
	default:
		return "error"
	}
}

// LogLevel returns the cakelog / slog level associated with this error level.
func (l ErrorLevel) LogLevel() slog.Level {
	switch l {
	case ErrorLevelWarning:
		return cakelog.LevelWarning
	case ErrorLevelNotice, ErrorLevelStrict, ErrorLevelDeprecated:
		return cakelog.LevelNotice
	default:
		return cakelog.LevelError
	}
}

// RuntimeError represents a captured non-exception error with location and
// stack trace (CakePHP's PhpError).
type RuntimeError struct {
	Code    ErrorLevel
	Message string
	File    string
	Line    int
	Trace   []StackFrame
}

// NewRuntimeError constructs a RuntimeError with the given level, message,
// and optional location and trace.
func NewRuntimeError(code ErrorLevel, message, file string, line int, trace []StackFrame) *RuntimeError {
	return &RuntimeError{
		Code:    code,
		Message: message,
		File:    file,
		Line:    line,
		Trace:   trace,
	}
}

// Error implements the error interface.
func (e *RuntimeError) Error() string { return e.Message }

// Label returns the severity label ("error", "warning", "notice", "deprecated", "strict").
func (e *RuntimeError) Label() string { return e.Code.Label() }

// LogLevel returns the syslog/slog severity for this error.
func (e *RuntimeError) LogLevel() slog.Level { return e.Code.LogLevel() }

// TraceAsString formats the error's frames as lines of
// "<reference> <file>, line <line>" (CakePHP's PhpError::getTraceAsString).
func (e *RuntimeError) TraceAsString() string {
	if len(e.Trace) == 0 {
		return ""
	}
	lines := make([]string, 0, len(e.Trace))
	for _, frame := range e.Trace {
		ref := frame.Reference
		if ref == "" {
			ref = frame.Function
		}
		if frame.Line > 0 {
			lines = append(lines, fmt.Sprintf("%s %s, line %d", ref, frame.File, frame.Line))
		} else {
			lines = append(lines, ref)
		}
	}
	return strings.Join(lines, "\n")
}

// FatalError represents a fatal runtime failure or panic (CakePHP's
// FatalErrorException). It defaults to HTTP status 500.
type FatalError struct {
	Message string
	Code    int
	File    string
	Line    int
	Cause   error
	Trace   []StackFrame
}

// NewFatalError creates a FatalError with the given message, HTTP status code
// (defaults to 500 if <= 0), source file, and line.
func NewFatalError(message string, code int, file string, line int, cause error) *FatalError {
	if code <= 0 {
		code = http.StatusInternalServerError
	}
	return &FatalError{
		Message: message,
		Code:    code,
		File:    file,
		Line:    line,
		Cause:   cause,
		Trace:   captureFrames(2),
	}
}

func (e *FatalError) Error() string { return e.Message }

// Unwrap returns the underlying cause, if any.
func (e *FatalError) Unwrap() error { return e.Cause }

// StatusCode returns the HTTP status code (500 when unset).
func (e *FatalError) StatusCode() int {
	if e.Code > 0 {
		return e.Code
	}
	return http.StatusInternalServerError
}

// FileLine returns the source file and line where the fatal error occurred.
func (e *FatalError) FileLine() (string, int) { return e.File, e.Line }

// StackTrace returns the captured stack frames.
func (e *FatalError) StackTrace() []StackFrame { return e.Trace }

// MissingPluginError indicates that a requested plugin could not be found
// during error page rendering (CakePHP's MissingPluginException).
type MissingPluginError struct {
	Plugin string
}

func (e *MissingPluginError) Error() string {
	return fmt.Sprintf("Plugin `%s` could not be found.", e.Plugin)
}

// Attributes returns the error's structured attributes.
func (e *MissingPluginError) Attributes() map[string]any {
	return map[string]any{"plugin": e.Plugin}
}

// ErrorAttributes is implemented by errors that expose structured debug
// attributes (CakePHP's CakeException::getAttributes).
type ErrorAttributes interface {
	error
	Attributes() map[string]any
}

// FileLiner is implemented by errors that record the source file and line
// where they originated.
type FileLiner interface {
	error
	FileLine() (string, int)
}

// StackTracer is implemented by errors that carry a captured Go stack trace.
type StackTracer interface {
	error
	StackTrace() []StackFrame
}

// TracedError wraps an error with the caller's file, line, and runtime stack trace.
type TracedError struct {
	Err    error
	File   string
	Line   int
	Frames []StackFrame
}

// WithTrace wraps err with the caller's file, line, and runtime stack frames.
func WithTrace(err error) *TracedError {
	if err == nil {
		return nil
	}
	_, file, line, _ := runtime.Caller(1)
	return &TracedError{
		Err:    err,
		File:   file,
		Line:   line,
		Frames: captureFrames(2),
	}
}

func (e *TracedError) Error() string { return e.Err.Error() }

// Unwrap returns the wrapped error.
func (e *TracedError) Unwrap() error { return e.Err }

// FileLine returns the captured source file and line.
func (e *TracedError) FileLine() (string, int) { return e.File, e.Line }

// StackTrace returns the captured stack frames.
func (e *TracedError) StackTrace() []StackFrame { return e.Frames }

// ExtractAttributes returns structured debug attributes from err when it
// implements ErrorAttributes or is one of gocake's known framework errors.
func ExtractAttributes(err error) map[string]any {
	if err == nil {
		return nil
	}
	if ea, ok := errors.AsType[ErrorAttributes](err); ok {
		return ea.Attributes()
	}
	if mc, ok := errors.AsType[*controller.MissingControllerError](err); ok {
		attrs := map[string]any{"controller": mc.Controller}
		if mc.Plugin != "" {
			attrs["plugin"] = mc.Plugin
		}
		if mc.Prefix != "" {
			attrs["prefix"] = mc.Prefix
		}
		if mc.Ext != "" {
			attrs["ext"] = mc.Ext
		}
		return attrs
	}
	if ma, ok := errors.AsType[*controller.MissingActionError](err); ok {
		attrs := map[string]any{
			"controller": ma.Controller,
			"action":     ma.Action,
		}
		if ma.Plugin != "" {
			attrs["plugin"] = ma.Plugin
		}
		if ma.Prefix != "" {
			attrs["prefix"] = ma.Prefix
		}
		return attrs
	}
	if ip, ok := errors.AsType[*controller.InvalidParameterError](err); ok {
		return map[string]any{"message": ip.Message}
	}
	if mr, ok := errors.AsType[*routing.MissingRouteError](err); ok {
		attrs := map[string]any{"url": mr.URL}
		if mr.Method != "" {
			attrs["method"] = mr.Method
		}
		return attrs
	}
	if mt, ok := errors.AsType[*view.MissingTemplateError](err); ok {
		return map[string]any{"file": mt.File}
	}
	if qe, ok := errors.AsType[*database.QueryError](err); ok {
		attrs := map[string]any{"query": qe.QueryString()}
		if name := qe.ConnectionName(); name != "" {
			attrs["connection"] = name
		}
		return attrs
	}
	return nil
}

// ErrorFileLine returns the source file and line recorded on err, if any.
func ErrorFileLine(err error) (string, int) {
	if fl, ok := errors.AsType[FileLiner](err); ok {
		return fl.FileLine()
	}
	return "", 0
}

// ErrorFrames returns stack frames attached to err, if any.
func ErrorFrames(err error) []StackFrame {
	if st, ok := errors.AsType[StackTracer](err); ok {
		return st.StackTrace()
	}
	return nil
}

func errorTypeName(err error) string {
	if te, ok := err.(*TracedError); ok && te.Err != nil { //nolint:errorlint // inspects outer wrapper type directly
		return fmt.Sprintf("%T", te.Err)
	}
	return fmt.Sprintf("%T", err)
}

func unwrapChain(err error) []error {
	var out []error
	for cur := err; cur != nil && len(out) < 32; {
		if te, ok := cur.(*TracedError); ok && te.Err != nil { //nolint:errorlint // collapses TracedError wrapper with its immediate error
			out = append(out, cur)
			cur = errors.Unwrap(te.Err)
			continue
		}
		out = append(out, cur)
		cur = errors.Unwrap(cur)
	}
	return out
}
