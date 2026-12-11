package cakeerror_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/event"
)

type captureEngine struct {
	mu      sync.Mutex
	records []slog.Record
}

func (c *captureEngine) Enabled(context.Context, slog.Level) bool { return true }

func (c *captureEngine) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, r.Clone())
	return nil
}

func (c *captureEngine) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *captureEngine) WithGroup(string) slog.Handler      { return c }
func (c *captureEngine) Close() error                       { return nil }

func (c *captureEngine) lastAttrs() map[string]any {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.records) == 0 {
		return nil
	}
	out := map[string]any{}
	c.records[len(c.records)-1].Attrs(func(a slog.Attr) bool {
		out[a.Key] = a.Value.Any()
		return true
	})
	return out
}

// ErrorLogger logs database.QueryError messages with the connection name in
// structured log context while logging ordinary errors without a connection key.
//
// Ports: Error/ErrorLoggerTest::testLogExceptionWithQueryException, Error/ErrorLoggerTest::testLogExceptionWithRegularException, Error/ErrorLoggerTest::testLogExceptionContextWithQueryException, Error/ErrorLoggerTest::testLogExceptionContextWithRegularException
func TestErrorLoggerExceptionAndContext(t *testing.T) {
	cakelog.Reset()
	t.Cleanup(cakelog.Reset)
	arr := &cakelog.ArrayLog{}
	capEng := &captureEngine{}
	if err := cakelog.SetConfig("array", arr); err != nil {
		t.Fatal(err)
	}
	if err := cakelog.SetConfig("capture", capEng); err != nil {
		t.Fatal(err)
	}

	drv, err := database.NewDriver("Sqlite", map[string]any{
		"name":     "my_connection",
		"database": ":memory:",
	})
	if err != nil {
		t.Fatal(err)
	}

	logger := cakeerror.NewErrorLogger()
	ctx := context.Background()

	qErr := &database.QueryError{
		Query: &database.LoggedQuery{Driver: drv, Query: "SELECT * FROM broken"},
		Err:   errors.New("SQLSTATE[42000]: Syntax error"),
	}
	if err := logger.LogException(ctx, qErr, nil, false); err != nil {
		t.Fatal(err)
	}
	msgs := arr.Read()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "SQLSTATE[42000]") {
		t.Fatalf("query log = %v", msgs)
	}
	attrs := capEng.lastAttrs()
	if got := attrs["connection"]; got != "my_connection" {
		t.Errorf("connection attr = %v, want my_connection", got)
	}

	arr.Clear()
	if err := logger.LogException(ctx, errors.New("Something went wrong"), nil, false); err != nil {
		t.Fatal(err)
	}
	msgs = arr.Read()
	if len(msgs) != 1 || !strings.Contains(msgs[0], "Something went wrong") {
		t.Fatalf("regular log = %v", msgs)
	}
	attrs = capEng.lastAttrs()
	if _, exists := attrs["connection"]; exists {
		t.Errorf("regular error unexpectedly carried connection attr: %v", attrs)
	}
}

// RuntimeError exposes its code, message, location, label, and formats its
// stack trace frames as readable lines.
//
// Ports: Error/PhpErrorTest::testBasicGetters, Error/PhpErrorTest::testGetTraceAsString
func TestRuntimeErrorGettersAndTrace(t *testing.T) {
	basic := cakeerror.NewRuntimeError(cakeerror.ErrorLevelError, "something bad", "", 0, nil)
	if basic.Code != cakeerror.ErrorLevelError || basic.Message != "something bad" ||
		basic.File != "" || basic.Line != 0 || len(basic.Trace) != 0 || basic.TraceAsString() != "" {
		t.Fatalf("unexpected basic RuntimeError: %+v", basic)
	}

	withTrace := cakeerror.NewRuntimeError(cakeerror.ErrorLevelError, "boom", "app.go", 42, []cakeerror.StackFrame{
		{File: "a.go", Line: 10, Reference: "TestObject::a()"},
		{File: "b.go", Line: 5, Reference: "[main]"},
	})
	want := "TestObject::a() a.go, line 10\n[main] b.go, line 5"
	if got := withTrace.TraceAsString(); got != want {
		t.Errorf("TraceAsString() = %q, want %q", got, want)
	}
	if withTrace.Label() != "error" {
		t.Errorf("Label() = %q, want error", withTrace.Label())
	}
}

// ErrorTrap configures explicit error renderers and loggers and falls back
// safely to ConsoleErrorRenderer and ErrorLogger when unset or cleared.
//
// Ports: Error/ErrorTrapTest::testConfigErrorRenderer, Error/ErrorTrapTest::testConfigErrorRendererFallback, Error/ErrorTrapTest::testConfigRendererHandleUnsafeOverwrite, Error/ErrorTrapTest::testLoggerConfig, Error/ErrorTrapTest::testLoggerHandleUnsafeOverwrite
func TestErrorTrapConfigAndFallbacks(t *testing.T) {
	trap := cakeerror.NewErrorTrap()
	if _, ok := trap.Renderer().(*cakeerror.ConsoleErrorRenderer); !ok {
		t.Errorf("fallback renderer = %T, want *ConsoleErrorRenderer", trap.Renderer())
	}

	htmlRenderer := cakeerror.NewHTMLErrorRenderer(&bytes.Buffer{})
	trap.SetRenderer(htmlRenderer)
	if _, ok := trap.Renderer().(*cakeerror.HTMLErrorRenderer); !ok {
		t.Errorf("configured renderer = %T, want *HTMLErrorRenderer", trap.Renderer())
	}
	trap.SetRenderer(nil)
	if _, ok := trap.Renderer().(*cakeerror.ConsoleErrorRenderer); !ok {
		t.Errorf("cleared renderer fallback = %T, want *ConsoleErrorRenderer", trap.Renderer())
	}

	customLogger := cakeerror.NewErrorLogger()
	trap.SetLogger(customLogger)
	if trap.Logger() != customLogger {
		t.Errorf("configured logger mismatch")
	}
	trap.SetLogger(nil)
	if _, ok := trap.Logger().(*cakeerror.ErrorLogger); !ok {
		t.Errorf("cleared logger fallback = %T, want *ErrorLogger", trap.Logger())
	}
}

// ErrorTrap handles non-fatal notices/warnings/deprecations at the matching
// log level, promotes fatal errors to *FatalError, includes optional traces,
// and respects Log=false.
//
// Ports: Error/ErrorTrapTest::testRegisterAndRendering, Error/ErrorTrapTest::testRegisterAndHandleFatalUserError, Error/ErrorTrapTest::testHandleErrorLoggingLevel, Error/ErrorTrapTest::testHandleErrorLogTrace, Error/ErrorTrapTest::testHandleErrorNoLog
func TestErrorTrapHandleErrorLoggingAndFatal(t *testing.T) {
	setAppDebug(t, true)
	cakelog.Reset()
	t.Cleanup(cakelog.Reset)
	arr := &cakelog.ArrayLog{}
	if err := cakelog.SetConfig("err_test", arr); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()

	// TextErrorRenderer output.
	var out bytes.Buffer
	trap := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		ErrorRenderer: cakeerror.NewTextErrorRenderer(&out),
	})
	if ok, err := trap.HandleError(ctx, cakeerror.ErrorLevelNotice, "Oh no it was bad", "app.go", 12); !ok || err != nil {
		t.Fatalf("HandleError notice = (%v, %v)", ok, err)
	}
	if !strings.Contains(out.String(), "Oh no it was bad") {
		t.Errorf("rendered output = %q", out.String())
	}

	// Fatal error promotion.
	ok, fatalErr := trap.HandleError(ctx, cakeerror.ErrorLevelFatal, "Oh no it was bad", "app.go", 15)
	if ok || fatalErr == nil {
		t.Fatalf("expected FatalError, got (%v, %v)", ok, fatalErr)
	}
	if fe, isFatal := errors.AsType[*cakeerror.FatalError](fatalErr); !isFatal || fe.Message != "Oh no it was bad" {
		t.Errorf("fatalErr = %T %v", fatalErr, fatalErr)
	}

	// Logging level mapping.
	for _, tc := range []struct {
		level cakeerror.ErrorLevel
		want  string
	}{
		{cakeerror.ErrorLevelWarning, "warning"},
		{cakeerror.ErrorLevelNotice, "notice"},
		{cakeerror.ErrorLevelDeprecated, "debug"},
	} {
		arr.Clear()
		_, _ = trap.HandleError(ctx, tc.level, "level check", "app.go", 20)
		msgs := arr.Read()
		if len(msgs) != 1 || !strings.Contains(msgs[0], "level check") || !strings.Contains(strings.ToLower(msgs[0]), tc.want) {
			t.Errorf("level %v log = %v, want %q", tc.level, msgs, tc.want)
		}
	}

	// Trace included in logs when Trace=true.
	arr.Clear()
	traceTrap := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		ErrorRenderer: cakeerror.NewTextErrorRenderer(&bytes.Buffer{}),
		Trace:         true,
	})
	_, _ = traceTrap.HandleError(ctx, cakeerror.ErrorLevelWarning, "with trace", "app.go", 25)
	if msgs := arr.Read(); len(msgs) != 1 || !strings.Contains(msgs[0], "Trace:") || !strings.Contains(msgs[0], "TestErrorTrapHandleErrorLoggingAndFatal") {
		t.Errorf("trace log = %v", msgs)
	}

	// No log when Log=false.
	arr.Clear()
	logFalse := false
	quietTrap := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		ErrorRenderer: cakeerror.NewTextErrorRenderer(&bytes.Buffer{}),
		Log:           &logFalse,
	})
	_, _ = quietTrap.HandleError(ctx, cakeerror.ErrorLevelWarning, "silent", "app.go", 30)
	if len(arr.Read()) != 0 {
		t.Errorf("expected no log entries when Log=false, got %v", arr.Read())
	}
}

// ErrorTrap renders console errors with or without stack traces, suppresses
// text output when debug is off, and ignores matching deprecation paths.
//
// Ports: Error/ErrorTrapTest::testConsoleRenderingNoTrace, Error/ErrorTrapTest::testConsoleRenderingWithTrace, Error/ErrorTrapTest::testRegisterNoOutputDebug, Error/ErrorTrapTest::testRegisterIgnoredDeprecations
func TestErrorTrapConsoleDebugAndIgnoredDeprecations(t *testing.T) {
	ctx := context.Background()
	logFalse := false

	// Console without trace.
	var stderr bytes.Buffer
	trapNoTrace := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		Stderr: &stderr,
		Log:    &logFalse,
		Trace:  false,
	})
	_, _ = trapNoTrace.HandleError(ctx, cakeerror.ErrorLevelWarning, "Oh no it was bad", "app.go", 10)
	if !strings.Contains(stderr.String(), "Oh no it was bad") || strings.Contains(stderr.String(), "Stack Trace") {
		t.Errorf("console no-trace = %q", stderr.String())
	}

	// Console with trace.
	stderr.Reset()
	trapWithTrace := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		Stderr: &stderr,
		Log:    &logFalse,
		Trace:  true,
	})
	_, _ = trapWithTrace.HandleError(ctx, cakeerror.ErrorLevelWarning, "Oh no it was bad", "app.go", 10)
	if !strings.Contains(stderr.String(), "Oh no it was bad") || !strings.Contains(stderr.String(), "Stack Trace:") ||
		!strings.Contains(stderr.String(), "TestErrorTrapConsoleDebugAndIgnoredDeprecations") {
		t.Errorf("console with-trace = %q", stderr.String())
	}

	// Debug=false suppresses TextErrorRenderer output.
	dbgFalse := false
	var textOut bytes.Buffer
	trapNoDebug := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		ErrorRenderer: cakeerror.NewTextErrorRenderer(&textOut),
		Debug:         &dbgFalse,
		Log:           &logFalse,
	})
	_, _ = trapNoDebug.HandleError(ctx, cakeerror.ErrorLevelNotice, "hidden", "app.go", 10)
	if textOut.Len() != 0 {
		t.Errorf("debug=false text output = %q, want empty", textOut.String())
	}

	// Ignored deprecation paths suppress matching files and keep others.
	dbgTrue := true
	textOut.Reset()
	trapDep := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		ErrorRenderer:           cakeerror.NewTextErrorRenderer(&textOut),
		Debug:                   &dbgTrue,
		Log:                     &logFalse,
		RootPath:                "/srv/app",
		IgnoredDeprecationPaths: []string{"vendor/legacy/*"},
	})
	_, _ = trapDep.HandleError(ctx, cakeerror.ErrorLevelDeprecated, "Should be ignored", "/srv/app/vendor/legacy/old.go", 5)
	_, _ = trapDep.HandleError(ctx, cakeerror.ErrorLevelDeprecated, "Not ignored", "/srv/app/src/new.go", 8)
	if strings.Contains(textOut.String(), "Should be ignored") || !strings.Contains(textOut.String(), "Not ignored") {
		t.Errorf("ignored deprecations output = %q", textOut.String())
	}
}

// ErrorTrap dispatches "Error.beforeRender" so listeners can observe errors,
// abort rendering via StopPropagation, or supply custom rendered output.
//
// Ports: Error/ErrorTrapTest::testEventTriggered, Error/ErrorTrapTest::testEventTriggeredAbortRender, Error/ErrorTrapTest::testEventReturnResponse
func TestErrorTrapBeforeRenderEvents(t *testing.T) {
	ctx := context.Background()
	dbgTrue, logFalse := true, false

	// Event triggered, normal render continues.
	var out bytes.Buffer
	trap := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		ErrorRenderer: cakeerror.NewTextErrorRenderer(&out),
		Debug:         &dbgTrue,
		Log:           &logFalse,
	})
	var seen *cakeerror.RuntimeError
	trap.EventManager().On("Error.beforeRender", event.Func(func(_ context.Context, ev *event.Event) error {
		seen, _ = ev.Data("error").(*cakeerror.RuntimeError)
		return nil
	}))
	_, _ = trap.HandleError(ctx, cakeerror.ErrorLevelNotice, "Oh no it was bad", "app.go", 1)
	if seen == nil || seen.Code != cakeerror.ErrorLevelNotice || !strings.Contains(out.String(), "Oh no it was bad") {
		t.Errorf("event triggered failed: seen=%v out=%q", seen, out.String())
	}

	// StopPropagation aborts rendering.
	out.Reset()
	trapAbort := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		ErrorRenderer: cakeerror.NewTextErrorRenderer(&out),
		Debug:         &dbgTrue,
		Log:           &logFalse,
	})
	trapAbort.EventManager().On("Error.beforeRender", event.Func(func(_ context.Context, ev *event.Event) error {
		ev.StopPropagation()
		return nil
	}))
	_, _ = trapAbort.HandleError(ctx, cakeerror.ErrorLevelNotice, "aborted", "app.go", 2)
	if out.Len() != 0 {
		t.Errorf("aborted render wrote %q", out.String())
	}

	// Event result replaces rendered string.
	out.Reset()
	trapCustom := cakeerror.NewErrorTrap(cakeerror.ErrorTrapConfig{
		ErrorRenderer: cakeerror.NewTextErrorRenderer(&out),
		Debug:         &dbgTrue,
		Log:           &logFalse,
	})
	trapCustom.EventManager().On("Error.beforeRender", event.Func(func(_ context.Context, ev *event.Event) error {
		ev.SetResult("This ain't so bad")
		return nil
	}))
	_, _ = trapCustom.HandleError(ctx, cakeerror.ErrorLevelNotice, "replaced", "app.go", 3)
	if out.String() != "This ain't so bad" {
		t.Errorf("event result output = %q", out.String())
	}
}

// ExceptionTrap configures explicit renderers, factories, and loggers, falls
// back safely when cleared, and manages its registered singleton.
//
// Ports: Error/ExceptionTrapTest::testConfigExceptionRendererFallback, Error/ExceptionTrapTest::testConfigExceptionRenderer, Error/ExceptionTrapTest::testConfigExceptionRendererFactory, Error/ExceptionTrapTest::testConfigRendererHandleUnsafeOverwrite, Error/ExceptionTrapTest::testLoggerConfig, Error/ExceptionTrapTest::testLoggerHandleUnsafeOverwrite
func TestExceptionTrapConfigAndFallbacks(t *testing.T) {
	sampleErr := errors.New("boom")

	trap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{Stderr: &bytes.Buffer{}})
	if _, ok := trap.Renderer(sampleErr, nil).(*cakeerror.ConsoleExceptionRenderer); !ok {
		t.Errorf("default renderer = %T, want *ConsoleExceptionRenderer", trap.Renderer(sampleErr, nil))
	}

	webTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{DefaultWeb: true})
	if _, ok := webTrap.Renderer(sampleErr, nil).(*cakeerror.WebExceptionRenderer); !ok {
		t.Errorf("DefaultWeb renderer = %T, want *WebExceptionRenderer", webTrap.Renderer(sampleErr, nil))
	}

	factoryCalled := false
	trap.SetRendererFactory(func(err error, req *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
		factoryCalled = true
		return cakeerror.NewWebExceptionRenderer(err, req)
	})
	if _, ok := trap.Renderer(sampleErr, nil).(*cakeerror.WebExceptionRenderer); !ok || !factoryCalled {
		t.Errorf("factory renderer not used (called=%v)", factoryCalled)
	}

	trap.SetRendererFactory(nil)
	if _, ok := trap.Renderer(sampleErr, nil).(*cakeerror.ConsoleExceptionRenderer); !ok {
		t.Errorf("cleared renderer fallback = %T", trap.Renderer(sampleErr, nil))
	}

	customLogger := cakeerror.NewErrorLogger()
	trap.SetLogger(customLogger)
	if trap.Logger() != customLogger {
		t.Errorf("configured logger mismatch")
	}
	trap.SetLogger(nil)
	if _, ok := trap.Logger().(*cakeerror.ErrorLogger); !ok {
		t.Errorf("cleared logger fallback = %T", trap.Logger())
	}
}

// ExceptionTrap renders text, console (with/without stack, previous causes,
// and debug attributes), and HTML responses, and registers as a singleton.
//
// Ports: Error/ExceptionTrapTest::testHandleExceptionText, Error/ExceptionTrapTest::testHandleExceptionConsoleRenderingNoStack, Error/ExceptionTrapTest::testHandleExceptionConsoleRenderingWithStack, Error/ExceptionTrapTest::testHandleExceptionConsoleRenderingWithPrevious, Error/ExceptionTrapTest::testHandleExceptionConsoleWithAttributes, Error/ExceptionTrapTest::testSingleton
func TestExceptionTrapRenderingAndSingleton(t *testing.T) {
	ctx := context.Background()
	logFalse, dbgTrue := false, true

	// TextExceptionRenderer.
	var textBuf bytes.Buffer
	textTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Log: &logFalse,
		RendererFactory: func(err error, _ *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
			return cakeerror.NewTextExceptionRenderer(err, &textBuf)
		},
	})
	if err := textTrap.HandleException(ctx, cakeerror.WithTrace(errors.New("nope")), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(textBuf.String(), "nope") || !strings.Contains(textBuf.String(), "TestExceptionTrapRenderingAndSingleton") {
		t.Errorf("text output = %q", textBuf.String())
	}

	// Console without stack (default Trace=false).
	var stderr bytes.Buffer
	consoleNoStack := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Stderr: &stderr,
		Log:    &logFalse,
	})
	_ = consoleNoStack.HandleException(ctx, errors.New("nope"), nil)
	if !strings.Contains(stderr.String(), "nope") || strings.Contains(stderr.String(), "Stack") {
		t.Errorf("console no stack = %q", stderr.String())
	}

	// Console with stack.
	stderr.Reset()
	consoleWithStack := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Stderr: &stderr,
		Log:    &logFalse,
		Trace:  true,
	})
	_ = consoleWithStack.HandleException(ctx, cakeerror.WithTrace(errors.New("nope")), nil)
	if !strings.Contains(stderr.String(), "nope") || !strings.Contains(stderr.String(), "Stack Trace:") ||
		!strings.Contains(stderr.String(), "TestExceptionTrapRenderingAndSingleton") {
		t.Errorf("console with stack = %q", stderr.String())
	}

	// Console with previous wrapped error.
	stderr.Reset()
	prev := cakeerror.WithTrace(errors.New("underlying error"))
	wrapped := fmt.Errorf("nope: %w", prev)
	_ = consoleWithStack.HandleException(ctx, wrapped, nil)
	if !strings.Contains(stderr.String(), "nope") ||
		!strings.Contains(stderr.String(), "Caused by") ||
		!strings.Contains(stderr.String(), "underlying error") ||
		strings.Count(stderr.String(), "Stack Trace:") < 2 {
		t.Errorf("console previous = %q", stderr.String())
	}

	// Console with exception attributes in debug mode.
	stderr.Reset()
	consoleAttrs := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Stderr: &stderr,
		Log:    &logFalse,
		Debug:  &dbgTrue,
	})
	_ = consoleAttrs.HandleException(ctx, &controller.MissingControllerError{Controller: "Articles"}, nil)
	if !strings.Contains(stderr.String(), "Controller class `Articles`") ||
		!strings.Contains(stderr.String(), "Exception Attributes") ||
		!strings.Contains(stderr.String(), "Articles") {
		t.Errorf("console attributes = %q", stderr.String())
	}

	// Singleton register / unregister.
	prevReg := cakeerror.RegisteredExceptionTrap()
	t.Cleanup(func() {
		if prevReg != nil {
			prevReg.Register()
		} else if cur := cakeerror.RegisteredExceptionTrap(); cur != nil {
			cur.Unregister()
		}
	})
	consoleNoStack.Register()
	if cakeerror.RegisteredExceptionTrap() != consoleNoStack {
		t.Errorf("RegisteredExceptionTrap did not return registered trap")
	}
	consoleNoStack.Unregister()
	if cakeerror.RegisteredExceptionTrap() != nil {
		t.Errorf("RegisteredExceptionTrap not cleared after Unregister")
	}
}

// ExceptionTrap renders HTML error pages and fatal errors in both text and
// HTML formats.
//
// Ports: Error/ExceptionTrapTest::testHandleExceptionHtmlRendering, Error/ExceptionTrapTest::testHandleFatalErrorText, Error/ExceptionTrapTest::testHandleFatalErrorHtmlRendering
func TestExceptionTrapHTMLAndFatalRendering(t *testing.T) {
	ctx := context.Background()
	logFalse, dbgTrue := false, true

	var htmlOut bytes.Buffer
	htmlTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		DefaultWeb: true,
		Stdout:     &htmlOut,
		Log:        &logFalse,
		Debug:      &dbgTrue,
	})
	if err := htmlTrap.HandleException(ctx, errors.New("nope"), nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(htmlOut.String(), "<!DOCTYPE") || !strings.Contains(htmlOut.String(), "<html") ||
		!strings.Contains(htmlOut.String(), "nope") {
		t.Errorf("HTML output = %q", htmlOut.String())
	}

	var fatalText bytes.Buffer
	fatalTextTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Log: &logFalse,
		RendererFactory: func(err error, _ *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
			return cakeerror.NewTextExceptionRenderer(err, &fatalText)
		},
	})
	if err := fatalTextTrap.HandleFatalError(ctx, "Something bad", "fatal_sample.go", 99); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fatalText.String(), "500 : Fatal Error: Something bad") ||
		!strings.Contains(fatalText.String(), "fatal_sample.go") {
		t.Errorf("fatal text output = %q", fatalText.String())
	}

	htmlOut.Reset()
	if err := htmlTrap.HandleFatalError(ctx, "Something bad", "fatal_sample.go", 99); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(htmlOut.String(), "<!DOCTYPE") || !strings.Contains(htmlOut.String(), "Something bad") {
		t.Errorf("fatal HTML output = %q", htmlOut.String())
	}
}

// ExceptionTrap logs exceptions through cakelog, honors Log=false and SkipLog
// while still dispatching Exception.beforeRender, and allows listeners to
// abort, replace the exception, or supply a custom response.
//
// Ports: Error/ExceptionTrapTest::testLogException, Error/ExceptionTrapTest::testLogExceptionConfigOff, Error/ExceptionTrapTest::testSkipLogException, Error/ExceptionTrapTest::testEventTriggered, Error/ExceptionTrapTest::testBeforeRenderEventAborted, Error/ExceptionTrapTest::testBeforeRenderEventExceptionChanged
func TestExceptionTrapLoggingAndBeforeRender(t *testing.T) {
	ctx := context.Background()
	cakelog.Reset()
	t.Cleanup(cakelog.Reset)
	arr := &cakelog.ArrayLog{}
	if err := cakelog.SetConfig("exc_test", arr); err != nil {
		t.Fatal(err)
	}

	// Logs exception by default.
	trap := cakeerror.NewExceptionTrap()
	if err := trap.LogException(ctx, errors.New("nope"), nil); err != nil {
		t.Fatal(err)
	}
	if msgs := arr.Read(); len(msgs) != 1 || !strings.Contains(msgs[0], "nope") {
		t.Fatalf("LogException = %v", msgs)
	}

	// Log=false skips logging.
	arr.Clear()
	logFalse := false
	trapOff := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{Log: &logFalse})
	_ = trapOff.LogException(ctx, errors.New("nope"), nil)
	if len(arr.Read()) != 0 {
		t.Errorf("expected no log with Log=false, got %v", arr.Read())
	}

	// SkipLog skips logging matching types while still triggering Exception.beforeRender.
	arr.Clear()
	var triggered bool
	skipTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		DefaultWeb:        true,
		Stdout:            &bytes.Buffer{},
		SkipLogPredicates: []cakeerror.SkipPredicate{cakeerror.SkipErrorType[*cakehttp.HTTPError]()},
	})
	skipTrap.EventManager().On("Exception.beforeRender", event.Func(func(_ context.Context, _ *event.Event) error {
		triggered = true
		return nil
	}))
	_ = skipTrap.HandleException(ctx, cakehttp.NewNotFoundError("skipped"), nil)
	if len(arr.Read()) != 0 || !triggered {
		t.Errorf("skipLog: logs=%v triggered=%v", arr.Read(), triggered)
	}

	// Event triggered with normal render.
	var textOut bytes.Buffer
	evTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Log: &logFalse,
		RendererFactory: func(err error, _ *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
			return cakeerror.NewTextExceptionRenderer(err, &textOut)
		},
	})
	var seenMsg string
	evTrap.EventManager().On("Exception.beforeRender", event.Func(func(_ context.Context, ev *event.Event) error {
		seenMsg = ev.Data("exception").(error).Error()
		return nil
	}))
	_ = evTrap.HandleException(ctx, errors.New("nope"), nil)
	if seenMsg != "nope" || !strings.Contains(textOut.String(), "nope") {
		t.Errorf("event triggered: seen=%q out=%q", seenMsg, textOut.String())
	}

	// StopPropagation aborts rendering.
	textOut.Reset()
	abortTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Log: &logFalse,
		RendererFactory: func(err error, _ *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
			return cakeerror.NewTextExceptionRenderer(err, &textOut)
		},
	})
	abortTrap.EventManager().On("Exception.beforeRender", event.Func(func(_ context.Context, ev *event.Event) error {
		ev.StopPropagation()
		return nil
	}))
	_ = abortTrap.HandleException(ctx, errors.New("nope"), nil)
	if textOut.Len() != 0 {
		t.Errorf("aborted event still wrote %q", textOut.String())
	}

	// Listener replacing the exception changes the rendered output.
	textOut.Reset()
	swapTrap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Log: &logFalse,
		RendererFactory: func(err error, _ *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
			return cakeerror.NewTextExceptionRenderer(err, &textOut)
		},
	})
	swapTrap.EventManager().On("Exception.beforeRender", event.Func(func(_ context.Context, ev *event.Event) error {
		ev.SetData("exception", cakehttp.NewNotFoundError("Not Found"))
		return nil
	}))
	_ = swapTrap.HandleException(ctx, errors.New("original"), nil)
	if !strings.Contains(textOut.String(), "404 : Not Found") {
		t.Errorf("swapped exception output = %q", textOut.String())
	}
}

// ExceptionTrap lets an Exception.beforeRender listener return a custom
// response string that bypasses the renderer's Render call.
//
// Ports: Error/ExceptionTrapTest::testBeforeRenderEventReturnResponse
func TestExceptionTrapBeforeRenderReturnResponse(t *testing.T) {
	logFalse := false
	var out bytes.Buffer
	trap := cakeerror.NewExceptionTrap(cakeerror.ExceptionTrapConfig{
		Log: &logFalse,
		RendererFactory: func(err error, _ *cakehttp.ServerRequest) cakeerror.ExceptionRenderer {
			return cakeerror.NewTextExceptionRenderer(err, &out)
		},
	})
	trap.EventManager().On("Exception.beforeRender", event.Func(func(_ context.Context, ev *event.Event) error {
		ev.SetResult("Here B Erroz")
		return nil
	}))
	if err := trap.HandleException(context.Background(), errors.New("boom"), nil); err != nil {
		t.Fatal(err)
	}
	if out.String() != "Here B Erroz" {
		t.Errorf("output = %q, want 'Here B Erroz'", out.String())
	}
}
