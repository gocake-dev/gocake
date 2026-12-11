package core

import (
	"bytes"
	"context"
	"fmt"
	"go/format"
	"io/fs"
	"math"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// GoConfig is a ConfigEngine for settings written in Go code. It takes
// the place of CakePHP's PhpConfig, which includes a PHP file returning
// an array: Go cannot load code at run time, so the functions returning
// each key's settings are compiled into the application and registered
// with Add. Dump writes settings as a Go source file declaring such a
// function, the counterpart of PhpConfig's var_export dump.
type GoConfig struct {
	file fileConfig
	pkg  string

	mu      sync.RWMutex
	sources map[string]func() map[string]any
}

// NewGoConfig returns a GoConfig whose Dump writes "<dir>/<key>.go" files
// of the Go package pkg.
func NewGoConfig(dir, pkg string) *GoConfig {
	return &GoConfig{file: fileConfig{dir: dir, extension: ".go"}, pkg: pkg, sources: map[string]func() map[string]any{}}
}

// Add registers the function returning the settings of key, replacing
// the one registered before.
func (g *GoConfig) Add(key string, settings func() map[string]any) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.sources[key] = settings
}

// Read calls the function registered for key. A key nobody registered
// (an error wrapping fs.ErrNotExist too), or a function returning nil, is
// an error wrapping ErrConfigFile.
func (g *GoConfig) Read(_ context.Context, key string) (map[string]any, error) {
	if plugin, _, ok := strings.Cut(key, "."); ok && plugin != "" {
		// A plugin's settings are registered under "Plugin.key"; the
		// plugin must be loaded, or found and loaded, as for the files.
		if _, err := AppPlugins().Get(plugin); err != nil {
			return nil, err
		}
	}
	g.mu.RLock()
	settings, ok := g.sources[key]
	g.mu.RUnlock()
	if !ok || settings == nil {
		return nil, fmt.Errorf("%w: no Go settings are registered for `%s`: %w", ErrConfigFile, key, fs.ErrNotExist)
	}
	values := settings()
	if values == nil {
		return nil, fmt.Errorf("%w: the Go settings of `%s` did not return a map", ErrConfigFile, key)
	}
	return values, nil
}

// Dump writes "<dir>/<key>.go": a gofmt-formatted file of the engine's
// package declaring a function named after the key ("var_test" is
// VarTest) that returns data as a map literal, keys sorted. After the
// file is compiled into the application, Add(key, pkg.VarTest) reads the
// settings back. Values may be nil, booleans, strings, numbers and maps
// with string keys and slices of them; anything else, and non-finite
// floats, cannot be written as a literal and is an error. The file is
// readable by its owner only.
func (g *GoConfig) Dump(_ context.Context, key string, data map[string]any) error {
	file, err := g.file.filePath(key, false)
	if err != nil {
		return err
	}
	name := goIdentifier(key)
	if name == "" || !isGoIdentifier(g.pkg) {
		return fmt.Errorf("%w: key `%s` in package `%s` does not name a Go function", ErrConfigFile, key, g.pkg)
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "package %s\n\n// %s returns the settings dumped under the key %q.\nfunc %s() map[string]any {\n\treturn ", g.pkg, name, key, name)
	if data == nil {
		data = map[string]any{}
	}
	if err := goLiteral(&b, data); err != nil {
		return fmt.Errorf("%w: dumping `%s`: %w", ErrConfigFile, file, err)
	}
	b.WriteString("\n}\n")
	src, err := format.Source(b.Bytes())
	if err != nil {
		return fmt.Errorf("%w: formatting `%s`: %w", ErrConfigFile, file, err)
	}
	if err := os.WriteFile(file, src, 0o600); err != nil {
		return fmt.Errorf("%w: %w", ErrConfigFile, err)
	}
	return nil
}

// goIdentifier turns a key into an exported Go name: "var_test" and
// "var-test" are VarTest. It returns "" when the key has no letter to
// start the name with.
func goIdentifier(key string) string {
	var b strings.Builder
	upper := true
	for _, r := range key {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			upper = true
			continue
		}
		if b.Len() == 0 && !unicode.IsLetter(r) {
			return ""
		}
		if upper {
			r = unicode.ToUpper(r)
			upper = false
		}
		b.WriteRune(r)
	}
	return b.String()
}

func isGoIdentifier(s string) bool {
	for i, r := range s {
		if !unicode.IsLetter(r) && r != '_' && (i == 0 || !unicode.IsDigit(r)) {
			return false
		}
	}
	return s != ""
}

// goLiteral writes v as a Go expression whose value, stored in an any,
// has v's type: a map or slice becomes map[string]any or []any of its
// elements, numbers other than int, float64 and string are converted.
func goLiteral(b *bytes.Buffer, v any) error {
	if v == nil {
		b.WriteString("nil")
		return nil
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Bool:
		b.WriteString(strconv.FormatBool(rv.Bool()))
	case reflect.String:
		b.WriteString(strconv.Quote(rv.String()))
	case reflect.Int:
		b.WriteString(strconv.FormatInt(rv.Int(), 10))
	case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		fmt.Fprintf(b, "%s(%d)", rv.Type().Kind(), rv.Int())
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		fmt.Fprintf(b, "%s(%d)", rv.Type().Kind(), rv.Uint())
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		if math.IsInf(f, 0) || math.IsNaN(f) {
			return fmt.Errorf("%v cannot be written as a Go literal", f)
		}
		s := strconv.FormatFloat(f, 'g', -1, rv.Type().Bits())
		if !strings.ContainsAny(s, ".e") {
			s += ".0"
		}
		if rv.Kind() == reflect.Float32 {
			s = "float32(" + s + ")"
		}
		b.WriteString(s)
	case reflect.Map:
		if rv.Type().Key().Kind() != reflect.String {
			return fmt.Errorf("a %s cannot be written as a Go literal: map keys must be strings", rv.Type())
		}
		keys := make([]string, 0, rv.Len())
		for _, k := range rv.MapKeys() {
			keys = append(keys, k.String())
		}
		sort.Strings(keys)
		b.WriteString("map[string]any{\n")
		for _, k := range keys {
			fmt.Fprintf(b, "%s: ", strconv.Quote(k))
			if err := goLiteral(b, rv.MapIndex(reflect.ValueOf(k).Convert(rv.Type().Key())).Interface()); err != nil {
				return err
			}
			b.WriteString(",\n")
		}
		b.WriteString("}")
	case reflect.Slice, reflect.Array:
		b.WriteString("[]any{\n")
		for i := range rv.Len() {
			if err := goLiteral(b, rv.Index(i).Interface()); err != nil {
				return err
			}
			b.WriteString(",\n")
		}
		b.WriteString("}")
	default:
		return fmt.Errorf("a %T cannot be written as a Go literal", v)
	}
	return nil
}
