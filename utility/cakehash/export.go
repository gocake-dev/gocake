package cakehash

import (
	"iter"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// The functions in this file expose how Hash reads PHP-style arrays, so
// that other packages porting array code (utility/cakexml) read data the
// same way instead of keeping a copy of the rules.

// Each yields the keys and values of an array-like value in the order
// Hash reads it: a list by index, a map with integer keys ascending and
// then the other keys in byte order, a Container in its own order. A
// value that is not array-like yields nothing.
func Each(data any) iter.Seq2[string, any] { return each(data) }

// IsContainer reports whether v is array-like for Hash: a slice (other
// than []byte), an array, a map with string or integer keys, or a
// Container.
func IsContainer(v any) bool { return isContainer(v) }

// IsIntKey reports whether PHP would store key as an integer array key:
// a canonical decimal integer that fits in 64 bits.
func IsIntKey(key string) bool { return isIntKey(key) }

// String is PHP's (string) cast: nil is "", true "1", false "", numbers
// in PHP's notation, arrays "Array", other values their String method or
// Go formatting.
func String(v any) string { return castString(v) }

// Bool is PHP's (bool) cast: nil, false, 0, 0.0, "", "0" and empty arrays
// are false; everything else, a Container included, is true.
func Bool(v any) bool { return phpBool(v) }

// LooseEqual is PHP 8's == comparison: numeric strings compare as
// numbers, a number and a non-numeric string as strings, arrays key by
// key; other values (structs, pointers) are equal when they are deeply
// equal.
func LooseEqual(a, b any) bool { return looseEqual(a, b) }

// Compare returns the comparison PHP's sort functions make with the flag
// kind stands for: SortRegular is <=>, SortNumeric compares the values as
// numbers, SortString as strings byte by byte, SortNatural with
// strnatcmp, and SortLocale with the root collation. The function
// returned for SortLocale holds a collator and must not be shared
// between goroutines.
func Compare(kind SortKind) func(a, b any) int {
	if kind == SortLocale {
		c := collate.New(language.Und)
		return func(a, b any) int { return c.CompareString(castString(a), castString(b)) }
	}
	return sortComparer(kind)
}
