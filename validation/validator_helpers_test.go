package validation

import (
	"regexp"
	"testing"
)

type registerRule func(*Validator, string, ...Option) *Validator

func checkProxy(t *testing.T, name, kind, message string, add registerRule) *Validator {
	t.Helper()
	v := NewValidator()
	if add(v, "username") != v {
		t.Fatalf("%s returned a different validator", name)
	}
	r := v.Field("username").Rule(name)
	if r == nil || r.Kind != kind || r.Message != message || r.On != nil {
		t.Fatalf("%s registration = %+v", name, r)
	}
	v.Remove("username", name)
	add(v, "username", Message("the message"), On(OnCreate))
	r = v.Field("username").Rule(name)
	if r == nil || r.Message != "the message" || r.On == nil || !r.On(&Context{NewRecord: true}) || r.On(&Context{}) {
		t.Fatalf("%s options = %+v", name, r)
	}
	return v
}

type valueCase struct {
	name, kind, message string
	add                 registerRule
	valid, invalid      []any
}

func checkValueCases(t *testing.T, cases []valueCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := checkProxy(t, tc.name, tc.kind, tc.message, tc.add)
			for _, value := range tc.valid {
				requireFieldResult(t, v, "username", value, true, "", "")
			}
			for _, value := range tc.invalid {
				requireFieldResult(t, v, "username", value, true, tc.name, "the message")
			}
		})
	}
}

// Username rules distinguish positive and negative character requirements in Unicode and ASCII.
// Ports: Validation/ValidatorTest::testAlphanumeric, Validation/ValidatorTest::testNotAlphanumeric, Validation/ValidatorTest::testAsciiAlphanumeric, Validation/ValidatorTest::testNotAsciiAlphanumeric
func TestValidatorAlphanumeric(t *testing.T) {
	checkValueCases(t, []valueCase{
		{"alphaNumeric", "alphaNumeric", "The provided value must be alphanumeric", (*Validator).AlphaNumeric, nil, []any{"$"}},
		{"notAlphaNumeric", "notAlphaNumeric", "The provided value must not be alphanumeric", (*Validator).NotAlphaNumeric, []any{"$"}, nil},
		{"asciiAlphaNumeric", "asciiAlphaNumeric", "The provided value must be ASCII-alphanumeric", (*Validator).ASCIIAlphaNumeric, nil, []any{"$"}},
		{"notAsciiAlphaNumeric", "notAsciiAlphaNumeric", "The provided value must not be ASCII-alphanumeric", (*Validator).NotASCIIAlphaNumeric, []any{"$"}, nil},
	})
}

// Clock and checkbox fields reject text that cannot represent the requested type.
// Ports: Validation/ValidatorTest::testTime, Validation/ValidatorTest::testBoolean
func TestValidatorTimeAndBoolean(t *testing.T) {
	checkValueCases(t, []valueCase{
		{"time", "time", "The provided value must be a time", (*Validator).Time, nil, []any{"not a time"}},
		{"boolean", "boolean", "The provided value must be a boolean", (*Validator).Boolean, nil, []any{"not a boolean"}},
	})
}

// An address field can accept either family or require exactly one IP version.
// Ports: Validation/ValidatorTest::testIps
func TestValidatorIPFamilies(t *testing.T) {
	checkValueCases(t, []valueCase{
		{"ip", "ip", "The provided value must be an IP address", (*Validator).IP, []any{"127.0.0.1", "::1"}, []any{"not ip"}},
		{"ipv4", "ip", "The provided value must be an IPv4 address", (*Validator).IPv4, []any{"127.0.0.1"}, []any{"not ip", "::1"}},
		{"ipv6", "ip", "The provided value must be an IPv6 address", (*Validator).IPv6, []any{"::1"}, []any{"not ip", "127.0.0.1"}},
	})
}

// Positive counts exclude zero while nonnegative counts permit it.
// Ports: Validation/ValidatorTest::testNaturalNumber, Validation/ValidatorTest::testNonNegativeInteger
func TestValidatorIntegerSigns(t *testing.T) {
	checkValueCases(t, []valueCase{
		{"naturalNumber", "naturalNumber", "The provided value must be a natural number", (*Validator).NaturalNumber, nil, []any{0}},
		{"nonNegativeInteger", "naturalNumber", "The provided value must be a non-negative integer", (*Validator).NonNegativeInteger, []any{0}, []any{-1}},
	})
}

// URL fields distinguish optional schemes from required protocols and UUID fields require identifiers.
// Ports: Validation/ValidatorTest::testUrl, Validation/ValidatorTest::testUrlWithProtocol, Validation/ValidatorTest::testUuid
func TestValidatorLinks(t *testing.T) {
	checkValueCases(t, []valueCase{
		{"url", "url", "The provided value must be a URL", (*Validator).URL, nil, []any{"not url"}},
		{"urlWithProtocol", "url", "The provided value must be a URL with protocol", (*Validator).URLWithProtocol, nil, []any{"google.com"}},
		{"uuid", "uuid", "The provided value must be a UUID", (*Validator).UUID, nil, []any{"not uuid"}},
	})
}

// One coordinate or a pair must remain within the geographic bounds.
// Ports: Validation/ValidatorTest::testLatLong
func TestValidatorCoordinates(t *testing.T) {
	checkValueCases(t, []valueCase{
		{"latLong", "geoCoordinate", "The provided value must be a latitude/longitude coordinate", (*Validator).LatLong, nil, []any{2000}},
		{"latitude", "latitude", "The provided value must be a latitude", (*Validator).Latitude, nil, []any{2000}},
		{"longitude", "longitude", "The provided value must be a longitude", (*Validator).Longitude, nil, []any{2000}},
	})
}

// Character-set rules distinguish ASCII, accented letters and supplementary Unicode characters.
// Ports: Validation/ValidatorTest::testAscii, Validation/ValidatorTest::testUtf8, Validation/ValidatorTest::testUtf8Extended
func TestValidatorEncodings(t *testing.T) {
	checkValueCases(t, []valueCase{
		{"ascii", "ascii", "The provided value must be ASCII bytes only", (*Validator).ASCII, nil, []any{"ü"}},
		{"utf8", "utf8", "The provided value must be UTF-8 bytes only", (*Validator).UTF8, []any{"ü"}, []any{"some😀value"}},
		{"utf8Extended", "utf8", "The provided value must be 3 and 4 byte UTF-8 sequences only", (*Validator).UTF8Extended, []any{"ü", "some😀value"}, nil},
	})
}

// Array, scalar and color fields reject submitted values of the wrong shape.
// Ports: Validation/ValidatorTest::testArray, Validation/ValidatorTest::testScalar, Validation/ValidatorTest::testHexColor
func TestValidatorFormTypes(t *testing.T) {
	checkValueCases(t, []valueCase{
		{"array", "isArray", "The provided value must be an array", (*Validator).Array, []any{[]int{1, 2, 3}}, []any{"is not an array"}},
		{"scalar", "isScalar", "The provided value must be scalar", (*Validator).Scalar, []any{"scalar"}, []any{[]string{"array"}}},
		{"hexColor", "hexColor", "The provided value must be a hex color", (*Validator).HexColor, []any{"#FFFFFF"}, []any{"FFFFFF"}},
	})
	requireFieldResult(t, NewValidator().Array("username"), "username", "is not an array", true, "array", "The provided value must be an array")
	requireFieldResult(t, NewValidator().Scalar("username"), "username", []string{"array"}, true, "scalar", "The provided value must be scalar")
}

// Confirmation fields distinguish strict type equality from comparisons of equivalent form values.
// Ports: Validation/ValidatorTest::testSameAs, Validation/ValidatorTest::testNotSameAs, Validation/ValidatorTest::testEqualToField, Validation/ValidatorTest::testNotEqualToField
func TestValidatorFieldEquality(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		add           func(*Validator, string, string, ...Option) *Validator
		data          []map[string]any
	}{
		{"sameAs", "The provided value must be same as `other`", (*Validator).SameAs, []map[string]any{{"username": "foo"}, {"username": 1, "other": "1"}}},
		{"notSameAs", "The provided value must not be same as `other`", (*Validator).NotSameAs, []map[string]any{{"username": "foo", "other": "foo"}}},
		{"equalToField", "The provided value must be equal to the one of field `other`", (*Validator).EqualToField, []map[string]any{{"username": "foo"}, {"username": "foo", "other": "bar"}}},
		{"notEqualToField", "The provided value must not be equal to the one of field `other`", (*Validator).NotEqualToField, []map[string]any{{"username": "foo", "other": "foo"}}},
	} {
		v := checkProxy(t, tc.name, "compareFields", tc.message, func(v *Validator, f string, o ...Option) *Validator { return tc.add(v, f, "other", o...) })
		for _, data := range tc.data {
			if m, _ := v.Validate(data, true)["username"].Get(tc.name); m != "the message" {
				t.Errorf("%s(%v) = %q", tc.name, data, m)
			}
		}
	}
}

// Bounds drawn from sibling fields must respect both direction and equality at the boundary.
// Ports: Validation/ValidatorTest::testGreaterThanField, Validation/ValidatorTest::testGreaterThanOrEqualToField, Validation/ValidatorTest::testLessThanField, Validation/ValidatorTest::testLessThanOrEqualToField
func TestValidatorFieldOrdering(t *testing.T) {
	for _, tc := range []struct {
		name, message string
		add           func(*Validator, string, string, ...Option) *Validator
		data          []map[string]any
	}{
		{"greaterThanField", "The provided value must be greater than the one of field `other`", (*Validator).GreaterThanField, []map[string]any{{"username": 1, "other": 1}, {"username": 1, "other": 2}}},
		{"greaterThanOrEqualToField", "The provided value must be greater than or equal to the one of field `other`", (*Validator).GreaterThanOrEqualToField, []map[string]any{{"username": 1, "other": 2}}},
		{"lessThanField", "The provided value must be less than the one of field `other`", (*Validator).LessThanField, []map[string]any{{"username": 1, "other": 1}, {"username": 2, "other": 1}}},
		{"lessThanOrEqualToField", "The provided value must be less than or equal to the one of field `other`", (*Validator).LessThanOrEqualToField, []map[string]any{{"username": 2, "other": 1}}},
	} {
		v := checkProxy(t, tc.name, "compareFields", tc.message, func(v *Validator, f string, o ...Option) *Validator { return tc.add(v, f, "other", o...) })
		for _, data := range tc.data {
			if m, _ := v.Validate(data, true)["username"].Get(tc.name); m != "the message" {
				t.Errorf("%s(%v) = %q", tc.name, data, m)
			}
		}
	}
}

// Card validation reports the selected issuers and applies the checksum to the submitted number.
// Ports: Validation/ValidatorTest::testCreditCard
func TestValidatorCardIssuers(t *testing.T) {
	for _, tc := range []struct {
		issuers []string
		message string
	}{
		{nil, "The provided value must be a valid credit card number of any type"},
		{[]string{"amex", "bankcard", "maestro"}, "The provided value must be a valid credit card number of these types: `amex, bankcard, maestro`"},
		{[]string{"amex"}, "The provided value must be a valid credit card number of these types: `amex`"},
		{[]string{}, "The provided value must be a valid credit card number of these types: ``"},
	} {
		v := checkProxy(t, "creditCard", "creditCard", tc.message, func(v *Validator, f string, o ...Option) *Validator { return v.CreditCard(f, tc.issuers, o...) })
		requireFieldResult(t, v, "username", "foo", true, "creditCard", "the message")
	}
}

// Date and timestamp rules describe the accepted formats and honor explicit ISO timestamps.
// Ports: Validation/ValidatorTest::testDate, Validation/ValidatorTest::testDateTime
func TestValidatorCalendarFormats(t *testing.T) {
	for _, tc := range []struct {
		name, kind, description string
		add                     func(*Validator, string, []string, ...Option) *Validator
	}{
		{"date", "date", "a date", (*Validator).Date}, {"dateTime", "datetime", "a date and time", (*Validator).DateTime},
	} {
		for _, formats := range []struct {
			list  []string
			label string
		}{
			{nil, "ymd"}, {[]string{"ymd"}, "ymd"}, {[]string{"ymd", "dmy"}, "ymd, dmy"}, {[]string{}, ""},
		} {
			msg := "The provided value must be " + tc.description + " of one of these formats: `" + formats.label + "`"
			v := checkProxy(t, tc.name, tc.kind, msg, func(v *Validator, f string, o ...Option) *Validator { return tc.add(v, f, formats.list, o...) })
			requireFieldResult(t, v, "username", "not a date", true, tc.name, "the message")
			validText := "2020-05-01"
			if tc.name == "dateTime" {
				validText += " 12:34:56"
			}
			if formats.list != nil && len(formats.list) == 0 {
				requireFieldResult(t, v, "username", validText, true, tc.name, "the message")
			} else {
				requireFieldResult(t, v, "username", validText, true, "", "")
			}
		}
	}
	requireFieldResult(t, NewValidator().DateTime("thedate", []string{DateTimeISO8601}), "thedate", "2020-05-01T12:34:56Z", true, "", "")
}

// A localized field uses the selected parser to reject invalid date text.
// Ports: Validation/ValidatorTest::testLocalizedTime
func TestValidatorLocalizedParser(t *testing.T) {
	for _, kind := range []string{"date", "datetime"} {
		v := checkProxy(t, "localizedTime", "localizedTime", "The provided value must be a localized time, date or date and time", func(v *Validator, f string, o ...Option) *Validator { return v.LocalizedTime(f, kind, o...) })
		requireFieldResult(t, v, "username", "not a date", true, "localizedTime", "the message")
	}
}

// A numeric field rejects values outside its configured inclusive bounds.
// Ports: Validation/ValidatorTest::testRange
func TestValidatorBoundedNumbers(t *testing.T) {
	v := checkProxy(t, "range", "range", "The provided value must be between `1` and `4`, inclusively", func(v *Validator, f string, o ...Option) *Validator { return v.Range(f, 1, 4, o...) })
	requireFieldResult(t, v, "username", 5, true, "range", "the message")
}

// A choice field reports the available options even when none are configured.
// Ports: Validation/ValidatorTest::testInList
func TestValidatorListedValues(t *testing.T) {
	for _, tc := range []struct {
		choices []any
		message string
	}{
		{[]any{"a", "b"}, "The provided value must be one of: `a, b`"}, {[]any{}, "The provided value must be one of: ``"},
	} {
		v := checkProxy(t, "inList", "inList", tc.message, func(v *Validator, f string, o ...Option) *Validator { return v.InList(f, tc.choices, o...) })
		requireFieldResult(t, v, "username", "c", true, "inList", "the message")
	}
}

// A plain array cannot stand in for a parsed file upload.
// Ports: Validation/ValidatorTest::testUploadedFile
func TestValidatorUploadedFile(t *testing.T) {
	v := checkProxy(t, "uploadedFile", "uploadedFile", "The provided value must be an uploaded file", func(v *Validator, f string, o ...Option) *Validator { return v.UploadedFile(f, UploadOptions{}, o...) })
	requireFieldResult(t, v, "username", []any{}, true, "uploadedFile", "the message")
}

// Enum fields accept a declared case or its backing value and reject other types.
// Ports: Validation/ValidatorTest::testEnum
func TestValidatorEnumValues(t *testing.T) {
	v := NewValidator().Enum("status", EnumCases[articleStatus]{published, unpublished})
	msg := "The provided value must be one of `Y`, `N`"
	if v.Field("status").Rule("enum").Message != msg {
		t.Fatal("enum message")
	}
	for _, value := range []any{published, "Y"} {
		requireFieldResult(t, v, "status", value, true, "", "")
	}
	for _, value := range []any{lowPriority, "wrong type", 123, struct{}{}} {
		requireFieldResult(t, v, "status", value, true, "enum", msg)
	}
}

// Selection validation honors the case option and requires at least one selection.
// Ports: Validation/ValidatorTest::testMultiple
func TestValidatorMultipleChoices(t *testing.T) {
	for _, fold := range []bool{true, false} {
		v := checkProxy(t, "multipleOptions", "multiple", "The provided value must be a set of multiple options", func(v *Validator, f string, o ...Option) *Validator {
			return v.MultipleOptions(f, MultipleOptions{Min: 1, CaseInsensitive: fold}, o...)
		})
		requireFieldResult(t, v, "username", "", true, "multipleOptions", "the message")
		v = NewValidator().MultipleOptions("choices", MultipleOptions{In: []any{"x"}, CaseInsensitive: fold})
		if (len(v.Validate(map[string]any{"choices": []string{"X"}}, true)) == 0) != fold {
			t.Error("case option", fold)
		}
	}
}

// Association bounds apply equally to submitted lists and lists under the _ids key.
// Ports: Validation/ValidatorTest::testHasAtLeast, Validation/ValidatorTest::testHasAtMost
func TestValidatorAssociationCounts(t *testing.T) {
	min := NewValidator().HasAtLeast("things", 3)
	max := NewValidator().HasAtMost("things", 3)
	for _, tc := range []struct {
		v      *Validator
		inputs []any
		valid  bool
	}{
		{min, []any{[]int{1, 2, 3}, []int{1, 2, 3, 4}}, true}, {min, []any{[]int{1, 2}, []int{}, "string"}, false},
		{max, []any{[]int{1, 2, 3}, []int{1}, []int{1, 2}}, true}, {max, []any{[]int{1, 2, 3, 4}}, false},
	} {
		for _, input := range tc.inputs {
			for _, value := range []any{input, map[string]any{"_ids": input}} {
				if (len(tc.v.Validate(map[string]any{"things": value}, true)) == 0) != tc.valid {
					t.Errorf("%v: want valid %t", value, tc.valid)
				}
			}
		}
	}
	v := NewValidator().HasAtLeast("f", 5).HasAtMost("f", 4)
	if v.Field("f").Rule("hasAtLeast").Message != "The provided value must have at least `5` elements" || v.Field("f").Rule("hasAtMost").Message != "The provided value must have at most `4` elements" {
		t.Fatal("count messages")
	}
}

// Applications can restrict a field to a whole word of digits and show its pattern on failure.
// Ports: Validation/ValidatorTest::testRegex
func TestValidatorRegularExpression(t *testing.T) {
	pattern := regexp.MustCompile(`(?:^|\s)[0-9]+(?:\s|$)`)
	v := checkProxy(t, "regex", "custom", "The provided value must match against the pattern `"+pattern.String()+"`", func(v *Validator, f string, o ...Option) *Validator { return v.Regex(f, pattern, o...) })
	requireFieldResult(t, v, "username", "123", true, "", "")
	requireFieldResult(t, v, "username", "Foo", true, "regex", "the message")
}
