package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// IniConfig is a ConfigEngine keeping each key in an INI file of a
// directory: key "app" is "<dir>/app.ini". It ports CakePHP's IniConfig.
//
// Each [section] becomes a map; a key with dots inside a section
// ("db.username = mark") becomes nested maps; the values "1", "on", "yes"
// and "true" read as true, and "", "off", "no", "false", "none" and
// "null" as false. Other values are strings: numbers are not converted.
type IniConfig struct {
	file    fileConfig
	section string
}

// NewIniConfig returns an IniConfig reading and writing the files of
// dir. With a section other than "" and "0", Read returns only that
// section of a file that has it, and the whole file otherwise.
func NewIniConfig(dir, section string) *IniConfig {
	return &IniConfig{file: fileConfig{dir: dir, extension: ".ini"}, section: section}
}

// Read parses the file of key. The syntax is PHP's parse_ini_file in its
// normal mode: ";" comments, [sections], key[] and key[name] arrays,
// double-quoted strings with \" \\ \$ escapes, single-quoted raw strings,
// and ${NAME} replaced by the environment variable NAME. PHP's constants
// and bitwise expressions are not supported: an unquoted value containing
// one of = & | ^ ~ ( ) ! is a parse error.
func (c *IniConfig) Read(_ context.Context, key string) (map[string]any, error) {
	file, err := c.file.filePath(key, true)
	if err != nil {
		return nil, err
	}
	content, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("%w: cannot read file content of `%s`: %w", ErrConfigFile, file, err)
	}
	contents, err := parseINI(string(content))
	if err != nil {
		return nil, fmt.Errorf("%w: cannot parse INI file `%s`: %w", ErrConfigFile, file, err)
	}
	if c.section != "" && c.section != "0" {
		if v, ok := contents.vals[c.section]; ok {
			section, ok := v.(*iniArray)
			if !ok {
				return nil, fmt.Errorf("%w: cannot parse INI file `%s`: `%s` is a value, not a section", ErrConfigFile, file, c.section)
			}
			values, err := parseNestedValues(section)
			if err != nil {
				return nil, fmt.Errorf("%w: cannot parse INI file `%s`: %w", ErrConfigFile, file, err)
			}
			return asMap(values), nil
		}
	}
	values := make(map[string]any, len(contents.keys))
	for _, name := range contents.keys {
		switch attribs := contents.vals[name].(type) {
		case *iniArray:
			v, err := parseNestedValues(attribs)
			if err != nil {
				return nil, fmt.Errorf("%w: cannot parse INI file `%s`: %w", ErrConfigFile, file, err)
			}
			values[name] = v
		default:
			values[name] = iniScalar(attribs)
		}
	}
	return values, nil
}

// iniScalar is IniConfig's reading of a value: "1" is true, "" false.
func iniScalar(v any) any {
	switch v {
	case "1":
		return true
	case "":
		return false
	}
	return v
}

// parseNestedValues is IniConfig::_parseNestedValues: values are read by
// iniScalar, and a key with dots is stored at that path, in file order.
// A list (key[] = ...) without dotted keys stays a []any.
func parseNestedValues(arr *iniArray) (any, error) {
	var values any = map[string]any{}
	if arr.isList() {
		list := make([]any, 0, len(arr.keys))
		for _, k := range arr.keys {
			list = append(list, iniScalar(iniToAny(arr.vals[k])))
		}
		return list, nil
	}
	for _, k := range arr.keys {
		value := iniScalar(iniToAny(arr.vals[k]))
		if strings.Contains(k, ".") {
			var err error
			if values, err = cakehash.Insert(values, k, value); err != nil {
				return nil, fmt.Errorf("key `%s`: %w", k, err)
			}
			continue
		}
		values.(map[string]any)[k] = value
	}
	return values, nil
}

// asMap returns v as the map Read returns: a list's keys are "0", "1", ...
func asMap(v any) map[string]any {
	switch t := v.(type) {
	case map[string]any:
		return t
	case []any:
		out := make(map[string]any, len(t))
		for i, e := range t {
			out[fmt.Sprint(i)] = e
		}
		return out
	}
	return map[string]any{}
}

// Dump writes data as INI in CakePHP's layout: each top-level key whose
// name does not start with "[" opens a section "[key]" followed by a
// blank line, and a map or list under it is written flattened, one
// "path.to.leaf = value" line per leaf, with null, true and false spelled
// out and other values as PHP's string cast. Values are not quoted, so
// section names, keys and values containing newlines, ';' or '"' (and ']'
// in section names or '=' in keys) are rejected with ErrConfigFile rather
// than letting a value inject sections or comments. As in CakePHP, a
// top-level value that is not a map or list is not written (only its
// section header is). Keys are written in sorted order; an empty map or
// list, which INI cannot hold, is an error. The file is readable by its
// owner only.
func (c *IniConfig) Dump(_ context.Context, key string, data map[string]any) error {
	file, err := c.file.filePath(key, false)
	if err != nil {
		return err
	}
	var result []string
	for k, value := range cakehash.Each(data) {
		isSection := !strings.HasPrefix(k, "[")
		if isSection {
			if strings.ContainsAny(k, "\n\r;\"]") {
				return fmt.Errorf("%w: dumping `%s`: section name %q contains invalid INI character", ErrConfigFile, file, k)
			}
			result = append(result, "["+k+"]")
		}
		if cakehash.IsContainer(value) {
			if result, err = iniLines(result, "", value); err != nil {
				return fmt.Errorf("%w: dumping `%s`, section `%s`: %w", ErrConfigFile, file, k, err)
			}
		}
		if isSection {
			result = append(result, "")
		}
	}
	contents := strings.TrimSpace(strings.Join(result, "\n"))
	if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
		return fmt.Errorf("%w: %w", ErrConfigFile, err)
	}
	return nil
}

// iniLines appends a "path = value" line for each leaf of value, the
// leaves in Hash's order (lists by index, maps by key).
func iniLines(lines []string, prefix string, value any) ([]string, error) {
	for k, v := range cakehash.Each(value) {
		path := prefix + k
		if strings.ContainsAny(path, "\n\r;\"=") {
			return nil, fmt.Errorf("key %q contains invalid INI character", path)
		}
		if !cakehash.IsContainer(v) {
			val := iniValue(v)
			if strings.ContainsAny(val, "\n\r;\"") {
				return nil, fmt.Errorf("value for `%s` contains invalid INI character", path)
			}
			lines = append(lines, path+" = "+val)
			continue
		}
		empty := true
		for range cakehash.Each(v) {
			empty = false
			break
		}
		if empty {
			return nil, fmt.Errorf("`%s` is an empty array, which INI cannot hold", path)
		}
		var err error
		if lines, err = iniLines(lines, path+".", v); err != nil {
			return nil, err
		}
	}
	return lines, nil
}

// iniValue is IniConfig::_value.
func iniValue(v any) string {
	switch v {
	case nil:
		return "null"
	case true:
		return "true"
	case false:
		return "false"
	}
	return cakehash.String(v)
}

// iniArray is a PHP array as parse_ini_file builds it: keys in insertion
// order, values strings or *iniArray.
type iniArray struct {
	keys []string
	vals map[string]any
	next int // the key key[] appends at
}

func newINIArray() *iniArray { return &iniArray{vals: map[string]any{}} }

func (a *iniArray) set(key string, v any) {
	if _, ok := a.vals[key]; !ok {
		a.keys = append(a.keys, key)
	}
	a.vals[key] = v
	if cakehash.IsIntKey(key) {
		var n int
		if _, err := fmt.Sscan(key, &n); err == nil && n >= a.next {
			a.next = n + 1
		}
	}
}

func (a *iniArray) appendValue(v any) { a.set(fmt.Sprint(a.next), v) }

// isList reports whether the keys are 0, 1, ... in order.
func (a *iniArray) isList() bool {
	for i, k := range a.keys {
		if k != fmt.Sprint(i) {
			return false
		}
	}
	return len(a.keys) > 0
}

// iniToAny converts the parser's values to the Go values Read returns.
func iniToAny(v any) any {
	arr, ok := v.(*iniArray)
	if !ok {
		return v
	}
	if arr.isList() {
		list := make([]any, len(arr.keys))
		for i, k := range arr.keys {
			list[i] = iniToAny(arr.vals[k])
		}
		return list
	}
	m := make(map[string]any, len(arr.keys))
	for _, k := range arr.keys {
		m[k] = iniToAny(arr.vals[k])
	}
	return m
}

// errINISyntax is wrapped by every parse error of parseINI.
var errINISyntax = errors.New("syntax error")

// iniParser is parse_ini_string($content, true, INI_SCANNER_NORMAL).
type iniParser struct {
	s    string
	pos  int
	line int
}

// parseINI parses content into its top-level entries: sections are
// *iniArray values, keys before the first section strings or *iniArray.
func parseINI(content string) (*iniArray, error) {
	p := &iniParser{s: strings.TrimPrefix(content, "\uFEFF"), line: 1}
	root := newINIArray()
	current := root
	for p.pos < len(p.s) {
		p.skipBlanks()
		if p.pos >= len(p.s) {
			break
		}
		switch p.s[p.pos] {
		case '\n', '\r':
			p.newline()
		case ';':
			p.skipComment()
		case '[':
			name, err := p.sectionName()
			if err != nil {
				return nil, err
			}
			if section, ok := root.vals[name].(*iniArray); ok {
				current = section
			} else {
				current = newINIArray()
				root.set(name, current)
			}
		default:
			if err := p.entry(current); err != nil {
				return nil, err
			}
		}
	}
	return root, nil
}

func (p *iniParser) errorf(format string, args ...any) error {
	return fmt.Errorf("%w on line %d: %s", errINISyntax, p.line, fmt.Sprintf(format, args...))
}

func (p *iniParser) skipBlanks() {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
}

// newline consumes one line ending (\n, \r\n or \r).
func (p *iniParser) newline() {
	if p.s[p.pos] == '\r' && p.pos+1 < len(p.s) && p.s[p.pos+1] == '\n' {
		p.pos++
	}
	p.pos++
	p.line++
}

func (p *iniParser) skipComment() {
	for p.pos < len(p.s) && p.s[p.pos] != '\n' && p.s[p.pos] != '\r' {
		p.pos++
	}
}

// endOfLine consumes blanks and a comment, and fails on anything else
// before the end of the line.
func (p *iniParser) endOfLine() error {
	p.skipBlanks()
	if p.pos < len(p.s) && p.s[p.pos] == ';' {
		p.skipComment()
	}
	if p.pos < len(p.s) && p.s[p.pos] != '\n' && p.s[p.pos] != '\r' {
		return p.errorf("unexpected %q", p.s[p.pos])
	}
	return nil
}

// sectionName reads "[name]" and what may follow it on the line.
func (p *iniParser) sectionName() (string, error) {
	p.pos++ // [
	name, err := p.bracketed("section")
	if err != nil {
		return "", err
	}
	if name == "" {
		return "", p.errorf("empty section name")
	}
	return name, p.endOfLine()
}

// bracketed reads up to the closing "]", a quoted name or a bare one.
func (p *iniParser) bracketed(what string) (string, error) {
	p.skipBlanks()
	var name string
	if p.pos < len(p.s) && (p.s[p.pos] == '"' || p.s[p.pos] == '\'') {
		v, err := p.quoted()
		if err != nil {
			return "", err
		}
		name = v
		p.skipBlanks()
	} else {
		start := p.pos
		for p.pos < len(p.s) && !strings.ContainsRune("]\n\r", rune(p.s[p.pos])) {
			p.pos++
		}
		name = strings.TrimRight(p.s[start:p.pos], " \t")
		if strings.ContainsAny(name, "=;&|^~(){}!\"[") {
			return "", p.errorf("invalid character in %s name %q", what, name)
		}
		var err error
		if name, err = expandEnv(name); err != nil {
			return "", p.errorf("%s", err.Error())
		}
	}
	if p.pos >= len(p.s) || p.s[p.pos] != ']' {
		return "", p.errorf("%s name is not closed by ]", what)
	}
	p.pos++
	return name, nil
}

// entry reads "key = value", "key[] = value", "key[name] = value" or a
// bare key (which PHP ignores).
func (p *iniParser) entry(arr *iniArray) error {
	start := p.pos
	for p.pos < len(p.s) && !strings.ContainsRune("=[;\n\r", rune(p.s[p.pos])) {
		p.pos++
	}
	key := strings.TrimRight(p.s[start:p.pos], " \t")
	if strings.ContainsAny(key, "\t&|^$~(){}!\"]\x00") {
		return p.errorf("invalid character in key %q", key)
	}
	if key == "" {
		return p.errorf("a value without a key")
	}
	offset, hasOffset := "", false
	if p.pos < len(p.s) && p.s[p.pos] == '[' {
		p.pos++
		var err error
		if offset, err = p.bracketed("offset"); err != nil {
			return err
		}
		hasOffset = true
		p.skipBlanks()
	}
	if p.pos >= len(p.s) || p.s[p.pos] != '=' {
		if hasOffset {
			return p.errorf("`%s[%s]` has no value", key, offset)
		}
		return p.endOfLine()
	}
	p.pos++ // =
	value, err := p.value()
	if err != nil {
		return err
	}
	if !hasOffset {
		arr.set(key, value)
		return nil
	}
	sub, ok := arr.vals[key].(*iniArray)
	if !ok {
		sub = newINIArray()
		arr.set(key, sub)
	}
	if offset == "" {
		sub.appendValue(value)
	} else {
		sub.set(offset, value)
	}
	return nil
}

// value reads the value of an entry up to the end of its line (a quoted
// string may span lines).
func (p *iniParser) value() (string, error) {
	var b strings.Builder
	segments, bare := 0, ""
	p.skipBlanks()
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		if c == '\n' || c == '\r' || c == ';' {
			break
		}
		segments++
		if c == '"' || c == '\'' {
			v, err := p.quoted()
			if err != nil {
				return "", err
			}
			b.WriteString(v)
			bare = "\x00" // a quoted value is never a keyword
			continue
		}
		start := p.pos
		for p.pos < len(p.s) && !strings.ContainsRune("\"'\n\r;", rune(p.s[p.pos])) {
			p.pos++
		}
		raw := p.s[start:p.pos]
		if p.pos >= len(p.s) || strings.ContainsRune("\n\r;", rune(p.s[p.pos])) {
			raw = strings.TrimRight(raw, " \t")
		}
		if strings.ContainsAny(raw, "=&|^~()!") {
			return "", p.errorf("unsupported expression %q (constants and operators are not supported; quote the value)", raw)
		}
		expanded, err := expandEnv(raw)
		if err != nil {
			return "", p.errorf("%s", err.Error())
		}
		b.WriteString(expanded)
		if segments == 1 {
			bare = raw
		}
	}
	if p.pos < len(p.s) && p.s[p.pos] == ';' {
		p.skipComment()
	}
	if segments == 1 && bare != "\x00" {
		switch strings.ToLower(bare) {
		case "true", "on", "yes":
			return "1", nil
		case "false", "off", "no", "none", "null":
			return "", nil
		}
	}
	return b.String(), nil
}

// quoted reads a double-quoted string (escapes \" \\ \$ and ${NAME}) or a
// single-quoted raw one, either of which may span lines.
func (p *iniParser) quoted() (string, error) {
	quote := p.s[p.pos]
	p.pos++
	var b strings.Builder
	for p.pos < len(p.s) {
		c := p.s[p.pos]
		switch {
		case c == quote:
			p.pos++
			return b.String(), nil
		case c == '\\' && quote == '"' && p.pos+1 < len(p.s) && strings.ContainsRune("\"\\$", rune(p.s[p.pos+1])):
			b.WriteByte(p.s[p.pos+1])
			p.pos += 2
			continue
		case c == '$' && quote == '"' && strings.HasPrefix(p.s[p.pos:], "${"):
			end := strings.IndexByte(p.s[p.pos:], '}')
			if end < 0 {
				return "", p.errorf("${ is not closed by }")
			}
			b.WriteString(os.Getenv(p.s[p.pos+2 : p.pos+end]))
			p.pos += end + 1
			continue
		case c == '\n':
			p.line++
		}
		b.WriteByte(c)
		p.pos++
	}
	return "", p.errorf("unterminated %c-quoted string", quote)
}

// expandEnv replaces each ${NAME} of an unquoted s by the environment
// variable NAME ("" when it is not set).
func expandEnv(s string) (string, error) {
	if !strings.Contains(s, "$") {
		return s, nil
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		switch {
		case s[i] == '$' && i+1 < len(s) && s[i+1] == '{':
			end := strings.IndexByte(s[i:], '}')
			if end < 0 {
				return "", errors.New("${ is not closed by }")
			}
			b.WriteString(os.Getenv(s[i+2 : i+end]))
			i += end
		default:
			b.WriteByte(s[i])
		}
	}
	return b.String(), nil
}
