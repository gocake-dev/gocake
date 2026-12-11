package cakeerror_test

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakeerror"
	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/core"
)

func setAppDebug(t *testing.T, enabled bool) {
	t.Helper()
	prev := core.AppConfig().Read("debug")
	_ = core.AppConfig().Write("debug", enabled)
	t.Cleanup(func() {
		_ = core.AppConfig().Write("debug", prev)
	})
}

func newTextDebugger(buf *bytes.Buffer) *cakeerror.Debugger {
	return cakeerror.NewDebugger(cakeerror.DebuggerConfig{
		Formatter: cakeerror.NewTextFormatter(),
		Output:    buf,
	})
}

// Trimming configured application, core, and root prefixes keeps stack traces
// concise without leaking full filesystem paths.
//
// Ports: Error/DebuggerTest::testTrimPath
func TestDebuggerTrimPath(t *testing.T) {
	d := cakeerror.NewDebugger()
	d.SetPaths("/srv/myapp/src/", "/srv/vendor/cakephp", "/srv/myapp")

	if got := d.TrimPath("/srv/myapp/src/"); got != "APP/" {
		t.Errorf("TrimPath(app) = %q, want APP/", got)
	}
	if got := d.TrimPath("/srv/vendor/cakephp/src/"); got != "CORE/src/" {
		t.Errorf("TrimPath(core) = %q, want CORE/src/", got)
	}
	if got := d.TrimPath("/srv/myapp/config/app.go"); got != "ROOT/config/app.go" {
		t.Errorf("TrimPath(root) = %q, want ROOT/config/app.go", got)
	}
	if got := d.TrimPath("Some/Other/Path"); got != "Some/Other/Path" {
		t.Errorf("TrimPath(other) = %q, want unchanged", got)
	}
}

// Excerpt reads surrounding context lines from a source file, clamps at file
// boundaries, returns empty for missing files, and highlights the target line.
//
// Ports: Error/DebuggerTest::testExcerpt
func TestDebuggerExcerpt(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sample.go")
	lines := []string{
		"package sample",
		"",
		"func alpha() {",
		"\tprintln(\"<tag>\")",
		"}",
		"func beta() {}",
		"func gamma() {}",
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	d := cakeerror.NewDebugger()

	// Mid-file with context=2 gives 5 lines, center highlighted and HTML-escaped.
	ex, err := d.Excerpt(path, 4, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(ex) != 5 {
		t.Fatalf("len(ex) = %d, want 5", len(ex))
	}
	if !strings.Contains(ex[2], `class="code-highlight"`) || !strings.Contains(ex[2], "&lt;tag&gt;") {
		t.Errorf("highlighted line = %q", ex[2])
	}

	// Boundary clamping at line 1 and last line.
	ex1, err := d.Excerpt(path, 1, 2)
	if err != nil || len(ex1) != 3 {
		t.Fatalf("line 1 excerpt: len=%d err=%v, want 3", len(ex1), err)
	}
	exLast, err := d.Excerpt(path, len(lines), 2)
	if err != nil || len(exLast) != 3 {
		t.Fatalf("last line excerpt: len=%d err=%v, want 3", len(exLast), err)
	}

	// Missing file returns empty slice without error.
	exMissing, err := d.Excerpt("[internal]", 1, 2)
	if err != nil || len(exMissing) != 0 {
		t.Fatalf("missing file excerpt: len=%d err=%v, want empty", len(exMissing), err)
	}
}

type sampleStruct struct {
	Int    int
	Float  float64
	Str    string
	hidden string
}

// ExportVar formats structs, maps, slices, scalars, depth limits, and zero
// values unambiguously so developers can distinguish empty, nil, false, "0",
// and 0 at a glance.
//
// Ports: Error/DebuggerTest::testExportVar, Error/DebuggerTest::testExportVarZero, Error/DebuggerTest::testExportVarAsPlainText, Error/DebuggerTest::testExportVarAsNodes
func TestDebuggerExportVarAndNodes(t *testing.T) {
	d := newTextDebugger(&bytes.Buffer{})

	s := &sampleStruct{Int: 2, Float: 1.333, Str: "  ", hidden: "secret"}
	got := d.ExportVar(s)
	for _, want := range []string{
		"object(cakeerror_test.sampleStruct) id:0 {",
		"Int => (int) 2",
		"Float => (float) 1.333",
		"Str => '  '",
		"[private] hidden => 'secret'",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("ExportVar(struct) missing %q:\n%s", want, got)
		}
	}

	// Int-keyed map and depth cap.
	intMap := map[int]string{1: "Index one", 5: "Index five"}
	gotMap := d.ExportVar(intMap)
	if !strings.Contains(gotMap, "(int) 1 => 'Index one'") || !strings.Contains(gotMap, "(int) 5 => 'Index five'") {
		t.Errorf("ExportVar(intMap) = %s", gotMap)
	}
	nested := map[string]any{"a": map[string]any{"b": "deep"}}
	gotNested := d.ExportVar(nested, 1)
	if !strings.Contains(gotNested, "[maximum depth reached]") {
		t.Errorf("ExportVar depth=1 missing cap:\n%s", gotNested)
	}
	if d.ExportVar(false) != "false" {
		t.Errorf("ExportVar(false) = %q", d.ExportVar(false))
	}

	// Zero values remain distinct.
	zeros := map[string]any{
		"nothing": "",
		"null":    nil,
		"false":   false,
		"szero":   "0",
		"zero":    0,
	}
	gotZeros := d.ExportVar(zeros)
	for _, want := range []string{
		"'nothing' => ''",
		"'null' => null",
		"'false' => false",
		"'szero' => '0'",
		"'zero' => (int) 0",
	} {
		if !strings.Contains(gotZeros, want) {
			t.Errorf("ExportVar(zeros) missing %q:\n%s", want, gotZeros)
		}
	}

	// ExportVarAsPlainText ignores ConsoleFormatter.
	d.SetFormatter(cakeerror.NewConsoleFormatter())
	if plain := d.ExportVarAsPlainText(123); plain != "(int) 123" {
		t.Errorf("ExportVarAsPlainText(123) = %q, want '(int) 123'", plain)
	}

	// ExportVarAsNodes builds structured Node trees.
	node := d.ExportVarAsNodes(intMap)
	arrNode, ok := node.(*cakeerror.ArrayNode)
	if !ok || len(arrNode.Items) != 2 {
		t.Fatalf("ExportVarAsNodes = %T (len %d), want *ArrayNode len 2", node, len(node.Children()))
	}
	depthNode := d.ExportVarAsNodes(nested, 1).(*cakeerror.ArrayNode)
	inner := depthNode.Items[0].Val.(*cakeerror.ArrayNode)
	if _, ok := inner.Items[0].Val.(*cakeerror.SpecialNode); !ok {
		t.Errorf("expected SpecialNode at max depth, got %T", inner.Items[0].Val)
	}
}

type cyclicNode struct {
	Name  string
	Child *cyclicNode
}

// Cyclic pointer graphs emit ReferenceNode back-references and cyclic maps
// terminate at the depth limit instead of causing infinite recursion.
//
// Ports: Error/DebuggerTest::testExportVarCyclicRef, Error/DebuggerTest::testExportVarRecursion
func TestDebuggerExportVarCycles(t *testing.T) {
	d := newTextDebugger(&bytes.Buffer{})

	parent := &cyclicNode{Name: "parent"}
	middle := &cyclicNode{Name: "middle", Child: parent}
	parent.Child = middle

	got := d.ExportVar(parent, 6)
	if !strings.Contains(got, "object(cakeerror_test.cyclicNode) id:0 {") ||
		!strings.Contains(got, "object(cakeerror_test.cyclicNode) id:1 {") ||
		!strings.Contains(got, "Child => object(cakeerror_test.cyclicNode) id:0 {}") {
		t.Errorf("cyclic struct export unexpected:\n%s", got)
	}

	cyclicMap := map[string]any{}
	cyclicMap["foo"] = cyclicMap
	gotMap := d.ExportVar(cyclicMap, 2)
	if !strings.Contains(gotMap, "[maximum depth reached]") {
		t.Errorf("cyclic map did not terminate with max depth:\n%s", gotMap)
	}
}

type debuggableThing struct {
	inner *debuggableThing
}

func (d *debuggableThing) DebugInfo() map[string]any {
	return map[string]any{
		"foo":   "bar",
		"inner": d.inner,
	}
}

type failingDebugInfo struct{}

func (failingDebugInfo) DebugInfo() (map[string]any, error) {
	return nil, errors.New("from __debugInfo")
}

// Types implementing DebugInfoer customize their exported representation, and
// errors from SafeDebugInfoer produce a safe fallback marker rather than crashing.
//
// Ports: Error/DebuggerTest::testDebugInfo, Error/DebuggerTest::testExportVarDebugInfo, Error/DebuggerTest::testExportVarInvalidDebugInfo
func TestDebuggerDebugInfo(t *testing.T) {
	d := newTextDebugger(&bytes.Buffer{})

	thing := &debuggableThing{inner: &debuggableThing{}}
	got := d.ExportVar(thing, 2)
	for _, want := range []string{
		"object(cakeerror_test.debuggableThing) id:0 {",
		"'foo' => 'bar'",
		"'inner' => object(cakeerror_test.debuggableThing) id:1 {}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("DebugInfo export missing %q:\n%s", want, got)
		}
	}

	gotErr := d.ExportVar(failingDebugInfo{})
	if gotErr != "(unable to export object: from __debugInfo)" {
		t.Errorf("invalid DebugInfo = %q", gotErr)
	}
}

type securityThing struct {
	Password string
	Username string
	Email    string
}

// Default and custom output masks hide sensitive keys (passwords, credentials)
// in exported maps and struct fields while leaving non-sensitive keys visible.
//
// Ports: Error/DebuggerTest::testDefaultOutputMaskContainsAllKeys, Error/DebuggerTest::testDefaultOutputMaskMasksPassword, Error/DebuggerTest::testDefaultMaskOnObjectProperties, Error/DebuggerTest::testCustomMaskMergesWithDefaults, Error/DebuggerTest::testNonDefaultKeysAreNotMasked, Error/DebuggerTest::testSetOutputMask
func TestDebuggerOutputMaskDefaultsAndMerge(t *testing.T) {
	d := newTextDebugger(&bytes.Buffer{})

	mask := d.OutputMask()
	for _, k := range []string{"password", "login", "host", "database", "port", "schema"} {
		if mask[k] != "********" {
			t.Errorf("default mask[%q] = %q, want ********", k, mask[k])
		}
	}

	outMap := d.ExportVar(map[string]any{"password": "supersecret"})
	if !strings.Contains(outMap, "********") || strings.Contains(outMap, "supersecret") {
		t.Errorf("password was not masked:\n%s", outMap)
	}

	outStruct := d.ExportVar(&securityThing{Password: "pass1234", Username: "admin", Email: "test@example.com"})
	if !strings.Contains(outStruct, "********") || strings.Contains(outStruct, "pass1234") {
		t.Errorf("struct password was not masked:\n%s", outStruct)
	}
	if !strings.Contains(outStruct, "'admin'") || !strings.Contains(outStruct, "'test@example.com'") {
		t.Errorf("non-default fields should not be masked:\n%s", outStruct)
	}

	// Custom mask merges with defaults.
	d.SetOutputMask(map[string]string{"api_key": "SECRET"}, true)
	m2 := d.OutputMask()
	if m2["api_key"] != "SECRET" || m2["password"] != "********" || m2["host"] != "********" {
		t.Errorf("merged mask unexpected: %v", m2)
	}

	// Overwrite replaces all keys.
	d.SetOutputMask(map[string]string{}, false)
	if len(d.OutputMask()) != 0 {
		t.Errorf("replaced mask should be empty, got %v", d.OutputMask())
	}
}

// Output masks can be loaded from application configuration and apply to both
// maps and exported struct properties.
//
// Ports: Error/DebuggerTest::testConfigureOutputMask, Error/DebuggerTest::testMaskArray, Error/DebuggerTest::testMaskObject
func TestDebuggerConfigureAndApplyMask(t *testing.T) {
	prev := core.AppConfig().Read("Debugger")
	t.Cleanup(func() { _ = core.AppConfig().Write("Debugger", prev) })

	_ = core.AppConfig().Write("Debugger.outputMask", map[string]string{"wow": "xxx"})
	d := cakeerror.NewDebugger(cakeerror.DebuggerConfig{Formatter: cakeerror.NewTextFormatter()})

	outCfg := d.ExportVar(map[string]any{"wow": "pass1234"})
	if !strings.Contains(outCfg, "'xxx'") || strings.Contains(outCfg, "pass1234") {
		t.Errorf("configured mask not applied:\n%s", outCfg)
	}

	d.SetOutputMask(map[string]string{"password": "[**********]"}, true)
	outArr := d.ExportVar(map[string]any{"password": "pass1234"})
	if !strings.Contains(outArr, "'password' => '[**********]'") {
		t.Errorf("masked array = %s", outArr)
	}
	outObj := d.ExportVar(&securityThing{Password: "pass1234"})
	if !strings.Contains(outObj, "Password => '[**********]'") {
		t.Errorf("masked struct = %s", outObj)
	}
}

// Debugger.Log always logs plain-text dumps with stack traces through cakelog,
// respecting maxDepth and ignoring HTML/Console formatters.
//
// Ports: Error/DebuggerTest::testLog, Error/DebuggerTest::testLogShouldNotApplyFormatting, Error/DebuggerTest::testLogDepth
func TestDebuggerLog(t *testing.T) {
	cakelog.Reset()
	t.Cleanup(cakelog.Reset)
	arr := &cakelog.ArrayLog{}
	if err := cakelog.SetConfig("test", arr); err != nil {
		t.Fatal(err)
	}

	d := cakeerror.NewDebugger(cakeerror.DebuggerConfig{Formatter: cakeerror.NewConsoleFormatter()})
	ctx := context.Background()

	if err := d.Log(ctx, "cool", cakelog.LevelDebug); err != nil {
		t.Fatal(err)
	}
	if err := d.Log(ctx, []string{"whatever", "here"}, cakelog.LevelDebug); err != nil {
		t.Fatal(err)
	}
	msgs := arr.Read()
	if len(msgs) != 2 {
		t.Fatalf("got %d log entries, want 2", len(msgs))
	}
	if !strings.Contains(msgs[0], "TestDebuggerLog") || !strings.Contains(msgs[0], "'cool'") || !strings.Contains(msgs[0], "[main]") {
		t.Errorf("log[0] unexpected:\n%s", msgs[0])
	}
	if !strings.Contains(msgs[1], "'whatever'") || !strings.Contains(msgs[1], "'here'") {
		t.Errorf("log[1] unexpected:\n%s", msgs[1])
	}

	// Never applies ANSI or HTML formatting when logging.
	arr.Clear()
	d.SetFormatter(cakeerror.NewHTMLFormatter())
	if err := d.Log(ctx, 123, cakelog.LevelDebug); err != nil {
		t.Fatal(err)
	}
	d.SetFormatter(cakeerror.NewConsoleFormatter())
	if err := d.Log(ctx, 123, cakelog.LevelDebug); err != nil {
		t.Fatal(err)
	}
	for i, m := range arr.Read() {
		if !strings.Contains(m, "(int) 123") || strings.Contains(m, "\033[") || strings.Contains(m, "<style") {
			t.Errorf("log[%d] contained formatting:\n%s", i, m)
		}
	}

	// Respects maxDepth=0.
	arr.Clear()
	if err := d.Log(ctx, map[string]any{"outer": map[string]any{"veryRandomName": "val"}}, cakelog.LevelDebug, 0); err != nil {
		t.Fatal(err)
	}
	depthMsg := arr.Read()[0]
	if strings.Contains(depthMsg, "veryRandomName") || !strings.Contains(depthMsg, "[maximum depth reached]") {
		t.Errorf("depth=0 log leaked deep key:\n%s", depthMsg)
	}
}

// Debugger.Dump writes exported output with configurable depth, PrintVar wraps
// output in plain text or HTML with optional location headers, and GetDebugger
// manages the process-wide singleton.
//
// Ports: Error/DebuggerTest::testDump, Error/DebuggerTest::testPrintVar, Error/DebuggerTest::testGetInstance, Error/DebuggerTest::testFormatHtmlMessage
func TestDebuggerDumpPrintVarSingletonAndHTMLMessage(t *testing.T) {
	var buf bytes.Buffer
	d := newTextDebugger(&buf)

	if err := d.Dump(map[string]any{"a": map[string]any{"b": "c"}}, 1); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(buf.String(), "\n") || !strings.Contains(buf.String(), "[maximum depth reached]") {
		t.Errorf("Dump output unexpected:\n%s", buf.String())
	}

	// PrintVar plain text and HTML modes.
	buf.Reset()
	fFalse, fTrue := false, true
	if err := d.PrintVar("this-is-a-test", cakeerror.TraceLocation{File: "app.go", Line: 10}, &fFalse); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "app.go (line 10)\n########## DEBUG ##########\n'this-is-a-test'") {
		t.Errorf("PrintVar text output unexpected:\n%s", buf.String())
	}

	buf.Reset()
	cakeerror.ResetHTMLHeader()
	if err := d.PrintVar("<div>this-is-a-test</div>", cakeerror.TraceLocation{File: "app.go", Line: 10}, &fTrue); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `class="cake-debug-output cake-debug"`) || !strings.Contains(buf.String(), "&lt;div&gt;this-is-a-test&lt;/div&gt;") {
		t.Errorf("PrintVar HTML output unexpected:\n%s", buf.String())
	}

	buf.Reset()
	if err := d.PrintVar("plain", cakeerror.TraceLocation{}, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "########## DEBUG ##########\n'plain'") {
		t.Errorf("PrintVar default output unexpected:\n%s", buf.String())
	}

	// Singleton get/set.
	custom := cakeerror.NewDebugger()
	prev := cakeerror.SetDebugger(custom)
	t.Cleanup(func() { cakeerror.SetDebugger(prev) })
	if cakeerror.GetDebugger() != custom {
		t.Errorf("GetDebugger() did not return custom singleton")
	}

	// FormatHTMLMessage escapes HTML, wraps backticks in <code>, converts newlines.
	gotMsg := cakeerror.FormatHTMLMessage("Some `code` and <script>alert(\"x\")</script>\nnext")
	if !strings.Contains(gotMsg, "<code>`code`</code>") ||
		strings.Contains(gotMsg, "<script>") ||
		!strings.Contains(gotMsg, "<br />\nnext") {
		t.Errorf("FormatHTMLMessage = %q", gotMsg)
	}
}

// Trace supports excluding specific function frames, trimming paths in
// shortPoints format, and computing unique frames between wrapped errors.
//
// Ports: Error/DebuggerTest::testTraceExclude, Error/DebuggerTest::testTraceShortPoints, Error/DebuggerTest::testGetUniqueFrames
func TestDebuggerTraceAndUniqueFrames(t *testing.T) {
	d := cakeerror.NewDebugger()
	_, thisFile, _, _ := runtime.Caller(0)
	d.SetPaths("", filepath.Dir(thisFile), "")

	textAny, err := d.Trace(cakeerror.TraceOptions{Format: "text"})
	if err != nil {
		t.Fatal(err)
	}
	text := textAny.(string)
	if !strings.Contains(text, "TestDebuggerTraceAndUniqueFrames") {
		t.Errorf("Trace did not contain test function:\n%s", text)
	}

	// Exclude current test function by its full function name.
	framesAny, err := d.Trace(cakeerror.TraceOptions{Format: "array"})
	if err != nil {
		t.Fatal(err)
	}
	frames := framesAny.([]cakeerror.StackFrame)
	var selfFn string
	for _, fr := range frames {
		if strings.Contains(fr.Function, "TestDebuggerTraceAndUniqueFrames") {
			selfFn = fr.Function
			break
		}
	}
	excludedAny, err := d.Trace(cakeerror.TraceOptions{Format: "text", Exclude: []string{selfFn}})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(excludedAny.(string), "TestDebuggerTraceAndUniqueFrames") {
		t.Errorf("excluded function still appeared in trace:\n%s", excludedAny)
	}

	// shortPoints trims file paths using configured prefixes.
	ptsAny, err := d.Trace(cakeerror.TraceOptions{Format: "shortPoints"})
	if err != nil {
		t.Fatal(err)
	}
	pts := ptsAny.([]map[string]any)
	if len(pts) == 0 || !strings.HasPrefix(pts[0]["file"].(string), "CORE/") {
		t.Errorf("shortPoints[0] = %v, want CORE/ prefix", pts[0])
	}

	// GetUniqueFrames strips shared trailing frames.
	parentFrames := []cakeerror.StackFrame{
		{File: "a.go", Line: 10, Function: "a"},
		{File: "main.go", Line: 1, Function: "main"},
	}
	childFrames := []cakeerror.StackFrame{
		{File: "helper.go", Line: 20, Function: "helper"},
		{File: "a.go", Line: 10, Function: "a"},
		{File: "main.go", Line: 1, Function: "main"},
	}
	unique := cakeerror.GetUniqueFrames(childFrames, parentFrames)
	if len(unique) != 1 || unique[0].Function != "helper" {
		t.Errorf("GetUniqueFrames = %v, want only [helper]", unique)
	}
	if all := cakeerror.GetUniqueFrames(childFrames, nil); len(all) != 3 {
		t.Errorf("GetUniqueFrames(nil parent) = %d, want 3", len(all))
	}
}

// Editor URLs support predefined editors, AppConfig configuration, custom
// templates, closures, base path remapping, and reject unknown editor names.
//
// Ports: Error/DebuggerTest::testSetEditorInvalid, Error/DebuggerTest::testSetEditorPredefined, Error/DebuggerTest::testConfigureEditor, Error/DebuggerTest::testEditorUrlValid, Error/DebuggerTest::testEditorUrlClosure, Error/DebuggerTest::testEditorUrlWithBasePath
func TestDebuggerEditors(t *testing.T) {
	prev := core.AppConfig().Read("Debugger")
	t.Cleanup(func() { _ = core.AppConfig().Write("Debugger", prev) })

	d := cakeerror.NewDebugger()
	if err := d.SetEditor("nope"); !errors.Is(err, cakeerror.ErrUnknownEditor) {
		t.Errorf("SetEditor(nope) = %v, want ErrUnknownEditor", err)
	}
	for _, ed := range []string{"phpstorm", "macvim", "sublime", "emacs", "vscode"} {
		if err := d.SetEditor(ed); err != nil {
			t.Errorf("SetEditor(%q) failed: %v", ed, err)
		}
	}

	_ = core.AppConfig().Write("Debugger.editor", "emacs")
	dCfg := cakeerror.NewDebugger()
	u, err := dCfg.EditorURL("file.go", 123)
	if err != nil || !strings.HasPrefix(u, "emacs://") {
		t.Errorf("configured editor URL = %q, err=%v", u, err)
	}

	d.AddEditor("open", "open://{file}:{line}")
	if err := d.SetEditor("open"); err != nil {
		t.Fatal(err)
	}
	if u, err := d.EditorURL("test.go", 123); err != nil || u != "open://test.go:123" {
		t.Errorf("custom template URL = %q, err=%v", u, err)
	}

	d.AddEditorFunc("closure", func(file string, line int) string {
		return file + "/" + strings.TrimSpace(string(rune('0'+line/100))) + "23"
	})
	d.AddEditorFunc("closure2", func(file string, line int) string {
		return file + "/123"
	})
	if err := d.SetEditor("closure2"); err != nil {
		t.Fatal(err)
	}
	if u, err := d.EditorURL("test.go", 123); err != nil || u != "test.go/123" {
		t.Errorf("closure URL = %q, err=%v", u, err)
	}

	d.SetPaths("", "", "/srv/app")
	d.SetEditorBasePath("/workspace/myapp")
	if err := d.SetEditor("phpstorm"); err != nil {
		t.Fatal(err)
	}
	if u, err := d.EditorURL("/srv/app/controller/users.go", 10); err != nil || u != "phpstorm://open?file=/workspace/myapp/controller/users.go&line=10" {
		t.Errorf("basePath URL = %q, err=%v", u, err)
	}
}

// Package debug helpers (Debug, Pr, Pj, StackTrace, DD) emit formatted output
// when debug mode is on and stay completely silent when debug mode is off.
//
// Ports: Error/FunctionsTest::testDebug, Error/FunctionsTest::testPr, Error/FunctionsTest::testPj, Error/FunctionsTest::testStackTrace, Error/FunctionsGlobalTest::testDebugDisabled, Error/FunctionsGlobalTest::testDdDisabled
func TestDebugHelperFunctions(t *testing.T) {
	setAppDebug(t, true)
	var buf bytes.Buffer
	prev := cakeerror.SetDebugger(newTextDebugger(&buf))
	t.Cleanup(func() { cakeerror.SetDebugger(prev) })

	fFalse, fTrue := false, true
	if ret := cakeerror.Debug("this-is-a-test", cakeerror.DebugOptions{ShowHTML: &fFalse}); ret != "this-is-a-test" {
		t.Errorf("Debug returned %q", ret)
	}
	if !strings.Contains(buf.String(), "(line ") || !strings.Contains(buf.String(), "'this-is-a-test'") {
		t.Errorf("Debug text output unexpected:\n%s", buf.String())
	}

	buf.Reset()
	cakeerror.Debug("<div>x</div>", cakeerror.DebugOptions{ShowHTML: &fTrue, ShowFrom: &fFalse})
	if strings.Contains(buf.String(), "(line ") || !strings.Contains(buf.String(), "&lt;div&gt;x&lt;/div&gt;") {
		t.Errorf("Debug HTML ShowFrom=false output unexpected:\n%s", buf.String())
	}

	buf.Reset()
	if ret := cakeerror.Pr(true); !ret {
		t.Errorf("Pr(true) returned false")
	}
	if buf.String() != "\n1\n\n" {
		t.Errorf("Pr(true) output = %q", buf.String())
	}

	buf.Reset()
	if ret := cakeerror.Pj(map[string]string{"this": "is"}); ret["this"] != "is" {
		t.Errorf("Pj returned unexpected map")
	}
	if !strings.Contains(buf.String(), `"this": "is"`) {
		t.Errorf("Pj output = %q", buf.String())
	}

	buf.Reset()
	cakeerror.StackTrace()
	if !strings.Contains(buf.String(), "TestDebugHelperFunctions") {
		t.Errorf("StackTrace output = %q", buf.String())
	}

	// With debug disabled, Debug, StackTrace, and DD are silent no-ops.
	setAppDebug(t, false)
	buf.Reset()
	if ret := cakeerror.Debug("quiet"); ret != "quiet" || buf.Len() != 0 {
		t.Errorf("Debug disabled: ret=%q out=%q", ret, buf.String())
	}
	cakeerror.StackTrace()
	cakeerror.DD("quiet")
	if buf.Len() != 0 {
		t.Errorf("DD/StackTrace disabled wrote %q", buf.String())
	}
}
