package database

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// SchemaValue writes value as a literal for a schema statement, where
// placeholders cannot be used (a column's DEFAULT clause, a comment). It
// ports CakePHP's Driver::schemaValue: nil is NULL, booleans are TRUE and
// FALSE, numbers and numeric strings are written bare, an Expression is
// compiled in place, and anything else is quoted with the driver's Quote.
//
// A numeric string is written bare only when it reads back as the same
// number: "0", or a number without a comma, a leading zero or a
// lower-case exponent ("012" and "1e5" are quoted, so a default keeps
// its text). Floats are written as PHP's (string) cast writes them, with
// 14 significant digits (1000000, 1.0E+25), and a float32 by the
// shortest decimal that reads back as it (float32(0.1) is 0.1).
//
// An Expression is compiled with a fresh ValueBinder, as CakePHP does: a
// value bound inside it stays a placeholder, so pass expressions whose
// values are written into their SQL. The error is the expression's
// compile error, or ErrTypeConversion for a value that has no SQL form
// (a map, a slice, a struct that is not a fmt.Stringer).
func SchemaValue(d Driver, value any) (string, error) {
	switch v := value.(type) {
	case nil:
		return "NULL", nil
	case time.Time:
		return d.Quote(v.Format("2006-01-02 15:04:05.999999")), nil
	case Expression:
		if nilExpression(v) {
			return "", fmt.Errorf("%w: nil schema expression", ErrTypeConversion)
		}
		return Translate(d, v).SQL(&ValueBinder{})
	case float32:
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return "", fmt.Errorf("%w: non-finite schema default", ErrTypeConversion)
		}
		f, _ := strconv.ParseFloat(strconv.FormatFloat(float64(v), 'g', -1, 32), 64)
		return phpfmt.FloatString(f), nil
	}
	if s, ok := scalarOf(value); ok {
		switch t := s.(type) {
		case bool:
			if t {
				return "TRUE", nil
			}
			return "FALSE", nil
		case int64:
			return strconv.FormatInt(t, 10), nil
		case uint64:
			return strconv.FormatUint(t, 10), nil
		case float64:
			if math.IsNaN(t) || math.IsInf(t, 0) {
				return "", fmt.Errorf("%w: non-finite schema default", ErrTypeConversion)
			}
			return phpfmt.FloatString(t), nil
		case string:
			if t == "0" || (phpNumericString.MatchString(t) &&
				!strings.Contains(t, ",") && !strings.HasPrefix(t, "0") && !strings.Contains(t, "e")) {
				return t, nil
			}
			return d.Quote(t), nil
		}
	}
	if s, ok := value.(fmt.Stringer); ok {
		return d.Quote(s.String()), nil
	}
	return "", fmt.Errorf("%w: %T has no SQL literal form", ErrTypeConversion, value)
}
