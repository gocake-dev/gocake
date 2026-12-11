package validation

import (
	"github.com/gocake-dev/gocake/collection"
	"os"
	"testing"
)

// Boolean form fields distinguish text, integers, and booleans in a custom list.
// Ports: Validation/ValidationTest::testBoolean, Validation/ValidationTest::testBooleanWithOptions
func TestBoolean(t *testing.T) {
	defaultValues := func(v any) bool { return Boolean(v) }
	stringsOnly := func(v any) bool { return Boolean(v, "0", "1") }
	checkAll(t, "Boolean", defaultValues, true, "0", "1", 0, 1, true, false)
	checkAll(t, "Boolean", defaultValues, false, "true", "false", "-1", "2", "Boo!")
	checkAll(t, "Boolean(strings)", stringsOnly, true, "0", "1")
	checkAll(t, "Boolean(strings)", stringsOnly, false, 0, 1, false, true, "false", "true")
	checkAll(t, "Boolean(ints)", func(v any) bool { return Boolean(v, 0, 1) }, true, 0, 1)
}

// Checkboxes may use custom words in place of CakePHP's default true and false values.
// Ports: Validation/ValidationTest::testTruthy, Validation/ValidationTest::testFalsey
func TestTruthyAndFalsey(t *testing.T) {
	for _, tc := range []struct {
		name              string
		rule              func(any, ...any) bool
		good, bad, custom []any
	}{
		{"Truthy", Truthy, []any{1, true, "1"}, []any{"true", "on", "yes", 0, false, "0", "false"}, []any{"on", "yes", "true"}},
		{"Falsey", Falsey, []any{0, false, "0"}, []any{"false", "off", "no", 1, true, "1", "true"}, []any{"off", "no", "false"}},
	} {
		def := func(v any) bool { return tc.rule(v) }
		custom := func(v any) bool { return tc.rule(v, tc.custom...) }
		checkAll(t, tc.name, def, true, tc.good...)
		checkAll(t, tc.name, def, false, tc.bad...)
		checkAll(t, tc.name, custom, true, tc.custom...)
		checkAll(t, tc.name, custom, false, tc.good...)
	}
	if Falsey("0", "off", "yes", "false") {
		t.Error("an explicit allow-list replaces the defaults")
	}
}

// Exact comparisons must preserve nulls and scalar types in form data.
// Ports: Validation/ValidationTest::testEqualTo
func TestEqualTo(t *testing.T) {
	for _, tc := range []struct {
		a, b any
		want bool
	}{{"1", "1", true}, {1, "1", false}, {"", nil, false}, {"", false, false}, {0, false, false}, {nil, false, false}} {
		if got := EqualTo(tc.a, tc.b); got != tc.want {
			t.Errorf("EqualTo(%#v, %#v) = %v, want %v", tc.a, tc.b, got, tc.want)
		}
	}
}

// Comparing with a missing field fails, while an explicitly supplied null participates in comparison.
// Ports: Validation/ValidationTest::testCompareFieldsEqualTo, Validation/ValidationTest::testCompareFieldsNotEqual
func TestCompareFields(t *testing.T) {
	for _, tc := range []struct {
		v    any
		op   CompareOp
		data map[string]any
		want bool
	}{
		{"a value", CompareEqual, map[string]any{"other": "a value"}, true},
		{"a value", CompareEqual, map[string]any{"other": "different"}, false},
		{"a value", CompareEqual, nil, false},
		{"a value", CompareEqual, map[string]any{"other": nil}, false},
		{false, CompareSame, map[string]any{"other": nil}, false},
		{false, CompareEqual, map[string]any{"other": nil}, true},
		{nil, CompareSame, map[string]any{"other": nil}, true},
		{"a value", CompareNotEqual, map[string]any{"other": "different"}, true},
		{"a value", CompareNotEqual, map[string]any{"other": "a value"}, false},
		{"a value", CompareNotEqual, nil, false},
	} {
		if got := CompareFields(tc.v, "other", tc.op, &Context{Data: tc.data}); got != tc.want {
			t.Errorf("CompareFields(%#v, other, %s, %#v) = %v, want %v", tc.v, tc.op, tc.data, got, tc.want)
		}
	}
}

// Rules distinguish posted arrays from JSON strings and collection objects.
// Ports: Validation/ValidationTest::testIsArray, Validation/ValidationTest::testIsScalar
func TestValueKinds(t *testing.T) {
	checkAll(t, "IsArray", IsArray, true, []any{}, []int{1, 2, 3}, map[string]string{"key": "value"})
	checkAll(t, "IsArray", IsArray, false, "[1,2,3]", collection.New([]int{}), 10)
	checkAll(t, "IsScalar", IsScalar, true, 1, 0.0, "", true)
	checkAll(t, "IsScalar", IsScalar, false, []int{1}, struct{}{}, os.Stdout, nil)
}

// Collection limits count elements and reject values for which a count is undefined.
// Ports: Validation/ValidationTest::testNumElements
func TestNumElements(t *testing.T) {
	items := []string{"cake", "php"}
	for _, tc := range []struct {
		values any
		op     CompareOp
		count  int
		want   bool
	}{
		{items, CompareEqual, 2, true}, {items, CompareGreater, 3, false}, {items, CompareLess, 1, false},
		{nil, CompareEqual, 0, false}, {struct{}{}, CompareEqual, 0, false}, {func() string { return "" }, CompareEqual, 0, false},
		{false, CompareEqual, 0, false}, {true, CompareEqual, 0, false}, {collection.New(items), CompareEqual, 2, true},
	} {
		if got := NumElements(tc.values, tc.op, tc.count); got != tc.want {
			t.Errorf("NumElements(%#v, %s, %d) = %v", tc.values, tc.op, tc.count, got)
		}
	}
}

// Text storage may support ASCII, the basic multilingual plane, or full Unicode.
// Ports: Validation/ValidationTest::testAscii, Validation/ValidationTest::testUtf8Basic, Validation/ValidationTest::testUtf8Extended
func TestTextEncoding(t *testing.T) {
	for _, tc := range []struct {
		value                  any
		ascii, basic, extended bool
	}{
		{"1 big blue bus.", true, true, true}, {`,.<>[]{;/?\)()`, true, true, true},
		{[]any{}, false, false, false}, {1001, false, false, false}, {3.14, false, false, false}, {struct{}{}, false, false, false},
		{"some\xc2\x82value", false, true, true}, {"some\xc3\xbfvalue", false, true, true},
		{"some\xef\xbf\xbdvalue", false, true, true}, {"some\xf0\x90\x80\x80value", false, false, true},
		{"some\xf0\x9f\x98\x80value", false, false, true},
	} {
		if got := ASCII(tc.value); got != tc.ascii {
			t.Errorf("ASCII(%#v) = %v", tc.value, got)
		}
		if got := UTF8(tc.value); got != tc.basic {
			t.Errorf("UTF8(%#v) = %v", tc.value, got)
		}
		if got := UTF8(tc.value, true); got != tc.extended {
			t.Errorf("UTF8(%#v, true) = %v", tc.value, got)
		}
	}
	if UTF8("\xfe\xfe") || UTF8("\xfe\xfe", true) {
		t.Error("malformed UTF-8 passed")
	}
}
