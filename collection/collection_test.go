package collection

import (
	"encoding/json"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// generator returns a collection over pairs that can be read only once,
// like the PHP generators CakePHP's data providers use as the second
// source of each test.
func generator[K comparable, V any](keys []K, values []V) Collection[K, V] {
	read := false
	return FromSeq2(func(yield func(K, V) bool) {
		if read {
			return
		}
		read = true
		for i, k := range keys {
			if !yield(k, values[i]) {
				return
			}
		}
	})
}

// ordered returns a re-readable collection over pairs in the given order
// (a PHP array with string keys).
func ordered[K comparable, V any](keys []K, values []V) Collection[K, V] {
	return FromSeq2(func(yield func(K, V) bool) {
		for i, k := range keys {
			if !yield(k, values[i]) {
				return
			}
		}
	})
}

// sources returns the two sources CakePHP's providers give a test: the
// array itself, and a generator over it.
func sources[K comparable, V any](keys []K, values []V) map[string]Collection[K, V] {
	return map[string]Collection[K, V]{
		"array":    ordered(keys, values),
		"iterator": generator(keys, values),
	}
}

var abcd = []string{"a", "b", "c", "d"}

func simple() map[string]Collection[string, int] {
	return sources(abcd, []int{1, 2, 3, 4})
}

type pair struct {
	k any
	v any
}

func collect[K comparable, V any](c Collection[K, V]) []pair {
	var out []pair
	for k, v := range c.All() {
		out = append(out, pair{k, v})
	}
	return out
}

func equal(t *testing.T, got, want any) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

type row = map[string]any

// A slice becomes a collection keyed by index, and reading it gives the
// slice back: the starting point of every chain.
//
// Ports: Collection/CollectionTest::testArrayIsWrapped, Collection/FunctionsTest::testCollection, Collection/FunctionsGlobalTest::testCollection, Collection/CollectionTest::testToList, Collection/CollectionTest::testToArray
func TestNewWrapsSlice(t *testing.T) {
	items := []int{1, 2, 3}
	equal(t, New(items).ToMap(), map[int]int{0: 1, 1: 2, 2: 3})
	equal(t, New(items).ToList(), items)
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) { equal(t, c.ToList(), []int{1, 2, 3, 4}) })
	}
	data := map[string]int{"a": 1, "b": 2, "c": 3, "d": 4}
	equal(t, FromMap(data).ToMap(), data)
}

// Any sequence can be wrapped, and reading the collection yields its
// pairs unchanged.
//
// Ports: Collection/CollectionTest::testIteratorIsWrapped
func TestFromSeq2WrapsIterator(t *testing.T) {
	seq := maps.All(map[int]int{0: 1, 1: 2, 2: 3})
	equal(t, FromSeq2(seq).ToMap(), maps.Collect(seq))
}

// Each visits every pair in order, with the key, and returns the
// collection for chaining.
//
// Ports: Collection/CollectionTest::testEach
func TestEach(t *testing.T) {
	var results []pair
	FromMap(map[string]int{"a": 1, "b": 2, "c": 3}).Each(func(v int, k string) {
		results = append(results, pair{k, v})
	})
	equal(t, results, []pair{{"a", 1}, {"b", 2}, {"c", 3}})
}

// Filter without a callback keeps the values PHP reads as true, which is
// how a list of optional values is compacted.
//
// Ports: Collection/CollectionTest::testFilterNoCallback
func TestFilterNoCallback(t *testing.T) {
	items := []any{1, 2, 0, 3, false, 4, nil, 5, ""}
	keys := []int{0, 1, 2, 3, 4, 5, 6, 7, 8}
	for name, c := range sources(keys, items) {
		t.Run(name, func(t *testing.T) {
			equal(t, c.Filter(nil).ToList(), []any{1, 2, 3, 4, 5})
		})
	}
}

// Filter keeps keys, and its result chains like any collection.
//
// Ports: Collection/CollectionTest::testFilterChaining, Collection/Iterator/FilterIteratorTest::testFilter
func TestFilterChaining(t *testing.T) {
	filtered := FromMap(map[string]int{"a": 1, "b": 2, "c": 3}).Filter(func(v int, _ string) bool { return v > 2 })
	var results []pair
	filtered.Each(func(v int, k string) { results = append(results, pair{k, v}) })
	equal(t, results, []pair{{"c", 3}})

	var keys []int
	got := New([]int{1, 2, 3}).Filter(func(v, k int) bool {
		keys = append(keys, k)
		return v == 2
	}).ToMap()
	equal(t, got, map[int]int{1: 2})
	equal(t, keys, []int{0, 1, 2})
}

// Reject is Filter inverted; without a callback it keeps the values PHP
// reads as false.
//
// Ports: Collection/CollectionTest::testReject
func TestReject(t *testing.T) {
	equal(t, New([]int{}).Reject(func(int, int) bool { return false }).ToMap(), map[int]int{})
	got := ordered([]string{"a", "b", "c"}, []any{nil, 2, false}).Reject(nil).ToMap()
	equal(t, got, map[string]any{"a": nil, "c": false})
	got2 := FromMap(map[string]int{"a": 1, "b": 2, "c": 3}).Reject(func(v int, _ string) bool { return v > 2 }).ToMap()
	equal(t, got2, map[string]int{"a": 1, "b": 2})
}

// Unique keeps the first element of each identity; the identity may be
// computed, from the value or the key.
//
// Ports: Collection/CollectionTest::testUnique
func TestUnique(t *testing.T) {
	equal(t, New([]int{}).Unique(nil).ToMap(), map[int]int{})
	equal(t, FromMap(map[string]int{"a": 1, "b": 2, "c": 3}).Unique(nil).ToMap(), map[string]int{"a": 1, "b": 2, "c": 3})
	c := FromMap(map[string]int{"a": 1, "b": 2, "c": 1, "d": 2, "e": 1, "f": 3})
	want := map[string]int{"a": 1, "b": 2, "f": 3}
	equal(t, c.Unique(nil).ToMap(), want)
	equal(t, c.Unique(func(v int, _ string) any { return strings.Repeat("x", v) }).ToMap(), want)
	equal(t, c.Unique(func(_ int, k string) any { return k }).ToMap(), c.ToMap())

	// Values Go cannot hash (slices) are compared by contents, as PHP
	// compares arrays.
	lists := New([]any{[]int{1}, []int{1}, []int{2}, map[string]int{"a": 1}, map[string]int{"a": 1}})
	equal(t, lists.Unique(nil).ToList(), []any{[]int{1}, []int{2}, map[string]int{"a": 1}})
}

// Every stops at the first failure; Some at the first success. Both see
// the keys.
//
// Ports: Collection/CollectionTest::testEveryReturnTrue, Collection/CollectionTest::testEveryReturnFalse, Collection/CollectionTest::testAnyReturnTrue, Collection/CollectionTest::testAnyReturnFalse, Collection/CollectionTest::testSomeReturnTrue, Collection/CollectionTest::testSomeReturnFalse
func TestEverySome(t *testing.T) {
	c := FromMap(map[string]int{"a": 1, "b": 2, "c": 3})
	var seen []pair
	record := func(pass func(k string) bool) func(int, string) bool {
		seen = nil
		return func(v int, k string) bool {
			seen = append(seen, pair{k, v})
			return pass(k)
		}
	}
	all := []pair{{"a", 1}, {"b", 2}, {"c", 3}}
	if !c.Every(record(func(string) bool { return true })) {
		t.Error("Every = false")
	}
	equal(t, seen, all)
	if c.Every(record(func(k string) bool { return k != "b" })) {
		t.Error("Every = true")
	}
	equal(t, seen, all[:2])

	if New([]int{}).Some(func(int, int) bool { return true }) {
		t.Error("Some on empty = true")
	}
	if !c.Some(record(func(k string) bool { return k == "b" })) {
		t.Error("Some = false")
	}
	equal(t, seen, all[:2])
	if c.Some(record(func(string) bool { return false })) {
		t.Error("Some = true")
	}
	equal(t, seen, all)
}

// Contains compares strictly: the string "2" is not the integer 2.
//
// Ports: Collection/CollectionTest::testContains
func TestContains(t *testing.T) {
	if New([]any{}).Contains("a") {
		t.Error("empty contains a")
	}
	c := Map(FromMap(map[string]int{"a": 1, "b": 2, "c": 3}), func(v int, _ string) any { return v })
	for value, want := range map[any]bool{2: true, 1: true, 10: false, "2": false, int64(2): false} {
		if got := c.Contains(value); got != want {
			t.Errorf("Contains(%#v) = %v", value, got)
		}
	}
	if !New([]any{[]int{1, 2}}).Contains([]int{1, 2}) {
		t.Error("slice by value not found")
	}
}

// Map replaces each value and keeps its key.
//
// Ports: Collection/CollectionTest::testMap, Collection/Iterator/ReplaceIteratorTest::testReplace
func TestMap(t *testing.T) {
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			got := Map(c, func(v int, _ string) int { return v * v }).ToMap()
			equal(t, got, map[string]int{"a": 1, "b": 4, "c": 9, "d": 16})
		})
	}
	var keys []int
	got := Map(New([]int{1, 2, 3}), func(v, k int) int {
		keys = append(keys, k)
		if v > 1 {
			return v * v
		}
		return v
	}).ToList()
	equal(t, got, []int{1, 4, 9})
	equal(t, keys, []int{0, 1, 2})
}

// Reduce folds from an initial value; the method form starts from the
// first value.
//
// Ports: Collection/CollectionTest::testReduceWithInitialValue, Collection/CollectionTest::testReduceWithoutInitialValue
func TestReduce(t *testing.T) {
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			got := Reduce(c, func(acc, v int, _ string) int { return acc + v }, 10)
			equal(t, got, 20)
		})
	}
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			equal(t, c.Reduce(func(acc, v int, _ string) int { return acc + v }), 10)
		})
	}
	equal(t, New([]int{}).Reduce(func(acc, v, _ int) int { return acc + v }), 0)
}

// Extract reads a path out of each element, nil where it is missing, and
// keeps the keys.
//
// Ports: Collection/CollectionTest::testExtract, Collection/Iterator/ExtractIteratorTest::testExtractFromArrayShallow, Collection/Iterator/ExtractIteratorTest::testExtractFromArrayDeep, Collection/Iterator/ExtractIteratorTest::testExtractWithCallable
func TestExtract(t *testing.T) {
	items := []any{row{"a": row{"b": row{"c": 1}}}, 2}
	for name, c := range sources([]int{0, 1}, items) {
		t.Run(name, func(t *testing.T) {
			equal(t, c.Extract("a.b.c").ToMap(), map[any]any{0: 1, 1: nil})
		})
	}
	shallow := New([]row{{"a": 1, "b": 2}, {"a": 3, "b": 4}})
	equal(t, shallow.Extract("a").ToList(), []any{1, 3})
	equal(t, shallow.Extract("b").ToList(), []any{2, 4})
	equal(t, shallow.Extract("c").ToList(), []any{nil, nil})
	deep := New([]row{
		{"a": row{"b": row{"c": 10}}, "b": 2},
		{"a": row{"b": row{"d": 15}}, "b": 4},
		{"a": row{"x": row{"z": 20}}, "b": 4},
		{"a": row{"b": row{"c": 25}}, "b": 2},
	})
	equal(t, deep.Extract("a.b.c").ToList(), []any{10, nil, nil, 25})
	// A callable path is Map.
	equal(t, Map(shallow, func(v row, _ int) any { return v["b"] }).ToList(), []any{2, 4})
}

// stringMap is an ArrayAccess object: a cakehash.Container.
type stringMap struct {
	keys   []string
	values map[string]any
}

func (m stringMap) Lookup(key string) (any, bool) { v, ok := m.values[key]; return v, ok }
func (m stringMap) All() iter.Seq2[string, any] {
	return func(yield func(string, any) bool) {
		for _, k := range m.keys {
			if !yield(k, m.values[k]) {
				return
			}
		}
	}
}

type comment struct {
	ID       int `orm:"id"`
	AuthorID int
	Body     string
	Voters   []voter
}

type voter struct{ ID int }

// Paths read ArrayAccess objects and entities (structs, by property
// name), not only arrays.
//
// Ports: Collection/Iterator/ExtractIteratorTest::testExtractFromObjectShallow
func TestExtractFromObject(t *testing.T) {
	items := New([]any{
		stringMap{[]string{"a", "b"}, map[string]any{"a": 1, "b": 2}},
		stringMap{[]string{"a", "b"}, map[string]any{"a": 3, "b": 4}},
	})
	equal(t, items.Extract("a").ToList(), []any{1, 3})
	equal(t, items.Extract("b").ToList(), []any{2, 4})
	equal(t, items.Extract("c").ToList(), []any{nil, nil})

	entities := New([]*comment{{ID: 1, AuthorID: 7, Body: "x"}, nil})
	equal(t, entities.Extract("id").ToList(), []any{1, nil})
	equal(t, entities.Extract("author_id").ToList(), []any{7, nil})
	equal(t, entities.Extract("Body").ToList(), []any{"x", nil})
	equal(t, entities.Extract("body.length").ToList(), []any{nil, nil})
}

// {*} reaches into nested lists: the comments' ids of all articles, as
// one flat list, nil where an element lacks the property.
//
// Ports: Collection/CollectionTest::testUnfoldedExtract
func TestUnfoldedExtract(t *testing.T) {
	items := New([]row{
		{"comments": []any{row{"id": 1}, row{"id": 2}}},
		{"comments": []any{row{"id": 3}, row{"id": 4}}},
		{"comments": []any{row{"id": 7}, row{"nope": 8}}},
	})
	equal(t, items.Extract("comments.{*}.id").ToList(), []any{1, 2, 3, 4, 7, nil})

	nested := New([]row{
		{"comments": []any{row{"voters": []any{row{"id": 1}, row{"id": 2}}}}},
		{"comments": []any{row{"voters": []any{row{"id": 3}, row{"id": 4}}}}},
		{"comments": []any{row{"voters": []any{row{"id": 5}, row{"nope": "fail"}, row{"id": 6}}}}},
		{"comments": []any{row{"not_voters": []any{row{"id": 5}}}}},
		{"not_comments": []any{}},
	})
	extracted := nested.Extract("comments.{*}.voters.{*}.id")
	want := []any{1, 2, 3, 4, 5, nil, 6}
	equal(t, extracted.ToList(), want)
	equal(t, extracted.ToMap(), map[any]any{0: 1, 1: 2, 2: 3, 3: 4, 4: 5, 5: nil, 6: 6})

	entities := New([]comment{{Voters: []voter{{1}, {2}}}, {Voters: []voter{{3}}}})
	equal(t, entities.Extract("voters.{*}.ID").ToList(), []any{1, 2, 3})
	// A trailing {*} reads what was reached before it.
	equal(t, Path[row]("comments.{*}")(row{"comments": []any{1}}), []any{1})
}

// Avg is the mean of numbers, ok false for none; a property's mean maps
// the elements first.
//
// Ports: Collection/CollectionTest::testAvg, Collection/CollectionTest::testAvgWithEmptyCollection, Collection/CollectionTest::testAvgWithMatcher
func TestAvg(t *testing.T) {
	for name, c := range sources([]int{0, 1, 2}, []int{1, 2, 3}) {
		t.Run(name, func(t *testing.T) {
			avg, ok := Avg(c)
			equal(t, avg, 2.0)
			equal(t, ok, true)
		})
	}
	rows := []row{{"foo": 1}, {"foo": 2}, {"foo": 3}}
	for name, c := range sources([]int{0, 1, 2}, rows) {
		t.Run(name, func(t *testing.T) {
			avg, _ := Avg(Map(c, func(v row, _ int) int { return v["foo"].(int) }))
			equal(t, avg, 2.0)
		})
	}
	if _, ok := Avg(New([]int{})); ok {
		t.Error("Avg of nothing is ok")
	}
	// PHP's [null, null] averages to 0; Go's zero values do too.
	avg, ok := Avg(New([]int{0, 0}))
	equal(t, avg, 0.0)
	equal(t, ok, true)
}

// Median sorts the values: the middle one, or the mean of the two in the
// middle.
//
// Ports: Collection/CollectionTest::testMedian, Collection/CollectionTest::testMedianWithEmptyCollection, Collection/CollectionTest::testMedianEven, Collection/CollectionTest::testMedianWithMatcher
func TestMedian(t *testing.T) {
	for name, c := range sources([]int{0, 1, 2}, []int{5, 2, 4}) {
		t.Run(name, func(t *testing.T) {
			m, ok := Median(c)
			equal(t, m, 4.0)
			equal(t, ok, true)
		})
	}
	if _, ok := Median(New([]int{})); ok {
		t.Error("Median of nothing is ok")
	}
	m, _ := Median(New([]int{0, 0}))
	equal(t, m, 0.0)
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			m, _ := Median(c)
			equal(t, m, 2.5)
		})
	}
	totals := []row{
		{"invoice": row{"total": 400}},
		{"invoice": row{"total": 500}},
		{"invoice": row{"total": 200}},
		{"invoice": row{"total": 100}},
		{"invoice": row{"total": 333}},
	}
	for name, c := range sources([]int{0, 1, 2, 3, 4}, totals) {
		t.Run(name, func(t *testing.T) {
			total := Path[row]("invoice.total")
			m, _ := Median(Map(c, func(v row, _ int) int { return total(v).(int) }))
			equal(t, m, 333.0)
		})
	}
}

// Sum adds numbers; summing a property maps it out first.
//
// Ports: Collection/CollectionTest::testSumOf, Collection/CollectionTest::testSumOfCallable, Collection/CollectionTest::testSumOfWithIdentity
func TestSum(t *testing.T) {
	ints := []row{{"invoice": row{"total": 100}}, {"invoice": row{"total": 200}}}
	floats := []row{{"invoice": row{"total": 100.0}}, {"invoice": row{"total": 200.0}}}
	total := Path[row]("invoice.total")
	for name, c := range sources([]int{0, 1}, ints) {
		t.Run(name, func(t *testing.T) {
			equal(t, Sum(Map(c, func(v row, _ int) int { return total(v).(int) })), 300)
		})
	}
	for name, c := range sources([]int{0, 1}, floats) {
		t.Run(name, func(t *testing.T) {
			equal(t, Sum(Map(c, func(v row, _ int) float64 { return v["invoice"].(row)["total"].(float64) })), 300.0)
		})
	}
	equal(t, Sum(New([]int{1, 2, 3})), 6)
	equal(t, Sum(FromMap(map[string]int{"a": 1, "b": 4, "c": 6})), 11)
}

// Take reads the first n elements and no more; Skip leaves them out. Keys
// are kept.
//
// Ports: Collection/CollectionTest::testTake, Collection/CollectionTest::testSkip, Collection/CollectionTest::testSkipOverflow
func TestTakeSkip(t *testing.T) {
	c := New([]int{1, 2, 3, 4})
	equal(t, c.Take(2).ToList(), []int{1, 2})
	equal(t, c.Take(3).ToList(), []int{1, 2, 3})
	equal(t, c.Take(500).ToList(), []int{1, 2, 3, 4})
	equal(t, c.Take(1).ToList(), []int{1})
	equal(t, c.Take(0).ToList(), []int{})
	equal(t, c.Skip(2).Take(2).ToMap(), map[int]int{2: 3, 3: 4})

	five := New([]int{1, 2, 3, 4, 5})
	equal(t, five.Skip(2).ToList(), []int{3, 4, 5})
	equal(t, five.Skip(0).ToList(), []int{1, 2, 3, 4, 5})
	equal(t, five.Skip(3).ToList(), []int{4, 5})
	equal(t, five.Skip(4).ToList(), []int{5})
	equal(t, New([]int{1, 2, 3}).Skip(3).ToMap(), map[int]int{})
	equal(t, New([]int{1, 2, 3}).Skip(4).ToMap(), map[int]int{})

	// Take stops reading the source after n elements.
	read := 0
	counted := FromSeq(func(yield func(int) bool) {
		for i := range 10 {
			read++
			if !yield(i) {
				return
			}
		}
	})
	equal(t, counted.Take(2).ToList(), []int{0, 1})
	equal(t, read, 2)
}

// days is a sequence of dates, a Traversable that is not an Iterator in
// PHP (DatePeriod).
func days(from string, n int) Collection[int, time.Time] {
	start, _ := time.Parse(time.DateOnly, from)
	return FromSeq(func(yield func(time.Time) bool) {
		for i := range n {
			if !yield(start.AddDate(0, 0, i)) {
				return
			}
		}
	})
}

func dates(t *testing.T, c Collection[int, time.Time]) []string {
	t.Helper()
	var out []string
	for _, d := range c.All() {
		out = append(out, d.Format(time.DateOnly))
	}
	return out
}

// Any sequence works as a source: dates generated on the fly.
//
// Ports: Collection/CollectionTest::testTakeWithTraversableNonIterator, Collection/CollectionTest::testSkipWithTraversableNonIterator, Collection/CollectionTest::testFirstWithTraversableNonIterator, Collection/CollectionTest::testLastWithTraversableNonIterator
func TestDateSequence(t *testing.T) {
	period := days("2017-01-01", 6)
	equal(t, dates(t, period.Skip(1).Take(3)), []string{"2017-01-02", "2017-01-03", "2017-01-04"})
	equal(t, dates(t, period.Skip(3)), []string{"2017-01-04", "2017-01-05", "2017-01-06"})
	first, _ := period.First()
	equal(t, first.Format(time.DateOnly), "2017-01-01")
	last, _ := period.Last()
	equal(t, last.Format(time.DateOnly), "2017-01-06")
}

// Last returns the final value, of a mapped collection too, and reports
// an empty collection.
//
// Ports: Collection/CollectionTest::testLast, Collection/CollectionTest::testLastWithEmptyCollection, Collection/CollectionTest::testLastWithCountable, Collection/CollectionTest::testLastWithEmptyCountable, Collection/CollectionTest::testLastWithNonRewindableIterator
func TestLast(t *testing.T) {
	c := New([]int{1, 2, 3})
	v, ok := c.Last()
	equal(t, []any{v, ok}, []any{3, true})
	v, _ = Map(c, func(e, _ int) int { return e * 2 }).Last()
	equal(t, v, 6)
	_, ok = New([]int{}).Last()
	equal(t, ok, false)
	_, ok = FromSeq(slices.Values([]int{})).Last()
	equal(t, ok, false)
	v, _ = generator([]int{0, 1, 2}, []int{1, 2, 3}).Last()
	equal(t, v, 3)
}

// TakeLast keeps the last n pairs in order, whether or not the size is
// known, and refuses n < 1.
//
// Ports: Collection/CollectionTest::testLastN, Collection/CollectionTest::testLastNtWithOverflow, Collection/CollectionTest::testLastNtWithOddData, Collection/CollectionTest::testLastNtWithCountable, Collection/CollectionTest::testLastNtWithNegative
func TestTakeLast(t *testing.T) {
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			equal(t, collect(c.Buffered().TakeLast(3)), []pair{{"b", 2}, {"c", 3}, {"d", 4}})
		})
	}
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			equal(t, c.TakeLast(10).ToMap(), map[string]int{"a": 1, "b": 2, "c": 3, "d": 4})
		})
	}
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			equal(t, collect(c.Take(3).TakeLast(2)), []pair{{"b", 2}, {"c", 3}})
		})
	}
	zeroToFive := New([]int{0, 1, 2, 3, 4, 5})
	equal(t, zeroToFive.TakeLast(2).ToList(), []int{4, 5})
	equal(t, zeroToFive.TakeLast(1).ToList(), []int{5})
	equal(t, FromSeq(slices.Values([]int{0, 1, 2, 3, 4, 5})).TakeLast(4).ToList(), []int{2, 3, 4, 5})

	defer func() {
		if r := recover(); r != "collection: TakeLast requires a number greater than 0" {
			t.Errorf("recover() = %v", r)
		}
	}()
	New([]int{1}).TakeLast(-1)
}

// Appended pairs keep their keys: ToMap lets later keys win, ToList keeps
// every value.
//
// Ports: Collection/CollectionTest::testAppend, Collection/CollectionTest::testAppendItem, Collection/CollectionTest::testAppendIterator, Collection/CollectionTest::testAppendNotCollectionInstance
func TestAppend(t *testing.T) {
	equal(t, New([]int{1, 2, 3}).Append(New([]int{4, 5, 6})).ToList(), []int{1, 2, 3, 4, 5, 6})
	ab := ordered([]string{"a", "b"}, []int{1, 2})
	combined := ab.Append(ordered([]string{"c", "a"}, []int{3, 4}))
	equal(t, combined.ToMap(), map[string]int{"a": 4, "b": 2, "c": 3})
	equal(t, collect(combined.Compile()), []pair{{"a", 4}, {"b", 2}, {"c", 3}})

	equal(t, New([]int{1, 2, 3}).AppendItem(4, 0).ToList(), []int{1, 2, 3, 4})
	equal(t, ab.AppendItem(3, "c").AppendItem(4, "a").ToMap(), map[string]int{"a": 4, "b": 2, "c": 3})

	equal(t, New([]int{1, 2, 3}).Append(FromSeq(slices.Values([]int{4, 5, 6}))).ToList(), []int{1, 2, 3, 4, 5, 6})

	// A type that embeds Collection appends as a Collection does.
	type numbers struct{ Collection[int, int] }
	n := numbers{New([]int{1, 2, 3})}
	equal(t, n.Append(New([]int{4, 5, 6})).ToList(), []int{1, 2, 3, 4, 5, 6})
}

// Prepended pairs come first, keys kept.
//
// Ports: Collection/CollectionTest::testPrepend, Collection/CollectionTest::testPrependItem, Collection/CollectionTest::testPrependItemPreserveKeys
func TestPrepend(t *testing.T) {
	equal(t, Map(New([]int{1, 2, 3}), func(v, _ int) any { return v }).Prepend(New([]any{"a"})).ToList(), []any{"a", 1, 2, 3})
	cd := ordered([]string{"c", "d"}, []int{3, 4})
	prepended := cd.Prepend(ordered([]string{"a", "b"}, []int{1, 2}))
	equal(t, collect(prepended), []pair{{"a", 1}, {"b", 2}, {"c", 3}, {"d", 4}})

	equal(t, Map(New([]int{1, 2, 3}), func(v, _ int) any { return v }).PrependItem("a", 0).ToList(), []any{"a", 1, 2, 3})
	items := cd.PrependItem(2, "b").PrependItem(1, "a")
	equal(t, collect(items), []pair{{"a", 1}, {"b", 2}, {"c", 3}, {"d", 4}})
}

// Compile runs the steps once: reading the result again does not call the
// callbacks again.
//
// Ports: Collection/CollectionTest::testCompile
func TestCompile(t *testing.T) {
	var results []pair
	compiled := Map(ordered([]string{"a", "b", "c"}, []int{1, 2, 3}), func(v int, k string) int {
		results = append(results, pair{k, v})
		return v + 3
	}).Compile()
	want := []pair{{"a", 4}, {"b", 5}, {"c", 6}}
	equal(t, collect(compiled), want)
	equal(t, collect(compiled), want)
	equal(t, results, []pair{{"a", 1}, {"b", 2}, {"c", 3}})
}

// Buffered makes a one-time source readable again, and a partial read
// resumes where it stopped.
//
// Ports: Collection/CollectionTest::testBuffered, Collection/CollectionTest::testBufferedIterator, Collection/Iterator/BufferedIteratorTest::testBufferItems, Collection/Iterator/BufferedIteratorTest::testCount, Collection/Iterator/BufferedIteratorTest::testBufferPartial
func TestBuffered(t *testing.T) {
	buffered := generator([]string{"a", "b", "c"}, []int{4, 5, 6}).Buffered()
	want := map[string]int{"a": 4, "b": 5, "c": 6}
	equal(t, buffered.ToMap(), want)
	equal(t, buffered.ToMap(), want)

	rows := New([]row{{"myField": "1"}, {"myField": "2"}, {"myField": "3"}}).Buffered()
	for _, f := range []string{"1", "2", "3", "3", "2", "1"} {
		if _, ok := rows.FirstMatch(map[string]any{"myField": f}); !ok {
			t.Errorf("myField %s not found", f)
		}
	}

	// What was read is kept even if the source changes afterwards.
	source := map[string]int{"a": 1, "b": 2, "c": 3}
	items := FromMap(source).Buffered()
	first := items.ToMap()
	source["c"] = 5
	equal(t, items.ToMap(), first)

	equal(t, FromMap(map[string]int{"a": 1, "b": 2, "c": 3}).Buffered().Count(), 3)
	once := generator([]string{"a", "b", "c"}, []int{1, 2, 3}).Buffered()
	equal(t, once.Count(), 3)
	equal(t, once.ToMap(), map[string]int{"a": 1, "b": 2, "c": 3})

	partial := generator([]int{0, 1, 2}, []int{1, 2, 3}).Buffered()
	for k := range partial.All() {
		if k == 1 {
			break
		}
	}
	equal(t, partial.ToList(), []int{1, 2, 3})
}

// MarshalJSON writes a list as a JSON array and keyed elements as an
// object, as json_encode writes the PHP array.
//
// Ports: Collection/CollectionTest::testToJson
func TestToJSON(t *testing.T) {
	got, err := json.Marshal(New([]int{1, 2, 3, 4}))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, string(got), "[1,2,3,4]")
	got, _ = json.Marshal(ordered([]string{"b", "a"}, []int{1, 2}))
	equal(t, string(got), `{"b":1,"a":2}`)
	got, _ = json.Marshal(New([]int{1, 2}).Skip(1))
	equal(t, string(got), `{"1":2}`)
	got, _ = json.Marshal(New([]int{}))
	equal(t, string(got), "[]")
}

// Count counts every pair, repeated keys included; CountKeys counts the
// keys ToMap keeps.
//
// Ports: Collection/CollectionTest::testCollectionCount, Collection/CollectionTest::testCollectionCountKeys
func TestCount(t *testing.T) {
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			list := c.Buffered()
			equal(t, list.Append(list.Collection).Count(), 8)
		})
	}
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			list := c.Buffered()
			equal(t, list.Append(list.Collection).CountKeys(), 4)
		})
	}
}

// Match keeps the elements whose paths equal the conditions, compared
// loosely; FirstMatch returns the first of them.
//
// Ports: Collection/CollectionTest::testMatch, Collection/CollectionTest::testFirstMatch
func TestMatch(t *testing.T) {
	items := []row{
		{"id": 1, "name": "foo", "thing": row{"parent_id": 10}},
		{"id": 2, "name": "bar", "thing": row{"parent_id": 11}},
		{"id": 3, "name": "baz", "thing": row{"parent_id": 10}},
	}
	c := New(items)
	equal(t, c.Match(map[string]any{"thing.parent_id": 10, "name": "baz"}).ToMap(), map[int]row{2: items[2]})
	equal(t, c.Match(map[string]any{"thing.parent_id": 10}).ToMap(), map[int]row{0: items[0], 2: items[2]})
	equal(t, c.Match(map[string]any{"thing.parent_id": 500}).ToMap(), map[int]row{})
	equal(t, c.Match(map[string]any{"parent_id": 10, "name": "baz"}).ToMap(), map[int]row{})
	equal(t, c.Match(map[string]any{"thing.parent_id": "10"}).Count(), 2)

	m, _ := c.FirstMatch(map[string]any{"thing.parent_id": 10})
	equal(t, m, items[0])
	m, _ = c.FirstMatch(map[string]any{"thing.parent_id": 10, "name": "baz"})
	equal(t, m, items[2])
	_, ok := c.FirstMatch(map[string]any{"name": "nobody"})
	equal(t, ok, false)
}

// StopWhen ends the collection before the first element that meets a
// condition, given as a function or as match conditions.
//
// Ports: Collection/CollectionTest::testStopWhenCallable, Collection/CollectionTest::testStopWhenWithArray
func TestStopWhen(t *testing.T) {
	for name, c := range simple() {
		t.Run(name, func(t *testing.T) {
			got := c.StopWhen(func(v int, _ string) bool { return v > 3 }).ToMap()
			equal(t, got, map[string]int{"a": 1, "b": 2, "c": 3})
		})
	}
	items := New([]row{{"foo": "bar"}, {"foo": "baz"}, {"foo": "foo"}})
	equal(t, items.StopWhen(Matcher[int, row](map[string]any{"foo": "baz"})).ToList(), []row{{"foo": "bar"}})
}

// Unfold flattens one level of nested sequences, collections included.
//
// Ports: Collection/CollectionTest::testUnfold, Collection/CollectionTest::testUnfoldEmptyLevels, Collection/CollectionTest::testUnfoldWithCallable
func TestUnfold(t *testing.T) {
	nested := New([]any{[]int{1, 2, 3, 4}, []any{5, 6}, []int{7, 8}})
	equal(t, nested.Unfold().ToList(), []any{1, 2, 3, 4, 5, 6, 7, 8})
	mixed := New([]any{[]int{1, 2}, New([]int{3, 4})})
	equal(t, mixed.Unfold().ToList(), []any{1, 2, 3, 4})
	equal(t, collect(mixed.Unfold()), []pair{{0, 1}, {1, 2}, {2, 3}, {3, 4}})

	equal(t, New([]any{[]int{}, []int{1, 2}, []int{}}).Unfold().ToList(), []any{1, 2})
	equal(t, New([]any{}).Unfold().ToList(), []any{})

	ranges := UnfoldFunc(New([]int{1, 2, 3}), func(v, _ int) iter.Seq[int] {
		return func(yield func(int) bool) {
			for i := v; i <= v*2; i++ {
				if !yield(i) {
					return
				}
			}
		}
	})
	equal(t, ranges.ToList(), []int{1, 2, 2, 3, 4, 3, 4, 5, 6})
}

// Through passes the collection to a function and continues with what it
// returns.
//
// Ports: Collection/CollectionTest::testThrough, Collection/CollectionTest::testThroughReturnArray
func TestThrough(t *testing.T) {
	c := New([]int{1, 2, 3}).Through(func(c Collection[int, int]) Collection[int, int] {
		return c.Append(New(c.ToList()))
	})
	equal(t, c.ToList(), []int{1, 2, 3, 1, 2, 3})
	c = New([]int{1, 2, 3}).Through(func(c Collection[int, int]) Collection[int, int] {
		list := c.ToList()
		return New(append(list, list...))
	})
	equal(t, c.ToList(), []int{1, 2, 3, 1, 2, 3})
}

// IsEmpty looks at one element at most, so it does not use up a source
// that can be read once when that source is buffered.
//
// Ports: Collection/CollectionTest::testIsEmpty, Collection/CollectionTest::testIsEmptyDoesNotConsume
func TestIsEmpty(t *testing.T) {
	c := New([]int{1, 2, 3})
	equal(t, c.IsEmpty(), false)
	nils := Map(c, func(int, int) any { return nil })
	equal(t, nils.IsEmpty(), false)
	equal(t, nils.Filter(nil).IsEmpty(), true)

	inner := generator([]int{0, 1, 2}, []int{1, 2, 3}).Buffered()
	equal(t, inner.IsEmpty(), false)
	equal(t, len(inner.ToMap()), 3)
}

// Steps do nothing until the collection is read.
//
// Ports: Collection/CollectionTest::testLazy
func TestLazy(t *testing.T) {
	never := func(int, string) bool {
		t.Fatal("This should not be called")
		return false
	}
	FromMap(map[string]int{"a": 1, "b": 2, "c": 3}).Filter(never).Filter(never)
}

// Reading the collection again inside a loop over it starts a new,
// independent iteration.
//
// Ports: Collection/CollectionTest::testExtendedCollectionNoInfiniteLoop
func TestNestedIteration(t *testing.T) {
	c := New([]row{{"id": 1, "name": "foo"}, {"id": 2, "name": "bar"}, {"id": 3, "name": "baz"}})
	count := 0
	for range c.All() {
		count++
		if !c.Every(func(r row, _ int) bool { _, ok := r["id"]; return ok }) {
			t.Error("Every = false")
		}
	}
	equal(t, count, 3)
}

// Keys and Values split the pairs, in order, renumbered from 0.
//
// Ports: Collection/CollectionTest::testKeys, Collection/CollectionTest::testKeysNumeric, Collection/CollectionTest::testKeysEmpty, Collection/CollectionTest::testValues, Collection/CollectionTest::testValuesOrder, Collection/CollectionTest::testValuesEmpty
func TestKeysValues(t *testing.T) {
	equal(t, FromMap(map[string]int{"a": 1, "b": 2, "c": 3}).Keys().ToList(), []string{"a", "b", "c"})
	equal(t, ordered([]int{10, 20, 30}, []string{"a", "b", "c"}).Keys().ToList(), []int{10, 20, 30})
	equal(t, New([]int{}).Keys().ToList(), []int{})
	equal(t, FromMap(map[string]int{"a": 1, "b": 2, "c": 3}).Values().ToMap(), map[int]int{0: 1, 1: 2, 2: 3})
	equal(t, ordered([]string{"z", "a", "m"}, []int{3, 1, 2}).Values().ToList(), []int{3, 1, 2})
	equal(t, New([]int{}).Values().ToList(), []int{})
}

// Implode joins the values as strings; a path or a function picks what
// is joined.
//
// Ports: Collection/CollectionTest::testImplode, Collection/CollectionTest::testImplodeWithPath, Collection/CollectionTest::testImplodeWithNestedPath, Collection/CollectionTest::testImplodeWithCallable, Collection/CollectionTest::testImplodeEmpty
func TestImplode(t *testing.T) {
	equal(t, New([]string{"a", "b", "c"}).Implode(", "), "a, b, c")
	names := New([]row{{"name": "foo"}, {"name": "bar"}, {"name": "baz"}})
	equal(t, names.Extract("name").Implode(", "), "foo, bar, baz")
	users := New([]row{{"user": row{"name": "foo"}}, {"user": row{"name": "bar"}}})
	equal(t, users.Extract("user.name").Implode(" - "), "foo - bar")
	equal(t, Map(New([]int{1, 2, 3}), func(v, _ int) int { return v * 2 }).Implode(", "), "2, 4, 6")
	equal(t, New([]string{}).Implode(", "), "")
	equal(t, New([]any{1.5, true, false, nil}).Implode("|"), "1.5|1||")
}

// When and Unless apply a step depending on a condition, and chain.
//
// Ports: Collection/CollectionTest::testWhenTruthy, Collection/CollectionTest::testWhenFalsy, Collection/CollectionTest::testWhenPassesCondition, Collection/CollectionTest::testUnlessFalsy, Collection/CollectionTest::testUnlessTruthy, Collection/CollectionTest::testWhenUnlessChaining
func TestWhenUnless(t *testing.T) {
	c := New([]int{1, 2, 3, 4, 5})
	above := func(n int) func(Collection[int, int]) Collection[int, int] {
		return func(c Collection[int, int]) Collection[int, int] {
			return c.Filter(func(v, _ int) bool { return v > n })
		}
	}
	equal(t, c.When(true, above(2)).ToList(), []int{3, 4, 5})
	equal(t, c.When(false, above(2)).ToList(), []int{1, 2, 3, 4, 5})
	threshold := 3
	equal(t, c.When(threshold != 0, above(threshold)).ToList(), []int{4, 5})
	equal(t, c.Unless(false, above(2)).ToList(), []int{3, 4, 5})
	equal(t, c.Unless(true, above(2)).ToList(), []int{1, 2, 3, 4, 5})
	below5 := func(c Collection[int, int]) Collection[int, int] {
		return c.Filter(func(v, _ int) bool { return v < 5 })
	}
	equal(t, c.When(true, above(1)).Unless(false, below5).ToList(), []int{2, 3, 4})
}

// The zero Collection is an empty one.
func TestZeroCollection(t *testing.T) {
	var c Collection[string, int]
	equal(t, c.Count(), 0)
	equal(t, c.IsEmpty(), true)
	equal(t, c.ToList(), []int{})
	_, ok := c.First()
	equal(t, ok, false)
}
