package validation

import (
	"context"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"testing"
)

// Built-in and application-supplied rules can return different messages for the same field.
// Ports: Validation/ValidatorTest::testErrorsFromDefaultProvider
func TestDefaultRuleMessages(t *testing.T) {
	v := NewValidator().Add("email", "alpha", valueRule(AlphaNumeric)).NotBlank("email").Email("email", Message("Y u no write email?"))
	requireErrorsJSON(t, v.Validate(map[string]any{"email": "not an email!"}, true), `{"email":{"alpha":"The provided value is invalid","email":"Y u no write email?"}}`)
}

// A custom check can return its own error and use both bound arguments and the full record.
// Ports: Validation/ValidatorTest::testErrorsFromCustomProvider, Validation/ValidatorTest::testMethodsWithExtraArguments
func TestCustomRuleContextAndArguments(t *testing.T) {
	data := map[string]any{"email": "!", "title": "bar"}
	for _, extra := range [][]string{nil, {"and", "awesome"}} {
		v := NewValidator()
		if extra == nil {
			v.Add("email", "alpha", valueRule(AlphaNumeric))
		}
		var args []any
		check := func(value any, words []string, ctx *Context) (bool, string) {
			args = append(args, value)
			for _, word := range words {
				args = append(args, word)
			}
			args = append(args, ctx)
			return false, "That ain't cool, yo"
		}
		v.Add("title", "cool", Rule{Func: func(value any, ctx *Context) (bool, string) { return check(value, extra, ctx) }})
		got := v.Validate(data, true)
		want := `{"title":{"cool":"That ain't cool, yo"}}`
		if extra == nil {
			want = `{"email":{"alpha":"The provided value is invalid"},"title":{"cool":"That ain't cool, yo"}}`
		}
		requireErrorsJSON(t, got, want)
		expected := []any{"bar"}
		if extra != nil {
			expected = append(expected, "and", "awesome")
		}
		expected = append(expected, &Context{Data: data, Field: "title", NewRecord: true, ctx: context.Background()})
		if !reflect.DeepEqual(args, expected) {
			t.Errorf("arguments = %#v", args)
		}
	}
}

// Field lookup, assignment, iteration and removal expose the same registered rule sets.
// Ports: Validation/ValidatorTest::testArrayAccessGet, Validation/ValidatorTest::testOffsetGetWithIntegerFieldName, Validation/ValidatorTest::testArrayAccessExists, Validation/ValidatorTest::testArrayAccessSet, Validation/ValidatorTest::testArrayAccessUnset, Validation/ValidatorTest::testGetIterator
func TestRegisteredSets(t *testing.T) {
	v := NewValidator().Add("email", "alpha", valueRule(AlphaNumeric)).NotBlank("title")
	fields := maps.Collect(v.Fields())
	if len(fields) != 2 || v.Len() != 2 || !v.HasField("email") || !v.HasField("title") || v.HasField("foo") || fields["email"] != v.Field("email") || fields["title"] != v.Field("title") {
		t.Fatal(fields)
	}
	v.ReplaceField("name", v.Field("title"))
	if v.Field("name") != v.Field("title") {
		t.Fatal("shared rule set")
	}
	v.ReplaceField("name", NewValidationSet().Add("alpha", valueRule(AlphaNumeric)))
	if !slices.Equal(v.Field("name").Names(), v.Field("email").Names()) || v.Field("email") != fields["email"] {
		t.Fatal("replacement")
	}
	v.Remove("title", "")
	if v.HasField("title") {
		t.Fatal("removed field still present")
	}
	v.Add("0", "alpha", valueRule(AlphaNumeric))
	if maps.Collect(v.Fields())[strconv.Itoa(0)] != v.Field("0") {
		t.Fatal("numeric field lookup")
	}
}

// Batch rules retain their order, and a terminal failure suppresses subsequent messages.
// Ports: Validation/ValidatorTest::testAddMultiple
func TestBatchRules(t *testing.T) {
	for _, last := range []bool{true, false} {
		first := valueRule(NotBlank)
		first.Last = last
		if last {
			first.Message = "Title cannot be blank"
		}
		length := valueRule(func(v any) bool { return MinLength(v, 10) })
		length.Message = "Titles need to be at least 10 characters long"
		length.Last = last
		v := NewValidator().AddRules("title", NamedRule{"notBlank", first}, NamedRule{"length", length})
		if v.Field("title").Len() != 2 {
			t.Fatal("rules missing")
		}
		got := v.Validate(map[string]any{"title": " "}, true)
		if last {
			requireErrorsJSON(t, got, `{"title":{"notBlank":"Title cannot be blank"}}`)
		} else {
			requireErrorsJSON(t, got, `{"title":{"notBlank":"The provided value is invalid","length":"Titles need to be at least 10 characters long"}}`)
		}
	}
}

// Omitting a batch rule's name would make its validation error impossible to identify.
// Ports: Validation/ValidatorTest::testAddMultipleNumericKeyArraysInvalid
func TestUnnamedBatchRule(t *testing.T) {
	defer func() {
		if got := recover(); got != "validation: cannot add rules without a name" {
			t.Errorf("panic = %v", got)
		}
	}()
	NewValidator().AddRules("title", NamedRule{Rule: valueRule(NotBlank)}, NamedRule{Rule: valueRule(func(v any) bool { return MinLength(v, 10) })})
}

// A confirmation rule must reject a password different from its companion field.
// Ports: Validation/ValidatorTest::testCompareWithIntegration
func TestComparisonInBatch(t *testing.T) {
	v := NewValidator().AddRules("password", NamedRule{"compare", Rule{Func: func(value any, c *Context) (bool, string) {
		return CompareFields(value, "password_compare", CompareSame, c), ""
	}}})
	if len(v.Validate(map[string]any{"password": "test", "password_compare": "not the same"}, true)) == 0 {
		t.Fatal("different passwords passed")
	}
}

// Nested records inherit whether the parent is being created, including when validating a list.
// Ports: Validation/ValidatorTest::testNestedValidatorCreate, Validation/ValidatorTest::testNestedManyValidatorCreate
func TestNestedCreate(t *testing.T) {
	child := NewValidator().Email("username", On(OnCreate))
	for _, many := range []bool{false, true} {
		v := NewValidator()
		if many {
			v.AddNestedMany("user", child)
		} else {
			v.AddNested("user", child)
		}
		for _, create := range []bool{true, false} {
			name := "a"
			if create {
				name = "example"
			}
			var input any = map[string]any{"username": name}
			if many {
				input = []any{input}
			}
			if (len(v.Validate(map[string]any{"user": input}, create)) > 0) != create {
				t.Errorf("many=%t create=%t", many, create)
			}
		}
	}
}

// A numeric form key names its own field and cannot satisfy the presence of a different index.
// Ports: Validation/ValidatorTest::testValidateWithIntegerKey
func TestNumericFieldIndex(t *testing.T) {
	v := NewValidator().RequirePresence("0")
	requireErrorsJSON(t, v.Validate(map[string]any{"1": "Not integer zero"}, true), `{"0":{"_required":"This field is required"}}`)
}

// A decimal helper passes its precision to the built-in check while retaining the default pattern.
// Ports: Validation/ValidatorTest::testWithoutPassingAllArguments
func TestDecimalRuleArguments(t *testing.T) {
	requireFieldResult(t, NewValidator().Decimal("field", 2), "field", 1.23, true, "", "")
}
