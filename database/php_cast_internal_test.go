package database

import (
	"math"
	"testing"
)

// PHP's (int) reads a string up to the end of its leading number;
// gocake refuses what does not fit an int64 instead of wrapping.
func TestPHPInt(t *testing.T) {
	for in, want := range map[string]int64{
		"12abc": 12, "abc": 0, " 1e3": 1000, "-2.9": -2, "+0123.45e2": 12345, ".5": 0,
		"9223372036854775807": math.MaxInt64,
	} {
		if got, ok := phpInt(in); !ok || got != want {
			t.Errorf("phpInt(%q) = %d, %v; want %d", in, got, ok, want)
		}
	}
	for _, in := range []any{"9223372036854775808", "1e19", math.NaN(), []int{1}, nil} {
		if _, ok := phpInt(in); ok {
			t.Errorf("phpInt(%#v) converted", in)
		}
	}
}
