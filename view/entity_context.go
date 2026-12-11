package view

import (
	"reflect"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
)

// contextValue is EntityContext::val without a table: the value of the
// dotted field in the form's context (an entity, or a list of them). The
// path is walked through association properties, list indexes and map
// keys to the entity that holds the last segment ("author.name" reads
// the author's name, "comments.0.body" the first comment's body); a
// "x._ids" field gives the ids of the entities in x. ok is false when
// there is no value.
func contextValue(root any, field string) (any, bool) {
	if isNil(root) {
		return nil, false
	}
	parts := strings.Split(field, ".")
	holder, ok := pathEntity(root, parts)
	if !ok {
		return nil, false
	}
	last := parts[len(parts)-1]
	if last == "_ids" {
		return extractIDs(holder)
	}
	v, ok := contextProp(holder, last)
	if !ok || isNil(v) {
		return nil, false
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && rv.Elem().Kind() != reflect.Struct {
		return rv.Elem().Interface(), true
	}
	return v, true
}

// pathEntity is EntityContext::entity(path): the entity (or list or map)
// that holds the last segment of path. A leading root name (the
// pluralized entity type, as EntityContext's fallback table name: Articles
// for Article) is dropped. Walking stops at the first value that cannot
// be walked into. A missing or nil association before the last segment
// is the association's empty entity in CakePHP (newEmptyEntity), which
// has no values; here ok is false.
func pathEntity(root any, parts []string) (any, bool) {
	list := isList(root)
	if len(parts) == 1 {
		return root, !list
	}
	if parts[0] == rootName(root) {
		parts = parts[1:]
	}
	holder := root
	for i, prop := range parts {
		next, _ := contextProp(holder, prop)
		isLast := i == len(parts)-1
		if !isLast && isNil(next) && prop != "_ids" {
			return nil, false
		}
		if isLast || !walkable(next) {
			return holder, true
		}
		holder = next
	}
	return holder, true
}

// contextErrors is EntityContext::error: the errors of the dotted field
// in the form's context. A one-segment field's are the root entity's. A
// longer path (a leading root name dropped) is walked to the leaf entity
// (leafEntity), which is asked for the errors of the rest of the path
// joined with dots and, failing those, of the last segment: author.name
// reads the author's "name" errors, comments.0.body the first comment's
// "body" errors, never the root's. A path that cannot be walked, or whose
// leaf has no errors (it does not embed orm.Entity), has none.
func contextErrors(root any, field string) validation.FieldErrors {
	parts := strings.Split(field, ".")
	if len(parts) == 1 {
		if isList(root) {
			return nil
		}
		return entityErrors(root, field)
	}
	if parts[0] == rootName(root) {
		parts = parts[1:]
	}
	leaf, rest := leafEntity(root, parts)
	if len(rest) == 0 {
		return nil
	}
	if errs := entityErrors(leaf, strings.Join(rest, ".")); len(errs) > 0 {
		return errs
	}
	return entityErrors(leaf, parts[len(parts)-1])
}

// entityErrors is the errors of field on target when it is an entity
// that has errors (embeds orm.Entity), else none.
func entityErrors(target any, field string) validation.FieldErrors {
	e, ok := target.(fieldErrorer)
	if !ok || isNil(target) {
		return nil
	}
	return e.FieldErrors(field)
}

// leafEntity is EntityContext::leafEntity: the last entity found walking
// parts from root, and the part of the path from the segment that could
// not be walked into. Inside a list or map a value that is not an entity
// ends the walk at the segment before it (a list of scalars belongs to
// the entity holding the list). A path that walks to its end (it names
// an association, as "tags" from "tags._ids") gives the last entity and
// the parts after it, the association's name; CakePHP throws there and
// has no errors, which gocake keeps only when nothing follows the entity.
func leafEntity(root any, parts []string) (any, []string) {
	holder, leaf, after := root, root, 0
	for i, prop := range parts {
		next, _ := contextProp(holder, prop)
		nextEntity := isEntity(next)
		if !isEntity(holder) && !nextEntity {
			if i == 0 {
				return leaf, parts[len(parts)-1:]
			}
			return leaf, parts[i-1:]
		}
		if nextEntity {
			leaf, after = next, i+1
		}
		if !walkable(next) {
			return leaf, parts[i:]
		}
		holder = next
	}
	return leaf, parts[after:]
}

// isEntity reports whether v is an entity (a struct, or a pointer to
// one, other than a time), as opposed to a list, a map or a scalar.
func isEntity(v any) bool {
	return walkable(v) && !isList(v) && reflect.Indirect(reflect.ValueOf(v)).Kind() == reflect.Struct
}

// rootName is EntityContext's root name without a table: the plural of
// the entity's type name (of the first entity of a list).
func rootName(root any) string {
	v := reflect.ValueOf(root)
	if isList(root) {
		v = reflect.Indirect(v)
		if v.Len() == 0 {
			return ""
		}
		v = v.Index(0)
	}
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct || v.Type().Name() == "" {
		return ""
	}
	return utility.Pluralize(v.Type().Name())
}

// contextProp is EntityContext::_getProp: a struct entity's column,
// virtual field or association property, a list's element by index or a
// map's value by key. ok is false when target has none.
func contextProp(target any, key string) (any, bool) {
	v := reflect.ValueOf(target)
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil, false
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.Struct:
		if val, ok := orm.ColumnValue(target, key); ok {
			return val, true
		}
		return orm.PropertyValue(target, key)
	case reflect.Slice, reflect.Array:
		i, err := strconv.Atoi(key)
		if err != nil || i < 0 || i >= v.Len() {
			return nil, false
		}
		return v.Index(i).Interface(), true
	case reflect.Map:
		if v.Type().Key().Kind() != reflect.String {
			return nil, false
		}
		e := v.MapIndex(reflect.ValueOf(key).Convert(v.Type().Key()))
		if !e.IsValid() {
			return nil, false
		}
		return e.Interface(), true
	}
	return nil, false
}

// extractIDs is _extractMultiple with the default primary key: the "id"
// of each entity in the list.
func extractIDs(list any) (any, bool) {
	if !isList(list) {
		return nil, false
	}
	v := reflect.Indirect(reflect.ValueOf(list))
	ids := make([]any, 0, v.Len())
	for i := range v.Len() {
		if id, ok := orm.ColumnValue(v.Index(i).Interface(), "id"); ok && id != nil {
			ids = append(ids, id)
		}
	}
	return ids, true
}

// walkable reports whether a path can continue into v: an entity, a list
// or a map (PHP's is_iterable or EntityInterface).
func walkable(v any) bool {
	if isList(v) {
		return true
	}
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return false
		}
		rv = rv.Elem()
	}
	return rv.Kind() == reflect.Map || (rv.Kind() == reflect.Struct &&
		rv.Type() != reflect.TypeFor[time.Time]() &&
		rv.Type() != reflect.TypeFor[database.Date]() &&
		rv.Type() != reflect.TypeFor[database.TimeOfDay]())
}

// isList reports whether v is a slice or array (or a pointer to one),
// other than []byte, which is a value.
func isList(v any) bool {
	rv := reflect.ValueOf(v)
	for rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return false
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Slice:
		return rv.Type().Elem().Kind() != reflect.Uint8
	case reflect.Array:
		return true
	}
	return false
}

// isNil reports whether v is nil or a nil pointer, slice, map or
// interface.
func isNil(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return rv.IsNil()
	}
	return false
}
