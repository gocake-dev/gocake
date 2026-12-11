package core

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func iniTestEngine(section string) *IniConfig {
	return NewIniConfig(filepath.Join("testdata", "config"), section)
}

func mustReadINI(t *testing.T, engine *IniConfig, key string) map[string]any {
	t.Helper()
	config, err := engine.Read(context.Background(), key)
	if err != nil {
		t.Fatal(err)
	}
	return config
}

// Ports: Core/Configure/Engine/IniConfigTest::testConstruct
//
// Each section of an INI file is a map of its keys.
func TestIniConfigConstruct(t *testing.T) {
	config := mustReadINI(t, iniTestEngine(""), "acl")
	admin, ok := config["admin"].(map[string]any)
	if !ok {
		t.Fatalf("admin = %#v", config["admin"])
	}
	if admin["deny"] != "ads" {
		t.Errorf("admin.deny = %#v", admin["deny"])
	}
	if admin["allow"] != false {
		t.Errorf("an empty value reads false, got %#v", admin["allow"])
	}
	paul, _ := config["paul"].(map[string]any)
	if paul["groups"] != "users" {
		t.Errorf("paul = %#v", config["paul"])
	}
}

// Ports: Core/Configure/Engine/IniConfigTest::testRead, Core/Configure/Engine/IniConfigTest::testBooleanReading
//
// INI's boolean words are what a reader of the file means: on/yes/true
// are true and off/no/false/null false, every time the file is read.
func TestIniConfigBooleans(t *testing.T) {
	engine := iniTestEngine("")
	for range 2 {
		bools, _ := mustReadINI(t, engine, "nested")["bools"].(map[string]any)
		want := map[string]any{
			"test_on": true, "test_off": false, "test_yes": true, "test_no": false,
			"test_true": true, "test_false": false, "test_null": false,
		}
		if !reflect.DeepEqual(bools, want) {
			t.Errorf("bools = %#v", bools)
		}
	}
}

// Ports: Core/Configure/Engine/IniConfigTest::testReadOnlyOneSection
//
// An engine made for one section returns that section's keys only.
func TestIniConfigReadOnlyOneSection(t *testing.T) {
	config := mustReadINI(t, iniTestEngine("admin"), "acl")
	want := map[string]any{"groups": "administrators", "allow": false, "deny": "ads"}
	if !reflect.DeepEqual(config, want) {
		t.Errorf("config = %#v", config)
	}
	// A section the file lacks reads the whole file, as CakePHP does.
	if config := mustReadINI(t, iniTestEngine("missing"), "acl"); len(config) != 7 {
		t.Errorf("config = %#v", config)
	}
}

// Ports: Core/Configure/Engine/IniConfigTest::testReadWithoutSection
//
// Keys before any section are top-level settings.
func TestIniConfigReadWithoutSection(t *testing.T) {
	config := mustReadINI(t, iniTestEngine(""), "no_section")
	want := map[string]any{"some_key": "some_value", "bool_key": true}
	if !reflect.DeepEqual(config, want) {
		t.Errorf("config = %#v", config)
	}
}

// Ports: Core/Configure/Engine/IniConfigTest::testReadValuesWithDots
//
// Dotted keys nest, so INI can hold the same tree as the other engines;
// numbers stay strings.
func TestIniConfigReadValuesWithDots(t *testing.T) {
	config := mustReadINI(t, iniTestEngine(""), "nested")
	want := map[string]any{"db": map[string]any{"username": "mark", "password": "secret"}}
	if !reflect.DeepEqual(config["database"], want) {
		t.Errorf("database = %#v", config["database"])
	}
	if _, ok := config["database.db.username"]; ok {
		t.Error("the dotted key is kept as well")
	}
	nesting := map[string]any{
		"one": map[string]any{"two": map[string]any{"three": "3"}},
		"a":   map[string]any{"b": map[string]any{"c": map[string]any{"d": true}}},
	}
	if !reflect.DeepEqual(config["nesting"], nesting) {
		t.Errorf("nesting = %#v", config["nesting"])
	}
}

// Ports: Core/Configure/Engine/IniConfigTest::testReadWithExistentFileWithoutExtension, Core/Configure/Engine/IniConfigTest::testReadWithNonExistentFile, Core/Configure/Engine/IniConfigTest::testReadWithDots
//
// Only "<key>.ini" is read, and a key cannot climb out of the directory.
func TestIniConfigReadErrors(t *testing.T) {
	for _, key := range []string{"no_ini_extension", "fake_values", "../empty"} {
		_, err := iniTestEngine("").Read(context.Background(), key)
		if !errors.Is(err, ErrConfigFile) || errors.Is(err, fs.ErrNotExist) != (key != "../empty") {
			t.Errorf("Read(%q) = %v", key, err)
		}
	}
}

// Ports: Core/Configure/Engine/IniConfigTest::testReadEmptyFile
//
// A file of comments holds no settings.
func TestIniConfigReadEmptyFile(t *testing.T) {
	if config := mustReadINI(t, iniTestEngine(""), "empty"); len(config) != 0 {
		t.Errorf("config = %#v", config)
	}
}

const iniDumpExpected = `[Asset]
timestamp = force

[One]
bool_false = false
bool_true = true
is_null = null
three.four = value four
two = value`

// Ports: Core/Configure/Engine/IniConfigTest::testDump
//
// Dump writes CakePHP's INI layout (keys sorted, as Go maps have no
// order), the same each time.
func TestIniConfigDump(t *testing.T) {
	dir := t.TempDir()
	engine := NewIniConfig(dir, "")
	for range 2 {
		if err := engine.Dump(context.Background(), "test", jsonConfigData); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "test.ini"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != iniDumpExpected {
			t.Errorf("dump =\n%s", got)
		}
	}
}

// Ports: Core/Configure/Engine/IniConfigTest::testDumpRead
//
// What Dump writes Read reads back, except null, which INI reads false.
func TestIniConfigDumpRead(t *testing.T) {
	engine := NewIniConfig(t.TempDir(), "")
	if err := engine.Dump(context.Background(), "test", jsonConfigData); err != nil {
		t.Fatal(err)
	}
	got := mustReadINI(t, engine, "test")
	want := map[string]any{
		"One": map[string]any{
			"two":        "value",
			"three":      map[string]any{"four": "value four"},
			"is_null":    false,
			"bool_false": false,
			"bool_true":  true,
		},
		"Asset": map[string]any{"timestamp": "force"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("read back %#v", got)
	}
}

// Dump keeps CakePHP's quirks: a "[key]" is written without a section
// header, a top-level scalar only as its header, and lists by index.
// An empty array cannot be written.
func TestIniConfigDumpShapes(t *testing.T) {
	dir := t.TempDir()
	engine := NewIniConfig(dir, "")
	data := map[string]any{
		"debug":  true,
		"[raw]":  map[string]any{"a": 1},
		"Hosts":  []any{"a.example", "b.example"},
		"Limits": map[string]any{"rate": 1.5, "burst": int64(10)},
	}
	if err := engine.Dump(context.Background(), "shapes", data); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(filepath.Join(dir, "shapes.ini"))
	want := "[Hosts]\n0 = a.example\n1 = b.example\n\n[Limits]\nburst = 10\nrate = 1.5\n\na = 1\n[debug]"
	if string(got) != want {
		t.Errorf("dump =\n%s", got)
	}
	err := engine.Dump(context.Background(), "empty", map[string]any{"S": map[string]any{"none": map[string]any{}}})
	if !errors.Is(err, ErrConfigFile) || !strings.Contains(err.Error(), "section `S`: `none` is an empty array") {
		t.Errorf("empty array: %v", err)
	}
}

// The syntax of PHP's parse_ini_file: comments, quoting, escapes, arrays,
// environment variables, repeated sections and keys.
func TestParseINISyntax(t *testing.T) {
	t.Setenv("GOCAKE_INI_TEST", "from-env")
	src := "top = 1 ; trailing comment\r\n" +
		"bare_label\n" +
		"[s]\n" +
		"dq = \"a ; b \\\"q\\\" \\\\ \\$x ${GOCAKE_INI_TEST}\"\n" +
		"sq = 'raw \\n ${GOCAKE_INI_TEST}'\n" +
		"env = ${GOCAKE_INI_TEST}/path\n" +
		"multi = \"line1\nline2\"\n" +
		"quoted_true = \"yes\"\n" +
		"concat = \"a\"b\n" +
		"spaced = value with  spaces   \n" +
		"list[] = x\n" +
		"list[] = y\n" +
		"named[k] = v\n" +
		"named[] = w\n" +
		"dup = first\n" +
		"[t]\n" +
		"k = 1\n" +
		"[s]\n" +
		"dup = second\n" +
		"none = NONE\n"
	root, err := parseINI(src)
	if err != nil {
		t.Fatal(err)
	}
	s := iniToAny(root.vals["s"]).(map[string]any)
	want := map[string]any{
		"dq":          `a ; b "q" \ $x from-env`,
		"sq":          `raw \n ${GOCAKE_INI_TEST}`,
		"env":         "from-env/path",
		"multi":       "line1\nline2",
		"quoted_true": "yes",
		"concat":      "ab",
		"spaced":      "value with  spaces",
		"list":        []any{"x", "y"},
		"named":       map[string]any{"k": "v", "0": "w"},
		"dup":         "second",
		"none":        "",
	}
	if !reflect.DeepEqual(s, want) {
		t.Errorf("s = %#v", s)
	}
	if root.vals["top"] != "1" || len(root.keys) != 3 {
		t.Errorf("root keys %v, top %#v", root.keys, root.vals["top"])
	}
}

// Malformed files are errors with the line, never a partial result.
func TestParseINIErrors(t *testing.T) {
	for _, src := range []string{
		"[open\n",
		"[]\n",
		"[s] junk\n",
		"a = \"unterminated\n",
		"a = E_ALL & ~E_NOTICE\n",
		"a = b = c\n",
		"a[x\n",
		"a[x]\n",
		"= value\n",
		"k(1) = v\n",
		"a = ${UNCLOSED\n",
	} {
		if _, err := parseINI(src); !errors.Is(err, errINISyntax) {
			t.Errorf("parseINI(%q) = %v", src, err)
		}
	}
}

// A file that does not parse is a config file error naming the file.
func TestIniConfigReadInvalid(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bad.ini"), []byte("[s]\na = (1)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := NewIniConfig(dir, "").Read(context.Background(), "bad")
	if !errors.Is(err, ErrConfigFile) || !strings.Contains(err.Error(), "cannot parse INI file") || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("err = %v", err)
	}
}

// IniConfig is a Configure engine like the others.
func TestIniConfigWithConfigure(t *testing.T) {
	config := NewConfigure()
	config.SetEngine("ini", iniTestEngine(""))
	if err := config.Load(context.Background(), "nested", "ini", false); err != nil {
		t.Fatal(err)
	}
	if got := config.ReadOr("database.db.username", nil); got != "mark" {
		t.Errorf("database.db.username = %#v", got)
	}
}

func FuzzParseINI(f *testing.F) {
	for _, s := range []string{"[s]\na = 1\n", "a[] = \"x\"\n", "k = ${X}\n", "; c\n[s]\nb.c = 'd'"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, src string) {
		root, err := parseINI(src)
		if err != nil {
			return
		}
		for _, k := range root.keys {
			_ = iniToAny(root.vals[k])
		}
	})
}
