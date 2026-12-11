package validation

import (
	"regexp"
	"strconv"
	"unicode/utf8"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// hostnamePattern is Validation::$_pattern['hostname'].
const hostnamePattern = `(?:[_\p{L}0-9][-_\p{L}0-9]*\.)*(?:[\p{L}0-9][-\p{L}0-9]{0,62})\.(?:(?:[a-z]{2}\.)?[a-z]{2,})`

// emailRegexp is the pattern of Validation::email. PCRE's `$` also
// matches before a final newline, so `\n?\z` keeps that behaviour; the
// pattern is case-insensitive as PHP's /i flag makes it.
var emailRegexp = regexp.MustCompile(`(?i)^[\p{L}0-9!#$%&'*+/=?^_` + "`" + `{|}~-]+(?:\.[\p{L}0-9!#$%&'*+/=?^_` + "`" + `{|}~-]+)*@` + hostnamePattern + `\n?\z`)

// nonSpace is PCRE's [^\s] without the /u flag: \s is space, \t, \n, \v,
// \f and \r.
var nonSpace = regexp.MustCompile(`[^\t\n\v\f\r ]+`)

// scalarString is PHP's is_scalar check and (string) cast: strings,
// numbers and booleans are scalars; true is "1" and false is "".
func scalarString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case bool:
		if x {
			return "1", true
		}
		return "", true
	case int:
		return strconv.Itoa(x), true
	case int8, int16, int32, int64:
		return strconv.FormatInt(toInt64(x), 10), true
	case uint, uint8, uint16, uint32, uint64, uintptr:
		return strconv.FormatUint(toUint64(x), 10), true
	case float32:
		return phpfmt.FloatString(float64(x)), true
	case float64:
		return phpfmt.FloatString(x), true
	}
	return "", false
}

func toInt64(v any) int64 {
	switch x := v.(type) {
	case int8:
		return int64(x)
	case int16:
		return int64(x)
	case int32:
		return int64(x)
	case int64:
		return x
	}
	return 0
}

func toUint64(v any) uint64 {
	switch x := v.(type) {
	case uint:
		return uint64(x)
	case uint8:
		return uint64(x)
	case uint16:
		return uint64(x)
	case uint32:
		return uint64(x)
	case uint64:
		return x
	case uintptr:
		return uint64(x)
	}
	return 0
}

// numericString is PHP 8's numeric string: optional surrounding
// whitespace, a sign, digits with an optional fraction, an exponent.
var numericString = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)

// isNumeric is PHP's is_numeric for the values a validator sees: numbers,
// and numeric strings.
func isNumeric(v any) bool {
	switch x := v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, uintptr, float32, float64:
		return true
	case string:
		return numericString.MatchString(x)
	}
	return false
}

// isFalsy is PHP's !$value for the values a validator sees.
func isFalsy(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == "" || x == "0"
	case bool:
		return !x
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	if s, ok := scalarString(v); ok {
		f, err := strconv.ParseFloat(s, 64)
		return err == nil && f == 0
	}
	return false
}

// NotBlank reports whether check has something other than whitespace,
// Validation::notBlank. Numbers and booleans are checked as PHP prints
// them, so 0 and "0" pass and false does not.
func NotBlank(check any) bool {
	if _, isBool := check.(bool); isFalsy(check) && !isBool && !isNumeric(check) {
		return false
	}
	s, ok := scalarString(check)
	return ok && nonSpace.MatchString(s)
}

// Email reports whether check is a string shaped like an e-mail address,
// Validation::email with CakePHP's pattern (Unicode letters allowed, a
// top-level domain of at least two letters). Use EmailDeep to check DNS records.
func Email(check any) bool {
	return EmailMatching(check, emailRegexp)
}

// EmailMatching is Email with a pattern of the caller's,
// Validation::email's $regex argument.
func EmailMatching(check any, re *regexp.Regexp) bool {
	s, ok := check.(string)
	if !ok || !utf8.ValidString(s) {
		return false
	}
	return re.MatchString(s)
}

// MinLength reports whether check, a scalar, has at least min
// characters, Validation::minLength. Characters are UTF-8 code points
// (mb_strlen).
func MinLength(check any, min int) bool {
	s, ok := scalarString(check)
	return ok && utf8.RuneCountInString(s) >= min
}

// MaxLength reports whether check, a scalar, has at most max characters,
// Validation::maxLength.
func MaxLength(check any, max int) bool {
	s, ok := scalarString(check)
	return ok && utf8.RuneCountInString(s) <= max
}

// MinLengthBytes reports whether check, a scalar, has at least min
// bytes, Validation::minLengthBytes.
func MinLengthBytes(check any, min int) bool {
	s, ok := scalarString(check)
	return ok && len(s) >= min
}

// MaxLengthBytes reports whether check, a scalar, has at most max bytes,
// Validation::maxLengthBytes. A bcrypt password hash, for one, reads
// only its first 72 bytes.
func MaxLengthBytes(check any, max int) bool {
	s, ok := scalarString(check)
	return ok && len(s) <= max
}

// LengthBetween reports whether check, a scalar, has between min and max
// characters inclusive, Validation::lengthBetween.
func LengthBetween(check any, min, max int) bool {
	s, ok := scalarString(check)
	if !ok {
		return false
	}
	n := utf8.RuneCountInString(s)
	return n >= min && n <= max
}
