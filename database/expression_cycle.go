package database

import (
	"fmt"
	"reflect"
)

// expressionCycle checks expression ownership before recursive cloning or walks.
// Non-expression pointers (connections, types, result caches) are not children.
func expressionCycle(root Expression) error {
	active := make(map[uintptr]bool)
	var walk func(reflect.Value, int) error
	walk = func(v reflect.Value, depth int) error {
		if !v.IsValid() {
			return nil
		}
		if depth > 256 {
			return fmt.Errorf("%w: expression nesting exceeds 256", ErrInvalidQuery)
		}
		switch v.Kind() {
		case reflect.Interface:
			if !v.IsNil() {
				return walk(v.Elem(), depth+1)
			}
		case reflect.Pointer:
			if !v.Type().Implements(expressionType) || v.IsNil() {
				return nil
			}
			id := v.Pointer()
			if active[id] {
				return fmt.Errorf("%w: cyclic expression", ErrInvalidQuery)
			}
			active[id] = true
			defer delete(active, id)
			return walk(v.Elem(), depth+1)
		case reflect.Struct:
			for i := 0; i < v.NumField(); i++ {
				if err := walk(v.Field(i), depth+1); err != nil {
					return err
				}
			}
		case reflect.Slice, reflect.Array:
			for i := 0; i < v.Len(); i++ {
				if err := walk(v.Index(i), depth+1); err != nil {
					return err
				}
			}
		case reflect.Map:
			for it := v.MapRange(); it.Next(); {
				if err := walk(it.Value(), depth+1); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(reflect.ValueOf(root), 0)
}
