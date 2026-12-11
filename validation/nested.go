package validation

import (
	"cmp"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
)

// AddNested validates one submitted record with child.
func (v *Validator) AddNested(field string, child *Validator, opts ...Option) *Validator {
	return v.addNested(field, child, false, opts)
}

// AddNestedMany validates each submitted row and preserves its key in the errors.
func (v *Validator) AddNestedMany(field string, child *Validator, opts ...Option) *Validator {
	return v.addNested(field, child, true, opts)
}

type recordEntry struct {
	key   any
	value any
}

func recordEntries(value any) ([]recordEntry, bool) {
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Array, reflect.Slice:
		entries := make([]recordEntry, rv.Len())
		for i := range entries {
			entries[i] = recordEntry{i, rv.Index(i).Interface()}
		}
		return entries, true
	case reflect.Map:
		var entries []recordEntry
		for it := rv.MapRange(); it.Next(); {
			key := it.Key().Interface()
			k := reflect.ValueOf(key)
			switch {
			case k.Kind() == reflect.String:
				text := k.String()
				key = text
				if n, err := strconv.Atoi(text); err == nil && strconv.Itoa(n) == text {
					key = n
				}
			case k.CanInt():
				key = int(k.Int())
			case k.CanUint():
				n := k.Uint()
				if n > math.MaxInt {
					return nil, false
				}
				key = int(n)
			default:
				return nil, false
			}
			entries = append(entries, recordEntry{key, it.Value().Interface()})
		}
		// Go maps have no submission order. Keep numeric row indexes in
		// ascending order and named rows in lexical order.
		slices.SortFunc(entries, func(a, b recordEntry) int {
			i, ai := a.key.(int)
			j, bi := b.key.(int)
			switch {
			case ai && bi:
				return cmp.Compare(i, j)
			case ai:
				return -1
			case bi:
				return 1
			default:
				return cmp.Compare(a.key.(string), b.key.(string))
			}
		})
		return entries, true
	}
	return nil, false
}

func (v *Validator) nestedRecord(value any, parent *Context, index any) (FieldErrors, bool) {
	data, ok := value.(map[string]any)
	if !ok {
		entries, valid := recordEntries(value)
		if !valid {
			return nil, false
		}
		data = make(map[string]any, len(entries))
		for _, e := range entries {
			data[fmt.Sprint(e.key)] = e.value
		}
	}
	errors := v.validate(data, parent.NewRecord, nil, parent, index, parent.ctx, nil)
	var result FieldErrors
	for _, field := range v.fields {
		if details, ok := errors[field]; ok {
			result = append(result, RuleError{Rule: field, Children: &details})
		}
	}
	return result, true
}

func (v *Validator) addNested(field string, child *Validator, many bool, opts []Option) *Validator {
	if child == nil {
		panic("validation: nil nested validator")
	}
	o := collect(opts)
	check := func(value any, ctx *Context) (bool, FieldErrors) {
		if !many {
			details, valid := child.nestedRecord(value, ctx, nil)
			return valid && len(details) == 0, details
		}
		entries, valid := recordEntries(value)
		if !valid {
			return false, nil
		}
		var details FieldErrors
		for _, entry := range entries {
			fields, ok := child.nestedRecord(entry.value, ctx, entry.key)
			if !ok {
				return false, nil
			}
			if len(fields) > 0 {
				details = append(details, RuleError{Rule: fmt.Sprint(entry.key), Children: &fields})
			}
		}
		return len(details) == 0, details
	}
	v.Field(field).Add("_nested", Rule{nested: check, On: o.when, Message: o.message})
	return v
}
