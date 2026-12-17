package cakeerror

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"reflect"
	"runtime/debug"
	"sync"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/view"
)

// ExceptionRendererFactory builds an ExceptionRenderer for an error and
// optional HTTP request.
type ExceptionRendererFactory func(err error, req *cakehttp.ServerRequest) ExceptionRenderer

// SkipPredicate decides whether an error should be skipped from logging.
type SkipPredicate func(err error) bool

// SkipErrorType returns a SkipPredicate that skips any error whose unwrap chain
// matches type T via errors.AsType.
func SkipErrorType[T error]() SkipPredicate {
	return func(err error) bool {
		_, ok := errors.AsType[T](err)
		return ok
	}
}

// ExceptionTrapConfig configures an ExceptionTrap (CakePHP's ExceptionTrap).
type ExceptionTrapConfig struct {
	// RendererFactory constructs the ExceptionRenderer for each error. When nil,
	// ExceptionTrap chooses ConsoleExceptionRenderer (or WebExceptionRenderer if
	// DefaultWeb is true).
	RendererFactory ExceptionRendererFactory
	// DefaultWeb selects WebExceptionRenderer as the fallback renderer instead
	// of ConsoleExceptionRenderer when RendererFactory is nil.
	DefaultWeb bool
	// ForceJSON always renders JSON error responses in WebExceptionRenderer
	// regardless of Accept header (used for headless API apps without Templates).
	ForceJSON bool
	// Templates supplies templates when constructing a fallback WebExceptionRenderer.
	Templates *view.Templates
	// Logger logs handled exceptions. Falls back to NewErrorLogger() when nil.
	Logger ErrorLoggerInterface
	// Stderr is the writer for fallback ConsoleExceptionRenderer (defaults to os.Stderr).
	Stderr io.Writer
	// Stdout is the writer for TextExceptionRenderer / HTML Write output (defaults to os.Stdout).
	Stdout io.Writer
	// Log controls whether exceptions are logged (defaults to true when nil).
	Log *bool
	// SkipLog lists sentinel errors or prototype error values whose type should
	// be skipped from logging.
	SkipLog []error
	// SkipLogPredicates lists custom predicates; if any returns true, logging is skipped.
	SkipLogPredicates []SkipPredicate
	// Trace enables stack traces in log output and ConsoleExceptionRenderer
	// (defaults to false, matching CakePHP's ExceptionTrap).
	Trace bool
	// Debug overrides core.AppConfig().Read("debug") when non-nil.
	Debug *bool
}

// ExceptionTrap handles uncaught errors and panics, logs them, dispatches
// "Exception.beforeRender", and renders output via an ExceptionRenderer
// (CakePHP's Cake\Error\ExceptionTrap).
type ExceptionTrap struct {
	event.Dispatcher
	mu       sync.RWMutex
	config   ExceptionTrapConfig
	disabled bool
}

var (
	trapMu         sync.RWMutex
	registeredTrap *ExceptionTrap
)

// NewExceptionTrap creates an ExceptionTrap with optional configuration.
func NewExceptionTrap(cfg ...ExceptionTrapConfig) *ExceptionTrap {
	var c ExceptionTrapConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	return &ExceptionTrap{config: c}
}

// Register installs t as the globally registered ExceptionTrap singleton
// (CakePHP's ExceptionTrap::register).
func (t *ExceptionTrap) Register() {
	t.mu.Lock()
	t.disabled = false
	t.mu.Unlock()

	trapMu.Lock()
	registeredTrap = t
	trapMu.Unlock()
}

// Unregister removes t as the globally registered ExceptionTrap if it is the
// active one and marks it disabled (CakePHP's ExceptionTrap::unregister).
func (t *ExceptionTrap) Unregister() {
	trapMu.Lock()
	if registeredTrap == t {
		registeredTrap = nil
		t.mu.Lock()
		t.disabled = true
		t.mu.Unlock()
	}
	trapMu.Unlock()
}

// RegisteredExceptionTrap returns the currently registered ExceptionTrap
// singleton, or nil if none is registered (CakePHP's ExceptionTrap::instance).
func RegisteredExceptionTrap() *ExceptionTrap {
	trapMu.RLock()
	defer trapMu.RUnlock()
	return registeredTrap
}

// SetRendererFactory replaces the renderer factory. Passing nil restores
// default fallback renderer selection.
func (t *ExceptionTrap) SetRendererFactory(factory ExceptionRendererFactory) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.config.RendererFactory = factory
}

// SetLogger replaces the logger. Passing nil restores the default fallback
// ErrorLogger.
func (t *ExceptionTrap) SetLogger(l ErrorLoggerInterface) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.config.Logger = l
}

// Renderer returns an ExceptionRenderer for err and req, using the configured
// RendererFactory or falling back to ConsoleExceptionRenderer / WebExceptionRenderer.
func (t *ExceptionTrap) Renderer(err error, req *cakehttp.ServerRequest) ExceptionRenderer {
	t.mu.RLock()
	cfg := t.config
	t.mu.RUnlock()

	if cfg.RendererFactory != nil {
		return cfg.RendererFactory(err, req)
	}
	if cfg.DefaultWeb {
		return NewWebExceptionRenderer(err, req, WebRendererConfig{
			Templates: cfg.Templates,
			Debug:     cfg.Debug,
			Stdout:    cfg.Stdout,
			ForceJSON: cfg.ForceJSON,
		})
	}
	stderr := cfg.Stderr
	if stderr == nil {
		stderr = os.Stderr
	}
	return NewConsoleExceptionRenderer(err, ConsoleExceptionRendererConfig{
		Stderr: stderr,
		Trace:  cfg.Trace,
		Debug:  cfg.Debug,
	})
}

// Logger returns the configured ErrorLoggerInterface, or a fallback ErrorLogger
// when none is set.
func (t *ExceptionTrap) Logger() ErrorLoggerInterface {
	t.mu.RLock()
	l := t.config.Logger
	trace := t.config.Trace
	dbg := t.config.Debug
	t.mu.RUnlock()
	if l != nil {
		return l
	}
	return NewErrorLogger(ErrorLoggerConfig{Trace: trace, Debug: dbg})
}

// LogException logs err unless logging is disabled or err matches SkipLog
// (CakePHP's ExceptionTrap::logException).
func (t *ExceptionTrap) LogException(ctx context.Context, err error, req *cakehttp.ServerRequest) error {
	if err == nil {
		return nil
	}
	t.mu.RLock()
	logPtr := t.config.Log
	skipErrors := t.config.SkipLog
	skipPreds := t.config.SkipLogPredicates
	trace := t.config.Trace
	t.mu.RUnlock()

	if logPtr != nil && !*logPtr {
		return nil
	}
	if shouldSkipLog(err, skipErrors, skipPreds) {
		return nil
	}
	return t.Logger().LogException(ctx, err, req, trace)
}

func shouldSkipLog(err error, skipErrors []error, skipPreds []SkipPredicate) bool {
	for _, pred := range skipPreds {
		if pred != nil && pred(err) {
			return true
		}
	}
	for _, target := range skipErrors {
		if target == nil {
			continue
		}
		if errors.Is(err, target) {
			return true
		}
		if matchesErrorType(err, reflect.TypeOf(target)) {
			return true
		}
	}
	return false
}

func matchesErrorType(err error, want reflect.Type) bool {
	if err == nil || want == nil {
		return false
	}
	for _, cur := range unwrapChain(err) {
		if reflect.TypeOf(cur) == want {
			return true
		}
		if te, ok := cur.(*TracedError); ok && te.Err != nil { //nolint:errorlint // inspects wrapped error type
			if reflect.TypeOf(te.Err) == want {
				return true
			}
		}
	}
	return false
}

// HandleException logs err, dispatches "Exception.beforeRender", renders the
// error, and writes the output via the renderer (CakePHP's
// ExceptionTrap::handleException).
func (t *ExceptionTrap) HandleException(ctx context.Context, err error, req *cakehttp.ServerRequest) error {
	t.mu.RLock()
	disabled := t.disabled
	t.mu.RUnlock()
	if disabled || err == nil {
		return nil
	}

	_ = t.LogException(ctx, err, req)

	ev, dispatchErr := t.DispatchEvent(ctx, "Exception.beforeRender", map[string]any{
		"exception": err,
		"request":   req,
	}, t)
	if dispatchErr != nil {
		return dispatchErr
	}
	if ev.IsStopped() {
		return nil
	}
	if replaced, ok := ev.Data("exception").(error); ok && replaced != nil {
		err = replaced
	}

	renderer := t.Renderer(err, req) //nolint:contextcheck // Renderer constructs a WebExceptionRenderer with a synthetic fallback request when req is nil; Render receives ctx below
	var out *RenderOutput
	switch res := ev.Result().(type) {
	case *RenderOutput:
		out = res
	case *cakehttp.Response:
		out = &RenderOutput{Response: res}
	case string:
		if res != "" {
			out = &RenderOutput{Text: res}
		}
	}
	if out == nil {
		var rerr error
		out, rerr = renderer.Render(ctx)
		if rerr != nil {
			return rerr
		}
	}
	return renderer.Write(ctx, out)
}

// HandleFatalError wraps a fatal error description, file, and line in a
// FatalError (HTTP 500) and passes it to HandleException (CakePHP's
// ExceptionTrap::handleFatalError).
func (t *ExceptionTrap) HandleFatalError(ctx context.Context, description, file string, line int) error {
	fe := NewFatalError("Fatal Error: "+description, http.StatusInternalServerError, file, line, nil)
	return t.HandleException(ctx, fe, nil)
}

// HandlePanic converts a recovered panic value into an error with a Go stack
// trace and passes it to HandleException. http.ErrAbortHandler is re-panicked.
func (t *ExceptionTrap) HandlePanic(ctx context.Context, recovered any, req *cakehttp.ServerRequest) error {
	if recovered == nil {
		return nil
	}
	if recovered == http.ErrAbortHandler { //nolint:errorlint,err113 // net/http sentinel panic value
		panic(recovered)
	}
	var cause error
	if e, ok := recovered.(error); ok {
		cause = e
	}
	msg := fmt.Sprintf("Fatal Error: %v\n%s", recovered, string(debug.Stack()))
	fe := NewFatalError(msg, http.StatusInternalServerError, "", 0, cause)
	return t.HandleException(ctx, fe, req)
}
