package cakehash

import (
	"errors"
	"strconv"
	"testing"
)

// Dimensions follows first elements only, so an uneven array counts as
// deep as its first branch.
//
// Ports: Utility/HashTest::testDimensions
func TestDimensions(t *testing.T) {
	same(t, 0, Dimensions(l{}))
	same(t, 1, Dimensions(l{"one", "2", "three"}))
	same(t, 1, Dimensions(m{"1": "1.1", "2": "2", "3": "3"}))
	same(t, 2, Dimensions(m{"1": m{"1.1": "1.1.1"}, "2": "2", "3": m{"3.1": "3.1.1"}}))
	same(t, 1, Dimensions(m{"1": "1.1", "2": "2", "3": m{"3.1": "3.1.1"}}))
	same(t, 2, Dimensions(m{"1": m{"1.1": "1.1.1"}, "2": "2", "3": m{"3.1": m{"3.1.1": "3.1.1.1"}}}))
}

// MaxDimensions looks at every branch, which is what uneven data needs.
//
// Ports: Utility/HashTest::testMaxDimensions
func TestMaxDimensions(t *testing.T) {
	same(t, 0, MaxDimensions(l{}))
	same(t, 1, MaxDimensions(l{"a", "b"}))
	same(t, 2, MaxDimensions(m{"1": "1.1", "2": "2", "3": m{"3.1": "3.1.1"}}))
	same(t, 3, MaxDimensions(m{"1": m{"1.1": "1.1.1"}, "2": "2", "3": m{"3.1": m{"3.1.1": "3.1.1.1"}}}))
	same(t, 4, MaxDimensions(m{
		"1": m{"1.1": "1.1.1"},
		"2": m{"2": m{"2.1": m{"2.1.1": "2.1.1.1"}}},
		"3": m{"3.1": m{"3.1.1": "3.1.1.1"}},
	}))
	same(t, 5, MaxDimensions(m{
		"1": m{"1.1": "1.1.1", "1.2": m{"1.2.1": l{"1.2.1.1", l{"1.2.2.1"}}}},
		"2": m{"2.1": "2.1.1"},
	}))
	same(t, 2, MaxDimensions(m{"1": false, "2": m{"2.1": "2.1.1"}}))
}

// Flatten turns nested records into path keys, the form a flat key/value
// store or a form's field names need; empty arrays stay leaves.
//
// Ports: Utility/HashTest::testFlatten
func TestFlatten(t *testing.T) {
	same(t, m{"0": "Larry", "1": "Curly", "2": "Moe"}, Flatten(l{"Larry", "Curly", "Moe"}, "."))
	data := m{"0": "Larry", "1": "Curly", "2": "Moe", "9": "Shemp"}
	same(t, data, Flatten(data, "."))

	same(t, m{
		"0.Post.id": "1", "0.Post.author_id": "1", "0.Post.title": "First Post",
		"0.Author.id": "1", "0.Author.user": "nate", "0.Author.password": "foo",
		"1.Post.id": "2", "1.Post.author_id": "3", "1.Post.title": "Second Post", "1.Post.body": "Second Post Body",
		"1.Author.id": "3", "1.Author.user": "larry", "1.Author.password": nil,
	}, Flatten(postsAndAuthors(), "."))

	same(t, m{"0.Post.id": "1", "0.Post.author_id": nil, "0.Post.title": "First Post", "0.Author": l{}},
		Flatten(l{m{"Post": m{"id": "1", "author_id": nil, "title": "First Post"}, "Author": l{}}}, "."))

	same(t, m{"0/Post/id": 1, "1/Post/id": 2}, Flatten(l{m{"Post": m{"id": 1}}, m{"Post": m{"id": 2}}}, "/"))
}

func postsAndAuthors() []any {
	return l{
		m{
			"Post":   m{"id": "1", "author_id": "1", "title": "First Post"},
			"Author": m{"id": "1", "user": "nate", "password": "foo"},
		},
		m{
			"Post":   m{"id": "2", "author_id": "3", "title": "Second Post", "body": "Second Post Body"},
			"Author": m{"id": "3", "user": "larry", "password": nil},
		},
	}
}

// Expand rebuilds what Flatten collapsed, so path-keyed input (form
// fields, configuration) becomes nested data again.
//
// Ports: Utility/HashTest::testExpand
func TestExpand(t *testing.T) {
	data := l{"My", "Array", "To", "Flatten"}
	got, err := Expand(Flatten(data, "."), ".")
	same(t, nil, err)
	same(t, data, got)

	got, err = Expand(Flatten(postsAndAuthors(), "."), ".")
	same(t, nil, err)
	same(t, postsAndAuthors(), got)

	got, err = Expand(m{"0/Post/id": 1, "0/Post/name": "test post"}, "/")
	same(t, nil, err)
	same(t, l{m{"Post": m{"id": 1, "name": "test post"}}}, got)

	got, err = Expand(m{"a.b.100.a": nil, "a.b.200.a": nil}, ".")
	same(t, nil, err)
	same(t, m{"a": m{"b": m{"100": m{"a": nil}, "200": m{"a": nil}}}}, got)
}

// A scalar in the way of a longer path cannot hold it, as PHP cannot index
// a string; nil (and false) become arrays, existing arrays are copied.
func TestExpandErrors(t *testing.T) {
	_, err := Expand(m{"a": "x", "a.b": 1}, ".")
	same(t, true, errors.Is(err, ErrNotArray))
	_, err = Expand(m{"a": 1}, "")
	same(t, true, errors.Is(err, ErrSeparator))

	got, err := Expand(m{"a": nil, "a.b": 1}, ".")
	same(t, nil, err)
	same(t, m{"a": m{"b": 1}}, got)

	inner := l{"x"}
	got, err = Expand(m{"a": inner, "a.1": "y"}, ".")
	same(t, nil, err)
	same(t, m{"a": l{"x", "y"}}, got)
	same(t, l{"x"}, inner)
}

// Expanding and flattening a large real-world record must give it back
// unchanged (CakePHP once looped forever on it).
//
// Ports: Utility/HashTest::testFlattenInfiniteLoop
func TestFlattenInfiniteLoop(t *testing.T) {
	data := orderData()
	expanded, err := Expand(data, ".")
	same(t, nil, err)
	same(t, data, Flatten(expanded, "."))
}

// Diff keeps what differs between two arrays, comparing values loosely
// as PHP does (true equals 1, nil equals nil).
//
// Ports: Utility/HashTest::testDiff
func TestDiff(t *testing.T) {
	a := l{m{"name": "main"}, m{"name": "about"}}
	b := l{m{"name": "main"}, m{"name": "about"}, m{"name": "contact"}}
	same(t, a, Diff(a, l{}))
	same(t, b, Diff(l{}, b))
	same(t, m{"2": m{"name": "contact"}}, Diff(a, b))

	b = l{m{"name": "me"}, m{"name": "about"}}
	same(t, l{m{"name": "main"}}, Diff(a, b))

	bob := m{"name": "bob", "address": "home"}
	same(t, bob, Diff(l{}, bob))
	same(t, bob, Diff(bob, l{}))

	same(t, m{"name": "me"}, Diff(m{"key": true, "another": false, "name": "me"}, m{"key": 1, "another": 0}))

	x := m{"key": "value", "another": nil, "name": "me"}
	same(t, m{"key": "value", "name": "me"}, Diff(x, m{"key": "differentValue", "another": nil}))
	y := m{"key": "differentValue", "another": "value"}
	same(t, m{"key": "value", "another": nil, "name": "me"}, Diff(x, y))
	same(t, m{"key": "differentValue", "another": "value", "name": "me"}, Diff(y, x))

	same(t, m{"key": "value", "another": nil, "name": "me", "0": "differentValue", "1": "value"},
		Diff(x, l{"differentValue", "value"}))
}

// PHP's == decides Diff and Contains, so its odd corners are held here.
func TestLooseEqual(t *testing.T) {
	cases := []struct {
		a, b any
		want bool
	}{
		{nil, "", true}, {nil, "0", false}, {nil, 0, true}, {nil, l{}, true},
		{0, "a", false}, {"1e3", "1000", true}, {1, "1.0", true}, {1.5, "1.5", true},
		{"abc", "ABC", false}, {l{1}, l{"1"}, true}, {l{1}, l{1, 2}, false},
		{m{"a": 1}, m{"a": true}, true}, {l{1}, true, true}, {l{1}, "1", false},
		{int8(3), uint(3), true}, {3, 3.0, true}, {"0", false, true},
	}
	for _, c := range cases {
		if got := looseEqual(c.a, c.b); got != c.want {
			t.Errorf("looseEqual(%#v, %#v) = %v", c.a, c.b, got)
		}
		if got := looseEqual(c.b, c.a); got != c.want {
			t.Errorf("looseEqual(%#v, %#v) = %v", c.b, c.a, got)
		}
	}
}

// Merge is how configuration layers combine: nested arrays merge, list
// entries append, a scalar replaces.
//
// Ports: Utility/HashTest::testMerge
func TestMerge(t *testing.T) {
	same(t, l{"foo", "bar"}, Merge(l{"foo"}, l{"bar"}))
	same(t, l{"foo", "foo2", "bar", "bar2"}, Merge(l{"foo", "foo2"}, l{"bar", "bar2"}))
	same(t, m{"foo": "no-bar", "bar": "no-foo"}, Merge(m{"foo": "bar", "bar": "foo"}, m{"foo": "no-bar", "bar": "no-foo"}))
	same(t, m{"users": l{"bob", "jim", "lisa", "tina"}}, Merge(m{"users": l{"bob", "jim"}}, m{"users": l{"lisa", "tina"}}))
	same(t, m{"users": "none"}, Merge(m{"users": l{"jim", "bob"}}, m{"users": "none"}))

	fields := l{"image_1_id", "image_2_id", "image_3_id", "image_4_id", "image_5_id"}
	a := m{"0": "Tree", "1": "CounterCache", "Upload": m{"folder": "products", "fields": fields}}
	b := m{"Cacheable": m{"enabled": false}, "0": "Limit", "1": "Bindable", "2": "Validator", "3": "Transactional"}
	same(t, m{
		"0": "Tree", "1": "CounterCache",
		"Upload":    m{"folder": "products", "fields": fields},
		"Cacheable": m{"enabled": false},
		"2":         "Limit", "3": "Bindable", "4": "Validator", "5": "Transactional",
	}, Merge(a, b))
	same(t, m{"0": "Tree", "1": "CounterCache", "Upload": m{"folder": "products", "fields": fields}}, a)
}

// Every further argument merges in turn; a scalar argument is a
// one-element list.
//
// Ports: Utility/HashTest::testMergeVariadic
func TestMergeVariadic(t *testing.T) {
	want := m{"hkuc": "lion"}
	same(t, want, Merge(m{"hkuc": l{"lion"}}, m{"hkuc": "lion"}))
	same(t, want, Merge(m{"hkuc": l{"lion"}}, m{"hkuc": l{"lion"}}, m{"hkuc": "lion"}))

	same(t, m{"0": "foo", "user": "bob", "1": "no-bar", "2": "bar"},
		Merge(l{"foo"}, m{"user": "bob", "0": "no-bar"}, "bar"))

	a := m{"users": m{"lisa": m{"id": 5, "pw": "secret"}}, "0": "cakephp"}
	b := m{"users": m{"lisa": m{"pw": "new-pass", "age": 23}}, "0": "ice-cream"}
	same(t, m{"users": m{"lisa": m{"id": 5, "pw": "new-pass", "age": 23}}, "0": "cakephp", "1": "ice-cream"}, Merge(a, b))

	c := m{"users": m{"lisa": m{"pw": "you-will-never-guess", "age": 25, "pet": "dog"}}, "0": "chocolate"}
	want = m{
		"users": m{"lisa": m{"id": 5, "pw": "you-will-never-guess", "age": 25, "pet": "dog"}},
		"0":     "cakephp", "1": "ice-cream", "2": "chocolate",
	}
	same(t, want, Merge(a, b, c))
	same(t, want, Merge(a, b, l{}, c))
}

// Normalize is how option lists like ["Timestamp", "Tree" => [...]] are
// read: bare names become keys with the default value.
//
// Ports: Utility/HashTest::testNormalize
func TestNormalize(t *testing.T) {
	norm := func(data any, assoc bool, def any) any {
		t.Helper()
		got, err := Normalize(data, assoc, def)
		same(t, nil, err)
		return got
	}
	three := l{"one", "two", "three"}
	same(t, m{"one": nil, "two": nil, "three": nil}, norm(three, true, nil))
	same(t, three, norm(three, false, nil))
	same(t, three, norm(three, false, l{}))

	mixed := m{"one": 1, "two": 2, "three": 3, "0": "four"}
	same(t, m{"one": 1, "two": 2, "three": 3, "four": nil}, norm(mixed, false, nil))
	same(t, m{"one": 1, "two": 2, "three": 3, "four": l{}}, norm(mixed, false, l{}))
	same(t, m{"one": 1, "two": 2, "three": 3, "four": nil}, norm(mixed, true, nil))

	one := m{"0": "a", "1": "b", "c": "cee"}
	nested := m{"one": one, "two": 2, "0": "three"}
	same(t, m{"one": one, "two": 2, "three": nil}, norm(nested, true, nil))
	same(t, m{"one": one, "two": 2, "three": "x"}, norm(nested, true, "x"))

	_, err := Normalize(l{l{"x"}}, true, nil)
	same(t, true, errors.Is(err, ErrKey))
}

// Contains compares keys and values, descending into arrays, so a record
// set contains any of its subsets.
//
// Ports: Utility/HashTest::testContains
func TestContains(t *testing.T) {
	data := l{"apple", "bee", "cyclops"}
	same(t, true, Contains(data, l{"apple"}))
	same(t, false, Contains(data, l{"data"}))

	a := l{m{"name": "main"}, m{"name": "about"}}
	b := m{"0": m{"name": "main"}, "1": m{"name": "about"}, "2": m{"name": "contact"}, "a": "b"}
	same(t, true, Contains(a, a))
	same(t, false, Contains(a, b))
	same(t, true, Contains(b, a))

	a = l{m{"User": m{"id": 1}}, m{"User": m{"id": 2}}}
	bl := l{m{"User": m{"id": 1}}, m{"User": m{"id": 2}}, m{"User": m{"id": 3}}}
	same(t, true, Contains(bl, a))
	same(t, false, Contains(a, bl))

	withNull := m{"0": "test", "string": nil}
	same(t, true, Contains(withNull, m{"string": nil}))
	same(t, true, Contains(withNull, l{"test"}))
	same(t, false, Contains(l{}, l{"x"}))
	same(t, false, Contains(l{"x"}, l{}))
}

// Filter drops empty values at every depth but keeps 0 and "0", which
// are real values in form data.
//
// Ports: Utility/HashTest::testFilter
func TestFilter(t *testing.T) {
	same(t, m{"0": "0", "2": true, "3": 0, "4": 0.0, "5": l{"one thing", "I can tell you", "is you got to be"}},
		Filter(l{"0", false, true, 0, 0.0, l{"one thing", "I can tell you", "is you got to be", false}}, nil))
	same(t, l{1}, Filter(l{1, l{false}}, nil))
	same(t, l{1}, Filter(l{1, l{false, false}}, nil))
	same(t, l{1, l{"empty"}}, Filter(l{1, l{"empty", false}}, nil))
	same(t, l{1, m{"0": "2", "2": l{3}}}, Filter(l{1, l{"2", false, l{3, nil}}}, nil))
	same(t, l{}, Filter(l{}, nil))

	odd := func(v any) bool { n, ok := v.(int); return !ok || n%2 == 1 }
	same(t, m{"0": 1, "2": 3, "3": m{"1": 5}}, Filter(l{1, 2, 3, l{4, 5}}, odd))
}

// Numeric tells whether a list holds only numbers or numeric strings,
// e.g. whether a key list is a list of ids.
//
// Ports: Utility/HashTest::testNumeric
func TestNumeric(t *testing.T) {
	same(t, true, Numeric(l{0}))
	same(t, false, Numeric(m{"1": "one"}))
	same(t, false, Numeric(l{"one"}))
	same(t, false, Numeric(m{"one": "two"}))
	same(t, true, Numeric(m{"one": 1}))
	same(t, true, Numeric(l{0, 1, 2, 3, 4}))
	same(t, true, Numeric(l{1, 2, 3, 4, 5}))
	same(t, true, Numeric(l{"1", 2, 3, 4, 5}))
	same(t, false, Numeric(l{0, 2, 3, 4, "a"}))
	same(t, true, Numeric(l{2.4, 1, 0, -1, -2}))
	same(t, false, Numeric(l{}))
	same(t, false, Numeric(l{true}))
}

func atoi(v any) int {
	n, _ := strconv.Atoi(v.(string))
	return n
}

// Map applies a function to each value a path selects.
//
// Ports: Utility/HashTest::testMap
func TestMap(t *testing.T) {
	got := Map(articleData(), "{n}.Article.id", func(v any) any { return atoi(v) * 2 })
	same(t, l{2, 4, 6, 8, 10}, got)
}

// Apply hands all selected values to one function, e.g. to sum them.
//
// Ports: Utility/HashTest::testApply
func TestApply(t *testing.T) {
	got := Apply(articleData(), "{n}.Article.id", func(vs []any) any {
		sum := 0
		for _, v := range vs {
			sum += atoi(v)
		}
		return sum
	})
	same(t, 15, got)
}

// Reduce folds the selected values, starting from nil.
//
// Ports: Utility/HashTest::testReduce
func TestReduce(t *testing.T) {
	got := Reduce(articleData(), "{n}.Article.id", func(acc, v any) any {
		n, _ := acc.(int)
		return n + atoi(v)
	})
	same(t, 15, got)
}

// MergeDiff fills in what data lacks without overwriting anything it has.
//
// Ports: Utility/HashTest::testMergeDiff
func TestMergeDiff(t *testing.T) {
	first := m{"ModelOne": m{"id": 1001, "field_one": "a1.m1.f1", "field_two": "a1.m1.f2"}}
	second := m{"ModelTwo": m{"id": 1002, "field_one": "a2.m2.f1", "field_two": "a2.m2.f2"}}
	same(t, m{"ModelOne": first["ModelOne"], "ModelTwo": second["ModelTwo"]}, MergeDiff(first, second))
	same(t, first, MergeDiff(first, l{}))
	same(t, first, MergeDiff(l{}, first))

	third := m{"ModelOne": m{"id": 1003, "field_one": "a3.m1.f1", "field_two": "a3.m1.f2", "field_three": "a3.m1.f3"}}
	same(t, m{"ModelOne": m{"id": 1001, "field_one": "a1.m1.f1", "field_two": "a1.m1.f2", "field_three": "a3.m1.f3"}},
		MergeDiff(first, third))

	firstL := l{
		m{"ModelOne": m{"id": 1001, "field_one": "s1.0.m1.f1", "field_two": "s1.0.m1.f2"}},
		m{"ModelTwo": m{"id": 1002, "field_one": "s1.1.m2.f2", "field_two": "s1.1.m2.f2"}},
	}
	secondL := l{
		m{"ModelOne": m{"id": 1001, "field_one": "s2.0.m1.f1", "field_two": "s2.0.m1.f2"}},
		m{"ModelTwo": m{"id": 1002, "field_one": "s2.1.m2.f2", "field_two": "s2.1.m2.f2"}},
	}
	same(t, firstL, MergeDiff(firstL, secondL))

	thirdL := l{m{"ModelThree": m{"id": 1003, "field_one": "s3.0.m3.f1", "field_two": "s3.0.m3.f2"}}}
	same(t, l{
		m{
			"ModelOne":   m{"id": 1001, "field_one": "s1.0.m1.f1", "field_two": "s1.0.m1.f2"},
			"ModelThree": m{"id": 1003, "field_one": "s3.0.m3.f1", "field_two": "s3.0.m3.f2"},
		},
		m{"ModelTwo": m{"id": 1002, "field_one": "s1.1.m2.f2", "field_two": "s1.1.m2.f2"}},
	}, MergeDiff(firstL, thirdL))
	same(t, firstL, MergeDiff(firstL, l{}))
	_, changed := firstL[0].(m)["ModelThree"]
	same(t, false, changed)
}

// A scalar and an array under the same key: data's value stays.
//
// Ports: Utility/HashTest::testMergeDiffWithScalarValue
func TestMergeDiffWithScalarValue(t *testing.T) {
	same(t, m{"a": "value"}, MergeDiff(m{"a": "value"}, m{"a": l{"value"}}))
	same(t, m{"a": l{"value"}}, MergeDiff(m{"a": l{"value"}}, m{"a": "value"}))
}
