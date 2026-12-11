package orm

import (
	"reflect"
	"slices"
)

// Visible returns the names of the columns, virtual fields and
// association properties of entity (a struct or a pointer to one) that
// are not hidden, Entity::getVisible: columns and virtual fields in the
// struct's order, then the properties. A field tagged json:"-" is hidden
// (see Table.HiddenFields); hiding is a property of the entity type, so
// that ToArray and encoding/json always leave out the same fields.
func Visible(entity any) []string {
	t := reflect.TypeOf(entity)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil
	}
	var out []string
	for _, f := range visibleFields(infoOf(t)) {
		out = append(out, f.column)
	}
	return out
}

// visibleFields lists the fields of an entity type that are not hidden,
// in Visible's order; none when the type is not an entity.
func visibleFields(info *entityInfo) []field {
	if info.err != nil {
		return nil
	}
	var out []field
	for _, f := range slices.Concat(info.columns, info.virtual, info.properties) {
		if !f.hidden {
			out = append(out, f)
		}
	}
	return out
}

// ToArray returns the visible fields of entity (a struct or a pointer to
// one) by name, Entity::toArray: a column's or virtual field's value as
// ColumnValue reads it, and associated entities as maps of their own, an
// association list as a []any of them. Entities inside a column's list
// or map (a []any or map[string]any holding a pointer to a struct that
// embeds Entity) become maps too; other values are kept as they are. A
// nil entity gives nil. The joined entities Matching read are under
// "_matchingData", by alias, when there are any. An entity met again inside itself (a cycle
// through association properties) is nil there, where CakePHP would
// recurse without end.
func ToArray(entity any) map[string]any {
	m, _ := entityArray(reflect.ValueOf(entity), map[uintptr]bool{}).(map[string]any)
	return m
}

// entityArray is ToArray for v (an entity or a pointer to one); onPath
// holds the pointers of the entities being converted around it.
func entityArray(v reflect.Value, onPath map[uintptr]bool) any {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		if v.Kind() == reflect.Pointer {
			p := v.Pointer()
			if onPath[p] {
				return nil
			}
			onPath[p] = true
			defer delete(onPath, p)
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.Struct {
		return nil
	}
	info := infoOf(v.Type())
	if info.err != nil {
		return nil
	}
	out := map[string]any{}
	for _, f := range visibleFields(info) {
		fv := v.FieldByIndex(f.index)
		if slices.ContainsFunc(info.properties, func(p field) bool { return p.column == f.column }) {
			out[f.column] = propertyArray(fv, onPath)
			continue
		}
		out[f.column] = valueArray(reflect.ValueOf(valueOf(fv)), onPath)
	}
	if m := info.matching; m != nil && !m.hidden {
		if data := matchingArray(v.FieldByIndex(m.index), onPath); data != nil {
			out[MatchingProperty] = data
		}
	}
	var pv reflect.Value
	if v.CanAddr() {
		pv = v.Addr()
	} else {
		p := reflect.New(v.Type())
		p.Elem().Set(v)
		pv = p
	}
	if tr, ok := pv.Interface().(Translatable); ok {
		if loc := tr.Locale(); loc != "" {
			out["_locale"] = loc
		}
		if trans := tr.Translations(); trans != nil {
			out["_translations"] = valueArray(reflect.ValueOf(trans), onPath)
		}
	}
	return out
}

// propertyArray converts the value of an association property: an
// entity, a pointer to one, or a list of either.
func propertyArray(v reflect.Value, onPath map[uintptr]bool) any {
	if v.Kind() != reflect.Slice {
		return entityArray(v, onPath)
	}
	if v.IsNil() {
		return nil
	}
	list := make([]any, v.Len())
	for i := range list {
		list[i] = entityArray(v.Index(i), onPath)
	}
	return list
}

// trackedEntityType is the type of a pointer to a struct that embeds
// Entity, the Go counterpart of PHP's EntityInterface.
var trackedEntityType = reflect.TypeFor[DirtyTracker]()

// valueArray converts the value of a column or virtual field: lists and
// maps whose elements are interfaces have the entities among them
// converted; everything else is returned as it is.
func valueArray(v reflect.Value, onPath map[uintptr]bool) any {
	if !v.IsValid() {
		return nil
	}
	switch {
	case v.Kind() == reflect.Interface && !v.IsNil():
		return valueArray(v.Elem(), onPath)
	case v.Kind() == reflect.Pointer && v.Type().Implements(trackedEntityType) && v.Type().Elem().Kind() == reflect.Struct:
		return entityArray(v, onPath)
	case v.Kind() == reflect.Slice && v.Type().Elem().Kind() == reflect.Interface && !v.IsNil():
		list := make([]any, v.Len())
		for i := range list {
			list[i] = valueArray(v.Index(i), onPath)
		}
		return list
	case v.Kind() == reflect.Map && v.Type().Key().Kind() == reflect.String && v.Type().Elem().Kind() == reflect.Interface && !v.IsNil():
		m := make(map[string]any, v.Len())
		iter := v.MapRange()
		for iter.Next() {
			m[iter.Key().String()] = valueArray(iter.Value(), onPath)
		}
		return m
	}
	return v.Interface()
}
