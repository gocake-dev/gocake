package collection

import (
	"iter"
	"testing"
	"time"
)

func identity(v int) any { return v }

// Sorting by the value itself orders numbers, descending unless asked
// otherwise; a callback sorts by any value derived from the element.
//
// Ports: Collection/Iterator/SortIteratorTest::testSortNumbersIdentity, Collection/Iterator/SortIteratorTest::testSortNumbersCustom
func TestSortByNumbers(t *testing.T) {
	items := New([]int{3, 5, 1, 2, 4})
	equal(t, items.SortBy(identity, Desc, SortNumeric).ToList(), []int{5, 4, 3, 2, 1})
	equal(t, items.SortBy(identity, Asc, SortNumeric).ToList(), []int{1, 2, 3, 4, 5})

	negated := func(v int) any { return -v }
	equal(t, items.SortBy(negated, Desc, SortNumeric).ToList(), []int{1, 2, 3, 4, 5})
	equal(t, items.SortBy(negated, Asc, SortNumeric).ToList(), []int{5, 4, 3, 2, 1})

	// Each element keeps the key of its position before sorting.
	equal(t, collect(items.SortBy(identity, Desc, SortNumeric)), []pair{{1, 5}, {4, 4}, {0, 3}, {3, 2}, {2, 1}})
}

// Rows sort by a field numerically, so 10 comes after 2; naturally, so
// "foo_10" comes after "foo_2"; and by a deep path. A sorted collection
// can be read again.
//
// Ports: Collection/Iterator/SortIteratorTest::testSortComplexNumeric, Collection/Iterator/SortIteratorTest::testSortComplexNatural, Collection/Iterator/SortIteratorTest::testSortComplexNaturalWithPath, Collection/Iterator/SortIteratorTest::testSortComplexDeepPath
func TestSortByRows(t *testing.T) {
	numbers := New([]row{{"foo": 1, "bar": "a"}, {"foo": 10, "bar": "a"}, {"foo": 2, "bar": "a"}, {"foo": 13, "bar": "a"}})
	foo := func(r row) any { return r["foo"] }
	equal(t, numbers.SortBy(foo, Desc, SortNumeric).ToList(), []row{{"foo": 13, "bar": "a"}, {"foo": 10, "bar": "a"}, {"foo": 2, "bar": "a"}, {"foo": 1, "bar": "a"}})
	equal(t, numbers.SortBy(foo, Asc, SortNumeric).ToList(), []row{{"foo": 1, "bar": "a"}, {"foo": 2, "bar": "a"}, {"foo": 10, "bar": "a"}, {"foo": 13, "bar": "a"}})

	names := New([]row{{"foo": "foo_1", "bar": "a"}, {"foo": "foo_10", "bar": "a"}, {"foo": "foo_2", "bar": "a"}, {"foo": "foo_13", "bar": "a"}})
	desc := []row{{"foo": "foo_13", "bar": "a"}, {"foo": "foo_10", "bar": "a"}, {"foo": "foo_2", "bar": "a"}, {"foo": "foo_1", "bar": "a"}}
	asc := []row{{"foo": "foo_1", "bar": "a"}, {"foo": "foo_2", "bar": "a"}, {"foo": "foo_10", "bar": "a"}, {"foo": "foo_13", "bar": "a"}}
	for _, by := range []func(row) any{foo, Path[row]("foo")} {
		equal(t, names.SortBy(by, Desc, SortNatural).ToList(), desc)
		sorted := names.SortBy(by, Asc, SortNatural)
		equal(t, sorted.ToList(), asc)
		equal(t, sorted.ToList(), asc)
	}
	// As strings, byte by byte, "foo_10" comes before "foo_2".
	equal(t, names.SortBy(foo, Asc, SortString).ToList()[1], row{"foo": "foo_10", "bar": "a"})

	deep := New([]row{
		{"foo": row{"bar": 1}, "bar": "a"},
		{"foo": row{"bar": 12}, "bar": "a"},
		{"foo": row{"bar": 10}, "bar": "a"},
		{"foo": row{"bar": 2}, "bar": "a"},
	})
	equal(t, deep.SortBy(Path[row]("foo.bar"), Asc, SortNumeric).ToList(), []row{
		{"foo": row{"bar": 1}, "bar": "a"},
		{"foo": row{"bar": 2}, "bar": "a"},
		{"foo": row{"bar": 10}, "bar": "a"},
		{"foo": row{"bar": 12}, "bar": "a"},
	})
}

func day(s string) time.Time {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		panic(err)
	}
	return t
}

// Times sort as instants, whatever the callback derives from them. PHP's
// Chronos, ChronosDate and DateTimeImmutable are all time.Time in Go; a
// time of day (ChronosTime) is a time.Time on a common date.
//
// Ports: Collection/Iterator/SortIteratorTest::testSortDateTime, Collection/Iterator/SortIteratorTest::testSortWithChronosDateTime, Collection/Iterator/SortIteratorTest::testSortWithChronosTime
func TestSortByTimes(t *testing.T) {
	dates := New([]time.Time{day("2014-07-21"), day("2015-06-30"), day("2013-08-12")})
	nextYear := func(d time.Time) any { return d.AddDate(1, 0, 0) }
	equal(t, dates.SortBy(nextYear, Desc, SortNumeric).ToList(), []time.Time{day("2015-06-30"), day("2014-07-21"), day("2013-08-12")})
	equal(t, dates.SortBy(nextYear, Asc, SortNumeric).ToList(), []time.Time{day("2013-08-12"), day("2014-07-21"), day("2015-06-30")})

	same := func(d time.Time) any { return d }
	pointer := func(d time.Time) any { return &d }
	for _, kind := range []SortKind{SortNumeric, SortRegular} {
		equal(t, dates.SortBy(same, Desc, kind).ToList(), []time.Time{day("2015-06-30"), day("2014-07-21"), day("2013-08-12")})
		equal(t, dates.SortBy(pointer, Asc, kind).ToList(), []time.Time{day("2013-08-12"), day("2014-07-21"), day("2015-06-30")})
	}

	clock := func(h, m, s int) time.Time { return time.Date(0, 1, 1, h, m, s, 0, time.UTC) }
	times := New([]time.Time{clock(12, 0, 0), clock(10, 0, 1), clock(11, 0, 0)})
	equal(t, times.SortBy(same, Desc, SortNumeric).ToList(), []time.Time{clock(12, 0, 0), clock(11, 0, 0), clock(10, 0, 1)})
	equal(t, times.SortBy(same, Asc, SortNumeric).ToList(), []time.Time{clock(10, 0, 1), clock(11, 0, 0), clock(12, 0, 0)})

	// Instants in different zones compare as instants, not as text.
	east := time.Date(2020, 1, 1, 10, 0, 0, 0, time.FixedZone("east", 3*3600))
	utc := time.Date(2020, 1, 1, 8, 0, 0, 0, time.UTC)
	equal(t, New([]time.Time{utc, east}).SortBy(same, Asc, SortRegular).ToList(), []time.Time{east, utc})
}

func nested() map[string]Collection[int, row] {
	return sources([]int{0, 1, 2}, []row{
		{"a": row{"b": row{"c": 4}}},
		{"a": row{"b": row{"c": 10}}},
		{"a": row{"b": row{"c": 6}}},
	})
}

// A path sorts nested rows; elements that compare equal keep their order.
//
// Ports: Collection/CollectionTest::testSortString, Collection/CollectionTest::testComplexSortBy
func TestSortByPath(t *testing.T) {
	for name, c := range nested() {
		t.Run(name, func(t *testing.T) {
			equal(t, c.SortBy(Path[row]("a.b.c"), Desc, SortNumeric).ToList(), []row{
				{"a": row{"b": row{"c": 10}}},
				{"a": row{"b": row{"c": 6}}},
				{"a": row{"b": row{"c": 4}}},
			})
		})
	}

	unfolded := UnfoldFunc(New([]int{3, 7}), func(v int, _ int) iter.Seq[row] {
		return func(yield func(row) bool) {
			for range 2 {
				if !yield(row{"sorting": v * 2}) {
					return
				}
			}
		}
	})
	sorted := unfolded.SortBy(Path[row]("sorting"), Desc, SortNumeric).Extract("sorting").ToList()
	equal(t, sorted, []any{14, 14, 6, 6})
}

// counted stands for an entity: a struct read by its snake-case field
// names, as gocake entities are.
type counted struct {
	ID    int
	Count int
}

// Max and Min return the element with the greatest or least value, read
// by a path or a callback, from rows and from entities alike.
//
// Ports: Collection/CollectionTest::testMax, Collection/CollectionTest::testMaxCallable, Collection/CollectionTest::testMaxCallback, Collection/CollectionTest::testMin, Collection/CollectionTest::testMaxWithEntities, Collection/CollectionTest::testMinWithEntities
func TestMaxMin(t *testing.T) {
	negated := func(r row) any { return -Path[row]("a.b.c")(r).(int) }
	for name := range nested() {
		t.Run(name, func(t *testing.T) {
			v, ok := nested()[name].Max(Path[row]("a.b.c"), SortNumeric)
			equal(t, ok, true)
			equal(t, v, row{"a": row{"b": row{"c": 10}}})
			v, _ = nested()[name].Max(negated, SortNumeric)
			equal(t, v, row{"a": row{"b": row{"c": 4}}})
			v, _ = nested()[name].Min(Path[row]("a.b.c"), SortNumeric)
			equal(t, v, row{"a": row{"b": row{"c": 4}}})
		})
	}

	entities := New([]counted{{1, 18}, {2, 9}, {3, 42}, {4, 4}, {5, 22}})
	most, _ := entities.Max(Path[counted]("count"), SortNumeric)
	equal(t, most, counted{3, 42})
	least, _ := entities.Min(Path[counted]("count"), SortNumeric)
	equal(t, least, counted{4, 4})

	_, ok := New([]int{}).Max(identity, SortNumeric)
	equal(t, ok, false)
}
