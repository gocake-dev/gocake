package cakehash

import (
	"errors"
	"testing"
)

// Insert is how request data and configuration get values written at a
// path: missing levels are created and the caller's data is left alone.
//
// Ports: Utility/HashTest::testInsertSimple
func TestInsertSimple(t *testing.T) {
	a := m{"pages": m{"name": "page"}}
	result, err := Insert(a, "files", m{"name": "files"})
	same(t, nil, err)
	same(t, m{"pages": m{"name": "page"}, "files": m{"name": "files"}}, result)
	same(t, m{"pages": m{"name": "page"}}, a)

	result, err = Insert(a, "pages.name", l{})
	same(t, nil, err)
	same(t, m{"pages": m{"name": l{}}}, result)
	same(t, m{"pages": m{"name": "page"}}, a)

	result, err = Insert(m{"foo": m{"bar": "baz"}}, "some.0123.path", m{"foo": m{"bar": "baz"}})
	same(t, nil, err)
	same(t, m{"foo": m{"bar": "baz"}}, Get(result, "some.0123.path", nil))
}

func items() []any {
	return l{
		m{"Item": m{"id": 1, "title": "first"}},
		m{"Item": m{"id": 2, "title": "second"}},
		m{"Item": m{"id": 3, "title": "third"}},
		m{"Item": m{"id": 4, "title": "fourth"}},
		m{"Item": m{"id": 5, "title": "fifth"}},
	}
}

// A pattern path writes into every match, and conditions narrow the
// matches; a match at the end of the path has the value merged in.
//
// Ports: Utility/HashTest::testInsertMulti
func TestInsertMulti(t *testing.T) {
	data := articleData()
	result, err := Insert(data, "{n}.Article.insert", "value")
	same(t, nil, err)
	same(t, "value", at(result, "0", "Article", "insert"))
	same(t, "value", at(result, "1", "Article", "insert"))
	same(t, nil, at(data, "0", "Article", "insert"))

	result, err = Insert(data, "{n}.Comment.{n}.insert", "value")
	same(t, nil, err)
	same(t, "value", at(result, "0", "Comment", "0", "insert"))
	same(t, "value", at(result, "0", "Comment", "1", "insert"))

	result, err = Insert(items(), `{n}.Item[id=/\b2|\b4/]`, m{"test": 2})
	same(t, nil, err)
	same(t, l{
		m{"Item": m{"id": 1, "title": "first"}},
		m{"Item": m{"id": 2, "title": "second", "test": 2}},
		m{"Item": m{"id": 3, "title": "third"}},
		m{"Item": m{"id": 4, "title": "fourth", "test": 2}},
		m{"Item": m{"id": 5, "title": "fifth"}},
	}, result)

	data = items()
	data[3].(m)["testable"] = true
	result, err = Insert(data, `{n}[testable].Item[id=/\b2|\b4/].test`, 2)
	same(t, nil, err)
	same(t, l{
		m{"Item": m{"id": 1, "title": "first"}},
		m{"Item": m{"id": 2, "title": "second"}},
		m{"Item": m{"id": 3, "title": "third"}},
		m{"Item": m{"id": 4, "title": "fourth", "test": 2}, "testable": true},
		m{"Item": m{"id": 5, "title": "fifth"}},
	}, result)
}

// {s} with a condition skips values that are not containers (objects,
// numbers, nil, a list without the attribute) instead of failing on them.
//
// Ports: Utility/HashTest::testInsertMultiWord
func TestInsertMultiWord(t *testing.T) {
	result, err := Insert(articleData(), "{n}.{s}.insert", "value")
	same(t, nil, err)
	same(t, "value", at(result, "0", "Article", "insert"))
	same(t, "value", at(result, "1", "Article", "insert"))

	data := l{
		m{"obj": &struct{}{}, "Item": m{"id": 1, "title": "first"}},
		m{"float": 1.5, "Item": m{"id": 2, "title": "second"}},
		m{"int": 1, "Item": m{"id": 3, "title": "third"}},
		m{"str": "yes", "Item": m{"id": 3, "title": "third"}},
		m{"bool": true, "Item": m{"id": 4, "title": "fourth"}},
		m{"null": nil, "Item": m{"id": 5, "title": "fifth"}},
		m{"arrayish": list("val"), "Item": m{"id": 6, "title": "sixth"}},
	}
	result, err = Insert(data, "{n}.{s}[id=4].new", "value")
	same(t, nil, err)
	same(t, "value", at(result, "4", "Item", "new"))
	same(t, nil, at(result, "3", "Item", "new"))
}

// A plain path through a scalar replaces it with a container.
//
// Ports: Utility/HashTest::testInsertOverwriteStringValue
func TestInsertOverwriteStringValue(t *testing.T) {
	result, err := Insert(m{"Some": m{"string": "value"}}, "Some.string.value", l{"values"})
	same(t, nil, err)
	same(t, m{"Some": m{"string": m{"value": l{"values"}}}}, result)
}

// A MutableContainer (an entity, an ArrayObject) is written in place,
// wherever it sits on the path.
//
// Ports: Utility/HashTest::testInsertArrayAccess
func TestInsertArrayAccess(t *testing.T) {
	testObject := obj("name", "about", "vars", m{"title": "page title"})
	a := m{"pages": l{m{"name": "main"}, testObject}}
	result, err := Insert(a, "pages.1.vars.new", 1)
	same(t, nil, err)
	same(t, m{"pages": l{m{"name": "main"}, testObject}}, result)
	same(t, m{"title": "page title", "new": 1}, at(testObject, "vars"))

	o := obj("name", "about", "vars", m{"title": "page title"})
	result, err = Insert(o, "vars", 1)
	same(t, nil, err)
	if result != any(o) {
		t.Error("Insert did not return the container it changed")
	}
	same(t, obj("name", "about", "vars", 1), o)

	o = list(m{"name": "pages"}, m{"name": "files"})
	_, err = Insert(o, "{n}[name=files]", "new")
	same(t, nil, err)
	same(t, list(m{"name": "pages"}, m{"name": "files", "0": "new"}), o)
}

// Remove drops one key, every match of a pattern, and containers the
// removal leaves empty; a path that finds nothing changes nothing.
//
// Ports: Utility/HashTest::testRemove
func TestRemove(t *testing.T) {
	a := m{"pages": m{"name": "page"}, "files": m{"name": "files"}}
	result, err := Remove(a, "files")
	same(t, nil, err)
	same(t, m{"pages": m{"name": "page"}}, result)
	same(t, m{"pages": m{"name": "page"}, "files": m{"name": "files"}}, a)

	a = m{"pages": l{m{"name": "main"}, m{"name": "about", "vars": m{"title": "page title"}}}}
	result, err = Remove(a, "pages.1.vars")
	same(t, nil, err)
	same(t, m{"pages": l{m{"name": "main"}, m{"name": "about"}}}, result)

	result, err = Remove(a, "pages.2.vars")
	same(t, nil, err)
	same(t, a, result)

	result, err = Remove(l{m{"name": "pages"}, m{"name": "files"}}, "{n}[name=files]")
	same(t, nil, err)
	same(t, l{m{"name": "pages"}}, result)

	array := l{"foo", l{"baz"}}
	result, err = Remove(array, "{n}.part")
	same(t, nil, err)
	same(t, array, result)
	result, err = Remove(array, "{n}.{n}.part")
	same(t, nil, err)
	same(t, array, result)

	result, err = Remove(m{"foo": "string"}, "foo.bar")
	same(t, nil, err)
	same(t, m{"foo": "string"}, result)

	// PHP's unset leaves a gap in a list: the rest keep their indexes.
	result, err = Remove(m{"foo": "string", "bar": l{"a", "b"}}, "{s}.0")
	same(t, nil, err)
	same(t, m{"foo": "string", "bar": m{"1": "b"}}, result)

	result, err = Remove(m{"foo": l{"a", "b"}}, "foo[1=b].0")
	same(t, nil, err)
	same(t, m{"foo": m{"1": "b"}}, result)
}

// Ports: Utility/HashTest::testRemoveMulti
func TestRemoveMulti(t *testing.T) {
	data := articleData()
	result, err := Remove(data, "{n}.Article.title")
	same(t, nil, err)
	same(t, false, Check(result, "0.Article.title"))
	same(t, false, Check(result, "1.Article.title"))
	same(t, true, Check(data, "0.Article.title"))

	result, err = Remove(data, "{n}.Article.{s}")
	same(t, nil, err)
	for _, k := range []string{"id", "user_id", "title", "body"} {
		same(t, false, Check(result, "0.Article."+k))
	}

	result, err = Remove(items(), `{n}.Item[id=/\b2|\b4/]`)
	same(t, nil, err)
	same(t, m{
		"0": m{"Item": m{"id": 1, "title": "first"}},
		"2": m{"Item": m{"id": 3, "title": "third"}},
		"4": m{"Item": m{"id": 5, "title": "fifth"}},
	}, result)

	data = items()
	data[3].(m)["testable"] = true
	result, err = Remove(data, `{n}[testable].Item[id=/\b2|\b4/].title`)
	same(t, nil, err)
	same(t, l{
		m{"Item": m{"id": 1, "title": "first"}},
		m{"Item": m{"id": 2, "title": "second"}},
		m{"Item": m{"id": 3, "title": "third"}},
		m{"Item": m{"id": 4}, "testable": true},
		m{"Item": m{"id": 5, "title": "fifth"}},
	}, result)
}

// Ports: Utility/HashTest::testRemoveArrayAccess
func TestRemoveArrayAccess(t *testing.T) {
	testObject := obj("name", "about", "vars", m{"title": "page title"})
	a := m{"pages": l{m{"name": "main"}, testObject}}
	result, err := Remove(a, "pages.1.vars")
	same(t, nil, err)
	same(t, m{"pages": l{m{"name": "main"}, testObject}}, result)
	same(t, obj("name", "about"), testObject)

	o := obj("name", "about", "vars", m{"title": "page title"})
	_, err = Remove(o, "vars.title")
	same(t, nil, err)
	same(t, obj("name", "about", "vars", m{}), o)

	o = list(m{"name": "pages"}, m{"name": "files"})
	_, err = Remove(o, "{n}[name=files]")
	same(t, nil, err)
	same(t, list(m{"name": "pages"}), o)
}

// What Go cannot express as PHP does is an error, never a panic: data
// that is not a container, a read-only Container that would have to
// change, merging into something that is not an array.
func TestInsertRemoveErrors(t *testing.T) {
	ro := readOnly{obj("a", m{"b": 1})}
	for name, err := range map[string]error{
		"insert scalar":     second(Insert("text", "a.b", 1)),
		"insert nil":        second(Insert(nil, "a", 1)),
		"remove scalar":     second(Remove(5, "a")),
		"insert read-only":  second(Insert(ro, "a.c", 1)),
		"remove read-only":  second(Remove(ro, "{s}.b")),
		"merge into object": second(Insert(l{obj("name", "x")}, "{n}[name=x]", 1)),
	} {
		if !errors.Is(err, ErrNotArray) {
			t.Errorf("%s: error %v, want ErrNotArray", name, err)
		}
	}
	// As in CakePHP, a single part without "." or "[" is a plain key.
	result, err := Insert(l{"text"}, "{n}", 1)
	same(t, nil, err)
	same(t, m{"0": "text", "{n}": 1}, result)
	// A plain path that removes nothing does not need to write.
	result, err = Remove(ro, "a.missing")
	same(t, nil, err)
	if result != any(ro) {
		t.Error("Remove changed a read-only Container it found nothing in")
	}
	// Typed containers come back as plain ones once written.
	result, err = Insert(map[string]int{"a": 1}, "b", "two")
	same(t, nil, err)
	same(t, m{"a": 1, "b": "two"}, result)
	result, err = Insert([]string{"x"}, "1", "y")
	same(t, nil, err)
	same(t, l{"x", "y"}, result)
}

func second(_ any, err error) error { return err }

// FuzzInsertRemove holds that no path makes Insert or Remove panic.
func FuzzInsertRemove(f *testing.F) {
	f.Add(`{n}[testable].Item[id=/\b2|\b4/].title`)
	f.Add("{s}.0")
	f.Add("a..b.{*}[x>1][y]")
	f.Fuzz(func(t *testing.T, path string) {
		data := items()
		data[3].(m)["testable"] = true
		data = append(data, list("v", obj("id", 4)), "text", nil)
		_, _ = Insert(data, path, m{"v": 1})
		_, _ = Remove(data, path)
		same(t, items()[0], data[0])
	})
}
