package orm

import (
	"database/sql/driver"
	"reflect"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/validation"
)

// Has reports whether entity (a struct or a pointer to one) has every one
// of the named fields: a column, a virtual field or an association
// property, Entity::has. A field holding nil or the zero value is still
// there, as a field set to null is in CakePHP; HasValue asks for a value.
func Has(entity any, fields ...string) bool {
	for _, f := range fields {
		if _, ok := fieldValue(entity, f); !ok {
			return false
		}
	}
	return true
}

// HasValue reports whether the named field of entity holds a value,
// Entity::hasValue: false when the entity has no such field, or the field
// is nil (a nil pointer, slice or map, or a column type whose Value is
// NULL, such as an sql.Null[T] that is not Valid), the empty string, or
// an empty list or map. Zero, false and "0" are values.
func HasValue(entity any, field string) bool {
	v, ok := fieldValue(entity, field)
	if !ok || isNilValue(v) {
		return false
	}
	if valuer, ok := v.(driver.Valuer); ok {
		// A column type that writes NULL (sql.Null[T] not Valid) holds
		// no value.
		if dv, err := valuer.Value(); err == nil && dv == nil {
			return false
		}
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.String, reflect.Slice, reflect.Map:
		return rv.Len() > 0
	}
	return true
}

// isList reports whether v is a slice or a map other than []byte: a value
// CakePHP's isModified always counts as changed, since PHP compares arrays
// of objects by identity.
func isList(v any) bool {
	switch reflect.ValueOf(v).Kind() {
	case reflect.Slice:
		_, bytes := v.([]byte)
		return !bytes
	case reflect.Map:
		return true
	}
	return false
}

// FieldErrorsAt returns the errors of the field at path, Entity::getError
// for a field: errors set under the path itself ("tags._ids", as
// SetFieldErrors keeps a dotted name whole), or else the errors of the
// last segment on the entity reached by following the others through
// association properties and list indexes ("comments.0.body",
// "author.email"). It is nil when the path leads nowhere.
func FieldErrorsAt(entity any, path string) validation.FieldErrors {
	if h, ok := entity.(ErrorHolder); ok {
		if errs := h.FieldErrors(path); len(errs) > 0 {
			return errs
		}
	}
	segments := strings.Split(path, ".")
	node, rest := walkErrorPath(reflect.ValueOf(entity), segments)
	if len(rest) != 1 || node.Kind() != reflect.Pointer {
		return nil
	}
	if h, ok := node.Interface().(ErrorHolder); ok {
		return h.FieldErrors(rest[0])
	}
	return nil
}

// ErrorsAt returns the errors of the associated entity or list of
// entities at path, Entity::getError for an association: "author" gives
// the errors of the entity in the author property and of those it holds,
// "comments" those of each comment with errors, by index, "comments.0"
// those of the first comment. It is empty when the path leads to no
// entity or list.
func ErrorsAt(entity any, path string) EntityErrors {
	node, rest := walkErrorPath(reflect.ValueOf(entity), strings.Split(path, "."))
	if len(rest) > 0 {
		return EntityErrors{}
	}
	if node.Kind() == reflect.Slice {
		var out EntityErrors
		for i := range node.Len() {
			if ie := errorsOf(entityPointer(node.Index(i)), map[entityRef]bool{}); !ie.Empty() {
				if out.Associated == nil {
					out.Associated = map[string]EntityErrors{}
				}
				out.Associated[strconv.Itoa(i)] = ie
			}
		}
		return out
	}
	return errorsOf(node, map[entityRef]bool{})
}

// entityPointer returns a pointer to the entity in v: v itself when it is
// a pointer, its address otherwise.
func entityPointer(v reflect.Value) reflect.Value {
	if v.Kind() == reflect.Pointer || !v.CanAddr() {
		return v
	}
	return v.Addr()
}

// walkErrorPath follows segments from v (a pointer to an entity) through
// association properties and list indexes, as Entity::_nestedErrors does,
// and returns where it stopped (a pointer to an entity or a list) and the
// segments it could not follow.
func walkErrorPath(v reflect.Value, segments []string) (reflect.Value, []string) {
	for len(segments) > 0 {
		var next reflect.Value
		switch {
		case v.Kind() == reflect.Pointer && !v.IsNil() && v.Elem().Kind() == reflect.Struct:
			info := infoOf(v.Elem().Type())
			for _, p := range info.properties {
				if p.column == segments[0] {
					next = v.Elem().FieldByIndex(p.index)
				}
			}
		case v.Kind() == reflect.Slice:
			if i, err := strconv.Atoi(segments[0]); err == nil && i >= 0 && i < v.Len() {
				next = v.Index(i)
			}
		}
		if !next.IsValid() || (next.Kind() == reflect.Pointer && next.IsNil()) {
			break
		}
		if next.Kind() != reflect.Slice {
			next = entityPointer(next)
		}
		v, segments = next, segments[1:]
	}
	return v, segments
}
