package testsuite

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cakelog"
)

// LogTest captures and asserts log entries written through cakelog, porting
// CakePHP 5's LogTestTrait. It snapshots all configured loggers when created
// and automatically restores them on t.Cleanup.
type LogTest struct {
	t           testing.TB
	savedNames  []string
	savedConfig map[string]cakelog.Config
	restored    bool
}

// NewLogTest creates a LogTest bound to t, saving the current cakelog
// configuration and scheduling automatic restoration via t.Cleanup.
func NewLogTest(t testing.TB) *LogTest {
	t.Helper()
	lt := &LogTest{
		t:           t,
		savedConfig: map[string]cakelog.Config{},
	}
	lt.captureConfigs()
	t.Cleanup(lt.Restore)
	return lt
}

func (lt *LogTest) captureConfigs() {
	names := cakelog.Configured()
	lt.savedNames = append([]string(nil), names...)
	for _, name := range names {
		if cfg, ok := cakelog.GetConfig(name); ok {
			lt.savedConfig[name] = cfg
		}
	}
}

// Restore resets cakelog and restores the configurations captured when LogTest
// was constructed. Calling Restore more than once is a no-op.
func (lt *LogTest) Restore() {
	if lt.restored {
		return
	}
	lt.restored = true
	cakelog.Reset()
	for _, name := range lt.savedNames {
		if cfg, ok := lt.savedConfig[name]; ok {
			_ = cakelog.SetConfig(name, cfg)
		}
	}
}

// SetupLog resets cakelog and registers an in-memory cakelog.ArrayLog engine
// named "test-<level>" for each requested level name (e.g. "debug", "error").
func (lt *LogTest) SetupLog(levels ...string) {
	lt.t.Helper()
	cakelog.Reset()
	for _, levelName := range levels {
		lvl, err := cakelog.ParseLevel(levelName)
		if err != nil {
			lt.t.Fatalf("testsuite: SetupLog invalid level %q: %v", levelName, err)
			return
		}
		err = cakelog.SetConfig("test-"+levelName, cakelog.Config{
			Engine: &cakelog.ArrayLog{},
			Levels: []slog.Level{lvl},
		})
		if err != nil {
			lt.t.Fatalf("testsuite: SetupLog %q: %v", levelName, err)
			return
		}
	}
}

// SetupLogConfigs resets cakelog and configures in-memory cakelog.ArrayLog
// engines from configs. Each config's Engine is forced to a fresh ArrayLog
// (preserving its Levels and Scopes).
func (lt *LogTest) SetupLogConfigs(configs map[string]cakelog.Config) {
	lt.t.Helper()
	cakelog.Reset()
	for name, cfg := range configs {
		cfg.Engine = &cakelog.ArrayLog{}
		cfg.Factory = nil
		if len(cfg.Levels) == 0 && len(cfg.Types) == 0 {
			if lvl, err := cakelog.ParseLevel(name); err == nil {
				cfg.Levels = []slog.Level{lvl}
			}
		}
		configName := name
		if !strings.HasPrefix(configName, "test-") {
			configName = "test-" + name
		}
		if err := cakelog.SetConfig(configName, cfg); err != nil {
			lt.t.Fatalf("testsuite: SetupLogConfigs %q: %v", configName, err)
			return
		}
	}
}

// AssertLogMessage asserts that an exact message was logged at level (and
// optionally in scope).
func (lt *LogTest) AssertLogMessage(level, expectedMessage string, scope ...string) {
	lt.t.Helper()
	lt.assertLog(level, expectedMessage, false, scope...)
}

// AssertLogMessageContains asserts that a message containing expectedMessage
// was logged at level (and optionally in scope), ignoring the "<level>: "
// prefix formatted by ArrayLog.
func (lt *LogTest) AssertLogMessageContains(level, expectedMessage string, scope ...string) {
	lt.t.Helper()
	lt.assertLog(level, expectedMessage, true, scope...)
}

// AssertLogAbsent asserts that no messages were logged to any ArrayLog engine
// configured for level. Non-ArrayLog engines are ignored.
func (lt *LogTest) AssertLogAbsent(level string, failMsg ...string) {
	lt.t.Helper()
	targetLevel, err := cakelog.ParseLevel(level)
	if err != nil {
		lt.t.Errorf("Invalid log level %q: %v", level, err)
		return
	}
	for _, name := range cakelog.Configured() {
		engine, err := cakelog.GetEngine(name)
		if err != nil {
			continue
		}
		arr, ok := engine.(*cakelog.ArrayLog)
		if !ok {
			continue
		}
		cfg, ok := cakelog.GetConfig(name)
		if !ok {
			continue
		}
		levels := cfg.Levels
		if len(levels) == 0 {
			levels = cfg.Types
		}
		if len(levels) == 0 || slices.Contains(levels, targetLevel) {
			if entries := arr.Read(); len(entries) != 0 {
				lt.t.Errorf("%s", formatMsg(fmt.Sprintf("Failed asserting that no logs were recorded for level `%s` (found %d: %v).", level, len(entries), entries), failMsg...))
			}
		}
	}
}

func (lt *LogTest) assertLog(level, expectedMessage string, contains bool, scopeAndMsg ...string) {
	lt.t.Helper()
	scope := ""
	failMsg := ""
	if len(scopeAndMsg) > 0 {
		scope = scopeAndMsg[0]
	}
	if len(scopeAndMsg) > 1 {
		failMsg = strings.Join(scopeAndMsg[1:], " ")
	}

	prefix := level + ": "
	for _, name := range cakelog.Configured() {
		engine, err := cakelog.GetEngine(name)
		if err != nil {
			continue
		}
		arr, ok := engine.(*cakelog.ArrayLog)
		if !ok {
			continue
		}
		if scope != "" {
			cfg, ok := cakelog.GetConfig(name)
			if !ok || !slices.Contains(cfg.Scopes, scope) {
				continue
			}
		}
		for _, entry := range arr.Read() {
			msg, ok := strings.CutPrefix(entry, prefix)
			if !ok {
				continue
			}
			if contains {
				if strings.Contains(msg, expectedMessage) {
					return
				}
			} else if msg == expectedMessage {
				return
			}
		}
	}

	base := fmt.Sprintf("Could not find the message `%s` for level `%s` in logs.", expectedMessage, level)
	if failMsg != "" {
		base += " " + failMsg
	}
	lt.t.Errorf("%s", base)
}
