package orm

import (
	"maps"
	"reflect"
	"slices"

	"github.com/gocake-dev/gocake/validation"
)

// Entity is the state CakePHP's Entity keeps beside an entity's fields:
// the validation errors of each field and which fields are dirty. An entity struct embeds
// it to take part in validation and application rules:
//
//	type User struct {
//		orm.Entity
//		ID    int
//		Email string
//	}
//
// The embedded struct is not a column, has no exported fields (so it
// adds nothing to JSON), and its methods have pointer receivers, so *User
// is an ErrorHolder and a DirtyTracker. The zero value has no errors and
// no dirty field.
type Entity struct {
	errors validation.Errors
	dirty  map[string]bool
	// tracked is false until the entity is first cleaned (read by a
	// query, saved, or Clean): until then it was built in code (a struct
	// literal, NewEntity), and Save treats its non-zero fields as dirty
	// as well, as `new Entity([...])` marks the fields it is given.
	tracked bool
	// original holds the value a field had before PatchEntity or
	// SetColumnValue first changed it (Entity::$_original).
	original map[string]any
	// snapshot holds the column values last hydrated from or written to the
	// database so Table.Save can detect direct Go struct mutations on stored
	// entities without requiring explicit SetDirty calls.
	snapshot map[string]any
	// invalid holds values that failed validation or a rule and were not
	// patched in (Entity::$_invalid).
	invalid map[string]any
	// access holds the accessible rules set on this entity (SetAccess),
	// laid over its type's Accessible.
	access map[string]bool
	// unloaded holds the columns a query read the entity without (a
	// partial select): CakePHP's entity has no such property, so its
	// value is null, not the field's zero value. SetDirty(f, true) and
	// SetColumnValue load a field; Clean keeps the set.
	unloaded map[string]bool
	// locale is the entity's active translation locale ("_locale"), set
	// by TranslateBehavior when fetching or saving in a specific locale.
	locale string
	// translations maps locale codes to translated entities ("_translations"),
	// populated by TranslateBehavior's "translations" finder, marshalling,
	// or orm.Translation.
	translations map[string]any
}

// DirtyTracker is an entity that knows which fields were changed since it
// was read or saved: a pointer to a struct that embeds Entity. Go cannot
// see a plain assignment, so PatchEntity, NewEntity and SetColumnValue
// mark fields dirty, and code that assigns a field itself calls SetDirty
// when it matters: Save updates only the dirty columns of a stored
// entity (see Table.Save).
type DirtyTracker interface {
	IsDirty(field string) bool
	Dirty() []string
	SetDirty(field string, dirty bool)
	Clean()
}

// handBuilt reports whether e is a DirtyTracker that was never cleaned:
// built in code, not read from the database or saved.
func handBuilt(e any) bool {
	h, ok := e.(interface{ isTracked() bool })
	return ok && !h.isTracked()
}

func (e *Entity) isTracked() bool { return e.tracked }

// IsDirty reports whether the field (a column name) was changed,
// Entity::isDirty.
func (e *Entity) IsDirty(field string) bool { return e.dirty[field] }

// Dirty returns the dirty fields, sorted, Entity::getDirty.
func (e *Entity) Dirty() []string {
	return slices.Sorted(maps.Keys(e.dirty))
}

// SetDirty marks the field (a column name) as changed or not,
// Entity::setDirty. Marking it changed drops the field's errors and
// invalid value: they were about the value it had, and Save refuses an
// entity with errors. Marking it unchanged drops its original value, so
// the current value becomes the original.
func (e *Entity) SetDirty(field string, dirty bool) {
	if !dirty {
		delete(e.dirty, field)
		delete(e.original, field)
		delete(e.snapshot, field)
		return
	}
	if e.dirty == nil {
		e.dirty = map[string]bool{}
	}
	e.dirty[field] = true
	delete(e.unloaded, field)
	delete(e.errors, field)
	delete(e.invalid, field)
}

// Clean forgets the dirty fields, the errors, the invalid values and the
// original values, Entity::clean; Save calls it after writing the
// entity, and queries on the entities they read.
func (e *Entity) Clean() {
	e.tracked = true
	e.dirty = nil
	e.errors = nil
	e.invalid = nil
	e.original = nil
	e.snapshot = nil
}

// snapshotTracker is an entity that snapshots its hydrated/saved column
// values so Table.Save can detect direct Go struct field mutations.
type snapshotTracker interface {
	setSnapshot(snap map[string]any)
	snapshotOf(field string) (any, bool)
}

func (e *Entity) setSnapshot(snap map[string]any) { e.snapshot = snap }

func (e *Entity) snapshotOf(field string) (any, bool) {
	v, ok := e.snapshot[field]
	return v, ok
}

// setUnloaded records the columns a query did not read (nil: all were).
func (e *Entity) setUnloaded(columns map[string]bool) { e.unloaded = columns }

// isUnloaded reports whether the query that read the entity left the
// column out, and nothing has set it since.
func (e *Entity) isUnloaded(column string) bool { return e.unloaded[column] }

// markLoaded records that the column has a value set in code.
func (e *Entity) markLoaded(column string) { delete(e.unloaded, column) }

// Locale returns the entity's "_locale" value ("" when unset).
func (e *Entity) Locale() string { return e.locale }

// SetLocale sets the entity's "_locale" value and marks "_locale" dirty.
func (e *Entity) SetLocale(locale string) {
	e.locale = locale
	e.SetDirty("_locale", true)
}

// setLocaleClean sets the entity's "_locale" value without marking it dirty.
func (e *Entity) setLocaleClean(locale string) {
	e.locale = locale
	e.SetDirty("_locale", false)
}

// Translations returns the entity's "_translations" map (locale -> *E), or nil.
func (e *Entity) Translations() map[string]any { return e.translations }

// SetTranslations replaces the entity's "_translations" map and marks
// "_translations" dirty.
func (e *Entity) SetTranslations(m map[string]any) {
	e.translations = m
	e.SetDirty("_translations", true)
}

// setTranslationsClean sets the entity's "_translations" map without marking it dirty.
func (e *Entity) setTranslationsClean(m map[string]any) {
	e.translations = m
	e.SetDirty("_translations", false)
}

// loadTracker is an entity that records the columns a partial select
// left out: a pointer to a struct that embeds Entity.
type loadTracker interface {
	setUnloaded(columns map[string]bool)
	isUnloaded(column string) bool
	markLoaded(column string)
}

// columnLoaded reports whether the entity's column holds a value read or
// set, as opposed to the zero value of a column a partial select left
// out (a property a CakePHP entity does not have).
func columnLoaded(entity any, column string) bool {
	l, ok := entity.(loadTracker)
	return !ok || !l.isUnloaded(column)
}

// ErrorHolder is an entity that keeps validation errors: a pointer to a
// struct that embeds Entity. Tables with validators or rules need it.
type ErrorHolder interface {
	Errors() validation.Errors
	FieldErrors(field string) validation.FieldErrors
	SetErrors(errs validation.Errors, overwrite bool)
	SetFieldErrors(field string, errs validation.FieldErrors, overwrite bool)
	HasErrors() bool
}

// Errors returns a copy of the errors of every field, Entity::getErrors.
func (e *Entity) Errors() validation.Errors {
	out := make(validation.Errors, len(e.errors))
	for f, errs := range e.errors {
		if len(errs) > 0 {
			out[f] = append(validation.FieldErrors(nil), errs...)
		}
	}
	return out
}

// FieldErrors returns the errors of one field, Entity::getError.
func (e *Entity) FieldErrors(field string) validation.FieldErrors {
	return append(validation.FieldErrors(nil), e.errors[field]...)
}

// SetErrors sets the errors of several fields, Entity::setErrors: with
// overwrite each field's errors are replaced, otherwise they are merged
// into what the field has (a named rule replaces its earlier message).
func (e *Entity) SetErrors(errs validation.Errors, overwrite bool) {
	if e.errors == nil {
		e.errors = validation.Errors{}
	}
	for f, fe := range errs {
		if overwrite {
			e.errors[f] = append(validation.FieldErrors(nil), fe...)
			continue
		}
		e.errors[f] = e.errors[f].Merge(fe)
	}
}

// SetFieldErrors sets the errors of one field, Entity::setError.
func (e *Entity) SetFieldErrors(field string, errs validation.FieldErrors, overwrite bool) {
	e.SetErrors(validation.Errors{field: errs}, overwrite)
}

// HasErrors reports whether any field of the entity itself has an error,
// Entity::hasErrors(false); ErrorsOf(e).Empty() also reads the associated
// entities it holds.
func (e *Entity) HasErrors() bool {
	for _, errs := range e.errors {
		if len(errs) > 0 {
			return true
		}
	}
	return false
}

// holdsErrors reports whether *E is an ErrorHolder.
func holdsErrors[E any]() bool {
	return reflect.PointerTo(reflect.TypeFor[E]()).Implements(reflect.TypeFor[ErrorHolder]())
}
