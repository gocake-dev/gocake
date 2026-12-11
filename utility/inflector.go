// Package utility holds CakePHP's general-purpose helpers: Inflector, Text,
// and Security.
package utility

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Delimit turns a camelCased string into lower-case words joined by
// delimiter: Delimit("TestThing", "_") is "test_thing". An upper-case ASCII
// letter starts a new word when the byte before it is an ASCII word character
// (letter, digit or underscore), as CakePHP's `(?<=\w)([A-Z])` does; other
// characters are kept and lower-cased.
func Delimit(s, delimiter string) string {
	var b strings.Builder
	b.Grow(len(s) + len(s)/4)
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= 'A' && c <= 'Z' && i > 0 && isWordByte(s[i-1]) {
			b.WriteString(delimiter)
		}
		b.WriteByte(c)
	}
	return strings.ToLower(b.String())
}

// Underscore turns "TestThing" and "test-thing" into "test_thing".
func Underscore(s string) string {
	return Delimit(strings.ReplaceAll(s, "-", "_"), "_")
}

// Dasherize turns "TestThing" and "test_thing" into "test-thing".
func Dasherize(s string) string {
	return Delimit(strings.ReplaceAll(s, "_", "-"), "-")
}

func isWordByte(c byte) bool {
	return c == '_' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

// Humanize splits s at delimiter and upper-cases the first character of each
// word: Humanize("posts_tags", "_") is "Posts Tags". Words are also split at
// spaces, which are kept. The first character is upper-cased as a Unicode
// letter, as PHP's mb_strtoupper does.
func Humanize(s, delimiter string) string {
	if delimiter != "" { // PHP's str_replace leaves s alone for an empty search
		s = strings.ReplaceAll(s, delimiter, " ")
	}
	words := strings.Split(s, " ")
	for i, w := range words {
		// A word that does not start with valid UTF-8 is left as it is.
		if r, size := utf8.DecodeRuneInString(w); r != utf8.RuneError {
			words[i] = string(unicode.ToUpper(r)) + w[size:]
		}
	}
	return strings.Join(words, " ")
}

// Camelize turns "test_thing" into "TestThing": Humanize without the spaces.
// With delimiter "-" it turns the dashed names of URLs into class names.
func Camelize(s, delimiter string) string {
	return strings.ReplaceAll(Humanize(s, delimiter), " ", "")
}

// Variable turns "test_field" and "Test field" into "testField", the form of
// a variable or method name in CakePHP.
func Variable(s string) string {
	c := Camelize(Underscore(s), "_")
	// PHP lower-cases the first byte with strtolower: ASCII only.
	if c != "" && c[0] >= 'A' && c[0] <= 'Z' {
		return string(c[0]+'a'-'A') + c[1:]
	}
	return c
}

// FieldName writes a Go struct field name as the property name an entity
// field has in CakePHP: "UserID" is "user_id", "HTMLBody" "html_body",
// "Body2" "body2". The ORM maps untagged fields to columns with it.
func FieldName(name string) string {
	runes := []rune(name)
	var b strings.Builder
	for i, r := range runes {
		if unicode.IsUpper(r) {
			prevLower := i > 0 && (unicode.IsLower(runes[i-1]) || unicode.IsDigit(runes[i-1]))
			nextLower := i > 0 && i+1 < len(runes) && unicode.IsLower(runes[i+1]) && unicode.IsUpper(runes[i-1])
			if prevLower || nextLower {
				b.WriteByte('_')
			}
			r = unicode.ToLower(r)
		}
		b.WriteRune(r)
	}
	return b.String()
}
