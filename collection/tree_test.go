package collection

import (
	"errors"
	"maps"
	"strconv"
	"strings"
	"testing"
)

// flat is the parent-linked rows the nest tests start from, as a table
// with a parent_id column comes from the database.
func flat(parents ...any) []row {
	rows := make([]row, len(parents))
	for i, p := range parents {
		rows[i] = row{"id": i + 1, "parent_id": p}
	}
	return rows
}

// nestMaps nests map rows under key, copying each row so that the input
// is not changed.
func nestMaps(t *testing.T, rows []row, key string) []row {
	t.Helper()
	got, err := Nest(New(rows), Path[row]("id"), Path[row]("parent_id"), func(r row, children []row) row {
		r = maps.Clone(r)
		r[key] = children
		return r
	})
	if err != nil {
		t.Fatal(err)
	}
	return got.ToList()
}

// node builds an expected nested row.
func node(id int, parent any, key string, children ...row) row {
	if children == nil {
		children = []row{}
	}
	return row{"id": id, "parent_id": parent, key: children}
}

// Nest turns rows linked by parent id into trees (categories, threaded
// comments), keeping the rows' order among siblings, under any key.
//
// Ports: Collection/CollectionTest::testNest, Collection/CollectionTest::testNestAlternateNestingKey
func TestNest(t *testing.T) {
	rows := flat(nil, 1, 1, 1, 6, nil, 1, 6, 6, 6)
	for _, key := range []string{"children", "nodes"} {
		want := []row{
			node(1, nil, key, node(2, 1, key), node(3, 1, key), node(4, 1, key), node(7, 1, key)),
			node(6, nil, key, node(5, 6, key), node(8, 6, key), node(9, 6, key), node(10, 6, key)),
		}
		equal(t, nestMaps(t, rows, key), want)
	}
	equal(t, rows[0], row{"id": 1, "parent_id": nil})
}

// Nesting goes as deep as the parent links do.
//
// Ports: Collection/CollectionTest::testNestMultiLevel, Collection/CollectionTest::testNestMultiLevelAlternateNestingKey
func TestNestMultiLevel(t *testing.T) {
	rows := flat(nil, 1, 2, 2, 3, nil, 3, 4, 6, 6)
	for _, key := range []string{"nodes", "children"} {
		want := []row{
			node(1, nil, key,
				node(2, 1, key,
					node(3, 2, key, node(5, 3, key), node(7, 3, key)),
					node(4, 2, key, node(8, 4, key)))),
			node(6, nil, key, node(9, 6, key), node(10, 6, key)),
		}
		equal(t, nestMaps(t, rows, key), want)
	}
}

// category is an entity with its children as a field, as an ORM entity
// holds a threaded association.
type category struct {
	ID       int
	ParentID int
	Children []*category
	Nodes    []category
}

// Objects nest as well as maps: pointers get their children set, and
// struct values come back holding theirs.
//
// Ports: Collection/CollectionTest::testNestObjects, Collection/CollectionTest::testNestObjectsAlternateNestingKey
func TestNestObjects(t *testing.T) {
	parents := []int{0, 1, 2, 2, 3, 0, 3, 4, 6, 6}
	var pointers []*category
	var values []category
	for i, p := range parents {
		pointers = append(pointers, &category{ID: i + 1, ParentID: p})
		values = append(values, category{ID: i + 1, ParentID: p})
	}
	id := func(c *category) int { return c.ID }
	parent := func(c *category) int { return c.ParentID }
	got, err := Nest(New(pointers), id, parent, func(c *category, children []*category) *category {
		c.Children = children
		return c
	})
	if err != nil {
		t.Fatal(err)
	}
	roots := got.ToList()
	ids := func(cs []*category) []int {
		var out []int
		for _, c := range cs {
			out = append(out, c.ID)
		}
		return out
	}
	equal(t, ids(roots), []int{1, 6})
	equal(t, ids(roots[0].Children), []int{2})
	equal(t, ids(roots[0].Children[0].Children), []int{3, 4})
	equal(t, ids(roots[0].Children[0].Children[0].Children), []int{5, 7})
	equal(t, ids(roots[0].Children[0].Children[1].Children), []int{8})
	equal(t, ids(roots[1].Children), []int{9, 10})
	equal(t, roots[1].Children[0].Children, []*category{})

	nested, err := Nest(New(values),
		func(c category) int { return c.ID },
		func(c category) int { return c.ParentID },
		func(c category, children []category) category {
			c.Nodes = children
			return c
		})
	if err != nil {
		t.Fatal(err)
	}
	leaf := func(id, parent int) category { return category{ID: id, ParentID: parent, Nodes: []category{}} }
	equal(t, nested.ToList(), []category{
		{ID: 1, Nodes: []category{
			{ID: 2, ParentID: 1, Nodes: []category{
				{ID: 3, ParentID: 2, Nodes: []category{leaf(5, 3), leaf(7, 3)}},
				{ID: 4, ParentID: 2, Nodes: []category{leaf(8, 4)}},
			}},
		}},
		{ID: 6, Nodes: []category{leaf(9, 6), leaf(10, 6)}},
	})
	equal(t, values[0].Nodes, []category(nil))
}

// Rows whose parent is missing become roots, a repeated id cannot make a
// row its own ancestor, and an id Go cannot hash is an error, not a panic.
func TestNestEdges(t *testing.T) {
	orphan := nestMaps(t, []row{{"id": 1, "parent_id": 99}, {"id": 2, "parent_id": 1}}, "children")
	equal(t, orphan, []row{node(1, 99, "children", node(2, 1, "children"))})

	looped := nestMaps(t, []row{{"id": 1, "parent_id": nil}, {"id": 1, "parent_id": 1}}, "children")
	equal(t, looped, []row{node(1, 1, "children")})

	_, err := Nest(New([]row{{"id": []int{1}}}), Path[row]("id"), Path[row]("parent_id"), func(r row, _ []row) row { return r })
	if err == nil {
		t.Fatal("a slice id was accepted")
	}
}

// listed returns the ids of a tree listed in order.
func listed(tree Tree[row]) []any {
	return tree.Extract("id").Values().ToList()
}

// ListNested flattens trees for display: parents before children,
// children before parents, or only the leaves.
//
// Ports: Collection/CollectionTest::testListNested
func TestListNested(t *testing.T) {
	rows := flat(nil, 1, 2, 2, 3, nil, 3, 4, 6, 6)
	nested := New(nestMaps(t, rows, "children"))
	for order, want := range map[TreeOrder][]any{
		SelfFirst:  {1, 2, 3, 5, 7, 4, 8, 6, 9, 10},
		ChildFirst: {5, 7, 3, 8, 4, 2, 1, 9, 10, 6},
		LeavesOnly: {5, 7, 8, 9, 10},
	} {
		t.Run(string(order), func(t *testing.T) {
			tree, err := ListNested(nested, order, Children[row]("children"))
			if err != nil {
				t.Fatal(err)
			}
			equal(t, listed(tree), want)
		})
	}
	if _, err := ListNested(nested, "sideways", Children[row]("children")); !errors.Is(err, ErrInvalidOrder) {
		t.Errorf("unknown order err = %v, want ErrInvalidOrder", err)
	}
}

// stuff is a tree nested under "stuff" with []any children, as decoded
// JSON or a CakePHP array literal holds it.
func stuff() []row {
	return []row{
		{"id": 1, "name": "a", "stuff": []any{row{"id": 2, "name": "b", "stuff": []any{row{"id": 3, "name": "c"}}}}},
		{"id": 4, "name": "d", "stuff": []any{row{"id": 5, "name": "e"}}},
	}
}

// The children can be read at any path, or by a function.
//
// Ports: Collection/CollectionTest::testListNestedCustomKey, Collection/CollectionTest::testListNestedWithCallable
func TestListNestedChildren(t *testing.T) {
	want := []any{1, 2, 3, 4, 5}
	tree, err := ListNested(New(stuff()), SelfFirst, Children[row]("stuff"))
	if err != nil {
		t.Fatal(err)
	}
	equal(t, listed(tree), want)
	byFunc, err := ListNested(New(stuff()), SelfFirst, func(r row) []row {
		var out []row
		kids, _ := r["stuff"].([]any)
		for _, k := range kids {
			out = append(out, k.(row))
		}
		return out
	})
	if err != nil {
		t.Fatal(err)
	}
	equal(t, listed(byFunc), want)
}

// The printer indents each element by its depth: the option list of a
// select box for a tree.
//
// Ports: Collection/CollectionTest::testListNestedSpacer, Collection/Iterator/TreeIteratorTest::testPrinter
func TestTreePrinter(t *testing.T) {
	rows := []row{
		{"id": 1, "parent_id": nil, "name": "Birds"},
		{"id": 2, "parent_id": 1, "name": "Land Birds"},
		{"id": 3, "parent_id": 1, "name": "Eagle"},
		{"id": 4, "parent_id": 1, "name": "Seagull"},
		{"id": 5, "parent_id": 6, "name": "Clown Fish"},
		{"id": 6, "parent_id": nil, "name": "Fish"},
	}
	name := func(r row, _ TreePosition) string { return r["name"].(string) }
	tree, err := ListNested(New(nestMaps(t, rows, "children")), SelfFirst, Children[row]("children"))
	if err != nil {
		t.Fatal(err)
	}
	byID := PrinterKeyed(tree, name, func(r row, _ TreePosition) int { return r["id"].(int) }, "---")
	equal(t, byID.ToList(), []string{"Birds", "---Land Birds", "---Eagle", "---Seagull", "Fish", "---Clown Fish"})
	equal(t, byID.Keys().ToList(), []int{1, 2, 3, 4, 6, 5})

	stuffTree, err := ListNested(New(stuff()), SelfFirst, Children[row]("stuff"))
	if err != nil {
		t.Fatal(err)
	}
	printed := stuffTree.Printer(name, "__")
	equal(t, printed.ToMap(), map[int]string{0: "a", 1: "__b", 2: "____c", 3: "d", 4: "__e"})
}

// The printer's key and value can be any field, with any spacer.
//
// Ports: Collection/Iterator/TreeIteratorTest::testPrinterCustomKeyAndSpacer
func TestTreePrinterCustomKey(t *testing.T) {
	tree, err := ListNested(New(stuff()), SelfFirst, Children[row]("stuff"))
	if err != nil {
		t.Fatal(err)
	}
	got := PrinterKeyed(tree,
		func(r row, _ TreePosition) string { return strconv.Itoa(r["id"].(int)) },
		func(r row, _ TreePosition) string { return r["name"].(string) }, "@@")
	equal(t, got.ToMap(), map[string]string{"a": "1", "b": "@@2", "c": "@@@@3", "d": "4", "e": "@@5"})
}

// The value function sees the element's depth and its index among its
// siblings, to number an outline.
//
// Ports: Collection/Iterator/TreeIteratorTest::testPrinterWithClosure
func TestTreePrinterWithPosition(t *testing.T) {
	tree, err := ListNested(New(stuff()), SelfFirst, Children[row]("stuff"))
	if err != nil {
		t.Fatal(err)
	}
	got := tree.Printer(func(r row, at TreePosition) string {
		return strings.Join([]string{strconv.Itoa(at.Depth + 1), ".", strconv.Itoa(at.Index), " ", r["name"].(string)}, "")
	}, "")
	equal(t, got.ToList(), []string{"1.0 a", "2.0 b", "3.0 c", "1.1 d", "2.0 e"})
}
