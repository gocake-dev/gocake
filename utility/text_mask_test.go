package utility

import (
	"errors"
	"regexp"
	"testing"
)

func res(patterns ...string) []*regexp.Regexp {
	out := make([]*regexp.Regexp, len(patterns))
	for i, p := range patterns {
		out[i] = regexp.MustCompile(p)
	}
	return out
}

// Ports: Utility/TextTest::testMask
// Masking hides card numbers and API keys in logs and pages; positions
// count characters, so multi-byte text and mask characters work.
func TestMask(t *testing.T) {
	cases := []struct {
		s              string
		offset, length int
		mask, want     string
	}{
		{"a", 0, MaskToEnd, "*", "*"},
		{"4111111111111234", 0, 12, "*", "************1234"},
		{"Hello World", 2, 4, "*", "He****World"},
		{"sk_live_abc123", 8, MaskToEnd, "*", "sk_live_******"},
		{"secret", 0, MaskToEnd, "x", "xxxxxx"},
		{"sk_live_abc123xyz", -5, MaskToEnd, "*", "sk_live_abc1*****"},
		{"taylor@example.com", -13, 4, "*", "taylo****ample.com"},
		{"ilovecakephp", -99, MaskToEnd, "*", "************"},
		{"ilovecakephp", -99, 3, "*", "***vecakephp"},
		{"hello", 5, MaskToEnd, "*", "hello"},
		{"hello", 999, MaskToEnd, "*", "hello"},
		{"hello", 3, 100, "*", "hel**"},
		{"hello", 2, 0, "*", "hello"},
		{"", 0, MaskToEnd, "*", ""},
		{"こんにちは", 1, 3, "*", "こ***は"},
		{"こんにちは", 0, MaskToEnd, "x", "xxxxx"},
		{"こんにちは", -2, MaskToEnd, "*", "こんに**"},
		{"hello", 1, 3, "ক", "hকককo"},
	}
	for _, c := range cases {
		if got, err := Mask(c.s, c.offset, c.length, c.mask); err != nil || got != c.want {
			t.Errorf("Mask(%q, %d, %d, %q) = %q, %v; want %q", c.s, c.offset, c.length, c.mask, got, err, c.want)
		}
	}
}

// Ports: Utility/TextTest::testMaskThrowsOnInvalidMaskCharacter, Utility/TextTest::testMaskValueThrowsOnInvalidMaskCharacter, Utility/TextTest::testMaskRegexThrowsOnInvalidMaskCharacter
// A mask of zero or several characters would change the text's length, so
// it is refused.
func TestMaskRefusesBadMaskCharacter(t *testing.T) {
	for _, mask := range []string{"", "**"} {
		if _, err := Mask("ilovecakephp", 0, 3, mask); !errors.Is(err, ErrMaskCharacter) {
			t.Errorf("Mask with %q: err %v", mask, err)
		}
		if _, err := MaskValue("hello", []string{"he"}, mask); !errors.Is(err, ErrMaskCharacter) {
			t.Errorf("MaskValue with %q: err %v", mask, err)
		}
		if _, err := MaskRegex("hello", res(`\w+`), mask); !errors.Is(err, ErrMaskCharacter) {
			t.Errorf("MaskRegex with %q: err %v", mask, err)
		}
	}
}

// Ports: Utility/TextTest::testMaskValue
// Needles are literal text (regular-expression characters in them mean
// themselves), and where two overlap the first listed wins.
func TestMaskValue(t *testing.T) {
	cases := []struct {
		s          string
		needles    []string
		mask, want string
	}{
		{"hello world", []string{"world"}, "*", "hello *****"},
		{"hello world hello", []string{"hello"}, "*", "***** world *****"},
		{"hello world", []string{"world", "hell"}, "*", "****o *****"},
		{"hello world", []string{"hel", "hello"}, "*", "***lo world"},
		{"hello world", []string{"hello", "hel"}, "*", "***** world"},
		{"hello world", []string{"foo"}, "*", "hello world"},
		{"hello world", []string{""}, "*", "hello world"},
		{"hello world", nil, "*", "hello world"},
		{"", []string{"hello"}, "*", ""},
		{"a.c a*c a+c", []string{"a.c", "a*c"}, "#", "### ### a+c"},
		{"私は ケーキphp が大好きです", []string{"ケーキ"}, "!", "私は !!!php が大好きです"},
		{"私は ケーキphp が大好きです", []string{"ケーキ"}, "ক", "私は কককphp が大好きです"},
	}
	for _, c := range cases {
		if got, err := MaskValue(c.s, c.needles, c.mask); err != nil || got != c.want {
			t.Errorf("MaskValue(%q, %q) = %q, %v; want %q", c.s, c.needles, got, err, c.want)
		}
	}
}

// Ports: Utility/TextTest::testMaskRegex
// Each pattern is applied in turn over the whole text; every character of a
// match becomes one mask character.
func TestMaskRegex(t *testing.T) {
	cases := []struct {
		s          string
		patterns   []*regexp.Regexp
		mask, want string
	}{
		{"", res(`\d+`), "*", ""},
		{"hello", nil, "*", "hello"},
		{"hello", res(``), "*", "hello"},
		{"hello world", res(`\d+`), "*", "hello world"},
		{"my pin is 1234", res(`\d+`), "*", "my pin is ****"},
		{"a1 b22 c333", res(`\d+`), "*", "a* b** c***"},
		{"foo bar", res(`\b\w+\b`), "*", "*** ***"},
		{"hello 123 world", res(`\d+`, `[a-z]+`), "*", "***** *** *****"},
		{"token: abc123", res(`[a-z0-9]+`), "x", "xxxxx: xxxxxx"},
		{"私は123です", res(`\d+`), "x", "私はxxxです"},
		{"secret123", res(`\d+`), "ক", "secretককক"},
	}
	for _, c := range cases {
		if got, err := MaskRegex(c.s, c.patterns, c.mask); err != nil || got != c.want {
			t.Errorf("MaskRegex(%q, %v) = %q, %v; want %q", c.s, c.patterns, got, err, c.want)
		}
	}
}

// Ports: Utility/TextTest::testMaskPartialRegex
// Leaving the ends of a match visible lets a user recognise a card number
// by its last four digits without exposing the rest.
func TestMaskPartialRegex(t *testing.T) {
	cases := []struct {
		s                 string
		patterns          []*regexp.Regexp
		leading, trailing int
		mask, want        string
	}{
		{"", res(`\d+`), 0, 0, "*", ""},
		{"secret", nil, 0, 0, "*", "secret"},
		{"secret", res(``), 0, 0, "*", "secret"},
		{"pin: 1234", res(`\d+`), 0, 0, "*", "pin: ****"},
		{"card: 4242424242424242", res(`\d{16}`), 2, 0, "*", "card: 42**************"},
		{"card: 4242424242424242", res(`\d{16}`), 0, 4, "*", "card: ************4242"},
		{"Secret Codeword", res(`\b\w+\b`), 1, 1, "*", "S****t C******d"},
		{"ab", res(`\w+`), 1, 1, "*", "ab"},
		{"a", res(`\w+`), 1, 1, "*", "a"},
		{"hello world", res(`\b\w+\b`), 2, 1, "*", "he**o wo**d"},
		{"hello", res(`\b\w+\b`), 1, 0, "*", "h****"},
		{"abc 123", res(`[a-z]+`, `\d+`), 1, 1, "*", "a*c 1*3"},
		{"secret", res(`\w+`), 2, 1, "-", "se---t"},
		{"こんにちは", res(`.+`), 1, 1, "*", "こ***は"},
	}
	for _, c := range cases {
		got, err := MaskPartialRegex(c.s, c.patterns, c.leading, c.trailing, c.mask)
		if err != nil || got != c.want {
			t.Errorf("MaskPartialRegex(%q, %v, %d, %d) = %q, %v; want %q", c.s, c.patterns, c.leading, c.trailing, got, err, c.want)
		}
	}
}

// Ports: Utility/TextTest::testMaskPartialRegexThrowsOnInvalidInput
func TestMaskPartialRegexRefusesBadInput(t *testing.T) {
	cases := []struct {
		leading, trailing int
		mask              string
		want              error
	}{
		{0, 0, "", ErrMaskCharacter},
		{0, 0, "**", ErrMaskCharacter},
		{-1, 0, "*", ErrMaskCount},
		{0, -1, "*", ErrMaskCount},
	}
	for _, c := range cases {
		if _, err := MaskPartialRegex("hello", res(`\w+`), c.leading, c.trailing, c.mask); !errors.Is(err, c.want) {
			t.Errorf("MaskPartialRegex(%d, %d, %q): err %v, want %v", c.leading, c.trailing, c.mask, err, c.want)
		}
	}
}
