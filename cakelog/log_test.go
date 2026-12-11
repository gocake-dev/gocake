package cakelog

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

type facadeCapture struct {
	records []slog.Record
}

func (*facadeCapture) Enabled(context.Context, slog.Level) bool { return true }

func (c *facadeCapture) Handle(_ context.Context, r slog.Record) error {
	c.records = append(c.records, r.Clone())
	return nil
}

func cleanFacade(t *testing.T) {
	t.Helper()
	Reset()
	t.Cleanup(Reset)
}

func configureFacade(t *testing.T, name string, cfg Config) {
	t.Helper()
	if err := SetConfig(name, cfg); err != nil {
		t.Fatalf("configure %q: %v", name, err)
	}
}

func captureFacade(t *testing.T, name string, cfg Config) *facadeCapture {
	t.Helper()
	engine := &facadeCapture{}
	cfg.Engine = engine
	configureFacade(t, name, cfg)
	return engine
}

func checkMessages(t *testing.T, engine *facadeCapture, want ...string) {
	t.Helper()
	got := make([]string, len(engine.records))
	for i, r := range engine.records {
		got[i] = r.Message
	}
	if !slices.Equal(got, want) {
		t.Fatalf("messages = %q, want %q", got, want)
	}
}

func writeFacade(t *testing.T, level slog.Level, message string, scopes ...string) {
	t.Helper()
	handled, err := Write(t.Context(), level, message, Scope(scopes...))
	if err != nil || !handled {
		t.Fatalf("write %q = %v, %v", message, handled, err)
	}
}

// Engine names survive lookup and enumeration, including numeric text.
// Ports: Log/LogTest::testValidKeyName, Log/LogTest::testValidKeyNameNumeric
func TestFacadeEngineNames(t *testing.T) {
	for _, name := range []string{"valid", "404"} {
		t.Run(name, func(t *testing.T) {
			cleanFacade(t)
			file, err := NewFileLog(FileOptions{Path: t.TempDir()})
			if err != nil {
				t.Fatal(err)
			}
			configureFacade(t, name, Config{Engine: file})
			got, err := GetEngine(name)
			if err != nil || got != file || !slices.Equal(Configured(), []string{name}) {
				t.Fatalf("lookup = %T, %v; configured = %q", got, err, Configured())
			}
		})
	}
}

// Bootstrap code can supply constructed handlers and factories through the supported configuration forms.
// Ports: Log/LogTest::testConfigVariants, Log/LogTest::testSetConfigVariants
func TestFacadeConfigVariants(t *testing.T) {
	cleanFacade(t)
	file, err := NewFileLog(FileOptions{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	for _, cfg := range []any{file, Config{Engine: file}, Config{Factory: func(string) (Engine, error) { return file, nil }}} {
		if err := SetConfig("test", cfg); err != nil {
			t.Fatal(err)
		}
		got, err := GetEngine("test")
		if err != nil || got != file || !slices.Contains(Configured(), "test") {
			t.Fatalf("lookup = %T, %v; configured = %q", got, err, Configured())
		}
		if !Drop("test") {
			t.Fatal("drop failed")
		}
	}
}

// Reading configuration retains the original filters and a duplicate registration cannot replace them.
// Ports: Log/LogTest::testConfigRead, Log/LogTest::testConfigErrorOnReconfigure
func TestFacadeReadConfig(t *testing.T) {
	cleanFacade(t)
	levels := []slog.Level{LevelInfo}
	engine := captureFacade(t, "tests", Config{Levels: levels, Scopes: []string{"orders"}})
	if err := SetConfig("tests", Config{Engine: &facadeCapture{}}); err == nil {
		t.Fatal("duplicate registration succeeded")
	}
	cfg, ok := GetConfig("tests")
	if !ok || cfg.Engine != engine || !slices.Equal(cfg.Levels, levels) || !slices.Equal(cfg.Scopes, []string{"orders"}) {
		t.Fatalf("configuration = %+v, %v", cfg, ok)
	}
}

// Removing a registered engine makes its name available and reports an already absent engine.
// Ports: Log/LogTest::testDrop
func TestFacadeDrop(t *testing.T) {
	cleanFacade(t)
	captureFacade(t, "file", Config{})
	if !slices.Contains(Configured(), "file") || !Drop("file") || Drop("file") || slices.Contains(Configured(), "file") {
		t.Fatalf("incorrect drop behavior; configured = %q", Configured())
	}
}

// Factory construction is lazy and receives the configured alias exactly once.
// Ports: Log/LogTest::testCreateLoggerWithCallable
func TestFacadeFactory(t *testing.T) {
	cleanFacade(t)
	engine := &facadeCapture{}
	var aliases []string
	configureFacade(t, "default", Config{Factory: func(alias string) (Engine, error) {
		aliases = append(aliases, alias)
		return engine, nil
	}})
	if len(aliases) > 0 {
		t.Fatal("constructed on registration")
	}
	for range 2 {
		got, err := GetEngine("default")
		if err != nil || got != engine {
			t.Fatalf("factory lookup = %T, %v", got, err)
		}
	}
	if !slices.Equal(aliases, []string{"default"}) {
		t.Fatalf("factory calls = %v", aliases)
	}
}

// A configured engine that cannot be constructed reports its failure during lookup.
// Ports: Log/LogTest::testImportingLoggerFailure
func TestFacadeMissingEngine(t *testing.T) {
	cleanFacade(t)
	configureFacade(t, "fail", Config{})
	if _, err := GetEngine("fail"); err == nil {
		t.Fatal("missing engine accepted")
	}
}

// Invalid severities fail before any message reaches an engine.
// Ports: Log/LogTest::testInvalidLevel
func TestFacadeInvalidLevel(t *testing.T) {
	cleanFacade(t)
	engine := captureFacade(t, "engine", Config{})
	if ok, err := Write(t.Context(), slog.Level(100), "invalid"); err == nil || ok {
		t.Fatalf("invalid level = %v, %v", ok, err)
	}
	checkMessages(t, engine)
}

// A write reports when no configured destination handled the message.
// Ports: Log/LogTest::testWriteUnhandled
func TestFacadeUnhandled(t *testing.T) {
	cleanFacade(t)
	if ok, err := Write(t.Context(), LevelError, "bad stuff", Scope("impossible")); ok || err != nil {
		t.Fatalf("unhandled = %v, %v", ok, err)
	}
}

// The facade recreates the active log on its next write and appends complete timestamped warning lines.
// Ports: Log/LogTest::testLogFileWriting
func TestFacadeFileWriting(t *testing.T) {
	cleanFacade(t)
	dir := t.TempDir()
	file, err := NewFileLog(FileOptions{Path: dir, File: "error"})
	if err != nil {
		t.Fatal(err)
	}
	configureFacade(t, "error", Config{Engine: file, Levels: []slog.Level{LevelWarning, LevelError}})
	path := filepath.Join(dir, "error.log")
	writeFacade(t, LevelWarning, "Test warning")
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	writeFacade(t, LevelWarning, "Test warning 1")
	writeFacade(t, LevelWarning, "Test warning 2")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 2 {
		t.Fatalf("contents = %q", data)
	}
	for i, suffix := range []string{"1", "2"} {
		if !regexp.MustCompile(`^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d warning: Test warning ` + suffix + `$`).MatchString(lines[i]) {
			t.Fatalf("line = %q", lines[i])
		}
	}
}

// Both filter spellings deliver debug to both engines while routing warnings to one.
// Ports: Log/LogTest::testSelectiveLoggingByLevel, Log/LogTest::testSelectiveLoggingByLevelUsingTypes
func TestFacadeLevelFilters(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		cleanFacade(t)
		first := Config{Levels: []slog.Level{LevelDebug}}
		second := Config{Levels: []slog.Level{LevelDebug, LevelError, LevelWarning}}
		if legacy {
			first.Types, first.Levels = first.Levels, nil
			second.Types, second.Levels = second.Levels, nil
		}
		spam := captureFacade(t, "spam", first)
		eggs := captureFacade(t, "eggs", second)
		writeFacade(t, LevelWarning, "warning")
		writeFacade(t, LevelDebug, "debug")
		checkMessages(t, spam, "debug")
		checkMessages(t, eggs, "warning", "debug")
	}
}

// Scope and level filters both apply through Write and its severity-specific shortcuts.
// Ports: Log/LogTest::testScopedLogging, Log/LogTest::testConvenienceScopedLogging
func TestFacadeScopedRouting(t *testing.T) {
	cleanFacade(t)
	debug := captureFacade(t, "debug", Config{Levels: []slog.Level{LevelNotice, LevelInfo, LevelDebug}})
	failures := captureFacade(t, "error", Config{Levels: []slog.Level{LevelWarning, LevelError}})
	shops := captureFacade(t, "shops", Config{Levels: []slog.Level{LevelDebug, LevelInfo, LevelWarning}, Scopes: []string{"transactions", "orders"}})
	writeFacade(t, LevelDebug, "debug", "transactions")
	writeFacade(t, LevelWarning, "warning", "orders")
	writeFacade(t, LevelError, "error", "orders")
	for _, row := range []struct {
		fn             facadeMethod
		message, scope string
	}{
		{Info, "info shortcut", "transactions"},
		{Error, "error shortcut", "orders"},
		{Warning, "warning shortcut", "orders"},
	} {
		if ok, err := row.fn(t.Context(), row.message, Scope(row.scope)); !ok || err != nil {
			t.Fatalf("shortcut = %v, %v", ok, err)
		}
	}
	checkMessages(t, debug, "debug", "info shortcut")
	checkMessages(t, failures, "warning", "error", "error shortcut", "warning shortcut")
	checkMessages(t, shops, "debug", "warning", "info shortcut", "warning shortcut")
}

// Strict engines accept ordinary messages while disjoint named scopes keep their traffic separate.
// Ports: Log/LogTest::testScopedLoggingStrict, Log/LogTest::testScopedLoggingBackwardsCompat, Log/LogTest::testScopedLoggingExclusive
func TestFacadeExclusiveScopes(t *testing.T) {
	cleanFacade(t)
	debug := captureFacade(t, "debug", Config{UnscopedOnly: true, Levels: []slog.Level{LevelDebug}})
	shops := captureFacade(t, "shops", Config{Scopes: []string{"transactions", "orders"}})
	eggs := captureFacade(t, "eggs", Config{Scopes: []string{"eggs"}})
	writeFacade(t, LevelDebug, "plain")
	writeFacade(t, LevelDebug, "order", "orders")
	writeFacade(t, LevelDebug, "transaction", "transactions")
	writeFacade(t, LevelDebug, "egg", "eggs")
	checkMessages(t, debug, "plain")
	checkMessages(t, shops, "order", "transaction")
	checkMessages(t, eggs, "egg")
}

// Engines receive the message scopes and a scoped engine declines messages without a scope.
// Ports: Log/LogTest::testPassingScopeToEngine
func TestFacadePassesScopes(t *testing.T) {
	cleanFacade(t)
	engine := captureFacade(t, "test", Config{Scopes: []string{"foo", "bar"}})
	for i, scopes := range [][]string{{"foo"}, {"foo", "bar"}} {
		writeFacade(t, LevelDebug, "message", scopes...)
		var got any
		engine.records[i].Attrs(func(a slog.Attr) bool {
			if a.Key == "scope" {
				got = a.Value.Any()
			}
			return true
		})
		gotScopes, ok := got.([]string)
		if !ok || !slices.Equal(gotScopes, scopes) {
			t.Fatalf("scope attribute = %#v, want %q", got, scopes)
		}
	}
	if ok, err := Debug(t.Context(), "plain"); ok || err != nil {
		t.Fatalf("unscoped = %v, %v", ok, err)
	}
	checkMessages(t, engine, "message", "message")
}

type facadeMethod func(context.Context, any, ...map[string]any) (bool, error)

// All eight convenience methods preserve severity and route to the corresponding threshold group.
// Ports: Log/LogTest::testConvenienceMethods
func TestFacadeConvenienceLevels(t *testing.T) {
	cleanFacade(t)
	low := captureFacade(t, "debug", Config{Levels: []slog.Level{LevelDebug, LevelInfo, LevelNotice}})
	high := captureFacade(t, "error", Config{Levels: []slog.Level{LevelWarning, LevelError, LevelCritical, LevelAlert, LevelEmergency}})
	for _, row := range []struct {
		fn    facadeMethod
		level slog.Level
		name  string
		dest  *facadeCapture
	}{
		{Emergency, LevelEmergency, "emergency", high}, {Alert, LevelAlert, "alert", high}, {Critical, LevelCritical, "critical", high}, {Error, LevelError, "error", high}, {Warning, LevelWarning, "warning", high},
		{Notice, LevelNotice, "notice", low}, {Info, LevelInfo, "info", low}, {Debug, LevelDebug, "debug", low},
	} {
		ok, err := row.fn(t.Context(), row.name)
		if !ok || err != nil || len(row.dest.records) == 0 {
			t.Fatalf("%s = %v, %v", row.name, ok, err)
		}
		r := row.dest.records[len(row.dest.records)-1]
		if r.Level != row.level || r.Message != row.name || LevelName(r.Level) != row.name {
			t.Fatalf("%s record = %+v", row.name, r)
		}
	}
	checkMessages(t, low, "notice", "info", "debug")
	checkMessages(t, high, "emergency", "alert", "critical", "error", "warning")
}

// Embedding LogTrait uses error by default and passes an explicit severity to the same facade.
// Ports: Log/LogTraitTest::testLog
func TestFacadeTrait(t *testing.T) {
	cleanFacade(t)
	engine := captureFacade(t, "trait", Config{})
	subject := struct{ LogTrait }{}
	if ok, err := subject.Log(t.Context(), "Testing"); !ok || err != nil {
		t.Fatalf("default = %v, %v", ok, err)
	}
	if ok, err := subject.Log(t.Context(), "message", LevelDebug); !ok || err != nil {
		t.Fatalf("debug = %v, %v", ok, err)
	}
	checkMessages(t, engine, "Testing", "message")
	if engine.records[0].Level != LevelError || engine.records[1].Level != LevelDebug {
		t.Fatalf("levels = %v, %v", engine.records[0].Level, engine.records[1].Level)
	}
}

// A native slog handler retains its configured threshold across facade disable and enable calls.
func TestFacadeNativeHandler(t *testing.T) {
	cleanFacade(t)
	var buf bytes.Buffer
	handler := slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn}).WithAttrs([]slog.Attr{slog.String("service", "billing")})
	if err := SetConfig("native", handler); err != nil {
		t.Fatal(err)
	}
	if ok, err := Info(t.Context(), "quiet"); ok || err != nil {
		t.Fatalf("below threshold = %v, %v", ok, err)
	}
	if err := Disable("native"); err != nil {
		t.Fatal(err)
	}
	if ok, err := Warning(t.Context(), "disabled"); ok || err != nil {
		t.Fatalf("disabled = %v, %v", ok, err)
	}
	if err := Enable("native"); err != nil {
		t.Fatal(err)
	}
	writeFacade(t, LevelWarning, "visible")
	if data := buf.String(); strings.Contains(data, "quiet") || strings.Contains(data, "disabled") || !strings.Contains(data, "msg=visible") || !strings.Contains(data, "service=billing") {
		t.Fatalf("native handler output = %q", data)
	}
}
