package cakehash

import (
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// REV-68: Format reads values by key 0..n-1 as Hash.php:592 does (a map without
// key 0 or a list with a gap does not reindex).
func TestFormatReadsByNumericKey(t *testing.T) {
	// Map without key "0": extracted[0] has length 1, lookup("0") misses -> too few args.
	noZero := map[string]any{"a": map[string]any{"x": "only"}}
	if _, err := Format(noZero, []string{"a"}, "%s"); !errors.Is(err, phpfmt.ErrFormat) {
		t.Errorf("Format on map without key 0: err = %v, want phpfmt.ErrFormat", err)
	}

	// Map with a gap at key "1": j=0 finds "0", j=1 misses "1" -> too few args.
	gap := map[string]any{"a": map[string]any{"0": "first", "2": "third"}}
	if _, err := Format(gap, []string{"a"}, "%s"); !errors.Is(err, phpfmt.ErrFormat) {
		t.Errorf("Format on map with gap at key 1: err = %v, want phpfmt.ErrFormat", err)
	}

	// Map with keys 0 and 1 works.
	contiguous := map[string]any{"a": map[string]any{"0": "first", "1": "second"}}
	got, err := Format(contiguous, []string{"a"}, "[%s]")
	if err != nil {
		t.Fatalf("Format contiguous: %v", err)
	}
	want := []string{"[first]", "[second]"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Format contiguous = %#v, want %#v", got, want)
	}
}

// REV-68: SortNumeric compares as float64 like PHP SORT_NUMERIC, so 2^53+1 and
// 2^53 tie and keep their id order.
func TestSortNumericComparesAsFloat64(t *testing.T) {
	const a int64 = (1 << 53) + 1
	const b int64 = 1 << 53
	rows := []any{
		map[string]any{"name": "hi", "n": a},
		map[string]any{"name": "lo", "n": b},
	}
	got := Sort(rows, "{n}.n", Asc, SortType{Kind: SortNumeric}).([]any)
	// As float64, a and b are equal (9007199254740992.0), so id 0 ("hi") stays before id 1 ("lo").
	if got[0].(map[string]any)["name"] != "hi" || got[1].(map[string]any)["name"] != "lo" {
		t.Errorf("SortNumeric(2^53+1, 2^53) = %#v, want tie preserving order [hi, lo]", got)
	}
}

// REV-68: map[any]any is addressable by Get and Extract.
func TestMapAnyAnyAddressable(t *testing.T) {
	data := map[any]any{
		"users": []any{
			map[any]any{"name": "Alice", 0: "zero"},
			map[any]any{"name": "Bob", 0: "one"},
		},
	}
	if got := Get(data, "users.0.name", nil); got != "Alice" {
		t.Errorf("Get(users.0.name) = %#v, want Alice", got)
	}
	if got := Get(data, "users.1.0", nil); got != "one" {
		t.Errorf("Get(users.1.0) = %#v, want one", got)
	}
	got := Extract(data, "users.{n}.name")
	want := []any{"Alice", "Bob"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Extract = %#v, want %#v", got, want)
	}
}

// REV-68: Merge's next index does not wrap around math.MaxInt64 into MinInt64.
func TestMergeMaxInt64NoWrap(t *testing.T) {
	maxKey := strconv.FormatInt(math.MaxInt64, 10)
	minKey := strconv.FormatInt(math.MinInt64, 10)
	dst := map[string]any{maxKey: "a"}
	src := map[string]any{maxKey: "b"}
	got := Merge(dst, src).(map[string]any)
	if _, wrapped := got[minKey]; wrapped {
		t.Fatalf("Merge wrapped MaxInt64 into MinInt64: %#v", got)
	}
	if got[maxKey] != "a" || len(got) != 2 {
		t.Fatalf("Merge(MaxInt64) = %#v, want 2 entries without wrap", got)
	}
}

// REV-68: plain-path Insert and Expand are iterative so very deep paths cannot
// exhaust the call stack.
func TestDeepPlainPathInsertAndExpandIterative(t *testing.T) {
	const depth = 200_000
	path := strings.Repeat("a.", depth) + "leaf"

	inserted, err := Insert(map[string]any{}, path, 42)
	if err != nil {
		t.Fatalf("Insert deep path: %v", err)
	}
	if got := Get(inserted, path, nil); got != 42 {
		t.Fatalf("Get after deep Insert = %#v, want 42", got)
	}

	expanded, err := Expand(map[string]any{path: 99}, ".")
	if err != nil {
		t.Fatalf("Expand deep path: %v", err)
	}
	if got := Get(expanded, path, nil); got != 99 {
		t.Fatalf("Get after deep Expand = %#v, want 99", got)
	}
}
