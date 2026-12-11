package validation

import (
	"regexp"
	"testing"

	"golang.org/x/text/language"
)

func checkAll(t *testing.T, name string, f func(any) bool, want bool, values ...any) {
	t.Helper()
	for _, v := range values {
		if got := f(v); got != want {
			t.Errorf("%s(%#v) = %v, want %v", name, v, got, want)
		}
	}
}

func decimalWith(places int) func(any) bool {
	return func(v any) bool { return Decimal(v, places) }
}

// A price or a weight sent as text must look like a number before it is
// stored; any number of decimal places is fine by default.
// Ports: Validation/ValidationTest::testDecimalWithPlacesNull
func TestDecimalAnyPlaces(t *testing.T) {
	checkAll(t, "Decimal", decimalWith(AnyPlaces), true,
		"+1234.54321", "-1234.54321", "1234.54321", "+0123.45e6", "-0123.45e6", "0123.45e6",
		1234.56, 1234.00, 1234., "1234.00", .0, .00, ".00", .01, ".01", "1234", "-1234", "+1234",
		float64(1234), 1234, "1,234.5")
	checkAll(t, "Decimal", decimalWith(AnyPlaces), false, "", "string", "1234.", nil, []any{"1"}, "1.5\n\n")
}

// SomePlaces wants a fraction, but a float always has one, even 1234.0.
// Ports: Validation/ValidationTest::testDecimalWithPlacesTrue
func TestDecimalSomePlaces(t *testing.T) {
	checkAll(t, "Decimal", decimalWith(SomePlaces), true,
		"+1234.54321", "-1234.54321", "1234.54321", "+0123.45e6", "-0123.45e6", "0123.45e6",
		1234.56, 1234.00, 1234., "1234.00", .0, .00, ".00", .01, ".01", float64(1234))
	checkAll(t, "Decimal", decimalWith(SomePlaces), false, "", "string", "1234.", 1234, "1234", "-1234", "+1234")
}

// An exact count of places is how a currency amount is checked.
// Ports: Validation/ValidationTest::testDecimalWithPlacesNumeric
func TestDecimalExactPlaces(t *testing.T) {
	pass := []struct {
		v      any
		places int
	}{{0.27, 2}, {-0.27, 2}, {0.277, 3}, {-0.277, 3}, {1234.5678, 4}, {-1234.5678, 4}, {".00", 2}, {.01, 2}, {".01", 2}}
	for _, c := range pass {
		if !Decimal(c.v, c.places) {
			t.Errorf("Decimal(%#v, %d) = false", c.v, c.places)
		}
	}
	fail := []struct {
		v      any
		places int
	}{{"", 1}, {"string", 1}, {1234., 1}, {"1234.", 1}, {.0, 1}, {.00, 2}, {float64(1234), 1}, {1234, 1}, {1234.5678, 3}, {-1234.5678, 3}}
	for _, c := range fail {
		if Decimal(c.v, c.places) {
			t.Errorf("Decimal(%#v, %d) = true", c.v, c.places)
		}
	}
}

// The caller's pattern replaces CakePHP's.
// Ports: Validation/ValidationTest::testDecimalCustomRegex
func TestDecimalMatching(t *testing.T) {
	re := regexp.MustCompile(`^[-+]?[0-9]+(\.[0-9]+)?$`)
	if !DecimalMatching("1.54321", re) || DecimalMatching(".54321", re) {
		t.Error("DecimalMatching does not use the pattern")
	}
}

// Numeric fields accept numbers submitted as text while rejecting values with trailing nonnumeric characters.
// Ports: Validation/ValidationTest::testNumeric
func TestNumeric(t *testing.T) {
	checkAll(t, "Numeric", Numeric, false, "teststring", "1.1test", "2test", nil, true)
	checkAll(t, "Numeric", Numeric, true, "2", 2, 2.2, "2.2", " 2 ")
}

// Bounds on numbers (a price of at least 0) and strict sameness; text
// that PHP would not read as a number never passes an ordering test.
// Ports: Validation/ValidationTest::testComparison, Validation/ValidationTest::testComparisonTypeChecks
func TestComparison(t *testing.T) {
	cases := []struct {
		a    any
		op   CompareOp
		b    any
		want bool
	}{
		{7, CompareGreater, 6, true}, {6, CompareLess, 7, true}, {7, CompareGreaterOrEqual, 7, true},
		{7, CompareGreaterOrEqual, 6, true}, {6, CompareLessOrEqual, 7, true}, {7, CompareEqual, 7, true},
		{7, CompareNotEqual, 6, true}, {7, CompareSame, 7, true}, {7, CompareNotSame, "7", true},
		{6, CompareGreater, 7, false}, {7, CompareLess, 6, false}, {6, CompareGreaterOrEqual, 7, false},
		{7, CompareLessOrEqual, 6, false}, {7, CompareEqual, 6, false}, {7, CompareNotEqual, 7, false},
		{7, CompareSame, "7", false}, {7, CompareNotSame, 7, false},
		{"6.5", CompareNotEqual, 6, true}, {"6.5", CompareLess, 7, true},
		{`\x028`, CompareGreaterOrEqual, 1, false}, {"0b010", CompareGreaterOrEqual, 1, false},
		{"0x01", CompareGreaterOrEqual, 1, false}, {"0x1", CompareGreaterOrEqual, 1, false},
		{`\x028`, CompareGreaterOrEqual, 1.5, false}, {"0b010", CompareGreaterOrEqual, 1.5, false},
		{"0x02", CompareGreaterOrEqual, 1.5, false},
		// Beyond the reference: what a request body brings.
		{"-1", CompareGreaterOrEqual, 0.0, false}, {"abc", CompareGreaterOrEqual, 0.0, false},
		{"0", CompareGreaterOrEqual, 0.0, true}, {"7", CompareEqual, 7, true}, {"abc", CompareEqual, "abc", true},
		{int64(7), CompareSame, 7, true}, {7.0, CompareSame, 7, false}, {[]any{1}, CompareGreater, 0, false},
		{7, CompareOp("<>"), 6, false}, {"1e400", CompareGreater, 1e300, true},
	}
	for _, c := range cases {
		if got := Comparison(c.a, c.op, c.b); got != c.want {
			t.Errorf("Comparison(%#v, %s, %#v) = %v, want %v", c.a, c.op, c.b, got, c.want)
		}
	}
}

// An integer column ("order") must not take "2.5" or "2 bears": the text
// has to be digits, as the integer type would read them.
// Ports: Validation/ValidationTest::testIsInteger
func TestIsInteger(t *testing.T) {
	checkAll(t, "IsInteger", IsInteger, true, -10, 0, 10, 0o12, -0o12, "-10", "0", "10", "012", "-012", int64(7), uint8(3))
	checkAll(t, "IsInteger", IsInteger, false, "2.5", 2.5, []any{}, struct{}{}, "2 bears", true, false, nil, "", " 1", "1e3")
}

// Ports: Validation/ValidatorTest::testDecimal, Validation/ValidatorTest::testNumeric, Validation/ValidatorTest::testInteger
// The helpers name the rule and its message as CakePHP does: an API
// answers 422 with exactly these.
func TestValidatorNumberHelpers(t *testing.T) {
	cases := []struct {
		rule, message string
		add           func(v *Validator)
		good, bad     any
	}{
		{"decimal", "The provided value must be decimal with `2` decimal places", func(v *Validator) { v.Decimal("f", 2) }, "1.25", 10.1},
		{"decimal", "The provided value must be decimal with any number of decimal places, including none", func(v *Validator) { v.Decimal("f", AnyPlaces) }, "1.5", "abc"},
		{"numeric", "The provided value must be numeric", func(v *Validator) { v.Numeric("f") }, "22", "a"},
		{"integer", "The provided value must be an integer", func(v *Validator) { v.Integer("f") }, "22", "not integer"},
	}
	for _, c := range cases {
		v := NewValidator()
		c.add(v)
		r := v.Field("f").Rule(c.rule)
		kind := c.rule
		if kind == "integer" {
			kind = "isInteger"
		}
		if r == nil || r.Kind != kind || r.Message != c.message {
			t.Errorf("%s: rule = %#v", c.rule, r)
			continue
		}
		assertErrors(t, v.Validate(map[string]any{"f": c.good}, true), nil)
		assertErrors(t, v.Validate(map[string]any{"f": c.bad}, true), Errors{"f": {{Rule: c.rule, Message: c.message}}})
	}
	v := NewValidator().Decimal("f", 2, Message("money"), On(OnCreate))
	if r := v.Field("f").Rule("decimal"); r.Message != "money" || r.On == nil {
		t.Errorf("options ignored: %#v", r)
	}
	defer func() {
		if recover() == nil {
			t.Error("Decimal with SomePlaces should panic")
		}
	}()
	NewValidator().Decimal("f", SomePlaces)
}

// Ports: Validation/ValidatorTest::testGreaterThan, Validation/ValidatorTest::testGreaterThanOrEqual, Validation/ValidatorTest::testLessThan, Validation/ValidatorTest::testLessThanOrEqual, Validation/ValidatorTest::testEquals, Validation/ValidatorTest::testNotEquals
// The comparison helpers are all the "comparison" rule under their own
// names, with the bound in the message.
func TestValidatorComparisonHelpers(t *testing.T) {
	cases := []struct {
		rule, message string
		add           func(v *Validator)
		good, bad     any
	}{
		{"greaterThan", "The provided value must be greater than `5`", func(v *Validator) { v.GreaterThan("f", 5) }, 6, 2},
		{"greaterThanOrEqual", "The provided value must be greater than or equal to `5`", func(v *Validator) { v.GreaterThanOrEqual("f", 5) }, "5", 2},
		{"lessThan", "The provided value must be less than `5`", func(v *Validator) { v.LessThan("f", 5) }, 4, 5},
		{"lessThanOrEqual", "The provided value must be less than or equal to `5`", func(v *Validator) { v.LessThanOrEqual("f", 5) }, 5, 6},
		{"equals", "The provided value must be equal to `5`", func(v *Validator) { v.Equals("f", 5) }, 5, 6},
		{"notEquals", "The provided value must not be equal to `5`", func(v *Validator) { v.NotEquals("f", 5) }, 6, 5},
	}
	for _, c := range cases {
		v := NewValidator()
		c.add(v)
		r := v.Field("f").Rule(c.rule)
		if r == nil || r.Kind != "comparison" || r.Message != c.message || r.On != nil {
			t.Errorf("%s: rule = %#v", c.rule, r)
			continue
		}
		assertErrors(t, v.Validate(map[string]any{"f": c.good}, true), nil)
		assertErrors(t, v.Validate(map[string]any{"f": c.bad}, true), Errors{"f": {{Rule: c.rule, Message: c.message}}})
	}
	v := NewValidator().GreaterThan("f", 1.5, Message("the message"), On(OnCreate))
	if r := v.Field("f").Rule("greaterThan"); r.Message != "the message" || r.On == nil {
		t.Errorf("options ignored: %#v", r)
	}
}

// Decimal fields accept locale-specific grouping, including ordinary spaces typed in place of Polish nonbreaking spaces.
// Ports: Validation/ValidationTest::testDecimalLocaleSet
func TestDecimalForLocale(t *testing.T) {
	for _, tc := range []struct {
		locale string
		value  any
		places int
		want   bool
	}{
		{"da-DK", 1.54, AnyPlaces, true}, {"da-DK", "1.54", AnyPlaces, true},
		{"da-DK", 12345.67, AnyPlaces, true}, {"da-DK", "12,345.67", AnyPlaces, true},
		{"pl-PL", "1 200,99", AnyPlaces, true}, {"pl-PL", "1\u00a0200,99", 2, true},
		{"da-DK", "1.200,99", 2, true}, {"en-US", "1,200.99", 2, true},
		{"pl-PL", "1 200,9", 2, false}, {"en-US", "1 200,99", AnyPlaces, false},
	} {
		if got := DecimalForLocale(tc.value, tc.places, language.MustParse(tc.locale)); got != tc.want {
			t.Errorf("%s decimal %#v (%d places) = %t", tc.locale, tc.value, tc.places, got)
		}
	}
}
