package validation

import (
	"reflect"
	"testing"
)

func pass(any, *Context) (bool, string) { return true, "" }
func fail(any, *Context) (bool, string) { return false, "" }

func assertErrors(t *testing.T, got, want Errors) {
	t.Helper()
	if len(want) == 0 && len(got) == 0 {
		return
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("errors = %#v, want %#v", got, want)
	}
}

func applies(w When, newRecord bool) bool { return w(&Context{NewRecord: newRecord}) }

// Ports: Validation/ValidationSetTest::testGetRule, Validation/ValidationSetTest::testGetRules, Validation/ValidationSetTest::testRemoveRule, Validation/ValidationSetTest::testCount, Validation/ValidationSetTest::testIterator, Validation/ValidationRuleTest::testAddDuplicateName
// A field's rules are kept by name and in order, because the order
// decides which messages a form shows and where a "last" rule stops.
func TestValidationSetRules(t *testing.T) {
	set := NewValidationSet()
	set.Add("notBlank", Rule{Func: pass, Kind: "notBlank", Message: "Can not be empty"})
	if r := set.Rule("notBlank"); r == nil || r.Message != "Can not be empty" || r.Kind != "notBlank" {
		t.Fatalf("Rule(notBlank) = %#v", r)
	}
	if got := set.Names(); !reflect.DeepEqual(got, []string{"notBlank"}) {
		t.Errorf("Names = %v", got)
	}
	set.Add("numeric", Rule{Func: pass}).Add("other", Rule{Func: pass})
	if set.Len() != 3 {
		t.Errorf("Len = %d, want 3", set.Len())
	}
	var order []string
	for name, rule := range set.All() {
		if rule == nil {
			t.Fatal("nil rule")
		}
		order = append(order, name)
	}
	if !reflect.DeepEqual(order, []string{"notBlank", "numeric", "other"}) {
		t.Errorf("iteration order = %v", order)
	}
	set.Remove("other")
	if set.Len() != 2 || set.Has("other") {
		t.Errorf("after Remove(other): %v", set.Names())
	}
	set.Remove("notBlank").Remove("numeric")
	if set.Len() != 0 || set.Rule("numeric") != nil {
		t.Errorf("after removing all: %v", set.Names())
	}

	set.Add("dup", Rule{Func: pass})
	defer func() {
		if r := recover(); r != "validation: a validation rule with the name `dup` already exists" {
			t.Errorf("duplicate Add panicked with %v", r)
		}
	}()
	set.Add("dup", Rule{Func: pass})
}

// Ports: Validation/ValidationSetTest::testRequirePresence, Validation/ValidationSetTest::testAllowEmpty
// A new field is optional and may not be empty until told otherwise.
func TestValidationSetPresenceAndEmpty(t *testing.T) {
	set := NewValidationSet()
	if applies(set.PresenceRequired(), true) || applies(set.EmptyAllowed(), true) {
		t.Fatal("a new set requires presence or allows empty")
	}
	set.RequirePresence(Always).AllowEmpty(Always)
	if !applies(set.PresenceRequired(), true) || !applies(set.EmptyAllowed(), false) {
		t.Error("Always did not apply")
	}
	set.RequirePresence(Never).AllowEmpty(nil)
	if applies(set.PresenceRequired(), true) || applies(set.EmptyAllowed(), false) {
		t.Error("Never/nil applied")
	}
}

// Ports: Validation/ValidationRuleTest::testSkip, Validation/ValidationRuleTest::testCallableOn, Validation/ValidationRuleTest::testGet
// A rule limited to creates or updates must be skipped (pass) otherwise,
// and a condition function sees the validation context.
func TestRuleProcessOn(t *testing.T) {
	r := Rule{Func: fail, On: OnCreate}
	if ok, _ := r.Process("some data", &Context{NewRecord: true}); ok {
		t.Error("create rule skipped on create")
	}
	r = Rule{Func: fail, On: OnUpdate}
	if ok, _ := r.Process("some data", &Context{NewRecord: true}); !ok {
		t.Error("update rule ran on create")
	}
	if ok, _ := r.Process("some data", &Context{NewRecord: false}); ok {
		t.Error("update rule skipped on update")
	}

	var seen *Context
	r = Rule{Func: fail, Message: "foo", On: func(ctx *Context) bool { seen = ctx; return true }}
	ctx := &Context{NewRecord: true, Data: map[string]any{}}
	if ok, msg := r.Process("some data", ctx); ok || msg != "foo" {
		t.Errorf("Process = %v, %q; want false, foo", ok, msg)
	}
	if seen != ctx {
		t.Error("the condition did not receive the context")
	}
	r.On = func(*Context) bool { return false }
	if ok, _ := r.Process("some data", ctx); !ok {
		t.Error("a false condition did not skip the rule")
	}
}

// Ports: Validation/ValidatorTest::testAddingRulesToField, Validation/ValidatorTest::testFieldDefault, Validation/ValidatorTest::testFieldSetter, Validation/ValidatorTest::testCount, Validation/ValidatorTest::testRemove
// Rules are grouped per field; fields appear when first named.
func TestValidatorFields(t *testing.T) {
	v := NewValidator()
	if v.HasField("foo") {
		t.Fatal("HasField(foo) on an empty validator")
	}
	if v.Field("foo").Len() != 0 || !v.HasField("foo") {
		t.Fatal("Field(foo) did not create an empty set")
	}

	v = NewValidator()
	v.Add("title", "not-blank", Rule{Func: pass})
	set := v.Field("title")
	v.Add("title", "another", Rule{Func: pass})
	if set.Len() != 2 {
		t.Errorf("title has %d rules, want 2", set.Len())
	}
	v.Add("body", "another", Rule{Func: pass})
	if v.Field("body").Len() != 1 || v.Len() != 2 {
		t.Errorf("body rules %d, fields %d", v.Field("body").Len(), v.Len())
	}

	own := NewValidationSet()
	if got := v.SetField("thing", own); got != own || v.Field("thing") != own {
		t.Error("SetField did not install the set")
	}

	v.Remove("title", "")
	if v.HasField("title") || v.Field("title").Len() != 0 {
		t.Error("Remove(title) kept the field")
	}
	v.Remove("title", "")
	v.Add("title", "not-blank", Rule{Func: pass}).Add("title", "foo", Rule{Func: pass})
	v.Remove("title", "foo")
	if v.Field("title").Len() != 1 || v.Field("title").Rule("foo") != nil {
		t.Error("Remove(title, foo) did not remove only foo")
	}
}

// Ports: Validation/ValidatorTest::testRequirePresence, Validation/ValidatorTest::testIsPresenceRequired, Validation/ValidatorTest::testRequirePresenceCallback
// Presence can be required always, never, on create or on update, or by a
// function of the context.
func TestValidatorRequirePresence(t *testing.T) {
	v := NewValidator()
	v.RequirePresence("title")
	if !v.IsPresenceRequired("title", true) || !v.IsPresenceRequired("title", false) {
		t.Error("required by default")
	}
	v.RequirePresence("title", On(Never))
	if v.IsPresenceRequired("title", true) || v.IsPresenceRequired("title", false) {
		t.Error("Never still required")
	}
	v.RequirePresence("title", On(OnCreate))
	if !v.IsPresenceRequired("title", true) || v.IsPresenceRequired("title", false) {
		t.Error("OnCreate")
	}
	v.RequirePresence("title", On(OnUpdate))
	if !v.IsPresenceRequired("title", false) || v.IsPresenceRequired("title", true) {
		t.Error("OnUpdate")
	}

	require := true
	v = NewValidator()
	v.RequirePresence("title", On(func(ctx *Context) bool {
		if len(ctx.Data) != 0 || ctx.Field != "title" || !ctx.NewRecord {
			t.Errorf("context = %#v", ctx)
		}
		return require
	}))
	if !v.IsPresenceRequired("title", true) {
		t.Error("callback true")
	}
	require = false
	if v.IsPresenceRequired("title", true) {
		t.Error("callback false")
	}
}

// Ports: Validation/ValidatorTest::testErrorsWithPresenceRequired, Validation/ValidatorTest::testCustomErrorsWithPresenceRequired, Validation/ValidatorTest::testErrorsWithPresenceRequiredOnCreate, Validation/ValidatorTest::testGetRequiredMessage
// A required field that is missing fails with "_required" and its
// message, and none of its rules run.
func TestValidatorPresenceErrors(t *testing.T) {
	v := NewValidator()
	if v.RequiredMessage("field") != "" {
		t.Error("message for an unknown field")
	}
	v.RequirePresence("title")
	assertErrors(t, v.Validate(map[string]any{"foo": "something"}, true),
		Errors{"title": {{Rule: "_required", Message: "This field is required"}}})
	assertErrors(t, v.Validate(map[string]any{"title": "bar"}, true), nil)
	v.RequirePresence("title", On(Never))
	assertErrors(t, v.Validate(map[string]any{"foo": "bar"}, true), nil)

	v = NewValidator()
	v.RequirePresence("title", Message("Custom message"))
	if v.RequiredMessage("title") != "Custom message" {
		t.Errorf("RequiredMessage = %q", v.RequiredMessage("title"))
	}
	assertErrors(t, v.Validate(map[string]any{"foo": "something"}, true),
		Errors{"title": {{Rule: "_required", Message: "Custom message"}}})

	v = NewValidator()
	v.RequirePresence("id", On(OnUpdate))
	v.AllowEmptyString("id", On(OnCreate))
	v.RequirePresence("title")
	assertErrors(t, v.Validate(map[string]any{"title": "Example title"}, true), nil)
}

// Ports: Validation/ValidatorTest::testErrorsWithEmptyNotAllowed, Validation/ValidatorTest::testErrorsWithEmptyAllowed, Validation/ValidatorTest::testCustomErrorsWithAllowedEmpty, Validation/ValidatorTest::testCustomErrorsWithEmptyNotAllowed
// "Empty" means nil or "" for a string field; 0, "0" and false are
// values. An empty field that may not be empty fails with "_empty".
func TestValidatorEmptyErrors(t *testing.T) {
	empty := Errors{"title": {{Rule: "_empty", Message: "This field cannot be left empty"}}}
	v := NewValidator()
	v.NotEmptyString("title")
	assertErrors(t, v.Validate(map[string]any{"title": ""}, true), empty)
	assertErrors(t, v.Validate(map[string]any{"title": nil}, true), empty)
	for _, ok := range []any{0, "0", false} {
		assertErrors(t, v.Validate(map[string]any{"title": ok}, true), nil)
	}

	v = NewValidator()
	v.AllowEmptyString("title")
	for _, ok := range []any{"", []any{}, nil, 0, 0.0, "0", false} {
		assertErrors(t, v.Validate(map[string]any{"title": ok}, true), nil)
	}

	v = NewValidator()
	v.AllowEmptyString("title", Message("Custom message"), On(Never))
	assertErrors(t, v.Validate(map[string]any{"title": nil}, true),
		Errors{"title": {{Rule: "_empty", Message: "Custom message"}}})

	v = NewValidator()
	v.NotEmptyString("title", Message("Custom message"))
	assertErrors(t, v.Validate(map[string]any{"title": ""}, true),
		Errors{"title": {{Rule: "_empty", Message: "Custom message"}}})
}

// Ports: Validation/ValidatorTest::testIsEmptyAllowed, Validation/ValidatorTest::testAllowEmptyString
// Whether a field may be empty can depend on create or update; an empty
// list is not an empty string, so its rules run.
func TestValidatorAllowEmptyString(t *testing.T) {
	v := NewValidator()
	v.AllowEmptyString("title")
	if !v.IsEmptyAllowed("title", true) || !v.IsEmptyAllowed("title", false) {
		t.Error("AllowEmptyString")
	}
	v.NotEmptyString("title")
	if v.IsEmptyAllowed("title", true) || v.IsEmptyAllowed("title", false) {
		t.Error("NotEmptyString")
	}
	v.AllowEmptyString("title", On(OnCreate))
	if !v.IsEmptyAllowed("title", true) || v.IsEmptyAllowed("title", false) {
		t.Error("allow on create")
	}
	v.AllowEmptyString("title", On(OnUpdate))
	if !v.IsEmptyAllowed("title", false) || v.IsEmptyAllowed("title", true) {
		t.Error("allow on update")
	}

	v = NewValidator()
	v.AllowEmptyString("title").Add("title", "scalar", Rule{Func: func(value any, _ *Context) (bool, string) {
		_, ok := scalarString(value)
		return ok, ""
	}})
	assertErrors(t, v.Validate(map[string]any{"title": ""}, true), nil)
	assertErrors(t, v.Validate(map[string]any{"title": nil}, true), nil)
	if len(v.Validate(map[string]any{"title": []any{}}, true)) == 0 {
		t.Error("an empty list passed a scalar rule")
	}

	v = NewValidator()
	v.AllowEmptyString("title", Message("message"), On(OnUpdate))
	if v.IsEmptyAllowed("title", true) || !v.IsEmptyAllowed("title", false) {
		t.Error("allow on update with message")
	}
	assertErrors(t, v.Validate(map[string]any{"title": nil}, true), Errors{"title": {{Rule: "_empty", Message: "message"}}})
	assertErrors(t, v.Validate(map[string]any{"title": nil}, false), nil)
}

// Ports: Validation/ValidatorTest::testGetNotEmptyMessage
// The message for an empty field prefers a notBlank rule's message.
func TestValidatorNotEmptyMessage(t *testing.T) {
	v := NewValidator()
	if v.NotEmptyMessage("field") != "" {
		t.Error("message for an unknown field")
	}
	v.RequirePresence("field")
	if got := v.NotEmptyMessage("field"); got != "This field cannot be left empty" {
		t.Errorf("default = %q", got)
	}
	v = NewValidator()
	v.NotEmptyString("field", Message("Custom message"))
	if got := v.NotEmptyMessage("field"); got != "Custom message" {
		t.Errorf("custom = %q", got)
	}
	v = NewValidator()
	v.NotBlank("field", Message("Cannot be blank"))
	if got := v.NotEmptyMessage("field"); got != "Cannot be blank" {
		t.Errorf("notBlank = %q", got)
	}
	v = NewValidator()
	v.NotEmptyString("field", Message("Cannot be empty")).NotBlank("field", Message("Cannot be blank"))
	if got := v.NotEmptyMessage("field"); got != "Cannot be blank" {
		t.Errorf("both = %q", got)
	}
}

// Ports: Validation/ValidatorTest::testErrorsWithLastRule, Validation/ValidatorTest::testErrorsWithLastRuleGlobal, Validation/ValidatorTest::testUsingClosureAsRule
// A failing "last" rule hides the messages of the rules after it, so a
// form shows one message per problem; a rule may return its own message.
func TestValidatorRuleErrors(t *testing.T) {
	v := NewValidator()
	v.Add("email", "alpha", Rule{Func: fail, Last: true}).
		Add("email", "email", Rule{Func: fail, Message: "Y u no write email?"})
	assertErrors(t, v.Validate(map[string]any{"email": "not an email!"}, true),
		Errors{"email": {{Rule: "alpha", Message: "The provided value is invalid"}}})

	v = NewValidator()
	v.SetStopOnFailure(true).NotBlank("email", Message("Fill something in!")).Email("email", Message("Y u no write email?"))
	assertErrors(t, v.Validate(map[string]any{"email": ""}, true),
		Errors{"email": {{Rule: "notBlank", Message: "Fill something in!"}}})

	v = NewValidator()
	v.Add("name", "myRule", Rule{Func: func(value any, _ *Context) (bool, string) {
		if value != "foo" {
			t.Errorf("rule got %#v", value)
		}
		return false, "You fail"
	}})
	assertErrors(t, v.Validate(map[string]any{"name": "foo"}, true), Errors{"name": {{Rule: "myRule", Message: "You fail"}}})
}

// Ports: Validation/ValidatorTest::testNotBlank, Validation/ValidatorTest::testEmail, Validation/ValidatorTest::testMinLength, Validation/ValidatorTest::testMaxLength, Validation/ValidatorTest::testMinLengthBytes, Validation/ValidatorTest::testMaxLengthBytes
// The helpers add the rule under CakePHP's name with CakePHP's message,
// which is what a user reads next to the field.
func TestValidatorHelpers(t *testing.T) {
	cases := []struct {
		rule, message string
		add           func(v *Validator)
		good, bad     any
	}{
		{"notBlank", "This field cannot be left empty", func(v *Validator) { v.NotBlank("f") }, "x", "  "},
		{"email", "The provided value must be an e-mail address", func(v *Validator) { v.Email("f") }, "test@example.com", "not an email"},
		{"minLength", "The provided value must be at least `2` characters long", func(v *Validator) { v.MinLength("f", 2) }, "ab", "a"},
		{"maxLength", "The provided value must be at most `2` characters long", func(v *Validator) { v.MaxLength("f", 2) }, "ab", "aaa"},
		{"minLengthBytes", "The provided value must be at least `11` bytes long", func(v *Validator) { v.MinLengthBytes("f", 11) }, "ÆΔΩЖÇé", "ÆΔΩЖÇ"},
		{"maxLengthBytes", "The provided value must be at most `9` bytes long", func(v *Validator) { v.MaxLengthBytes("f", 9) }, "ab", "ÆΔΩЖÇ"},
	}
	for _, c := range cases {
		v := NewValidator()
		c.add(v)
		r := v.Field("f").Rule(c.rule)
		if r == nil || r.Kind != c.rule || r.Message != c.message {
			t.Errorf("%s: rule = %#v", c.rule, r)
			continue
		}
		assertErrors(t, v.Validate(map[string]any{"f": c.good}, true), nil)
		assertErrors(t, v.Validate(map[string]any{"f": c.bad}, true), Errors{"f": {{Rule: c.rule, Message: c.message}}})
	}
}

// Ports: Validation/ValidatorTest::testLengthBetween
// lengthBetween carries both bounds in its message.
func TestValidatorLengthBetween(t *testing.T) {
	v := NewValidator()
	v.LengthBetween("f", 5, 7)
	assertErrors(t, v.Validate(map[string]any{"f": "foo"}, true), Errors{"f": {{Rule: "lengthBetween",
		Message: "The length of the provided value must be between `5` and `7`, inclusively"}}})
	assertErrors(t, v.Validate(map[string]any{"f": "foobar"}, true), nil)
}

// FieldErrors keep rule order and merge by rule name, as an entity's
// errors are merged.
func TestFieldErrorsMerge(t *testing.T) {
	fe := FieldErrors{{Rule: "a", Message: "1"}, {Message: "loose"}}
	got := fe.Merge(FieldErrors{{Rule: "a", Message: "2"}, {Rule: "b", Message: "3"}, {Message: "loose"}})
	want := FieldErrors{{Rule: "a", Message: "2"}, {Message: "loose"}, {Rule: "b", Message: "3"}, {Message: "loose"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Merge = %#v", got)
	}
	if m, ok := got.Get("b"); !ok || m != "3" {
		t.Errorf("Get(b) = %q, %v", m, ok)
	}
	if !reflect.DeepEqual(got.Messages(), []string{"2", "loose", "3", "loose"}) {
		t.Errorf("Messages = %v", got.Messages())
	}
}

// A clone shares nothing that can change with the original: the ORM
// snapshots a validator before Model.buildValidator and puts it back when
// a listener fails, so the original's later changes must not reach the
// snapshot, and the snapshot's rules must not be the original's.
func TestValidatorClone(t *testing.T) {
	v := NewValidator()
	v.Add("title", "first", Rule{Func: pass})
	v.RequirePresence("title")
	c := v.Clone()
	v.Add("title", "second", Rule{Func: fail})
	v.Add("body", "first", Rule{Func: fail})
	v.Field("title").Rule("first").Message = "changed"
	v.SetStopOnFailure(true)
	if got := c.Field("title").Names(); !reflect.DeepEqual(got, []string{"first"}) {
		t.Fatalf("clone's title rules = %v", got)
	}
	if c.HasField("body") || c.Len() != 1 {
		t.Fatal("the clone got the original's new field")
	}
	if c.Field("title").Rule("first").Message != "" {
		t.Fatal("the clone shares its rules with the original")
	}
	if errs := c.Validate(map[string]any{}, true); len(errs["title"]) != 1 {
		t.Fatalf("the clone lost the presence requirement: %v", errs)
	}
	if errs := c.Validate(map[string]any{"title": "x"}, true); len(errs) != 0 {
		t.Fatalf("clone errors = %v", errs)
	}
}
