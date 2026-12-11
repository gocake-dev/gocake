package cakelog_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"log/syslog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

type customFormatter struct {
	prefix string
}

func (f customFormatter) Format(_ context.Context, r slog.Record) (string, error) {
	return f.prefix + cakelog.LevelName(r.Level) + "|" + r.Message, nil
}

type jsonHolder struct {
	Foo string `json:"foo"`
}

func (j jsonHolder) MarshalJSON() ([]byte, error) {
	type alias jsonHolder
	return json.Marshal(alias(j))
}

type textHolder string

func (t textHolder) MarshalText() ([]byte, error) { return []byte(t), nil }

type stringerHolder string

func (s stringerHolder) String() string { return string(s) }

type toArrayHolder struct {
	items []string
}

func (h toArrayHolder) ToArray() []string { return h.items }

type debugInfoHolder struct {
	info map[string]any
}

func (h debugInfoHolder) DebugInfo() map[string]any { return h.info }

type spyConsoleOutput struct {
	lines [][]string
	modes []console.OutputMode
}

func (s *spyConsoleOutput) WriteLines(lines []string, _ int) (int, error) {
	s.lines = append(s.lines, slices.Clone(lines))
	return len(strings.Join(lines, "\n")), nil
}

func (s *spyConsoleOutput) SetOutputAs(mode console.OutputMode) {
	s.modes = append(s.modes, mode)
}

type syslogEntry struct {
	priority syslog.Priority
	message  string
}

type fakeSyslogWriter struct {
	mu      sync.Mutex
	entries []syslogEntry
	closed  int
}

func (w *fakeSyslogWriter) WriteLine(priority syslog.Priority, message string) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.entries = append(w.entries, syslogEntry{priority: priority, message: message})
	return nil
}

func (w *fakeSyslogWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.closed++
	return nil
}

func newLocalLog(t *testing.T, name string, engine cakelog.Engine) *cakelog.Log {
	t.Helper()
	var l cakelog.Log
	if err := l.SetConfig(name, engine); err != nil {
		t.Fatalf("set config %q: %v", name, err)
	}
	return &l
}

// Engines accept both custom Formatter implementations and FormatterFunc hooks.
// Ports: Log/Engine/BaseLogTest::testCustomFormatter
func TestBaseLogCustomFormatter(t *testing.T) {
	arr := &cakelog.ArrayLog{Formatter: customFormatter{prefix: "custom:"}}
	l := newLocalLog(t, "array", arr)
	if ok, err := l.Info(t.Context(), "hello"); !ok || err != nil {
		t.Fatalf("Info = %v, %v", ok, err)
	}
	if got := arr.Read(); !slices.Equal(got, []string{"custom:info|hello"}) {
		t.Fatalf("array messages = %q", got)
	}

	var buf bytes.Buffer
	fnFmt := cakelog.FormatterFunc(func(_ context.Context, r slog.Record) (string, error) {
		return "[" + cakelog.LevelName(r.Level) + "] " + r.Message, nil
	})
	cl := cakelog.NewConsoleLog(&buf, fnFmt)
	l2 := newLocalLog(t, "console", cl)
	if ok, err := l2.Warning(t.Context(), "watch out"); !ok || err != nil {
		t.Fatalf("Warning = %v, %v", ok, err)
	}
	if got := buf.String(); got != "[warning] watch out\n" {
		t.Fatalf("console output = %q", got)
	}
}

// Unicode characters remain unescaped through text, JSON, and placeholder formatting.
// Ports: Log/Engine/BaseLogTest::testLogUnicodeString
func TestBaseLogUnicodeString(t *testing.T) {
	needles := []string{"ä", "ö", "ü"}
	joined := strings.Join(needles, "")

	arr := &cakelog.ArrayLog{}
	var jsonBuf bytes.Buffer
	var l cakelog.Log
	if err := l.SetConfig("array", arr); err != nil {
		t.Fatal(err)
	}
	if err := l.SetConfig("json", cakelog.NewConsoleLog(&jsonBuf, cakelog.JsonFormatter{})); err != nil {
		t.Fatal(err)
	}

	if ok, err := l.Info(t.Context(), joined); !ok || err != nil {
		t.Fatalf("Info = %v, %v", ok, err)
	}
	if ok, err := l.Info(t.Context(), "items: {data}", map[string]any{"data": needles}); !ok || err != nil {
		t.Fatalf("Info with unicode placeholder = %v, %v", ok, err)
	}

	msgs := arr.Read()
	if len(msgs) != 2 {
		t.Fatalf("messages = %q", msgs)
	}
	for _, needle := range needles {
		if !strings.Contains(msgs[0], needle) {
			t.Fatalf("array text %q missing unescaped %q", msgs[0], needle)
		}
		if !strings.Contains(msgs[1], needle) {
			t.Fatalf("interpolated text %q missing unescaped %q", msgs[1], needle)
		}
		if !strings.Contains(jsonBuf.String(), needle) {
			t.Fatalf("json output %q missing unescaped %q", jsonBuf.String(), needle)
		}
	}
}

// Placeholders interpolate scalars, JSON/array/debug/stringer values, and leave escaped or unknown tokens intact.
// Ports: Log/Engine/BaseLogTest::testPlaceHoldersInMessage
func TestBaseLogPlaceHoldersInMessage(t *testing.T) {
	arr := &cakelog.ArrayLog{
		Formatter: cakelog.FormatterFunc(func(_ context.Context, r slog.Record) (string, error) {
			return r.Message, nil
		}),
	}
	l := newLocalLog(t, "array", arr)

	dbg := debugInfoHolder{info: map[string]any{"driver": "sqlite", "label": "äöü"}}
	dbgJSON, err := json.Marshal(dbg.DebugInfo())
	if err != nil {
		t.Fatal(err)
	}

	fields := map[string]any{
		"no-placeholder": "no-placeholder",
		"string":         "a-string",
		"bool":           true,
		"false-bool":     false,
		"float":          1.5,
		"json":           jsonHolder{Foo: "bar"},
		"array":          []string{"arr"},
		"array-obj":      map[string]string{"x": "y"},
		"debug-info":     dbg,
		"obj":            func() {},
		"to-string":      stringerHolder("response body"),
		"text":           textHolder("marshaled text"),
		"err":            errors.New("boom"),
		"to-array":       toArrayHolder{items: []string{"my-type"}},
	}

	msg := "1: {string}, 2: {bool}, 3: {json}, 4: {not a placeholder}, 5: {array}, " +
		"6: {array-obj} 7: {obj}, 8: {debug-info} 9: {valid-ph-not-in-context} " +
		"10: {false-bool}, 11: {float}, 12: {text}, 13: {err}"
	if ok, err := l.Info(t.Context(), msg, fields); !ok || err != nil {
		t.Fatalf("Info = %v, %v", ok, err)
	}
	got := arr.Read()[0]
	for _, want := range []string{
		"1: a-string",
		"2: 1",
		`3: {"foo":"bar"}`,
		"4: {not a placeholder}",
		`5: ["arr"]`,
		`6: {"x":"y"}`,
		"7: [unhandled value of type func()]",
		"8: " + string(dbgJSON),
		"9: {valid-ph-not-in-context}",
		"10: ,",
		"11: 1.5",
		"12: marshaled text",
		"13: boom",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("interpolated = %q, missing %q", got, want)
		}
	}

	cases := []struct {
		name    string
		message string
		fields  map[string]any
		want    string
	}{
		{"stringer", "1: {to-string}", fields, "1: response body"},
		{"no placeholders", "no placeholder holders", fields, "no placeholder holders"},
		{"to-array", "{to-array}", fields, `["my-type"]`},
		{"escaped placeholder", `\{string}`, map[string]any{"string": "a-string"}, `\{string}`},
		{"underscore and digit keys", "1: {_ph1}, 2: {0ph2}", map[string]any{"_ph1": "1st-string", "0ph2": "2nd-string"}, "1: 1st-string, 2: 2nd-string"},
		{"numeric key", "{0}", map[string]any{"0": "val"}, "val"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			arr.Clear()
			if ok, err := l.Info(t.Context(), tc.message, tc.fields); !ok || err != nil {
				t.Fatalf("Info = %v, %v", ok, err)
			}
			if got := arr.Read(); !slices.Equal(got, []string{tc.want}) {
				t.Fatalf("got %q, want %q", got, []string{tc.want})
			}
		})
	}
}

// ConsoleLog wraps messages in severity tags when writing to a ConsoleOutput stream.
// Ports: Log/Engine/ConsoleLogTest::testConsoleOutputlogs
func TestConsoleOutputLogs(t *testing.T) {
	spy := &spyConsoleOutput{}
	cl := cakelog.NewConsoleOutputLog(spy, nil)
	l := newLocalLog(t, "console", cl)
	if ok, err := l.Error(t.Context(), "oh noes"); !ok || err != nil {
		t.Fatalf("Error = %v, %v", ok, err)
	}
	if len(spy.lines) != 1 || len(spy.lines[0]) != 1 {
		t.Fatalf("spy lines = %q", spy.lines)
	}
	if line := spy.lines[0][0]; !strings.HasPrefix(line, "<error>") || !strings.HasSuffix(line, " error: oh noes</error>") {
		t.Fatalf("tagged console line = %q", line)
	}

	// Verify compatibility with console.Output interface and real *console.ConsoleOutput.
	var buf bytes.Buffer
	var out console.Output = console.NewConsoleOutput(&buf)
	rawLog := cakelog.NewConsoleOutputLog(out, nil, console.Raw)
	if err := rawLog.Handle(t.Context(), slog.NewRecord(time.Now(), cakelog.LevelError, "oh noes", 0)); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), " error: oh noes</error>\n") {
		t.Fatalf("raw ConsoleOutput = %q", buf.String())
	}
}

// ConsoleLog appends timestamped plain lines when pointed at an open file stream.
// Ports: Log/Engine/ConsoleLogTest::testLogToFileStream
func TestConsoleLogToFileStream(t *testing.T) {
	path := filepath.Join(t.TempDir(), "console.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	cl := cakelog.NewConsoleLog(f, nil)
	l := newLocalLog(t, "console", cl)
	if ok, err := l.Error(t.Context(), "oh noes"); !ok || err != nil {
		t.Fatalf("Error = %v, %v", ok, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := string(data)
	if !regexp.MustCompile(`^2\d{3}-\d\d-\d\d \d\d:\d\d:\d\d error: oh noes\n$`).MatchString(line) {
		t.Fatalf("file stream line = %q", line)
	}
}

// Supplying an output mode configures ConsoleOutput at logger construction time.
// Ports: Log/Engine/ConsoleLogTest::testDefaultOutputAs
func TestConsoleDefaultOutputAs(t *testing.T) {
	spy := &spyConsoleOutput{}
	_ = cakelog.NewConsoleOutputLog(spy, nil, console.Raw)
	if !slices.Equal(spy.modes, []console.OutputMode{console.Raw}) {
		t.Fatalf("SetOutputAs calls = %v, want [%v]", spy.modes, console.Raw)
	}

	stub := consoletest.NewStubOutput()
	_ = cakelog.NewConsoleOutputLog(stub, nil, console.Raw)
	if stub.OutputAs() != console.Raw {
		t.Fatalf("OutputAs = %v, want %v", stub.OutputAs(), console.Raw)
	}
}

// ConsoleLog honours a custom date layout such as RFC3339 on its default formatter.
// Ports: Log/Engine/ConsoleLogTest::testDateFormat
func TestConsoleDateFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "date.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	cl := cakelog.NewConsoleLog(f, cakelog.DefaultFormatter{DateFormat: time.RFC3339})
	fixed := time.Date(2026, 12, 10, 19, 30, 0, 0, time.FixedZone("EET", 2*3600))
	if err := cl.Handle(t.Context(), slog.NewRecord(fixed, cakelog.LevelError, "oh noes", 0)); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^2\d{3}-\d\d-\d\dT\d\d:\d\d:\d\d\+\d\d:\d\d error: oh noes\n$`).MatchString(string(data)) {
		t.Fatalf("date formatted line = %q", data)
	}
}

// JsonFormatter emits a single newline-terminated JSON object with date, level, and message keys.
// Ports: Log/Engine/ConsoleLogTest::testJsonFormatter
func TestConsoleJsonFormatter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "json.log")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	cl := cakelog.NewConsoleLog(f, cakelog.JsonFormatter{})
	l := newLocalLog(t, "json", cl)
	if ok, err := l.Error(t.Context(), "test with newline"); !ok || err != nil {
		t.Fatalf("Error = %v, %v", ok, err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	line := string(data)
	if strings.IndexByte(line, '\n') != len(line)-1 {
		t.Fatalf("expected single trailing newline in %q", line)
	}
	var entry map[string]any
	if err := json.Unmarshal(data, &entry); err != nil {
		t.Fatalf("invalid json %q: %v", line, err)
	}
	dateStr, ok := entry["date"].(string)
	if !ok || dateStr == "" {
		t.Fatalf("missing date in %v", entry)
	}
	if _, err := time.Parse(time.RFC3339, dateStr); err != nil {
		t.Fatalf("date %q is not RFC3339: %v", dateStr, err)
	}
	if entry["level"] != "error" || entry["message"] != "test with newline" {
		t.Fatalf("json entry = %v", entry)
	}
}

// FileLog routes warning/error to error.log, debug/info/notice to debug.log, and other levels to <level>.log.
// Ports: Log/Engine/FileLogTest::testLogFileWriting
func TestFileLogWriting(t *testing.T) {
	dir := t.TempDir()
	fl, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	l := newLocalLog(t, "file", fl)

	if ok, err := l.Warning(t.Context(), "Test warning"); !ok || err != nil {
		t.Fatalf("Warning = %v, %v", ok, err)
	}
	checkFileMatches(t, filepath.Join(dir, "error.log"), `^2\d{3}-\d\d-\d\d \d\d:\d\d:\d\d warning: Test warning\n$`)

	if ok, err := l.Debug(t.Context(), "Test warning"); !ok || err != nil {
		t.Fatalf("Debug = %v, %v", ok, err)
	}
	checkFileMatches(t, filepath.Join(dir, "debug.log"), `^2\d{3}-\d\d-\d\d \d\d:\d\d:\d\d debug: Test warning\n$`)

	if ok, err := l.Critical(t.Context(), "Test warning"); !ok || err != nil {
		t.Fatalf("Critical = %v, %v", ok, err)
	}
	checkFileMatches(t, filepath.Join(dir, "critical.log"), `^2\d{3}-\d\d-\d\d \d\d:\d\d:\d\d critical: Test warning\n$`)

	customLevel := slog.Level(100)
	if err := fl.Handle(t.Context(), slog.NewRecord(time.Now(), customLevel, "Test custom", 0)); err != nil {
		t.Fatal(err)
	}
	checkFileMatches(t, filepath.Join(dir, cakelog.LevelName(customLevel)+".log"), `^2\d{3}-\d\d-\d\d \d\d:\d\d:\d\d `+regexp.QuoteMeta(cakelog.LevelName(customLevel))+`: Test custom\n$`)
}

// FileLog creates a configured target directory tree when writing to a custom path.
// Ports: Log/Engine/FileLogTest::testPathSetting
func TestFileLogPathSetting(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "custom", "logs")
	fl, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	l := newLocalLog(t, "file", fl)
	if ok, err := l.Warning(t.Context(), "Test warning"); !ok || err != nil {
		t.Fatalf("Warning = %v, %v", ok, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "error.log")); err != nil {
		t.Fatalf("expected error.log in custom path: %v", err)
	}
}

// FileLog rotates files once they reach the byte threshold, prunes oldest archives past rotate, and deletes all archives when rotate is zero.
// Ports: Log/Engine/FileLogTest::testRotation
func TestFileLogRotation(t *testing.T) {
	dir := t.TempDir()
	errorPath := filepath.Join(dir, "error.log")
	if err := os.WriteFile(errorPath, []byte("this text is under 35 bytes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keepTwo := 2
	fl, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir, Size: 35, Rotate: &keepTwo})
	if err != nil {
		t.Fatal(err)
	}
	l := newLocalLog(t, "file", fl)

	// Under 35 bytes before write: appends without rotating.
	if ok, err := l.Warning(t.Context(), "Test warning one"); !ok || err != nil {
		t.Fatalf("write one = %v, %v", ok, err)
	}
	checkFileContains(t, errorPath, "warning: Test warning one")
	if archives := globArchives(t, errorPath); len(archives) != 0 {
		t.Fatalf("unexpected archives before threshold: %v", archives)
	}

	// Over 35 bytes before second write: rotates to first archive.
	if ok, err := l.Warning(t.Context(), "Test warning second"); !ok || err != nil {
		t.Fatalf("write second = %v, %v", ok, err)
	}
	archives := globArchives(t, errorPath)
	if len(archives) != 1 {
		t.Fatalf("archives after second write = %v, want 1", archives)
	}
	checkFileContains(t, archives[0], "this text is under 35 bytes")
	checkFileContains(t, archives[0], "warning: Test warning one")

	// Third write rotates second message into archive #2.
	if ok, err := l.Warning(t.Context(), "Test warning third"); !ok || err != nil {
		t.Fatalf("write third = %v, %v", ok, err)
	}
	checkFileContains(t, errorPath, "warning: Test warning third")
	archives = globArchives(t, errorPath)
	if len(archives) != 2 {
		t.Fatalf("archives after third write = %v, want 2", archives)
	}
	checkFileContains(t, archives[0], "this text is under 35 bytes")
	checkFileContains(t, archives[1], "warning: Test warning second")

	// Seed an older archive and trigger a fourth rotation: prune down to 2 newest archives.
	oldest := errorPath + ".0000000000"
	if err := os.WriteFile(oldest, []byte("The oldest log file with over 35 bytes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.Warning(t.Context(), "Test warning fourth"); !ok || err != nil {
		t.Fatalf("write fourth = %v, %v", ok, err)
	}
	archives = globArchives(t, errorPath)
	if len(archives) != 2 {
		t.Fatalf("archives after fourth write = %v, want 2", archives)
	}
	checkFileContains(t, errorPath, "warning: Test warning fourth")
	checkFileContains(t, archives[0], "warning: Test warning second")
	checkFileContains(t, archives[1], "warning: Test warning third")

	// Rotate == 0 deletes the active file and removes all existing archives.
	debugPath := filepath.Join(dir, "debug.log")
	if err := os.WriteFile(debugPath, []byte("this text is just greater than 35 bytes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(debugPath+".0000000000", []byte("The oldest log file with over 35 bytes.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	keepZero := 0
	flZero, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir, Size: 35, Rotate: &keepZero})
	if err != nil {
		t.Fatal(err)
	}
	lZero := newLocalLog(t, "zero", flZero)
	if ok, err := lZero.Debug(t.Context(), "Test debug"); !ok || err != nil {
		t.Fatalf("debug write = %v, %v", ok, err)
	}
	checkFileMatches(t, debugPath, `^2\d{3}-\d\d-\d\d \d\d:\d\d:\d\d debug: Test debug\n$`)
	if archives := globArchives(t, debugPath); len(archives) != 0 {
		t.Fatalf("archives with rotate=0: %v", archives)
	}
}

// FileLog applies the exact configured permission mask when creating new log files.
// Ports: Log/Engine/FileLogTest::testMaskSetting
func TestFileLogMaskSetting(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "error.log")
	for _, mask := range []os.FileMode{0o666, 0o644, 0o640} {
		fl, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir, Mask: mask})
		if err != nil {
			t.Fatal(err)
		}
		l := newLocalLog(t, "mask", fl)
		if ok, err := l.Warning(t.Context(), "Test warning"); !ok || err != nil {
			t.Fatalf("mask %#o write = %v, %v", mask, ok, err)
		}
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != mask {
			t.Fatalf("mode = %#o, want %#o", got, mask)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
}

// FileLog honours a configured date layout on its default formatter.
// Ports: Log/Engine/FileLogTest::testDateFormat
func TestFileLogDateFormat(t *testing.T) {
	dir := t.TempDir()
	fl, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir, DateFormat: time.RFC3339})
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 12, 10, 19, 30, 0, 0, time.FixedZone("EET", 2*3600))
	if err := fl.Handle(t.Context(), slog.NewRecord(fixed, cakelog.LevelWarning, "Test warning", 0)); err != nil {
		t.Fatal(err)
	}
	checkFileMatches(t, filepath.Join(dir, "error.log"), `^2\d{3}-\d\d-\d\dT\d\d:\d\d:\d\d\+\d\d:\d\d warning: Test warning\n$`)
}

// SyslogLog opens its writer lazily once with default or configured facility and prefix, and reopens after Close.
// Ports: Log/Engine/SyslogLogTest::testOpenLog
func TestSyslogOpenLog(t *testing.T) {
	type dialCall struct {
		facility syslog.Priority
		prefix   string
	}
	var calls []dialCall
	writer := &fakeSyslogWriter{}
	dial := func(_ context.Context, facility syslog.Priority, prefix string) (cakelog.SyslogWriter, error) {
		calls = append(calls, dialCall{facility: facility, prefix: prefix})
		return writer, nil
	}

	sl := cakelog.NewSyslogLog(cakelog.SyslogOptions{Dial: dial})
	if len(calls) != 0 {
		t.Fatalf("dialed eagerly: %+v", calls)
	}
	l := newLocalLog(t, "syslog", sl)
	if ok, err := l.Debug(t.Context(), "first"); !ok || err != nil {
		t.Fatalf("first Debug = %v, %v", ok, err)
	}
	if ok, err := l.Debug(t.Context(), "second"); !ok || err != nil {
		t.Fatalf("second Debug = %v, %v", ok, err)
	}
	if !slices.Equal(calls, []dialCall{{facility: syslog.LOG_USER, prefix: ""}}) {
		t.Fatalf("default dial calls = %+v", calls)
	}
	if err := sl.Close(); err != nil {
		t.Fatal(err)
	}
	if writer.closed != 1 {
		t.Fatalf("closed = %d, want 1", writer.closed)
	}
	if ok, err := l.Debug(t.Context(), "reopened"); !ok || err != nil {
		t.Fatalf("reopened Debug = %v, %v", ok, err)
	}
	if len(calls) != 2 {
		t.Fatalf("expected reopen after Close, got %d calls", len(calls))
	}

	calls = nil
	mail := syslog.LOG_MAIL
	slMail := cakelog.NewSyslogLog(cakelog.SyslogOptions{Prefix: "thing", Facility: &mail, Dial: dial})
	lMail := newLocalLog(t, "mail", slMail)
	if ok, err := lMail.Debug(t.Context(), "message"); !ok || err != nil {
		t.Fatalf("mail Debug = %v, %v", ok, err)
	}
	if !slices.Equal(calls, []dialCall{{facility: syslog.LOG_MAIL, prefix: "thing"}}) {
		t.Fatalf("custom dial calls = %+v", calls)
	}

	calls = nil
	kern := syslog.LOG_KERN
	slKern := cakelog.NewSyslogLog(cakelog.SyslogOptions{Facility: &kern, Dial: dial})
	if err := slKern.Handle(t.Context(), slog.NewRecord(time.Now(), cakelog.LevelInfo, "boot", 0)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []dialCall{{facility: syslog.LOG_KERN, prefix: ""}}) {
		t.Fatalf("LOG_KERN dial calls = %+v", calls)
	}
}

// SyslogLog maps all eight PSR-3 levels to RFC 5424 syslog priorities and formats single lines without dates.
// Ports: Log/Engine/SyslogLogTest::testWriteOneLine
func TestSyslogWriteOneLine(t *testing.T) {
	cases := []struct {
		name     string
		level    slog.Level
		priority syslog.Priority
	}{
		{"emergency", cakelog.LevelEmergency, syslog.LOG_EMERG},
		{"alert", cakelog.LevelAlert, syslog.LOG_ALERT},
		{"critical", cakelog.LevelCritical, syslog.LOG_CRIT},
		{"error", cakelog.LevelError, syslog.LOG_ERR},
		{"warning", cakelog.LevelWarning, syslog.LOG_WARNING},
		{"notice", cakelog.LevelNotice, syslog.LOG_NOTICE},
		{"info", cakelog.LevelInfo, syslog.LOG_INFO},
		{"debug", cakelog.LevelDebug, syslog.LOG_DEBUG},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writer := &fakeSyslogWriter{}
			sl := cakelog.NewSyslogLog(cakelog.SyslogOptions{
				Dial: func(context.Context, syslog.Priority, string) (cakelog.SyslogWriter, error) {
					return writer, nil
				},
			})
			l := newLocalLog(t, "syslog", sl)
			if ok, err := l.Write(t.Context(), tc.level, "Foo"); !ok || err != nil {
				t.Fatalf("Write(%s) = %v, %v", tc.name, ok, err)
			}
			want := []syslogEntry{{priority: tc.priority, message: tc.name + ": Foo"}}
			if !slices.Equal(writer.entries, want) {
				t.Fatalf("entries = %+v, want %+v", writer.entries, want)
			}
		})
	}
}

// SyslogLog splits multi-line messages so each line is logged separately at the same priority.
// Ports: Log/Engine/SyslogLogTest::testWriteMultiLine
func TestSyslogWriteMultiLine(t *testing.T) {
	writer := &fakeSyslogWriter{}
	sl := cakelog.NewSyslogLog(cakelog.SyslogOptions{
		Dial: func(context.Context, syslog.Priority, string) (cakelog.SyslogWriter, error) {
			return writer, nil
		},
	})
	l := newLocalLog(t, "syslog", sl)
	if ok, err := l.Debug(t.Context(), "Foo\nBar"); !ok || err != nil {
		t.Fatalf("Debug = %v, %v", ok, err)
	}
	want := []syslogEntry{
		{priority: syslog.LOG_DEBUG, message: "debug: Foo"},
		{priority: syslog.LOG_DEBUG, message: "debug: Bar"},
	}
	if !slices.Equal(writer.entries, want) {
		t.Fatalf("entries = %+v, want %+v", writer.entries, want)
	}
}

// DefaultFormatter.IncludeAttrs renders structured attributes via slog.TextHandler without colliding with built-in keys.
func TestDefaultFormatterIncludeAttrs(t *testing.T) {
	arr := &cakelog.ArrayLog{Formatter: cakelog.DefaultFormatter{OmitDate: true, IncludeAttrs: true}}
	l := newLocalLog(t, "attrs", arr)
	if ok, err := l.Info(t.Context(), "order {id}", map[string]any{"id": 42, "msg": "kept", "time": "also-kept"}); !ok || err != nil {
		t.Fatalf("Info = %v, %v", ok, err)
	}
	got := arr.Read()[0]
	for _, want := range []string{"info: order 42", "context.id=42", "context.msg=kept", "context.time=also-kept"} {
		if !strings.Contains(got, want) {
			t.Fatalf("formatted attrs = %q, missing %q", got, want)
		}
	}
}

// Concurrent logging, file rotation, and ArrayLog reads remain race-free and honour context cancellation.
func TestConcurrencyAndEdgeCases(t *testing.T) {
	dir := t.TempDir()
	keep := 3
	fl, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir, File: "app", Size: 64, Rotate: &keep})
	if err != nil {
		t.Fatal(err)
	}
	arr := &cakelog.ArrayLog{}
	var l cakelog.Log
	if err := l.SetConfigs(map[string]cakelog.Config{
		"a-file":  {Engine: fl},
		"b-array": {Engine: arr},
	}); err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for j := range 10 {
				if ok, err := l.Info(t.Context(), "worker {w} iter {i}", map[string]any{"w": id, "i": j}); !ok || err != nil {
					t.Errorf("concurrent Info = %v, %v", ok, err)
				}
			}
		}(i)
	}
	wg.Wait()
	if got := len(arr.Read()); got != 80 {
		t.Fatalf("captured = %d, want 80", got)
	}

	// Cancelled context aborts before dispatching.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ok, err := l.Info(ctx, "cancelled"); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled = %v, %v", ok, err)
	}

	// Invalid file options and invalid level names fail cleanly.
	if _, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir, File: "../escape.log"}); err == nil {
		t.Fatal("expected traversal filename error")
	}
	neg := -1
	if _, err := cakelog.NewFileLog(cakelog.FileOptions{Path: dir, Rotate: &neg}); err == nil {
		t.Fatal("expected negative rotate error")
	}
	if lvl, err := cakelog.ParseLevel("warning"); err != nil || lvl != cakelog.LevelWarning {
		t.Fatalf("ParseLevel(warning) = %v, %v", lvl, err)
	}
	if _, err := cakelog.ParseLevel("nope"); !errors.Is(err, cakelog.ErrInvalidLevel) {
		t.Fatalf("ParseLevel(nope) = %v, want ErrInvalidLevel", err)
	}
}

func checkFileMatches(t *testing.T, path, pattern string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !regexp.MustCompile(pattern).Match(data) {
		t.Fatalf("%s = %q, want match %s", path, data, pattern)
	}
}

func checkFileContains(t *testing.T, path, substr string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if !strings.Contains(string(data), substr) {
		t.Fatalf("%s = %q, want substring %q", path, data, substr)
	}
}

func globArchives(t *testing.T, basePath string) []string {
	t.Helper()
	matches, err := filepath.Glob(basePath + ".*")
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(matches)
	return matches
}
