package database

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// The database types convert values as PHP's casts do ((int), (float),
// (string), is_numeric, filter_var). These helpers are those casts over
// Go's scalar kinds: strings ([]byte reads as a string), booleans,
// integers and floats, named types included. Lists, maps and structs are
// not scalars: where PHP would cast an array to 1 or "Array", gocake
// reports an error (specs/database.md, Types).

// phpWhite is the white space PHP's numeric strings may start and end with.
const phpWhite = " \t\n\r\v\f"

// phpNumericPrefix matches the start of a string PHP reads as a number;
// phpNumericString matches a whole string is_numeric accepts.
var (
	phpNumericPrefix = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?`)
	phpNumericString = regexp.MustCompile(`^[ \t\n\r\v\f]*[+-]?(?:[0-9]+(?:\.[0-9]*)?|\.[0-9]+)(?:[eE][+-]?[0-9]+)?[ \t\n\r\v\f]*$`)
)

// scalarOf returns v as a string, bool, int64, uint64 or float64, and
// whether v is a scalar at all. nil is not a scalar.
func scalarOf(v any) (any, bool) {
	if b, ok := v.([]byte); ok {
		return string(b), true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.String:
		return rv.String(), true
	case reflect.Bool:
		return rv.Bool(), true
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint(), true
	case reflect.Float32, reflect.Float64:
		return rv.Float(), true
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return string(rv.Bytes()), true
		}
	}
	return nil, false
}

// phpIsNumeric is PHP's is_numeric: numbers, and strings holding one
// (white space around it allowed). Booleans are not numeric.
func phpIsNumeric(v any) bool {
	s, ok := scalarOf(v)
	if !ok {
		return false
	}
	switch t := s.(type) {
	case string:
		return phpNumericString.MatchString(t)
	case bool:
		return false
	}
	return true
}

// phpInt is PHP's (int) cast of a scalar on a 64-bit platform: a string
// is read up to the end of its leading number ("12abc" is 12, "abc" 0,
// "1.5e3" 1500), floats are truncated. A value outside int64, NaN, an
// infinity or a non-scalar is not converted (PHP's result there is
// platform-defined).
func phpInt(v any) (int64, bool) {
	s, ok := scalarOf(v)
	if !ok {
		return 0, false
	}
	switch t := s.(type) {
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case int64:
		return t, true
	case uint64:
		if t > math.MaxInt64 {
			return 0, false
		}
		return int64(t), true
	case float64:
		return truncFloat(t)
	case string:
		num := strings.TrimLeft(phpNumericPrefix.FindString(t), phpWhite)
		if num == "" {
			return 0, true
		}
		if !strings.ContainsAny(num, ".eE") {
			n, err := strconv.ParseInt(num, 10, 64)
			return n, err == nil
		}
		f, err := strconv.ParseFloat(num, 64)
		if err != nil {
			return 0, false
		}
		return truncFloat(f)
	}
	return 0, false
}

// truncFloat truncates f towards zero when the result fits an int64.
func truncFloat(f float64) (int64, bool) {
	f = math.Trunc(f)
	if math.IsNaN(f) || f < math.MinInt64 || f >= math.MaxInt64 {
		return 0, false
	}
	return int64(f), true
}

// phpFloat is PHP's (float) cast of a scalar: a string is read up to the
// end of its leading number ("1.5 bears" is 1.5, "abc" 0; too large is
// an infinity, as in PHP). A non-scalar is not converted.
func phpFloat(v any) (float64, bool) {
	s, ok := scalarOf(v)
	if !ok {
		return 0, false
	}
	switch t := s.(type) {
	case bool:
		if t {
			return 1, true
		}
		return 0, true
	case int64:
		return float64(t), true
	case uint64:
		return float64(t), true
	case float64:
		return t, true
	case string:
		num := strings.TrimLeft(phpNumericPrefix.FindString(t), phpWhite)
		if num == "" {
			return 0, true
		}
		f, err := strconv.ParseFloat(num, 64)
		if err != nil && !math.IsInf(f, 0) {
			return 0, false
		}
		return f, true
	}
	return 0, false
}

// phpString is PHP's (string) cast of a scalar: true is "1", false "",
// integers in decimal and floats with 14 significant digits (PHP's
// `precision`), in exponent form ("1.0E+25") when very large or small.
// A fmt.Stringer gives its String(), as PHP's Stringable.
func phpString(v any) (string, bool) {
	if str, ok := v.(string); ok {
		return str, true
	}
	s, ok := scalarOf(v)
	if !ok {
		if st, ok := v.(fmt.Stringer); ok {
			return st.String(), true
		}
		return "", false
	}
	switch t := s.(type) {
	case string:
		return t, true
	case bool:
		if t {
			return "1", true
		}
		return "", true
	case int64:
		return strconv.FormatInt(t, 10), true
	case uint64:
		return strconv.FormatUint(t, 10), true
	case float64:
		return phpfmt.FloatString(t), true
	}
	return "", false
}

// phpFilterBool is filter_var($v, FILTER_VALIDATE_BOOLEAN,
// FILTER_NULL_ON_FAILURE): "1", "true", "on" and "yes" are true; "0",
// "false", "off", "no" and white space alone are false, in any case and
// with white space around them; numbers are read as their text. Anything
// else gives ok false (PHP's null).
func phpFilterBool(v any) (value, ok bool) {
	if b, isBool := v.(bool); isBool {
		return b, true
	}
	s, isScalar := scalarOf(v)
	if !isScalar {
		return false, false
	}
	if b, isBool := s.(bool); isBool {
		return b, true
	}
	text, _ := phpString(s)
	switch strings.ToLower(strings.Trim(text, phpWhite)) {
	case "1", "true", "on", "yes":
		return true, true
	case "0", "false", "off", "no", "":
		return false, true
	}
	return false, false
}

// phpEmpty is PHP's empty() of a scalar: false, 0, 0.0, "" and "0".
func phpEmpty(v any) bool {
	s, ok := scalarOf(v)
	if !ok {
		return v == nil
	}
	switch t := s.(type) {
	case string:
		return t == "" || t == "0"
	case bool:
		return !t
	case int64:
		return t == 0
	case uint64:
		return t == 0
	case float64:
		return t == 0
	}
	return false
}

// phpFilterInt is PHP's filter_var($s, FILTER_VALIDATE_INT) on a string:
// optional white space (" \t\r\v\n") around an optional sign and decimal
// digits with no leading zero, within int64.
func phpFilterInt(s string) (int64, bool) {
	s = strings.Trim(s, " \t\r\v\n")
	digits := strings.TrimLeft(s, "+-")
	if len(s)-len(digits) > 1 || digits == "" || (digits[0] == '0' && len(digits) > 1) {
		return 0, false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(strings.TrimPrefix(s, "+"), 10, 64)
	return n, err == nil
}
