package core

import (
	"fmt"
	"html"
	"math"
	"os"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Trailing says what PathCombine does with a trailing separator.
type Trailing int

const (
	// TrailingKeep leaves the end of the combined path as the parts give it.
	TrailingKeep Trailing = iota
	// TrailingAdd ends the path with a separator ("/" for no parts).
	TrailingAdd
	// TrailingRemove removes one trailing separator.
	TrailingRemove
)

func isSep(b byte) bool { return b == '/' || b == '\\' }

// PathCombine joins path parts with "/", never doubling a separator where
// two parts meet; "/" and "\" both count as separators. Empty parts after
// the first are skipped. Unlike filepath.Join it neither cleans the path
// nor changes the separators the parts use.
func PathCombine(trailing Trailing, parts ...string) string {
	if len(parts) == 0 {
		if trailing == TrailingAdd {
			return "/"
		}
		return ""
	}
	path := parts[0]
	for _, part := range parts[1:] {
		if part == "" {
			continue
		}
		switch {
		case path != "" && isSep(path[len(path)-1]):
			if isSep(part[0]) {
				path += part[1:]
			} else {
				path += part
			}
		case isSep(part[0]):
			path += part
		default:
			path += "/" + part
		}
	}
	switch trailing {
	case TrailingAdd:
		if path == "" || !isSep(path[len(path)-1]) {
			path += "/"
		}
	case TrailingRemove:
		if path != "" && isSep(path[len(path)-1]) {
			path = path[:len(path)-1]
		}
	}
	return path
}

// H escapes text for HTML: & < > " and ' become entities (' as &#039;),
// and each byte of an invalid UTF-8 sequence becomes U+FFFD. Entities
// already in the text are escaped again; HValue with double false keeps
// them.
func H(text string) string {
	return escapeHTML(text, true)
}

// HValue is H for values of any type, as CakePHP's h(): strings are
// escaped (keeping existing entities when double is false), []string,
// []any and maps with string keys are escaped element by element, nil,
// booleans and numbers are returned unchanged, a fmt.Stringer is escaped
// as its String(), and any other value becomes "(object)" and its type.
func HValue(v any, double bool) any {
	switch t := v.(type) {
	case nil, bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return v
	case string:
		return escapeHTML(t, double)
	case []string:
		out := make([]string, len(t))
		for i, s := range t {
			out[i] = escapeHTML(s, double)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, e := range t {
			out[i] = HValue(e, double)
		}
		return out
	case map[string]string:
		out := make(map[string]string, len(t))
		for k, s := range t {
			out[k] = escapeHTML(s, double)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, e := range t {
			out[k] = HValue(e, double)
		}
		return out
	case fmt.Stringer:
		return escapeHTML(t.String(), double)
	}
	return "(object)" + reflect.TypeOf(v).String()
}

// escapeHTML is htmlspecialchars with ENT_QUOTES | ENT_SUBSTITUTE.
func escapeHTML(s string, double bool) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		c := s[i]
		switch c {
		case '&':
			if !double {
				if n := entityLen(s[i:]); n > 0 {
					b.WriteString(s[i : i+n])
					i += n
					continue
				}
			}
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#039;")
		default:
			if c < utf8.RuneSelf {
				b.WriteByte(c)
				break
			}
			r, size := utf8.DecodeRuneInString(s[i:])
			if r == utf8.RuneError && size == 1 {
				b.WriteRune(utf8.RuneError)
			} else {
				b.WriteString(s[i : i+size])
			}
			i += size
			continue
		}
		i++
	}
	return b.String()
}

var (
	numericEntity = regexp.MustCompile(`^&#(?:[0-9]{1,8}|[xX][0-9a-fA-F]{1,7});`)
	namedEntity   = regexp.MustCompile(`^&[A-Za-z][A-Za-z0-9]{0,31};`)
)

// entityLen is the length of the character reference s starts with, or 0.
// A numeric reference must name a code point up to U+10FFFF; a named one
// must be an HTML entity (Go's html package's table, HTML5's, where PHP's
// ENT_HTML401 table is a subset).
func entityLen(s string) int {
	if m := numericEntity.FindString(s); m != "" {
		digits, base := m[2:len(m)-1], 10
		if digits[0] == 'x' || digits[0] == 'X' {
			digits, base = digits[1:], 16
		}
		if n, err := strconv.ParseUint(digits, base, 32); err == nil && n <= utf8.MaxRune {
			return len(m)
		}
		return 0
	}
	if m := namedEntity.FindString(s); m != "" && unescapesEntity(m) {
		return len(m)
	}
	return 0
}

// PluginSplit splits a "Plugin.Name" string at its first dot. Without a
// dot the plugin is the given default. With dotAppend the plugin keeps
// its dot ("Plugin.").
func PluginSplit(name string, dotAppend bool, plugin string) (string, string) {
	p, n, ok := strings.Cut(name, ".")
	if !ok {
		return plugin, name
	}
	if dotAppend {
		p += "."
	}
	return p, n
}

// NamespaceSplit splits a backslash-separated class name into its
// namespace and its short name.
func NamespaceSplit(class string) (string, string) {
	pos := strings.LastIndexByte(class, '\\')
	if pos < 0 {
		return "", class
	}
	return class[:pos], class[pos+1:]
}

// Env reads an environment variable the way CakePHP's env() reads server
// variables, deriving the CGI variables a server may not set:
//
//   - HTTPS is "1" when HTTPS is set, non-empty and not "off", or else when
//     SCRIPT_URI starts with "https://"; otherwise "" (always found).
//   - SCRIPT_NAME is SCRIPT_URL when CGI_MODE is set and SCRIPT_URL is.
//   - REMOTE_ADDR is HTTP_PC_REMOTE_ADDR when that is set and REMOTE_ADDR
//     equals SERVER_ADDR (a proxy on the same host).
//   - DOCUMENT_ROOT, when unset, is SCRIPT_FILENAME without SCRIPT_NAME
//     (and four more bytes when the name does not end in ".php").
//   - PHP_SELF, when unset, is SCRIPT_FILENAME without DOCUMENT_ROOT.
//   - CGI_MODE, when unset, is "1" when GATEWAY_INTERFACE says the program
//     runs as a CGI script, else "" (always found).
//
// The bool reports whether a value was found; EnvOr supplies a default.
func Env(key string) (string, bool) {
	if key == "HTTPS" {
		if v, ok := os.LookupEnv("HTTPS"); ok {
			return phpBool(v != "" && v != "off"), true
		}
		uri, _ := Env("SCRIPT_URI")
		return phpBool(strings.HasPrefix(uri, "https://")), true
	}
	if key == "SCRIPT_NAME" {
		if mode, _ := Env("CGI_MODE"); mode != "" {
			if _, ok := os.LookupEnv("SCRIPT_URL"); ok {
				key = "SCRIPT_URL"
			}
		}
	}
	val, ok := os.LookupEnv(key)
	if key == "REMOTE_ADDR" {
		server, serverOK := Env("SERVER_ADDR")
		if (!ok && !serverOK) || (ok && serverOK && server == val) {
			if addr, found := Env("HTTP_PC_REMOTE_ADDR"); found {
				val, ok = addr, true
			}
		}
	}
	if ok {
		return val, true
	}
	switch key {
	case "DOCUMENT_ROOT":
		name, _ := Env("SCRIPT_NAME")
		filename, _ := Env("SCRIPT_FILENAME")
		cut := len(name)
		if !strings.HasSuffix(name, ".php") {
			cut += 4
		}
		if cut >= len(filename) {
			return "", true
		}
		return filename[:len(filename)-cut], true
	case "PHP_SELF":
		root, _ := Env("DOCUMENT_ROOT")
		filename, _ := Env("SCRIPT_FILENAME")
		if root == "" {
			return filename, true
		}
		return strings.ReplaceAll(filename, root, ""), true
	case "CGI_MODE":
		return phpBool(strings.HasPrefix(os.Getenv("GATEWAY_INTERFACE"), "CGI/")), true
	}
	return "", false
}

// EnvOr is Env with a default for a variable that is not found.
func EnvOr(key, def string) string {
	if v, ok := Env(key); ok {
		return v
	}
	return def
}

// phpBool is PHP's string form of a boolean.
func phpBool(b bool) string {
	if b {
		return "1"
	}
	return ""
}

// phpTrim is PHP's trim() with its default characters.
func phpTrim(s string) string { return strings.Trim(s, " \t\n\r\x00\x0B") }

var leadingZeros = regexp.MustCompile(`^0+[^0]`)

// stripLeadingZeros removes the zeros a number string starts with, unless
// they are all it has ("0", "00").
func stripLeadingZeros(s string) string {
	if leadingZeros.MatchString(s) {
		return strings.TrimLeft(s, "0")
	}
	return s
}

var (
	validInt   = regexp.MustCompile(`^[+-]?(?:0|[1-9][0-9]*)$`)
	validFloat = regexp.MustCompile(`^[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?$`)
)

// ToString converts a scalar to its string form: strings as they are,
// integers in decimal, booleans as "1" and "0", floats in their shortest
// form without an exponent (NaN and infinities fail), and a fmt.Stringer
// as its String(). Other values fail.
func ToString(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case bool:
		if t {
			return "1", true
		}
		return "0", true
	case float64:
		return floatString(t)
	case float32:
		return floatString(float64(t))
	case fmt.Stringer:
		return t.String(), true
	}
	if i, ok := signedInt(v); ok {
		return strconv.FormatInt(i, 10), true
	}
	if u, ok := unsignedInt(v); ok {
		return strconv.FormatUint(u, 10), true
	}
	return "", false
}

// floatString is json_encode's form of a float, or fixed notation with 18
// decimals and the trailing zeros removed where json_encode would use an
// exponent.
func floatString(f float64) (string, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return "", false
	}
	e := strconv.FormatFloat(f, 'e', -1, 64)
	exp, _ := strconv.Atoi(e[strings.IndexByte(e, 'e')+1:])
	if decpt := exp + 1; decpt >= -3 && decpt <= 17 {
		return strconv.FormatFloat(f, 'f', -1, 64), true
	}
	s := strconv.FormatFloat(f, 'f', 18, 64)
	s = strings.TrimRight(s, "0")
	return strings.TrimSuffix(s, "."), true
}

// ToInt converts a value to an int64. Strings are trimmed and must be a
// decimal integer (leading zeros allowed) within range, excluding
// math.MinInt64; floats are truncated, wrapping around modulo 2^64 when
// out of range as PHP's cast does (NaN and infinities fail); booleans are
// 1 and 0. Unsigned integers above math.MaxInt64 and other values fail.
func ToInt(v any) (int64, bool) {
	switch t := v.(type) {
	case string:
		s := stripLeadingZeros(phpTrim(t))
		if !validInt.MatchString(s) {
			return 0, false
		}
		i, err := strconv.ParseInt(s, 10, 64)
		if err != nil || i == math.MinInt64 {
			return 0, false
		}
		return i, true
	case float64:
		return floatToInt(t)
	case float32:
		return floatToInt(float64(t))
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	}
	if i, ok := signedInt(v); ok {
		return i, true
	}
	if u, ok := unsignedInt(v); ok && u <= math.MaxInt64 {
		return int64(u), true
	}
	return 0, false
}

// floatToInt is PHP's (int) cast of a float on a 64-bit platform.
func floatToInt(f float64) (int64, bool) {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	const two63, two64 = 1 << 63, 1 << 64
	if f >= -two63 && f < two63 {
		return int64(f), true
	}
	m := math.Mod(math.Trunc(f), two64)
	if m < 0 {
		m += two64
	}
	if m >= two63 {
		m -= two64
	}
	return int64(m), true
}

// ToFloat converts a value to a float64. Strings are trimmed and must be
// a decimal number, optionally with a fraction and an exponent (leading
// zeros allowed; overflow and the smallest normal float fail, as in PHP);
// integers and booleans are converted. NaN, infinities and other values
// fail.
func ToFloat(v any) (float64, bool) {
	switch t := v.(type) {
	case string:
		s := stripLeadingZeros(phpTrim(t))
		if !validFloat.MatchString(s) {
			return 0, false
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || f == 0x1p-1022 {
			return 0, false
		}
		return f, true
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return 0, false
		}
		return t, true
	case float32:
		return ToFloat(float64(t))
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	}
	if i, ok := signedInt(v); ok {
		return float64(i), true
	}
	if u, ok := unsignedInt(v); ok {
		return float64(u), true
	}
	return 0, false
}

// ToBool converts "1", 1, 1.0 and true to true, and "0", 0, 0.0 and false
// to false. Every other value fails.
func ToBool(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch t {
		case "1":
			return true, true
		case "0":
			return false, true
		}
		return false, false
	case float64:
		return floatBool(t)
	case float32:
		return floatBool(float64(t))
	}
	if i, ok := signedInt(v); ok && (i == 0 || i == 1) {
		return i == 1, true
	}
	if u, ok := unsignedInt(v); ok && u <= 1 {
		return u == 1, true
	}
	return false, false
}

func floatBool(f float64) (bool, bool) {
	switch f {
	case 1:
		return true, true
	case 0:
		return false, true
	}
	return false, false
}

func signedInt(v any) (int64, bool) {
	switch t := v.(type) {
	case int:
		return int64(t), true
	case int8:
		return int64(t), true
	case int16:
		return int64(t), true
	case int32:
		return int64(t), true
	case int64:
		return t, true
	}
	return 0, false
}

func unsignedInt(v any) (uint64, bool) {
	switch t := v.(type) {
	case uint:
		return uint64(t), true
	case uint8:
		return uint64(t), true
	case uint16:
		return uint64(t), true
	case uint32:
		return uint64(t), true
	case uint64:
		return t, true
	case uintptr:
		return uint64(t), true
	}
	return 0, false
}

// unescapesEntity reports whether m ("&name;") is a whole named entity.
// html.UnescapeString also replaces a legacy entity at the start of a
// longer name ("&notit;" gives "¬it;"), which leaves at least three
// runes; a whole entity gives one or two.
func unescapesEntity(m string) bool {
	u := html.UnescapeString(m)
	return u != m && utf8.RuneCountInString(u) <= 2
}
