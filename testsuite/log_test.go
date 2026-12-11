package testsuite_test

import (
	"context"
	"log/slog"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/cakelog"
	"github.com/gocake-dev/gocake/testsuite"
)

type noopLogEngine struct{}

func (noopLogEngine) Enabled(context.Context, slog.Level) bool  { return true }
func (noopLogEngine) Handle(context.Context, slog.Record) error { return nil }

// TestLogConfigsRestoredAfterTest verifies LogTest snapshots and restores pre-existing cakelog configs on cleanup.
// Ports: TestSuite/LogTestTraitTest::testLogConfigsAreRestoredAfterTest
func TestLogConfigsRestoredAfterTest(t *testing.T) {
	cakelog.Reset()
	t.Cleanup(cakelog.Reset)
	if err := cakelog.SetConfig("orig", cakelog.Config{Engine: noopLogEngine{}, Levels: []slog.Level{cakelog.LevelInfo}}); err != nil {
		t.Fatalf("SetConfig: %v", err)
	}
	before := cakelog.Configured()

	spy := newSpyTB(t)
	lt := testsuite.NewLogTest(spy)
	lt.SetupLog("debug")
	if slices.Equal(cakelog.Configured(), before) {
		t.Fatal("expected SetupLog to replace configured loggers during test")
	}
	spy.runCleanups()

	after := cakelog.Configured()
	if !slices.Equal(after, before) {
		t.Fatalf("expected restored configs %v, got %v", before, after)
	}
}

// TestLogExpectExactAndMultiple verifies exact log matching across single and multiple configured log levels.
// Ports: TestSuite/LogTestTraitTest::testExpectLog, TestSuite/LogTestTraitTest::testExpectMultipleLog, TestSuite/LogTestTraitTest::testExpectMultipleLogsMixedUpWithHigherFails, TestSuite/LogTestTraitTest::testExpectMultipleLogsMixedUpWithLowerFails, TestSuite/LogTestTraitTest::testExpectLogWithoutSetup
func TestLogExpectExactAndMultiple(t *testing.T) {
	ctx := context.Background()

	// Without SetupLog (no ArrayLog configured).
	spy := newSpyTB(t)
	ltNoSetup := testsuite.NewLogTest(spy)
	cakelog.Reset()
	ltNoSetup.AssertLogMessage("debug", "")
	requireFailure(t, spy, "Could not find the message `` for level `debug` in logs.")
	spy.runCleanups()

	// Single level with extra non-ArrayLog engine ignored cleanly.
	lt := testsuite.NewLogTest(t)
	lt.SetupLog("debug")
	_ = cakelog.SetConfig("other", cakelog.Config{Engine: noopLogEngine{}, Levels: []slog.Level{cakelog.LevelError}})
	_, _ = cakelog.Debug(ctx, "debug message")
	lt.AssertLogMessage("debug", "debug message")

	// Multiple levels and cross-level failures.
	lt.SetupLog("debug", "error")
	_, _ = cakelog.Debug(ctx, "only debug")
	_, _ = cakelog.Error(ctx, "only error")
	lt.AssertLogMessage("debug", "only debug")
	lt.AssertLogMessage("error", "only error")

	spy2 := newSpyTB(t)
	ltFail := testsuite.NewLogTest(spy2)
	ltFail.SetupLog("debug", "error")
	_, _ = cakelog.Debug(ctx, "only debug")
	_, _ = cakelog.Error(ctx, "only error")
	ltFail.AssertLogMessage("error", "only debug")
	requireFailure(t, spy2, "Could not find the message `only debug` for level `error` in logs.")

	spy2.reset()
	ltFail.AssertLogMessage("debug", "only error")
	requireFailure(t, spy2, "Could not find the message `only error` for level `debug` in logs.")
	spy2.runCleanups()
}

// TestLogExpectContains verifies substring matching and confirms the formatted "<level>: " prefix is excluded.
// Ports: TestSuite/LogTestTraitTest::testExpectLogContains, TestSuite/LogTestTraitTest::testExpectLogContainsPartial, TestSuite/LogTestTraitTest::testExpectLogContainsWrongLevelFails, TestSuite/LogTestTraitTest::testExpectLogContainsDoesNotMatchLevelPrefix
func TestLogExpectContains(t *testing.T) {
	ctx := context.Background()
	lt := testsuite.NewLogTest(t)
	lt.SetupLog("debug", "error")

	_, _ = cakelog.Debug(ctx, "The answer is 42, a relevant value to the test.")
	_, _ = cakelog.Error(ctx, "Some message")

	lt.AssertLogMessageContains("debug", "The answer is")
	lt.AssertLogMessageContains("debug", "42")
	lt.AssertLogMessageContains("debug", "relevant value to the test.")

	spy := newSpyTB(t)
	ltFail := testsuite.NewLogTest(spy)
	ltFail.SetupLog("debug", "error")
	_, _ = cakelog.Debug(ctx, "The answer is 42")
	_, _ = cakelog.Error(ctx, "Some message")

	ltFail.AssertLogMessageContains("error", "42")
	requireFailure(t, spy, "Could not find the message `42` for level `error` in logs.")

	spy.reset()
	ltFail.AssertLogMessageContains("error", "error")
	requireFailure(t, spy, "Could not find the message `error` for level `error` in logs.")
	spy.runCleanups()
}

// TestLogLevelsScopesAndAbsent verifies multi-level config maps, scope filtering, and AssertLogAbsent behavior.
// Ports: TestSuite/LogTestTraitTest::testExpectMultipleLogWithLevels, TestSuite/LogTestTraitTest::testExpectMultipleLogAbsent, TestSuite/LogTestTraitTest::testAbsentLogWithSetup, TestSuite/LogTestTraitTest::testAbsentLogWithoutSetup, TestSuite/LogTestTraitTest::testExpectMultipleLogWithLevelsAndScopes
func TestLogLevelsScopesAndAbsent(t *testing.T) {
	ctx := context.Background()
	lt := testsuite.NewLogTest(t)

	allLevels := map[string]cakelog.Config{
		"debug": {Levels: []slog.Level{cakelog.LevelNotice, cakelog.LevelInfo, cakelog.LevelDebug}},
		"error": {Levels: []slog.Level{cakelog.LevelWarning, cakelog.LevelError, cakelog.LevelCritical, cakelog.LevelAlert, cakelog.LevelEmergency}},
	}
	lt.SetupLogConfigs(allLevels)
	_, _ = cakelog.Emergency(ctx, "emerg msg")
	_, _ = cakelog.Alert(ctx, "alert msg")
	_, _ = cakelog.Critical(ctx, "crit msg")
	_, _ = cakelog.Error(ctx, "err msg")
	_, _ = cakelog.Warning(ctx, "warn msg")
	_, _ = cakelog.Notice(ctx, "notice msg")
	_, _ = cakelog.Info(ctx, "info msg")
	_, _ = cakelog.Debug(ctx, "debug msg")

	lt.AssertLogMessage("emergency", "emerg msg")
	lt.AssertLogMessage("alert", "alert msg")
	lt.AssertLogMessage("critical", "crit msg")
	lt.AssertLogMessage("error", "err msg")
	lt.AssertLogMessage("warning", "warn msg")
	lt.AssertLogMessage("notice", "notice msg")
	lt.AssertLogMessage("info", "info msg")
	lt.AssertLogMessage("debug", "debug msg")

	// Absent with setup (error group only, nothing logged).
	errOnly := map[string]cakelog.Config{
		"error": {Levels: []slog.Level{cakelog.LevelWarning, cakelog.LevelError, cakelog.LevelCritical, cakelog.LevelAlert, cakelog.LevelEmergency}},
	}
	lt.SetupLogConfigs(errOnly)
	for _, lvl := range []string{"warning", "error", "critical", "alert", "emergency"} {
		lt.AssertLogAbsent(lvl)
	}

	// Multiple log absent when only error-group configured and all levels written.
	_, _ = cakelog.Debug(ctx, "d")
	_, _ = cakelog.Info(ctx, "i")
	_, _ = cakelog.Notice(ctx, "n")
	_, _ = cakelog.Warning(ctx, "w")
	_, _ = cakelog.Error(ctx, "e")
	lt.AssertLogAbsent("debug")
	lt.AssertLogAbsent("info")
	lt.AssertLogAbsent("notice")
	lt.AssertLogMessage("warning", "w")
	lt.AssertLogMessage("error", "e")

	// Absent without ArrayLog setup ignores non-ArrayLog engines.
	cakelog.Reset()
	_ = cakelog.SetConfig("noop", cakelog.Config{Engine: noopLogEngine{}, Levels: []slog.Level{cakelog.LevelDebug}})
	_, _ = cakelog.Debug(ctx, "ignored")
	lt.AssertLogAbsent("debug")

	// Scopes filtering.
	lt.SetupLogConfigs(map[string]cakelog.Config{
		"scoped": {Levels: []slog.Level{cakelog.LevelInfo}, Scopes: []string{"app.security"}},
	})
	_, _ = cakelog.Info(ctx, "security settings changed", cakelog.Scope("app.security"))
	lt.AssertLogMessage("info", "security settings changed")
	lt.AssertLogMessage("info", "security settings changed", "app.security")
}
