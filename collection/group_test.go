package collection

import (
	"errors"
	"slices"
	"strconv"
	"testing"
	"time"
)

func parents() map[string]Collection[int, row] {
	return sources([]int{0, 1, 2}, []row{
		{"id": 1, "name": "foo", "parent_id": 10},
		{"id": 2, "name": "bar", "parent_id": 11},
		{"id": 3, "name": "baz", "parent_id": 10},
	})
}

// field adapts a path to the (value, key) functions Combine takes.
func field[K any](path string) func(row, K) any {
	p := Path[row](path)
	return func(v row, _ K) any { return p(v) }
}

// GroupBy puts rows in groups by a path or a callback, the groups in the
// order they first appear; with keys kept, each group keeps the keys of
// its rows.
//
// Ports: Collection/CollectionTest::testGroupBy, Collection/CollectionTest::testGroupByCallback, Collection/CollectionTest::testGroupByDeepKey, Collection/CollectionTest::testGroupByPreserveIndex
func TestGroupBy(t *testing.T) {
	want := []pair{
		{10, []row{{"id": 1, "name": "foo", "parent_id": 10}, {"id": 3, "name": "baz", "parent_id": 10}}},
		{11, []row{{"id": 2, "name": "bar", "parent_id": 11}}},
	}
	for name := range parents() {
		t.Run(name, func(t *testing.T) {
			grouped, err := GroupBy(parents()[name], Path[row]("parent_id"))
			equal(t, err, nil)
			equal(t, collect(grouped), want)
			byCallback, err := GroupBy(parents()[name], func(r row) int { return r["parent_id"].(int) })
			equal(t, err, nil)
			equal(t, collect(byCallback), want)
		})
	}

	deep, err := GroupBy(New([]row{
		{"id": 1, "name": "foo", "thing": row{"parent_id": 10}},
		{"id": 2, "name": "bar", "thing": row{"parent_id": 11}},
		{"id": 3, "name": "baz", "thing": row{"parent_id": 10}},
	}), Path[row]("thing.parent_id"))
	equal(t, err, nil)
	equal(t, collect(deep), []pair{
		{10, []row{{"id": 1, "name": "foo", "thing": row{"parent_id": 10}}, {"id": 3, "name": "baz", "thing": row{"parent_id": 10}}}},
		{11, []row{{"id": 2, "name": "bar", "thing": row{"parent_id": 11}}}},
	})

	items := ordered([]string{"first", "second", "third", "fourth"}, []row{
		{"name": "foo", "type": "a"},
		{"name": "bar", "type": "b"},
		{"name": "baz", "type": "b"},
		{"name": "aah", "type": "a"},
	})
	kept, err := GroupByWithKeys(items, Path[row]("type"))
	equal(t, err, nil)
	var got []pair
	for g, members := range kept.All() {
		got = append(got, pair{g, collect(members)})
	}
	equal(t, got, []pair{
		{"a", []pair{{"first", row{"name": "foo", "type": "a"}}, {"fourth", row{"name": "aah", "type": "a"}}}},
		{"b", []pair{{"second", row{"name": "bar", "type": "b"}}, {"third", row{"name": "baz", "type": "b"}}}},
	})
}

// priority and plan stand for PHP's backed and pure enums: in Go an enum
// is a defined type with constants, and the constant itself is the key.
type priority int

const (
	medium priority = 2
	high   priority = 3
)

type plan string

const (
	basic    plan = "Basic"
	advanced plan = "Advanced"
)

// Enum values group, index and combine as keys, the way CakePHP uses an
// enum's value or name.
//
// Ports: Collection/CollectionTest::testGroupByBackedEnum, Collection/CollectionTest::testGroupByEnum, Collection/CollectionTest::testIndexByBackedEnum, Collection/CollectionTest::testIndexByEnum, Collection/CollectionTest::testCombineWithNonBackedEnum
func TestEnumKeys(t *testing.T) {
	byPriority := New([]row{
		{"id": 1, "name": "foo", "thing": medium},
		{"id": 2, "name": "bar", "thing": high},
		{"id": 3, "name": "baz", "thing": medium},
	})
	grouped, err := GroupBy(byPriority, func(r row) priority { return r["thing"].(priority) })
	equal(t, err, nil)
	equal(t, collect(grouped), []pair{
		{medium, []row{{"id": 1, "name": "foo", "thing": medium}, {"id": 3, "name": "baz", "thing": medium}}},
		{high, []row{{"id": 2, "name": "bar", "thing": high}}},
	})
	indexed, err := IndexBy(byPriority.Take(2), Path[row]("thing"))
	equal(t, err, nil)
	equal(t, collect(indexed), []pair{{medium, row{"id": 1, "name": "foo", "thing": medium}}, {high, row{"id": 2, "name": "bar", "thing": high}}})

	byPlan := New([]row{
		{"id": 1, "name": "foo", "thing": basic},
		{"id": 2, "name": "bar", "thing": advanced},
		{"id": 3, "name": "baz", "thing": basic},
	})
	plans, err := GroupBy(byPlan, Path[row]("thing"))
	equal(t, err, nil)
	equal(t, collect(plans), []pair{
		{basic, []row{{"id": 1, "name": "foo", "thing": basic}, {"id": 3, "name": "baz", "thing": basic}}},
		{advanced, []row{{"id": 2, "name": "bar", "thing": advanced}}},
	})
	indexedPlans, err := IndexBy(byPlan.Take(2), func(r row) plan { return r["thing"].(plan) })
	equal(t, err, nil)
	equal(t, collect(indexedPlans), []pair{{basic, row{"id": 1, "name": "foo", "thing": basic}}, {advanced, row{"id": 2, "name": "bar", "thing": advanced}}})

	amounts, err := Combine(New([]row{{"amount": 10, "type": basic}, {"amount": 2, "type": advanced}}), field[int]("type"), field[int]("amount"))
	equal(t, err, nil)
	equal(t, collect(amounts), []pair{{basic, 10}, {advanced, 2}})
}

// A path that reaches no value cannot be a key: grouping, indexing or
// combining by it is an error rather than a group of everything.
//
// Ports: Collection/CollectionTest::testGroupByInvalidPath, Collection/CollectionTest::testIndexByInvalidPath, Collection/CollectionTest::testIndexByInvalidPathCallback, Collection/CollectionTest::testCombineGroupNullKey, Collection/CollectionTest::testCombineNullGroup, Collection/CollectionTest::testCombineNullKey
func TestNilKeys(t *testing.T) {
	items := New([]row{{"id": 1, "name": "foo"}, {"id": 2, "name": "bar"}, {"id": 3, "name": "baz"}})
	_, err := GroupBy(items, Path[row]("missing"))
	equal(t, errors.Is(err, ErrNilGroup), true)
	_, err = IndexBy(items, Path[row]("missing"))
	equal(t, errors.Is(err, ErrNilIndex), true)
	_, err = IndexBy(items, func(row) any { return nil })
	equal(t, errors.Is(err, ErrNilIndex), true)
	_, err = CountBy(items, Path[row]("missing"))
	equal(t, errors.Is(err, ErrNilGroup), true)

	nullKeyInGroup := New([]row{
		{"id": 1, "name": "foo", "parent": "a"},
		{"id": 2, "name": "bar", "parent": "b"},
		{"id": nil, "name": "baz", "parent": "a"},
	})
	_, err = CombineGroups(nullKeyInGroup, field[any]("id"), field[any]("name"), field[int]("parent"))
	equal(t, errors.Is(err, ErrNilIndex), true)

	nullGroup := New([]row{
		{"id": 1, "name": "foo", "parent": "a"},
		{"id": 2, "name": "bar", "parent": "b"},
		{"id": 3, "name": "baz", "parent": nil},
	})
	_, err = CombineGroups(nullGroup, field[any]("id"), field[any]("name"), field[int]("parent"))
	equal(t, errors.Is(err, ErrNilGroup), true)

	nullKey := New([]row{
		{"id": 1, "name": "foo", "parent": "a"},
		{"id": nil, "name": "bar", "parent": "b"},
		{"id": 3, "name": "baz", "parent": "a"},
	})
	_, err = Combine(nullKey, field[int]("id"), field[int]("name"))
	equal(t, errors.Is(err, ErrNilIndex), true)

	// A value Go cannot use as a map key is an error, not a panic.
	_, err = GroupBy(New([]row{{"tags": []string{"a"}}}), Path[row]("tags"))
	equal(t, err != nil && !errors.Is(err, ErrNilGroup), true)
}

// IndexBy keys rows by a path or a callback; a later row with the same
// key replaces the earlier one.
//
// Ports: Collection/CollectionTest::testIndexBy, Collection/CollectionTest::testIndexByCallback, Collection/CollectionTest::testIndexByDeep
func TestIndexBy(t *testing.T) {
	want := []pair{
		{1, row{"id": 1, "name": "foo", "parent_id": 10}},
		{2, row{"id": 2, "name": "bar", "parent_id": 11}},
		{3, row{"id": 3, "name": "baz", "parent_id": 10}},
	}
	for name := range parents() {
		t.Run(name, func(t *testing.T) {
			indexed, err := IndexBy(parents()[name], Path[row]("id"))
			equal(t, err, nil)
			equal(t, collect(indexed), want)
			byCallback, err := IndexBy(parents()[name], func(r row) int { return r["id"].(int) })
			equal(t, err, nil)
			equal(t, collect(byCallback), want)
		})
	}

	deep, err := IndexBy(New([]row{
		{"id": 1, "name": "foo", "thing": row{"parent_id": 10}},
		{"id": 2, "name": "bar", "thing": row{"parent_id": 11}},
		{"id": 3, "name": "baz", "thing": row{"parent_id": 10}},
	}), Path[row]("thing.parent_id"))
	equal(t, err, nil)
	equal(t, collect(deep), []pair{
		{10, row{"id": 3, "name": "baz", "thing": row{"parent_id": 10}}},
		{11, row{"id": 2, "name": "bar", "thing": row{"parent_id": 11}}},
	})
}

// CountBy counts the rows of each group.
//
// Ports: Collection/CollectionTest::testCountBy, Collection/CollectionTest::testCountByCallback
func TestCountBy(t *testing.T) {
	for name := range parents() {
		t.Run(name, func(t *testing.T) {
			counts, err := CountBy(parents()[name], Path[row]("parent_id"))
			equal(t, err, nil)
			equal(t, collect(counts), []pair{{10, 2}, {11, 1}})
			byCallback, err := CountBy(parents()[name], func(r row) int { return r["parent_id"].(int) })
			equal(t, err, nil)
			equal(t, byCallback.ToMap(), map[int]int{10: 2, 11: 1})
		})
	}
}

// Combine builds a lookup from two fields of each row, optionally in
// groups by a third; the functions see the key (or, with groups, the
// group) of the row. A value path that reaches nothing gives nil values.
//
// Ports: Collection/CollectionTest::testCombine
func TestCombine(t *testing.T) {
	items := New([]row{
		{"id": 1, "name": "foo", "parent": "a"},
		{"id": 2, "name": "bar", "parent": "b"},
		{"id": 3, "name": "baz", "parent": "a"},
	})
	byID, err := Combine(items, field[int]("id"), field[int]("name"))
	equal(t, err, nil)
	equal(t, collect(byID), []pair{{1, "foo"}, {2, "bar"}, {3, "baz"}})
	byName, err := Combine(items, field[int]("name"), field[int]("id"))
	equal(t, err, nil)
	equal(t, collect(byName), []pair{{"foo", 1}, {"bar", 2}, {"baz", 3}})

	grouped, err := CombineGroups(items, field[any]("id"), field[any]("name"), field[int]("parent"))
	equal(t, err, nil)
	equal(t, groupPairs(grouped), []pair{{"a", []pair{{1, "foo"}, {3, "baz"}}}, {"b", []pair{{2, "bar"}}}})

	callbacks, err := CombineGroups(items,
		func(v row, g string) string { return v["name"].(string) + "-" + g },
		func(v row, g string) string { return g + "-" + v["name"].(string) },
		func(v row, k int) string { return strconv.Itoa(k) + "-" + strconv.Itoa(v["id"].(int)) },
	)
	equal(t, err, nil)
	equal(t, groupPairs(callbacks), []pair{
		{"0-1", []pair{{"foo-0-1", "0-1-foo"}}},
		{"1-2", []pair{{"bar-1-2", "1-2-bar"}}},
		{"2-3", []pair{{"baz-2-3", "2-3-baz"}}},
	})

	crazy, err := Combine(items, field[int]("id"), field[int]("crazy"))
	equal(t, err, nil)
	equal(t, collect(crazy), []pair{{1, nil}, {2, nil}, {3, nil}})

	// Within a group the first value for a key stays (PHP's +=); without
	// groups the last one wins.
	twice := New([]row{{"id": 1, "name": "first", "parent": "a"}, {"id": 1, "name": "second", "parent": "a"}})
	firstWins, _ := CombineGroups(twice, field[any]("id"), field[any]("name"), field[int]("parent"))
	equal(t, groupPairs(firstWins), []pair{{"a", []pair{{1, "first"}}}})
	lastWins, _ := Combine(twice, field[int]("id"), field[int]("name"))
	equal(t, collect(lastWins), []pair{{1, "second"}})
}

func groupPairs[G, CK comparable, CV any](c Collection[G, Collection[CK, CV]]) []pair {
	var out []pair
	for g, members := range c.All() {
		out = append(out, pair{g, collect(members)})
	}
	return out
}

// Shuffle and Sample return values in a random order, keyed afresh, so
// that values under repeated keys are all kept.
//
// Ports: Collection/CollectionTest::testShuffle, Collection/CollectionTest::testShuffleDuplicateKeys, Collection/CollectionTest::testSample, Collection/CollectionTest::testSampleWithTraversableNonIterator
func TestShuffleSample(t *testing.T) {
	for name := range simple() {
		t.Run(name, func(t *testing.T) {
			shuffled := simple()[name].Shuffle()
			values := shuffled.ToList()
			equal(t, shuffled.ToList(), values)
			slices.Sort(values)
			equal(t, values, []int{1, 2, 3, 4})

			sample := simple()[name].Sample(2).ToMap()
			equal(t, len(sample), 2)
			for _, v := range sample {
				equal(t, slices.Contains([]int{1, 2, 3, 4}, v), true)
			}
		})
	}

	duplicates := FromMap(map[string]int{"a": 1}).Append(FromMap(map[string]int{"a": 2})).Shuffle()
	m := duplicates.ToMap()
	equal(t, len(m), 2)
	equal(t, slices.Sorted(func(yield func(int) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}), []int{0, 1})
	equal(t, m[0]+m[1], 3)

	start := day("2017-01-01")
	days := FromSeq(func(yield func(time.Time) bool) {
		for d := start; d.Before(day("2017-01-07")); d = d.AddDate(0, 0, 1) {
			if !yield(d) {
				return
			}
		}
	})
	picked := days.Sample(3).ToList()
	equal(t, len(picked), 3)
	for _, d := range picked {
		equal(t, !d.Before(start) && d.Before(day("2017-01-07")), true)
	}
}

// Chunk splits values into slices of a size, the last one shorter;
// values that are themselves lists stay whole.
//
// Ports: Collection/CollectionTest::testChunk, Collection/CollectionTest::testChunkNested, Collection/CollectionTest::testChunkOverflow, Collection/CollectionTest::testChunkWithKeysNoPreserveKeys
func TestChunk(t *testing.T) {
	ten := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	for name, c := range sources([]int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}, ten) {
		t.Run(name, func(t *testing.T) {
			equal(t, Chunk(c, 2).ToList(), [][]int{{1, 2}, {3, 4}, {5, 6}, {7, 8}, {9, 10}})
		})
	}
	nestedItems := []any{1, 2, 3, []any{4, 5}, 6, []any{7, []any{8, 9}, 10}, 11}
	equal(t, Chunk(New(nestedItems), 2).ToList(), [][]any{{1, 2}, {3, []any{4, 5}}, {6, []any{7, []any{8, 9}, 10}}, {11}})
	eleven := Chunk(New(append(ten, 11)), 2)
	equal(t, eleven.ToList(), [][]int{{1, 2}, {3, 4}, {5, 6}, {7, 8}, {9, 10}, {11}})
	equal(t, eleven.Count(), 6)

	// Each chunk is keyed by the key of its first value; chunkWithKeys
	// without keys is Chunk.
	letters := ordered([]string{"a", "b", "c", "d", "e", "f", "g"}, []int{1, 2, 3, 4, 5, 6, 7})
	equal(t, collect(Chunk(letters, 2)), []pair{{"a", []int{1, 2}}, {"c", []int{3, 4}}, {"e", []int{5, 6}}, {"g", []int{7}}})
}

// ChunkWithKeys keeps each value's key within its chunk.
//
// Ports: Collection/CollectionTest::testChunkWithKeys, Collection/CollectionTest::testChunkWithKeysNested, Collection/CollectionTest::testChunkWithKeysOverflow
func TestChunkWithKeys(t *testing.T) {
	chunked := func(c Collection[string, any]) [][]pair {
		var out [][]pair
		for _, chunk := range ChunkWithKeys(c, 2).All() {
			out = append(out, collect(chunk))
		}
		return out
	}
	six := ordered([]string{"a", "b", "c", "d", "e", "f"}, []any{1, 2, 3, 4, 5, 6})
	equal(t, chunked(six), [][]pair{{{"a", 1}, {"b", 2}}, {{"c", 3}, {"d", 4}}, {{"e", 5}, {"f", 6}}})

	deep := ordered([]string{"a", "b", "c", "d", "e", "f", "g"}, []any{1, 2, 3, []any{4, 5}, 6, []any{7, []any{8, 9}, 10}, 11})
	equal(t, chunked(deep), [][]pair{
		{{"a", 1}, {"b", 2}},
		{{"c", 3}, {"d", []any{4, 5}}},
		{{"e", 6}, {"f", []any{7, []any{8, 9}, 10}}},
		{{"g", 11}},
	})

	seven := ordered([]string{"a", "b", "c", "d", "e", "f", "g"}, []any{1, 2, 3, 4, 5, 6, 7})
	equal(t, chunked(seven), [][]pair{{{"a", 1}, {"b", 2}}, {{"c", 3}, {"d", 4}}, {{"e", 5}, {"f", 6}}, {{"g", 7}}})
}
