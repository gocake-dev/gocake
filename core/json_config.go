package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// ErrConfigFile is wrapped by the errors of the file config engines: a key
// with "..", a file that does not exist or cannot be read or parsed.
var ErrConfigFile = errors.New("config file")

// ErrMissingPlugin is returned for a plugin that is not loaded.
var ErrMissingPlugin = errors.New("missing plugin")

// fileConfig is CakePHP's FileConfigTrait: where a file engine keeps the
// file of a key.
type fileConfig struct {
	dir       string
	extension string
}

// filePath returns the file of key. A key "Plugin.name" names a file of
// the config directory of a plugin of AppPlugins, loaded on first use
// (an error wrapping ErrMissingPlugin when it cannot be found). With
// checkExists the file must be a regular file (links followed); when it
// is not, the error wraps fs.ErrNotExist as well.
func (f fileConfig) filePath(key string, checkExists bool) (string, error) {
	if strings.Contains(key, "..") {
		return "", fmt.Errorf("%w: cannot load/dump configuration files with .. in them", ErrConfigFile)
	}
	dir := f.dir
	plugin, rest := PluginSplit(key, false, "")
	if plugin != "" {
		p, err := AppPlugins().Get(plugin)
		if err != nil {
			return "", err
		}
		if dir = p.ConfigPath(); dir == "" {
			return "", fmt.Errorf("%w: plugin `%s` has no config directory", ErrConfigFile, plugin)
		}
	}
	key = rest
	file := filepath.Join(dir, key+f.extension)
	if !checkExists {
		return file, nil
	}
	if info, err := os.Stat(file); err == nil && info.Mode().IsRegular() {
		return file, nil
	}
	return "", fmt.Errorf("%w: could not load configuration file: `%s`: %w", ErrConfigFile, file, fs.ErrNotExist)
}

// JSONConfig is a ConfigEngine keeping each key in a JSON file of a
// directory: key "app" is "<dir>/app.json". It ports CakePHP's JsonConfig.
type JSONConfig struct {
	file fileConfig
}

// NewJSONConfig returns a JSONConfig reading and writing the files of dir.
func NewJSONConfig(dir string) *JSONConfig {
	return &JSONConfig{file: fileConfig{dir: dir, extension: ".json"}}
}

// Read decodes the file of key. Its top level must be an object or an
// array (an array's keys are "0", "1", ...). Integers are read as int64,
// other numbers as float64, objects as map[string]any and arrays as
// []any.
func (j *JSONConfig) Read(_ context.Context, key string) (map[string]any, error) {
	file, err := j.file.filePath(key, true)
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read file content of `%s`: %w", ErrConfigFile, file, err)
	}
	v, err := decodeJSON(content)
	if err != nil {
		return nil, fmt.Errorf("%w: error parsing JSON string fetched from config file `%s.json`: %w", ErrConfigFile, key, err)
	}
	switch t := v.(type) {
	case map[string]any:
		return t, nil
	case []any:
		out := make(map[string]any, len(t))
		for i, e := range t {
			out[fmt.Sprint(i)] = e
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w: decoding JSON config file `%s.json` did not return an array", ErrConfigFile, key)
}

// decodeJSON decodes one JSON value, with PHP's json_decode numbers.
func decodeJSON(content []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(content))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("syntax error: empty input")
		}
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("syntax error: data after the top-level value")
	}
	return phpNumbers(v), nil
}

// phpNumbers replaces each json.Number in v by an int64 when it is an
// integer that fits and by a float64 otherwise.
func phpNumbers(v any) any {
	switch t := v.(type) {
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return i
		}
		f, _ := t.Float64()
		return f
	case map[string]any:
		for k, e := range t {
			t[k] = phpNumbers(e)
		}
	case []any:
		for i, e := range t {
			t[i] = phpNumbers(e)
		}
	}
	return v
}

// Dump writes data to the file of key as JSON indented by four spaces,
// keys in sorted order, "<", ">" and "&" unescaped. The file is readable
// by its owner only: configuration often holds secrets.
func (j *JSONConfig) Dump(_ context.Context, key string, data map[string]any) error {
	file, err := j.file.filePath(key, false)
	if err != nil {
		return err
	}
	if data == nil {
		data = map[string]any{}
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(data); err != nil {
		return fmt.Errorf("%w: encoding `%s`: %w", ErrConfigFile, file, err)
	}
	out := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if err := os.WriteFile(file, out, 0o600); err != nil {
		return fmt.Errorf("%w: %w", ErrConfigFile, err)
	}
	return nil
}
