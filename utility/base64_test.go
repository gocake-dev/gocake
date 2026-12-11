package utility_test

import (
	"testing"

	"github.com/gocake-dev/gocake/utility"
)

// CSRF tokens and encrypted cookies are decoded as PHP's strict
// base64_decode decodes them, so what CakePHP accepts is accepted here:
// padding may be left out and white space is skipped, but bad padding,
// data after padding and foreign characters fail.
func TestBase64DecodeIsPHPStrict(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want string
		ok   bool
	}{
		{"Zm9v", "foo", true},
		{"Zm9vYg", "foob", true},
		{"Zm9vYg==", "foob", true},
		{"Zm9v\nYg= =", "foob", true},
		{"", "", true},
		{"Zm9vYg=", "", false},
		{"Zm9vY", "", false},
		{"Zm9v===", "", false},
		{"Zg==Zg==", "", false},
		{"Zm9v!", "", false},
		{"Zm9v-_", "", false},
	} {
		got, ok := utility.Base64Decode(tc.in)
		if ok != tc.ok || string(got) != tc.want {
			t.Errorf("Base64Decode(%q) = %q, %v; want %q, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
}
