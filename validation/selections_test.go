package validation

import "testing"

// Inclusive bounds allow both endpoint values and reject reversed intervals.
// Ports: Validation/ValidationTest::testRange
func TestRange(t *testing.T) {
	cases := []struct {
		value  any
		bounds []float64
		want   bool
	}{
		{20, []float64{100, 1}, false},
		{20, []float64{1, 100}, true},
		{0.5, []float64{1, 100}, false},
		{0.5, []float64{0, 100}, true},
		{5, nil, true},
		{-5, []float64{-10, 1}, true},
		{"word", nil, false},
		{5.1, nil, true},
		{2.1, []float64{2.1, 3.2}, true},
		{3.2, []float64{2.1, 3.2}, true},
		{2.099, []float64{2.1, 3.2}, false},
	}
	for _, tc := range cases {
		if got := Range(tc.value, tc.bounds...); got != tc.want {
			t.Errorf("Range(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// Form inputs written in hexadecimal or binary are not accepted as decimal numbers.
// Ports: Validation/ValidationTest::testRangeTypeChecks
func TestRangeTypeChecks(t *testing.T) {
	cases := []struct {
		value  any
		bounds []float64
		want   bool
	}{
		{"\\x028", []float64{1, 5}, false},
		{"0b010", []float64{1, 5}, false},
		{"0x01", []float64{1, 5}, false},
		{"0x1", []float64{1, 5}, false},
		{"\\x028", []float64{1, 5}, false},
		{"0b010", []float64{1, 5}, false},
		{"0x02", []float64{1, 5}, false},
	}
	for _, tc := range cases {
		if got := Range(tc.value, tc.bounds...); got != tc.want {
			t.Errorf("Range(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// A count must be a whole decimal number without leading zeros.
// Ports: Validation/ValidationTest::testNaturalNumber
func TestNaturalNumber(t *testing.T) {
	cases := []struct {
		value     any
		allowZero bool
		want      bool
	}{
		{"teststring", false, false},
		{"5.4", false, false},
		{99.004, false, false},
		{"0,05", false, false},
		{"-2", false, false},
		{-2, false, false},
		{"0", false, false},
		{"050", false, false},
		{"2", false, true},
		{49, false, true},
		{"0", true, true},
		{0, true, true},
	}
	for _, tc := range cases {
		if got := NaturalNumber(tc.value, tc.allowZero); got != tc.want {
			t.Errorf("NaturalNumber(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// HTML option values arrive as strings even when the allowed IDs are integers.
// Ports: Validation/ValidationTest::testInList
func TestInList(t *testing.T) {
	cases := []struct {
		value      any
		choices    []any
		ignoreCase bool
		want       bool
	}{
		{"one", []any{"one", "two"}, false, true},
		{"two", []any{"one", "two"}, false, true},
		{"three", []any{"one", "two"}, false, false},
		{"1one", []any{0, 1, 2, 3}, false, false},
		{"one", []any{0, 1, 2, 3}, false, false},
		{"2", []any{1, 2, 3}, false, true},
		{"2x", []any{1, 2, 3}, false, false},
		{2, []any{"1", "2x", "3"}, false, false},
		{"One", []any{"one", "two"}, false, false},
		{[]any{"one"}, []any{"one", "two"}, false, false},
		{"0x7B", []any{"ABC", "123"}, false, false},
		{"0x7B", []any{"ABC", 123}, false, false},
		{"one", []any{"One", "Two"}, true, true},
		{"Two", []any{"one", "two"}, true, true},
		{"three", []any{"one", "two"}, true, false},
		{nil, []any{"one", "two"}, true, false},
		{false, []any{"one", "two"}, true, false},
	}
	for _, tc := range cases {
		if got := InList(tc.value, tc.choices, tc.ignoreCase); got != tc.want {
			t.Errorf("InList(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}

// Selection bounds count numeric zero and discard blank options before checking membership.
// Ports: Validation/ValidationTest::testMultiple
func TestMultiple(t *testing.T) {
	choices := []any{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	cases := []struct {
		value   any
		options MultipleOptions
		want    bool
	}{
		{[]any{0, 1, 2, 3}, MultipleOptions{}, true},
		{[]any{50, 32, 22, 0}, MultipleOptions{}, true},
		{[]any{"str", "var", "enum", 0}, MultipleOptions{}, true},
		{"", MultipleOptions{}, false},
		{nil, MultipleOptions{}, false},
		{[]any{}, MultipleOptions{}, false},
		{[]any{0}, MultipleOptions{}, true},
		{[]any{"0"}, MultipleOptions{}, true},
		{[]any{0, 3, 4, 5}, MultipleOptions{In: choices}, true},
		{[]any{0, 15, 20, 5}, MultipleOptions{In: choices}, false},
		{[]any{0, 5, 10, 11}, MultipleOptions{In: choices}, false},
		{[]any{"boo", "foo", "bar"}, MultipleOptions{In: []any{"foo", "bar", "baz"}}, false},
		{[]any{"foo", "1bar"}, MultipleOptions{In: choices}, false},
		{[]any{1, 5, 10, 11}, MultipleOptions{Max: 3}, false},
		{[]any{0, 5, 10, 11}, MultipleOptions{Max: 4}, true},
		{[]any{0, 5, 10, 11, 55}, MultipleOptions{Max: 4}, false},
		{[]any{"foo", "bar", "baz"}, MultipleOptions{Max: 3}, true},
		{[]any{"foo", "bar", "baz", "squirrel"}, MultipleOptions{Max: 3}, false},
		{[]any{0, 5, 10, 11}, MultipleOptions{Min: 3}, true},
		{[]any{0, 5, 10, 11, 55}, MultipleOptions{Min: 3}, true},
		{[]any{"foo", "bar", "baz"}, MultipleOptions{Min: 5}, false},
		{[]any{"foo", "bar", "baz", "squirrel"}, MultipleOptions{Min: 10}, false},
		{[]any{0, 5, 9}, MultipleOptions{In: choices, Max: 5}, true},
		{[]any{"0", "5", "9"}, MultipleOptions{In: choices, Max: 5}, true},
		{[]any{0, 5, 9, 8, 6, 2, 1}, MultipleOptions{In: choices, Max: 5}, false},
		{[]any{0, 5, 9, 8, 11}, MultipleOptions{In: choices, Max: 5}, false},
		{[]any{0, 5, 9}, MultipleOptions{In: choices, Max: 5, Min: 3}, true},
		{[]any{"", "5", "9"}, MultipleOptions{Max: 5, Min: 3}, false},
		{[]any{0, 5, 9, 8, 6, 2, 1}, MultipleOptions{In: choices, Max: 5, Min: 2}, false},
		{[]any{0, 5, 9, 8, 11}, MultipleOptions{In: choices, Max: 5, Min: 2}, false},
		{[]any{"2x", "3x"}, MultipleOptions{In: []any{1, 2, 3, 4, 5}}, false},
		{[]any{2, 3}, MultipleOptions{In: []any{"1x", "2x", "3x", "4x"}}, false},
		{[]any{"one"}, MultipleOptions{In: []any{"One", "Two"}}, false},
		{[]any{"Two"}, MultipleOptions{In: []any{"one", "two"}}, false},
		{[]any{"one"}, MultipleOptions{In: []any{"One", "Two"}, CaseInsensitive: true}, true},
		{[]any{"Two"}, MultipleOptions{In: []any{"one", "two"}, CaseInsensitive: true}, true},
		{[]any{"three"}, MultipleOptions{In: []any{"one", "two"}, CaseInsensitive: true}, false},
	}
	for _, tc := range cases {
		if got := Multiple(tc.value, tc.options); got != tc.want {
			t.Errorf("Multiple(%+v) = %v, want %v", tc, got, tc.want)
		}
	}
}
