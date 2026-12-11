package cakehash

import (
	"errors"
	"testing"
)

func usersByID(name bool) m {
	if name {
		return m{"2": "Mariano Iglesias", "14": "Larry E. Masters", "25": "The Gwoo"}
	}
	return m{
		"2":  m{"user": "mariano.iglesias", "name": "Mariano Iglesias"},
		"14": m{"user": "phpnut", "name": "Larry E. Masters"},
		"25": m{"user": "gwoo", "name": "The Gwoo"},
	}
}

// Combine is how a find result becomes a select box's options: keys from
// one path, values from another, nil values when there is no value path.
//
// Ports: Utility/HashTest::testCombine
func TestCombine(t *testing.T) {
	result, err := Combine(l{}, Path("{n}.User.id"), Path("{n}.User.Data"), "")
	same(t, nil, err)
	same(t, m{}, result)

	a := userData()
	result, err = Combine(a, Path("{n}.User.id"), Selector{}, "")
	same(t, nil, err)
	same(t, m{"2": nil, "14": nil, "25": nil}, result)

	result, err = Combine(a, Path("{n}.User.id"), Path("{n}.User.nonexistent"), "")
	same(t, nil, err)
	same(t, m{"2": nil, "14": nil, "25": nil}, result)

	result, err = Combine(a, Path("{n}.User.id"), Path("{n}.User.Data"), "")
	same(t, nil, err)
	same(t, usersByID(false), result)

	result, err = Combine(a, Path("{n}.User.id"), Path("{n}.User.Data.name"), "")
	same(t, nil, err)
	same(t, usersByID(true), result)
}

// Without a key path the positions are the keys.
//
// Ports: Utility/HashTest::testCombineWithNullKeyPath
func TestCombineWithNullKeyPath(t *testing.T) {
	result, err := Combine(l{}, Selector{}, Path("{n}.User.Data"), "")
	same(t, nil, err)
	same(t, m{}, result)

	a := userData()
	result, err = Combine(a, Selector{}, Selector{}, "")
	same(t, nil, err)
	same(t, m{"0": nil, "1": nil, "2": nil}, result)

	result, err = Combine(a, Selector{}, Path("{n}.User.nonexistent"), "")
	same(t, nil, err)
	same(t, m{"0": nil, "1": nil, "2": nil}, result)

	result, err = Combine(a, Selector{}, Path("{n}.User.Data"), "")
	same(t, nil, err)
	same(t, m{
		"0": m{"user": "mariano.iglesias", "name": "Mariano Iglesias"},
		"1": m{"user": "phpnut", "name": "Larry E. Masters"},
		"2": m{"user": "gwoo", "name": "The Gwoo"},
	}, result)

	result, err = Combine(a, Selector{}, Path("{n}.User.Data.name"), "")
	same(t, nil, err)
	same(t, m{"0": "Mariano Iglesias", "1": "Larry E. Masters", "2": "The Gwoo"}, result)
}

// A record without its key or without its value would pair the wrong
// keys and values; Combine refuses instead.
//
// Ports: Utility/HashTest::testCombineErrorMissingValue, Utility/HashTest::testCombineErrorMissingKey
func TestCombineErrorMissing(t *testing.T) {
	missingValue := l{m{"User": m{"id": 1, "name": "mark"}}, m{"User": m{"name": "jose"}}}
	_, err := Combine(missingValue, Path("{n}.User.id"), Path("{n}.User.name"), "")
	if !errors.Is(err, ErrCombineCount) {
		t.Errorf("missing value: error %v, want ErrCombineCount", err)
	}
	missingKey := l{m{"User": m{"id": 1, "name": "mark"}}, m{"User": m{"id": 2}}}
	_, err = Combine(missingKey, Path("{n}.User.id"), Path("{n}.User.name"), "")
	if !errors.Is(err, ErrCombineCount) {
		t.Errorf("missing key: error %v, want ErrCombineCount", err)
	}
}

// Grouped options (an optgroup per group) come from the group path.
//
// Ports: Utility/HashTest::testCombineWithGroupPath
func TestCombineWithGroupPath(t *testing.T) {
	a := userData()
	result, err := Combine(a, Path("{n}.User.id"), Path("{n}.User.Data"), "{n}.User.group_id")
	same(t, nil, err)
	same(t, m{
		"1": m{
			"2":  m{"user": "mariano.iglesias", "name": "Mariano Iglesias"},
			"25": m{"user": "gwoo", "name": "The Gwoo"},
		},
		"2": m{"14": m{"user": "phpnut", "name": "Larry E. Masters"}},
	}, result)

	result, err = Combine(a, Selector{}, Path("{n}.User.Data"), "{n}.User.group_id")
	same(t, nil, err)
	same(t, m{
		"1": m{
			"0": m{"user": "mariano.iglesias", "name": "Mariano Iglesias"},
			"1": m{"user": "gwoo", "name": "The Gwoo"},
		},
		"2": m{"0": m{"user": "phpnut", "name": "Larry E. Masters"}},
	}, result)

	result, err = Combine(a, Path("{n}.User.id"), Path("{n}.User.Data.name"), "{n}.User.group_id")
	same(t, nil, err)
	same(t, m{"1": m{"2": "Mariano Iglesias", "25": "The Gwoo"}, "2": m{"14": "Larry E. Masters"}}, result)

	result, err = Combine(a, Selector{}, Path("{n}.User.Data.name"), "{n}.User.group_id")
	same(t, nil, err)
	same(t, m{"1": m{"0": "Mariano Iglesias", "1": "The Gwoo"}, "2": m{"0": "Larry E. Masters"}}, result)
}

// Keys and values can be built from several paths through a format.
//
// Ports: Utility/HashTest::testCombineWithFormatting
func TestCombineWithFormatting(t *testing.T) {
	a := userData()
	userName := Formatted("%1$s: %2$s", "{n}.User.Data.user", "{n}.User.Data.name")
	result, err := Combine(a, Path("{n}.User.id"), userName, "{n}.User.group_id")
	same(t, nil, err)
	same(t, m{
		"1": m{"2": "mariano.iglesias: Mariano Iglesias", "25": "gwoo: The Gwoo"},
		"2": m{"14": "phpnut: Larry E. Masters"},
	}, result)

	result, err = Combine(a, Selector{}, userName, "{n}.User.group_id")
	same(t, nil, err)
	same(t, m{
		"1": m{"0": "mariano.iglesias: Mariano Iglesias", "1": "gwoo: The Gwoo"},
		"2": m{"0": "phpnut: Larry E. Masters"},
	}, result)

	result, err = Combine(a, Formatted("%s: %s", "{n}.User.Data.user", "{n}.User.Data.name"), Path("{n}.User.id"), "")
	same(t, nil, err)
	same(t, m{"mariano.iglesias: Mariano Iglesias": 2, "phpnut: Larry E. Masters": 14, "gwoo: The Gwoo": 25}, result)

	result, err = Combine(a, Formatted("%1$s: %2$d", "{n}.User.Data.user", "{n}.User.id"), Path("{n}.User.Data.name"), "")
	same(t, nil, err)
	same(t, m{"mariano.iglesias: 2": "Mariano Iglesias", "phpnut: 14": "Larry E. Masters", "gwoo: 25": "The Gwoo"}, result)

	result, err = Combine(a, Formatted("%2$d: %1$s", "{n}.User.Data.user", "{n}.User.id"), Path("{n}.User.Data.name"), "")
	same(t, nil, err)
	same(t, m{"2: mariano.iglesias": "Mariano Iglesias", "14: phpnut": "Larry E. Masters", "25: gwoo": "The Gwoo"}, result)
}

// Values that cannot be keys, and a broken format, are errors.
func TestCombineErrors(t *testing.T) {
	_, err := Combine(userData(), Path("{n}.User.Data"), Path("{n}.User.id"), "")
	if !errors.Is(err, ErrKey) {
		t.Errorf("container key: error %v, want ErrKey", err)
	}
	_, err = Combine("text", Path("a"), Selector{}, "")
	if !errors.Is(err, ErrNotArray) {
		t.Errorf("scalar data: error %v, want ErrNotArray", err)
	}
	_, err = Combine(userData(), Formatted("%s %s", "{n}.User.id"), Selector{}, "")
	if err == nil {
		t.Error("a format with too few values is not an error")
	}
	// array_combine casts keys to strings: a float keeps its fraction.
	result, err := Combine(l{m{"k": 1.9, "v": true}, m{"k": nil, "v": 2}}, Path("{n}.k"), Path("{n}.v"), "")
	same(t, nil, err)
	same(t, m{"1.9": true, "": 2}, result)
}

// Format lines up the values of several paths, position by position.
//
// Ports: Utility/HashTest::testFormat
func TestFormat(t *testing.T) {
	data := userData()
	result, err := Format(data, []string{"{n}.User.Data.user", "{n}.User.id"}, "%s, %s")
	same(t, nil, err)
	same(t, []string{"mariano.iglesias, 2", "phpnut, 14", "gwoo, 25"}, result)

	result, err = Format(data, []string{"{n}.User.Data.user", "{n}.User.id"}, "%2$s, %1$s")
	same(t, nil, err)
	same(t, []string{"2, mariano.iglesias", "14, phpnut", "25, gwoo"}, result)

	result, err = Format(data, nil, "%s")
	same(t, nil, err)
	same(t, []string(nil), result)
}

// A nil value formats as the empty string.
//
// Ports: Utility/HashTest::testFormatNullValues
func TestFormatNullValues(t *testing.T) {
	data := l{
		m{"Person": m{"first_name": "Nate", "last_name": "Abele", "city": "Boston", "state": "MA", "something": "42"}},
		m{"Person": m{"first_name": "Larry", "last_name": "Masters", "city": "Boondock", "state": "TN", "something": nil}},
		m{"Person": m{"first_name": "Garrett", "last_name": "Woodworth", "city": "Venice Beach", "state": "CA", "something": nil}},
	}
	result, err := Format(data, []string{"{n}.Person.something"}, "%s")
	same(t, nil, err)
	same(t, []string{"42", "", ""}, result)

	result, err = Format(data, []string{"{n}.Person.city", "{n}.Person.something"}, "%s, %s")
	same(t, nil, err)
	same(t, []string{"Boston, 42", "Boondock, ", "Venice Beach, "}, result)
}
