package phpfmt

import (
	"errors"
	"math"
	"strings"
	"testing"
)

// Formats come from users (Hash::format, Text::insert): the directives,
// padding, argument numbering and conversions must give what PHP's
// sprintf gives, and a bad format must be an error, never a panic.
func TestSprintf(t *testing.T) {
	cases := []struct {
		format string
		args   []any
		want   string
	}{
		{"%s, %s", []any{"mariano.iglesias", 2}, "mariano.iglesias, 2"},
		{"%2$s, %1$s", []any{"a", "b"}, "b, a"},
		{"%1$s: %2$d", []any{"gwoo", 25}, "gwoo: 25"},
		{"%2$d: %1$s", []any{"gwoo", "25"}, "25: gwoo"},
		{"100%%", nil, "100%"},
		{"%s|%s|%s", []any{nil, true, false}, "|1|"},
		{"%d", []any{"12abc"}, "12"},
		{"%d", []any{"abc"}, "0"},
		{"%d", []any{3.99}, "3"},
		{"%d", []any{true}, "1"},
		{"%+d %+d", []any{5, -5}, "+5 -5"},
		{"%05d", []any{-42}, "-0042"},
		{"%-6d|", []any{42}, "42    |"},
		{"%'#10d", []any{-42}, "#######-42"},
		{"%10.4f", []any{3.14159}, "    3.1416"},
		{"%.2f", []any{"1.005e2"}, "100.50"},
		{"%e", []any{12.3456}, "1.234560e+1"},
		{"%.1E", []any{0.000123}, "1.2E-4"},
		{"%u", []any{-1}, "18446744073709551615"},
		{"%b %o %x %X", []any{10, 8, 255, 255}, "1010 10 ff FF"},
		{"%c", []any{65}, "A"},
		{"%.3s", []any{"abcdef"}, "abc"},
		{"%5s|%-5s|", []any{"ab", "ab"}, "   ab|ab   |"},
		{"%s", []any{1.5}, "1.5"},
		{"%s", []any{1e25}, "1.0E+25"},
		{"%s", []any{[]any{1}}, "Array"},
		{"%.60f", []any{0.5}, "0.50000000000000000000000000000000000000000000000000000"},
	}
	for _, c := range cases {
		got, err := Sprintf(c.format, c.args...)
		if err != nil || got != c.want {
			t.Errorf("Sprintf(%q, %v) = %q, %v; want %q", c.format, c.args, got, err, c.want)
		}
	}
}

func TestSprintfErrors(t *testing.T) {
	for _, format := range []string{"%s %s", "%3$s", "%0$s", "%", "%5", "%y", "%'", "%2000000d"} {
		if _, err := Sprintf(format, "one"); !errors.Is(err, ErrFormat) {
			t.Errorf("Sprintf(%q) error = %v, want ErrFormat", format, err)
		}
	}
}

// FuzzSprintf holds that no format makes Sprintf panic.
func FuzzSprintf(f *testing.F) {
	f.Add("%1$'x-+10.3f %s %%")
	f.Fuzz(func(t *testing.T, format string) {
		_, _ = Sprintf(format, "a", 1, 2.5, nil, true)
	})
}

// FloatString writes floats as PHP's (string) does, so text columns,
// validation messages and Hash paths hold the same text as in CakePHP: 14 significant digits, exponent form outside
// 1e-4..1e15.
func TestFloatString(t *testing.T) {
	for f, want := range map[float64]string{
		2.123: "2.123", 0.1 + 0.2: "0.3", 1e14: "1.0E+14", 99999999999999: "99999999999999",
		0.0001: "0.0001", 0.00001: "1.0E-5", -1.5e-7: "-1.5E-7", 1e25: "1.0E+25",
		100: "100", -0.5: "-0.5", 1.0 / 3: "0.33333333333333", math.Inf(1): "INF",
		1e20: "1.0E+20", math.Copysign(0, -1): "-0", 0: "0", 1e15: "1.0E+15",
	} {
		if got := FloatString(f); got != want {
			t.Errorf("FloatString(%v) = %q, want %q", f, got, want)
		}
	}
}

// REV-68: Sprintf caps total output per call so repeating a wide directive
// cannot allocate gigabytes.
func TestSprintfTotalOutputCap(t *testing.T) {
	format := strings.Repeat("%1$1048576s", 1000)
	if _, err := Sprintf(format, "x"); !errors.Is(err, ErrFormat) {
		t.Fatalf("Sprintf(1000 x 1MiB) err = %v, want ErrFormat", err)
	}
}
