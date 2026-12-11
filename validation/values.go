package validation

import (
	"reflect"
	"slices"
	"unicode/utf8"
)

// Boolean recognizes CakePHP's boolean form values. An explicit list replaces the defaults.
func Boolean(check any, values ...any) bool {
	if values == nil {
		values = []any{true, false, 1, 0, "1", "0"}
	}
	return matchesValue(check, values)
}

// Truthy recognizes true, 1, and "1", or a caller's strict allow-list.
func Truthy(check any, values ...any) bool {
	if values == nil {
		values = []any{true, 1, "1"}
	}
	return matchesValue(check, values)
}

// Falsey recognizes false, 0, and "0", or a caller's strict allow-list.
func Falsey(check any, values ...any) bool {
	if values == nil {
		values = []any{false, 0, "0"}
	}
	return matchesValue(check, values)
}

func matchesValue(check any, values []any) bool {
	return slices.ContainsFunc(values, func(value any) bool { return same(check, value) })
}

// EqualTo compares the type and value of its arguments.
func EqualTo(check, other any) bool { return same(check, other) }

// CompareFields compares check with a field in the current record.
// A missing field fails even when the operator is inequality.
func CompareFields(check any, field string, op CompareOp, ctx *Context) bool {
	if ctx == nil {
		return false
	}
	other, ok := ctx.Data[field]
	return ok && Comparison(check, op, other)
}

// IsArray recognizes the indexed and keyed collections used for PHP arrays.
func IsArray(check any) bool {
	switch reflect.ValueOf(check).Kind() {
	case reflect.Array, reflect.Slice, reflect.Map:
		return true
	}
	return false
}

// IsScalar reports whether check is a string, number, or boolean.
func IsScalar(check any) bool { _, ok := scalarString(check); return ok }

// NumElements compares a collection's count with the requested bound.
func NumElements(check any, op CompareOp, count int) bool {
	if IsArray(check) {
		return Comparison(reflect.ValueOf(check).Len(), op, count)
	}
	if c, ok := check.(interface{ Count() int }); ok {
		v := reflect.ValueOf(c)
		return (v.Kind() != reflect.Pointer || !v.IsNil()) && Comparison(c.Count(), op, count)
	}
	return false
}

// ASCII compares byte length with UTF-8 character count as CakePHP does.
func ASCII(check any) bool {
	s, ok := check.(string)
	return ok && len(s) == utf8.RuneCountInString(s)
}

// UTF8 permits valid text in the basic multilingual plane. With extended
// enabled it also permits supplementary characters, including emoji.
func UTF8(check any, extended ...bool) bool {
	s, ok := check.(string)
	if !ok || !utf8.ValidString(s) {
		return false
	}
	if len(extended) > 0 && extended[0] {
		return true
	}
	for _, r := range s {
		if r > 0xffff {
			return false
		}
	}
	return true
}
