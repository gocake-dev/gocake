package form

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/utility/cakehash"
	"github.com/gocake-dev/gocake/validation"
)

// DefaultValidator is the name of the default validation rule set.
const DefaultValidator = "default"

// EventBuildValidator is dispatched whenever a Form builds a validator.
const EventBuildValidator = "Form.buildValidator"

// ErrMissingValidator is returned when requesting an undefined named validator.
var ErrMissingValidator = errors.New("validator is not defined")

// Action is the application work to perform after accepting a submission.
type Action func(context.Context, map[string]any) (bool, error)

// Form represents a modelless form for a single request. Its zero value
// has an empty schema and accepts any data.
type Form struct {
	event.Dispatcher
	BuildSchema     func(*Schema) *Schema
	BuildValidators map[string]func(*validation.Validator)
	Process         Action
	// Deprecated: use Process. This hook corresponds to an override of _execute.
	LegacyExecute Action

	schema     *Schema
	validators map[string]*validation.Validator
	errors     validation.Errors
	data       map[string]any
}

// Schema returns the form's schema, building and caching it via BuildSchema on first access.
func (f *Form) Schema() *Schema {
	if f.schema == nil {
		s := &Schema{}
		if f.BuildSchema != nil {
			if built := f.BuildSchema(s); built != nil {
				s = built
			}
		}
		f.schema = s
	}
	return f.schema
}

// SetSchema replaces the form's schema and returns the form for chaining.
func (f *Form) SetSchema(s *Schema) *Form { f.schema = s; return f }

func validatorName(name string) string {
	if name == "" {
		return DefaultValidator
	}
	return name
}

// HasValidator reports whether a validator with the given name is registered or buildable.
func (f *Form) HasValidator(name string) bool {
	name = validatorName(name)
	return name == DefaultValidator || f.validators[name] != nil || f.BuildValidators[name] != nil
}

// Validator builds and caches a named validator after its build event succeeds.
func (f *Form) Validator(ctx context.Context, name string) (*validation.Validator, error) {
	name = validatorName(name)
	if v := f.validators[name]; v != nil {
		return v, nil
	}
	if !f.HasValidator(name) {
		return nil, fmt.Errorf("form: %s: %w", name, ErrMissingValidator)
	}
	v := validation.NewValidator()
	if build := f.BuildValidators[name]; build != nil {
		build(v)
	}
	_, err := f.DispatchEvent(ctx, EventBuildValidator, map[string]any{"validator": v, "name": name}, f)
	if err != nil {
		return nil, err
	}
	f.SetValidator(name, v)
	return v, nil
}

// SetValidator registers an already built rule set under name.
func (f *Form) SetValidator(name string, v *validation.Validator) *Form {
	if f.validators == nil {
		f.validators = make(map[string]*validation.Validator)
	}
	f.validators[validatorName(name)] = v
	return f
}

// Validate checks data against the named validator (or DefaultValidator when empty),
// replacing any previous errors without modifying the form data.
func (f *Form) Validate(ctx context.Context, data map[string]any, name string) (bool, error) {
	v, err := f.Validator(ctx, name)
	if err != nil {
		return false, err
	}
	f.errors = v.ValidateContext(ctx, data, true, validation.ValidateOptions{})
	return len(f.errors) == 0, nil
}

// Errors returns the validation errors from the last Validate, Execute, or SetErrors call.
func (f *Form) Errors() validation.Errors { return f.errors }

// SetErrors replaces the form's validation errors and returns the form for chaining.
func (f *Form) SetErrors(errs validation.Errors) *Form { f.errors = errs; return f }

// Error returns errors of the field or nested record at path. A literal
// top-level field name takes precedence over interpreting dots as separators.
func (f *Form) Error(path string) validation.FieldErrors {
	if fields, ok := f.errors[path]; ok {
		return fields
	}
	name, rest, ok := strings.Cut(path, ".")
	fields := f.errors[name]
	for ok {
		name, rest, ok = strings.Cut(rest, ".")
		i := slices.IndexFunc(fields, func(e validation.RuleError) bool { return e.Rule == name && e.Children != nil })
		if i < 0 {
			return nil
		}
		fields = *fields[i].Children
	}
	return fields
}

// ExecuteOptions selects the named rule set or skips validation entirely.
type ExecuteOptions struct {
	Validator      string
	SkipValidation bool
}

// Execute stores the submission even if validation fails. Skipping validation
// preserves any existing errors. The action's result is returned to the caller.
func (f *Form) Execute(ctx context.Context, data map[string]any, options ExecuteOptions) (bool, error) {
	f.SetData(data)
	if !options.SkipValidation {
		if ok, err := f.Validate(ctx, data, options.Validator); err != nil || !ok {
			return false, err
		}
	}
	if f.LegacyExecute != nil {
		return f.LegacyExecute(ctx, data)
	}
	if f.Process != nil {
		return f.Process(ctx, data)
	}
	return true, nil
}

// Data returns the form's current data map.
func (f *Form) Data() map[string]any { return f.data }

// Value returns the value at a dot-separated path in the form's data, or nil if absent.
func (f *Form) Value(path string) any { return cakehash.Get(f.data, path, nil) }

// SetData replaces the form's data with a shallow copy of data.
func (f *Form) SetData(data map[string]any) *Form { f.data = maps.Clone(data); return f }

// Set assigns a dotted field path, retaining siblings and replacing scalar
// parents. Numeric paths can address submitted list elements.
func (f *Form) Set(path string, value any) *Form {
	keys := strings.Split(path, ".")
	parents := make([]any, len(keys))
	var node any = f.data
	for i, key := range keys {
		parents[i] = node
		node = cakehash.GetParts(node, []string{key}, nil)
	}
	for i := len(keys) - 1; i > 0; i-- {
		value = setChild(parents[i], keys[i], value)
	}
	if f.data == nil {
		f.data = make(map[string]any)
	}
	f.data[keys[0]] = value
	return f
}

func setChild(parent any, key string, value any) any {
	if m, ok := parent.(map[string]any); ok {
		out := maps.Clone(m)
		if out == nil {
			out = make(map[string]any)
		}
		out[key] = value
		return out
	}
	list, _ := parent.([]any)
	index, err := strconv.Atoi(key)
	if err == nil && index >= 0 && index <= len(list) && key == strconv.Itoa(index) {
		out := slices.Clone(list)
		if index == len(out) {
			return append(out, value)
		}
		out[index] = value
		return out
	}
	out := make(map[string]any, len(list)+1)
	for i, item := range list {
		out[strconv.Itoa(i)] = item
	}
	out[key] = value
	return out
}

// SetMany applies a batch of paths in lexical order, parents before children.
func (f *Form) SetMany(data map[string]any) *Form {
	for _, key := range slices.Sorted(maps.Keys(data)) {
		f.Set(key, data[key])
	}
	return f
}

// DebugInfo returns a printable snapshot of the form's schema, errors, validator, and data.
func (f *Form) DebugInfo(ctx context.Context) (map[string]any, error) {
	v, err := f.Validator(ctx, DefaultValidator)
	if err != nil {
		return nil, err
	}
	return map[string]any{"_schema": f.Schema().DebugInfo(), "_errors": f.Errors(), "_validator": v, "_data": f.Data()}, nil
}
