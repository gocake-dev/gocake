package cakeerror

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
)

// ErrorLoggerInterface logs exceptions and runtime errors (CakePHP's
// Cake\Error\ErrorLoggerInterface).
type ErrorLoggerInterface interface {
	LogException(ctx context.Context, err error, req *cakehttp.ServerRequest, includeTrace bool) error
	LogError(ctx context.Context, err *RuntimeError, req *cakehttp.ServerRequest, includeTrace bool) error
}

// ErrorLoggerConfig configures an ErrorLogger.
type ErrorLoggerConfig struct {
	// Log is the cakelog.Log registry to write to; when nil, the package-level
	// cakelog facade is used.
	Log *cakelog.Log
	// Slog optionally receives structured log records alongside cakelog.
	Slog *slog.Logger
	// Trace enables stack traces by default.
	Trace bool
	// Debug overrides core.AppConfig().Read("debug") for attribute logging.
	Debug *bool
	// Debugger formats stack traces; defaults to GetDebugger().
	Debugger *Debugger
}

// ErrorLogger formats and logs errors and exceptions through cakelog and
// optionally log/slog (CakePHP's Cake\Error\ErrorLogger).
type ErrorLogger struct {
	config ErrorLoggerConfig
}

// NewErrorLogger creates an ErrorLogger with the optional configuration.
func NewErrorLogger(cfg ...ErrorLoggerConfig) *ErrorLogger {
	var c ErrorLoggerConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	return &ErrorLogger{config: c}
}

func (l *ErrorLogger) debugger() *Debugger {
	if l.config.Debugger != nil {
		return l.config.Debugger
	}
	return GetDebugger()
}

func (l *ErrorLogger) debugMode() bool {
	if l.config.Debug != nil {
		return *l.config.Debug
	}
	return isDebugEnabled()
}

// LogError formats and logs a RuntimeError with its severity level, optional
// stack trace, and request context (CakePHP's ErrorLogger::logError).
func (l *ErrorLogger) LogError(ctx context.Context, rtErr *RuntimeError, req *cakehttp.ServerRequest, includeTrace bool) error {
	if rtErr == nil {
		return nil
	}
	msg := fmt.Sprintf("%s in %s on line %d", rtErr.Message, rtErr.File, rtErr.Line)
	if includeTrace {
		msg += "\nTrace:\n" + rtErr.TraceAsString() + "\n"
	}
	if req != nil {
		msg += l.FormatRequestContext(req)
	}

	var level slog.Level
	switch rtErr.Label() {
	case "strict":
		level = cakelog.LevelNotice
	case "deprecated":
		level = cakelog.LevelDebug
	case "warning":
		level = cakelog.LevelWarning
	case "notice":
		level = cakelog.LevelNotice
	default:
		level = cakelog.LevelError
	}

	return l.writeLog(ctx, level, msg, nil)
}

// LogException formats and logs err at error level, attaching request context,
// debug attributes, previous-exception causes, optional stack trace, and
// database connection context for database.QueryError (CakePHP's
// ErrorLogger::logException).
func (l *ErrorLogger) LogException(ctx context.Context, err error, req *cakehttp.ServerRequest, includeTrace bool) error {
	if err == nil {
		return nil
	}
	msg := l.FormatExceptionMessage(err, includeTrace)
	if req != nil {
		msg += l.FormatRequestContext(req)
	}
	fields := l.ExceptionContext(err)
	return l.writeLog(ctx, cakelog.LevelError, msg, fields)
}

func (l *ErrorLogger) writeLog(ctx context.Context, level slog.Level, msg string, fields map[string]any) error {
	if l.config.Slog != nil {
		attrs := make([]any, 0, len(fields)*2)
		for _, k := range slices.Sorted(maps.Keys(fields)) {
			attrs = append(attrs, k, fields[k])
		}
		l.config.Slog.Log(ctx, level, msg, attrs...)
	}
	var err error
	if l.config.Log != nil {
		if len(fields) > 0 {
			_, err = l.config.Log.Write(ctx, level, msg, fields)
		} else {
			_, err = l.config.Log.Write(ctx, level, msg)
		}
		return err
	}
	if len(fields) > 0 {
		_, err = cakelog.Write(ctx, level, msg, fields)
	} else {
		_, err = cakelog.Write(ctx, level, msg)
	}
	return err
}

// FormatExceptionMessage builds the full log message for err and any wrapped
// cause chain, including debug attributes and stack traces when requested.
func (l *ErrorLogger) FormatExceptionMessage(err error, includeTrace bool) string {
	return l.formatException(err, false, includeTrace, 0)
}

func (l *ErrorLogger) formatException(err error, isPrevious, includeTrace bool, depth int) string {
	if err == nil || depth > 16 {
		return ""
	}
	prefix := ""
	if isPrevious {
		prefix = "\nCaused by: "
	}
	file, line := ErrorFileLine(err)
	var b strings.Builder
	if file != "" {
		fmt.Fprintf(&b, "%s[%s] %s in %s on line %d", prefix, errorTypeName(err), err.Error(), file, line)
	} else {
		fmt.Fprintf(&b, "%s[%s] %s", prefix, errorTypeName(err), err.Error())
	}

	if l.debugMode() {
		if attrs := ExtractAttributes(err); len(attrs) > 0 {
			b.WriteString("\nException Attributes: ")
			b.WriteString(formatAttributesExport(attrs))
		}
	}

	if includeTrace {
		frames := ErrorFrames(err)
		if len(frames) == 0 && !isPrevious {
			frames = captureFrames(3)
		}
		if len(frames) > 0 {
			traceFormat := "shortPoints"
			if cfgFmt, ok := core.AppConfig().Read("Error.traceFormat").(string); ok && cfgFmt != "" {
				traceFormat = cfgFmt
			}
			res, ferr := l.debugger().FormatTrace(frames, TraceOptions{Format: traceFormat})
			if ferr == nil {
				b.WriteString("\nStack Trace:\n")
				switch v := res.(type) {
				case string:
					b.WriteString("- ")
					b.WriteString(v)
				case []map[string]any:
					for _, pt := range v {
						fmt.Fprintf(&b, "- %v:%v\n", pt["file"], pt["line"])
					}
				case []StackFrame:
					for _, fr := range v {
						fmt.Fprintf(&b, "- %s:%d\n", fr.File, fr.Line)
					}
				}
			}
		}
	}

	// Advance to the next underlying error in the chain (skipping TracedError's immediate target).
	var next error
	if te, ok := err.(*TracedError); ok && te.Err != nil { //nolint:errorlint // intentionally unwrapping outer TracedError
		next = errors.Unwrap(te.Err)
	} else {
		next = errors.Unwrap(err)
	}
	if next != nil {
		b.WriteString(l.formatException(next, true, includeTrace, depth+1))
	}
	return b.String()
}

// FormatRequestContext formats request target, Referer, and client IP lines
// appended to logged error messages (CakePHP's ErrorLogger::getRequestContext).
func (l *ErrorLogger) FormatRequestContext(req *cakehttp.ServerRequest) string {
	if req == nil {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nRequest URL: ")
	b.WriteString(req.RequestTarget())
	if ref := req.HeaderLine("Referer"); ref != "" {
		b.WriteString("\nReferer URL: ")
		b.WriteString(ref)
	}
	if ip := requestClientIP(req); ip != "" && ip != "::1" {
		b.WriteString("\nClient IP: ")
		b.WriteString(ip)
	}
	return b.String()
}

func requestClientIP(req *cakehttp.ServerRequest) string {
	if req == nil || req.HTTPRequest() == nil {
		return ""
	}
	addr := req.HTTPRequest().RemoteAddr
	if addr == "" {
		return ""
	}
	if host, _, err := net.SplitHostPort(addr); err == nil {
		return host
	}
	return addr
}

// ExceptionContext returns structured log context extracted from err. For
// database.QueryError it sets "connection" to the connection name when present.
func (l *ErrorLogger) ExceptionContext(err error) map[string]any {
	ctx := map[string]any{}
	if qe, ok := errors.AsType[*database.QueryError](err); ok {
		if name := qe.ConnectionName(); name != "" {
			ctx["connection"] = name
		}
	}
	return ctx
}

func formatAttributesExport(attrs map[string]any) string {
	var b strings.Builder
	b.WriteString("array (\n")
	for _, k := range slices.Sorted(maps.Keys(attrs)) {
		fmt.Fprintf(&b, "  '%s' => %s,\n", k, formatAttrVal(attrs[k]))
	}
	b.WriteByte(')')
	return b.String()
}

func formatAttrVal(v any) string {
	switch x := v.(type) {
	case string:
		return fmt.Sprintf("'%s'", x)
	case nil:
		return "NULL"
	default:
		return fmt.Sprintf("%v", x)
	}
}
