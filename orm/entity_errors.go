package orm

import (
	"encoding/json"
	"reflect"
	"strconv"

	"github.com/gocake-dev/gocake/validation"
)

// EntityErrors are the validation errors of an entity together with
// those of the associated entities it holds, as CakePHP's
// Entity::getErrors returns them. Fields are the entity's own errors;
// Associated holds, for each association property with errors, the
// errors of the entity in it. A property holding a list has one entry per
// entity with errors, keyed by its index ("0", "1", ...), and no Fields.
//
// It encodes to JSON as CakePHP serializes the array:
//
//	{"name": {"_empty": "..."}, "product_detail": {"sku": {"unique": "..."}}}
type EntityErrors struct {
	Fields     validation.Errors
	Associated map[string]EntityErrors
}

// Empty reports whether there is no error, on the entity or on any
// entity it holds: !Entity::hasErrors().
func (e EntityErrors) Empty() bool {
	for _, fe := range e.Fields {
		if len(fe) > 0 {
			return false
		}
	}
	for _, a := range e.Associated {
		if !a.Empty() {
			return false
		}
	}
	return true
}

// MarshalJSON encodes the errors as one object: each field with errors
// maps rule names to messages, each property with errors maps to the
// errors of its entity (or of its entities, by index). A field's own
// errors win over a property of the same name, as PHP's `+` does in
// Entity::getErrors.
func (e EntityErrors) MarshalJSON() ([]byte, error) {
	out := make(map[string]any, len(e.Fields)+len(e.Associated))
	for name, a := range e.Associated {
		if !a.Empty() {
			out[name] = a
		}
	}
	for name, fe := range e.Fields {
		if len(fe) > 0 {
			out[name] = fe
		}
	}
	return json.Marshal(out)
}

// ErrorsOf returns the validation errors of entity (a pointer to an
// entity struct) and of the associated entities in its properties,
// Entity::getErrors. Entity.Errors has the entity's own only, since the
// embedded Entity cannot see the struct around it; this is what an
// application shows a client:
//
//	c.Set("errors", orm.ErrorsOf(product))
//
// An entity that holds itself through a cycle of properties is not read
// again inside itself.
func ErrorsOf(entity any) EntityErrors {
	return errorsOf(reflect.ValueOf(entity), map[entityRef]bool{})
}

// entityRef identifies an entity by address and type: a struct and its
// first field share an address.
type entityRef struct {
	addr uintptr
	typ  reflect.Type
}

// errorsOf is ErrorsOf for a pointer to an entity struct; seen holds the
// entities on the path from the outermost one.
func errorsOf(v reflect.Value, seen map[entityRef]bool) EntityErrors {
	var out EntityErrors
	if v.Kind() != reflect.Pointer || v.IsNil() || v.Elem().Kind() != reflect.Struct {
		return out
	}
	ref := entityRef{v.Pointer(), v.Type()}
	if seen[ref] {
		return out
	}
	seen[ref] = true
	defer delete(seen, ref)
	if h, ok := v.Interface().(ErrorHolder); ok {
		if errs := h.Errors(); len(errs) > 0 {
			out.Fields = errs
		}
	}
	info := infoOf(v.Elem().Type())
	if info.err != nil {
		return out
	}
	for _, p := range info.properties {
		pv := v.Elem().FieldByIndex(p.index)
		var nested EntityErrors
		if pv.Kind() == reflect.Slice {
			for i := range pv.Len() {
				item := pv.Index(i)
				if item.Kind() != reflect.Pointer {
					item = item.Addr()
				}
				if ie := errorsOf(item, seen); !ie.Empty() {
					if nested.Associated == nil {
						nested.Associated = map[string]EntityErrors{}
					}
					nested.Associated[strconv.Itoa(i)] = ie
				}
			}
		} else {
			if pv.Kind() != reflect.Pointer {
				pv = pv.Addr()
			}
			nested = errorsOf(pv, seen)
		}
		if nested.Empty() {
			continue
		}
		if out.Associated == nil {
			out.Associated = map[string]EntityErrors{}
		}
		out.Associated[p.column] = nested
	}
	if tr, ok := v.Interface().(Translatable); ok {
		if trans := tr.Translations(); len(trans) > 0 {
			var transErrs EntityErrors
			for lang, te := range trans {
				if ie := errorsOf(reflect.ValueOf(te), seen); !ie.Empty() {
					if transErrs.Associated == nil {
						transErrs.Associated = map[string]EntityErrors{}
					}
					transErrs.Associated[lang] = ie
				}
			}
			if !transErrs.Empty() {
				if out.Associated == nil {
					out.Associated = map[string]EntityErrors{}
				}
				out.Associated["_translations"] = transErrs
			}
		}
	}
	return out
}
