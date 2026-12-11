package cakeerror

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"reflect"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/core"
)

// ErrUnknownEditor is returned when an unknown editor name is configured or
// looked up.
var ErrUnknownEditor = errors.New("unknown editor")

// ErrInvalidTraceFormat is returned when Trace or FormatTrace receives an
// unsupported format name.
var ErrInvalidTraceFormat = errors.New("invalid trace format")

// DefaultOutputMask lists the keys masked by default when Debugger exports
// maps and struct fields, matching CakePHP's Debugger::$_defaultConfig.
var DefaultOutputMask = map[string]string{
	"password": "********",
	"login":    "********",
	"host":     "********",
	"database": "********",
	"port":     "********",
	"schema":   "********",
}

var defaultEditors = map[string]string{
	"atom":     "atom://core/open/file?filename={file}&line={line}",
	"emacs":    "emacs://open?url=file://{file}&line={line}",
	"macvim":   "mvim://open/?url=file://{file}&line={line}",
	"phpstorm": "phpstorm://open?file={file}&line={line}",
	"sublime":  "subl://open?url=file://{file}&line={line}",
	"textmate": "txmt://open?url=file://{file}&line={line}",
	"vscode":   "vscode://file/{file}:{line}",
	"vscodium": "vscodium://file/{file}:{line}",
}

// EditorFunc builds an editor URL for a source file and line number.
type EditorFunc func(file string, line int) string

// StackFrame is one frame of a Go runtime call stack.
type StackFrame struct {
	Function  string
	File      string
	Line      int
	Reference string
}

// TraceOptions configures Debugger.Trace and Debugger.FormatTrace.
type TraceOptions struct {
	// Depth is the maximum number of frames to include (default 999).
	Depth int
	// Start skips the first Start frames (default 0).
	Start int
	// Format selects "text" (default), "array", "points", or "shortPoints".
	Format string
	// Exclude omits frames whose function/signature matches an entry.
	Exclude []string
	// ShortPath trims file paths via TrimPath when formatting points.
	ShortPath bool
}

// DebuggerConfig configures a Debugger instance.
type DebuggerConfig struct {
	OutputMask     map[string]string
	Formatter      Formatter
	Editor         string
	EditorBasePath string
	AppPath        string
	CorePath       string
	RootPath       string
	Output         io.Writer
}

// Debugger inspects values, masks sensitive fields, formats stack traces,
// generates editor URLs, and extracts source excerpts (CakePHP's Debugger).
// It is safe for concurrent use.
type Debugger struct {
	mu             sync.RWMutex
	outputMask     map[string]string
	formatter      Formatter
	editor         string
	editorBasePath string
	editors        map[string]EditorFunc
	appPath        string
	corePath       string
	rootPath       string
	output         io.Writer
}

var (
	debuggerMu      sync.RWMutex
	defaultDebugger *Debugger
)

// NewDebugger returns a Debugger initialized with DefaultOutputMask,
// predefined editors, and settings from core.AppConfig().Read("Debugger")
// overlaid with cfg when supplied.
func NewDebugger(cfg ...DebuggerConfig) *Debugger {
	d := &Debugger{
		outputMask: maps.Clone(DefaultOutputMask),
		editor:     "phpstorm",
		editors:    make(map[string]EditorFunc, len(defaultEditors)),
		output:     os.Stdout,
	}
	for name, tmpl := range defaultEditors {
		t := tmpl
		d.editors[name] = func(file string, line int) string {
			r := strings.NewReplacer("{file}", file, "{line}", strconv.Itoa(line))
			return r.Replace(t)
		}
	}
	d.loadFromAppConfig()
	if len(cfg) > 0 {
		c := cfg[0]
		if c.OutputMask != nil {
			maps.Copy(d.outputMask, c.OutputMask)
		}
		if c.Formatter != nil {
			d.formatter = c.Formatter
		}
		if c.Editor != "" {
			d.editor = c.Editor
		}
		if c.EditorBasePath != "" {
			d.editorBasePath = c.EditorBasePath
		}
		if c.AppPath != "" {
			d.appPath = c.AppPath
		}
		if c.CorePath != "" {
			d.corePath = c.CorePath
		}
		if c.RootPath != "" {
			d.rootPath = c.RootPath
		}
		if c.Output != nil {
			d.output = c.Output
		}
	}
	return d
}

func (d *Debugger) loadFromAppConfig() {
	raw, ok := core.AppConfig().Read("Debugger").(map[string]any)
	if !ok {
		return
	}
	if mask, ok := raw["outputMask"].(map[string]string); ok {
		maps.Copy(d.outputMask, mask)
	} else if maskAny, ok := raw["outputMask"].(map[string]any); ok {
		for k, v := range maskAny {
			if s, ok := v.(string); ok {
				d.outputMask[k] = s
			}
		}
	}
	if ed, ok := raw["editor"].(string); ok && ed != "" {
		d.editor = ed
	}
	if bp, ok := raw["editorBasePath"].(string); ok && bp != "" {
		d.editorBasePath = bp
	}
	if f, ok := raw["exportFormatter"].(Formatter); ok && f != nil {
		d.formatter = f
	}
}

// GetDebugger returns the singleton Debugger instance, creating it on first use
// (CakePHP's Debugger::getInstance).
func GetDebugger() *Debugger {
	debuggerMu.RLock()
	d := defaultDebugger
	debuggerMu.RUnlock()
	if d != nil {
		return d
	}
	debuggerMu.Lock()
	defer debuggerMu.Unlock()
	if defaultDebugger == nil {
		defaultDebugger = NewDebugger()
	}
	return defaultDebugger
}

// SetDebugger replaces the singleton Debugger instance and returns the
// previous one. Passing nil resets the singleton so the next GetDebugger
// creates a fresh instance from current configuration.
func SetDebugger(d *Debugger) *Debugger {
	debuggerMu.Lock()
	defer debuggerMu.Unlock()
	prev := defaultDebugger
	defaultDebugger = d
	return prev
}

// OutputMask returns a copy of the active key-masking map.
func (d *Debugger) OutputMask() map[string]string {
	d.mu.RLock()
	defer d.mu.RUnlock()
	return maps.Clone(d.outputMask)
}

// SetOutputMask updates the key-masking map. When merge is true, mask entries
// are merged into the existing map; when false, the map is replaced.
func (d *Debugger) SetOutputMask(mask map[string]string, merge bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !merge || d.outputMask == nil {
		d.outputMask = make(map[string]string, len(mask))
	}
	maps.Copy(d.outputMask, mask)
}

// SetFormatter sets the Formatter used by ExportVar and PrintVar. Passing nil
// restores automatic formatter selection.
func (d *Debugger) SetFormatter(f Formatter) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.formatter = f
}

// ExportFormatter returns the configured Formatter, or selects a default
// formatter when none is explicitly configured.
func (d *Debugger) ExportFormatter() Formatter {
	d.mu.RLock()
	f := d.formatter
	d.mu.RUnlock()
	if f != nil {
		return f
	}
	if ConsoleEnvironmentMatches() {
		return NewConsoleFormatter()
	}
	return NewTextFormatter()
}

// SetOutput sets the writer used by Dump and PrintVar (defaults to os.Stdout).
func (d *Debugger) SetOutput(w io.Writer) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if w == nil {
		w = os.Stdout
	}
	d.output = w
}

// Output returns the configured writer.
func (d *Debugger) Output() io.Writer {
	d.mu.RLock()
	defer d.mu.RUnlock()
	if d.output == nil {
		return os.Stdout
	}
	return d.output
}

// SetPaths configures the App, Core, and Root path prefixes used by TrimPath
// and EditorURL.
func (d *Debugger) SetPaths(appPath, corePath, rootPath string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.appPath = appPath
	d.corePath = corePath
	d.rootPath = rootPath
}

// SetEditorBasePath overrides the RootPath prefix in EditorURL output.
func (d *Debugger) SetEditorBasePath(basePath string) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.editorBasePath = basePath
}

// AddEditor registers an editor URL template containing {file} and {line}
// placeholders.
func (d *Debugger) AddEditor(name, template string) {
	d.AddEditorFunc(name, func(file string, line int) string {
		r := strings.NewReplacer("{file}", file, "{line}", strconv.Itoa(line))
		return r.Replace(template)
	})
}

// AddEditorFunc registers a custom editor URL generator function.
func (d *Debugger) AddEditorFunc(name string, fn EditorFunc) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.editors[name] = fn
}

// SetEditor selects the active editor by name, returning ErrUnknownEditor if
// name has not been registered.
func (d *Debugger) SetEditor(name string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if _, ok := d.editors[name]; !ok {
		known := slices.Sorted(maps.Keys(d.editors))
		return fmt.Errorf("%w: `%s` (known editors: %s)", ErrUnknownEditor, name, strings.Join(known, ", "))
	}
	d.editor = name
	return nil
}

// EditorURL returns the URL to open file at line in the configured editor.
func (d *Debugger) EditorURL(file string, line int) (string, error) {
	d.mu.RLock()
	name := d.editor
	fn, ok := d.editors[name]
	rootPath := d.rootPath
	basePath := d.editorBasePath
	d.mu.RUnlock()

	if !ok {
		return "", fmt.Errorf("%w: `%s`", ErrUnknownEditor, name)
	}
	if basePath == "" {
		if cfgBase, ok := core.AppConfig().Read("Debugger.editorBasePath").(string); ok {
			basePath = cfgBase
		}
	}
	if basePath != "" && rootPath != "" && strings.HasPrefix(file, rootPath) {
		file = basePath + strings.TrimPrefix(file, rootPath)
	}
	return fn(file, line), nil
}

// ExportVarAsNodes converts v into a Node tree up to maxDepth nesting levels
// (default 3).
func (d *Debugger) ExportVarAsNodes(v any, maxDepth ...int) Node {
	depth := 3
	if len(maxDepth) > 0 {
		depth = maxDepth[0]
	}
	mask := d.OutputMask()
	return exportValue(v, NewDebugContext(depth), mask)
}

// ExportVar exports v using the Debugger's active Formatter.
func (d *Debugger) ExportVar(v any, maxDepth ...int) string {
	node := d.ExportVarAsNodes(v, maxDepth...)
	return d.ExportFormatter().Dump(node)
}

// ExportVarAsPlainText always exports v using TextFormatter, ignoring any
// configured HTML or console formatter.
func (d *Debugger) ExportVarAsPlainText(v any, maxDepth ...int) string {
	node := d.ExportVarAsNodes(v, maxDepth...)
	return NewTextFormatter().Dump(node)
}

// Dump exports v and writes it to the Debugger's output writer wrapped in
// blank lines (CakePHP's Debugger::dump).
func (d *Debugger) Dump(v any, maxDepth ...int) error {
	exported := d.ExportVar(v, maxDepth...)
	_, err := fmt.Fprintf(d.Output(), "\n%s\n\n", exported)
	return err
}

// PrintVar exports v (up to depth 25) and writes it wrapped with location
// metadata. When showHTML is non-nil, true forces HTMLFormatter and false
// forces TextFormatter for this call.
func (d *Debugger) PrintVar(v any, location TraceLocation, showHTML *bool) error {
	if location.File != "" {
		location.File = d.TrimPath(location.File)
	}
	var f Formatter
	if showHTML != nil {
		if *showHTML {
			f = NewHTMLFormatter()
		} else {
			f = NewTextFormatter()
		}
	} else {
		f = d.ExportFormatter()
	}
	node := d.ExportVarAsNodes(v, 25)
	contents := f.Dump(node)
	out := f.FormatWrapper(contents, location)
	_, err := io.WriteString(d.Output(), out)
	return err
}

// Log writes a plain-text dump of v with a stack trace to cakelog at level
// (default cakelog.LevelDebug). Formatting from HTML/Console formatters is
// never applied to logged output.
func (d *Debugger) Log(ctx context.Context, v any, level slog.Level, maxDepth ...int) error {
	depth := 3
	if len(maxDepth) > 0 {
		depth = maxDepth[0]
	}
	frames := captureFrames(2)
	traceOut, err := d.FormatTrace(frames, TraceOptions{Format: "text"})
	if err != nil {
		return err
	}
	exported := d.ExportVarAsPlainText(v, depth)
	msg := fmt.Sprintf("\n%s\n%s", traceOut, exported)
	_, err = cakelog.Write(ctx, level, msg)
	return err
}

var backtickCodeRe = regexp.MustCompile("`([^`]+)`")

// FormatHTMLMessage escapes message for HTML, wraps backtick-delimited inline
// code spans in <code> tags (preserving the backticks), and converts newlines
// to <br />\n (CakePHP's Debugger::formatHtmlMessage).
func FormatHTMLMessage(message string) string {
	escaped := core.H(message)
	escaped = backtickCodeRe.ReplaceAllString(escaped, "<code>`$1`</code>")
	return strings.ReplaceAll(escaped, "\n", "<br />\n")
}

// TrimPath replaces configured App, Core, or Root prefixes with short labels
// ("APP/", "CORE", "ROOT") for concise trace and debug output.
func (d *Debugger) TrimPath(path string) string {
	d.mu.RLock()
	appPath := d.appPath
	corePath := d.corePath
	rootPath := d.rootPath
	d.mu.RUnlock()

	if appPath != "" && strings.HasPrefix(path, appPath) {
		rest := strings.TrimPrefix(path, appPath)
		rest = strings.TrimPrefix(rest, "/")
		if rest == "" {
			return "APP/"
		}
		return "APP/" + rest
	}
	if corePath != "" && strings.HasPrefix(path, corePath) {
		return "CORE" + strings.TrimPrefix(path, corePath)
	}
	if rootPath != "" && strings.HasPrefix(path, rootPath) {
		return "ROOT" + strings.TrimPrefix(path, rootPath)
	}
	return path
}

// Excerpt reads contextLines lines before and after the 1-based line number in
// file, HTML-escapes each line, and wraps the target line in
// <span class="code-highlight">...</span>. Returns nil when the file does not
// exist, is empty, or line is out of range.
func (d *Debugger) Excerpt(file string, line, contextLines int) ([]string, error) {
	if file == "" || line <= 0 {
		return nil, nil
	}
	f, err := os.Open(file)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()

	var lines []string
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		lines = append(lines, scanner.Text())
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if len(lines) == 0 || line > len(lines) {
		return nil, nil
	}
	idx := line - 1
	start := max(idx-contextLines, 0)
	end := min(idx+contextLines, len(lines)-1)

	out := make([]string, 0, end-start+1)
	for i := start; i <= end; i++ {
		escaped := "<code>" + core.H(lines[i]) + "</code>"
		if i == idx {
			escaped = `<span class="code-highlight">` + escaped + `</span>`
		}
		out = append(out, escaped)
	}
	return out, nil
}

// Trace captures the current goroutine's stack frames and formats them
// according to opts (CakePHP's Debugger::trace).
func (d *Debugger) Trace(opts ...TraceOptions) (any, error) {
	var o TraceOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	frames := captureFrames(2)
	return d.FormatTrace(frames, o)
}

// TraceString captures and formats the current stack trace as text.
func (d *Debugger) TraceString(opts ...TraceOptions) string {
	var o TraceOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	o.Format = "text"
	frames := captureFrames(2)
	res, err := d.FormatTrace(frames, o)
	if err != nil {
		return ""
	}
	s, _ := res.(string)
	return s
}

// TraceFrames captures the current call stack skipping skip additional frames.
func TraceFrames(skip int) []StackFrame {
	return captureFrames(skip + 2)
}

func captureFrames(skip int) []StackFrame {
	pcs := make([]uintptr, 64)
	n := runtime.Callers(skip+1, pcs)
	if n == 0 {
		return nil
	}
	frames := runtime.CallersFrames(pcs[:n])
	var out []StackFrame
	for {
		fr, more := frames.Next()
		fn := fr.Function
		if fn == "" {
			fn = "[internal]"
		}
		file := fr.File
		if file == "" {
			file = "[internal]"
		}
		out = append(out, StackFrame{
			Function:  fn,
			File:      file,
			Line:      fr.Line,
			Reference: fn + "()",
		})
		if !more {
			break
		}
	}
	return out
}

// FormatTrace formats frames according to opts ("text", "array", "points", or
// "shortPoints").
func (d *Debugger) FormatTrace(frames []StackFrame, opts ...TraceOptions) (any, error) {
	var o TraceOptions
	if len(opts) > 0 {
		o = opts[0]
	}
	if o.Depth <= 0 {
		o.Depth = 999
	}
	if o.Format == "" {
		o.Format = "text"
	}
	if o.Format != "text" && o.Format != "array" && o.Format != "points" && o.Format != "shortPoints" {
		return nil, fmt.Errorf("%w: `%s` (must be `array`, `points`, `shortPoints`, or `text`)", ErrInvalidTraceFormat, o.Format)
	}

	excluded := make(map[string]struct{}, len(o.Exclude))
	for _, e := range o.Exclude {
		excluded[e] = struct{}{}
	}

	var filtered []StackFrame
	for i := o.Start; i < len(frames) && len(filtered) < o.Depth; i++ {
		fr := frames[i]
		if _, skip := excluded[fr.Function]; skip {
			continue
		}
		if fr.Reference == "" {
			if fr.Function != "" {
				fr.Reference = fr.Function + "()"
			} else {
				fr.Reference = "[main]"
			}
		}
		if fr.File == "" {
			fr.File = "[internal]"
		}
		filtered = append(filtered, fr)
	}
	if len(filtered) < o.Depth {
		filtered = append(filtered, StackFrame{
			Function:  "[main]",
			File:      "[main]",
			Line:      0,
			Reference: "[main]",
		})
	}

	switch o.Format {
	case "array":
		return filtered, nil
	case "points", "shortPoints":
		pts := make([]map[string]any, 0, len(filtered))
		for _, fr := range filtered {
			file := fr.File
			if o.Format == "shortPoints" || o.ShortPath {
				file = d.TrimPath(file)
			}
			pts = append(pts, map[string]any{
				"file":      file,
				"line":      fr.Line,
				"reference": fr.Reference,
			})
		}
		return pts, nil
	default: // "text"
		lines := make([]string, 0, len(filtered))
		for _, fr := range filtered {
			file := d.TrimPath(fr.File)
			if fr.Line > 0 {
				lines = append(lines, fmt.Sprintf("%s - %s, line %d", fr.Reference, file, fr.Line))
			} else {
				lines = append(lines, fmt.Sprintf("%s - %s", fr.Reference, file))
			}
		}
		return strings.Join(lines, "\n"), nil
	}
}

// GetUniqueFrames returns the prefix of errFrames that does not share trailing
// file+line frames with parentFrames (CakePHP's Debugger::getUniqueFrames).
func GetUniqueFrames(errFrames, parentFrames []StackFrame) []StackFrame {
	if len(parentFrames) == 0 {
		return slices.Clone(errFrames)
	}
	i := len(errFrames) - 1
	j := len(parentFrames) - 1
	for i >= 0 && j >= 0 {
		a, b := errFrames[i], parentFrames[j]
		if a.File == "" || b.File == "" || a.Line == 0 || b.Line == 0 {
			break
		}
		if a.File != b.File || a.Line != b.Line {
			break
		}
		i--
		j--
	}
	return slices.Clone(errFrames[:i+1])
}

func exportValue(v any, ctx *DebugContext, mask map[string]string) Node {
	if v == nil {
		return &ScalarNode{Type: "null", Val: nil}
	}
	return exportReflect(reflect.ValueOf(v), ctx, mask)
}

func exportReflect(rv reflect.Value, ctx *DebugContext, mask map[string]string) Node {
	if !rv.IsValid() {
		return &ScalarNode{Type: "null", Val: nil}
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return &ScalarNode{Type: "null", Val: nil}
		}
		return exportReflect(rv.Elem(), ctx, mask)
	case reflect.Bool:
		return &ScalarNode{Type: "bool", Val: rv.Bool()}
	case reflect.String:
		return &ScalarNode{Type: "string", Val: rv.String()}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return &ScalarNode{Type: "int", Val: rv.Int()}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return &ScalarNode{Type: "int", Val: rv.Uint()}
	case reflect.Float32, reflect.Float64:
		return &ScalarNode{Type: "float", Val: rv.Float()}
	case reflect.Slice:
		if rv.IsNil() {
			return &ScalarNode{Type: "null", Val: nil}
		}
		return exportSlice(rv, ctx.WithAddedDepth(), mask)
	case reflect.Array:
		return exportSlice(rv, ctx.WithAddedDepth(), mask)
	case reflect.Map:
		if rv.IsNil() {
			return &ScalarNode{Type: "null", Val: nil}
		}
		return exportMap(rv, ctx.WithAddedDepth(), mask)
	case reflect.Pointer:
		if rv.IsNil() {
			return &ScalarNode{Type: "null", Val: nil}
		}
		if rv.Elem().Kind() == reflect.Struct {
			return exportStruct(rv, ctx.WithAddedDepth(), mask)
		}
		return exportReflect(rv.Elem(), ctx, mask)
	case reflect.Struct:
		return exportStruct(rv, ctx.WithAddedDepth(), mask)
	case reflect.Func, reflect.Chan, reflect.UnsafePointer:
		return &ScalarNode{Type: rv.Type().String(), Val: fmt.Sprintf("0x%x", rv.Pointer())}
	default:
		return &SpecialNode{Val: "(unknown)"}
	}
}

func exportSlice(rv reflect.Value, ctx *DebugContext, mask map[string]string) Node {
	arr := &ArrayNode{}
	if ctx.RemainingDepth() < 0 {
		arr.Add(&ArrayItemNode{
			Key: &ScalarNode{Type: "string", Val: ""},
			Val: &SpecialNode{Val: "[maximum depth reached]"},
		})
		return arr
	}
	for i := 0; i < rv.Len(); i++ {
		itemVal := exportReflect(rv.Index(i), ctx, mask)
		arr.Add(&ArrayItemNode{
			Key: &ScalarNode{Type: "int", Val: i},
			Val: itemVal,
		})
	}
	return arr
}

func exportMap(rv reflect.Value, ctx *DebugContext, mask map[string]string) Node {
	arr := &ArrayNode{}
	if ctx.RemainingDepth() < 0 {
		arr.Add(&ArrayItemNode{
			Key: &ScalarNode{Type: "string", Val: ""},
			Val: &SpecialNode{Val: "[maximum depth reached]"},
		})
		return arr
	}
	selfPtr := rv.Pointer()
	keys := rv.MapKeys()
	slices.SortFunc(keys, func(a, b reflect.Value) int {
		if a.Kind() == reflect.Int && b.Kind() == reflect.Int {
			return cmp.Compare(a.Int(), b.Int())
		}
		return cmp.Compare(fmt.Sprint(a), fmt.Sprint(b))
	})
	for _, k := range keys {
		keyNode := exportReflect(k, ctx, mask)
		val := rv.MapIndex(k)
		var valNode Node
		if k.Kind() == reflect.String {
			if replacement, masked := mask[k.String()]; masked {
				valNode = &ScalarNode{Type: "string", Val: replacement}
			}
		}
		if valNode == nil {
			elem := val
			if elem.Kind() == reflect.Interface && !elem.IsNil() {
				elem = elem.Elem()
			}
			if elem.Kind() == reflect.Map && elem.Pointer() == selfPtr {
				valNode = exportMap(elem, ctx.WithAddedDepth(), mask)
			} else {
				valNode = exportReflect(val, ctx, mask)
			}
		}
		arr.Add(&ArrayItemNode{Key: keyNode, Val: valNode})
	}
	return arr
}

func exportStruct(rv reflect.Value, ctx *DebugContext, mask map[string]string) Node {
	var ptr uintptr
	structVal := rv
	typeName := rv.Type().String()
	if rv.Kind() == reflect.Pointer {
		ptr = rv.Pointer()
		structVal = rv.Elem()
		typeName = structVal.Type().String()
	}

	if ptr != 0 && ctx.HasReference(ptr) {
		return &ReferenceNode{Class: typeName, ID: ctx.ReferenceID(ptr)}
	}
	id := ctx.ReferenceID(ptr)
	node := &ClassNode{Class: typeName, ID: id}
	if ctx.RemainingDepth() <= 0 {
		return node
	}

	// Support DebugInfoer / SafeDebugInfoer on exported values.
	if rv.CanInterface() {
		if info, handled, special := tryDebugInfo(rv.Interface()); handled {
			if special != nil {
				return special
			}
			for _, k := range slices.Sorted(maps.Keys(info)) {
				var valNode Node
				if replacement, masked := mask[k]; masked {
					valNode = &ScalarNode{Type: "string", Val: replacement}
				} else {
					valNode = exportValue(info[k], ctx, mask)
				}
				node.AddProperty(&PropertyNode{
					Name:       "'" + k + "'",
					Visibility: "",
					Val:        valNode,
				})
			}
			return node
		}
	}

	rt := structVal.Type()
	propCtx := ctx.WithAddedDepth()
	for i := 0; i < rt.NumField(); i++ {
		sf := rt.Field(i)
		fv := structVal.Field(i)
		vis := "public"
		if !sf.IsExported() {
			vis = "private"
		}
		var valNode Node
		if vis == "public" {
			if replacement, ok := lookupFieldMask(sf, mask); ok {
				valNode = &ScalarNode{Type: "string", Val: replacement}
			}
		}
		if valNode == nil {
			valNode = exportReflect(fv, propCtx, mask)
		}
		node.AddProperty(&PropertyNode{
			Name:       sf.Name,
			Visibility: vis,
			Val:        valNode,
		})
	}
	return node
}

func lookupFieldMask(sf reflect.StructField, mask map[string]string) (string, bool) {
	if r, ok := mask[sf.Name]; ok {
		return r, true
	}
	if r, ok := mask[strings.ToLower(sf.Name)]; ok {
		return r, true
	}
	if tag := sf.Tag.Get("json"); tag != "" {
		name, _, _ := strings.Cut(tag, ",")
		if name != "" && name != "-" {
			if r, ok := mask[name]; ok {
				return r, true
			}
		}
	}
	return "", false
}

func tryDebugInfo(val any) (info map[string]any, handled bool, special *SpecialNode) {
	defer func() {
		if r := recover(); r != nil {
			handled = true
			special = &SpecialNode{Val: fmt.Sprintf("(unable to export object: %v)", r)}
		}
	}()
	if sdi, ok := val.(SafeDebugInfoer); ok {
		m, err := sdi.DebugInfo()
		if err != nil {
			return nil, true, &SpecialNode{Val: fmt.Sprintf("(unable to export object: %s)", err.Error())}
		}
		return m, true, nil
	}
	if di, ok := val.(DebugInfoer); ok {
		return di.DebugInfo(), true, nil
	}
	return nil, false, nil
}
