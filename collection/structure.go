package collection

import (
	"errors"
	"iter"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// The errors Transpose and CartesianProduct return for rows they cannot
// work with (CakePHP's LogicException).
var (
	ErrUnevenRows       = errors.New("collection: child arrays do not have even length")
	ErrMultidimensional = errors.New("collection: cannot find the cartesian product of a multidimensional array")
)

// Zip returns, for each position, a slice of the values at that position
// in this collection and in each of others, keyed 0, 1, 2, ... It stops
// at the end of the shortest. Pass another collection's Values() to zip
// it whatever its keys are.
func Zip[K comparable, V any](c Collection[K, V], others ...Collection[int, V]) Collection[int, []V] {
	return ZipWith(c, func(values []V) []V { return values }, others...)
}

// ZipWith returns what fn returns for the values at each position of this
// collection and of each of others, keyed 0, 1, 2, ... It stops at the end
// of the shortest. fn receives a new slice for each position.
func ZipWith[K comparable, V, U any](c Collection[K, V], fn func(values []V) U, others ...Collection[int, V]) Collection[int, U] {
	return FromSeq(func(yield func(U) bool) {
		nexts := make([]func() (int, V, bool), len(others))
		for i, o := range others {
			next, stop := iter.Pull2(o.All())
			defer stop()
			nexts[i] = next
		}
		for _, v := range c.All() {
			row := make([]V, 0, len(others)+1)
			row = append(row, v)
			for _, next := range nexts {
				_, x, ok := next()
				if !ok {
					return
				}
				row = append(row, x)
			}
			if !yield(fn(row)) {
				return
			}
		}
	})
}

// Transpose reads the collection, whose values are rows of the same
// length, and returns its columns as rows, keyed 0, 1, 2, ... Each
// yielded column slice is a fresh copy so mutating it does not affect
// subsequent reads. It returns ErrUnevenRows when a row's length differs
// from the first's.
func Transpose[K comparable, V any](c Collection[K, []V]) (Collection[int, []V], error) {
	rows := c.ToList()
	if len(rows) == 0 {
		return New([][]V{}), nil
	}
	width := len(rows[0])
	for _, r := range rows {
		if len(r) != width {
			return Collection[int, []V]{}, ErrUnevenRows
		}
	}
	columns := make([][]V, width)
	for i := range columns {
		columns[i] = make([]V, len(rows))
		for j, r := range rows {
			columns[i][j] = r[i]
		}
	}
	return Collection[int, []V]{seq: func(yield func(int, []V) bool) {
		for i, col := range columns {
			if !yield(i, slices.Clone(col)) {
				return
			}
		}
	}, size: len(columns), stored: true}, nil
}

// CartesianProduct reads the collection, whose values are rows, and
// returns every combination that takes one value from each row, in order
// (the last row varies fastest), keyed 0, 1, 2, ... The combinations are
// made as they are read. It returns ErrMultidimensional when a value in a row
// is itself a non-empty slice, map or other container.
//
// CakePHP's optional operation and filter are Map and Filter on the
// result (filter first, then Values to renumber, as CakePHP does).
func CartesianProduct[K comparable, V any](c Collection[K, []V]) (Collection[int, []V], error) {
	rows := c.ToList()
	for _, r := range rows {
		for _, v := range r {
			if seq, ok := iterable(v); ok {
				for range seq {
					return Collection[int, []V]{}, ErrMultidimensional
				}
			}
		}
	}
	// size is -1 (unknown) when the number of combinations exceeds MaxInt.
	empty, size := len(rows) == 0, 1
	for _, r := range rows {
		switch {
		case len(r) == 0:
			empty = true
		case size >= 0 && size > math.MaxInt/len(r):
			size = -1
		case size >= 0:
			size *= len(r)
		}
	}
	if empty {
		size = 0
	}
	return FromSeq(func(yield func([]V) bool) {
		if empty {
			return
		}
		indexes := make([]int, len(rows))
		for {
			combination := make([]V, len(rows))
			for i, r := range rows {
				combination[i] = r[indexes[i]]
			}
			if !yield(combination) {
				return
			}
			i := len(rows) - 1
			for ; i >= 0; i-- {
				indexes[i]++
				if indexes[i] < len(rows[i]) {
					break
				}
				indexes[i] = 0
			}
			if i < 0 {
				return
			}
		}
	}).withSize(size), nil
}

// Insert returns the elements with the values of values set into them
// one by one, in order, by set: the first value into the first element,
// and so on. Elements after the last value are left as they are, and
// values after the last element are not read. [Setter] returns a set
// function for a CakePHP path.
func Insert[K comparable, V, U any](c Collection[K, V], values Collection[int, U], set func(row V, value U) V) Collection[K, V] {
	return Collection[K, V]{seq: func(yield func(K, V) bool) {
		next, stop := iter.Pull2(values.All())
		defer stop()
		more := true
		for k, v := range c.All() {
			if more {
				var u U
				if _, u, more = next(); more {
					v = set(v, u)
				}
			}
			if !yield(k, v) {
				return
			}
		}
	}, size: c.size}
}

// Setter returns a function that stores a value at a literal dot-separated
// path ("age", "a.deep.path", "{n}") in a row, as CakePHP's InsertIterator
// does: path segments are split literally on "." (Hash tokens like {n} or
// conditions are treated as literal keys), and every key before the last
// must lead to a non-nil map, slice or container, else the row is returned
// as it is. Maps and slices along the path are copied, not changed; a
// cakehash.MutableContainer is changed in place. A row whose type the
// result does not fit (a struct, a map of another element type) is returned
// as it is: set struct fields with a function of your own.
func Setter[V any](path string) func(row V, value any) V {
	parts := strings.Split(path, ".")
	return func(row V, value any) V {
		out, ok := setLiteralPath(row, parts, value)
		if !ok {
			return row
		}
		typed, ok := out.(V)
		if !ok {
			return row
		}
		return typed
	}
}

func setLiteralPath(cur any, parts []string, value any) (any, bool) {
	if len(parts) == 0 {
		return value, true
	}
	k := parts[0]
	switch x := cur.(type) {
	case cakehash.MutableContainer:
		if len(parts) == 1 {
			x.Set(k, value)
			return x, true
		}
		child, ok := x.Lookup(k)
		if !ok || child == nil || !cakehash.IsContainer(child) {
			return nil, false
		}
		updated, ok := setLiteralPath(child, parts[1:], value)
		if !ok {
			return nil, false
		}
		x.Set(k, updated)
		return x, true
	case cakehash.Container:
		return nil, false
	case map[string]any:
		out := maps.Clone(x)
		if out == nil {
			out = map[string]any{}
		}
		if len(parts) == 1 {
			out[k] = value
			return out, true
		}
		child, ok := x[k]
		if !ok || child == nil || !cakehash.IsContainer(child) {
			return nil, false
		}
		updated, ok := setLiteralPath(child, parts[1:], value)
		if !ok {
			return nil, false
		}
		out[k] = updated
		return out, true
	case []any:
		idx, isIdx := sliceIndex(k, len(x))
		if len(parts) == 1 {
			if isIdx {
				out := slices.Clone(x)
				out[idx] = value
				return out, true
			}
			m := make(map[string]any, len(x)+1)
			for i, v := range x {
				m[strconv.Itoa(i)] = v
			}
			m[k] = value
			return m, true
		}
		if !isIdx || x[idx] == nil || !cakehash.IsContainer(x[idx]) {
			return nil, false
		}
		updated, ok := setLiteralPath(x[idx], parts[1:], value)
		if !ok {
			return nil, false
		}
		out := slices.Clone(x)
		out[idx] = updated
		return out, true
	}
	if !cakehash.IsContainer(cur) {
		return nil, false
	}
	m := map[string]any{}
	for ek, ev := range cakehash.Each(cur) {
		m[ek] = ev
	}
	return setLiteralPath(m, parts, value)
}

func sliceIndex(key string, n int) (int, bool) {
	if !cakehash.IsIntKey(key) {
		return 0, false
	}
	i, err := strconv.Atoi(key)
	if err != nil || i < 0 || i >= n {
		return 0, false
	}
	return i, true
}
