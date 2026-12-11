package cakehash

import (
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// isArray reports whether v is what PHP calls an array: a slice, array or
// map Hash can read. A Container is an object, not an array.
func isArray(v any) bool {
	if _, ok := v.(Container); ok {
		return false
	}
	return isContainer(v)
}

// isList reports whether v is a slice or an array, so that a result built
// from it is a []any again when its keys are 0..n-1.
func isList(v any) bool {
	if v == nil {
		return false
	}
	k := reflect.ValueOf(v).Kind()
	return k == reflect.Slice || k == reflect.Array
}

// noElements is PHP's !$data for the data a function reads: true when it
// yields no element (an empty container, nil or a scalar).
func noElements(v any) bool {
	for range each(v) {
		return false
	}
	return true
}

// toMap copies the elements of a container into a new map.
func toMap(v any) map[string]any {
	m := map[string]any{}
	for k, x := range each(v) {
		m[k] = x
	}
	return m
}

// phpNumber reads v as a PHP int or float.
func phpNumber(v any) (i int64, f float64, isInt, ok bool) {
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int(), float64(rv.Int()), true, true
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		u := rv.Uint()
		if u > math.MaxInt64 {
			return 0, float64(u), false, true
		}
		return int64(u), float64(u), true, true
	case reflect.Float32, reflect.Float64:
		return 0, rv.Float(), false, true
	}
	return 0, 0, false, false
}

// phpString reads v as a PHP string (any string kind).
func phpString(v any) (string, bool) {
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.String {
		return rv.String(), true
	}
	return "", false
}

// phpBool is PHP's (bool) cast.
func phpBool(v any) bool {
	if v == nil {
		return false
	}
	if b, ok := v.(bool); ok {
		return b
	}
	if rv := reflect.ValueOf(v); rv.Kind() == reflect.Bool {
		return rv.Bool()
	}
	if _, f, _, ok := phpNumber(v); ok {
		return f != 0
	}
	if s, ok := phpString(v); ok {
		return truthy(s)
	}
	if isArray(v) {
		return !noElements(v)
	}
	return true
}

// isNumericValue is PHP's is_numeric.
func isNumericValue(v any) bool {
	if _, _, _, ok := phpNumber(v); ok {
		return true
	}
	s, ok := phpString(v)
	return ok && isNumeric(s)
}

// looseEqual is PHP 8's ==. Arrays are equal when they have the same keys
// with loosely equal values; other values PHP compares as objects are
// compared with reflect.DeepEqual.
func looseEqual(a, b any) bool {
	if isBool(a) || isBool(b) {
		return phpBool(a) == phpBool(b)
	}
	if a == nil || b == nil {
		other := a
		if a == nil {
			other = b
		}
		if s, ok := phpString(other); ok {
			return s == ""
		}
		return !phpBool(other)
	}
	if isArray(a) || isArray(b) {
		if !isArray(a) || !isArray(b) {
			return false
		}
		n := 0
		for k, x := range each(a) {
			y, ok := lookup(b, k)
			if !ok || !looseEqual(x, y) {
				return false
			}
			n++
		}
		for range each(b) {
			n--
		}
		return n == 0
	}
	ai, af, aInt, aNum := phpNumber(a)
	bi, bf, bInt, bNum := phpNumber(b)
	as, aStr := phpString(a)
	bs, bStr := phpString(b)
	switch {
	case aNum && bNum:
		if aInt && bInt {
			return ai == bi
		}
		return af == bf
	case aStr && bStr:
		if isNumeric(as) && isNumeric(bs) {
			return numericCompare(as, bs) == 0
		}
		return as == bs
	case aNum && bStr:
		return numberStringEqual(af, ai, aInt, bs)
	case aStr && bNum:
		return numberStringEqual(bf, bi, bInt, as)
	}
	return reflect.DeepEqual(a, b)
}

// numberStringEqual is PHP 8's number == string: numerically when the
// string is numeric, else the number as a string against the string.
func numberStringEqual(f float64, i int64, isInt bool, s string) bool {
	if isNumeric(s) {
		x, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		return err == nil && x == f
	}
	if isInt {
		return strconv.FormatInt(i, 10) == s
	}
	return phpfmt.FloatString(f) == s
}

// isPHPScalarKind reports whether v is of a kind PHP holds as a string,
// int, float or bool, whatever its Go type's name.
func isPHPScalarKind(v any) bool {
	if _, ok := phpString(v); ok {
		return true
	}
	if _, _, _, ok := phpNumber(v); ok {
		return true
	}
	return isBool(v)
}

// isScalar reports whether v is a value PHP casts to a string: one of a
// scalar kind, bytes, or a fmt.Stringer that is not a container.
func isScalar(v any) bool {
	if v == nil {
		return false
	}
	if isPHPScalarKind(v) {
		return true
	}
	if _, ok := phpfmt.Bytes(v); ok {
		return true
	}
	_, ok := v.(fmt.Stringer)
	return ok && !isContainer(v)
}

func isBool(v any) bool {
	if v == nil {
		return false
	}
	return reflect.ValueOf(v).Kind() == reflect.Bool
}
