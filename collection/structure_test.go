package collection

import (
	"encoding/json"
	"errors"
	"strconv"
	"testing"
)

// Zip pairs values by position and stops at the shortest input, so
// columns kept in separate lists can be read back as rows.
//
// Ports: Collection/CollectionTest::testZip
func TestZip(t *testing.T) {
	equal(t, Zip(New([]int{1, 2}), New([]int{3, 4})).ToList(), [][]int{{1, 3}, {2, 4}})
	equal(t, Zip(New([]int{1, 2}), New([]int{3})).ToList(), [][]int{{1, 3}})
	got := Zip(New([]int{1, 2}), New([]int{3, 4}), New([]int{5, 6}), New([]int{7, 8}), New([]int{9, 10, 11}))
	equal(t, got.ToList(), [][]int{{1, 3, 5, 7, 9}, {2, 4, 6, 8, 10}})
	// The other inputs may have any keys: their Values() zip by position.
	keyed := ordered([]string{"x", "y"}, []int{3, 4})
	equal(t, Zip(New([]int{1, 2}), keyed.Values()).ToList(), [][]int{{1, 3}, {2, 4}})
	// A one-shot source on either side is read once per iteration.
	equal(t, Zip(generator([]int{0, 1}, []int{1, 2}), New([]int{3, 4})).ToList(), [][]int{{1, 3}, {2, 4}})
}

// ZipWith combines the values at each position with a function, which is
// how two series are added or multiplied element by element.
//
// Ports: Collection/CollectionTest::testZipWith
func TestZipWith(t *testing.T) {
	c := New([]int{1, 2})
	product := ZipWith(c, func(v []int) int { return v[0] * v[1] }, New([]int{3, 4}))
	equal(t, product.ToList(), []int{3, 8})
	sum := ZipWith(c, func(v []int) int {
		total := 0
		for _, x := range v {
			total += x
		}
		return total
	}, New([]int{3, 4}), New([]int{5, 6, 7}))
	equal(t, sum.ToList(), []int{9, 12})
}

// Transpose turns rows into columns (a report's years into series) and
// refuses ragged rows rather than inventing values.
//
// Ports: Collection/CollectionTest::testTranspose, Collection/CollectionTest::testTransposeUnEvenLengthShouldThrowException
func TestTranspose(t *testing.T) {
	c := New([][]string{
		{"Products", "2012", "2013", "2014"},
		{"Product A", "200", "100", "50"},
		{"Product B", "300", "200", "100"},
		{"Product C", "400", "300", "200"},
		{"Product D", "500", "400", "300"},
	})
	got, err := Transpose(c)
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got.ToList(), [][]string{
		{"Products", "Product A", "Product B", "Product C", "Product D"},
		{"2012", "200", "300", "400", "500"},
		{"2013", "100", "200", "300", "400"},
		{"2014", "50", "100", "200", "300"},
	})

	uneven := New([][]string{
		{"Products", "2012", "2013", "2014"},
		{"Product A", "200", "100", "50"},
		{"Product B", "300"},
		{"Product C", "400", "300"},
	})
	if _, err := Transpose(uneven); !errors.Is(err, ErrUnevenRows) {
		t.Fatalf("err = %v, want ErrUnevenRows", err)
	}
	empty, err := Transpose(New([][]int{}))
	if err != nil || !empty.IsEmpty() {
		t.Fatalf("empty: %v, %v", empty.ToList(), err)
	}
}

// CartesianProduct lists every combination of one value per row (sizes
// and colours of a product); CakePHP's operation and filter arguments
// are Filter and Map on the result.
//
// Ports: Collection/CollectionTest::testCartesianProduct, Collection/CollectionTest::testCartesianProductMultidimensionalArray
func TestCartesianProduct(t *testing.T) {
	empty, err := CartesianProduct(New([][]any{}))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, empty.ToList(), [][]any{})

	got, err := CartesianProduct(New([][]any{{"A", "B", "C"}, {1, 2, 3}}))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, got.ToList(), [][]any{
		{"A", 1}, {"A", 2}, {"A", 3},
		{"B", 1}, {"B", 2}, {"B", 3},
		{"C", 1}, {"C", 2}, {"C", 3},
	})
	equal(t, got.Count(), 9)

	product, err := CartesianProduct(New([][]any{{1, 2, 3}, {"A", "B", "C"}, {"a", "b", "c"}}))
	if err != nil {
		t.Fatal(err)
	}
	joined := Map(product.Filter(func(v []any, _ int) bool { return v[0].(int) >= 2 }).Values(),
		func(v []any, _ int) []string {
			return []string{strconv.Itoa(v[0].(int)) + v[1].(string) + v[2].(string)}
		})
	var want [][]string
	for _, n := range []string{"2", "3"} {
		for _, l := range []string{"A", "B", "C"} {
			for _, s := range []string{"a", "b", "c"} {
				want = append(want, []string{n + l + s})
			}
		}
	}
	equal(t, joined.ToList(), want)

	fields, err := CartesianProduct(New([][]string{{"1", "2", "3", "4"}, {"A", "B", "C"}, {"name", "surname", "telephone"}}))
	if err != nil {
		t.Fatal(err)
	}
	nested := Map(fields.Filter(func(v []string, _ int) bool { return v[2] != "surname" }).Values(),
		func(v []string, _ int) map[string]map[string]string {
			return map[string]map[string]string{v[0]: {v[1]: v[2]}}
		}).ToList()
	equal(t, len(nested), 24)
	equal(t, nested[0], map[string]map[string]string{"1": {"A": "name"}})
	equal(t, nested[1], map[string]map[string]string{"1": {"A": "telephone"}})
	equal(t, nested[23], map[string]map[string]string{"4": {"C": "telephone"}})

	// Keys of the rows do not matter, only their values in order (a
	// CakePHP row with string keys is a Go slice of its values).
	people, err := CartesianProduct(New([][]string{
		{"alex", "kostas", "leon"},
		{"alex@example.com", "kostas@example.com", "leon@example.com"},
	}))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, people.ToList()[:4], [][]string{
		{"alex", "alex@example.com"}, {"alex", "kostas@example.com"},
		{"alex", "leon@example.com"}, {"kostas", "alex@example.com"},
	})

	multi := New([][]any{
		{[]any{"alex", "kostas", "leon"}},
		{[]any{"crete", "london", "paris"}},
	})
	if _, err := CartesianProduct(multi); !errors.Is(err, ErrMultidimensional) {
		t.Fatalf("err = %v, want ErrMultidimensional", err)
	}
}

// Insert puts one value into each row in turn, so data computed apart
// (a column fetched in a second query) joins the rows it belongs to.
//
// Ports: Collection/CollectionTest::testInsert, Collection/Iterator/InsertIteratorTest::testInsertSimplePath
func TestInsert(t *testing.T) {
	got := Insert(New([]row{{"a": 1}, {"b": 2}}), New([]any{3, 4}), Setter[row]("c"))
	equal(t, got.ToList(), []row{{"a": 1, "c": 3}, {"b": 2, "c": 4}})

	items := ordered([]string{"a", "b"}, []row{{"name": "Derp"}, {"name": "Derpina"}})
	got2 := Insert(items, New([]any{20, 21}), Setter[row]("age"))
	equal(t, got2.ToMap(), map[string]row{
		"a": {"name": "Derp", "age": 20},
		"b": {"name": "Derpina", "age": 21},
	})
	// The rows the collection was made of are not changed.
	equal(t, items.ToList(), []row{{"name": "Derp"}, {"name": "Derpina"}})
}

// A deep path writes inside nested rows, and a row whose path is missing
// a step is left as it is instead of growing the missing parts.
//
// Ports: Collection/Iterator/InsertIteratorTest::testInsertDeepPath, Collection/Iterator/InsertIteratorTest::testInsertDeepPathMissingStep
func TestInsertDeepPath(t *testing.T) {
	items := ordered([]string{"a", "b"}, []row{
		{"name": "Derp", "a": row{"deep": row{"thing": 1}}},
		{"name": "Derpina", "a": row{"deep": row{"thing": 2}}},
	})
	got := Insert(items, generator([]int{0, 1}, []any{20, 21}), Setter[row]("a.deep.path"))
	equal(t, got.ToList(), []row{
		{"name": "Derp", "a": map[string]any{"deep": map[string]any{"thing": 1, "path": 20}}},
		{"name": "Derpina", "a": map[string]any{"deep": map[string]any{"thing": 2, "path": 21}}},
	})

	missing := ordered([]string{"a", "b"}, []row{
		{"name": "Derp", "a": row{"deep": row{"thing": 1}}},
		{"name": "Derpina", "a": row{"nested": 2}},
	})
	got = Insert(missing, New([]any{20, 21}), Setter[row]("a.deep.path"))
	equal(t, got.ToList(), []row{
		{"name": "Derp", "a": map[string]any{"deep": map[string]any{"thing": 1, "path": 20}}},
		{"name": "Derpina", "a": row{"nested": 2}},
	})
}

// Values run out before rows or rows before values: each row gets at
// most one value and extra values are ignored.
//
// Ports: Collection/Iterator/InsertIteratorTest::testInsertTargetCountBigger, Collection/Iterator/InsertIteratorTest::testInsertSourceBigger
func TestInsertCounts(t *testing.T) {
	items := ordered([]string{"a", "b"}, []row{{"name": "Derp"}, {"name": "Derpina"}})
	equal(t, Insert(items, New([]any{20}), Setter[row]("age")).ToList(),
		[]row{{"name": "Derp", "age": 20}, {"name": "Derpina"}})
	equal(t, Insert(items, New([]any{20, 21, 23}), Setter[row]("age")).ToList(),
		[]row{{"name": "Derp", "age": 20}, {"name": "Derpina", "age": 21}})
}

// Reading an insert again starts the values from the first, whatever an
// earlier, partial read consumed.
//
// Ports: Collection/Iterator/InsertIteratorTest::testRewind
func TestInsertRewind(t *testing.T) {
	items := ordered([]string{"a", "b"}, []row{{"name": "Derp"}, {"name": "Derpina"}})
	c := Insert(items, New([]any{20, 21}), Setter[row]("age"))
	second, _ := c.Skip(1).First()
	equal(t, second, row{"name": "Derpina", "age": 21})
	first, _ := c.First()
	equal(t, first, row{"name": "Derp", "age": 20})
	equal(t, c.ToList(), []row{{"name": "Derp", "age": 20}, {"name": "Derpina", "age": 21}})

	// A typed set function works on structs, which a path cannot extend.
	type person struct {
		Name string
		Age  int
	}
	people := Insert(New([]person{{Name: "Derp"}}), New([]int{20}), func(p person, age int) person {
		p.Age = age
		return p
	})
	equal(t, people.ToList(), []person{{Name: "Derp", Age: 20}})
	// Setter leaves a row it cannot write into as it is.
	equal(t, Setter[person]("Age")(person{Name: "x"}, 3), person{Name: "x"})
}

// A collection written as JSON reads back as the same keys and values,
// which is how a collection is stored in a cache or a session (CakePHP
// serializes it).
//
// Ports: Collection/CollectionTest::testSerializeSimpleCollection, Collection/CollectionTest::testSerializeWithAppendIterators, Collection/CollectionTest::testSerializeWithNestedIterators, Collection/CollectionTest::testSerializeWithZipIterator, Collection/Iterator/BufferedIteratorTest::testSerialization
func TestSerialize(t *testing.T) {
	roundTrip := func(t *testing.T, in json.Marshaler, out json.Unmarshaler) {
		t.Helper()
		data, err := json.Marshal(in)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("%s: %v", data, err)
		}
	}

	simple := New([]int{1, 2, 3})
	var simpleBack Collection[int, int]
	roundTrip(t, simple, &simpleBack)
	equal(t, simpleBack.ToList(), simple.ToList())
	equal(t, simpleBack.ToMap(), simple.ToMap())

	appended := New([]int{1, 2, 3}).anyKeys().
		Append(ordered([]string{"a", "b", "c"}, []int{4, 5, 6}).anyKeys())
	var appendedBack Collection[any, int]
	roundTrip(t, appended, &appendedBack)
	equal(t, appendedBack.ToList(), appended.ToList())
	equal(t, appendedBack.ToMap(), appended.ToMap())

	grouped, err := GroupBy(Map(New([]int{1, 2, 3}), func(v, _ int) int { return v * 3 }), func(v int) int { return v % 2 })
	if err != nil {
		t.Fatal(err)
	}
	var groupedBack Collection[int, []int]
	roundTrip(t, grouped, &groupedBack)
	equal(t, groupedBack.ToList(), grouped.ToList())
	equal(t, groupedBack.Keys().ToList(), []int{1, 0})

	zipped := Zip(New([]int{4, 5}), New([]int{1, 2}))
	var zippedBack Collection[int, []int]
	roundTrip(t, zipped, &zippedBack)
	equal(t, zippedBack.ToList(), zipped.ToList())

	buffered := ordered(abcd[:3], []int{1, 2, 3}).Buffered()
	var bufferedBack Collection[string, int]
	roundTrip(t, buffered, &bufferedBack)
	equal(t, bufferedBack.ToMap(), map[string]int{"a": 1, "b": 2, "c": 3})

	var wrong Collection[int, int]
	if err := json.Unmarshal([]byte(`{"a":1}`), &wrong); err == nil {
		t.Fatal("a name that is not an integer read into an int key")
	}
}
