package orm

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"

	"github.com/gocake-dev/gocake/validation"
)

// DefaultValidator is the name of the validator NewEntity and
// PatchEntity use, CakePHP's 'default'.
const DefaultValidator = "default"

// ErrMissingValidator is returned by Table.Validator for a name that has
// no validator.
var ErrMissingValidator = errors.New("validator is not defined")

// SetValidator gives the table the validator called name, CakePHP's
// Table::setValidator (or a validation<Name> method). The "default"
// validator checks request data in NewEntity and PatchEntity. Call it
// when the table is set up; the entity type must embed Entity to receive
// the errors, and a table whose entity does not is a programming error
// that panics. Model.buildValidator is dispatched for v the first time it
// is used (see Validator), even when it replaces a validator that was
// built: gocake has no validation<Name> methods, so SetValidator is where
// an application builds its validators.
func (t *Table[E]) SetValidator(name string, v *validation.Validator) *Table[E] {
	if !holdsErrors[E]() {
		panic(fmt.Sprintf("orm: table %s has a validator but its entity %s does not embed orm.Entity", t.alias, reflect.TypeFor[E]()))
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.validators == nil {
		t.validators = map[string]*validation.Validator{}
	}
	t.validators[name] = v
	delete(t.validatorsBuilt, name)
	return t
}

// Validator returns the validator called name, Table::getValidator. The
// "default" validator is created empty and kept the first time it is
// asked for, so rules added to it apply (Table::getValidator builds and
// caches it); like SetValidator, that panics when the entity type does
// not embed Entity. The first time a validator is returned (here or to
// NewEntity and PatchEntity), Model.buildValidator is dispatched with it
// and its name, so that listeners add their rules; a listener's error is
// returned, and the event is dispatched again on the next call.
func (t *Table[E]) Validator(ctx context.Context, name string) (*validation.Validator, error) {
	v, err := t.validator(name)
	if err != nil {
		return nil, err
	}
	t.mu.Lock()
	st, ok := t.validatorsBuilt[name]
	if !ok {
		if t.validatorsBuilt == nil {
			t.validatorsBuilt = map[string]*buildState{}
		}
		st = &buildState{}
		t.validatorsBuilt[name] = st
	}
	t.mu.Unlock()
	if err := t.buildOnce(ctx, st, EventBuildValidator, map[string]any{"validator": v, "name": name}, func() func() {
		before := v.Clone()
		return func() { *v = *before }
	}); err != nil {
		return nil, err
	}
	return v, nil
}

// validator returns the validator called name, creating "default".
func (t *Table[E]) validator(name string) (*validation.Validator, error) {
	if v, ok := t.storedValidator(name); ok {
		return v, nil
	}
	if name != DefaultValidator {
		return nil, fmt.Errorf("orm: %s: the `%s` %w", t.alias, name, ErrMissingValidator)
	}
	if !holdsErrors[E]() {
		panic(fmt.Sprintf("orm: table %s has a validator but its entity %s does not embed orm.Entity", t.alias, reflect.TypeFor[E]()))
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if v, ok := t.validators[name]; ok {
		return v, nil
	}
	if t.validators == nil {
		t.validators = map[string]*validation.Validator{}
	}
	v := validation.NewValidator()
	t.validators[name] = v
	return v, nil
}

// storedValidator returns the validator called name without creating it.
func (t *Table[E]) storedValidator(name string) (*validation.Validator, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()
	v, ok := t.validators[name]
	return v, ok
}

// Rules returns the table's application rules, checked by Save
// (Table::rulesChecker; add to it where CakePHP's buildRules would):
//
//	rules := users.Rules()
//	rules.Add(rules.IsUnique([]string{"email"}, ""))
//
// The entity type must embed Entity to receive the errors; a table whose
// entity does not is a programming error that panics.
func (t *Table[E]) Rules() *RulesChecker[E] {
	if !holdsErrors[E]() {
		panic(fmt.Sprintf("orm: table %s has rules but its entity %s does not embed orm.Entity", t.alias, reflect.TypeFor[E]()))
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.rules == nil {
		t.rules = &RulesChecker[E]{table: t}
	}
	return t.rules
}

// rulesChecker returns the rules without creating them.
func (t *Table[E]) rulesChecker() *RulesChecker[E] {
	t.mu.RLock()
	defer t.mu.RUnlock()
	return t.rules
}

// isZero reports whether v is its type's zero value.
func isZero(v any) bool { return reflect.ValueOf(v).IsZero() }

// HasValidator reports whether the table has the validator called name,
// ValidatorAwareTrait::hasValidator: "default" always (CakePHP's Table
// defines validationDefault), any other name once SetValidator gave it.
func (t *Table[E]) HasValidator(name string) bool {
	if name == DefaultValidator {
		return true
	}
	_, ok := t.storedValidator(name)
	return ok
}

// ValidateUnique returns a validation rule that passes when no row of the
// table has the field's value, Table::validateUnique, for a validator of
// the table or of a form:
//
//	v.Add("username", "unique", validation.Rule{
//		Func:    users.ValidateUnique(nil, orm.IsUniqueConfig{}),
//		Message: "This username is taken",
//	})
//
// The values compared are the field's and those of the scope columns, read
// from the data being validated; a list or an object among them fails the
// rule. As the IsUnique application rule, a nil value passes unless
// config.CompareNulls, and when the data updates a record (Context's
// NewRecord false) the row its primary-key values name does not count.
// The query runs under the validation's Context.Context (the request's,
// for NewEntity and PatchEntity). Because validation.RuleFunc returns no
// error, a database error is treated as not unique (returns false) and
// the underlying database error is not returned; use the IsUnique
// application rule when database errors must be propagated.
func (t *Table[E]) ValidateUnique(scope []string, config IsUniqueConfig) validation.RuleFunc {
	scope = slices.Clone(scope)
	return func(value any, vc *validation.Context) (bool, string) {
		fields := slices.Concat([]string{vc.Field}, scope)
		for _, f := range fields {
			if v := vc.Data[f]; v != nil && !isScalar(v) {
				return false, ""
			}
		}
		conditions := map[string]any{}
		for _, f := range fields {
			v := vc.Data[f]
			if v == nil && !config.CompareNulls {
				return true, ""
			}
			conditions[t.AliasField(f)+" IS"] = v
		}
		if !vc.NewRecord {
			not := make(map[string]any, len(t.primaryKey))
			filled := false
			for _, column := range t.primaryKey {
				v := vc.Data[column]
				not[t.AliasField(column)+" IS"] = v
				filled = filled || !hashEmpty(v)
			}
			if filled {
				conditions["NOT"] = not
			}
		}
		exists, err := t.Exists(vc.Context(), conditions)
		return err == nil && !exists, ""
	}
}

// isScalar reports whether v is a single value (PHP's is_scalar), not a
// list or an object of request data.
func isScalar(v any) bool {
	switch reflect.ValueOf(v).Kind() {
	case reflect.Slice, reflect.Array, reflect.Map, reflect.Struct, reflect.Pointer, reflect.Interface, reflect.Func, reflect.Chan:
		return false
	}
	return true
}

// hashEmpty reports whether Hash::filter drops v: nil, "", false or an
// empty list, but not 0 or "0".
func hashEmpty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case bool:
		return !x
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}
