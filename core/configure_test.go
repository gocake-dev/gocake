package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// testConfigure returns a Configure as CakePHP's tests see it: fresh, with
// the "test" engine reading testdata/config.
func testConfigure(t *testing.T) *Configure {
	t.Helper()
	c := NewConfigure()
	c.SetEngine("test", NewJSONConfig(filepath.Join("testdata", "config")))
	return c
}

func mustWrite(t *testing.T, c *Configure, key string, value any) {
	t.Helper()
	if err := c.Write(key, value); err != nil {
		t.Fatalf("Write(%q): %v", key, err)
	}
}

func expectRead(t *testing.T, c *Configure, key string, want any) {
	t.Helper()
	if got := c.Read(key); !reflect.DeepEqual(got, want) {
		t.Errorf("Read(%q) = %#v, want %#v", key, got, want)
	}
}

// Ports: Core/ConfigureTest::testReadOrFail, Core/ConfigureTest::testReadOrFailThrowingException
//
// Bootstrap code reads settings it cannot run without through ReadOrFail:
// a missing one must be an error that names the key.
func TestConfigureReadOrFail(t *testing.T) {
	c := testConfigure(t)
	mustWrite(t, c, "This.Key.Exists", "ok")
	if got, err := c.ReadOrFail("This.Key.Exists"); err != nil || got != "ok" {
		t.Fatalf("ReadOrFail = %v, %v", got, err)
	}
	_, err := c.ReadOrFail("This.Key.Does.Not.exist")
	if !errors.Is(err, ErrConfigKeyNotFound) ||
		!strings.Contains(err.Error(), "expected configuration key `This.Key.Does.Not.exist` not found") {
		t.Fatalf("ReadOrFail missing = %v", err)
	}
}

// Ports: Core/ConfigureTest::testRead
//
// Dotted paths read nested values; a missing key is nil or the default.
func TestConfigureRead(t *testing.T) {
	c := testConfigure(t)
	mustWrite(t, c, "level1.level2.level3_1", "ok")
	mustWrite(t, c, "level1.level2.level3_2", "something_else")
	expectRead(t, c, "level1.level2.level3_1", "ok")
	expectRead(t, c, "level1.level2.level3_2", "something_else")
	expectRead(t, c, "debug", false)
	all := c.All()
	if _, ok := all["debug"]; !ok {
		t.Error("All has no debug")
	}
	if _, ok := all["level1"]; !ok {
		t.Error("All has no level1")
	}
	expectRead(t, c, "something_I_just_made_up_now", nil)
	if got := c.ReadOr("something_I_just_made_up_now", "default"); got != "default" {
		t.Errorf("ReadOr = %v", got)
	}
	if got := c.ReadOr("something_I_just_made_up_now", []any{"default"}); !reflect.DeepEqual(got, []any{"default"}) {
		t.Errorf("ReadOr = %v", got)
	}
}

// Ports: Core/ConfigureTest::testWrite
//
// Writing nil unsets a key; a nested map written at once is readable by
// any path into it.
func TestConfigureWrite(t *testing.T) {
	c := testConfigure(t)
	mustWrite(t, c, "SomeName.someKey", "myvalue")
	expectRead(t, c, "SomeName.someKey", "myvalue")
	mustWrite(t, c, "SomeName.someKey", nil)
	expectRead(t, c, "SomeName.someKey", nil)

	five := map[string]any{"Five": "cool"}
	four := map[string]any{"Four": five}
	three := map[string]any{"Three": four}
	two := map[string]any{"Two": three}
	one := map[string]any{"One": two}
	mustWrite(t, c, "Key", one)
	expectRead(t, c, "Key", one)
	expectRead(t, c, "Key.One", two)
	expectRead(t, c, "Key.One.Two", three)
	expectRead(t, c, "Key.One.Two.Three.Four.Five", "cool")
	mustWrite(t, c, "one.two.three.four", "4")
	expectRead(t, c, "one.two.three.four", "4")
}

// Ports: Core/ConfigureTest::testDelete
//
// Deleting a path removes it and everything under it.
func TestConfigureDelete(t *testing.T) {
	c := testConfigure(t)
	mustWrite(t, c, "SomeName.someKey", "myvalue")
	expectRead(t, c, "SomeName.someKey", "myvalue")
	if err := c.Delete("SomeName.someKey"); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "SomeName.someKey", nil)

	mustWrite(t, c, "SomeName", map[string]any{"someKey": "myvalue", "otherKey": "otherValue"})
	expectRead(t, c, "SomeName.someKey", "myvalue")
	expectRead(t, c, "SomeName.otherKey", "otherValue")
	if err := c.Delete("SomeName"); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "SomeName.someKey", nil)
	expectRead(t, c, "SomeName.otherKey", nil)
}

// Ports: Core/ConfigureTest::testCheck, Core/ConfigureTest::testCheckingSavedEmpty, Core/ConfigureTest::testCheckKeyWithSpaces, Core/ConfigureTest::testCheckEmpty
//
// Check is true for falsy values that are set (0, "0", false), false for
// nil and for the empty key; keys may contain spaces.
func TestConfigureCheck(t *testing.T) {
	c := testConfigure(t)
	mustWrite(t, c, "ConfigureTestCase", "value")
	if !c.Check("ConfigureTestCase") || c.Check("NotExistingConfigureTestCase") {
		t.Error("Check of a written / missing key")
	}
	for _, v := range []any{0, "0", false} {
		mustWrite(t, c, "ConfigureTestCase", v)
		if !c.Check("ConfigureTestCase") {
			t.Errorf("Check after writing %#v = false", v)
		}
	}
	mustWrite(t, c, "ConfigureTestCase", nil)
	if c.Check("ConfigureTestCase") {
		t.Error("Check after writing nil = true")
	}

	mustWrite(t, c, "Configure Test", "test")
	if !c.Check("Configure Test") {
		t.Error("Check with a space = false")
	}
	if err := c.Delete("Configure Test"); err != nil {
		t.Fatal(err)
	}
	mustWrite(t, c, "Configure Test.Test Case", "test")
	if !c.Check("Configure Test.Test Case") {
		t.Error("Check of a nested key with spaces = false")
	}

	if c.Check("") || c.Check("0") {
		t.Error("Check of an empty key = true")
	}
}

// Ports: Core/ConfigureTest::testLoadExceptionOnNonExistentFile, Core/ConfigureTest::testLoadExceptionOnNonExistentEngine, Core/ConfigureTest::testLoadDefaultConfig
//
// Load fails for a missing file and for an unknown engine; the default
// engine is configured by the first Load that needs it.
func TestConfigureLoadErrors(t *testing.T) {
	ctx := context.Background()
	c := testConfigure(t)
	if err := c.Load(ctx, "nonexistent_configuration_file", "test", true); !errors.Is(err, ErrConfigFile) {
		t.Errorf("Load of a missing file = %v", err)
	}
	err := c.Load(ctx, "nonexistent_configuration_file", "nonexistent_configuration_engine", true)
	if !errors.Is(err, ErrMissingEngine) ||
		err.Error() != "config engine not found: config nonexistent_configuration_engine engine not found when attempting to load nonexistent_configuration_file" {
		t.Errorf("Load with a missing engine = %v", err)
	}

	if err := c.Load(ctx, "nonexistent_configuration_file", DefaultEngine, true); !errors.Is(err, ErrConfigFile) {
		t.Errorf("Load with the default engine = %v", err)
	}
	if !c.IsConfigured(DefaultEngine) || c.IsConfigured("nonexistent_configuration_file") {
		t.Errorf("configured engines = %v", c.Configured())
	}
}

// Ports: Core/ConfigureTest::testLoadWithMerge, Core/ConfigureTest::testLoadNoMerge
//
// Loading a second file either merges nested maps into what is held or
// replaces each top-level key it holds.
func TestConfigureLoadMerge(t *testing.T) {
	ctx := context.Background()
	c := testConfigure(t)
	if err := c.Load(ctx, "var_test", "test", true); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "Read", "value")
	if err := c.Load(ctx, "var_test2", "test", true); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "Read", "value2")
	expectRead(t, c, "Deep.Second.SecondDeepest", "buried2")
	expectRead(t, c, "Deep.Deeper.Deepest", "buried")
	expectRead(t, c, "TestAcl.classname", "Overwrite")
	expectRead(t, c, "TestAcl.custom", "one")

	c = testConfigure(t)
	if err := c.Load(ctx, "var_test", "test", true); err != nil {
		t.Fatal(err)
	}
	if err := c.Load(ctx, "var_test2", "test", false); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "Read", "value2")
	expectRead(t, c, "Deep.Second.SecondDeepest", "buried2")
	expectRead(t, c, "Deep.Deeper.Deepest", nil)
}

// Ports: Core/ConfigureTest::testLoadWithExistingData, Core/ConfigureTest::testLoadMergeWithExistingData
//
// Loading keeps values the file does not mention, and replaces the
// scalars it does.
func TestConfigureLoadExistingData(t *testing.T) {
	ctx := context.Background()
	c := testConfigure(t)
	mustWrite(t, c, "my_key", "value")
	if err := c.Load(ctx, "var_test", "test", true); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "my_key", "value")
	expectRead(t, c, "Read", "value")

	c = testConfigure(t)
	mustWrite(t, c, "my_key", "value")
	mustWrite(t, c, "Read", "old")
	mustWrite(t, c, "Deep.old", "old")
	mustWrite(t, c, "TestAcl.classname", "old")
	if err := c.Load(ctx, "var_test", "test", true); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "Read", "value")
	expectRead(t, c, "Deep.Deeper.Deepest", "buried")
	expectRead(t, c, "Deep.old", "old")
	expectRead(t, c, "my_key", "value")
	expectRead(t, c, "TestAcl.classname", "Original")
}

// Ports: Core/ConfigureTest::testVersion
//
// "Cake.version" overrides the version gocake was built with.
func TestConfigureVersion(t *testing.T) {
	c := testConfigure(t)
	original := c.Version()
	if original != Version() {
		t.Fatalf("Version = %q, want %q", original, Version())
	}
	mustWrite(t, c, "Cake.version", "banana")
	if got := c.Version(); got != "banana" {
		t.Errorf("Version = %q", got)
	}
	if err := c.Delete("Cake.version"); err != nil {
		t.Fatal(err)
	}
	if got := c.Version(); got != original {
		t.Errorf("Version after delete = %q", got)
	}
}

// Ports: Core/ConfigureTest::testEngineSetup, Core/ConfigureTest::testEngineSetupNumeric
//
// Engines are configured, listed and dropped by name, numeric names too.
func TestConfigureEngines(t *testing.T) {
	c := NewConfigure()
	for _, name := range []string{"test", "123"} {
		c.SetEngine(name, NewJSONConfig("config"))
		if !slices.Contains(c.Configured(), name) || !c.IsConfigured(name) {
			t.Errorf("%s not configured: %v", name, c.Configured())
		}
		if c.IsConfigured("fake_garbage") {
			t.Error("fake_garbage configured")
		}
		if !c.Drop(name) {
			t.Errorf("Drop(%s) = false", name)
		}
		if c.Drop(name) {
			t.Errorf("second Drop(%s) = true", name)
		}
	}
	c.SetEngine("b", NewJSONConfig("b"))
	c.SetEngine("a", NewJSONConfig("a"))
	c.SetEngine("b", NewJSONConfig("c"))
	if got := c.Configured(); !reflect.DeepEqual(got, []string{"b", "a"}) {
		t.Errorf("Configured = %v, want first-configured order", got)
	}
}

// Ports: Core/ConfigureTest::testClear
//
// Clear removes every value, debug included.
func TestConfigureClear(t *testing.T) {
	c := testConfigure(t)
	mustWrite(t, c, "test", "value")
	c.Clear()
	expectRead(t, c, "debug", nil)
	expectRead(t, c, "test", nil)
}

// Ports: Core/ConfigureTest::testDumpNoAdapter, Core/ConfigureTest::testDump, Core/ConfigureTest::testDumpPartial
//
// Dump writes all values, or the top-level keys named, with an engine;
// an unknown engine is an error.
func TestConfigureDump(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	c := testConfigure(t)
	if err := c.Dump(ctx, filepath.Join(dir, "test"), "does_not_exist"); !errors.Is(err, ErrMissingEngine) {
		t.Errorf("Dump with no engine = %v", err)
	}

	c.SetEngine("test_Engine", NewJSONConfig(dir))
	file := filepath.Join(dir, "config_test.json")
	if err := c.Dump(ctx, "config_test", "test_Engine"); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if string(content) != "{\n    \"debug\": false\n}" {
		t.Errorf("dump = %q", content)
	}

	mustWrite(t, c, "Error", map[string]any{"test": "value"})
	if err := c.Dump(ctx, "config_test", "test_Engine", "Error"); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "Error") || strings.Contains(string(content), "debug") {
		t.Errorf("partial dump = %q", content)
	}
}

// Ports: Core/ConfigureTest::testConsume, Core/ConfigureTest::testConsumeEmpty
//
// Consume reads a value once and removes it, leaving its siblings.
func TestConfigureConsume(t *testing.T) {
	c := testConfigure(t)
	if v, err := c.Consume("DoesNotExist"); v != nil || err != nil {
		t.Errorf("Consume missing = %v, %v", v, err)
	}
	mustWrite(t, c, "Test", map[string]any{"key": "value", "key2": "value2"})
	if v, err := c.Consume("Test.key"); v != "value" || err != nil {
		t.Errorf("Consume(Test.key) = %v, %v", v, err)
	}
	expectRead(t, c, "Test.key2", "value2")
	if v, err := c.Consume("Test"); !reflect.DeepEqual(v, map[string]any{"key2": "value2"}) || err != nil {
		t.Errorf("Consume(Test) = %v, %v", v, err)
	}
	expectRead(t, c, "Test", nil)

	mustWrite(t, c, "Test", map[string]any{"key": "value", "key2": "value2"})
	if v, err := c.Consume(""); v != nil || err != nil {
		t.Errorf("Consume empty = %v, %v", v, err)
	}
}

// Ports: Core/ConfigureTest::testConsumeOrFail, Core/ConfigureTest::testConsumeOrFailThrowingException
//
// ConsumeOrFail is Consume for settings that must be there.
func TestConfigureConsumeOrFail(t *testing.T) {
	c := testConfigure(t)
	mustWrite(t, c, "This.Key.Exists", "ok")
	if v, err := c.ConsumeOrFail("This.Key.Exists"); v != "ok" || err != nil {
		t.Errorf("ConsumeOrFail = %v, %v", v, err)
	}
	expectRead(t, c, "This.Key.Exists", nil)
	_, err := c.ConsumeOrFail("This.Key.Does.Not.exist")
	if !errors.Is(err, ErrConfigKeyNotFound) ||
		!strings.Contains(err.Error(), "expected configuration key `This.Key.Does.Not.exist` not found") {
		t.Errorf("ConsumeOrFail missing = %v", err)
	}
}

// AppConfig is the one Configure an application shares, like CakePHP's
// static class.
func TestAppConfigIsShared(t *testing.T) {
	const key = "TestAppConfigIsShared.value"
	writer := AppConfig()
	mustWrite(t, writer, key, "shared")
	t.Cleanup(func() { _ = writer.Delete("TestAppConfigIsShared") })
	expectRead(t, AppConfig(), key, "shared")
}

// A Configure is used from every request's goroutine.
func TestConfigureConcurrentUse(t *testing.T) {
	c := testConfigure(t)
	done := make(chan struct{})
	for i := range 4 {
		go func() {
			defer func() { done <- struct{}{} }()
			for j := range 100 {
				_ = c.Write("a.b", i*j)
				_ = c.Read("a.b")
				_ = c.Check("a")
				_ = c.All()
			}
		}()
	}
	for range 4 {
		<-done
	}
}

// mapConfigCache is a ConfigCache over a map. core cannot import package
// cache in its own tests (cache imports core), so the test keeps the
// values itself.
type mapConfigCache map[string]any

func (m mapConfigCache) Get(_ context.Context, key string) (any, bool, error) {
	v, ok := m[key]
	return v, ok, nil
}

func (m mapConfigCache) Set(_ context.Context, key string, value any, _ time.Duration) error {
	m[key] = value
	return nil
}

// Ports: Core/ConfigureTest::testStoreAndRestore, Core/ConfigureTest::testStoreAndRestoreWithData
//
// Configuration stored in a cache comes back with Restore; storing given
// data leaves the values held alone, and only what was stored comes back.
func TestConfigureStoreAndRestore(t *testing.T) {
	ctx := context.Background()
	cache := mapConfigCache{}
	c := testConfigure(t)
	mustWrite(t, c, "Testing", "yummy")
	if err := c.Store(ctx, "store_test", cache, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete("Testing"); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "Testing", nil)
	if ok, err := c.Restore(ctx, "store_test", cache); !ok || err != nil {
		t.Fatalf("Restore = %v, %v", ok, err)
	}
	expectRead(t, c, "Testing", "yummy")

	c = testConfigure(t)
	mustWrite(t, c, "testing", "value")
	if err := c.Store(ctx, "store_test", cache, map[string]any{"store_test": "one"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Delete("testing"); err != nil {
		t.Fatal(err)
	}
	expectRead(t, c, "store_test", nil)
	if ok, err := c.Restore(ctx, "store_test", cache); !ok || err != nil {
		t.Fatalf("Restore = %v, %v", ok, err)
	}
	expectRead(t, c, "store_test", "one")
	expectRead(t, c, "testing", nil)

	if ok, err := c.Restore(ctx, "never_stored", cache); ok || err != nil {
		t.Errorf("Restore of a missing name = %v, %v", ok, err)
	}
}
