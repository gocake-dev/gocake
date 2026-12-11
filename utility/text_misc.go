package utility

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode/utf8"
	"uuid"
)

var uuidGenerator atomic.Pointer[func() string]

// SetUUIDGenerator makes UUID return what gen returns (CakePHP's
// `Text.uuidGenerator` setting); nil restores the random version 4 UUIDs.
func SetUUIDGenerator(gen func() string) {
	if gen == nil {
		uuidGenerator.Store(nil)
		return
	}
	uuidGenerator.Store(&gen)
}

// UUID returns a random (version 4, RFC 9562) UUID in its 36-character
// lower-case form, from the standard library uuid package, or what the
// generator installed with SetUUIDGenerator returns.
func UUID() string {
	if gen := uuidGenerator.Load(); gen != nil {
		return (*gen)()
	}
	return uuid.NewV4().String()
}

// Tokenize splits data at separator, except where the separator is between
// leftBound and rightBound, and trims each token (CakePHP's
// Text::tokenize, whose defaults are ",", "(" and ")"). Bounds nest when
// they differ; when they are the same string they open and close in turn.
// Empty data, and "0", give no tokens.
func Tokenize(data, separator, leftBound, rightBound string) []string {
	if data == "" || data == "0" {
		return nil
	}
	depth, offset := 0, 0
	var buffer strings.Builder
	var results []string
	open := false
	needles := [3]string{separator, leftBound, rightBound}
	nextPos := [3]int{-2, -2, -2}
	for offset <= len(data) {
		at := -1
		for k, needle := range needles {
			if nextPos[k] == -2 || (nextPos[k] >= 0 && nextPos[k] < offset) {
				if i := strings.Index(data[offset:], needle); i >= 0 {
					nextPos[k] = offset + i
				} else {
					nextPos[k] = -1
				}
			}
			if nextPos[k] >= 0 && (at < 0 || nextPos[k] < at) {
				at = nextPos[k]
			}
		}
		if at < 0 {
			buffer.WriteString(data[offset:])
			results = append(results, buffer.String())
			buffer.Reset()
			break
		}
		buffer.WriteString(data[offset:at])
		_, size := utf8.DecodeRuneInString(data[at:])
		char := data[at : at+size]
		if depth == 0 && char == separator {
			results = append(results, buffer.String())
			buffer.Reset()
		} else {
			buffer.WriteString(char)
		}
		if leftBound != rightBound {
			if char == leftBound {
				depth++
			}
			if char == rightBound {
				depth--
			}
		} else if char == leftBound {
			if open {
				depth--
			} else {
				depth++
			}
			open = !open
		}
		offset = at + max(size, 1)
	}
	if len(results) == 0 && buffer.Len() > 0 && buffer.String() != "0" {
		results = append(results, buffer.String())
	}
	for i, r := range results {
		results[i] = phpTrim(r)
	}
	return results
}

// ToList joins list into a sentence: "a, b and c" (CakePHP's Text::toList).
// An empty and means "and", an empty separator ", ".
func ToList(list []string, and, separator string) string {
	if and == "" {
		and = "and"
	}
	if separator == "" {
		separator = ", "
	}
	switch len(list) {
	case 0:
		return ""
	case 1:
		return list[0]
	}
	return strings.Join(list[:len(list)-1], separator) + " " + and + " " + list[len(list)-1]
}

// IsMultibyte reports whether s holds a byte above 128 (CakePHP's
// Text::isMultibyte, which lets the byte 128 itself pass).
func IsMultibyte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 128 {
			return true
		}
	}
	return false
}

// UTF8 returns the code points of the characters of s, decoding one-, two-
// and three-byte sequences as CakePHP's Text::utf8 does (it does not check
// that the bytes are valid UTF-8 and has no four-byte form).
func UTF8(s string) []int {
	var out, values []int
	find := 1
	for i := 0; i < len(s); i++ {
		v := int(s[i])
		if v < 128 {
			out = append(out, v)
			continue
		}
		if len(values) == 0 {
			find = 3
			if v < 224 {
				find = 2
			}
		}
		values = append(values, v)
		if len(values) == find {
			if find == 3 {
				out = append(out, values[0]%16*4096+values[1]%64*64+values[2]%64)
			} else {
				out = append(out, values[0]%32*64+values[1]%64)
			}
			values = values[:0]
			find = 1
		}
	}
	return out
}

// ASCII is the reverse of UTF8: it encodes each code point below 65536 as
// one to three bytes (CakePHP's Text::ascii).
func ASCII(codes []int) string {
	var b strings.Builder
	for _, c := range codes {
		switch {
		case c < 128:
			b.WriteByte(chr(c))
		case c < 2048:
			b.WriteByte(chr(192 + c/64))
			b.WriteByte(chr(128 + c%64))
		default:
			b.WriteByte(chr(224 + c/4096))
			b.WriteByte(chr(128 + c%4096/64))
			b.WriteByte(chr(128 + c%64))
		}
	}
	return b.String()
}

// chr is PHP's chr(): the value and'ed with 255.
func chr(n int) byte { return byte(n & 0xff) }

// ErrFileSize is returned by ParseFileSize for a size without a known unit.
var ErrFileSize = errors.New("utility: no unit type")

var leadingFloat = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:E[+-]?[0-9]+)?`)

// ParseFileSize converts a human-readable size ("512", "512B", "1.5KB",
// "2m", "1G") to bytes, as CakePHP's Text::parseFileSize does: units K to P
// are powers of 1024, with or without the B, in either case. A size with
// another unit gives ErrFileSize; CakePHP's `$default` argument is the
// caller's to apply. A number before a unit is read as PHP casts a string to
// a float (its leading number, or 0).
func ParseFileSize(size string) (int64, error) {
	if isDigits(size) {
		return parseDigits(size), nil
	}
	size = strings.ToUpper(size)
	units := "KMGTP"
	var number string
	power := -1
	if len(size) >= 2 && size[len(size)-1] == 'B' {
		if i := strings.IndexByte(units, size[len(size)-2]); i >= 0 {
			number, power = size[:len(size)-2], i
		}
	}
	if power < 0 && len(size) >= 1 {
		if i := strings.IndexByte(units, size[len(size)-1]); i >= 0 {
			number, power = size[:len(size)-1], i
		}
	}
	if power >= 0 {
		f := 0.0
		if m := leadingFloat.FindString(number); m != "" {
			f, _ = strconv.ParseFloat(strings.TrimLeft(m, " \t\n\r\v\f"), 64)
		}
		bytes := math.Trunc(f * math.Pow(1024, float64(power+1)))
		if bytes >= math.MaxInt64 || bytes < math.MinInt64 {
			return 0, fmt.Errorf("%w: %q is out of range", ErrFileSize, size)
		}
		return int64(bytes), nil
	}
	if strings.HasSuffix(size, "B") && isDigits(size[:len(size)-1]) {
		return parseDigits(size[:len(size)-1]), nil
	}
	return 0, ErrFileSize
}

// isDigits is PHP's ctype_digit: non-empty and only ASCII digits.
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

// parseDigits is PHP's (int) cast of a string of digits, which saturates.
func parseDigits(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return math.MaxInt64
	}
	return n
}
