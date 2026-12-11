package cakeerror

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync"

	"github.com/gocake-dev/gocake/core"
)

// DebugOptions controls Debug and DD output.
type DebugOptions struct {
	// ShowHTML overrides the formatter: true for HTML, false for plain text,
	// nil for the Debugger's configured formatter.
	ShowHTML *bool
	// ShowFrom controls whether the caller's file and line are included
	// (defaults to true).
	ShowFrom *bool
}

var (
	exitMu sync.RWMutex
	exitFn = os.Exit
)

func isDebugEnabled() bool {
	v, _ := core.AppConfig().Read("debug").(bool)
	return v
}

// Debug prints a debug representation of v when core.AppConfig().Read("debug")
// is true, and always returns v unchanged (CakePHP's Cake\Error\debug).
func Debug[T any](v T, opts ...DebugOptions) T {
	if !isDebugEnabled() {
		return v
	}
	var showHTML *bool
	showFrom := true
	if len(opts) > 0 {
		showHTML = opts[0].ShowHTML
		if opts[0].ShowFrom != nil {
			showFrom = *opts[0].ShowFrom
		}
	}
	var loc TraceLocation
	if showFrom {
		if _, file, line, ok := runtime.Caller(1); ok {
			loc = TraceLocation{File: file, Line: line}
		}
	}
	_ = GetDebugger().PrintVar(v, loc, showHTML)
	return v
}

// StackTrace prints the current stack trace to the Debugger's output when
// debug mode is enabled (CakePHP's Cake\Error\stackTrace).
func StackTrace(opts ...TraceOptions) {
	if !isDebugEnabled() {
		return
	}
	var o TraceOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Format == "" {
		o.Format = "text"
	}
	d := GetDebugger()
	frames := captureFrames(2)
	res, err := d.FormatTrace(frames, o)
	if err != nil {
		return
	}
	if s, ok := res.(string); ok {
		_, _ = io.WriteString(d.Output(), s)
	}
}

// DD prints a debug representation of v and terminates the process with exit
// code 1 when debug mode is enabled. When debug mode is false it is a no-op
// (CakePHP's Cake\Error\dd).
func DD(v any, opts ...DebugOptions) {
	if !isDebugEnabled() {
		return
	}
	var showHTML *bool
	if len(opts) > 0 {
		showHTML = opts[0].ShowHTML
	}
	var loc TraceLocation
	if _, file, line, ok := runtime.Caller(1); ok {
		loc = TraceLocation{File: file, Line: line}
	}
	_ = GetDebugger().PrintVar(v, loc, showHTML)
	exitMu.RLock()
	fn := exitFn
	exitMu.RUnlock()
	fn(1)
}

// Pr prints a readable representation of v when debug mode is enabled and
// returns v unchanged (CakePHP's pr()).
func Pr[T any](v T) T {
	if !isDebugEnabled() {
		return v
	}
	d := GetDebugger()
	_, _ = fmt.Fprintf(d.Output(), "\n%s\n\n", formatPr(v))
	return v
}

func formatPr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case bool:
		if x {
			return "1"
		}
		return ""
	default:
		return fmt.Sprintf("%+v", v)
	}
}

// Pj prints v as indented JSON when debug mode is enabled and returns v
// unchanged (CakePHP's pj()).
func Pj[T any](v T) T {
	if !isDebugEnabled() {
		return v
	}
	b, err := json.MarshalIndent(v, "", "    ")
	if err != nil {
		b = []byte(err.Error())
	}
	d := GetDebugger()
	_, _ = fmt.Fprintf(d.Output(), "\n%s\n\n", string(b))
	return v
}
