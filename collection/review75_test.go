package collection

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"testing"
)

// REV-75: consecutive {*} segments behave as ExtractTrait (a.{*}.{*} acts like
// a trailing {*}).
func TestExtractConsecutiveWildcards(t *testing.T) {
	items := New([]map[string]any{
		{"a": []any{[]any{1, 2}, []any{3}}},
	})
	got := items.Extract("a.{*}.{*}").ToList()
	want := []any{[]any{1, 2}, []any{3}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Extract(a.{*}.{*}) = %#v, want %#v", got, want)
	}
}

// REV-75: Unique stays lazy on repeated keys; ToMap collapses repeated keys to
// the last unique value (PHP's array result) while ToList keeps all unique values.
func TestUniqueRepeatedKeys(t *testing.T) {
	c := New([]string{"a"}).Append(New([]string{"b"})) // both keyed 0
	u := c.Unique(nil)
	equal(t, u.ToMap(), map[int]string{0: "b"})
	equal(t, u.ToList(), []string{"a", "b"})
}

// REV-75: Insert's Setter splits paths literally on "." like InsertIterator,
// so "{n}" sets the literal key "{n}" rather than acting as a Hash token.
func TestInsertSetterLiteralPath(t *testing.T) {
	rows := New([]map[string]any{{"a": 1}})
	got := Insert(rows, New([]any{5}), Setter[map[string]any]("{n}")).ToList()
	want := []map[string]any{{"a": 1, "{n}": 5}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Insert('{n}', [5]) = %#v, want %#v", got, want)
	}
}

// REV-75: ListNested lower-cases order ("DESC") and returns ErrInvalidOrder
// instead of panicking on an unknown order; Take(-1) panics (deliberate).
func TestListNestedCaseInsensitiveAndTakeNegative(t *testing.T) {
	rows := []row{{"id": 1, "children": []row{{"id": 2}}}}
	tree, err := ListNested(New(rows), TreeOrder("DESC"), Children[row]("children"))
	if err != nil {
		t.Fatalf("ListNested(DESC): %v", err)
	}
	equal(t, listed(tree), []any{1, 2})

	if _, err := ListNested(New(rows), TreeOrder("bogus"), Children[row]("children")); !errors.Is(err, ErrInvalidOrder) {
		t.Errorf("ListNested(bogus) err = %v, want ErrInvalidOrder", err)
	}

	panicked := false
	func() {
		defer func() { panicked = recover() != nil }()
		_ = New([]int{1, 2}).Take(-1)
	}()
	if !panicked {
		t.Error("Take(-1) did not panic")
	}
}

// REV-75: Unfold and {*} Extract skip non-iterable elements quietly, and
// LeavesOnly treats an element with an empty children slice as a leaf.
func TestUnfoldNonIterableAndLeavesOnlyEmptyChildren(t *testing.T) {
	c := New([]any{[]int{1, 2}, 42, "not-iterable", []int{3}})
	equal(t, c.Unfold().ToList(), []any{1, 2, 3})

	rows := New([]map[string]any{
		{"a": []any{1, 2}},
		{"a": 99},
		{"a": []any{3}},
	})
	equal(t, rows.Extract("a.{*}").ToList(), []any{1, 2, 3})

	treeRows := []row{
		{"id": 1, "children": []row{}},
		{"id": 2, "children": []row{{"id": 3, "children": []row{}}}},
	}
	leaves, err := ListNested(New(treeRows), LeavesOnly, Children[row]("children"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, listed(leaves), []any{1, 3})
}

// REV-75: TryToMap, TryCompile, and MarshalJSON return errors on unhashable
// any keys; JSON round trip of uint, uint64, and int64 keys works.
func TestUnhashableKeysAndIntegerKeyJSONRoundTrip(t *testing.T) {
	bad := FromSeq2(func(yield func(any, int) bool) {
		yield([]int{1, 2}, 99)
	})
	if _, err := bad.TryToMap(); err == nil {
		t.Error("TryToMap on slice key = nil, want error")
	}
	if _, err := bad.TryCompile(); err == nil {
		t.Error("TryCompile on slice key = nil, want error")
	}
	if _, err := json.Marshal(bad); err == nil {
		t.Error("MarshalJSON on slice key = nil, want error")
	}

	uOrig := FromMap(map[uint]string{0: "zero", 42: "forty-two"})
	uJSON, err := json.Marshal(uOrig)
	if err != nil {
		t.Fatalf("Marshal uint: %v", err)
	}
	var uBack Collection[uint, string]
	if err := json.Unmarshal(uJSON, &uBack); err != nil {
		t.Fatalf("Unmarshal uint (%s): %v", uJSON, err)
	}
	equal(t, uBack.ToMap(), uOrig.ToMap())

	u64Orig := FromMap(map[uint64]string{1: "one", math.MaxUint64: "max"})
	u64JSON, err := json.Marshal(u64Orig)
	if err != nil {
		t.Fatalf("Marshal uint64: %v", err)
	}
	var u64Back Collection[uint64, string]
	if err := json.Unmarshal(u64JSON, &u64Back); err != nil {
		t.Fatalf("Unmarshal uint64 (%s): %v", u64JSON, err)
	}
	equal(t, u64Back.ToMap(), u64Orig.ToMap())

	i64Orig := FromMap(map[int64]string{math.MinInt64: "min", 0: "zero", math.MaxInt64: "max"})
	i64JSON, err := json.Marshal(i64Orig)
	if err != nil {
		t.Fatalf("Marshal int64: %v", err)
	}
	var i64Back Collection[int64, string]
	if err := json.Unmarshal(i64JSON, &i64Back); err != nil {
		t.Fatalf("Unmarshal int64 (%s): %v", i64JSON, err)
	}
	equal(t, i64Back.ToMap(), i64Orig.ToMap())
}

// REV-75: GroupBy and Transpose hand out cloned slices so mutating one read
// does not corrupt subsequent reads.
func TestGroupByAndTransposeCopySlices(t *testing.T) {
	g, err := GroupBy(New([]int{1, 2, 3, 4}), func(v int) int { return v % 2 })
	if err != nil {
		t.Fatal(err)
	}
	first := g.ToMap()
	first[0][0] = 999
	second := g.ToMap()
	if second[0][0] != 2 {
		t.Errorf("GroupBy slice mutation leaked: got %v", second[0])
	}

	tr, err := Transpose(New([][]int{{1, 2}, {3, 4}}))
	if err != nil {
		t.Fatal(err)
	}
	cols1 := tr.ToList()
	cols1[0][0] = 999
	cols2 := tr.ToList()
	if cols2[0][0] != 1 {
		t.Errorf("Transpose slice mutation leaked: got %v", cols2[0])
	}
}
