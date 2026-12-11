package database

import (
	"fmt"
	"io"
	"math"
	"regexp"

	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/utility"
)

// conversionError is the error of a type that cannot convert value.
func conversionError(value any, to string) error {
	return fmt.Errorf("%w: value `%v` of type `%T` to %s", ErrTypeConversion, value, value, to)
}

// StringType is text: CakePHP's StringType, built for "string", "text",
// "char" and the names of types gocake reads as text ("inet", "point").
type StringType struct {
	NamedType
}

// NewStringType builds a StringType named name.
func NewStringType(name string) *StringType {
	return &StringType{NamedType: NewNamedType(name)}
}

// ToDatabase writes a string as it is, a fmt.Stringer as its String() and
// another scalar as PHP's (string) cast; nil is NULL. Anything else is an
// error.
func (t *StringType) ToDatabase(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	s, ok := phpString(value)
	if !ok {
		return nil, conversionError(value, "string")
	}
	return s, nil
}

// ToGo reads a value as a string; NULL is nil.
func (t *StringType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	s, ok := phpString(value)
	if !ok {
		return nil, conversionError(value, "string")
	}
	return s, nil
}

// Marshal converts request data to a string; nil, a list or a map is nil.
func (t *StringType) Marshal(value any) any {
	if value == nil {
		return nil
	}
	s, ok := phpString(value)
	if !ok {
		return nil
	}
	return s
}

// RequiresToGoCast is false: drivers already return text as strings.
func (t *StringType) RequiresToGoCast() bool { return false }

// IntegerType is a whole number, an int64 in Go: CakePHP's IntegerType,
// built for "integer", "biginteger", "smallinteger", "tinyinteger" and
// "year".
type IntegerType struct {
	NamedType
}

// NewIntegerType builds an IntegerType named name.
func NewIntegerType(name string) *IntegerType {
	return &IntegerType{NamedType: NewNamedType(name)}
}

// toInt64 is checkNumeric followed by PHP's (int) cast.
func (t *IntegerType) toInt64(value any) (int64, error) {
	if _, isBool := value.(bool); !isBool && !phpIsNumeric(value) {
		return 0, conversionError(value, "int")
	}
	n, ok := phpInt(value)
	if !ok {
		return 0, conversionError(value, "int")
	}
	return n, nil
}

// ToDatabase binds a number, numeric string or bool as an int64
// (truncated: "2.3" is 2); nil and "" are NULL. Other values, and
// numbers outside int64, are errors.
func (t *IntegerType) ToDatabase(value any, _ Driver) (any, error) {
	if value == nil || value == "" {
		return nil, nil
	}
	n, err := t.toInt64(value)
	if err != nil {
		return nil, err
	}
	return n, nil
}

// ToGo reads a value as an int64, as PHP's (int) cast: a string up to the
// end of its leading number. NULL is nil.
func (t *IntegerType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	n, ok := phpInt(value)
	if !ok {
		return nil, conversionError(value, "int")
	}
	return n, nil
}

// ManyToGo converts the fields of a row, which must be numeric.
func (t *IntegerType) ManyToGo(values map[string]any, fields []string, _ Driver) error {
	for _, f := range fields {
		v, ok := values[f]
		if !ok || v == nil {
			continue
		}
		n, err := t.toInt64(v)
		if err != nil {
			return err
		}
		values[f] = n
	}
	return nil
}

// Marshal converts a number or numeric string to an int64 ("1.25" is 1,
// "+0123.45e2" is 12345); anything else, booleans included, is nil.
func (t *IntegerType) Marshal(value any) any {
	if value == "" || !phpIsNumeric(value) {
		return nil
	}
	n, ok := phpInt(value)
	if !ok {
		return nil
	}
	return n
}

// FloatType is a floating point number, a float64 in Go: CakePHP's
// FloatType.
type FloatType struct {
	NamedType
	useLocaleParser bool
}

// NewFloatType builds a FloatType named name.
func NewFloatType(name string) *FloatType {
	return &FloatType{NamedType: NewNamedType(name)}
}

// UseLocaleParser enables or disables locale-aware string parsing in Marshal
// (CakePHP's useLocaleParser). Omitting enable turns locale parsing on.
func (t *FloatType) UseLocaleParser(enable ...bool) *FloatType {
	on := true
	if len(enable) > 0 {
		on = enable[0]
	}
	t.useLocaleParser = on
	return t
}

// ToDatabase binds a scalar as PHP's (float) cast ("some data" is 0);
// nil and "" are NULL. A list or map is an error (PHP casts an array to
// 1.0).
func (t *FloatType) ToDatabase(value any, _ Driver) (any, error) {
	if value == nil || value == "" {
		return nil, nil
	}
	f, ok := phpFloat(value)
	if !ok {
		return nil, conversionError(value, "float")
	}
	return f, nil
}

// ToGo reads a value as a float64; NULL is nil.
func (t *FloatType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	f, ok := phpFloat(value)
	if !ok {
		return nil, conversionError(value, "float")
	}
	return f, nil
}

// ManyToGo converts the fields of a row.
func (t *FloatType) ManyToGo(values map[string]any, fields []string, _ Driver) error {
	for _, field := range fields {
		v, ok := values[field]
		if !ok || v == nil {
			continue
		}
		f, isFloat := phpFloat(v)
		if !isFloat {
			return conversionError(v, "float")
		}
		values[field] = f
	}
	return nil
}

// decimalFormat is a number written with group or decimal separators of
// any locale, which Marshal keeps as text.
var decimalFormat = regexp.MustCompile(`^[0-9,. ]+$`)

// Marshal converts a number or numeric string to a float64. A string of
// digits, commas, dots and spaces ("1 230,73") is kept as it is, for a
// validator to read; anything else, "", NaN and the infinities ("1e400"
// too) are nil.
func (t *FloatType) Marshal(value any) any {
	if value == nil || value == "" {
		return nil
	}
	if s, ok := value.(string); ok && t.useLocaleParser {
		f, err := i18n.ParseLocalizedFloat(s, "")
		if err != nil {
			return nil
		}
		return f
	}
	if phpIsNumeric(value) {
		f, _ := phpFloat(value)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			// A value no database column should hold, and that JSON
			// cannot encode (gocake refuses what PHP's is_numeric takes).
			return nil
		}
		return f
	}
	if s, ok := value.(string); ok && decimalFormat.MatchString(s) {
		return s
	}
	return nil
}

// BoolType is a boolean: CakePHP's BoolType, built for "boolean".
type BoolType struct {
	NamedType
}

// NewBoolType builds a BoolType named name.
func NewBoolType(name string) *BoolType {
	return &BoolType{NamedType: NewNamedType(name)}
}

// ToDatabase binds true, false, the integers 1 and 0 and the strings "1"
// and "0" as a bool; nil is NULL. Anything else is an error.
func (t *BoolType) ToDatabase(value any, _ Driver) (any, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case bool:
		return v, nil
	case string:
		switch v {
		case "1":
			return true, nil
		case "0":
			return false, nil
		}
		return nil, conversionError(value, "bool")
	}
	if n, ok := scalarOf(value); ok {
		switch i := n.(type) {
		case int64:
			if i == 0 || i == 1 {
				return i == 1, nil
			}
		case uint64:
			if i == 0 || i == 1 {
				return i == 1, nil
			}
		}
	}
	return nil, conversionError(value, "bool")
}

// toBool reads a database value as a bool: a number or numeric string is
// true unless it is empty() (0, "0"; "0.0" is true, as in PHP), other
// text is true only for "true" in any case.
func (t *BoolType) toBool(value any) (bool, error) {
	if b, ok := value.(bool); ok {
		return b, nil
	}
	s, ok := scalarOf(value)
	if !ok {
		return false, conversionError(value, "bool")
	}
	if text, isText := s.(string); isText && !phpIsNumeric(text) {
		return equalFoldASCII(text, "true"), nil
	}
	return !phpEmpty(s), nil
}

// equalFoldASCII is strtolower($a) === $b for a lower-case b.
func equalFoldASCII(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		c := a[i]
		if 'A' <= c && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != b[i] {
			return false
		}
	}
	return true
}

// ToGo reads a value as a bool; NULL is nil.
func (t *BoolType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	b, err := t.toBool(value)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// ManyToGo converts the fields of a row.
func (t *BoolType) ManyToGo(values map[string]any, fields []string, _ Driver) error {
	for _, f := range fields {
		v, ok := values[f]
		if !ok || v == nil {
			continue
		}
		b, err := t.toBool(v)
		if err != nil {
			return err
		}
		values[f] = b
	}
	return nil
}

// Marshal converts request data as PHP's filter_var with
// FILTER_VALIDATE_BOOLEAN: "1", "true", "on", "yes" are true, "0",
// "false", "off", "no" false; "" and anything else are nil.
func (t *BoolType) Marshal(value any) any {
	if value == nil || value == "" {
		return nil
	}
	b, ok := phpFilterBool(value)
	if !ok {
		return nil
	}
	return b
}

// BinaryType is binary data: CakePHP's BinaryType, built for "binary".
// Where CakePHP reads a column into a stream resource, gocake reads it
// into a []byte; an io.Reader is passed through as PHP passes a resource.
type BinaryType struct {
	NamedType
}

// NewBinaryType builds a BinaryType named name.
func NewBinaryType(name string) *BinaryType {
	return &BinaryType{NamedType: NewNamedType(name)}
}

// ToDatabase binds the value as it is.
func (t *BinaryType) ToDatabase(value any, _ Driver) (any, error) {
	return value, nil
}

// ToGo reads a string or []byte as a new []byte; an io.Reader is kept,
// NULL is nil, anything else is an error.
func (t *BinaryType) ToGo(value any, _ Driver) (any, error) {
	switch v := value.(type) {
	case nil:
		return nil, nil
	case []byte:
		return append([]byte{}, v...), nil
	case string:
		return []byte(v), nil
	case io.Reader:
		return v, nil
	}
	return nil, fmt.Errorf("%w: unable to convert `%T` into binary", ErrTypeConversion, value)
}

// Marshal keeps request data as it is.
func (t *BinaryType) Marshal(value any) any { return value }

// UUIDType is a UUID kept as text: CakePHP's UuidType, built for "uuid"
// and "nativeuuid". New rows get a random (version 4) UUID.
type UUIDType struct {
	StringType
}

// NewUUIDType builds a UUIDType named name.
func NewUUIDType(name string) *UUIDType {
	return &UUIDType{StringType: StringType{NamedType: NewNamedType(name)}}
}

// ToDatabase writes the value as StringType does; nil, "" and false are
// NULL.
func (t *UUIDType) ToDatabase(value any, d Driver) (any, error) {
	if value == nil || value == "" || value == false {
		return nil, nil
	}
	return t.StringType.ToDatabase(value, d)
}

// NewID returns a new random UUID.
func (t *UUIDType) NewID() any { return utility.UUID() }

// Marshal converts request data to a string; nil, "", a list or a map is
// nil.
func (t *UUIDType) Marshal(value any) any {
	if value == "" {
		return nil
	}
	return t.StringType.Marshal(value)
}
