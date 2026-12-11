package database

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"strings"

	"github.com/gocake-dev/gocake/i18n"
	"github.com/gocake-dev/gocake/utility"
)

// ErrInvalidEnum is wrapped by the error NewEnumType returns for an enum
// whose cases cannot back a column (CakePHP's DatabaseException there).
var ErrInvalidEnum = errors.New("invalid enum")

// Enum is the constraint a Go enum type satisfies to be stored in a
// column: CakePHP's backed enum. E is a named string or integer type
// (its value is the case's backing value) whose EnumCases method lists
// every case, so that a value can be checked as PHP's Enum::from does.
//
//	type Priority int
//
//	const (
//		Low Priority = iota + 1
//		High
//	)
//
//	func (Priority) EnumCases() []database.EnumCase[Priority] {
//		return []database.EnumCase[Priority]{{Name: "Low", Value: Low}, {Name: "High", Value: High}}
//	}
type Enum[E any] interface {
	~string | ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32
	EnumCases() []EnumCase[E]
}

// EnumCase is one case of an Enum: its name (PHP's case name, which
// EnumLabel humanizes), its value, and optional Label, Context, and Domain
// (PHP's Label attribute).
type EnumCase[E any] struct {
	Name    string
	Value   E
	Label   string
	Context string
	Domain  string
}

// EnumLabeler is implemented by an enum with a label for each case
// (EnumLabelInterface); EnumLabel is the usual implementation.
type EnumLabeler interface {
	Label() string
}

// EnumLabel returns the translated label of an enum case, EnumLabelTrait::label:
// the case's Label, or else its name humanized ("PendingReview" is
// "Pending Review"), passed through i18n.Tdx with the case's Domain (default
// "default") and Context. A value that is not a case has no label ("").
func EnumLabel[E Enum[E]](c E) string {
	for _, ec := range c.EnumCases() {
		if ec.Value == c {
			label := ec.Label
			if label == "" {
				label = utility.Humanize(utility.Underscore(ec.Name), "_")
			}
			domain := ec.Domain
			if domain == "" {
				domain = "default"
			}
			return i18n.Tdx(domain, ec.Context, label)
		}
	}
	return ""
}

// EnumType stores an Enum in a column of its backing type: CakePHP's
// EnumType. ToGo and Marshal return the enum value (of the Go type E the
// type was built for); ToDatabase writes its backing value, a string or
// an int64.
type EnumType struct {
	NamedType
	goType    reflect.Type
	intBacked bool
	// cases maps a backing value (string or int64) to the case.
	cases map[any]any
}

// NewEnumType builds an EnumType named name for the enum E. Two cases
// with the same value are an error wrapping ErrInvalidEnum (PHP refuses
// them when it compiles the enum).
func NewEnumType[E Enum[E]](name string) (*EnumType, error) {
	var zero E
	t := &EnumType{NamedType: NewNamedType(name), goType: reflect.TypeOf(zero), cases: map[any]any{}}
	t.intBacked = t.goType.Kind() != reflect.String
	for _, c := range zero.EnumCases() {
		v := t.backingOf(reflect.ValueOf(c.Value))
		if _, dup := t.cases[v]; dup {
			return nil, fmt.Errorf("%w: unable to use enum `%s` for type `%s`, value `%v` belongs to two cases", ErrInvalidEnum, t.goType, name, v)
		}
		t.cases[v] = c.Value
	}
	return t, nil
}

// EnumTypeFrom builds an EnumType for E, registers it with SetType and
// returns its name ("enum-" and E's package path and name slugged),
// EnumType::from. Use the name as a column's type.
func EnumTypeFrom[E Enum[E]]() (string, error) {
	var zero E
	rt := reflect.TypeOf(zero)
	name := "enum-" + strings.ToLower(utility.Slug(rt.PkgPath()+"."+rt.Name()))
	t, err := NewEnumType[E](name)
	if err != nil {
		return "", err
	}
	SetType(name, t)
	return name, nil
}

// EnumGoType is the Go type of the enum (getEnumClassName).
func (t *EnumType) EnumGoType() reflect.Type { return t.goType }

// backingOf returns the backing value of an enum-typed value.
func (t *EnumType) backingOf(rv reflect.Value) any {
	switch rv.Kind() {
	case reflect.String:
		return rv.String()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return u // a ~uint case past int64 is written as uint64
		}
		return int64(u)
	default:
		return rv.Int()
	}
}

// backingKind is the name of the backing type in messages, as PHP's.
func (t *EnumType) backingKind() string {
	if t.intBacked {
		return "int"
	}
	return "string"
}

// plainBacking returns value as a backing value when it is a plain
// (unnamed) Go string or integer of the enum's backing kind, as PHP's
// Enum::from accepts under strict types; a string is first read as an
// integer for an int-backed enum, as EnumType does with filter_var.
func (t *EnumType) plainBacking(value any) (any, bool) {
	if b, ok := value.([]byte); ok {
		value = string(b)
	}
	rv := reflect.ValueOf(value)
	if rv.Type().PkgPath() != "" {
		return nil, false
	}
	switch rv.Kind() {
	case reflect.String:
		if !t.intBacked {
			return rv.String(), true
		}
		return phpFilterInt(rv.String())
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), t.intBacked
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return nil, false
		}
		return int64(u), t.intBacked
	}
	return nil, false
}

// from is PHP's Enum::from: the case for a value, or an error.
func (t *EnumType) from(value any) (any, error) {
	if rv := reflect.ValueOf(value); rv.Type() == t.goType {
		if c, ok := t.cases[t.backingOf(rv)]; ok {
			return c, nil
		}
		return nil, fmt.Errorf("%w: `%v` is not a valid value for `%s`", ErrTypeConversion, value, t.goType)
	}
	b, ok := t.plainBacking(value)
	if !ok {
		return nil, fmt.Errorf("%w: given value `%v` of type `%T` does not match associated `%s` backed enum in `%s`",
			ErrTypeConversion, value, value, t.backingKind(), t.goType)
	}
	if c, ok := t.cases[b]; ok {
		return c, nil
	}
	return nil, fmt.Errorf("%w: `%v` is not a valid value for `%s`", ErrTypeConversion, value, t.goType)
}

// ToDatabase writes a case, or a plain value naming one, as its backing
// value (string or int64); nil is NULL. A value that is not a case is an
// error wrapping ErrTypeConversion. Unlike PHP, a value of the enum's Go
// type is checked too, since Go lets any value of the type be made.
func (t *EnumType) ToDatabase(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	c, err := t.from(value)
	if err != nil {
		return nil, err
	}
	return t.backingOf(reflect.ValueOf(c)), nil
}

// ToGo reads a column value as its case; NULL is nil. A value that is
// not a case is an error wrapping ErrTypeConversion (PHP's ValueError).
func (t *EnumType) ToGo(value any, _ Driver) (any, error) {
	if value == nil {
		return nil, nil
	}
	return t.from(value)
}

// Marshal reads request data as a case: a case, or a value naming one
// (for an int-backed enum a numeric string is cast to an integer, "1.5"
// to 1, and "" is nil). Anything else is nil.
func (t *EnumType) Marshal(value any) any {
	if value == nil {
		return nil
	}
	if t.intBacked && reflect.TypeOf(value).PkgPath() == "" {
		if value == "" {
			return nil
		}
		if phpIsNumeric(value) {
			if n, ok := phpInt(value); ok {
				value = n
			}
		}
	}
	c, err := t.from(value)
	if err != nil {
		return nil
	}
	return c
}
