package validation

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/language"
	"golang.org/x/text/message"
	localnumber "golang.org/x/text/number"
)

// Decimal places for Decimal, beside an exact count (0 or more).
const (
	// AnyPlaces accepts a number with any number of decimal places,
	// including none (PHP's $places = null).
	AnyPlaces = -1
	// SomePlaces wants at least one decimal place; a float with no
	// fraction counts as having one (PHP's $places = true).
	SomePlaces = -2
)

// The parts of Validation::decimal's patterns. PCRE's `$` also matches
// before a final newline, so the patterns end `\n?\z`, as Email's does.
const (
	decimalLnum = `[0-9]+`
	decimalDnum = `[0-9]*[\.]` + decimalLnum
	decimalSign = `[+-]?`
	decimalExp  = `(?:[eE]` + decimalSign + decimalLnum + `)?`
)

var (
	decimalAnyPlaces  = regexp.MustCompile(`^` + decimalSign + `(?:` + decimalLnum + `|` + decimalDnum + `)` + decimalExp + `\n?\z`)
	decimalSomePlaces = regexp.MustCompile(`^` + decimalSign + decimalDnum + decimalExp + `\n?\z`)
)

var decimalPatterns sync.Map

// decimalPattern is Validation::decimal's pattern for places. It panics
// on a count below SomePlaces, a programming error.
func decimalPattern(places int) *regexp.Regexp {
	switch {
	case places == AnyPlaces:
		return decimalAnyPlaces
	case places == SomePlaces:
		return decimalSomePlaces
	case places < 0:
		panic(fmt.Sprintf("validation: %d is not a number of decimal places", places))
	}
	if cached, ok := decimalPatterns.Load(places); ok {
		return cached.(*regexp.Regexp)
	}
	exact := fmt.Sprintf(`[0-9]{%d}`, places)
	dnum := `(?:[0-9]*[\.]` + exact + `|` + decimalLnum + `[\.]` + exact + `)`
	pattern := regexp.MustCompile(`^` + decimalSign + dnum + decimalExp + `\n?\z`)
	actual, _ := decimalPatterns.LoadOrStore(places, pattern)
	return actual.(*regexp.Regexp)
}

// Decimal reports whether check is a decimal number with places decimal
// places (a count, AnyPlaces or SomePlaces), Validation::decimal.
// Scalars are checked as PHP prints them (1234.0 is "1234"). Grouping
// separators are dropped first; they are the en_US locale's (","), the
// one CakePHP uses by default, until I18n is ported.
func Decimal(check any, places int) bool {
	return decimalMatch(check, places, decimalPattern(places))
}

// maxDecimalPattern returns the pattern for a decimal with at most maxPlaces
// fractional digits (0..maxPlaces).
func maxDecimalPattern(maxPlaces int) *regexp.Regexp {
	if maxPlaces < 0 {
		panic(fmt.Sprintf("validation: %d is not a maximum number of decimal places", maxPlaces))
	}
	if maxPlaces == 0 {
		return regexp.MustCompile(`^` + decimalSign + decimalLnum + `\n?\z`)
	}
	frac := fmt.Sprintf(`[0-9]{1,%d}`, maxPlaces)
	return regexp.MustCompile(`^` + decimalSign + `(?:` + decimalLnum + `(?:\.` + frac + `)?|\.` + frac + `)\n?\z`)
}

// MaxDecimalPlaces reports whether check is a decimal number with at most
// maxPlaces fractional digits (integers and fewer decimal places are accepted;
// scientific notation and more than maxPlaces fractional digits are rejected).
func MaxDecimalPlaces(check any, maxPlaces int) bool {
	if _, isBool := check.(bool); isBool {
		return false
	}
	return decimalMatch(check, AnyPlaces, maxDecimalPattern(maxPlaces))
}

// DecimalMatching is Decimal with a pattern of the caller's,
// Validation::decimal's $regex argument.
func DecimalMatching(check any, re *regexp.Regexp) bool {
	return decimalMatch(check, AnyPlaces, re)
}

func decimalMatch(check any, places int, re *regexp.Regexp) bool {
	s, ok := decimalText(check, places)
	return ok && re.MatchString(strings.ReplaceAll(s, ",", ""))
}

// DecimalForLocale uses the locale's grouping and decimal separators when
// checking a number. The locale belongs to the call, so two requests can
// validate different number formats concurrently.
func DecimalForLocale(check any, places int, locale language.Tag) bool {
	pattern := decimalPattern(places)
	s, ok := decimalText(check, places)
	if !ok {
		return false
	}
	// x/text exposes localized formatting but keeps its CLDR symbol table
	// private. Read separators between digits, excluding any surrounding affixes.
	printer := message.NewPrinter(locale)
	group := decimalSeparator(printer, 1234567)
	point := decimalSeparator(printer, 1.5)
	if group != "" {
		s = strings.ReplaceAll(s, group, "")
		if group == "\u00a0" || group == "\u202f" {
			s = strings.ReplaceAll(s, " ", "")
		}
	}
	if point != "" && point != "." {
		s = strings.ReplaceAll(s, point, ".")
	}
	return pattern.MatchString(s)
}

var betweenDigits = regexp.MustCompile(`\p{Nd}([^\p{Nd}]+)\p{Nd}`)

func decimalSeparator(printer *message.Printer, value any) string {
	parts := betweenDigits.FindStringSubmatch(printer.Sprintf("%v", localnumber.Decimal(value)))
	if parts == nil {
		return ""
	}
	return parts[1]
}

func decimalText(check any, places int) (string, bool) {
	s, ok := scalarString(check)
	if !ok {
		return "", false
	}
	if places == SomePlaces {
		// A float with no fraction is written with one, so that 1234.0
		// passes where the integer 1234 does not.
		if f, isFloat := floatValue(check); isFloat && math.Floor(f) == f {
			s = fmt.Sprintf("%.1f", f)
		}
	}
	return s, true
}

func floatValue(v any) (float64, bool) {
	switch x := v.(type) {
	case float32:
		return float64(x), true
	case float64:
		return x, true
	}
	return 0, false
}

// Numeric reports whether check is a number or a numeric string,
// Validation::numeric (PHP's is_numeric).
func Numeric(check any) bool {
	return isNumeric(check)
}

// integerString is Validation::isInteger's pattern for text.
var integerString = regexp.MustCompile(`^-?[0-9]+\n?\z`)

// IsInteger reports whether check is an integer, Validation::isInteger: a
// value of a Go integer type, or text of decimal digits with an optional
// minus sign ("-012"). Floats, booleans and other text are not.
func IsInteger(check any) bool {
	switch v := check.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, uintptr:
		return true
	case string:
		return isNumeric(v) && integerString.MatchString(v)
	}
	return false
}

// CompareOp is one of Validation::comparison's operators.
type CompareOp string

// The operators of Comparison, as CakePHP's COMPARE_* constants.
const (
	CompareSame           CompareOp = "==="
	CompareNotSame        CompareOp = "!=="
	CompareEqual          CompareOp = "=="
	CompareNotEqual       CompareOp = "!="
	CompareGreater        CompareOp = ">"
	CompareGreaterOrEqual CompareOp = ">="
	CompareLess           CompareOp = "<"
	CompareLessOrEqual    CompareOp = "<="
)

// stringOp reports whether op also compares values that are not
// numeric (Validation::COMPARE_STRING).
func (op CompareOp) stringOp() bool {
	switch op {
	case CompareEqual, CompareNotEqual, CompareSame, CompareNotSame:
		return true
	}
	return false
}

// Comparison compares check1 to check2 with op, Validation::comparison.
// The ordering operators want two numbers or numeric strings (so "0x1"
// fails); == and != compare numbers by value and other scalars as PHP 8
// does; === and !== also compare the type, so 7 is not the same as "7".
// An unknown operator is false.
func Comparison(check1 any, op CompareOp, check2 any) bool {
	n1, ok1 := numberOf(check1)
	n2, ok2 := numberOf(check2)
	numeric := ok1 && ok2
	if !numeric && !op.stringOp() {
		return false
	}
	switch op {
	case CompareGreater:
		return n1.cmp(n2) > 0
	case CompareLess:
		return n1.cmp(n2) < 0
	case CompareGreaterOrEqual:
		return n1.cmp(n2) >= 0
	case CompareLessOrEqual:
		return n1.cmp(n2) <= 0
	case CompareEqual:
		return looseEqual(check1, check2, n1, n2, numeric)
	case CompareNotEqual:
		return !looseEqual(check1, check2, n1, n2, numeric)
	case CompareSame:
		return same(check1, check2)
	case CompareNotSame:
		return !same(check1, check2)
	}
	return false
}

// number is a PHP number: an int, or a float when the value has a
// fraction, an exponent or does not fit an int.
type number struct {
	isInt bool
	i     int64
	f     float64
}

// numberOf converts a number or a numeric string as PHP does when it
// compares them.
func numberOf(v any) (number, bool) {
	if !isNumeric(v) {
		return number{}, false
	}
	switch x := v.(type) {
	case int, int8, int16, int32, int64:
		return number{isInt: true, i: reflect.ValueOf(x).Int()}, true
	case uint, uint8, uint16, uint32, uint64, uintptr:
		if u := reflect.ValueOf(x).Uint(); u <= math.MaxInt64 {
			return number{isInt: true, i: int64(u)}, true
		}
		return number{f: float64(reflect.ValueOf(x).Uint())}, true
	case float32:
		return number{f: float64(x)}, true
	case float64:
		return number{f: x}, true
	}
	s := strings.Trim(v.(string), " \t\n\r\v\f")
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return number{isInt: true, i: i}, true
	}
	// Out of range parses as ±Inf, as PHP's float overflows to INF.
	f, _ := strconv.ParseFloat(s, 64)
	return number{f: f}, true
}

func (n number) float() float64 {
	if n.isInt {
		return float64(n.i)
	}
	return n.f
}

// cmp compares two numbers: -1, 0 or 1; NaN compares as unordered (2),
// so that every ordering test with it is false.
func (n number) cmp(o number) int {
	if n.isInt && o.isInt {
		switch {
		case n.i < o.i:
			return -1
		case n.i > o.i:
			return 1
		}
		return 0
	}
	a, b := n.float(), o.float()
	switch {
	case math.IsNaN(a) || math.IsNaN(b):
		return 2
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// looseEqual is PHP 8's ==: numbers by value, booleans and null by
// truthiness, other scalars as strings, anything else structurally.
func looseEqual(a, b any, na, nb number, numeric bool) bool {
	if numeric {
		return na.cmp(nb) == 0
	}
	_, aBool := a.(bool)
	_, bBool := b.(bool)
	if aBool || bBool {
		return isFalsy(a) == isFalsy(b)
	}
	if a == nil {
		if s, ok := b.(string); ok {
			return s == ""
		}
		return isFalsy(b)
	}
	if b == nil {
		if s, ok := a.(string); ok {
			return s == ""
		}
		return isFalsy(a)
	}
	sa, okA := scalarString(a)
	sb, okB := scalarString(b)
	if okA && okB {
		return sa == sb
	}
	return reflect.DeepEqual(a, b)
}

// same is PHP's ===: the same kind of value with the same value. Go's
// sized integers are all PHP ints, and its floats PHP floats.
func same(a, b any) bool {
	na, aNum := numberOf(a)
	nb, bNum := numberOf(b)
	_, aStr := a.(string)
	_, bStr := b.(string)
	if aNum && bNum && !aStr && !bStr {
		return na.isInt == nb.isInt && na.cmp(nb) == 0
	}
	return reflect.TypeOf(a) == reflect.TypeOf(b) && reflect.DeepEqual(a, b)
}
