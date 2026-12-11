package cakehash

import (
	"errors"
	"testing"
)

// treeRows is the reference tests' input: rows 1 and 6 are roots, 2–5 are
// children of 1 and 7–10 children of 6. wrap puts each row under a model
// alias, or leaves it flat when it returns the row.
func treeRows(wrap func(m) any) l {
	parents := []any{nil, 1, 1, 1, 1, nil, 6, 6, 6, 6}
	rows := l{}
	for i, p := range parents {
		rows = append(rows, wrap(m{"id": i + 1, "parent_id": p}))
	}
	return rows
}

// treeNode is what Nest makes of a row: the row with its children.
func treeNode(row any, children ...any) m {
	out := m{"children": append(l{}, children...)}
	for k, v := range row.(m) {
		out[k] = v
	}
	return out
}

func modelRow(r m) any { return m{"ModelName": r} }
func flatRow(r m) any  { return r }

// expectedTree is the nested form of treeRows(wrap) for the given roots.
func expectedTree(wrap func(m) any, roots ...int) l {
	rows := treeRows(wrap)
	out := l{}
	for _, root := range roots {
		var kids []any
		for i := root; i < root+4; i++ {
			kids = append(kids, treeNode(rows[i]))
		}
		out = append(out, treeNode(rows[root-1], kids...))
	}
	return out
}

// Nest finds the id and parent_id keys under the first row's alias by
// itself, so a model result set nests with no options: that is how a
// threaded list (comments, categories) is built from flat rows.
//
// Ports: Utility/HashTest::testNestModel
func TestNestModel(t *testing.T) {
	got, err := Nest(treeRows(modelRow), NestOptions{})
	same(t, nil, err)
	same(t, expectedTree(modelRow, 1, 6), got)
}

// A nominated root keeps only that subtree.
//
// Ports: Utility/HashTest::testNestModelExplicitRoot
func TestNestModelExplicitRoot(t *testing.T) {
	got, err := Nest(treeRows(modelRow), NestOptions{Root: 6})
	same(t, nil, err)
	same(t, expectedTree(modelRow, 6), got)
}

// Flat rows nest once the paths say where id and parent_id are.
//
// Ports: Utility/HashTest::testNest1Dimensional
func TestNest1Dimensional(t *testing.T) {
	got, err := Nest(treeRows(flatRow), NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id"})
	same(t, nil, err)
	same(t, expectedTree(flatRow, 1, 6), got)
}

// Rows with no parent key are all roots and come back as they were, each
// with an empty children list.
//
// Ports: Utility/HashTest::testMissingParent
func TestNestMissingParent(t *testing.T) {
	input := l{}
	for i := 1; i <= 10; i++ {
		input = append(input, m{"id": i})
	}
	got, err := Nest(input, NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id"})
	same(t, nil, err)
	for _, row := range got {
		r := row.(m)
		if len(r["children"].(l)) == 0 {
			delete(r, "children")
		}
	}
	same(t, input, got)
}

// A row that is its own parent leaves no root; Nest must say so rather
// than return nothing or loop.
//
// Ports: Utility/HashTest::testNestInvalid
func TestNestInvalid(t *testing.T) {
	input := l{m{"ParentCategory": m{"id": "1", "name": "Lorem ipsum dolor sit amet", "parent_id": "1"}}}
	_, err := Nest(input, NestOptions{})
	same(t, true, errors.Is(err, ErrNest))
}

// Parent ids match ids loosely (a database may return "1" for an integer
// column), children come in input order even when the child precedes its
// parent, and the input is not modified.
func TestNestLooseParentAndOrder(t *testing.T) {
	input := l{
		m{"id": 2, "parent_id": "1", "name": "child"},
		m{"id": 1, "parent_id": nil, "name": "root"},
		m{"id": 3, "parent_id": "1.0", "name": "lost"},
	}
	got, err := Nest(input, NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id"})
	same(t, nil, err)
	child := m{"id": 2, "parent_id": "1", "name": "child", "children": l{}}
	same(t, l{m{"id": 1, "parent_id": nil, "name": "root", "children": l{child}}}, got)
	_, touched := input[0].(m)["children"]
	same(t, false, touched)
}

// A duplicated id whose second row hangs it under its own descendant
// would make the tree contain itself; Nest reports it instead of building
// a cyclic map.
func TestNestCycleAndErrors(t *testing.T) {
	flat := NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id"}
	_, err := Nest(l{m{"id": 1}, m{"id": 2, "parent_id": 1}, m{"id": 1, "parent_id": 2}}, flat)
	same(t, true, errors.Is(err, ErrNest))

	_, err = Nest(l{m{"id": 1}, "row"}, flat)
	same(t, true, errors.Is(err, ErrNotArray))
	_, err = Nest(l{m{"id": l{1}}}, flat)
	same(t, true, errors.Is(err, ErrKey))
	_, err = Nest(l{m{"id": 1}}, NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id", Children: "0"})
	same(t, true, errors.Is(err, ErrKey))
	_, err = Nest(l{"x"}, NestOptions{})
	same(t, true, errors.Is(err, ErrNotArray))

	got, err := Nest(l{}, NestOptions{})
	same(t, nil, err)
	same(t, l{}, got)
}

// A row listed twice is one node: both parents share its map and the
// first row's keys win, as PHP's references do.
func TestNestDuplicateID(t *testing.T) {
	input := l{
		m{"id": 1}, m{"id": 2},
		m{"id": 3, "parent_id": 1, "v": "first"},
		m{"id": 3, "parent_id": 2, "v": "second", "extra": true},
	}
	got, err := Nest(input, NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id", Children: "kids"})
	same(t, nil, err)
	three := m{"id": 3, "parent_id": 1, "v": "first", "extra": true, "kids": l{}}
	same(t, l{m{"id": 1, "kids": l{three}}, m{"id": 2, "kids": l{three}}}, got)
}

// identical is PHP's ===: an int root never matches a string id.
func TestNestRootIsStrict(t *testing.T) {
	input := l{m{"id": 6, "parent_id": nil}, m{"id": 7, "parent_id": nil}}
	flat := NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id", Root: 6}
	got, err := Nest(input, flat)
	same(t, nil, err)
	same(t, l{m{"id": 6, "parent_id": nil, "children": l{}}}, got)
	flat.Root = "6"
	got, err = Nest(input, flat)
	same(t, nil, err)
	same(t, l{}, got)
}

func FuzzNest(f *testing.F) {
	f.Add(1, 0, 2, 1, 3, 2, 1, 3)
	f.Add(1, 1, 2, 2, 0, 0, 5, 9)
	f.Fuzz(func(t *testing.T, a, pa, b, pb, c, pc, d, pd int) {
		rows := l{m{"id": a, "parent_id": pa}, m{"id": b, "parent_id": pb}, m{"id": c, "parent_id": pc}, m{"id": d, "parent_id": pd}}
		got, err := Nest(rows, NestOptions{IDPath: "{n}.id", ParentPath: "{n}.parent_id"})
		if err != nil && !errors.Is(err, ErrNest) {
			t.Fatalf("unexpected error %v", err)
		}
		if err == nil && len(got) > len(rows) {
			t.Fatalf("%d roots from %d rows", len(got), len(rows))
		}
	})
}
