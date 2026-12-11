package cakehash

import (
	"testing"
)

// Get is the fast read every config and request-data lookup goes through:
// a missing key, a nil value and an empty container all give the default,
// and Containers (ArrayAccess objects) are read like maps. PHP's int and
// null paths have no Go form; GetParts with no parts is the null path.
//
// Ports: Utility/HashTest::testGet, Utility/HashTest::testGetEmptyKey
func TestGet(t *testing.T) {
	data := l{"abc", "def"}
	same(t, "abc", Get(data, "0", nil))
	same(t, "def", Get(data, "1", nil))

	articles := articleData()
	same(t, nil, Get(l{}, "1.Article.title", nil))
	same(t, nil, Get(articles, "", nil))
	same(t, "-", GetParts(articles, nil, "-"))
	same(t, "First Article", Get(articles, "0.Article.title", nil))
	same(t, "Second Article", Get(articles, "1.Article.title", nil))
	same(t, nil, Get(articles, "5.Article.title", nil))

	def := l{"empty"}
	same(t, def, Get(articles, "5.Article.title", def))
	same(t, def, Get(l{}, "5.Article.title", def))
	same(t, nil, Get(articles, "1.Article.title.not_there", nil))
	same(t, articles[1].(m)["Article"], Get(articles, "1.Article", nil))
	same(t, articles[1].(m)["Article"], GetParts(articles, []string{"1", "Article"}, nil))

	nested := obj("user", "bar")
	object := obj("name", "foo", "associated", nested)
	same(t, "foo", Get(object, "name", nil))
	if Get(object, "associated", nil) != any(nested) {
		t.Error("associated is not the nested object")
	}
	same(t, "bar", Get(object, "associated.user", nil))
	same(t, nil, Get(object, "nonexistent", nil))
	same(t, 1, Get(obj("a", m{"b": m{"c": m{"d": 1}}}), "a.b.c.d", nil))

	empty := m{"": "some value"}
	same(t, "some value", Get(empty, "", nil))
}

// Typed Go collections ([]map[string]string, map[int]...) are read like
// []any and map[string]any, so callers need not convert their data.
func TestGetTypedCollections(t *testing.T) {
	rows := []map[string]string{{"name": "a"}, {"name": "b"}}
	same(t, "b", Get(rows, "1.name", nil))
	same(t, l{"a", "b"}, Extract(rows, "{n}.name"))
	byID := map[int]string{3: "c", -1: "z", 10: "j"}
	same(t, "c", Get(byID, "3", nil))
	same(t, nil, Get(byID, "03", nil))
	same(t, l{"z", "c", "j"}, Extract(byID, "{n}"))
	same(t, nil, Get([]byte("ab"), "0", nil))
}

// A filter on one field selects the record whose other field is read.
//
// Ports: Utility/HashTest::testExtractSingleValueWithFilteringByAnotherField
func TestExtractSingleValueWithFilteringByAnotherField(t *testing.T) {
	for name, data := range articleDataSets() {
		t.Run(name, func(t *testing.T) {
			same(t, l{"First Article"}, Extract(data, "{*}.Article[id=1].title"))
			same(t, l{"Second Article"}, Extract(data, "{*}.Article[id=2].title"))
		})
	}
}

// Plain paths return what Get finds, wrapped in a list when it is a
// single value; "0" is a key, not the empty path.
//
// Ports: Utility/HashTest::testExtractBasic, Utility/HashTest::testExtractZeroPath
func TestExtractBasic(t *testing.T) {
	for name, data := range articleDataSets() {
		t.Run(name, func(t *testing.T) {
			same(t, data, Extract(data, ""))
			same(t, l{"First Article"}, Extract(data, "0.Article.title"))
			same(t, l{"Second Article"}, Extract(data, "1.Article.title"))
		})
	}
	same(t, l{}, Extract(l{false}, "{n}.Something.another_thing"))

	same(t, m{"a": 1}, Extract(l{m{"a": 1}, m{"a": 2}}, "0"))
	same(t, l{}, Extract(m{"x": 1}, "0"))
	if Check(m{"x": 1}, "0") {
		t.Error(`Check("0") on a map without key 0`)
	}
}

// {n} matches numeric keys only, in a list or a map, whatever the base.
//
// Ports: Utility/HashTest::testExtractNumericKey, Utility/HashTest::testExtractNumericMixedKeys, Utility/HashTest::testExtractNumericNonZero
func TestExtractNumericKey(t *testing.T) {
	for name, data := range articleDataSets() {
		t.Run(name, func(t *testing.T) {
			same(t, l{"First Article", "Second Article", "Third Article", "Fourth Article", "Fifth Article"},
				Extract(data, "{n}.Article.title"))
			same(t, l{"2", "4"}, Extract(data, "0.Comment.{n}.user_id"))
		})
	}

	mixed := m{"User": m{
		"0":         m{"id": 4, "name": "Neo"},
		"1":         m{"id": 5, "name": "Morpheus"},
		"stringKey": m{"name": "Fail"},
	}}
	same(t, l{"Neo", "Morpheus"}, Extract(mixed, "User.{n}.name"))
	mixedObject := obj("User", obj(
		"0", obj("id", 4, "name", "Neo"),
		"1", obj("id", 5, "name", "Morpheus"),
		"stringKey", obj("name", "Fail"),
	))
	same(t, l{"Neo", "Morpheus"}, Extract(mixedObject, "User.{n}.name"))
	same(t, l{"Neo"}, Extract(m{"0": obj("id", 4, "name", "Neo"), "stringKey": obj("name", "Fail")}, "{n}.name"))

	nonZero := m{
		"1": m{"User": m{"id": 1, "name": "John"}},
		"2": m{"User": m{"id": 2, "name": "Bob"}},
		"3": m{"User": m{"id": 3, "name": "Tony"}},
	}
	same(t, l{"John", "Bob", "Tony"}, Extract(nonZero, "{n}.User.name"))
	nonZeroObject := obj(
		"1", obj("User", obj("id", 1, "name", "John")),
		"2", obj("User", obj("id", 2, "name", "Bob")),
		"3", obj("User", obj("id", 3, "name", "Tony")),
	)
	same(t, l{"John", "Bob", "Tony"}, Extract(nonZeroObject, "{n}.User.name"))
}

// {s} matches the keys PHP keeps as strings; {*} matches every key.
// The map rows list the integer keys first: a Go map has no insertion
// order, so Hash visits integer keys, then the others (see package doc).
//
// Ports: Utility/HashTest::testExtractStringKey, Utility/HashTest::testExtractWildcard
func TestExtractStringKeyAndWildcard(t *testing.T) {
	for name, data := range articleDataSets() {
		t.Run(name, func(t *testing.T) {
			same(t, l{"mariano", "mariano", "mariano", "mariano", "mariano"}, Extract(data, "{n}.{s}.user"))
			same(t, l{"foo"}, Extract(data, "{n}.{s}.Nesting.test.1"))
		})
	}

	data := m{
		"02000009C5560001": m{"name": "Mr. Alphanumeric"},
		"2300000918020101": m{"name": "Mr. Numeric"},
		"390000096AB30001": m{"name": "Mrs. Alphanumeric"},
		"stuff":            m{"name": "Ms. Word"},
		"123":              m{"name": "Mr. Number"},
		"1":                m{"name": "Ms. Bool"},
	}
	same(t, l{"Ms. Bool", "Mr. Number", "Mr. Numeric", "Mr. Alphanumeric", "Mrs. Alphanumeric", "Ms. Word"},
		Extract(data, "{*}.name"))
	object := obj(
		"02000009C5560001", obj("name", "Mr. Alphanumeric"),
		"2300000918020101", obj("name", "Mr. Numeric"),
		"390000096AB30001", obj("name", "Mrs. Alphanumeric"),
		"stuff", obj("name", "Ms. Word"),
		"123", obj("name", "Mr. Number"),
		"1", obj("name", "Ms. Bool"),
	)
	same(t, l{"Mr. Alphanumeric", "Mr. Numeric", "Mrs. Alphanumeric", "Ms. Word", "Mr. Number", "Ms. Bool"},
		Extract(object, "{*}.name"))
	same(t, l{"Mr. Numeric", "Mr. Number", "Ms. Bool"}, Extract(object, "{n}.name"))
	same(t, l{"Mr. Alphanumeric", "Mrs. Alphanumeric", "Ms. Word"}, Extract(object, "{s}.name"))
}

// [attr] keeps the records that have the key, set and not nil.
//
// Ports: Utility/HashTest::testExtractAttributePresence
func TestExtractAttributePresence(t *testing.T) {
	for name, data := range articleDataSets() {
		t.Run(name, func(t *testing.T) {
			want := l{at(data, "1", "Article")}
			same(t, want, Extract(data, "{n}.Article[published]"))
			same(t, want, Extract(data, "{n}.Article[id][published]"))
		})
	}
	same(t, l{}, Extract(l{m{"a": nil}}, "{n}[a]"))
}

// = and != compare loosely, with or without spaces round the operator.
//
// Ports: Utility/HashTest::testExtractAttributeEquality
func TestExtractAttributeEquality(t *testing.T) {
	for name, data := range articleDataSets() {
		t.Run(name, func(t *testing.T) {
			want := l{at(data, "2", "Article")}
			same(t, want, Extract(data, "{n}.Article[id=3]"))
			same(t, want, Extract(data, "{n}.Article[id = 3]"))
			result := Extract(data, "{n}.Article[id!=3]").([]any)
			for i, id := range []string{"1", "2", "4", "5"} {
				same(t, id, Get(result[i], "id", nil))
			}
		})
	}
}

// A boolean field matches 1/0 and true/false.
//
// Ports: Utility/HashTest::testExtractAttributeBoolean
func TestExtractAttributeBoolean(t *testing.T) {
	usersArray := l{
		m{"id": 2, "username": "johndoe", "active": true},
		m{"id": 5, "username": "kevin", "active": true},
		m{"id": 9, "username": "samantha", "active": false},
	}
	usersObject := list(
		obj("id", 2, "username", "johndoe", "active", true),
		obj("id", 5, "username", "kevin", "active", true),
		obj("id", 9, "username", "samantha", "active", false),
	)
	for _, users := range []any{usersArray, usersObject} {
		u := func(i string) any { return at(users, i) }
		same(t, l{u("2")}, Extract(users, "{n}[active=0]"))
		same(t, l{u("2")}, Extract(users, "{n}[active=false]"))
		same(t, l{u("0"), u("1")}, Extract(users, "{n}[active=1]"))
		same(t, l{u("0"), u("1")}, Extract(users, "{n}[active=true]"))
	}
}

// A condition on a scalar value filters it out instead of failing.
//
// Ports: Utility/HashTest::testExtractAttributeEqualityOnScalarValue
func TestExtractAttributeEqualityOnScalarValue(t *testing.T) {
	dataArray := m{"Entity": m{"id": 1, "data1": "value"}}
	dataObject := obj("Entity", obj("id", 1, "data1", "value"))
	for _, data := range []any{dataArray, dataObject} {
		same(t, l{"value"}, Extract(data, "Entity[id=1].data1"))
	}
	same(t, l{}, Extract(m{"Entity": false}, "Entity[id=1].data1"))
}

// Numeric strings compare as numbers; several conditions must all hold.
//
// Ports: Utility/HashTest::testExtractAttributeComparison, Utility/HashTest::testExtractAttributeMultiple
func TestExtractAttributeComparison(t *testing.T) {
	for name, data := range articleDataSets() {
		t.Run(name, func(t *testing.T) {
			first, second := at(data, "0", "Comment", "0"), at(data, "0", "Comment", "1")
			same(t, l{second}, Extract(data, "{n}.Comment.{n}[user_id > 2]"))
			same(t, l{second}, Extract(data, "{n}.Comment.{n}[user_id >= 4]"))
			same(t, l{first}, Extract(data, "{n}.Comment.{n}[user_id < 3]"))
			same(t, l{first}, Extract(data, "{n}.Comment.{n}[user_id <= 2]"))
			same(t, "4", Get(second, "user_id", nil))

			same(t, l{}, Extract(data, "{n}.Comment.{n}[user_id > 2][id=1]"))
			same(t, l{second}, Extract(data, "{n}.Comment.{n}[user_id > 2][id=2]"))
		})
	}
	// "10" > "9" numerically, though not byte by byte.
	same(t, l{m{"n": "10"}}, Extract(l{m{"n": "9"}, m{"n": "10"}}, "{n}[n>9]"))
}

// =/…/ matches a regular expression, including against a nil value
// (read as "").
//
// Ports: Utility/HashTest::testExtractAttributePattern, Utility/HashTest::testExtractMatchesNull
func TestExtractAttributePattern(t *testing.T) {
	for name, data := range articleDataSets() {
		t.Run(name, func(t *testing.T) {
			want := l{at(data, "0", "Article")}
			same(t, want, Extract(data, "{n}.Article[title=/^First/]"))
			same(t, want, Extract(data, "{n}.Article[title=/^Fir[a-z]+/]"))
		})
	}

	want := l{m{"name": "Canada"}, m{"name": nil}}
	data := m{"Country": l{m{"name": "Canada"}, m{"name": "Australia"}, m{"name": nil}}}
	same(t, want, Extract(data, "Country.{n}[name=/Canada|^$/]"))
	object := obj("Country", list(m{"name": "Canada"}, m{"name": "Australia"}, m{"name": nil}))
	same(t, want, Extract(object, "Country.{n}[name=/Canada|^$/]"))

	same(t, l{m{"t": "AB"}}, Extract(l{m{"t": "AB"}}, "{n}[t=/ab/i]"))
	same(t, l{}, Extract(l{m{"t": "AB"}}, "{n}[t=/a b/x]")) // x has no RE2 form
}

type stamp string

func (s stamp) String() string { return string(s) }

// A number is not equal to a non-numeric string, and a fmt.Stringer
// compares by its String (PHP's __toString).
//
// Ports: Utility/HashTest::testExtractAttributeString
func TestExtractAttributeString(t *testing.T) {
	data := l{
		m{"value": 0},
		m{"value": 3},
		m{"value": "string-value"},
		m{"value": stamp("2010-01-05 01:23:45")},
	}
	same(t, l{data[2]}, Extract(data, "{n}[value=string-value]"))
	same(t, l{data[3]}, Extract(data, "{n}[value=2010-01-05 01:23:45]"))
	for _, r := range Extract(data, "{n}[value=3people]").([]any) {
		same(t, false, r.(m)["value"] == 3)
	}
}

// A plain path ending at a list returns the list itself.
//
// Ports: Utility/HashTest::testExtractUnevenKeys
func TestExtractUnevenKeys(t *testing.T) {
	data := m{"Level1": m{"Level2": l{"test1", "test2"}, "Level2bis": l{"test3", "test4"}}}
	same(t, l{"test1", "test2"}, Extract(data, "Level1.Level2"))
	same(t, l{"test3", "test4"}, Extract(data, "Level1.Level2bis"))
	object := obj("Level1", obj("Level2", l{"test1", "test2"}, "Level2bis", l{"test3", "test4"}))
	same(t, l{"test1", "test2"}, Extract(object, "Level1.Level2"))
	same(t, l{"test3", "test4"}, Extract(object, "Level1.Level2bis"))

	want := l{l{"test3", "test4"}, l{"test5", "test6"}}
	data = m{"Level1": m{"Level2bis": l{l{"test3", "test4"}, l{"test5", "test6"}}}}
	same(t, want, Extract(data, "Level1.Level2bis"))
	data["Level1"].(m)["Level2"] = l{"test1", "test2"}
	same(t, want, Extract(data, "Level1.Level2bis"))
	level1 := obj("Level2bis", l{l{"test3", "test4"}, l{"test5", "test6"}})
	object = obj("Level1", level1)
	same(t, want, Extract(object, "Level1.Level2bis"))
	level1.keys = append(level1.keys, "Level2")
	level1.vals["Level2"] = l{"test1", "test2"}
	same(t, want, Extract(object, "Level1.Level2bis"))
}

type when struct{ day string }

// Objects that are not containers are values; a Container found by a
// plain path is returned as it is.
//
// Ports: Utility/HashTest::testExtractObjects
func TestExtractObjects(t *testing.T) {
	created := &when{"2010-01-05"}
	array := obj("foo", "bar")
	data := m{"root": m{"array": array, "created": created}}
	same(t, l{created}, Extract(data, "root.created"))
	if Extract(data, "root.array") != any(array) {
		t.Error("root.array is not the container")
	}
	same(t, l{"bar"}, Extract(data, "root.array.foo"))
}

// Check is whether a path matches anything, plain keys with spaces too.
//
// Ports: Utility/HashTest::testCheck
func TestCheck(t *testing.T) {
	set := m{"My Index 1": m{"First": "The first item"}}
	same(t, true, Check(set, "My Index 1.First"))
	same(t, true, Check(set, "My Index 1"))

	set = m{"My Index 1": m{"First": m{"Second": m{"Third": m{"Fourth": "Heavy. Nesting."}}}}}
	same(t, true, Check(set, "My Index 1.First.Second"))
	same(t, true, Check(set, "My Index 1.First.Second.Third"))
	same(t, true, Check(set, "My Index 1.First.Second.Third.Fourth"))
	same(t, false, Check(set, "My Index 1.First.Seconds.Third.Fourth"))
	same(t, true, Check(articleData(), "{n}.Article[published]"))
	same(t, false, Check(articleData(), "{n}.Article[missing]"))
}

// Paths can come from request data: no path may panic or hang.
func FuzzExtract(f *testing.F) {
	for _, p := range []string{"{n}.Article[id=1].title", "{*}[a=/(/]", "a.[", "[[]]]", "{n}[x>=]", "0"} {
		f.Add(p)
	}
	data := l{articleData(), articleDataObject(), m{"a": l{1, "x", nil, true}}}
	f.Fuzz(func(t *testing.T, path string) {
		Extract(data, path)
		Check(data, path)
		Get(data, path, nil)
	})
}
