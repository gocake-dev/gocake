package orm

import (
	"maps"
	"reflect"
	"time"
)

// keepOriginal records value as the original of field unless the field
// already has one: the first change wins, as in Entity::patch.
func (e *Entity) keepOriginal(field string, value any) {
	if _, ok := e.original[field]; ok {
		return
	}
	if e.original == nil {
		e.original = map[string]any{}
	}
	e.original[field] = value
}

// HasOriginal reports whether the field was changed by PatchEntity or
// SetColumnValue since the entity was read, saved or cleaned, so that its
// value before the change is kept, Entity::hasOriginal. Original reads
// it; Original falling back to the current value is
// Entity::getOriginal($field, true), HasOriginal being false is what
// getOriginal($field, false) throws for.
func (e *Entity) HasOriginal(field string) bool {
	_, ok := e.original[field]
	return ok
}

// originalOf returns the recorded original of field.
func (e *Entity) originalOf(field string) (any, bool) {
	v, ok := e.original[field]
	return v, ok
}

// originalKeeper is an entity that embeds Entity: it keeps original
// values.
type originalKeeper interface {
	keepOriginal(field string, value any)
	originalOf(field string) (any, bool)
}

// valueOf returns a field's value as ColumnValue does: a pointer field is
// dereferenced, nil when it is nil.
func valueOf(fv reflect.Value) any {
	if fv.Kind() == reflect.Pointer && fv.IsNil() {
		return nil
	}
	return reflect.Indirect(fv).Interface()
}

// sameValue reports whether two field values are equal: times by
// instant, everything else deeply.
func sameValue(a, b any) bool {
	if ta, ok := a.(time.Time); ok {
		tb, ok := b.(time.Time)
		return ok && ta.Equal(tb)
	}
	if pa, ok := a.(*time.Time); ok {
		pb, ok := b.(*time.Time)
		return ok && (pa == nil) == (pb == nil) && (pa == nil || pa.Equal(*pb))
	}
	return reflect.DeepEqual(a, b)
}

// isNilValue reports whether v is nil or a nil pointer, slice or map:
// a field PHP's isset would call unset.
func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	switch rv := reflect.ValueOf(v); rv.Kind() {
	case reflect.Pointer, reflect.Slice, reflect.Map, reflect.Interface:
		return rv.IsNil()
	}
	return false
}

// fieldValue returns the value of a column, virtual field or association
// property of entity, Entity::get; ok is false when it has none.
func fieldValue(entity any, field string) (any, bool) {
	if v, ok := ColumnValue(entity, field); ok {
		return v, true
	}
	return PropertyValue(entity, field)
}

// Original returns the value field had before it was first changed since the
// entity was read, saved or cleaned, or its current value when it has not
// changed, Entity::getOriginal. ok is false when the entity has no such field.
//
// For stored entities (read from the database or saved), plain Go struct
// assignments (`article.Title = "x"`) are detected against the snapshot taken
// on hydration or save, just as PatchEntity and SetColumnValue changes are.
// For hand-built entities (never read or saved), only PatchEntity and
// SetColumnValue record an original because no prior database snapshot exists.
func Original(entity any, field string) (value any, ok bool) {
	if k, isKeeper := entity.(originalKeeper); isKeeper {
		if v, has := k.originalOf(field); has {
			if _, exists := fieldValue(entity, field); exists {
				return v, true
			}
		}
	}
	if st, hasSnap := entity.(snapshotTracker); hasSnap && !handBuilt(entity) {
		if v, has := st.snapshotOf(field); has {
			if _, exists := fieldValue(entity, field); exists {
				return v, true
			}
		}
	}
	return fieldValue(entity, field)
}

// OriginalValues returns the original value of every column, virtual
// field and association property of entity, keyed by column or property
// name, Entity::getOriginalValues: the recorded original where there is
// one, the current value elsewhere.
func OriginalValues(entity any) map[string]any {
	out := map[string]any{}
	for _, name := range fieldNames(entity) {
		out[name], _ = Original(entity, name)
	}
	return out
}

// fieldNames lists the columns, virtual fields and association
// properties of entity (a struct or a pointer to one).
func fieldNames(entity any) []string {
	t := reflect.TypeOf(entity)
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t == nil || t.Kind() != reflect.Struct {
		return nil
	}
	attrs, err := attributesOf(t)
	if err != nil {
		return nil
	}
	var names []string
	for _, f := range attrs {
		names = append(names, f.column)
	}
	for _, p := range infoOf(t).properties {
		names = append(names, p.column)
	}
	return names
}

// Extract returns the values of the named fields of entity,
// Entity::extract: a name the entity has no field for maps to nil. With
// onlyDirty, only the fields marked dirty are returned (none when the
// entity is not a DirtyTracker).
func Extract(entity any, fields []string, onlyDirty bool) map[string]any {
	d, tracks := entity.(DirtyTracker)
	out := map[string]any{}
	for _, f := range fields {
		if onlyDirty && (!tracks || !d.IsDirty(f)) {
			continue
		}
		out[f], _ = fieldValue(entity, f)
	}
	return out
}

// ExtractOriginal returns the original values of the named fields of
// entity, Entity::extractOriginal; names the entity has no field for are
// left out.
func ExtractOriginal(entity any, fields []string) map[string]any {
	out := map[string]any{}
	for _, f := range fields {
		if v, ok := Original(entity, f); ok {
			out[f] = v
		}
	}
	return out
}

// ExtractOriginalChanged returns the original values of those named
// fields whose current value differs from their recorded original or
// hydrated/saved snapshot, Entity::extractOriginalChanged.
func ExtractOriginalChanged(entity any, fields []string) map[string]any {
	out := map[string]any{}
	k, hasKeeper := entity.(originalKeeper)
	st, hasSnap := entity.(snapshotTracker)
	useSnap := hasSnap && !handBuilt(entity)
	if !hasKeeper && !useSnap {
		return out
	}
	for _, f := range fields {
		var original any
		var has bool
		if hasKeeper {
			original, has = k.originalOf(f)
		}
		if !has && useSnap {
			original, has = st.snapshotOf(f)
		}
		if !has {
			continue
		}
		current, exists := fieldValue(entity, f)
		if exists && !sameValue(original, current) {
			out[f] = original
		}
	}
	return out
}

// InvalidHolder is an entity that keeps the values that failed
// validation or an application rule (CakePHP's InvalidPropertyInterface):
// a pointer to a struct that embeds Entity. PatchEntity and NewEntity
// leave such a value out of the entity and keep it here, so an
// application can still show or log what was submitted.
type InvalidHolder interface {
	Invalid() map[string]any
	InvalidField(field string) any
	SetInvalid(fields map[string]any, overwrite bool)
	SetInvalidField(field string, value any)
}

// Invalid returns a copy of the invalid values by field,
// Entity::getInvalid; empty when there is none.
func (e *Entity) Invalid() map[string]any {
	out := maps.Clone(e.invalid)
	if out == nil {
		out = map[string]any{}
	}
	return out
}

// InvalidField returns the invalid value of field, or nil,
// Entity::getInvalidField.
func (e *Entity) InvalidField(field string) any {
	return e.invalid[field]
}

// SetInvalid records invalid values, Entity::setInvalid: with overwrite
// each replaces what its field had, otherwise a field keeps its first
// invalid value.
func (e *Entity) SetInvalid(fields map[string]any, overwrite bool) {
	if e.invalid == nil {
		e.invalid = map[string]any{}
	}
	for f, v := range fields {
		if _, has := e.invalid[f]; has && !overwrite {
			continue
		}
		e.invalid[f] = v
	}
}

// SetInvalidField records the invalid value of one field, replacing any
// it had, Entity::setInvalidField.
func (e *Entity) SetInvalidField(field string, value any) {
	if e.invalid == nil {
		e.invalid = map[string]any{}
	}
	e.invalid[field] = value
}
