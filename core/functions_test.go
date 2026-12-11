package core

import (
	"math"
	"os"
	"reflect"
	"strings"
	"testing"
)

// Ports: Core/FunctionsTest::testPathCombine
// Paths built from configuration pieces must not double or lose
// separators, whichever kind each piece uses.
func TestPathCombine(t *testing.T) {
	cases := []struct {
		trailing Trailing
		parts    []string
		want     string
	}{
		{TrailingKeep, nil, ""},
		{TrailingKeep, []string{""}, ""},
		{TrailingKeep, []string{"", ""}, ""},
		{TrailingKeep, []string{"/", "/"}, "/"},
		{TrailingKeep, []string{"path", "to", "file"}, "path/to/file"},
		{TrailingKeep, []string{"path/", "to", "file"}, "path/to/file"},
		{TrailingKeep, []string{"path", "to/", "file"}, "path/to/file"},
		{TrailingKeep, []string{"path/", "to/", "file"}, "path/to/file"},
		{TrailingKeep, []string{"path/", "/to/", "file"}, "path/to/file"},
		{TrailingKeep, []string{"/", "path", "to", "file"}, "/path/to/file"},
		{TrailingKeep, []string{"/", "/path", "to", "file"}, "/path/to/file"},
		{TrailingKeep, []string{"/path", "to", "file/"}, "/path/to/file/"},
		{TrailingKeep, []string{"/path", "to", "file", "/"}, "/path/to/file/"},
		{TrailingKeep, []string{"/path", "to", "file/", "/"}, "/path/to/file/"},
		{TrailingAdd, nil, "/"},
		{TrailingAdd, []string{""}, "/"},
		{TrailingAdd, []string{"/"}, "/"},
		{TrailingAdd, []string{"/path", "to", "file/"}, "/path/to/file/"},
		{TrailingAdd, []string{"/path", "to", "file/", "/"}, "/path/to/file/"},
		{TrailingRemove, []string{""}, ""},
		{TrailingRemove, []string{"/"}, ""},
		{TrailingRemove, []string{"/path", "to", "file/"}, "/path/to/file"},
		{TrailingRemove, []string{"/path", "to", "file/", "/"}, "/path/to/file"},
		{TrailingKeep, []string{"/", `\path`, "to", `\file`}, `/path/to\file`},
		{TrailingAdd, []string{"/", "path", `\to\`, "file"}, `/path\to\file/`},
		{TrailingAdd, []string{"/", "path", `\to\`, "file", `\`}, `/path\to\file\`},
		{TrailingRemove, []string{"/", "path", `\to\`, "file"}, `/path\to\file`},
		{TrailingRemove, []string{"/", "path", `\to\`, "file", `\`}, `/path\to\file`},
		// An empty first part followed by others: nothing to look back at.
		{TrailingKeep, []string{"", "a"}, "/a"},
	}
	for _, tc := range cases {
		if got := PathCombine(tc.trailing, tc.parts...); got != tc.want {
			t.Errorf("PathCombine(%d, %q) = %q, want %q", tc.trailing, tc.parts, got, tc.want)
		}
	}
}

// Ports: Core/FunctionsTest::testEnv, Core/FunctionsGlobalTest::testEnv
// Settings read from the environment keep an empty or "0" value instead
// of falling back to the default, and derived CGI variables never fail.
func TestEnv(t *testing.T) {
	for _, k := range []string{"DOES_NOT_EXIST", "SCRIPT_NAME", "SCRIPT_FILENAME", "DOCUMENT_ROOT", "PHP_SELF"} {
		unsetEnv(t, k)
	}
	if v, ok := Env("DOES_NOT_EXIST"); ok || v != "" {
		t.Errorf("unset: %q, %v", v, ok)
	}
	if got := EnvOr("DOES_NOT_EXIST", "default"); got != "default" {
		t.Errorf("default: %q", got)
	}
	for key, val := range map[string]string{"DOES_EXIST": "some value", "EMPTY_VALUE": "", "ZERO": "0"} {
		t.Setenv(key, val)
		if got, ok := Env(key); !ok || got != val {
			t.Errorf("Env(%s) = %q, %v", key, got, ok)
		}
		if got := EnvOr(key, "default"); got != val {
			t.Errorf("EnvOr(%s) = %q", key, got)
		}
	}
	if got, ok := Env("DOCUMENT_ROOT"); !ok || got != "" {
		t.Errorf("DOCUMENT_ROOT = %q, %v", got, ok)
	}
	t.Setenv("SCRIPT_NAME", "/index.php")
	t.Setenv("SCRIPT_FILENAME", "/srv/app/webroot/index.php")
	if got := EnvOr("DOCUMENT_ROOT", "x"); got != "/srv/app/webroot" {
		t.Errorf("derived DOCUMENT_ROOT = %q", got)
	}
	if got := EnvOr("PHP_SELF", "x"); got != "/index.php" {
		t.Errorf("derived PHP_SELF = %q", got)
	}
}

// Ports: Core/FunctionsTest::testEnv2, Core/FunctionsGlobalTest::testEnv2
// HTTPS decides secure cookies and redirects behind CGI servers, so every
// way a server reports it must be read the same.
func TestEnvServerVariables(t *testing.T) {
	for _, k := range []string{"SCRIPT_NAME", "CGI_MODE", "SCRIPT_URL", "HTTPS", "SCRIPT_URI", "TEST_ME", "GATEWAY_INTERFACE",
		"REMOTE_ADDR", "SERVER_ADDR", "HTTP_PC_REMOTE_ADDR"} {
		unsetEnv(t, k)
	}
	t.Setenv("SCRIPT_NAME", "/a/test/test.php")
	if got := EnvOr("SCRIPT_NAME", ""); got != "/a/test/test.php" {
		t.Errorf("SCRIPT_NAME = %q", got)
	}
	unsetEnv(t, "SCRIPT_NAME")
	t.Setenv("CGI_MODE", "BINARY")
	t.Setenv("SCRIPT_URL", "/a/test/test.php")
	if got := EnvOr("SCRIPT_NAME", ""); got != "/a/test/test.php" {
		t.Errorf("SCRIPT_NAME in CGI mode = %q", got)
	}
	unsetEnv(t, "CGI_MODE")
	unsetEnv(t, "SCRIPT_URL")

	https := func() bool {
		v, ok := Env("HTTPS")
		if !ok {
			t.Fatal("HTTPS not found")
		}
		return v == "1"
	}
	if https() {
		t.Error("HTTPS true with nothing set")
	}
	for val, want := range map[string]bool{"on": true, "1": true, "I am not empty": true, "off": false, "": false} {
		t.Setenv("HTTPS", val)
		if got := https(); got != want {
			t.Errorf("HTTPS=%q: %v", val, got)
		}
	}
	unsetEnv(t, "HTTPS")
	t.Setenv("SCRIPT_URI", "https://domain.test/a/test.php")
	if !https() {
		t.Error("https SCRIPT_URI")
	}
	t.Setenv("SCRIPT_URI", "http://domain.test/a/test.php")
	if https() {
		t.Error("http SCRIPT_URI")
	}

	if _, ok := Env("TEST_ME"); ok {
		t.Error("TEST_ME found")
	}
	t.Setenv("TEST_ME", "a")
	if got := EnvOr("TEST_ME", ""); got != "a" {
		t.Errorf("TEST_ME = %q", got)
	}

	if got := EnvOr("CGI_MODE", "x"); got != "" {
		t.Errorf("CGI_MODE outside CGI = %q", got)
	}
	t.Setenv("GATEWAY_INTERFACE", "CGI/1.1")
	if got := EnvOr("CGI_MODE", ""); got != "1" {
		t.Errorf("CGI_MODE under CGI = %q", got)
	}

	t.Setenv("REMOTE_ADDR", "127.0.0.1")
	t.Setenv("SERVER_ADDR", "127.0.0.1")
	t.Setenv("HTTP_PC_REMOTE_ADDR", "203.0.113.9")
	if got := EnvOr("REMOTE_ADDR", ""); got != "203.0.113.9" {
		t.Errorf("proxied REMOTE_ADDR = %q", got)
	}
	t.Setenv("SERVER_ADDR", "10.0.0.1")
	if got := EnvOr("REMOTE_ADDR", ""); got != "127.0.0.1" {
		t.Errorf("REMOTE_ADDR = %q", got)
	}
}

// unsetEnv removes key for the rest of the test, restoring it afterwards.
func unsetEnv(t *testing.T, key string) {
	t.Helper()
	t.Setenv(key, "")
	if err := os.Unsetenv(key); err != nil {
		t.Fatal(err)
	}
}

type stringer string

func (s stringer) String() string { return string(s) }

type plain struct{}

// Ports: Core/FunctionsTest::testH, Core/FunctionsGlobalTest::testH
// h() is the escaping templates rely on; values that are not text pass
// through so that it can be applied to anything a template prints.
func TestHValue(t *testing.T) {
	cases := []struct{ in, want any }{
		{"i am clean", "i am clean"},
		{`i "need" escaping`, "i &quot;need&quot; escaping"},
		{nil, nil},
		{1, 1},
		{1.1, 1.1},
		{plain{}, "(object)core.plain"},
		{stringer(""), ""},
		{[]string{"clean", `"clean-me`}, []string{"clean", "&quot;clean-me"}},
		{[]any{"clean", `"clean-me`, 3}, []any{"clean", "&quot;clean-me", 3}},
	}
	for _, tc := range cases {
		if got := HValue(tc.in, true); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("HValue(%#v) = %#v, want %#v", tc.in, got, tc.want)
		}
	}
}

// Ports: Core/FunctionsTest::testH2, Core/FunctionsGlobalTest::testH2
// Escaping must be complete (quotes included), survive invalid UTF-8, and
// optionally leave entities a text already contains alone.
func TestH(t *testing.T) {
	if got := H("<foo>"); got != "&lt;foo&gt;" {
		t.Errorf("H = %q", got)
	}
	if got := H(`'it's'`); got != "&#039;it&#039;s&#039;" {
		t.Errorf("single quotes = %q", got)
	}
	if got := HValue([]string{"this & that", "<p>Which one</p>"}, true); !reflect.DeepEqual(got, []string{"this &amp; that", "&lt;p&gt;Which one&lt;/p&gt;"}) {
		t.Errorf("slice = %#v", got)
	}
	if got := H("<foo> & &nbsp;"); got != "&lt;foo&gt; &amp; &amp;nbsp;" {
		t.Errorf("double = %q", got)
	}
	if got := HValue("<foo> & &nbsp;", false); got != "&lt;foo&gt; &amp; &nbsp;" {
		t.Errorf("single = %q", got)
	}
	if got := H("An invalid\x80string"); !strings.Contains(got, "string") || got != "An invalid�string" {
		t.Errorf("invalid UTF-8 = %q", got)
	}
	if got := HValue([]string{"<foo>", "&nbsp;"}, true); !reflect.DeepEqual(got, []string{"&lt;foo&gt;", "&amp;nbsp;"}) {
		t.Errorf("slice double = %#v", got)
	}
	if got := HValue([]string{"<foo>", "&nbsp;"}, false); !reflect.DeepEqual(got, []string{"&lt;foo&gt;", "&nbsp;"}) {
		t.Errorf("slice single = %#v", got)
	}
	if got := HValue(map[string]string{"f": "<foo>", "n": "&nbsp;"}, false); !reflect.DeepEqual(got, map[string]string{"f": "&lt;foo&gt;", "n": "&nbsp;"}) {
		t.Errorf("map single = %#v", got)
	}
	got := HValue(map[string]any{"invalid": "\x99An invalid\x80string", "good": "Good string", "foo": false, "bar": true}, true).(map[string]any)
	if !strings.Contains(got["invalid"].(string), "An invalid") || got["good"] != "Good string" || got["foo"] != false || got["bar"] != true {
		t.Errorf("map = %#v", got)
	}
	if got := HValue(false, true); got != false {
		t.Errorf("false = %#v", got)
	}
	if got := HValue(plain{}, true); got != "(object)core.plain" {
		t.Errorf("object = %#v", got)
	}
	if got := HValue(stringer("Body content"), true); got != "Body content" {
		t.Errorf("stringer = %#v", got)
	}
	// Only real entities are kept when not double-encoding.
	for in, want := range map[string]string{
		"&#169; &#xA9; &copy;": "&#169; &#xA9; &copy;",
		"&#99999999;":          "&amp;#99999999;",
		"&notanentity;":        "&amp;notanentity;",
		"&nbsp":                "&amp;nbsp",
	} {
		if got := HValue(in, false); got != want {
			t.Errorf("HValue(%q, false) = %q, want %q", in, got, want)
		}
	}
}

// Ports: Core/FunctionsTest::testPluginSplit, Core/FunctionsGlobalTest::testPluginSplit
// "Plugin.Name" strings name templates, tables and cells; only the first
// dot separates the plugin.
func TestPluginSplit(t *testing.T) {
	cases := []struct {
		name, plugin string
		dot          bool
		wantP, wantN string
	}{
		{"Something.else", "", false, "Something", "else"},
		{"Something.else.more.dots", "", false, "Something", "else.more.dots"},
		{"Somethingelse", "", false, "", "Somethingelse"},
		{"Something.else", "", true, "Something.", "else"},
		{"Something.else.more.dots", "", true, "Something.", "else.more.dots"},
		{"Post", "Blog", false, "Blog", "Post"},
		{"Blog.Post", "Ultimate", false, "Blog", "Post"},
	}
	for _, tc := range cases {
		p, n := PluginSplit(tc.name, tc.dot, tc.plugin)
		if p != tc.wantP || n != tc.wantN {
			t.Errorf("PluginSplit(%q, %v, %q) = %q, %q", tc.name, tc.dot, tc.plugin, p, n)
		}
	}
}

// Ports: Core/FunctionsTest::testNamespaceSplit, Core/FunctionsGlobalTest::testNamespaceSplit
// Splits the registry names ClassNames works with.
func TestNamespaceSplit(t *testing.T) {
	cases := map[string][2]string{
		"Something":           {"", "Something"},
		`\Something`:          {"", "Something"},
		`Cake\Something`:      {"Cake", "Something"},
		`Cake\Test\Something`: {`Cake\Test`, "Something"},
	}
	for in, want := range cases {
		ns, name := NamespaceSplit(in)
		if ns != want[0] || name != want[1] {
			t.Errorf("NamespaceSplit(%q) = %q, %q", in, ns, name)
		}
	}
}

// Ports: Core/FunctionsTest::testToString
// Request data and settings arrive as any; converting them must give the
// same text PHP's helpers give, and refuse what has no string form.
func TestToString(t *testing.T) {
	ok := []struct {
		in   any
		want string
	}{
		{"", ""}, {" ", " "}, {"-", "-"}, {"0", "0"}, {"55", "55"}, {"5x", "5x"},
		{55, "55"}, {-5, "-5"},
		{9223372036854775808.0, "9223372036854775808"},
		{int64(math.MaxInt64), "9223372036854775807"},
		{int64(math.MaxInt64 - 1), "9223372036854775806"},
		{int64(math.MinInt64 + 1), "-9223372036854775807"},
		{int64(math.MinInt64), "-9223372036854775808"},
		{-9223372036854775809.0, "-9223372036854775808"},
		{0.0, "0"}, {5.5, "5.5"}, {5.0, "5"}, {-5.5, "-5.5"}, {-5.0, "-5"},
		{0.000000000003, "0.000000000003"},
		{64321.0000003, "64321.0000003"},
		{-9223372036778.2233, "-9223372036778.223"},
		{true, "1"}, {false, "0"},
		{stringer("stringable"), "stringable"},
		{uint64(math.MaxUint64), "18446744073709551615"},
		// json_encode would use an exponent; trailing zeros only go.
		{1e20, "100000000000000000000"},
	}
	for _, tc := range ok {
		if got, found := ToString(tc.in); !found || got != tc.want {
			t.Errorf("ToString(%#v) = %q, %v; want %q", tc.in, got, found, tc.want)
		}
	}
	for _, in := range []any{math.NaN(), math.Inf(1), math.Inf(-1), nil, []any{}, []int{5}, []string{"5"}, plain{}} {
		if got, found := ToString(in); found {
			t.Errorf("ToString(%#v) = %q, want failure", in, got)
		}
	}
}

// Ports: Core/FunctionsTest::testToInt, Core/FunctionsTest::testToIntWithWarning
// Identifiers from URLs and forms go through ToInt: only whole decimal
// numbers in range are accepted, and floats convert as PHP casts them.
func TestToInt(t *testing.T) {
	ok := []struct {
		in   any
		want int64
	}{
		{"0123", 123}, {"0", 0}, {"55", 55}, {" 55", 55}, {"55 ", 55}, {"00055", 55}, {" 00055", 55},
		{"00055 ", 55}, {"-5", -5},
		{"9223372036854775807", math.MaxInt64}, {"9223372036854775806", math.MaxInt64 - 1},
		{"-9223372036854775807", math.MinInt64 + 1},
		{55, 55}, {-5, -5}, {int64(math.MaxInt64), math.MaxInt64}, {int64(math.MinInt64 + 1), math.MinInt64 + 1},
		{int64(math.MinInt64), math.MinInt64},
		{-9223372036854775808.0, math.MinInt64}, {-9223372036854775809.0, math.MinInt64},
		{0.0, 0}, {5.5, 5}, {5.0, 5}, {-5.5, -5}, {-5.0, -5},
		{-9223372036854775807.0, math.MinInt64},
		{9007199254740994.0, 9007199254740994}, {9007199254740993.0, 9007199254740992},
		{9007199254740992.0, 9007199254740992}, {9007199254740991.0, 9007199254740991},
		{9007199254740990.0, 9007199254740990}, {-9007199254740990.0, -9007199254740990},
		{-9007199254740991.0, -9007199254740991}, {-9007199254740992.0, -9007199254740992},
		{-9007199254740993.0, -9007199254740992}, {-9007199254740994.0, -9007199254740994},
		{true, 1}, {false, 0},
		// testToIntWithWarning: out-of-range floats wrap around.
		{9223372036854775807.0, math.MinInt64}, {9223372036854775808.0, math.MinInt64},
		{9223372036854775806.0, math.MinInt64},
		{18446744073709551616.0, 0}, {-18446744073709551616.0 - 4096, -4096},
	}
	for _, tc := range ok {
		if got, found := ToInt(tc.in); !found || got != tc.want {
			t.Errorf("ToInt(%#v) = %d, %v; want %d", tc.in, got, found, tc.want)
		}
	}
	fail := []any{"", " ", "null", "-", "čťž", "0x539", "0b10100111001", "1.2e+2", "1.2E+2", "0o123", "1_234_567",
		"5.0", "-5.0", "5.1", "5,0", "0005.0", "0005.1", "0005,0", "5 €", "9223372036854775808",
		"-9223372036854775808", "-9223372036854775809", "f", "5 5", "5x", "x4", "5.1.0",
		math.NaN(), math.Inf(1), math.Inf(-1), nil, []any{}, []int{5}, []string{"5"}, plain{},
		uint64(math.MaxUint64)}
	for _, in := range fail {
		if got, found := ToInt(in); found {
			t.Errorf("ToInt(%#v) = %d, want failure", in, got)
		}
	}
}

// Ports: Core/FunctionsTest::testToFloat
// Decimal input with fractions and exponents is accepted; hexadecimal,
// octal, binary, separators and localised commas are not.
func TestToFloat(t *testing.T) {
	ok := []struct {
		in   any
		want float64
	}{
		{"1.2e+2", 120}, {"1.2E+2", 120}, {"0123", 123}, {"0", 0}, {"55", 55}, {" 55", 55}, {"55 ", 55},
		{"00055", 55}, {" 00055", 55}, {"00055 ", 55}, {"-5", -5}, {"5.0", 5}, {"-5.0", -5}, {"5.1", 5.1},
		{"0005.0", 5}, {"0005.1", 5.1},
		{"9223372036854775808", math.MaxInt64}, {"9223372036854775807", math.MaxInt64},
		{"9223372036854775806", math.MaxInt64 - 1}, {"-9223372036854775807", math.MinInt64 + 1},
		{"-9223372036854775808", math.MinInt64}, {"-9223372036854775809", math.MinInt64},
		{55, 55}, {-5, -5}, {int64(math.MaxInt64), math.MaxInt64}, {int64(math.MinInt64), math.MinInt64},
		{0.0, 0}, {5.5, 5.5}, {5.0, 5}, {-5.5, -5.5}, {-5.0, -5},
		{9223372036854775808.0, math.MaxInt64}, {-9223372036854775809.0, math.MinInt64},
		{9007199254740993.0, 9007199254740992}, {-9007199254740993.0, -9007199254740992},
		{true, 1}, {false, 0},
	}
	for _, tc := range ok {
		if got, found := ToFloat(tc.in); !found || got != tc.want {
			t.Errorf("ToFloat(%#v) = %v, %v; want %v", tc.in, got, found, tc.want)
		}
	}
	fail := []any{"", " ", "null", "-", "čťž", "0x539", "0b10100111001", "0o123", "1_234_567", "5,0", "0005,0",
		"5 €", "f", "5 5", "5x", "x4", "5.1.0", "1e999", "2.2250738585072014e-308",
		math.NaN(), math.Inf(1), math.Inf(-1), nil, []any{}, []int{5}, []string{"5"}, plain{}}
	for _, in := range fail {
		if got, found := ToFloat(in); found {
			t.Errorf("ToFloat(%#v) = %v, want failure", in, got)
		}
	}
}

// Ports: Core/FunctionsTest::testToBool
// Only the exact forms of one and zero are booleans; "true", "00" and
// other numbers are not guessed at.
func TestToBool(t *testing.T) {
	ok := []struct {
		in   any
		want bool
	}{
		{"0", false}, {"1", true}, {0, false}, {1, true}, {0.0, false}, {1.0, true}, {true, true}, {false, false},
		{uint8(1), true}, {int64(0), false},
	}
	for _, tc := range ok {
		if got, found := ToBool(tc.in); !found || got != tc.want {
			t.Errorf("ToBool(%#v) = %v, %v; want %v", tc.in, got, found, tc.want)
		}
	}
	fail := []any{"", " ", "abc", "00", "false", "11", "true", -1, 55, -5, 5.5, 5.0,
		math.NaN(), math.Inf(1), math.Inf(-1), nil, []any{}, []int{5}, []string{"5"}, plain{}}
	for _, in := range fail {
		if got, found := ToBool(in); found {
			t.Errorf("ToBool(%#v) = %v, want failure", in, got)
		}
	}
}
