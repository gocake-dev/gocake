package validation

import (
	"encoding/json"
	"testing"
)

func requireErrorsJSON(t *testing.T, got Errors, want string) {
	t.Helper()
	encoded, err := json.Marshal(got)
	if err != nil || string(encoded) != want {
		t.Fatalf("errors = %s (%v), want %s", encoded, err, want)
	}
}

// Installing a nested validator adds one rule and supports chaining on the parent.
// Ports: Validation/ValidatorTest::testAddNestedSingle, Validation/ValidatorTest::testAddNestedMany
func TestAddNestedRules(t *testing.T) {
	for _, tc := range []struct {
		field, childField string
		add               func(*Validator, string, *Validator, ...Option) *Validator
	}{
		{"user", "username", (*Validator).AddNested}, {"comments", "comment", (*Validator).AddNestedMany},
	} {
		v := NewValidator()
		if tc.add(v, tc.field, NewValidator().NotBlank(tc.childField)) != v || v.Field(tc.field).Len() != 1 {
			t.Errorf("wrong nested registration for %s", tc.field)
		}
	}
}

// A create-only nested rule reports its configured message for malformed input and invalid children.
// Ports: Validation/ValidatorTest::testAddNestedWithExtra, Validation/ValidatorTest::testAddNestedManyWithExtra
func TestAddNestedOptions(t *testing.T) {
	for _, tc := range []struct {
		field, required string
		add             func(*Validator, string, *Validator, ...Option) *Validator
		bad             []any
	}{
		{"user", "username", (*Validator).AddNested, []any{"string", map[string]any{"key": "value"}}},
		{"comments", "body", (*Validator).AddNestedMany, []any{"string", []any{"string"}, []any{map[string]any{"body": nil}}}},
	} {
		v := tc.add(NewValidator(), tc.field, NewValidator().RequirePresence(tc.required), Message("errors found"), On(OnCreate))
		set := v.Field(tc.field)
		rule := set.Rule("_nested")
		if set.Len() != 1 || rule == nil || !rule.On(&Context{NewRecord: true}) || rule.On(&Context{}) {
			t.Fatal("wrong nested rule mode")
		}
		for _, input := range tc.bad {
			data := map[string]any{tc.field: input}
			if msg, _ := v.Validate(data, true)[tc.field].Get("_nested"); msg != "errors found" {
				t.Errorf("%v: %q", input, msg)
			}
			requireErrorsJSON(t, v.Validate(data, false), "{}")
		}
	}
}

// Child field errors retain their field names and the indexes of failing rows.
// Ports: Validation/ValidatorTest::testErrorsWithNestedFields
func TestNestedFieldErrors(t *testing.T) {
	alpha := Rule{Func: func(value any, _ *Context) (bool, string) { return AlphaNumeric(value), "" }}
	v := NewValidator().AddNested("user", NewValidator().Add("username", "letter", alpha)).
		AddNestedMany("comments", NewValidator().Add("comment", "letter", alpha))
	data := map[string]any{"user": map[string]any{"username": "is wrong"}, "comments": []any{map[string]any{"comment": "is wrong"}}}
	requireErrorsJSON(t, v.Validate(data, true), `{"comments":[{"comment":{"letter":"The provided value is invalid"}}],"user":{"username":{"letter":"The provided value is invalid"}}}`)
}

// A malformed record invalidates the association as a whole even when other rows are valid.
// Ports: Validation/ValidatorTest::testErrorsWithNestedSingleInvalidType, Validation/ValidatorTest::testErrorsWithNestedManyInvalidType, Validation/ValidatorTest::testErrorsWithNestedManySomeInvalid
func TestNestedInvalidTypes(t *testing.T) {
	child := NewValidator().Add("comment", "letter", Rule{Func: func(value any, _ *Context) (bool, string) { return AlphaNumeric(value), "" }})
	v := NewValidator().AddNested("user", child).AddNestedMany("comments", child)
	for _, tc := range []struct {
		field string
		value any
	}{
		{"user", "a string"}, {"comments", "a string"}, {"comments", []any{"a string", map[string]any{"comment": "letters"}, map[string]any{"comment": "more invalid"}}},
	} {
		requireErrorsJSON(t, v.Validate(map[string]any{tc.field: tc.value}, true), `{"`+tc.field+`":{"_nested":"The provided value is invalid"}}`)
	}
}

// A nested rule can reject a child based on the enclosing record's submitted data.
// Ports: Validation/ValidatorTest::testNestedValidationWithParentContext
func TestNestedParentContext(t *testing.T) {
	var captured *Context
	child := NewValidator().Add("nested_field", "custom", Rule{Message: "Parent field must be valid", Func: func(_ any, ctx *Context) (bool, string) {
		captured = ctx
		return ctx.ParentContext == nil || ctx.ParentContext.Data["parent_field"] == "valid", ""
	}})
	v := NewValidator().NotEmptyString("parent_field").AddNested("nested", child)
	data := map[string]any{"parent_field": "invalid", "nested": map[string]any{"nested_field": "test"}}
	requireErrorsJSON(t, v.Validate(data, true), `{"nested":{"nested_field":{"custom":"Parent field must be valid"}}}`)
	if captured == nil || captured.ParentContext == nil || captured.ParentContext.Data["parent_field"] != "invalid" {
		t.Fatal(captured)
	}
	data["parent_field"] = "valid"
	requireErrorsJSON(t, v.Validate(data, true), "{}")
}

// A collection rule sees each row's own index and can impose a requirement on the first row alone.
// Ports: Validation/ValidatorTest::testNestedManyValidationWithParentContextAndIndex
func TestNestedParentAndIndex(t *testing.T) {
	var captures []*Context
	child := NewValidator().Add("item_name", "custom", Rule{Message: "First item name cannot be empty", Func: func(value any, c *Context) (bool, string) {
		captures = append(captures, c)
		return c.NestedManyIndex != 0 || value != "", ""
	}})
	v := NewValidator().NotEmptyString("list_name").AddNestedMany("items", child)
	data := map[string]any{"list_name": "My List", "items": []map[string]any{{"item_name": ""}, {"item_name": ""}, {"item_name": "Third"}}}
	requireErrorsJSON(t, v.Validate(data, true), `{"items":[{"item_name":{"custom":"First item name cannot be empty"}}]}`)
	if len(captures) != 3 {
		t.Fatal(len(captures))
	}
	for i, c := range captures {
		if c.NestedManyIndex != i || c.ParentContext == nil || c.ParentContext.Data["list_name"] != "My List" {
			t.Errorf("row %d: %+v", i, c)
		}
	}
}

// A sparse collection keeps the index of its failing row alongside the parent's summary.
func TestNestedSparseErrors(t *testing.T) {
	v := NewValidator().AddNestedMany("items", NewValidator().RequirePresence("title"), Message("invalid rows"))
	data := map[string]any{"items": []map[string]string{{"title": "ok"}, {}}}
	errors := v.Validate(data, true)
	requireErrorsJSON(t, errors, `{"items":{"1":{"title":{"_required":"This field is required"}},"_nested":"invalid rows"}}`)
	got := errors["items"].Messages()
	if len(got) != 2 || got[0] != "This field is required" || got[1] != "invalid rows" {
		t.Errorf("messages = %q", got)
	}
}
