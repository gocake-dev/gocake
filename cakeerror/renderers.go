package cakeerror

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync/atomic"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/core"
)

// RenderOutput is the result produced by an ExceptionRenderer: either an HTTP
// Response (for web rendering) or plain/console Text.
type RenderOutput struct {
	Response *cakehttp.Response
	Text     string
}

// String returns Text when set, otherwise the Response body if Response is non-nil.
func (o *RenderOutput) String() string {
	if o == nil {
		return ""
	}
	if o.Text != "" {
		return o.Text
	}
	if o.Response != nil {
		return string(o.Response.Body())
	}
	return ""
}

// ExceptionRenderer formats and writes an exception or error (CakePHP's
// Cake\Error\ExceptionRendererInterface).
type ExceptionRenderer interface {
	Render(ctx context.Context) (*RenderOutput, error)
	Write(ctx context.Context, output *RenderOutput) error
}

// ConsoleExceptionRendererConfig configures ConsoleExceptionRenderer.
type ConsoleExceptionRendererConfig struct {
	Stderr   io.Writer
	Trace    bool
	Debug    *bool
	Debugger *Debugger
}

// ConsoleExceptionRenderer renders exceptions for CLI output with ANSI-style
// CakePHP console tags (<error>, <info>) and optional attributes and unique
// stack traces across wrapped errors (CakePHP's ConsoleExceptionRenderer).
type ConsoleExceptionRenderer struct {
	err    error
	stderr io.Writer
	trace  bool
	debug  *bool
	dbg    *Debugger
}

// NewConsoleExceptionRenderer creates a ConsoleExceptionRenderer for err.
func NewConsoleExceptionRenderer(err error, cfg ...ConsoleExceptionRendererConfig) *ConsoleExceptionRenderer {
	r := &ConsoleExceptionRenderer{
		err:    err,
		stderr: os.Stderr,
		trace:  true,
	}
	if len(cfg) > 0 {
		c := cfg[0]
		if c.Stderr != nil {
			r.stderr = c.Stderr
		}
		r.trace = c.Trace
		r.debug = c.Debug
		r.dbg = c.Debugger
	}
	return r
}

func (r *ConsoleExceptionRenderer) debugMode() bool {
	if r.debug != nil {
		return *r.debug
	}
	return isDebugEnabled()
}

func (r *ConsoleExceptionRenderer) debugger() *Debugger {
	if r.dbg != nil {
		return r.dbg
	}
	return GetDebugger()
}

// Render formats the exception and any wrapped previous exceptions for console output.
func (r *ConsoleExceptionRenderer) Render(ctx context.Context) (*RenderOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	chain := unwrapChain(r.err)
	var lines []string
	for i, cur := range chain {
		var parent error
		if i > 0 {
			parent = chain[i-1]
		}
		lines = append(lines, r.renderException(cur, parent)...)
	}
	return &RenderOutput{Text: strings.Join(lines, "\n")}, nil
}

func (r *ConsoleExceptionRenderer) renderException(err, parent error) []string {
	prefix := ""
	if parent != nil {
		prefix = "Caused by "
	}
	file, line := ErrorFileLine(err)
	header := fmt.Sprintf("<error>%s[%s] %s</error>", prefix, errorTypeName(err), err.Error())
	if file != "" {
		header += fmt.Sprintf(" in %s on line %d", file, line)
	}
	out := []string{header}

	if r.debugMode() {
		if attrs := ExtractAttributes(err); len(attrs) > 0 {
			out = append(out, "", "<info>Exception Attributes</info>", "", formatAttributesExport(attrs))
		}
	}

	if r.trace {
		frames := ErrorFrames(err)
		if len(frames) == 0 {
			frames = captureFrames(3)
		}
		var parentFrames []StackFrame
		if parent != nil {
			parentFrames = ErrorFrames(parent)
		}
		unique := GetUniqueFrames(frames, parentFrames)
		formatted, ferr := r.debugger().FormatTrace(unique, TraceOptions{Format: "text"})
		if ferr == nil {
			if s, ok := formatted.(string); ok {
				out = append(out, "", "<info>Stack Trace:</info>", "", s, "")
			}
		}
	}

	return out
}

// Write outputs the rendered text to the configured stderr writer.
func (r *ConsoleExceptionRenderer) Write(ctx context.Context, output *RenderOutput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if output == nil {
		return nil
	}
	_, err := io.WriteString(r.stderr, output.String()+"\n")
	return err
}

// TextExceptionRenderer renders exceptions as plain text for fallback/CLI use
// (CakePHP's TextExceptionRenderer).
type TextExceptionRenderer struct {
	err    error
	stdout io.Writer
}

// NewTextExceptionRenderer creates a TextExceptionRenderer writing to stdout
// (defaults to os.Stdout).
func NewTextExceptionRenderer(err error, stdout ...io.Writer) *TextExceptionRenderer {
	w := io.Writer(os.Stdout)
	if len(stdout) > 0 && stdout[0] != nil {
		w = stdout[0]
	}
	return &TextExceptionRenderer{err: err, stdout: w}
}

// Render formats err as "<code> : <message> on line <line> of <file>\nTrace:\n<trace>".
func (r *TextExceptionRenderer) Render(ctx context.Context) (*RenderOutput, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	code := 0
	if sc, ok := r.err.(cakehttp.StatusCoder); ok { //nolint:errorlint // check direct status code first
		code = sc.StatusCode()
	} else if c := cakehttp.ErrorStatus(r.err); c != 500 {
		code = c
	}
	file, line := ErrorFileLine(r.err)
	frames := ErrorFrames(r.err)
	if len(frames) == 0 {
		frames = captureFrames(2)
	}
	if file == "" && len(frames) > 0 {
		file = frames[0].File
		line = frames[0].Line
	}
	traceStr, _ := GetDebugger().FormatTrace(frames, TraceOptions{Format: "text"})
	text := fmt.Sprintf("%d : %s on line %d of %s\nTrace:\n%v", code, r.err.Error(), line, file, traceStr)
	return &RenderOutput{Text: text}, nil
}

// Write writes the rendered text to stdout.
func (r *TextExceptionRenderer) Write(ctx context.Context, output *RenderOutput) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if output == nil {
		return nil
	}
	_, err := io.WriteString(r.stdout, output.String())
	return err
}

// ErrorRenderer formats and writes a RuntimeError handled by ErrorTrap
// (CakePHP's Cake\Error\ErrorRendererInterface).
type ErrorRenderer interface {
	Render(err *RuntimeError, debug bool) string
	Write(out string) error
}

// ConsoleErrorRenderer renders RuntimeError messages to a console writer
// (CakePHP's ConsoleErrorRenderer).
type ConsoleErrorRenderer struct {
	stderr io.Writer
	trace  bool
}

// NewConsoleErrorRenderer creates a ConsoleErrorRenderer.
func NewConsoleErrorRenderer(stderr io.Writer, trace bool) *ConsoleErrorRenderer {
	if stderr == nil {
		stderr = os.Stderr
	}
	return &ConsoleErrorRenderer{stderr: stderr, trace: trace}
}

// Render formats err for console output. Like CakePHP's ConsoleErrorRenderer,
// it renders regardless of debug mode.
func (r *ConsoleErrorRenderer) Render(err *RuntimeError, _ bool) string {
	if err == nil {
		return ""
	}
	trace := ""
	if r.trace {
		trace = "\n<info>Stack Trace:</info>\n\n" + err.TraceAsString()
	}
	return fmt.Sprintf("<error>%s: %d :: %s</error> on line %d of %s%s",
		err.Label(), int(err.Code), err.Message, err.Line, err.File, trace)
}

// Write writes out to stderr.
func (r *ConsoleErrorRenderer) Write(out string) error {
	if out == "" {
		return nil
	}
	_, err := io.WriteString(r.stderr, out+"\n")
	return err
}

// TextErrorRenderer renders RuntimeError messages as plain text when debug is
// enabled (CakePHP's TextErrorRenderer).
type TextErrorRenderer struct {
	stdout io.Writer
}

// NewTextErrorRenderer creates a TextErrorRenderer.
func NewTextErrorRenderer(stdout ...io.Writer) *TextErrorRenderer {
	w := io.Writer(os.Stdout)
	if len(stdout) > 0 && stdout[0] != nil {
		w = stdout[0]
	}
	return &TextErrorRenderer{stdout: w}
}

// Render returns empty string when debug is false, otherwise formats err and its trace.
func (r *TextErrorRenderer) Render(err *RuntimeError, debug bool) string {
	if !debug || err == nil {
		return ""
	}
	return fmt.Sprintf("%s: %d :: %s on line %d of %s\nTrace:\n%s",
		err.Label(), int(err.Code), err.Message, err.Line, err.File, err.TraceAsString())
}

// Write writes out to stdout.
func (r *TextErrorRenderer) Write(out string) error {
	if out == "" {
		return nil
	}
	_, err := io.WriteString(r.stdout, out)
	return err
}

var htmlErrSeq atomic.Uint64

// HTMLErrorRenderer renders RuntimeError messages as collapsible HTML blocks
// when debug is enabled (CakePHP's HtmlErrorRenderer).
type HTMLErrorRenderer struct {
	stdout io.Writer
	dbg    *Debugger
}

// NewHTMLErrorRenderer creates an HTMLErrorRenderer.
func NewHTMLErrorRenderer(stdout ...io.Writer) *HTMLErrorRenderer {
	w := io.Writer(os.Stdout)
	if len(stdout) > 0 && stdout[0] != nil {
		w = stdout[0]
	}
	return &HTMLErrorRenderer{stdout: w}
}

// Render returns empty string when debug is false, otherwise renders an
// HTML-escaped cake-error block with optional code excerpt and stack trace.
func (r *HTMLErrorRenderer) Render(err *RuntimeError, debug bool) string {
	if !debug || err == nil {
		return ""
	}
	dbg := r.dbg
	if dbg == nil {
		dbg = GetDebugger()
	}
	id := fmt.Sprintf("cakeErr%d", htmlErrSeq.Add(1))
	label := err.Label()
	if len(label) > 0 {
		label = strings.ToUpper(label[:1]) + label[1:]
	}
	var excerpt string
	if err.File != "" && err.Line > 0 {
		if lines, exErr := dbg.Excerpt(err.File, err.Line, 1); exErr == nil {
			excerpt = strings.Join(lines, "\n")
		}
	}
	return fmt.Sprintf(
		`<div class="cake-error"><b>%s</b> (%d): %s [in <b>%s</b>, line <b>%d</b>]<div id="%s-trace" class="cake-stack-trace"><pre id="%s-code" class="cake-code-dump">%s</pre><pre class="cake-trace">%s</pre></div></div>`,
		core.H(label),
		int(err.Code),
		core.H(err.Message),
		core.H(err.File),
		err.Line,
		id,
		id,
		excerpt,
		core.H(err.TraceAsString()),
	)
}

// Write writes out to stdout.
func (r *HTMLErrorRenderer) Write(out string) error {
	if out == "" {
		return nil
	}
	_, err := io.WriteString(r.stdout, out)
	return err
}
