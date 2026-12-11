package dbtest

import (
	"fmt"
	"reflect"
	"strconv"
)

// ScanValues stores values (as a Statement returns them) in dest, which
// are pointers, converting integers, floats and booleans that a driver
// returns as text (MySQL's text protocol) or as another numeric kind.
func ScanValues(values []any, dest ...any) error {
	if len(values) != len(dest) {
		return fmt.Errorf("%d values for %d destinations", len(values), len(dest))
	}
	for i, v := range values {
		d := reflect.ValueOf(dest[i]).Elem()
		if v == nil {
			d.SetZero()
			continue
		}
		src := reflect.ValueOf(v)
		if src.Type().AssignableTo(d.Type()) {
			d.Set(src)
			continue
		}
		text := fmt.Sprint(v)
		switch d.Kind() {
		case reflect.String:
			d.SetString(text)
		case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
			n, err := strconv.ParseInt(text, 10, 64)
			if err != nil {
				return fmt.Errorf("value %d: %w", i, err)
			}
			d.SetInt(n)
		case reflect.Float32, reflect.Float64:
			f, err := strconv.ParseFloat(text, 64)
			if err != nil {
				return fmt.Errorf("value %d: %w", i, err)
			}
			d.SetFloat(f)
		case reflect.Bool:
			b, err := strconv.ParseBool(text)
			if err != nil {
				return fmt.Errorf("value %d: %w", i, err)
			}
			d.SetBool(b)
		default:
			return fmt.Errorf("value %d: cannot store %T in %s", i, v, d.Type())
		}
	}
	return nil
}
