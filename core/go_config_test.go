package core

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// varTest is the Go counterpart of the PHP test app's config/var_test.php.
func varTest() map[string]any {
	return map[string]any{
		"Read": "value",
		"Deep": map[string]any{
			"Deeper": map[string]any{"Deepest": "buried"},
		},
		"TestAcl": map[string]any{"classname": "Original"},
	}
}

// Ports: Core/Configure/Engine/PhpConfigTest::testRead
//
// Settings written in Go are read through the engine like a file's.
func TestGoConfigRead(t *testing.T) {
	engine := NewGoConfig(t.TempDir(), "config")
	engine.Add("var_test", varTest)
	values, err := engine.Read(context.Background(), "var_test")
	if err != nil {
		t.Fatal(err)
	}
	if values["Read"] != "value" {
		t.Errorf("Read = %#v", values["Read"])
	}
	deep, _ := values["Deep"].(map[string]any)
	deeper, _ := deep["Deeper"].(map[string]any)
	if deeper["Deepest"] != "buried" {
		t.Errorf("Deep = %#v", values["Deep"])
	}
}

// Ports: Core/Configure/Engine/PhpConfigTest::testReadWithNonExistentFile, Core/Configure/Engine/PhpConfigTest::testReadEmptyFile
//
// A key nobody registered, and settings that are not a map (PHP's file
// returning nothing), are errors rather than empty settings.
func TestGoConfigReadErrors(t *testing.T) {
	engine := NewGoConfig(t.TempDir(), "config")
	engine.Add("empty", func() map[string]any { return nil })
	for _, key := range []string{"fake_values", "empty"} {
		_, err := engine.Read(context.Background(), key)
		if !errors.Is(err, ErrConfigFile) || errors.Is(err, fs.ErrNotExist) != (key == "fake_values") {
			t.Errorf("Read(%q) = %v", key, err)
		}
	}
}

// Ports: Core/Configure/Engine/PhpConfigTest::testReadWithDots
//
// Dump refuses a key that climbs out of the directory.
func TestGoConfigDumpWithDots(t *testing.T) {
	err := NewGoConfig(t.TempDir(), "config").Dump(context.Background(), "../empty", map[string]any{})
	if !errors.Is(err, ErrConfigFile) {
		t.Errorf("err = %v", err)
	}
}

const goDumpExpected = `package config

// Test returns the settings dumped under the key "test".
func Test() map[string]any {
	return map[string]any{
		"Asset": map[string]any{
			"timestamp": "force",
		},
		"One": map[string]any{
			"bool_false": false,
			"bool_true":  true,
			"is_null":    nil,
			"three": map[string]any{
				"four": "value four",
			},
			"two": "value",
		},
	}
}
`

// Ports: Core/Configure/Engine/PhpConfigTest::testDump
//
// Dump writes the settings as gofmt-formatted Go source, the same each
// time, so that an application can compile dumped settings in.
func TestGoConfigDump(t *testing.T) {
	dir := t.TempDir()
	engine := NewGoConfig(dir, "config")
	for range 2 {
		if err := engine.Dump(context.Background(), "test", jsonConfigData); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "test.go"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != goDumpExpected {
			t.Errorf("dump =\n%s", got)
		}
	}
}

// Every value a literal can hold keeps its type; values a literal cannot
// hold, and keys or packages that are not Go names, are errors.
func TestGoConfigDumpValues(t *testing.T) {
	dir := t.TempDir()
	engine := NewGoConfig(dir, "settings")
	data := map[string]any{
		"int": 1, "int64": int64(2), "uint8": uint8(3), "float": 1.0, "small": 2.5e-10,
		"float32": float32(0.5), "list": []any{"a", nil}, "strings": []string{"x"},
		"quote": "a \"b\"\n", "typed": map[string]int{"n": 1},
	}
	if err := engine.Dump(context.Background(), "var-test", data); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "var-test.go"))
	want := `package settings

// VarTest returns the settings dumped under the key "var-test".
func VarTest() map[string]any {
	return map[string]any{
		"float":   1.0,
		"float32": float32(0.5),
		"int":     1,
		"int64":   int64(2),
		"list": []any{
			"a",
			nil,
		},
		"quote": "a \"b\"\n",
		"small": 2.5e-10,
		"strings": []any{
			"x",
		},
		"typed": map[string]any{
			"n": 1,
		},
		"uint8": uint8(3),
	}
}
`
	if string(got) != want {
		t.Errorf("dump =\n%s", got)
	}
	for _, tc := range []struct {
		engine *GoConfig
		key    string
		data   map[string]any
	}{
		{engine, "ok", map[string]any{"f": func() {}}},
		{engine, "ok", map[string]any{"m": map[int]any{1: "a"}}},
		{engine, "ok", map[string]any{"nan": 0 * float64Inf()}},
		{engine, "1st", map[string]any{}},
		{NewGoConfig(dir, "not-a-package"), "ok", map[string]any{}},
	} {
		if err := tc.engine.Dump(context.Background(), tc.key, tc.data); !errors.Is(err, ErrConfigFile) {
			t.Errorf("Dump(%q, %v) = %v", tc.key, tc.data, err)
		}
	}
}

func float64Inf() float64 {
	zero := 0.0
	return 1 / zero
}

// GoConfig is a Configure engine like the others.
func TestGoConfigWithConfigure(t *testing.T) {
	engine := NewGoConfig(t.TempDir(), "config")
	engine.Add("var_test", varTest)
	config := NewConfigure()
	config.SetEngine("go", engine)
	if err := config.Load(context.Background(), "var_test", "go", false); err != nil {
		t.Fatal(err)
	}
	if got := config.ReadOr("Deep.Deeper.Deepest", nil); got != "buried" {
		t.Errorf("Deep.Deeper.Deepest = %#v", got)
	}
}

// Ports: Core/Configure/Engine/PhpConfigTest::testReadWithExistentFileWithoutExtension
//
// GoConfig.Read of an unregistered key returns ErrConfigFile even if a file
// without an extension exists in the engine's directory.
func TestGoConfigReadExistentFileWithoutExtension(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "no_ext"), []byte("data"), 0o600); err != nil {
		t.Fatal(err)
	}
	engine := NewGoConfig(dir, "config")
	if _, err := engine.Read(context.Background(), "no_ext"); !errors.Is(err, ErrConfigFile) {
		t.Errorf("Read(no_ext) = %v, want ErrConfigFile", err)
	}
}
