package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

var jsonConfigData = map[string]any{
	"One": map[string]any{
		"two": "value",
		"three": map[string]any{
			"four": "value four",
		},
		"is_null":    nil,
		"bool_false": false,
		"bool_true":  true,
	},
	"Asset": map[string]any{
		"timestamp": "force",
	},
}

// Ports: Core/Configure/Engine/JsonConfigTest::testRead
//
// A JSON file is read as nested maps.
func TestJSONConfigRead(t *testing.T) {
	values, err := NewJSONConfig(filepath.Join("testdata", "config")).Read(context.Background(), "json_test")
	if err != nil {
		t.Fatal(err)
	}
	if values["Json"] != "value" {
		t.Errorf("Json = %v", values["Json"])
	}
	deep, _ := values["Deep"].(map[string]any)
	deeper, _ := deep["Deeper"].(map[string]any)
	if deeper["Deepest"] != "buried" {
		t.Errorf("Deep = %v", values["Deep"])
	}
}

// Ports: Core/Configure/Engine/JsonConfigTest::testReadWithExistentFileWithoutExtension, Core/Configure/Engine/JsonConfigTest::testReadWithNonExistentFile, Core/Configure/Engine/JsonConfigTest::testReadEmptyFile, Core/Configure/Engine/JsonConfigTest::testReadWithInvalidJson, Core/Configure/Engine/JsonConfigTest::testReadWithDots
//
// Only "<key>.json" is read, it must hold a JSON object or array, and a
// key cannot climb out of the directory with "..".
func TestJSONConfigReadErrors(t *testing.T) {
	engine := NewJSONConfig(filepath.Join("testdata", "config"))
	for _, tc := range []struct{ key, message string }{
		{"no_json_extension", "could not load configuration file"},
		{"fake_values", "could not load configuration file"},
		{"empty", "config file `empty.json`"},
		{"invalid", "error parsing JSON string fetched from config file `invalid.json`"},
		{"../empty", "cannot load/dump configuration files with .. in them"},
	} {
		_, err := engine.Read(context.Background(), tc.key)
		if !errors.Is(err, ErrConfigFile) || !strings.Contains(err.Error(), tc.message) {
			t.Errorf("Read(%q) = %v, want %q", tc.key, err, tc.message)
		}
	}
}

// A file holding a JSON scalar is no configuration; numbers read as PHP's
// json_decode reads them; a top-level list is keyed "0", "1", ...; a
// plugin key needs a plugin.
func TestJSONConfigReadValues(t *testing.T) {
	dir := t.TempDir()
	engine := NewJSONConfig(dir)
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("scalar", `"text"`)
	if _, err := engine.Read(context.Background(), "scalar"); err == nil ||
		!strings.Contains(err.Error(), "decoding JSON config file `scalar.json` did not return an array") {
		t.Errorf("Read(scalar) = %v", err)
	}
	write("trailing", `{"a":1} {}`)
	if _, err := engine.Read(context.Background(), "trailing"); !errors.Is(err, ErrConfigFile) {
		t.Errorf("Read(trailing) = %v", err)
	}
	write("numbers", `{"int":3,"float":1.5,"big":1e400,"list":[1,"x"]}`)
	got, err := engine.Read(context.Background(), "numbers")
	if err != nil {
		t.Fatal(err)
	}
	if got["int"] != int64(3) || got["float"] != 1.5 || !reflect.DeepEqual(got["list"], []any{int64(1), "x"}) {
		t.Errorf("numbers = %#v", got)
	}
	write("list", `["a","b"]`)
	if got, err := engine.Read(context.Background(), "list"); err != nil || !reflect.DeepEqual(got, map[string]any{"0": "a", "1": "b"}) {
		t.Errorf("Read(list) = %#v, %v", got, err)
	}
	if _, err := engine.Read(context.Background(), "NoSuchPlugin.load"); !errors.Is(err, ErrMissingPlugin) {
		t.Errorf("Read(NoSuchPlugin.load) = %v", err)
	}
}

// Ports: Core/Configure/Engine/JsonConfigTest::testDump
//
// Dump writes indented JSON and overwrites the file on a second dump.
// Keys come out sorted: a Go map has no insertion order.
func TestJSONConfigDump(t *testing.T) {
	dir := t.TempDir()
	engine := NewJSONConfig(dir)
	want := `{
    "Asset": {
        "timestamp": "force"
    },
    "One": {
        "bool_false": false,
        "bool_true": true,
        "is_null": null,
        "three": {
            "four": "value four"
        },
        "two": "value"
    }
}`
	for range 2 {
		if err := engine.Dump(context.Background(), "test", jsonConfigData); err != nil {
			t.Fatal(err)
		}
		content, err := os.ReadFile(filepath.Join(dir, "test.json"))
		if err != nil {
			t.Fatal(err)
		}
		if string(content) != want {
			t.Errorf("dump = %s", content)
		}
	}
	if err := engine.Dump(context.Background(), "../x", jsonConfigData); !errors.Is(err, ErrConfigFile) {
		t.Errorf("Dump(../x) = %v", err)
	}
}

// Ports: Core/Configure/Engine/JsonConfigTest::testDumpRead
//
// What Dump writes, Read gives back.
func TestJSONConfigDumpRead(t *testing.T) {
	engine := NewJSONConfig(t.TempDir())
	if err := engine.Dump(context.Background(), "test", jsonConfigData); err != nil {
		t.Fatal(err)
	}
	got, err := engine.Read(context.Background(), "test")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, jsonConfigData) {
		t.Errorf("Read = %#v", got)
	}
}
