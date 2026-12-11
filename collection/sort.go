package collection

import (
	"slices"
	"time"

	"github.com/gocake-dev/gocake/utility/cakehash"
)

// Direction is the order SortBy puts elements in. It is the type
// cakehash.Sort takes.
type Direction = cakehash.Direction

// The directions, PHP's SORT_ASC and SORT_DESC.
const (
	Asc  = cakehash.Asc
	Desc = cakehash.Desc
)

// SortKind is how SortBy, Max and Min compare the values they sort by:
// PHP's sort flags. It is the type cakehash.Sort takes.
type SortKind = cakehash.SortKind

// The sort kinds: PHP's SORT_REGULAR, SORT_NUMERIC, SORT_STRING,
// SORT_NATURAL and SORT_LOCALE_STRING (with the root collation).
const (
	SortRegular = cakehash.SortRegular
	SortNumeric = cakehash.SortNumeric
	SortString  = cakehash.SortString
	SortNatural = cakehash.SortNatural
	SortLocale  = cakehash.SortLocale
)

// SortBy returns the elements ordered by the value by returns for each,
// compared as kind says. Elements that compare equal keep their order.
// Each element is keyed by its position in the collection before
// sorting, as CakePHP's SortIterator keys them.
//
// A time.Time (or *time.Time) that by returns compares as an instant:
// with SortNumeric by its Unix seconds (PHP's format('U')), otherwise to
// the nanosecond.
//
// The collection is read and sorted each time the result is iterated.
// CakePHP's defaults are Desc and SortNumeric.
func (c Collection[K, V]) SortBy(by func(v V) any, dir Direction, kind SortKind) Collection[int, V] {
	return Collection[int, V]{seq: func(yield func(int, V) bool) {
		items, order := sortOrder(c, by, dir, kind)
		for _, i := range order {
			if !yield(i, items[i]) {
				return
			}
		}
	}, size: c.size}
}

// Max returns the element for which by returns the greatest value,
// compared as kind says; the first of them when several are equal. ok is
// false for an empty collection.
func (c Collection[K, V]) Max(by func(v V) any, kind SortKind) (v V, ok bool) {
	return c.SortBy(by, Desc, kind).First()
}

// Min returns the element for which by returns the least value,
// compared as kind says; the first of them when several are equal. ok is
// false for an empty collection.
func (c Collection[K, V]) Min(by func(v V) any, kind SortKind) (v V, ok bool) {
	return c.SortBy(by, Asc, kind).First()
}

// sortOrder reads the collection and returns its values and their
// positions in sorted order.
func sortOrder[K comparable, V any](c Collection[K, V], by func(v V) any, dir Direction, kind SortKind) ([]V, []int) {
	items := c.ToList()
	values := make([]any, len(items))
	for i, v := range items {
		values[i] = sortValue(by(v), kind)
	}
	compare := cakehash.Compare(kind)
	order := make([]int, len(items))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int {
		var r int
		ta, aTime := values[a].(time.Time)
		tb, bTime := values[b].(time.Time)
		if aTime && bTime {
			r = ta.Compare(tb)
		} else {
			r = compare(values[a], values[b])
		}
		if dir == Desc {
			return -r
		}
		return r
	})
	return items, order
}

// sortValue turns a time into what PHP's SortIterator compares: its Unix
// seconds for SortNumeric, else the time itself, which sortOrder compares
// as an instant.
func sortValue(v any, kind SortKind) any {
	var t time.Time
	switch x := v.(type) {
	case time.Time:
		t = x
	case *time.Time:
		if x == nil {
			return nil
		}
		t = *x
	default:
		return v
	}
	if kind == SortNumeric {
		return t.Unix()
	}
	return t
}
