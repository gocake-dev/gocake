// Package phpfmt formats strings as PHP's sprintf and vsprintf do, for the
// ports of CakePHP code that hand user-supplied formats to them
// (Hash::format, Text::insert's format option, Text::highlight's regex).
//
// The directive syntax is PHP's:
//
//	%[argnum$][flags][width][.precision]specifier
//
// with the flags - (left-justify), + (sign on positive numbers), space and
// 0 (pad character) and 'c (pad with c), and the specifiers b c d e E f F
// g G h H o s u x X and %%. Arguments are converted as PHP converts them:
// nil is "" or 0, booleans are "1"/"" or 1/0, a numeric string is a number
// for the numeric specifiers, and a value that is not a scalar prints as
// PHP prints an array ("Array"), unless it is a fmt.Stringer. A []byte or
// an array of bytes is a PHP string, and a nil pointer whose String method
// has a value receiver is nil.
package phpfmt

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"
)

// MaxWidth is the largest width a directive may ask for. PHP allows up to
// 2^31-1 and allocates it; gocake refuses a format that would make one
// directive a megabyte of padding.
const MaxWidth = 1 << 20

// MaxOutput is the largest total byte length Sprintf will produce in one call,
// preventing repeated large-width directives from allocating gigabytes.
const MaxOutput = 8 << 20

// maxFloatPrecision is PHP's cap on the precision of a float directive.
const maxFloatPrecision = 53

// ErrFormat is wrapped by every error Sprintf returns: PHP's ValueError
// and ArgumentCountError for a malformed format or too few arguments.
var ErrFormat = errors.New("phpfmt")

// Sprintf formats args by format as PHP's vsprintf($format, $args) does.
func Sprintf(format string, args ...any) (string, error) {
	var b strings.Builder
	next := 0 // the next argument a directive without argnum takes
	for i := 0; i < len(format); i++ {
		c := format[i]
		if c != '%' {
			if b.Len() >= MaxOutput {
				return "", fmt.Errorf("%w: formatted output exceeds %d bytes", ErrFormat, MaxOutput)
			}
			b.WriteByte(c)
			continue
		}
		i++
		if i < len(format) && format[i] == '%' {
			if b.Len() >= MaxOutput {
				return "", fmt.Errorf("%w: formatted output exceeds %d bytes", ErrFormat, MaxOutput)
			}
			b.WriteByte('%')
			continue
		}
		d, end, err := parseDirective(format, i)
		if err != nil {
			return "", err
		}
		i = end
		argIndex := d.argnum
		if argIndex < 0 {
			argIndex = next
			next++
		}
		if argIndex >= len(args) {
			return "", fmt.Errorf("%w: %d arguments are required, %d given", ErrFormat, argIndex+1, len(args))
		}
		if d.width > MaxOutput-b.Len() {
			return "", fmt.Errorf("%w: formatted output exceeds %d bytes", ErrFormat, MaxOutput)
		}
		piece := d.format(Value(args[argIndex]))
		if len(piece) > MaxOutput-b.Len() {
			return "", fmt.Errorf("%w: formatted output exceeds %d bytes", ErrFormat, MaxOutput)
		}
		b.WriteString(piece)
	}
	return b.String(), nil
}

type directive struct {
	argnum    int // zero-based; -1 when the directive has none
	left      bool
	plus      bool
	pad       byte
	width     int
	precision int // -1 when not given
	verb      byte
}

// parseDirective reads the directive that starts after a '%' at format[i]
// and returns it with the index of its specifier.
func parseDirective(format string, i int) (directive, int, error) {
	d := directive{argnum: -1, pad: ' ', precision: -1}
	if j := digitsEnd(format, i); j > i && j < len(format) && format[j] == '$' {
		n, err := strconv.Atoi(format[i:j])
		if err != nil || n <= 0 {
			return d, 0, fmt.Errorf("%w: argument number specifier must be greater than zero", ErrFormat)
		}
		d.argnum = n - 1
		i = j + 1
	}
flags:
	for i < len(format) {
		switch format[i] {
		case '-':
			d.left = true
		case '+':
			d.plus = true
		case ' ', '0':
			d.pad = format[i]
		case '\'':
			if i+1 >= len(format) {
				return d, 0, fmt.Errorf("%w: missing padding character", ErrFormat)
			}
			i++
			d.pad = format[i]
		default:
			break flags
		}
		i++
	}
	if j := digitsEnd(format, i); j > i {
		n, err := strconv.Atoi(format[i:j])
		if err != nil || n > MaxWidth {
			return d, 0, fmt.Errorf("%w: width over %d", ErrFormat, MaxWidth)
		}
		d.width, i = n, j
	}
	if i < len(format) && format[i] == '.' {
		i++
		j := digitsEnd(format, i)
		n := 0
		if j > i {
			var err error
			n, err = strconv.Atoi(format[i:j])
			if err != nil || n > math.MaxInt32 {
				return d, 0, fmt.Errorf("%w: precision must be an integer", ErrFormat)
			}
		}
		d.precision, i = n, j
	}
	if i >= len(format) {
		return d, 0, fmt.Errorf("%w: missing format specifier at end of string", ErrFormat)
	}
	d.verb = format[i]
	if !strings.ContainsRune("bcdeEfFgGhHosuxX", rune(d.verb)) {
		return d, 0, fmt.Errorf("%w: unknown format specifier %q", ErrFormat, d.verb)
	}
	return d, i, nil
}

func digitsEnd(s string, i int) int {
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	return i
}

func (d directive) format(arg any) string {
	switch d.verb {
	case 's':
		s := toString(arg)
		if d.precision >= 0 && d.precision < len(s) {
			s = s[:d.precision]
		}
		return d.justify(s, false)
	case 'd':
		n := toInt(arg)
		s := strconv.FormatInt(n, 10)
		if n >= 0 && d.plus {
			s = "+" + s
		}
		return d.justify(s, true)
	case 'u', 'b', 'o', 'x', 'X':
		u := uint64(toInt(arg)) //nolint:gosec // PHP prints a negative integer's two's-complement bits as unsigned
		base := map[byte]int{'u': 10, 'b': 2, 'o': 8, 'x': 16, 'X': 16}[d.verb]
		s := strconv.FormatUint(u, base)
		if d.verb == 'X' {
			s = strings.ToUpper(s)
		}
		return d.justify(s, false)
	case 'c':
		return string([]byte{byte(toInt(arg) & 0xff)}) // PHP's chr: the low byte
	}
	return d.justify(d.float(toFloat(arg)), true)
}

// float formats f for the e, E, f, F, g, G, h and H specifiers.
func (d directive) float(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NaN"
	case math.IsInf(f, 1):
		return "Inf"
	case math.IsInf(f, -1):
		return "-Inf"
	}
	prec := min(d.precision, maxFloatPrecision)
	if prec < 0 {
		prec = 6
	}
	var s string
	switch d.verb {
	case 'f', 'F':
		s = strconv.FormatFloat(f, 'f', prec, 64)
	case 'e', 'E':
		s = phpExponent(strconv.FormatFloat(f, 'e', prec, 64))
	default: // g, G, h, H
		if prec == 0 {
			prec = 1
		}
		s = phpExponent(strconv.FormatFloat(f, 'g', prec, 64))
	}
	if d.verb == 'E' || d.verb == 'G' || d.verb == 'H' {
		s = strings.ToUpper(s)
	}
	if d.plus && !strings.HasPrefix(s, "-") {
		s = "+" + s
	}
	return s
}

// phpExponent writes Go's exponent "e+07" as PHP does, "e+7".
func phpExponent(s string) string {
	i := strings.IndexByte(s, 'e')
	if i < 0 {
		return s
	}
	digits := strings.TrimLeft(s[i+2:], "0")
	if digits == "" {
		digits = "0"
	}
	return s[:i+2] + digits
}

// justify pads s to the directive's width. Zero padding of a right-aligned
// number goes between its sign and its digits.
func (d directive) justify(s string, numeric bool) string {
	n := d.width - len(s)
	if n <= 0 {
		return s
	}
	padding := strings.Repeat(string(d.pad), n)
	switch {
	case d.left:
		return s + padding
	case numeric && d.pad == '0' && s != "" && (s[0] == '-' || s[0] == '+'):
		return s[:1] + padding + s[1:]
	}
	return padding + s
}

// Value is v as the PHP conversions read it: nil for a nil pointer whose
// type has a String method with a value receiver (calling it would
// panic, and a nil reference is PHP's null), v itself otherwise.
func Value(v any) any {
	if _, ok := v.(fmt.Stringer); !ok {
		return v
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || !rv.IsNil() {
		return v
	}
	if _, ok := rv.Type().Elem().MethodByName("String"); ok {
		return nil
	}
	return v
}

// Bytes returns the bytes of a []byte or of an array of bytes ([16]byte
// UUIDs, [32]byte hashes): PHP holds binary data in a string.
func Bytes(v any) ([]byte, bool) {
	if b, ok := v.([]byte); ok {
		return b, true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			return rv.Bytes(), true
		}
	case reflect.Array:
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			b := make([]byte, rv.Len())
			reflect.Copy(reflect.ValueOf(b), rv)
			return b, true
		}
	}
	return nil, false
}

// toString is PHP's string conversion of an argument.
func toString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case bool:
		if x {
			return "1"
		}
		return ""
	case float32:
		return FloatString(float64(x))
	case float64:
		return FloatString(x)
	case fmt.Stringer:
		return x.String()
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(rv.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(rv.Uint(), 10)
	case reflect.String:
		return rv.String()
	}
	if b, ok := Bytes(v); ok {
		return string(b)
	}
	return "Array"
}

// FloatString is PHP's (string) cast of a float: 14 significant digits,
// the exponent form outside 1e-4..1e15 written as PHP writes it
// ("1.0E-5", "1.0E+25"), "-0" for negative zero, and NAN, INF and -INF.
// It is the one implementation every package that mirrors the cast uses.
func FloatString(f float64) string {
	switch {
	case math.IsNaN(f):
		return "NAN"
	case math.IsInf(f, 1):
		return "INF"
	case math.IsInf(f, -1):
		return "-INF"
	case f == 0:
		if math.Signbit(f) {
			return "-0"
		}
		return "0"
	}
	const precision = 14
	e := strconv.FormatFloat(f, 'e', precision-1, 64)
	mant, expText, _ := strings.Cut(e, "e")
	exp, _ := strconv.Atoi(expText)
	var b strings.Builder
	if strings.HasPrefix(mant, "-") {
		b.WriteByte('-')
		mant = mant[1:]
	}
	digits := strings.TrimRight(strings.Replace(mant, ".", "", 1), "0")
	point := exp + 1 // digits before the decimal point
	switch {
	case point < -3 || point > precision:
		b.WriteByte(digits[0])
		b.WriteByte('.')
		if len(digits) > 1 {
			b.WriteString(digits[1:])
		} else {
			b.WriteByte('0')
		}
		b.WriteByte('E')
		if exp >= 0 {
			b.WriteByte('+')
		} else {
			b.WriteByte('-')
			exp = -exp
		}
		b.WriteString(strconv.Itoa(exp))
	case point <= 0:
		b.WriteString("0.")
		b.WriteString(strings.Repeat("0", -point))
		b.WriteString(digits)
	case len(digits) <= point:
		b.WriteString(digits)
		b.WriteString(strings.Repeat("0", point-len(digits)))
	default:
		b.WriteString(digits[:point])
		b.WriteByte('.')
		b.WriteString(digits[point:])
	}
	return b.String()
}

// toInt is PHP's integer conversion of an argument: floats truncate,
// strings read their leading number, other non-scalars are 1.
func toInt(v any) int64 {
	switch x := v.(type) {
	case nil:
		return 0
	case bool:
		if x {
			return 1
		}
		return 0
	case string:
		return stringInt(x)
	case []byte:
		return stringInt(string(x))
	case float32:
		return floatInt(float64(x))
	case float64:
		return floatInt(x)
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return int64(rv.Uint()) //nolint:gosec // PHP wraps an unsigned value into its signed integer
	case reflect.String:
		return stringInt(rv.String())
	case reflect.Float32, reflect.Float64:
		return floatInt(rv.Float())
	}
	if b, ok := Bytes(v); ok {
		return stringInt(string(b))
	}
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array:
		if rv.Len() == 0 {
			return 0
		}
	}
	return 1
}

func floatInt(f float64) int64 {
	if math.IsNaN(f) || math.IsInf(f, 0) || f >= math.MaxInt64 || f < math.MinInt64 {
		return 0
	}
	return int64(f)
}

// stringInt reads the leading numeric part of s as PHP's (int) cast does.
func stringInt(s string) int64 {
	f, isFloat, ok := leadingNumber(s)
	if !ok {
		return 0
	}
	if !isFloat {
		n, err := strconv.ParseInt(f, 10, 64)
		if err == nil {
			return n
		}
	}
	g, _ := strconv.ParseFloat(f, 64)
	return floatInt(g)
}

// toFloat is PHP's float conversion of an argument.
func toFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case string:
		return stringFloat(x)
	case []byte:
		return stringFloat(string(x))
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Float32, reflect.Float64:
		return rv.Float()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return float64(rv.Uint())
	case reflect.String:
		return stringFloat(rv.String())
	}
	if b, ok := Bytes(v); ok {
		return stringFloat(string(b))
	}
	return float64(toInt(v))
}

func stringFloat(s string) float64 {
	f, _, ok := leadingNumber(s)
	if !ok {
		return 0
	}
	g, _ := strconv.ParseFloat(f, 64)
	return g
}

// leadingNumber returns the numeric prefix of s after leading whitespace,
// whether it has a fraction or exponent, and whether there is one.
func leadingNumber(s string) (string, bool, bool) {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	i := 0
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		i++
	}
	start := i
	i = digitsEnd(s, i)
	intDigits := i - start
	isFloat := false
	if i < len(s) && s[i] == '.' {
		j := digitsEnd(s, i+1)
		if intDigits > 0 || j > i+1 {
			isFloat = true
			i = j
		}
	}
	if i == start || (intDigits == 0 && !isFloat) {
		return "", false, false
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		if k := digitsEnd(s, j); k > j {
			isFloat = true
			i = k
		}
	}
	return s[:i], isFloat, true
}
