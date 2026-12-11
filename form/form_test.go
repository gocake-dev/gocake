package form_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/form"
	"github.com/gocake-dev/gocake/validation"
)

// Schema lazily builds and caches the form schema, and SetSchema replaces it while chaining.
// Ports: Form/FormTest::testSetGetSchema
func TestFormSetGetSchema(t *testing.T) {
	f := &form.Form{}
	schema := f.Schema()
	if schema == nil {
		t.Fatal("Schema() returned nil")
	}
	if f.Schema() != schema {
		t.Fatal("Schema() should return the same cached instance each time")
	}

	replacement := &form.Schema{}
	if got := f.SetSchema(replacement); got != f {
		t.Fatal("SetSchema should return the form for chaining")
	}
	if f.Schema() != replacement {
		t.Fatal("Schema() did not return the schema installed by SetSchema")
	}

	customSchema := (&form.Schema{}).AddField("custom", "string")
	appForm := &form.Form{
		BuildSchema: func(*form.Schema) *form.Schema {
			return customSchema
		},
	}
	if got := appForm.Schema(); got != customSchema {
		t.Fatalf("Schema() = %p, want custom schema %p", got, customSchema)
	}
}

// Validator returns a default validation.Validator instance and dispatches Form.buildValidator.
// Ports: Form/FormTest::testGetValidator
func TestFormGetValidator(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}

	var seenName string
	var seenSubject any
	f.EventManager().On(form.EventBuildValidator, event.Func(func(_ context.Context, e *event.Event) error {
		seenName, _ = e.Data("name").(string)
		seenSubject = e.Subject()
		return nil
	}))

	v, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	if v == nil {
		t.Fatal("Validator() returned nil")
	}
	if seenName != form.DefaultValidator || seenSubject != f {
		t.Fatalf("buildValidator event got name=%q subject=%v", seenName, seenSubject)
	}
	if _, err := f.Validator(ctx, "unknown"); !errors.Is(err, form.ErrMissingValidator) {
		t.Fatalf("Validator(unknown) error = %v, want ErrMissingValidator", err)
	}
}

// SetValidator installs a preconfigured validator under a name so subsequent lookups reuse it.
// Ports: Form/FormTest::testSetValidator
func TestFormSetValidator(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}
	v := validation.NewValidator()

	if got := f.SetValidator(form.DefaultValidator, v); got != f {
		t.Fatal("SetValidator should return the form for chaining")
	}
	got, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	if got != v {
		t.Fatal("Validator() did not return the instance set by SetValidator")
	}
}

// Validate records validation failures and clears previous errors when valid data is submitted.
// Ports: Form/FormTest::testValidate
func TestFormValidate(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}
	v, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	v.Add("email", "format", validation.Rule{
		Func: func(val any, _ *validation.Context) (bool, string) { return validation.Email(val), "" },
	}).Add("body", "length", validation.Rule{
		Func: func(val any, _ *validation.Context) (bool, string) { return validation.MinLength(val, 12), "" },
	})

	invalid := map[string]any{
		"email": "rong",
		"body":  "too short",
	}
	ok, err := f.Validate(ctx, invalid, "")
	if err != nil {
		t.Fatalf("Validate(invalid) error = %v", err)
	}
	if ok {
		t.Fatal("Validate(invalid) = true, want false")
	}
	if len(f.Errors()) != 2 {
		t.Fatalf("len(Errors()) = %d, want 2", len(f.Errors()))
	}

	valid := map[string]any{
		"email": "test@example.com",
		"body":  "Some content goes here",
	}
	ok, err = f.Validate(ctx, valid, "")
	if err != nil {
		t.Fatalf("Validate(valid) error = %v", err)
	}
	if !ok {
		t.Fatal("Validate(valid) = false, want true")
	}
	if len(f.Errors()) != 0 {
		t.Fatalf("len(Errors()) = %d, want 0", len(f.Errors()))
	}
}

// Validate can apply a named custom validator instead of the default ruleset.
// Ports: Form/FormTest::testValidateCustomValidator
func TestFormValidateCustomValidator(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}
	def, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}

	custom := def.Clone()
	custom.Add("email", "format", validation.Rule{
		Func: func(val any, _ *validation.Context) (bool, string) { return validation.Email(val), "" },
	})
	f.SetValidator("custom", custom)

	ok, err := f.Validate(ctx, map[string]any{"email": "wrong"}, "custom")
	if err != nil {
		t.Fatalf("Validate(custom) error = %v", err)
	}
	if ok {
		t.Fatal("Validate(custom) = true, want false")
	}
}

// Errors and Error return field validation messages from the last Validate call, or empty for unknown fields.
// Ports: Form/FormTest::testGetErrors
func TestFormGetErrors(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}
	v, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	v.Add("email", "format", validation.Rule{
		Message: "Must be a valid email",
		Func:    func(val any, _ *validation.Context) (bool, string) { return validation.Email(val), "" },
	}).Add("body", "length", validation.Rule{
		Message: "Must be so long",
		Func:    func(val any, _ *validation.Context) (bool, string) { return validation.MinLength(val, 12), "" },
	})

	_, err = f.Validate(ctx, map[string]any{"email": "rong", "body": "too short"}, "")
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	errs := f.Errors()
	if len(errs) != 2 {
		t.Fatalf("len(Errors()) = %d, want 2", len(errs))
	}
	if msg, _ := errs["email"].Get("format"); msg != "Must be a valid email" {
		t.Fatalf("email.format = %q, want Must be a valid email", msg)
	}
	if msg, _ := errs["body"].Get("length"); msg != "Must be so long" {
		t.Fatalf("body.length = %q, want Must be so long", msg)
	}

	wantEmail := validation.FieldErrors{{Rule: "format", Message: "Must be a valid email"}}
	if got := f.Error("email"); !reflect.DeepEqual(got, wantEmail) {
		t.Fatalf("Error(email) = %#v, want %#v", got, wantEmail)
	}
	if got := f.Error("foo"); len(got) != 0 {
		t.Fatalf("Error(foo) = %#v, want empty", got)
	}
}

// SetErrors allows callers or process hooks to attach custom validation errors directly to the form.
// Ports: Form/FormTest::testSetErrors
func TestFormSetErrors(t *testing.T) {
	f := &form.Form{}
	expected := validation.Errors{
		"field_name": {{Rule: "rule_name", Message: "message"}},
	}
	if got := f.SetErrors(expected); got != f {
		t.Fatal("SetErrors should return the form for chaining")
	}
	if got := f.Errors(); !reflect.DeepEqual(got, expected) {
		t.Fatalf("Errors() = %#v, want %#v", got, expected)
	}
}

// Execute skips the action hook and returns false when validation fails.
// Ports: Form/FormTest::testExecuteInvalid
func TestFormExecuteInvalid(t *testing.T) {
	ctx := context.Background()
	called := false
	f := &form.Form{
		LegacyExecute: func(context.Context, map[string]any) (bool, error) {
			called = true
			return false, errors.New("should not be called")
		},
	}
	v, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	v.Add("email", "format", validation.Rule{
		Func: func(val any, _ *validation.Context) (bool, string) { return validation.Email(val), "" },
	})

	ok, err := f.Execute(ctx, map[string]any{"email": "rong"}, form.ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if ok {
		t.Fatal("Execute() = true, want false")
	}
	if called {
		t.Fatal("LegacyExecute was called despite validation failure")
	}
	if f.Value("email") != "rong" {
		t.Fatalf("Value(email) = %v, want rong", f.Value("email"))
	}
}

// Execute returns true when submitted data passes validation and no Process hook rejects it.
// Ports: Form/FormTest::testExecuteValid
func TestFormExecuteValid(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}
	v, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	v.Add("email", "format", validation.Rule{
		Func: func(val any, _ *validation.Context) (bool, string) { return validation.Email(val), "" },
	})

	ok, err := f.Execute(ctx, map[string]any{"email": "test@example.com"}, form.ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !ok {
		t.Fatal("Execute() = false, want true")
	}
}

// Execute delegates to Process after validation passes and propagates its boolean result.
// Ports: Form/FormTest::testExecuteWithProcess
func TestFormExecuteWithProcess(t *testing.T) {
	ctx := context.Background()
	called := false
	f := &form.Form{
		Process: func(context.Context, map[string]any) (bool, error) {
			called = true
			return false, nil
		},
	}

	ok, err := f.Execute(ctx, map[string]any{}, form.ExecuteOptions{})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !called || ok {
		t.Fatalf("Execute() called=%v ok=%v, want called=true ok=false", called, ok)
	}
}

// Execute runs LegacyExecute even when validation is skipped via SkipValidation.
// Ports: Form/FormTest::testExecuteWithExecuteAndNoValidate
func TestFormExecuteWithLegacyAndNoValidate(t *testing.T) {
	ctx := context.Background()
	called := false
	f := &form.Form{
		LegacyExecute: func(context.Context, map[string]any) (bool, error) {
			called = true
			return false, nil
		},
	}

	ok, err := f.Execute(ctx, map[string]any{}, form.ExecuteOptions{SkipValidation: true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !called || ok {
		t.Fatalf("Execute() called=%v ok=%v, want called=true ok=false", called, ok)
	}
}

// Execute bypasses validation rules when SkipValidation is set.
// Ports: Form/FormTest::testExecuteSkipValidation
func TestFormExecuteSkipValidation(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}
	v, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	v.Add("email", "format", validation.Rule{
		Func: func(val any, _ *validation.Context) (bool, string) { return validation.Email(val), "" },
	})

	ok, err := f.Execute(ctx, map[string]any{"email": "wrong"}, form.ExecuteOptions{SkipValidation: true})
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !ok {
		t.Fatal("Execute(SkipValidation) = false, want true")
	}
}

// SetMany merges a batch of field updates into the form's data while preserving untouched keys.
// Ports: Form/FormTest::testSetOneParam
func TestFormSetMany(t *testing.T) {
	f := &form.Form{}
	data := map[string]any{"test": "val", "foo": "bar"}
	f.SetMany(data)
	if !reflect.DeepEqual(f.Data(), data) {
		t.Fatalf("Data() = %#v, want %#v", f.Data(), data)
	}

	f.SetMany(map[string]any{"test": "updated"})
	if got := f.Data()["test"]; got != "updated" {
		t.Fatalf("Data()[test] = %v, want updated", got)
	}
	if got := f.Data()["foo"]; got != "bar" {
		t.Fatalf("Data()[foo] = %v, want bar", got)
	}
}

// Set stores a value at a key or dotted path on the form.
// Ports: Form/FormTest::testSetTwoParam
func TestFormSet(t *testing.T) {
	f := &form.Form{}
	f.Set("testing", "value")
	want := map[string]any{"testing": "value"}
	if !reflect.DeepEqual(f.Data(), want) {
		t.Fatalf("Data() = %#v, want %#v", f.Data(), want)
	}

	f.Set("nested.key", "deep")
	if got := f.Value("nested.key"); got != "deep" {
		t.Fatalf("Value(nested.key) = %v, want deep", got)
	}
}

// Set returns the form so multiple field assignments can be chained fluently.
// Ports: Form/FormTest::testSetChained
func TestFormSetChained(t *testing.T) {
	f := &form.Form{}
	res := f.Set("testing", "value").Set("foo", "bar")
	if res != f {
		t.Fatal("Set should return the form for chaining")
	}
	want := map[string]any{"testing": "value", "foo": "bar"}
	if !reflect.DeepEqual(f.Data(), want) {
		t.Fatalf("Data() = %#v, want %#v", f.Data(), want)
	}
}

// SetData, Data, and Value store and retrieve the full data map and individual dotted field values.
// Ports: Form/FormTest::testDataSetGet
func TestFormDataSetGet(t *testing.T) {
	f := &form.Form{}
	expected := map[string]any{"title": "title", "is_published": true}
	f.SetData(expected)

	if !reflect.DeepEqual(f.Data(), expected) {
		t.Fatalf("Data() = %#v, want %#v", f.Data(), expected)
	}
	if got := f.Value("title"); got != "title" {
		t.Fatalf("Value(title) = %v, want title", got)
	}
	if got := f.Value("nonexistent"); got != nil {
		t.Fatalf("Value(nonexistent) = %v, want nil", got)
	}
}

// DebugInfo exposes _schema, _errors, _validator, and _data for inspection.
// Ports: Form/FormTest::testDebugInfo
func TestFormDebugInfo(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}
	info, err := f.DebugInfo(ctx)
	if err != nil {
		t.Fatalf("DebugInfo() error = %v", err)
	}
	for _, key := range []string{"_schema", "_errors", "_validator", "_data"} {
		if _, ok := info[key]; !ok {
			t.Errorf("DebugInfo() missing key %q", key)
		}
	}
}

// Error resolves dot-separated nested field errors as well as parent-level nested error containers.
// Ports: Form/FormTest::testGetErrorNestedFields
func TestFormGetErrorNestedFields(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}

	nested := validation.NewValidator()
	nested.Add("field_name", "notBlank", validation.Rule{
		Message: "This field is required",
		Func:    func(val any, _ *validation.Context) (bool, string) { return validation.NotBlank(val), "" },
	})

	v, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	v.AddNested("Common", nested)

	_, err = f.Validate(ctx, map[string]any{
		"Common": map[string]any{
			"field_name": "",
		},
	}, "")
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	fieldErr := f.Error("Common.field_name")
	if len(fieldErr) == 0 {
		t.Fatal("Error(Common.field_name) returned empty")
	}
	if msg, _ := fieldErr.Get("notBlank"); msg != "This field is required" {
		t.Fatalf("Common.field_name.notBlank = %q, want This field is required", msg)
	}

	commonErr := f.Error("Common")
	if len(commonErr) == 0 {
		t.Fatal("Error(Common) returned empty")
	}
	if _, ok := commonErr.Get("field_name"); !ok {
		t.Fatalf("Error(Common) = %#v, want entry for field_name", commonErr)
	}
}

// Error traverses multiple levels of nested validators via dot notation.
// Ports: Form/FormTest::testGetErrorDeeplyNestedFields
func TestFormGetErrorDeeplyNestedFields(t *testing.T) {
	ctx := context.Background()
	f := &form.Form{}

	deep := validation.NewValidator()
	deep.Add("deep_field", "notBlank", validation.Rule{
		Message: "Deep field is required",
		Func:    func(val any, _ *validation.Context) (bool, string) { return validation.NotBlank(val), "" },
	})

	mid := validation.NewValidator()
	mid.AddNested("level", deep)

	v, err := f.Validator(ctx, "")
	if err != nil {
		t.Fatalf("Validator() error = %v", err)
	}
	v.AddNested("parent", mid)

	_, err = f.Validate(ctx, map[string]any{
		"parent": map[string]any{
			"level": map[string]any{
				"deep_field": "",
			},
		},
	}, "")
	if err != nil {
		t.Fatalf("Validate() error = %v", err)
	}

	fieldErr := f.Error("parent.level.deep_field")
	if len(fieldErr) == 0 {
		t.Fatal("Error(parent.level.deep_field) returned empty")
	}
	if msg, _ := fieldErr.Get("notBlank"); msg != "Deep field is required" {
		t.Fatalf("parent.level.deep_field.notBlank = %q, want Deep field is required", msg)
	}
}

func TestFormLifecycleAndEdgeCases(t *testing.T) {
	ctx := context.Background()

	// BuildValidators, HasValidator, EventBuildValidator mutation, and ExecuteOptions.Validator.
	f := &form.Form{
		BuildValidators: map[string]func(*validation.Validator){
			"signup": func(v *validation.Validator) {
				v.NotBlank("name")
			},
		},
	}
	if !f.HasValidator("") || !f.HasValidator("signup") || f.HasValidator("missing") {
		t.Fatalf("HasValidator unexpected: default=%v signup=%v missing=%v",
			f.HasValidator(""), f.HasValidator("signup"), f.HasValidator("missing"))
	}
	f.EventManager().On(form.EventBuildValidator, event.Func(func(_ context.Context, e *event.Event) error {
		if v, ok := e.Data("validator").(*validation.Validator); ok && e.Data("name") == "signup" {
			v.Email("email")
		}
		return nil
	}))

	ok, err := f.Execute(ctx, map[string]any{"name": "Ada", "email": "bad"}, form.ExecuteOptions{Validator: "signup"})
	if err != nil || ok {
		t.Fatalf("Execute(signup) = (%v, %v), want (false, nil)", ok, err)
	}
	if len(f.Error("email")) == 0 || len(f.Error("email.email")) != 0 {
		t.Fatalf("unexpected Error lookups: email=%v email.email=%v", f.Error("email"), f.Error("email.email"))
	}

	// EventBuildValidator error prevents caching and is returned.
	wantErr := errors.New("listener failed")
	failing := &form.Form{}
	failing.EventManager().On(form.EventBuildValidator, event.Func(func(context.Context, *event.Event) error {
		return wantErr
	}))
	if _, err := failing.Validator(ctx, ""); !errors.Is(err, wantErr) {
		t.Fatalf("Validator() error = %v, want %v", err, wantErr)
	}

	// AddNestedMany error lookup and dotted Set with list elements and scalar replacement.
	itemV := validation.NewValidator().NotBlank("sku")
	nf := &form.Form{}
	v, _ := nf.Validator(ctx, "")
	v.AddNestedMany("items", itemV)
	if _, err := nf.Validate(ctx, map[string]any{"items": []any{map[string]any{"sku": ""}}}, ""); err != nil {
		t.Fatalf("Validate(items) error = %v", err)
	}
	if len(nf.Error("items.0.sku")) == 0 {
		t.Fatalf("Error(items.0.sku) empty, errors = %#v", nf.Errors())
	}

	nf.Set("a", "scalar").Set("a.0.k", "v").Set("a.1.k", "v2")
	if nf.Value("a.0.k") != "v" || nf.Value("a.1.k") != "v2" {
		t.Fatalf("nested list Set failed: %#v", nf.Data())
	}
}
