package orm

import (
	"fmt"
	"reflect"
)

// IDConversionError is returned when an id in request data's "_ids" does
// not convert to the type of the target's primary key, the
// InvalidArgumentException CakePHP's type throws while
// Marshaller::_loadAssociatedByIds binds it. NewEntity and PatchEntity do
// not return it for an entity that is an ErrorHolder: they put its message
// on the association's property instead (rule "_ids"), so that request
// data gives a validation error rather than a server error, and Save
// refuses the entity.
type IDConversionError struct {
	Value any          // the id as the request gave it
	Type  reflect.Type // the type of the target's primary key field
}

func (e *IDConversionError) Error() string {
	return fmt.Sprintf("Cannot convert value `%v` of type `%s` to %s", e.Value, debugTypeOf(e.Value), keyTypeName(e.Type))
}

// debugTypeOf names the type of a request value as PHP's get_debug_type
// names the PHP value it would be.
func debugTypeOf(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case bool:
		return "bool"
	case float32, float64:
		return "float"
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return "int"
	case []any, map[string]any:
		return "array"
	}
	return reflect.TypeOf(v).String()
}

// keyTypeName names a key field's type as CakePHP's database types name
// what they convert to (IntegerType: "int").
func keyTypeName(t reflect.Type) string {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "int"
	case reflect.Float32, reflect.Float64:
		return "float"
	case reflect.String:
		return "string"
	}
	return t.String()
}

// requestKeys converts the primary keys request data names to the type of
// a target's key fields and collects the ones to read from the database:
// the one way mergeMany, marshalRows and loadByIDs key request ids, so
// that "05", " 5" and 5 name the same row and a key that cannot be one
// is an *IDConversionError instead of a database error. Supports both
// single-column and composite primary keys.
type requestKeys struct {
	keyTypes []reflect.Type
	texts    []string // the keys to query, as entityKey compares them
	values   []any    // the converted keys to query (scalar or []any tuple), parallel to texts
	seen     map[string]bool
}

// newRequestKeys returns the request keys of target's primary key.
func newRequestKeys[T any](target *Table[T]) (*requestKeys, error) {
	keyTypes, err := keyFieldTypes(target)
	if err != nil {
		return nil, err
	}
	return &requestKeys{keyTypes: keyTypes, seen: map[string]bool{}}, nil
}

// add converts a single-column raw key and returns its text as entityKey gives it.
func (r *requestKeys) add(raw any) (string, error) {
	return r.addTuple([]any{raw})
}

// addTuple converts a slice of raw key values (one per primary key column)
// and returns their map key as entityKey gives it. A key where every column
// converts to the zero value (or a single-column zero key), and one added
// before, are not queried again.
func (r *requestKeys) addTuple(raws []any) (string, error) {
	if len(raws) != len(r.keyTypes) {
		return "", &IDConversionError{Value: raws}
	}
	vals := make([]any, len(raws))
	allZero := true
	for i, raw := range raws {
		if i >= len(r.keyTypes) {
			break
		}
		kt := r.keyTypes[i]
		key := reflect.New(kt).Elem()
		if err := marshalValue(key, raw, nil, nil, nil); err != nil {
			return "", &IDConversionError{Value: raw, Type: kt}
		}
		vals[i] = key.Interface()
		if key.Kind() == reflect.Pointer && !key.IsNil() {
			key = key.Elem()
		}
		if !key.IsZero() {
			allZero = false
		}
	}
	var text string
	if len(vals) == 1 {
		text = dataKey(vals[0])
	} else {
		text = tupleKey(vals)
	}
	if !allZero && !r.seen[text] {
		r.seen[text] = true
		r.texts = append(r.texts, text)
		r.values = append(r.values, filterValue(vals))
	}
	return text, nil
}

// query returns the converted keys added whose text keep accepts, in the
// order they were added; keep nil accepts all.
func (r *requestKeys) query(keep func(text string) bool) []any {
	var out []any
	for i, text := range r.texts {
		if keep == nil || keep(text) {
			out = append(out, r.values[i])
		}
	}
	return out
}
