package validation

import (
	"regexp"
	"testing"
)

// A custom rule may match a whole word of digits without accepting a decimal fraction.
// Ports: Validation/ValidationTest::testCustom, Validation/ValidationTest::testCustomAsArray
func TestCustom(t *testing.T) {
	// RE2 expresses the PHP lookarounds by consuming the surrounding whitespace.
	digits := regexp.MustCompile(`(^|[[:space:]])[0-9]+([[:space:]]|$)`)
	anyText := regexp.MustCompile(`.*`)
	for _, tc := range []struct {
		value   any
		pattern *regexp.Regexp
		want    bool
	}{
		{"12345", digits, true}, {"Text", digits, false}, {"123.45", digits, false},
		{1, anyText, true}, {"1", regexp.MustCompile(`^[0-9A-Za-z[:space:]&]*$`), true},
		{[]string{"input is not string"}, anyText, false}, {"missing regex", nil, false},
	} {
		if got := Custom(tc.value, tc.pattern); got != tc.want {
			t.Errorf("Custom(%#v, %v) = %v, want %v", tc.value, tc.pattern, got, tc.want)
		}
	}
}
