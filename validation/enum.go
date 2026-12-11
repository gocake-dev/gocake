package validation

import (
	"reflect"
	"slices"
	"strconv"
)

// Backing is the set of Go types that can represent a backed enum case.
type Backing interface {
	~string | ~int | ~int8 | ~int16 | ~int32 | ~int64 | ~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64
}

// Enum reports whether check is one of the declared cases, or its backing value.
// Go cannot enumerate constants at runtime, so the caller supplies the cases.
func Enum[E Backing](check any, cases []E) bool {
	if value, ok := check.(E); ok {
		return slices.Contains(cases, value)
	}
	// A value of another enum type is never the backing scalar.
	rv := reflect.ValueOf(check)
	if !rv.IsValid() || rv.Type().PkgPath() != "" {
		return false
	}
	kind := reflect.TypeFor[E]().Kind()
	if kind == reflect.String {
		s, ok := check.(string)
		return ok && slices.ContainsFunc(cases, func(c E) bool { return reflect.ValueOf(c).String() == s })
	}
	var value reflect.Value
	switch rv.Kind() {
	case reflect.String:
		n, ok := numberOf(check)
		if !ok {
			return false
		}
		if n.isInt {
			value = reflect.ValueOf(n.i)
		} else {
			value = reflect.ValueOf(int64(n.f))
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		value = rv
	default:
		return false
	}
	// Decimal spellings compare signed and unsigned integers without narrowing to E.
	want := enumInteger(value)
	return slices.ContainsFunc(cases, func(c E) bool { return enumInteger(reflect.ValueOf(c)) == want })
}

func enumInteger(v reflect.Value) string {
	if v.CanInt() {
		return strconv.FormatInt(v.Int(), 10)
	}
	return strconv.FormatUint(v.Uint(), 10)
}

// EnumOnly accepts the listed subset of an enum's cases.
func EnumOnly[E Backing](check any, allowed []E) bool {
	if len(allowed) == 0 {
		panic("validation: at least one case is needed for EnumOnly")
	}
	return Enum(check, allowed)
}

// EnumExcept accepts any declared case other than the listed exceptions.
func EnumExcept[E Backing](check any, cases, except []E) bool {
	if len(except) == 0 {
		panic("validation: at least one case is needed for EnumExcept")
	}
	return Enum(check, cases) && !Enum(check, except)
}
