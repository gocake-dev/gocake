package collection

import (
	"errors"
	"fmt"
	"iter"
	"reflect"
	"strings"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// ErrInvalidOrder is returned by ListNested for an unknown TreeOrder.
var ErrInvalidOrder = errors.New("collection: invalid tree order")

// Nest reads the collection now and returns its elements as trees: each
// element whose parent (what parent returns for it) is the id (what id
// returns) of another element becomes one of that element's children, in
// the order the elements come. attach receives an element and its
// children, already nested, and returns the element holding them; it is
// called for every element, with an empty slice for those without
// children. The roots are the elements whose parent is nil, zero, false
// or "" or is no element's id, keyed 0, 1, 2, ...
//
// When ids repeat, the last element with an id stands for it. An element
// that would become its own ancestor (only possible with repeated ids) is
// not attached again. It returns an error if id or parent returns a value
// Go cannot use as a map key (a slice in an interface).
func Nest[K comparable, V any, ID comparable](c Collection[K, V], id, parent func(V) ID, attach func(v V, children []V) V) (Collection[int, V], error) {
	rows := map[ID]V{}
	buckets := newOrderedMap[ID, []ID]()
	for _, v := range c.All() {
		i, p := id(v), parent(v)
		for _, key := range []any{i, p} {
			if rv := reflect.ValueOf(key); rv.IsValid() && !rv.Comparable() {
				return Collection[int, V]{}, fmt.Errorf("collection: a %T cannot be an id", key)
			}
		}
		rows[i] = v
		buckets.set(p, append(buckets.values[p], i))
	}
	children := map[ID][]ID{}
	var roots []ID
	for _, p := range buckets.keys {
		_, known := rows[p]
		if !known || !cakehash.Bool(any(p)) {
			roots = append(roots, buckets.values[p]...)
			continue
		}
		children[p] = buckets.values[p]
	}
	// built holds each id's tree once made: a repeated id is listed under
	// its parent as often as it occurs (as in CakePHP), but nested once.
	built := map[ID]V{}
	onPath := map[ID]bool{}
	var build func(i ID) V
	build = func(i ID) V {
		if v, ok := built[i]; ok {
			return v
		}
		onPath[i] = true
		defer delete(onPath, i)
		kids := make([]V, 0, len(children[i]))
		for _, child := range children[i] {
			if !onPath[child] {
				kids = append(kids, build(child))
			}
		}
		v := attach(rows[i], kids)
		built[i] = v
		return v
	}
	out := make([]V, 0, len(roots))
	for _, r := range roots {
		out = append(out, build(r))
	}
	return New(out), nil
}

// TreeOrder is the order in which ListNested lists the elements of a tree.
type TreeOrder string

// The orders of ListNested, named as CakePHP names them.
const (
	// SelfFirst lists each element before its children.
	SelfFirst TreeOrder = "desc"
	// ChildFirst lists each element after its children.
	ChildFirst TreeOrder = "asc"
	// LeavesOnly lists only the elements without children.
	LeavesOnly TreeOrder = "leaves"
)

// TreePosition is where an element of a tree is: its depth (0 for the
// roots) and its index among its siblings.
type TreePosition struct {
	Depth int
	Index int
}

// Tree is a collection of the elements of trees listed in one order,
// keyed 0, 1, 2, ..., that also knows where each element is, for
// [Tree.Printer] and [PrinterKeyed].
type Tree[V any] struct {
	Collection[int, V]
	nodes iter.Seq2[TreePosition, V]
}

// ListNested returns the elements of the collection and their
// descendants, which children returns for each element, as one flat list
// in the given order. order is matched case-insensitively (e.g. "DESC" is
// accepted as SelfFirst). It is read again each time it is iterated. An
// element is a leaf when children returns an empty slice. The children
// must form trees: an element that is its own descendant is listed
// without end. It returns ErrInvalidOrder if order is not one of the
// TreeOrder constants.
func ListNested[K comparable, V any](c Collection[K, V], order TreeOrder, children func(V) []V) (Tree[V], error) {
	order = TreeOrder(strings.ToLower(string(order)))
	switch order {
	case SelfFirst, ChildFirst, LeavesOnly:
	default:
		return Tree[V]{}, fmt.Errorf("%w %q; must be one of %q, %q, %q", ErrInvalidOrder, string(order), SelfFirst, ChildFirst, LeavesOnly)
	}
	var walk func(v V, at TreePosition, yield func(TreePosition, V) bool) bool
	walk = func(v V, at TreePosition, yield func(TreePosition, V) bool) bool {
		kids := children(v)
		if len(kids) == 0 {
			return yield(at, v)
		}
		if order == SelfFirst && !yield(at, v) {
			return false
		}
		for i, kid := range kids {
			if !walk(kid, TreePosition{Depth: at.Depth + 1, Index: i}, yield) {
				return false
			}
		}
		if order == ChildFirst {
			return yield(at, v)
		}
		return true
	}
	nodes := func(yield func(TreePosition, V) bool) {
		i := 0
		for _, v := range c.All() {
			if !walk(v, TreePosition{Index: i}, yield) {
				return
			}
			i++
		}
	}
	values := FromSeq(func(yield func(V) bool) {
		for _, v := range nodes {
			if !yield(v) {
				return
			}
		}
	})
	return Tree[V]{Collection: values, nodes: nodes}, nil
}

// Printer returns, for each element of the tree, spacer repeated as many
// times as the element is deep followed by what value returns for it, keyed
// 0, 1, 2, ...: a list for a select box or a text outline.
func (t Tree[V]) Printer(value func(v V, at TreePosition) string, spacer string) Collection[int, string] {
	return FromSeq(func(yield func(string) bool) {
		for _, line := range PrinterKeyed(t, value, func(V, TreePosition) struct{} { return struct{}{} }, spacer).All() {
			if !yield(line) {
				return
			}
		}
	})
}

// PrinterKeyed is [Tree.Printer] with each line keyed by what key returns
// for its element. When keys repeat they are all kept, in order.
func PrinterKeyed[V any, PK comparable](t Tree[V], value func(v V, at TreePosition) string, key func(v V, at TreePosition) PK, spacer string) Collection[PK, string] {
	return lazy(func(yield func(PK, string) bool) {
		if t.nodes == nil {
			return
		}
		for at, v := range t.nodes {
			if !yield(key(v, at), strings.Repeat(spacer, at.Depth)+value(v, at)) {
				return
			}
		}
	})
}

// Children returns a function that reads the children of an element at a
// CakePHP path (see [Path]), for ListNested: a []V as it is, or the values
// of type V of another slice, map or container ([]any, say). Anything
// else, or nothing at the path, is no children.
func Children[V any](path string) func(V) []V {
	read := Path[V](path)
	return func(v V) []V {
		found := read(v)
		if kids, ok := found.([]V); ok {
			return kids
		}
		seq, ok := iterable(found)
		if !ok {
			return nil
		}
		var kids []V
		for _, x := range seq {
			if kid, ok := x.(V); ok {
				kids = append(kids, kid)
			}
		}
		return kids
	}
}
