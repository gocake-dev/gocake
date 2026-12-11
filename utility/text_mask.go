package utility

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"
)

// MaskToEnd as Mask's length masks from the offset to the end of the
// string (CakePHP's `null` length).
const MaskToEnd = math.MaxInt

var (
	// ErrMaskCharacter is returned by the Mask functions when the mask
	// character is not exactly one character.
	ErrMaskCharacter = errors.New("utility: mask character must be a single character")
	// ErrMaskCount is returned by MaskPartialRegex for a negative number of
	// characters to leave unmasked.
	ErrMaskCount = errors.New("utility: leading and trailing character counts must be non-negative")
)

func checkMaskCharacter(mask string) error {
	if utf8.RuneCountInString(mask) != 1 {
		return ErrMaskCharacter
	}
	return nil
}

// Mask replaces length characters of s from offset on with mask (CakePHP's
// Text::mask). Positions count characters. A negative offset counts from
// the end (and stops at the start); an offset at or past the end, or a
// length of zero or less, leaves s unchanged; MaskToEnd masks to the end.
func Mask(s string, offset, length int, mask string) (string, error) {
	if err := checkMaskCharacter(mask); err != nil {
		return "", err
	}
	if s == "" {
		return s, nil
	}
	runes := []rune(s)
	n := len(runes)
	if offset < 0 {
		offset = max(0, n+offset)
	}
	if offset >= n || length <= 0 {
		return s, nil
	}
	length = min(length, n-offset)
	return string(runes[:offset]) + strings.Repeat(mask, length) + string(runes[offset+length:]), nil
}

// MaskValue replaces every occurrence of the needles in s by as many mask
// characters as it has characters (CakePHP's Text::maskValue). The search is
// case-sensitive; where needles overlap, the first one listed wins.
func MaskValue(s string, needles []string, mask string) (string, error) {
	if s == "" || len(needles) == 0 {
		return s, nil
	}
	seen := make(map[string]bool, len(needles))
	quoted := make([]string, 0, len(needles))
	for _, n := range needles {
		if n == "" || seen[n] {
			continue
		}
		seen[n] = true
		quoted = append(quoted, regexp.QuoteMeta(n))
	}
	if len(quoted) == 0 {
		return s, nil
	}
	if err := checkMaskCharacter(mask); err != nil {
		return "", err
	}
	re := regexp.MustCompile(strings.Join(quoted, "|"))
	return maskMatches(s, []*regexp.Regexp{re}, 0, 0, mask), nil
}

// MaskRegex replaces every match of each pattern in s, one pattern after
// the other, by as many mask characters as the match has characters
// (CakePHP's Text::maskRegex). Nil and empty patterns are skipped, and a
// pattern listed twice is applied once.
func MaskRegex(s string, patterns []*regexp.Regexp, mask string) (string, error) {
	return MaskPartialRegex(s, patterns, 0, 0, mask)
}

// MaskPartialRegex is MaskRegex leaving the first leading and the last
// trailing characters of each match unmasked; a match no longer than
// leading+trailing is left as it is (CakePHP's Text::maskPartialRegex).
func MaskPartialRegex(s string, patterns []*regexp.Regexp, leading, trailing int, mask string) (string, error) {
	var res []*regexp.Regexp
	seen := make(map[string]bool, len(patterns))
	for _, re := range patterns {
		if re != nil && re.String() != "" && !seen[re.String()] {
			seen[re.String()] = true
			res = append(res, re)
		}
	}
	if s == "" || len(res) == 0 {
		return s, nil
	}
	if err := checkMaskCharacter(mask); err != nil {
		return "", err
	}
	if leading < 0 || trailing < 0 {
		return "", ErrMaskCount
	}
	return maskMatches(s, res, leading, trailing, mask), nil
}

func maskMatches(s string, patterns []*regexp.Regexp, leading, trailing int, mask string) string {
	for _, re := range patterns {
		s = re.ReplaceAllStringFunc(s, func(m string) string {
			runes := []rune(m)
			if leading >= len(runes) || trailing >= len(runes)-leading {
				return m
			}
			middle := len(runes) - leading - trailing
			return string(runes[:leading]) + strings.Repeat(mask, middle) + string(runes[len(runes)-trailing:])
		})
	}
	return s
}
