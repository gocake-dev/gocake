package cakeerror

import (
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/event"
)

// ErrorTrapConfig configures an ErrorTrap (CakePHP's Cake\Error\ErrorTrap).
type ErrorTrapConfig struct {
	// ErrorRenderer renders and writes RuntimeErrors. When nil, falls back to
	// ConsoleErrorRenderer.
	ErrorRenderer ErrorRenderer
	// Logger logs RuntimeErrors. When nil, falls back to NewErrorLogger().
	Logger ErrorLoggerInterface
	// Log controls whether errors are logged (defaults to true when nil).
	Log *bool
	// Trace includes stack traces in log and console error output.
	Trace bool
	// Debug overrides core.AppConfig().Read("debug") when non-nil.
	Debug *bool
	// Stderr is passed to the fallback ConsoleErrorRenderer (defaults to os.Stderr).
	Stderr io.Writer
	// IgnoredDeprecationPaths lists glob patterns (relative to RootPath) whose
	// deprecation notices are silently ignored.
	IgnoredDeprecationPaths []string
	// RootPath is stripped from file paths before matching IgnoredDeprecationPaths.
	RootPath string
	// Request optionally supplies request context to the logger.
	Request *cakehttp.ServerRequest
}

// ErrorTrap captures, logs, dispatches events for, and renders non-fatal
// runtime errors (CakePHP's ErrorTrap).
type ErrorTrap struct {
	event.Dispatcher
	mu     sync.RWMutex
	config ErrorTrapConfig
}

// NewErrorTrap creates an ErrorTrap with optional configuration.
func NewErrorTrap(cfg ...ErrorTrapConfig) *ErrorTrap {
	var c ErrorTrapConfig
	if len(cfg) > 0 {
		c = cfg[0]
	}
	return &ErrorTrap{config: c}
}

// SetRenderer replaces the configured ErrorRenderer. Passing nil restores the
// default fallback renderer.
func (t *ErrorTrap) SetRenderer(r ErrorRenderer) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.config.ErrorRenderer = r
}

// SetLogger replaces the configured ErrorLoggerInterface. Passing nil restores
// the default fallback ErrorLogger.
func (t *ErrorTrap) SetLogger(l ErrorLoggerInterface) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.config.Logger = l
}

// Renderer returns the configured ErrorRenderer, or a fallback
// ConsoleErrorRenderer when none is set.
func (t *ErrorTrap) Renderer() ErrorRenderer {
	t.mu.RLock()
	r := t.config.ErrorRenderer
	stderr := t.config.Stderr
	trace := t.config.Trace
	t.mu.RUnlock()
	if r != nil {
		return r
	}
	if stderr == nil {
		stderr = os.Stderr
	}
	return NewConsoleErrorRenderer(stderr, trace)
}

// Logger returns the configured ErrorLoggerInterface, or a fallback
// ErrorLogger when none is set.
func (t *ErrorTrap) Logger() ErrorLoggerInterface {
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

func (t *ErrorTrap) shouldLog() bool {
	t.mu.RLock()
	logPtr := t.config.Log
	t.mu.RUnlock()
	if logPtr == nil {
		return true
	}
	return *logPtr
}

func (t *ErrorTrap) debugMode() bool {
	t.mu.RLock()
	dbg := t.config.Debug
	t.mu.RUnlock()
	if dbg != nil {
		return *dbg
	}
	return isDebugEnabled()
}

// HandleError handles a runtime error at level. Fatal errors are returned as a
// *FatalError. Ignored deprecation paths return (true, nil) without logging or
// rendering. Otherwise the error is logged (if enabled), the
// "Error.beforeRender" event is dispatched, and the renderer formats and writes
// the result.
func (t *ErrorTrap) HandleError(ctx context.Context, level ErrorLevel, description, file string, line int) (bool, error) {
	if level == ErrorLevelFatal {
		return false, NewFatalError(description, int(level), file, line, nil)
	}

	if level == ErrorLevelDeprecated && t.isIgnoredDeprecation(file) {
		return true, nil
	}

	frames := captureFrames(2)
	rtErr := NewRuntimeError(level, description, file, line, frames)

	t.mu.RLock()
	trace := t.config.Trace
	req := t.config.Request
	t.mu.RUnlock()

	if t.shouldLog() {
		if err := t.Logger().LogError(ctx, rtErr, req, trace); err != nil {
			_ = t.Logger().LogException(ctx, err, req, false)
			return false, err
		}
	}

	ev, err := t.DispatchEvent(ctx, "Error.beforeRender", map[string]any{"error": rtErr}, t)
	if err != nil {
		_ = t.Logger().LogException(ctx, err, req, false)
		return false, err
	}
	if ev.IsStopped() {
		return true, nil
	}

	renderer := t.Renderer()
	var out string
	if res, ok := ev.Result().(string); ok && res != "" {
		out = res
	} else {
		out = renderer.Render(rtErr, t.debugMode())
	}
	if err := renderer.Write(out); err != nil {
		_ = t.Logger().LogException(ctx, err, req, false)
		return false, err
	}
	return true, nil
}

func (t *ErrorTrap) isIgnoredDeprecation(file string) bool {
	t.mu.RLock()
	patterns := append([]string(nil), t.config.IgnoredDeprecationPaths...)
	rootPath := t.config.RootPath
	t.mu.RUnlock()

	if len(patterns) == 0 {
		switch cfg := core.AppConfig().Read("Error.ignoredDeprecationPaths").(type) {
		case []string:
			patterns = cfg
		case []any:
			for _, item := range cfg {
				if s, ok := item.(string); ok {
					patterns = append(patterns, s)
				}
			}
		}
	}
	if len(patterns) == 0 {
		return false
	}

	rel := filepath.ToSlash(file)
	if rootPath != "" {
		rootSlash := strings.TrimRight(filepath.ToSlash(rootPath), "/") + "/"
		rel = strings.TrimPrefix(rel, rootSlash)
	}

	for _, pattern := range patterns {
		p := filepath.ToSlash(pattern)
		if matchGlob(p, rel) {
			return true
		}
	}
	return false
}

// matchGlob matches fnmatch-style glob patterns including '*' across path segments
// (as PHP's fnmatch does without FNM_PATHNAME).
func matchGlob(pattern, name string) bool {
	if ok, _ := path.Match(pattern, name); ok {
		return true
	}
	// Fallback for '*' spanning '/' (PHP fnmatch default).
	return wildcardMatch(pattern, name)
}

func wildcardMatch(pattern, s string) bool {
	px, sx := 0, 0
	starIdx, matchIdx := -1, 0
	for sx < len(s) {
		if px < len(pattern) && (pattern[px] == '?' || pattern[px] == s[sx]) {
			px++
			sx++
		} else if px < len(pattern) && pattern[px] == '*' {
			starIdx = px
			matchIdx = sx
			px++
		} else if starIdx != -1 {
			px = starIdx + 1
			matchIdx++
			sx = matchIdx
		} else {
			return false
		}
	}
	for px < len(pattern) && pattern[px] == '*' {
		px++
	}
	return px == len(pattern)
}
