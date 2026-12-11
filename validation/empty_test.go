package validation

import (
	"net/http"
	"testing"
)

func requireFieldResult(t *testing.T, v *Validator, field string, value any, create bool, rule, message string) {
	t.Helper()
	got := v.Validate(map[string]any{field: value}, create)
	if rule == "" {
		if len(got) != 0 {
			t.Errorf("%s=%#v (create %t): %v", field, value, create, got)
		}
		return
	}
	m, ok := got[field].Get(rule)
	if !ok || m != message || len(got) != 1 || len(got[field]) != 1 {
		t.Errorf("%s=%#v (create %t): %v, want %s %q", field, value, create, got, rule, message)
	}
}

func checkEmptyModes(t *testing.T, v *Validator, field string, create, update bool) {
	t.Helper()
	if v.IsEmptyAllowed(field, true) != create || v.IsEmptyAllowed(field, false) != update {
		t.Errorf("%s: wrong create/update mode", field)
	}
}

// Null-only fields still run their length rule on an empty string, zero, or an empty list.
// Ports: Validation/ValidatorTest::testAllowEmptyFor
func TestAllowEmptyFlags(t *testing.T) {
	for _, flags := range []int{EmptyNull, EmptyString} {
		v := NewValidator().AllowEmptyFor("name", flags, nil, "").MinLength("name", 5, Message("Min. length 5 chars"))
		for _, input := range []any{nil, "", 0, []any{}} {
			if input == nil || input == "" && flags == EmptyString {
				requireFieldResult(t, v, "name", input, true, "", "")
			} else {
				requireFieldResult(t, v, "name", input, true, "minLength", "Min. length 5 chars")
			}
		}
	}
}

// Later emptiness settings replace earlier ones, including their create and update conditions.
// Ports: Validation/ValidatorTest::testAllowEmpty, Validation/ValidatorTest::testNotEmpty, Validation/ValidatorTest::testNotEmptyModes, Validation/ValidatorTest::testNotEmptyAndIsAllowed
func TestChangingEmptyModes(t *testing.T) {
	v := NewValidator()
	if v.AllowEmptyString("title") != v {
		t.Fatal("chaining")
	}
	checkEmptyModes(t, v, "title", true, true)
	checkEmptyModes(t, v.AllowEmptyString("title", On(OnCreate)), "title", true, false)
	checkEmptyModes(t, v.AllowEmptyString("title", On(OnUpdate)), "title", false, true)
	checkEmptyModes(t, v.NotEmptyString("title"), "title", false, false)
	checkEmptyModes(t, v.AllowEmptyString("title"), "title", true, true)
	checkEmptyModes(t, v.NotEmptyString("title", Message("Need a title"), On(OnCreate)), "title", false, true)
	checkEmptyModes(t, v.NotEmptyString("title", Message("Need a title"), On(OnUpdate)), "title", true, false)
	checkEmptyModes(t, v.NotEmptyString("title", Message("Need a title")), "title", false, false)
	checkEmptyModes(t, v.NotEmptyString("title"), "title", false, false)
	checkEmptyModes(t, v.AllowEmptyString("title").NotEmptyString("title", On(OnUpdate)), "title", true, false)
	checkEmptyModes(t, v.AllowEmptyString("title").NotEmptyString("title"), "title", false, false)
	checkEmptyModes(t, v.NotEmptyString("title").AllowEmptyString("title", On(OnCreate)), "title", true, false)
}

var blankDate = map[string]any{"year": "", "month": "", "day": ""}
var blankTime = map[string]any{"hour": "", "minute": "", "second": ""}
var blankStamp = map[string]any{"year": "", "month": "", "day": "", "hour": "", "minute": "", "second": ""}

func valueRule(check func(any) bool) Rule {
	return Rule{Func: predicate(check)}
}

// Blank component selectors bypass date and clock parsing when a form permits an empty value.
// Ports: Validation/ValidatorTest::testAllowEmptyWithDateTimeFields, Validation/ValidatorTest::testAllowEmptyDate, Validation/ValidatorTest::testAllowEmptyTime, Validation/ValidatorTest::testAllowEmptyDateTime
func TestOptionalTemporalFields(t *testing.T) {
	for _, tc := range []struct {
		v          *Validator
		check      func(any) bool
		components any
	}{
		{NewValidator().AllowEmptyDate("field"), func(v any) bool { return Date(v) }, blankDate},
		{NewValidator().AllowEmptyDate("field"), func(v any) bool { return DateTime(v) }, blankStamp},
		{NewValidator().AllowEmptyTime("field"), Time, blankTime},
	} {
		tc.v.Add("field", "parse", valueRule(tc.check))
		checkEmptyModes(t, tc.v, "field", true, true)
		for _, input := range []any{tc.components, "", nil, []any{}} {
			requireFieldResult(t, tc.v, "field", input, true, "", "")
		}
	}
	v := NewValidator().AllowEmptyDate("created").Add("created", "date", valueRule(func(v any) bool { return Date(v) }))
	requireFieldResult(t, v, "created", blankDate, true, "", "")
	requireFieldResult(t, v, "created", map[string]string{"year": "", "month": "", "day": "", "hour": "", "minute": "", "second": "", "meridian": ""}, true, "", "")
	requireFieldResult(t, v.AllowEmptyTime("created"), "created", map[string]string{"hour": "", "minute": "", "meridian": ""}, true, "", "")
}

// Required collections and temporal inputs report the configured message for every empty representation.
// Ports: Validation/ValidatorTest::testNotEmptyArray, Validation/ValidatorTest::testNotEmptyDate, Validation/ValidatorTest::testNotEmptyTime, Validation/ValidatorTest::testNotEmptyDateTime
func TestRequiredStructuredValues(t *testing.T) {
	for _, tc := range []struct {
		set           func(*Validator, string, ...Option) *Validator
		blank, filled any
	}{
		{(*Validator).NotEmptyArray, []any{}, []int{1}},
		{(*Validator).NotEmptyDate, blankDate, map[string]int{"year": 2019, "month": 2, "day": 17}},
		{(*Validator).NotEmptyTime, blankTime, map[string]int{"hour": 12, "minute": 12, "second": 12}},
		{(*Validator).NotEmptyDateTime, blankStamp, map[string]string{"year": "2018", "month": "2", "day": "17", "hour": "14", "minute": "32", "second": "33"}},
	} {
		v := tc.set(NewValidator(), "value", Message("required field"))
		checkEmptyModes(t, v, "value", false, false)
		for _, input := range []any{nil, "", []any{}, tc.blank} {
			requireFieldResult(t, v, "value", input, true, "_empty", "required field")
		}
		requireFieldResult(t, v, "value", tc.filled, true, "", "")
	}
}

func checkEmptyOnUpdate(t *testing.T, set func(*Validator, string, ...Option) *Validator, allow bool, message string) {
	t.Helper()
	v := set(NewValidator(), "value", On(OnUpdate), Message(message))
	checkEmptyModes(t, v, "value", !allow, allow)
	requireFieldResult(t, v, "value", nil, allow, "_empty", message)
	requireFieldResult(t, v, "value", nil, !allow, "", "")
}

// An update-only exemption keeps blank inputs invalid when the record is created.
// Ports: Validation/ValidatorTest::testAllowEmptyDateUpdate, Validation/ValidatorTest::testAllowEmptyTimeCondition, Validation/ValidatorTest::testAllowEmptyDateTimeCondition
func TestOptionalOnUpdate(t *testing.T) {
	checkEmptyOnUpdate(t, (*Validator).AllowEmptyArray, true, "be valid")
	checkEmptyOnUpdate(t, (*Validator).AllowEmptyTime, true, "valid time")
	checkEmptyOnUpdate(t, (*Validator).AllowEmptyDateTime, true, "datetime required")
}

// An update-only requirement permits omitting the value at creation.
// Ports: Validation/ValidatorTest::testNotEmptyFileUpdate, Validation/ValidatorTest::testNotEmptyDateUpdate, Validation/ValidatorTest::testNotEmptyTimeUpdate, Validation/ValidatorTest::testNotEmptyDateTimeUpdate
func TestRequiredOnUpdate(t *testing.T) {
	for _, set := range []func(*Validator, string, ...Option) *Validator{(*Validator).NotEmptyArray, (*Validator).NotEmptyFile, (*Validator).NotEmptyDate, (*Validator).NotEmptyTime, (*Validator).NotEmptyDateTime} {
		checkEmptyOnUpdate(t, set, false, "message")
	}
}

// Upload emptiness distinguishes a missing file from malformed input that the upload rule must check.
// Ports: Validation/ValidatorTest::testAllowEmptyWithFileFields, Validation/ValidatorTest::testAllowEmptyFile, Validation/ValidatorTest::testNotEmptyFile
func TestEmptyUploads(t *testing.T) {
	const msg = "The provided value must be an uploaded file"
	v := NewValidator().AllowEmptyFile("photo").UploadedFile("photo", UploadOptions{})
	checkEmptyModes(t, v, "photo", true, true)
	for _, input := range []any{nil, http.ErrMissingFile} {
		requireFieldResult(t, v, "photo", input, true, "", "")
	}
	for _, input := range []any{"", []any{}} {
		requireFieldResult(t, v, "photo", input, true, "uploadedFile", msg)
	}
	checkEmptyOnUpdate(t, (*Validator).AllowEmptyFile, true, "message")
	v = NewValidator().NotEmptyFile("photo", Message("required field"))
	checkEmptyModes(t, v, "photo", false, false)
	for _, input := range []any{nil, http.ErrMissingFile} {
		requireFieldResult(t, v, "photo", input, true, "_empty", "required field")
	}
	for _, input := range []any{"", []any{}, map[string]any{"name": "", "type": "", "tmp_name": "", "error": 2}} {
		requireFieldResult(t, v, "photo", input, true, "", "")
	}
}

// Emptiness callbacks can use sibling fields and observe state changes between validations.
// Ports: Validation/ValidatorTest::testAllowEmptyStringCallbackWhen, Validation/ValidatorTest::testAllowEmptyCallback, Validation/ValidatorTest::testNotEmptyCallback
func TestDynamicEmptiness(t *testing.T) {
	v := NewValidator().AllowEmptyString("title", Message("very required"), On(func(c *Context) bool { return c.Data["otherField"] == true })).Scalar("title")
	for _, allow := range []bool{false, true} {
		got := v.Validate(map[string]any{"title": "", "otherField": allow}, true)
		if allow {
			requireErrorsJSON(t, got, "{}")
		} else {
			requireErrorsJSON(t, got, `{"title":{"_empty":"very required"}}`)
		}
	}
	for _, allow := range []bool{true, false} {
		active := true
		when := On(func(c *Context) bool {
			if len(c.Data) != 0 || c.NewRecord != allow {
				t.Fatal(c)
			}
			return active
		})
		if allow {
			v.AllowEmptyString("title", when)
		} else {
			v.NotEmptyString("title", Message("error message"), when)
		}
		if v.IsEmptyAllowed("title", allow) != allow {
			t.Fatal("active callback")
		}
		active = false
		if v.IsEmptyAllowed("title", allow) == allow {
			t.Fatal("inactive callback")
		}
	}
}
