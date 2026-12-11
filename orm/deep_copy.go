package orm

import (
	"maps"
	"reflect"

	"github.com/gocake-dev/gocake/validation"
)

// deepCopy returns a copy of v that shares no pointer, slice or map with
// it: associated entities, _joinData, _matchingData, the Entity state of
// each entity (dirty fields, errors, original and invalid values,
// accessible rules) and the maps and lists of a row. The query cache
// copies what it stores and what it hands out with it (Query.Cache), so
// that no two callers ever hold the same entity: PHP's caches serialise.
// A pointer met twice is copied once, so shared and cyclic values keep
// their shape. Unexported fields of an application's own types are copied
// by value only (reflection cannot set them); functions and channels are
// shared.
func deepCopy[T any](v T) T {
	c := copier{seen: map[visit]reflect.Value{}}
	rv := reflect.ValueOf(&v).Elem()
	out := reflect.New(rv.Type()).Elem()
	out.Set(c.copy(rv))
	return out.Interface().(T)
}

// visit identifies a pointer, map or slice already copied: its address,
// type and (for slices) length (a struct and its first field share an
// address; a sub-slice and its parent share a base pointer).
type visit struct {
	ptr uintptr
	typ reflect.Type
	ln  int
}

type copier struct {
	seen map[visit]reflect.Value
}

var entityType = reflect.TypeFor[Entity]()

func (c *copier) copy(v reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return v
		}
		k := visit{ptr: v.Pointer(), typ: v.Type()}
		if p, ok := c.seen[k]; ok {
			return p
		}
		p := reflect.New(v.Type().Elem())
		c.seen[k] = p
		p.Elem().Set(c.copy(v.Elem()))
		return p
	case reflect.Map:
		if v.IsNil() {
			return v
		}
		k := visit{ptr: v.Pointer(), typ: v.Type()}
		if m, ok := c.seen[k]; ok {
			return m
		}
		m := reflect.MakeMapWithSize(v.Type(), v.Len())
		c.seen[k] = m
		for it := v.MapRange(); it.Next(); {
			m.SetMapIndex(c.copy(it.Key()), c.copy(it.Value()))
		}
		return m
	case reflect.Slice:
		if v.IsNil() {
			return v
		}
		if v.Len() == 0 {
			return reflect.MakeSlice(v.Type(), 0, 0)
		}
		k := visit{ptr: v.Pointer(), typ: v.Type(), ln: v.Len()}
		if s, ok := c.seen[k]; ok {
			return s
		}
		s := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		c.seen[k] = s
		for i := range v.Len() {
			s.Index(i).Set(c.copy(v.Index(i)))
		}
		return s
	case reflect.Array:
		a := reflect.New(v.Type()).Elem()
		for i := range v.Len() {
			a.Index(i).Set(c.copy(v.Index(i)))
		}
		return a
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		i := reflect.New(v.Type()).Elem()
		i.Set(c.copy(v.Elem()))
		return i
	case reflect.Struct:
		s := reflect.New(v.Type()).Elem()
		if v.Type() == entityType {
			e := v.Interface().(Entity)
			s.Set(reflect.ValueOf(e.copyState(c)))
			return s
		}
		s.Set(v)
		for i := range v.NumField() {
			if f := s.Field(i); f.CanSet() {
				f.Set(c.copy(v.Field(i)))
			}
		}
		return s
	}
	return v
}

// copyState is Entity with its maps copied, the values in them by c.
func (e Entity) copyState(c *copier) Entity {
	out := Entity{
		tracked:  e.tracked,
		dirty:    maps.Clone(e.dirty),
		access:   maps.Clone(e.access),
		unloaded: maps.Clone(e.unloaded),
		locale:   e.locale,
	}
	if e.errors != nil {
		out.errors = make(validation.Errors, len(e.errors))
		for f, errs := range e.errors {
			out.errors[f] = append(validation.FieldErrors(nil), errs...)
		}
	}
	out.original = c.copyValues(e.original)
	out.snapshot = c.copyValues(e.snapshot)
	out.invalid = c.copyValues(e.invalid)
	out.translations = c.copyValues(e.translations)
	return out
}

func (c *copier) copyValues(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	return c.copy(reflect.ValueOf(m)).Interface().(map[string]any)
}

// entityStateCloner detaches the embedded Entity's maps after a struct
// copy by value, so two entity copies never share dirty/error/original
// state.
type entityStateCloner interface {
	cloneState()
}

func (e *Entity) cloneState() {
	c := copier{seen: map[visit]reflect.Value{}}
	*e = e.copyState(&c)
}

// cloneEntityState detaches the embedded Entity maps of e (a pointer to
// an entity struct), if it embeds Entity.
func cloneEntityState(e any) {
	if c, ok := e.(entityStateCloner); ok {
		c.cloneState()
	}
}
