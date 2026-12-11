package utility_test

import (
	"testing"

	"github.com/gocake-dev/gocake/utility"
)

// Cookies, query strings and redirect targets must be coded byte for byte
// as PHP codes them, or a value written by one side is misread by the
// other: "+" and "~" are where Go's net/url and PHP disagree.
func TestPHPURLCoding(t *testing.T) {
	const s = "a b+c~d/é%"
	if got, want := utility.URLEncode(s), "a+b%2Bc%7Ed%2F%C3%A9%25"; got != want {
		t.Errorf("URLEncode = %q, want %q", got, want)
	}
	if got, want := utility.RawURLEncode(s), "a%20b%2Bc~d%2F%C3%A9%25"; got != want {
		t.Errorf("RawURLEncode = %q, want %q", got, want)
	}
	for _, tc := range []struct{ in, url, raw string }{
		{"a+b%20c", "a b c", "a+b c"},
		{"100%", "100%", "100%"},
		{"%zz%4", "%zz%4", "%zz%4"},
		{"%2b%2B", "++", "++"},
		{"", "", ""},
	} {
		if got := utility.URLDecode(tc.in); got != tc.url {
			t.Errorf("URLDecode(%q) = %q, want %q", tc.in, got, tc.url)
		}
		if got := utility.RawURLDecode(tc.in); got != tc.raw {
			t.Errorf("RawURLDecode(%q) = %q, want %q", tc.in, got, tc.raw)
		}
	}
	if got := utility.RawURLDecode(utility.RawURLEncode(s)); got != s {
		t.Errorf("raw round trip = %q", got)
	}
	if got := utility.URLDecode(utility.URLEncode(s)); got != s {
		t.Errorf("round trip = %q", got)
	}
}
