package cakehash

import (
	"strings"
	"testing"
)

// ordered builds the *Ordered Sort returns, from key, value pairs.
func ordered(kv ...any) *Ordered {
	o := &Ordered{values: map[string]any{}}
	for i := 0; i < len(kv); i += 2 {
		o.add(kv[i].(string), kv[i+1])
	}
	return o
}

func friends(person, friend string) m {
	return m{"Person": m{"name": person}, "Friend": l{m{"name": friend}}}
}

// Sort orders records by a nested value, reaches through a second {n},
// sorts rows that lack the value first, leaves arrays after strings, and
// keeps string keys.
//
// Ports: Utility/HashTest::testSort
func TestSort(t *testing.T) {
	same(t, l{}, Sort(l{}, "{n}.name", Asc, SortType{}))

	a := l{friends("Jeff", "Nate"), friends("Tracy", "Lindsay")}
	same(t, l{friends("Tracy", "Lindsay"), friends("Jeff", "Nate")}, Sort(a, "{n}.Friend.{n}.name", Asc, SortType{}))
	a = l{friends("Tracy", "Lindsay"), friends("Jeff", "Nate")}
	same(t, l{friends("Jeff", "Nate"), friends("Tracy", "Lindsay")}, Sort(a, "{n}.Friend.{n}.name", Desc, SortType{}))

	a = l{friends("Jeff", "Nate"), friends("Tracy", "Lindsay"), friends("Adam", "Bob")}
	same(t, l{friends("Adam", "Bob"), friends("Jeff", "Nate"), friends("Tracy", "Lindsay")}, Sort(a, "{n}.Person.name", Asc, SortType{}))

	a = l{m{"Person": m{"name": "Jeff"}}, m{"Shirt": m{"color": "black"}}}
	same(t, l{m{"Shirt": m{"color": "black"}}, m{"Person": m{"name": "Jeff"}}}, Sort(a, "{n}.Person.name", Asc, SortType{Kind: SortString}))

	employee := func(name m) m { return m{"employees": l{m{"name": name}}} }
	names := l{
		employee(m{"first": "John", "last": "Doe"}),
		employee(m{"first": "Jane", "last": "Doe"}),
		employee(m{}),
		employee(m{}),
	}
	same(t, names, Sort(names, "{n}.employees.0.name", Asc, SortType{}))

	stock := m{
		"SU": m{"total_fulfillable": 2},
		"AA": m{"total_fulfillable": 1},
		"LX": m{"total_fulfillable": 0},
		"BL": m{"total_fulfillable": 3},
	}
	same(t, ordered(
		"LX", m{"total_fulfillable": 0},
		"AA", m{"total_fulfillable": 1},
		"SU", m{"total_fulfillable": 2},
		"BL", m{"total_fulfillable": 3},
	), Sort(stock, "{s}.total_fulfillable", Asc, SortType{}))
}

func prices(ps ...string) l {
	out := l{}
	for _, p := range ps {
		out = append(out, m{"Item": m{"price": p}})
	}
	return out
}

// Numeric sorting reads the leading number of a string, so "66,000"
// counts as 66 and sorts before "139,000".
//
// Ports: Utility/HashTest::testSortNumeric
func TestSortNumeric(t *testing.T) {
	items := prices("155,000", "139,000", "275,622", "230,888", "66,000")
	same(t, prices("66,000", "139,000", "155,000", "230,888", "275,622"), Sort(items, "{n}.Item.price", Asc, SortType{Kind: SortNumeric}))
	same(t, prices("275,622", "230,888", "155,000", "139,000", "66,000"), Sort(items, "{n}.Item.price", Desc, SortType{Kind: SortNumeric}))
}

func images(names ...string) l {
	out := l{}
	for _, n := range names {
		out = append(out, m{"Item": m{"image": n}})
	}
	return out
}

// Natural sorting puts img2 before img10, as a person would.
//
// Ports: Utility/HashTest::testSortNatural
func TestSortNatural(t *testing.T) {
	items := images("img1.jpg", "img99.jpg", "img12.jpg", "img10.jpg", "img2.jpg")
	same(t, images("img99.jpg", "img12.jpg", "img10.jpg", "img2.jpg", "img1.jpg"), Sort(items, "{n}.Item.image", Desc, SortType{Kind: SortNatural}))
	same(t, images("img1.jpg", "img2.jpg", "img10.jpg", "img12.jpg", "img99.jpg"), Sort(items, "{n}.Item.image", Asc, SortType{Kind: SortNatural}))
}

func entries(names ...string) l {
	out := l{}
	for _, n := range names {
		out = append(out, m{"Item": m{"entry": n}})
	}
	return out
}

// Locale sorting collates accented letters with their base letter, where
// a byte sort would put every Ä and Ü after Z. CakePHP sets the process
// locale to de_DE; gocake takes the locale as an option.
//
// Ports: Utility/HashTest::testSortLocale
func TestSortLocale(t *testing.T) {
	items := entries("Übergabe", "Ostfriesland", "Äpfel", "Apfel")
	want := entries("Apfel", "Äpfel", "Ostfriesland", "Übergabe")
	same(t, want, Sort(items, "{n}.Item.entry", Asc, SortType{Kind: SortLocale, Locale: "de-DE"}))
	same(t, want, Sort(items, "{n}.Item.entry", Asc, SortType{Kind: SortLocale}))
	same(t, entries("Übergabe", "Ostfriesland", "Äpfel", "Apfel"), Sort(items, "{n}.Item.entry", Desc, SortType{Kind: SortLocale, Locale: "not a tag"}))
}

// A row without the value sorts first in natural order too.
//
// Ports: Utility/HashTest::testSortNaturalFallbackToRegular
func TestSortNaturalFallbackToRegular(t *testing.T) {
	a := l{m{"Person": m{"name": "Jeff"}}, m{"Shirt": m{"color": "black"}}}
	same(t, l{m{"Shirt": m{"color": "black"}}, m{"Person": m{"name": "Jeff"}}}, Sort(a, "{n}.Person.name", Asc, SortType{Kind: SortNatural}))
}

// Data with integer keys in any order comes back as a list; equal values
// keep the order the data had (CakePHP's insertion order, kept here by
// an ordered container).
//
// Ports: Utility/HashTest::testSortWithOutOfOrderKeys
func TestSortWithOutOfOrderKeys(t *testing.T) {
	data := obj(
		"9", m{"class": 510, "test2": 2},
		"1", m{"class": 500, "test2": 1},
		"2", m{"class": 600, "test2": 2},
		"5", m{"class": 625, "test2": 4},
		"0", m{"class": 605, "test2": 3},
	)
	want := l{
		m{"class": 500, "test2": 1},
		m{"class": 510, "test2": 2},
		m{"class": 600, "test2": 2},
		m{"class": 605, "test2": 3},
		m{"class": 625, "test2": 4},
	}
	same(t, want, Sort(data, "{n}.class", Asc, SortType{}))
	same(t, want, Sort(data, "{n}.test2", Asc, SortType{}))
}

// String keys survive sorting, which is how menus ordered by weight keep
// their names.
//
// Ports: Utility/HashTest::testSortString
func TestSortString(t *testing.T) {
	toSort := m{
		"four":  m{"number": 4, "some": "foursome"},
		"six":   m{"number": 6, "some": "sixsome"},
		"five":  m{"number": 5, "some": "fivesome"},
		"two":   m{"number": 2, "some": "twosome"},
		"three": m{"number": 3, "some": "threesome"},
	}
	same(t, ordered(
		"two", m{"number": 2, "some": "twosome"},
		"three", m{"number": 3, "some": "threesome"},
		"four", m{"number": 4, "some": "foursome"},
		"five", m{"number": 5, "some": "fivesome"},
		"six", m{"number": 6, "some": "sixsome"},
	), Sort(toSort, "{s}.number", Asc, SortType{}))

	menus := m{
		"blogs":    m{"title": "Blogs", "weight": 3},
		"comments": m{"title": "Comments", "weight": 2},
		"users":    m{"title": "Users", "weight": 1},
	}
	got := Sort(menus, "{s}.weight", Asc, SortType{})
	same(t, ordered(
		"users", m{"title": "Users", "weight": 1},
		"comments", m{"title": "Comments", "weight": 2},
		"blogs", m{"title": "Blogs", "weight": 3},
	), got)
	same(t, []string{"users", "comments", "blogs"}, got.(*Ordered).Keys())
}

func itemNames(ns ...string) l {
	out := l{}
	for _, n := range ns {
		out = append(out, m{"Item": m{"name": n}})
	}
	return out
}

// IgnoreCase sorts "Baby" before "bar", where a byte sort puts every
// capital first.
//
// Ports: Utility/HashTest::testSortStringIgnoreCase, Utility/HashTest::testSortRegularIgnoreCase
func TestSortIgnoreCase(t *testing.T) {
	toSort := itemNames("bar", "Baby", "Baz", "bat")
	want := itemNames("Baby", "bar", "bat", "Baz")
	same(t, want, Sort(toSort, "{n}.Item.name", Asc, SortType{Kind: SortString, IgnoreCase: true}))
	same(t, want, Sort(toSort, "{n}.Item.name", Asc, SortType{Kind: SortRegular, IgnoreCase: true}))
	same(t, itemNames("Baby", "Baz", "bar", "bat"), Sort(toSort, "{n}.Item.name", Asc, SortType{Kind: SortString}))
}

// A row without the sorted key sorts as null instead of shifting the
// other rows' values onto the wrong rows.
//
// Ports: Utility/HashTest::testSortSparse
func TestSortSparse(t *testing.T) {
	row := func(id int, extra bool) m {
		r := m{"id": id, "title": "element " + string(rune('0'+id))}
		if extra {
			r["extra"] = id
		}
		return r
	}
	data := l{row(1, true), row(2, true), row(3, false), row(4, true)}
	same(t, l{row(4, true), row(2, true), row(1, true), row(3, false)}, Sort(data, "{n}.extra", Desc, SortType{Kind: SortNatural}))
}

// PHP's comparison rules decide the regular order of mixed values:
// numeric strings compare as numbers, null and booleans as booleans,
// arrays after everything else.
func TestPHPCompare(t *testing.T) {
	cases := []struct {
		a, b any
		want int
	}{
		{"10", "9", 1},
		{"10", "9a", -1},
		{10, "9", 1},
		{10, "abc", -1},
		{1.5, 1, 1},
		{nil, "", 0},
		{nil, "a", -1},
		{nil, 0, 0},
		{nil, 1, -1},
		{true, "a", 0},
		{false, 0, 0},
		{l{1}, "zzz", 1},
		{l{1, 2}, l{3}, 1},
		{m{"a": 1}, m{"b": 1}, 1},
		{l{1, 2}, l{1, 3}, -1},
	}
	for _, c := range cases {
		if got := phpCompare(c.a, c.b); got != c.want {
			t.Errorf("phpCompare(%#v, %#v) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// strnatcmp matches PHP's natsort rules: numbers by value, leading zeros
// of the first number ignored, later runs starting with 0 as fractions,
// whitespace skipped.
func TestStrnatcmp(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"img2", "img10", -1},
		{"img10", "img10", 0},
		{"", "a", -1},
		{"a", "", 1},
		{"007", "7", 0},
		{"x1.010", "x1.02", -1},
		{"a  b", "a b", 0},
		{"abc", "abd", -1},
		{"a1", "a1b", -1},
		{"rfc822", "rfc1", 1},
		{" ", "a", -1},
	}
	for _, c := range cases {
		if got := strnatcmp(c.a, c.b); got != c.want {
			t.Errorf("strnatcmp(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

// Nothing to sort gives an empty list; numeric sorting reads strings'
// leading numbers and arrays as 0 or 1.
func TestSortEdges(t *testing.T) {
	same(t, l{}, Sort(nil, "{n}.a", Asc, SortType{}))
	same(t, l{}, Sort("text", "{n}.a", Asc, SortType{}))
	same(t, 66.0, phpFloatval(" 66,000"))
	same(t, 0.0, phpFloatval("abc"))
	same(t, 1.0, phpFloatval(l{0}))
	same(t, 0.0, phpFloatval(l{}))
	same(t, "Array", castString(l{}))
	same(t, "1.5", castString(1.5))
	same(t, "", castString(false))
}

// FuzzSort checks that Sort never panics and returns every row once.
func FuzzSort(f *testing.F) {
	f.Add("b,a,10,2", 0, false)
	f.Add(" 1,01,, x", 3, true)
	f.Fuzz(func(t *testing.T, csv string, kind int, desc bool) {
		var data l
		for _, v := range strings.Split(csv, ",") {
			data = append(data, m{"v": v})
		}
		dir := Asc
		if desc {
			dir = Desc
		}
		got := Sort(data, "{n}.v", dir, SortType{Kind: SortKind(((kind % 5) + 5) % 5), IgnoreCase: kind%2 == 0})
		if n := len(got.([]any)); n != len(data) {
			t.Fatalf("Sort returned %d rows, want %d", n, len(data))
		}
	})
}
