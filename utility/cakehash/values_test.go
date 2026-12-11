package cakehash

import (
	"encoding/hex"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/internal/phpfmt"
)

// Named types as entity data carries them.
type (
	status   string
	recordID int64
	flag     bool
	uuid     [16]byte
	label    struct{ name string }
)

func (u uuid) String() string  { return hex.EncodeToString(u[:]) }
func (l label) String() string { return l.name }

// A named string type is a PHP string, whatever its name: a condition on
// it compares its value. Before, conditions on such values matched nothing.
func TestConditionsOnNamedScalarTypes(t *testing.T) {
	data := l{
		m{"id": recordID(1), "status": status("active"), "ok": flag(true)},
		m{"id": recordID(2), "status": status("closed"), "ok": flag(false)},
	}
	same(t, l{recordID(1)}, Extract(data, "{n}[status=active].id"))
	same(t, l{recordID(2)}, Extract(data, "{n}[id>1].id"))
	same(t, l{recordID(2)}, Extract(data, "{n}[status=/^clo/].id"))
	same(t, l{recordID(1)}, Extract(data, "{n}[ok=true].id"))
	same(t, l{recordID(1)}, Extract(data, "{n}[ok=1].id"))
}

// A [16]byte UUID is one value, not a list of sixteen numbers: Extract
// returns it whole, and as a Nest id or Combine key it is its String.
func TestByteArraysAreScalars(t *testing.T) {
	root := uuid{1}
	child := uuid{2}
	if isContainer(root) || isArray(root) {
		t.Fatal("a [16]byte is a container")
	}
	data := l{
		m{"id": root, "parent_id": nil, "name": "root"},
		m{"id": child, "parent_id": root, "name": "child"},
	}
	same(t, l{root, child}, Extract(data, "{n}.id"))

	tree, err := Nest(data, NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id"})
	same(t, nil, err)
	same(t, 1, len(tree))
	kids := tree[0].(map[string]any)["children"].([]any)
	same(t, 1, len(kids))
	same(t, "child", kids[0].(map[string]any)["name"])

	byID, err := Combine(data, Path("{n}.id"), Path("{n}.name"), "")
	same(t, nil, err)
	same(t, m{root.String(): "root", child.String(): "child"}, byID)

	grouped, err := Combine(data, Path("{n}.name"), Path("{n}.name"), "{n}.id")
	same(t, nil, err)
	same(t, m{root.String(): m{"root": "root"}, child.String(): m{"child": "child"}}, grouped)

	// Plain bytes read as the string they hold.
	raw, err := Combine(l{m{"k": [2]byte{'a', 'b'}}}, Path("{n}.k"), Path("{n}.k"), "")
	same(t, nil, err)
	same(t, m{"ab": [2]byte{'a', 'b'}}, raw)
}

// A nil *label in data is PHP's null: reading its String would panic
// (value receiver), so Format, Sort, conditions and phpfmt treat it as nil.
func TestNilPointerStringer(t *testing.T) {
	var none *label
	data := l{m{"n": none, "i": 2}, m{"n": &label{"b"}, "i": 1}}

	out, err := Format(data, []string{"{n}.n", "{n}.n", "{n}.n"}, "[%s|%d|%.1f]")
	same(t, nil, err)
	same(t, []string{"[|0|0.0]", "[b|1|1.0]"}, out)

	s, err := phpfmt.Sprintf("%s", none)
	same(t, nil, err)
	same(t, "", s)

	sorted := Sort(data, "{n}.n", Asc, SortType{Kind: SortRegular})
	same(t, 1, Get(sorted, "1.i", nil))
	sorted = Sort(data, "{n}.n", Desc, SortType{Kind: SortString})
	same(t, 1, Get(sorted, "0.i", nil))

	same(t, l{2}, Extract(data, "{n}[n!=b].i"))
	same(t, l{1}, Extract(data, "{n}[n=b].i"))
	same(t, "", castString(none))

	k, err := phpKey(none)
	same(t, nil, err)
	same(t, "", k)
}

// Without a group path Combine keys as array_combine does, by the string
// cast (Hash.php:547); with one, keys are array offsets, so floats
// truncate.
func TestCombineKeyConversion(t *testing.T) {
	data := l{
		m{"k": 1.5, "g": "x"},
		m{"k": false, "g": "x"},
		m{"k": label{"named"}, "g": "y"},
		m{"k": true, "g": "y"},
	}
	result, err := Combine(data, Path("{n}.k"), Path("{n}.g"), "")
	same(t, nil, err)
	same(t, m{"1.5": "x", "": "x", "named": "y", "1": "y"}, result)

	grouped, err := Combine(data, Path("{n}.k"), Path("{n}.g"), "{n}.g")
	same(t, nil, err)
	same(t, m{"x": m{"1": "x", "0": "x"}, "y": m{"named": "y", "1": "y"}}, grouped)

	_, err = Combine(l{m{"k": struct{ a int }{1}}}, Path("{n}.k"), Path("{n}.k"), "")
	if !errors.Is(err, ErrKey) {
		t.Errorf("struct key: error %v, want ErrKey", err)
	}
}
