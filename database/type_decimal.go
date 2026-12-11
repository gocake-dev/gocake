package database

import (
	"fmt"

	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// DecimalType is an exact number kept as text in Go, so that no digit is
// lost to a float64: CakePHP's DecimalType, built for "decimal".
type DecimalType struct {
	NamedType
	useLocaleParser bool
}

// NewDecimalType builds a DecimalType named name.
func NewDecimalType(name string) *DecimalType {
	return &DecimalType{NamedType: NewNamedType(name)}
}

// UseLocaleParser enables or disables locale-aware string parsing in Marshal
// (CakePHP's useLocaleParser). Omitting enable turns locale parsing on.
func (t *DecimalType) UseLocaleParser(enable ...bool) *DecimalType {
	on := true
	if len(enable) > 0 {
		on = enable[0]
	}
	t.useLocaleParser = on
	return t
}

// ToDatabase binds a number or numeric string as it is (a named number
// type as its kind: int64, uint64, float64 or string), and a
// fmt.Stringer whose text is numeric as that text; nil and "" are NULL.
// Anything else ("some data", a list) is an error.
func (t *DecimalType) ToDatabase(value any, _ Driver) (any, error) {
	if value == nil || value == "" {
		return nil, nil
	}
	if phpIsNumeric(value) {
		s, _ := scalarOf(value)
		return s, nil
	}
	if s, ok := value.(fmt.Stringer); ok {
		if text := s.String(); phpIsNumeric(text) {
			return text, nil
		}
	}
	return nil, conversionError(value, "a decimal")
}

// StatementValue binds a float64 as PHP's (string) cast writes it, 14
// significant digits (0.1234567890123456789 is "0.12345678901235"), as
// PDO::PARAM_STR does in CakePHP: a float in a condition then matches the
// row a float was saved to, instead of comparing all 17 digits. Other
// values are bound as they are.
func (t *DecimalType) StatementValue(value any) any {
	if f, ok := value.(float64); ok {
		return phpfmt.FloatString(f)
	}
	return value
}

// ToGo reads a value as its text (PHP's (string) cast: 3.14159 is
// "3.14159"); NULL is nil.
func (t *DecimalType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	s, ok := phpString(value)
	if !ok {
		return nil, conversionError(value, "a decimal")
	}
	return s, nil
}

// ManyToGo converts the fields of a row to text.
func (t *DecimalType) ManyToGo(values map[string]any, fields []string, d Driver) error {
	for _, f := range fields {
		v, ok := values[f]
		if !ok || v == nil {
			continue
		}
		s, err := t.ToGo(v, d)
		if err != nil {
			return err
		}
		values[f] = s
	}
	return nil
}

// Marshal converts a number or numeric string to its text (a float64 as
// PHP writes it: 1234567890123456789.2 is "1.2345678901235E+18", so
// decimals should arrive as strings). A string of digits, commas, dots
// and spaces ("1 230,73") is kept as it is, for a validator to read;
// anything else, and "", is nil.
func (t *DecimalType) Marshal(value any) any {
	if value == nil || value == "" {
		return nil
	}
	if s, ok := value.(string); ok && t.useLocaleParser {
		f, err := i18n.ParseLocalizedFloat(s, "")
		if err != nil {
			return nil
		}
		out, _ := phpString(f)
		return out
	}
	if phpIsNumeric(value) {
		s, _ := phpString(value)
		return s
	}
	if s, ok := value.(string); ok && decimalFormat.MatchString(s) {
		return s
	}
	return nil
}
