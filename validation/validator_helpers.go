package validation

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strings"
)

func predicate(check func(any) bool) RuleFunc {
	return func(value any, _ *Context) (bool, string) { return check(value), "" }
}

// AlphaNumeric adds the alphaNumeric rule to field.
func (v *Validator) AlphaNumeric(field string, opts ...Option) *Validator {
	return v.addRule(field, "alphaNumeric", "The provided value must be alphanumeric", predicate(AlphaNumeric), opts)
}

// NotAlphaNumeric adds the notAlphaNumeric rule to field.
func (v *Validator) NotAlphaNumeric(field string, opts ...Option) *Validator {
	return v.addRule(field, "notAlphaNumeric", "The provided value must not be alphanumeric", predicate(NotAlphaNumeric), opts)
}

// ASCIIAlphaNumeric adds the asciiAlphaNumeric rule to field.
func (v *Validator) ASCIIAlphaNumeric(field string, opts ...Option) *Validator {
	return v.addRule(field, "asciiAlphaNumeric", "The provided value must be ASCII-alphanumeric", predicate(ASCIIAlphaNumeric), opts)
}

// NotASCIIAlphaNumeric adds the notAsciiAlphaNumeric rule to field.
func (v *Validator) NotASCIIAlphaNumeric(field string, opts ...Option) *Validator {
	return v.addRule(field, "notAsciiAlphaNumeric", "The provided value must not be ASCII-alphanumeric", predicate(NotASCIIAlphaNumeric), opts)
}

// Time adds the time rule to field.
func (v *Validator) Time(field string, opts ...Option) *Validator {
	return v.addRule(field, "time", "The provided value must be a time", predicate(Time), opts)
}

// Boolean adds the boolean rule to field.
func (v *Validator) Boolean(field string, opts ...Option) *Validator {
	return v.addRule(field, "boolean", "The provided value must be a boolean", predicate(func(value any) bool { return Boolean(value) }), opts)
}

// IP adds the ip rule to field.
func (v *Validator) IP(field string, opts ...Option) *Validator {
	return v.addRule(field, "ip", "The provided value must be an IP address", predicate(func(value any) bool { return IP(value) }), opts)
}

// IPv4 adds the ipv4 rule to field.
func (v *Validator) IPv4(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "ipv4", "ip", "The provided value must be an IPv4 address", predicate(func(value any) bool { return IP(value, "ipv4") }), opts)
}

// IPv6 adds the ipv6 rule to field.
func (v *Validator) IPv6(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "ipv6", "ip", "The provided value must be an IPv6 address", predicate(func(value any) bool { return IP(value, "ipv6") }), opts)
}

// NaturalNumber adds the naturalNumber rule to field.
func (v *Validator) NaturalNumber(field string, opts ...Option) *Validator {
	return v.addRule(field, "naturalNumber", "The provided value must be a natural number", predicate(func(value any) bool { return NaturalNumber(value) }), opts)
}

// NonNegativeInteger adds the nonNegativeInteger rule to field.
func (v *Validator) NonNegativeInteger(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "nonNegativeInteger", "naturalNumber", "The provided value must be a non-negative integer", predicate(func(value any) bool { return NaturalNumber(value, true) }), opts)
}

// URL adds the url rule to field.
func (v *Validator) URL(field string, opts ...Option) *Validator {
	return v.addRule(field, "url", "The provided value must be a URL", predicate(func(value any) bool { return URL(value) }), opts)
}

// URLWithProtocol adds the urlWithProtocol rule to field.
func (v *Validator) URLWithProtocol(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "urlWithProtocol", "url", "The provided value must be a URL with protocol", predicate(func(value any) bool { return URL(value, true) }), opts)
}

// UUID adds the uuid rule to field.
func (v *Validator) UUID(field string, opts ...Option) *Validator {
	return v.addRule(field, "uuid", "The provided value must be a UUID", predicate(UUID), opts)
}

// LatLong adds the latLong rule to field.
func (v *Validator) LatLong(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "latLong", "geoCoordinate", "The provided value must be a latitude/longitude coordinate", predicate(func(value any) bool { return GeoCoordinate(value) }), opts)
}

// Latitude adds the latitude rule to field.
func (v *Validator) Latitude(field string, opts ...Option) *Validator {
	return v.addRule(field, "latitude", "The provided value must be a latitude", predicate(func(value any) bool { return Latitude(value) }), opts)
}

// Longitude adds the longitude rule to field.
func (v *Validator) Longitude(field string, opts ...Option) *Validator {
	return v.addRule(field, "longitude", "The provided value must be a longitude", predicate(func(value any) bool { return Longitude(value) }), opts)
}

// ASCII adds the ascii rule to field.
func (v *Validator) ASCII(field string, opts ...Option) *Validator {
	return v.addRule(field, "ascii", "The provided value must be ASCII bytes only", predicate(ASCII), opts)
}

// UTF8 adds the utf8 rule to field.
func (v *Validator) UTF8(field string, opts ...Option) *Validator {
	return v.addRule(field, "utf8", "The provided value must be UTF-8 bytes only", predicate(func(value any) bool { return UTF8(value) }), opts)
}

// UTF8Extended adds the utf8Extended rule to field.
func (v *Validator) UTF8Extended(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "utf8Extended", "utf8", "The provided value must be 3 and 4 byte UTF-8 sequences only", predicate(func(value any) bool { return UTF8(value, true) }), opts)
}

// Array adds the array rule to field.
func (v *Validator) Array(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "array", "isArray", "The provided value must be an array", predicate(IsArray), opts)
}

// Scalar adds the scalar rule to field.
func (v *Validator) Scalar(field string, opts ...Option) *Validator {
	return v.addRuleKind(field, "scalar", "isScalar", "The provided value must be scalar", predicate(IsScalar), opts)
}

// HexColor adds the hexColor rule to field.
func (v *Validator) HexColor(field string, opts ...Option) *Validator {
	return v.addRule(field, "hexColor", "The provided value must be a hex color", predicate(HexColor), opts)
}

// SameAs adds the sameAs rule to field.
func (v *Validator) SameAs(field, other string, opts ...Option) *Validator {
	return v.addFieldComparison(field, other, "sameAs", "The provided value must be same as `%s`", CompareSame, opts)
}

// NotSameAs adds the notSameAs rule to field.
func (v *Validator) NotSameAs(field, other string, opts ...Option) *Validator {
	return v.addFieldComparison(field, other, "notSameAs", "The provided value must not be same as `%s`", CompareNotSame, opts)
}

// EqualToField adds the equalToField rule to field.
func (v *Validator) EqualToField(field, other string, opts ...Option) *Validator {
	return v.addFieldComparison(field, other, "equalToField", "The provided value must be equal to the one of field `%s`", CompareEqual, opts)
}

// NotEqualToField adds the notEqualToField rule to field.
func (v *Validator) NotEqualToField(field, other string, opts ...Option) *Validator {
	return v.addFieldComparison(field, other, "notEqualToField", "The provided value must not be equal to the one of field `%s`", CompareNotEqual, opts)
}

// GreaterThanField adds the greaterThanField rule to field.
func (v *Validator) GreaterThanField(field, other string, opts ...Option) *Validator {
	return v.addFieldComparison(field, other, "greaterThanField", "The provided value must be greater than the one of field `%s`", CompareGreater, opts)
}

// GreaterThanOrEqualToField adds the greaterThanOrEqualToField rule to field.
func (v *Validator) GreaterThanOrEqualToField(field, other string, opts ...Option) *Validator {
	return v.addFieldComparison(field, other, "greaterThanOrEqualToField", "The provided value must be greater than or equal to the one of field `%s`", CompareGreaterOrEqual, opts)
}

// LessThanField adds the lessThanField rule to field.
func (v *Validator) LessThanField(field, other string, opts ...Option) *Validator {
	return v.addFieldComparison(field, other, "lessThanField", "The provided value must be less than the one of field `%s`", CompareLess, opts)
}

// LessThanOrEqualToField adds the lessThanOrEqualToField rule to field.
func (v *Validator) LessThanOrEqualToField(field, other string, opts ...Option) *Validator {
	return v.addFieldComparison(field, other, "lessThanOrEqualToField", "The provided value must be less than or equal to the one of field `%s`", CompareLessOrEqual, opts)
}

func (v *Validator) addFieldComparison(field, other, name, format string, op CompareOp, opts []Option) *Validator {
	check := func(value any, ctx *Context) (bool, string) { return CompareFields(value, other, op, ctx), "" }
	return v.addRuleKind(field, name, "compareFields", fmt.Sprintf(format, other), check, opts)
}

func validatorDateFormats(formats []string) []string {
	if formats == nil {
		return []string{"ymd"}
	}
	return slices.Clone(formats)
}

// Date accepts any listed date format. Nil selects ymd.
func (v *Validator) Date(field string, formats []string, opts ...Option) *Validator {
	formats = validatorDateFormats(formats)
	check := func(value any) bool { return Date(value, formats...) }
	return v.addRule(field, "date", fmt.Sprintf("The provided value must be a date of one of these formats: `%s`", strings.Join(formats, ", ")), predicate(check), opts)
}

// DateTime accepts any listed date format combined with a clock. Nil selects ymd.
func (v *Validator) DateTime(field string, formats []string, opts ...Option) *Validator {
	formats = validatorDateFormats(formats)
	check := func(value any) bool { return DateTime(value, formats...) }
	return v.addRuleKind(field, "dateTime", "datetime", fmt.Sprintf("The provided value must be a date and time of one of these formats: `%s`", strings.Join(formats, ", ")), predicate(check), opts)
}

// CreditCard requires an issuer match and a valid checksum. Nil selects all issuers.
func (v *Validator) CreditCard(field string, issuers []string, opts ...Option) *Validator {
	issuers = slices.Clone(issuers)
	if issuers == nil {
		issuers = []string{"all"}
	}
	message := "The provided value must be a valid credit card number of these types: `" + strings.Join(issuers, ", ") + "`"
	if len(issuers) == 1 && issuers[0] == "all" {
		message = "The provided value must be a valid credit card number of any type"
	}
	check := func(value any) bool { return CreditCard(value, CreditCardOptions{Issuers: issuers, Deep: true}) }
	return v.addRule(field, "creditCard", message, predicate(check), opts)
}

// LocalizedTime validates locale-formatted date, time, or datetime strings
// using i18n's current locale. kind is "datetime" (default when empty),
// "date", or "time".
func (v *Validator) LocalizedTime(field, kind string, opts ...Option) *Validator {
	if kind == "" {
		kind = "datetime"
	}
	return v.addRule(field, "localizedTime", "The provided value must be a localized time, date or date and time", predicate(func(value any) bool { return LocalizedTime(value, kind) }), opts)
}

// Range adds the range rule to field.
func (v *Validator) Range(field string, min, max float64, opts ...Option) *Validator {
	lo, _ := scalarString(min)
	hi, _ := scalarString(max)
	return v.addRule(field, "range", fmt.Sprintf("The provided value must be between `%s` and `%s`, inclusively", lo, hi), predicate(func(value any) bool { return Range(value, min, max) }), opts)
}

// InList accepts the scalar text of any of the listed choices.
func (v *Validator) InList(field string, choices []any, opts ...Option) *Validator {
	choices = slices.Clone(choices)
	labels := make([]string, len(choices))
	for i, value := range choices {
		labels[i], _ = scalarString(value)
	}
	return v.addRule(field, "inList", "The provided value must be one of: `"+strings.Join(labels, ", ")+"`", predicate(func(value any) bool { return InList(value, choices) }), opts)
}

// UploadedFile adds the uploadedFile rule to field.
func (v *Validator) UploadedFile(field string, options UploadOptions, opts ...Option) *Validator {
	validateUploadOptions(options)
	if types, ok := options.Types.([]string); ok {
		options.Types = slices.Clone(types)
	}
	check := func(value any) bool { ok, err := UploadedFile(value, options); return err == nil && ok }
	return v.addRule(field, "uploadedFile", "The provided value must be an uploaded file", predicate(check), opts)
}

// EnumCases lists the backed constants accepted by a Validator.Enum rule.
type EnumCases[E Backing] []E

func (e EnumCases[E]) enumRule() (func(any) bool, string) {
	cases := slices.Clone(e)
	labels := make([]string, len(cases))
	for i, c := range cases {
		rv := reflect.ValueOf(c)
		if rv.Kind() == reflect.String {
			labels[i] = rv.String()
		} else {
			labels[i] = enumInteger(rv)
		}
	}
	return func(v any) bool { return Enum(v, []E(cases)) }, strings.Join(labels, "`, `")
}

// BackedEnum is a set of allowed cases supplied as EnumCases[E].
type BackedEnum interface {
	enumRule() (func(any) bool, string)
}

// Enum accepts a known case or its backing scalar.
func (v *Validator) Enum(field string, cases BackedEnum, opts ...Option) *Validator {
	check, labels := cases.enumRule()
	return v.addRule(field, "enum", "The provided value must be one of `"+labels+"`", predicate(check), opts)
}

// MultipleOptions adds the multipleOptions rule to field.
func (v *Validator) MultipleOptions(field string, options MultipleOptions, opts ...Option) *Validator {
	options.In = slices.Clone(options.In)
	return v.addRuleKind(field, "multipleOptions", "multiple", "The provided value must be a set of multiple options", predicate(func(value any) bool { return Multiple(value, options) }), opts)
}

// HasAtLeast checks the minimum collection size, using _ids for an association.
func (v *Validator) HasAtLeast(field string, count int, opts ...Option) *Validator {
	return v.addRule(field, "hasAtLeast", fmt.Sprintf("The provided value must have at least `%d` elements", count), predicate(func(value any) bool { return NumElements(associationIDs(value), CompareGreaterOrEqual, count) }), opts)
}

// HasAtMost checks the maximum collection size, using _ids for an association.
func (v *Validator) HasAtMost(field string, count int, opts ...Option) *Validator {
	return v.addRule(field, "hasAtMost", fmt.Sprintf("The provided value must have at most `%d` elements", count), predicate(func(value any) bool { return NumElements(associationIDs(value), CompareLessOrEqual, count) }), opts)
}

func associationIDs(value any) any {
	rv := reflect.ValueOf(value)
	if rv.Kind() == reflect.Map && rv.Type().Key().Kind() == reflect.String {
		ids := rv.MapIndex(reflect.ValueOf("_ids").Convert(rv.Type().Key()))
		if ids.IsValid() && ids.Interface() != nil {
			return ids.Interface()
		}
	}
	return value
}

// Regex adds the regex rule to field.
func (v *Validator) Regex(field string, pattern *regexp.Regexp, opts ...Option) *Validator {
	if pattern == nil {
		panic("validation: nil regular expression")
	}
	return v.addRuleKind(field, "regex", "custom", "The provided value must match against the pattern `"+pattern.String()+"`", predicate(func(value any) bool { return Custom(value, pattern) }), opts)
}
