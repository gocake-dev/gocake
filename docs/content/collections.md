---
title: "Collections"
linkTitle: "Collections"
group: "Digging Deeper"
weight: 30
description: "The collection package: chains of filtering, mapping, slicing and summarising steps over slices, maps and iterators, with CakePHP property paths."
---

The package `github.com/gocake-dev/gocake/collection` turns a slice,
a map or an iterator into a chain of small steps: keep these, turn them
into that, take the first ten, add them up. It is the counterpart of
CakePHP's `Cake\Collection`.

| CakePHP | gocake |
|---|---|
| `new Collection($items)`, `collection($items)` | `collection.New(slice)`, `collection.FromMap(m)`, `collection.FromSeq(seq)`, `collection.FromSeq2(seq)` |
| `foreach ($collection as $k => $v)` | `for k, v := range c.All()` |
| `->filter()`, `->reject()`, `->take()`, `->skip()`, `->append()` ... | methods: they keep the key and value types |
| `->map()`, `->reduce($fn, $initial)`, `->unfold($fn)` | functions: `collection.Map`, `collection.Reduce`, `collection.UnfoldFunc`, because they change a type |
| `'author.name'` paths | `collection.Path[V]("author.name")`, `c.Extract("author.name")` |
| `->sumOf()`, `->avg()`, `->median()` | `collection.Sum`, `collection.Avg`, `collection.Median` over numbers |
| `->toArray()`, `->toList()` | `c.ToMap()`, `c.ToList()` |
| `->buffered()`, `->compile()` | `c.Buffered()`, `c.Compile()` |
| `->sortBy($path, SORT_DESC, SORT_NUMERIC)`, `->max()`, `->min()` | `c.SortBy(by, collection.Desc, collection.SortNumeric)`, `c.Max`, `c.Min` |
| `->groupBy()`, `->indexBy()`, `->countBy()`, `->combine()` | `collection.GroupBy`, `GroupByWithKeys`, `IndexBy`, `CountBy`, `Combine`, `CombineGroups`: they return an error |
| `->chunk()`, `->chunkWithKeys()`, `->shuffle()`, `->sample()` | `collection.Chunk`, `collection.ChunkWithKeys`, `c.Shuffle()`, `c.Sample(n)` |
| `->nest()`, `->listNested()`, `->printer()` | `collection.Nest`, `collection.ListNested`, `tree.Printer`, `collection.PrinterKeyed` |
| `->zip()`, `->zipWith()`, `->transpose()`, `->cartesianProduct()` | `collection.Zip`, `ZipWith`, `Transpose`, `CartesianProduct` |
| `->insert($path, $values)` | `collection.Insert(c, values, collection.Setter[V](path))` |
| `new MapReduce($data, $mapper, $reducer)` | `collection.MapReduce(c, mapper, reducer)` |
| `serialize($collection)` | `json.Marshal(c)`, and `json.Unmarshal` into a `Collection` |
| A query's `ResultSetDecorator` (`$query->all()` used as a collection) | `collection.New(rows)` over the `[]E` that `Query.All` returns |

## Building a chain

A `Collection[K, V]` holds keys of type `K` and values of type `V`;
`collection.New` keys a slice by index. Steps that keep both types are
methods and chain; a step that produces another value type is a function
that takes the collection as its first argument. Callbacks receive the
value and then the key:

```go
// BiggestUnpaid returns the totals of the first n unpaid orders over a limit,
// keyed by their position in orders.
func BiggestUnpaid(orders []Order, limit float64, n int) map[int]float64 {
	unpaid := collection.New(orders).
		Reject(func(o Order, _ int) bool { return o.Paid }).
		Filter(func(o Order, _ int) bool { return o.Total > limit }).
		Take(n)
	return collection.Map(unpaid, func(o Order, _ int) float64 { return o.Total }).ToMap()
}
```

Steps keep the keys of the elements they let through, so the result above
is keyed by each order's position in the slice. `Values` renumbers them
from zero; `ToList` drops them.

Nothing runs until the collection is read: `Filter` and `Take` only
describe the work, and `ToMap` does it, reading no more of the source than
`Take` needs. Reading a collection a second time runs the steps again.

## Numbers

`Sum`, `Avg` and `Median` read a collection of numbers. To summarise a
field, map it out first. `Avg` and `Median` report `false` for an empty
collection instead of returning a mean of nothing:

```go
// AverageTotal returns the mean order total, and false when there are no
// orders.
func AverageTotal(orders []Order) (float64, bool) {
	totals := collection.Map(collection.New(orders), func(o Order, _ int) float64 { return o.Total })
	return collection.Avg(totals)
}
```

## Property paths

Where CakePHP accepts a property path, gocake has `Extract` (and `Path`,
which returns the reading function for any step that takes one). A path
reads maps, slices, `cakehash.Container` values and structs. A struct
field is found by its `orm` tag, by its name in snake case (`AuthorID` is
`author_id`) or by its Go name, so entities read as they do in CakePHP.
A `{*}` part reads every element of a nested list:

```go
// SKUs lists the SKU of every item of every order, read with a path.
func SKUs(orders []Order) []any {
	return collection.New(orders).Extract("items.{*}.sku").ToList()
}
```

A missing key reads as `nil`. Paths give untyped values; for typed code a
function passed to `collection.Map` is clearer and checked by the
compiler.

## Matching

`Match` keeps the elements whose paths equal the given values, compared
as PHP's `==` compares them, so `"10"` matches `10`. `FirstMatch` returns
the first such element, and `collection.Matcher` builds the test for
`StopWhen` or `Filter`:

```go
// Customers joins the names of the customers who match the conditions.
func Customers(rows []map[string]any, conditions map[string]any) string {
	return collection.New(rows).Match(conditions).Extract("customer").Implode(", ")
}
```

## Sources read once

A collection built with `FromSeq` or `FromSeq2` reads its iterator each
time it is read; an iterator over a stream or a database cursor yields
its elements only once. `Buffered` keeps what it reads, so the
collection can be read again; `Compile` reads everything at once and
keeps the result. `Buffered` returns a `Buffer`, a collection (pass
`b.Collection` to the package's functions) with a `Close` method:
call it when the source may not have been read to the end and holds a
resource such as a cursor. A panic in the source is raised again by
every later read past what was buffered:

```go
// Replayable wraps a source that can be read only once, such as a stream
// of decoded records, so that it can be counted and then listed.
func Replayable(next iter.Seq[Order]) (count int, ids []int) {
	orders := collection.FromSeq(next).Buffered()
	ids = collection.Map(orders.Collection, func(o Order, _ int) int { return o.ID }).ToList()
	return orders.Count(), ids
}
```

## Sorting

`SortBy` orders the elements by a value read from each, with a direction
and one of PHP's sort kinds: `SortNumeric` (so `10` follows `2`),
`SortNatural` (so `"img10"` follows `"img2"`), `SortString` (byte by
byte) or `SortRegular` (PHP's `<=>`). A `time.Time` sorts as an instant.
Equal elements keep their order. `Max` and `Min` return the first element
of that order:

```go
// Largest returns the IDs of the orders by total, largest first, and the
// order with the most items.
func Largest(orders []Order) (ids []int, most Order) {
	byTotal := collection.New(orders).SortBy(collection.Path[Order]("total"), collection.Desc, collection.SortNumeric)
	ids = collection.Map(byTotal, func(o Order, _ int) int { return o.ID }).ToList()
	most, _ = collection.New(orders).Max(func(o Order) any { return len(o.Items) }, collection.SortNumeric)
	return ids, most
}
```

The sorted collection keys each element by its position before sorting.
Unlike the other steps, the function that reads the sort value gets only
the value, as CakePHP's does, so a `Path` fits it directly.

## Grouping

`GroupBy` collects the values under the key a function returns for each,
in the order the groups first appear; `IndexBy` keeps one value per key
(the last); `CountBy` counts; `Combine` builds a key-value lookup from two
functions, and `CombineGroups` does so within groups. They read the
collection at once and return an error when the key is `nil`, which is
what a path that reaches nothing gives:

```go
// ByCustomer groups the orders by customer and counts the unpaid ones of
// each customer.
func ByCustomer(orders []Order) (map[string][]Order, map[string]int, error) {
	all := collection.New(orders)
	groups, err := collection.GroupBy(all, func(o Order) string { return o.Customer })
	if err != nil {
		return nil, nil, err
	}
	unpaid := all.Reject(func(o Order, _ int) bool { return o.Paid })
	counts, err := collection.CountBy(unpaid, func(o Order) string { return o.Customer })
	if err != nil {
		return nil, nil, err
	}
	return groups.ToMap(), counts.ToMap(), nil
}
```

A Go enum (a defined type with constants) is used as a key as it is.

## Chunks and samples

`Chunk` splits the values into slices of a size, the last one shorter;
`ChunkWithKeys` keeps the keys, giving a collection per chunk. `Shuffle`
puts the values in a random order and `Sample(n)` takes `n` of them:

```go
// Batches splits the order IDs into batches of size, as for a job that
// handles a few orders at a time.
func Batches(orders []Order, size int) [][]int {
	ids := collection.Map(collection.New(orders), func(o Order, _ int) int { return o.ID })
	return collection.Chunk(ids, size).ToList()
}
```

## Trees

`Nest` turns rows linked by a parent ID into trees. It takes a function
for the ID, one for the parent ID, and one that returns a row holding its
children, so it works for maps, structs and pointers alike. Rows whose
parent is zero, `nil` or not among the rows are the roots. `ListNested`
flattens trees again, parents first (`SelfFirst`), children first
(`ChildFirst`) or leaves only (`LeavesOnly`); its result is a collection
that also prints itself as an indented outline:

```go
// Outline nests the categories into trees and lists them as the options
// of a select box, each indented by its depth and keyed by its ID.
func Outline(rows []Category) (map[int]string, []int, error) {
	trees, err := collection.Nest(collection.New(rows),
		func(c Category) int { return c.ID },
		func(c Category) int { return c.ParentID },
		func(c Category, children []Category) Category {
			c.Children = children
			return c
		})
	if err != nil {
		return nil, nil, err
	}
	listed, err := collection.ListNested(trees, collection.SelfFirst, func(c Category) []Category { return c.Children })
	if err != nil {
		return nil, nil, err
	}
	options := collection.PrinterKeyed(listed,
		func(c Category, _ collection.TreePosition) string { return c.Name },
		func(c Category, _ collection.TreePosition) int { return c.ID },
		"-- ")
	order := options.Keys().ToList()
	return options.ToMap(), order, nil
}
```

`Printer` keys the lines 0, 1, 2, ...; the value and key functions also
receive the element's depth and its index among its siblings.
`collection.Children[V]("children")` reads the children at a path, for
rows that are maps.

## Zipping and reshaping

`Zip` pairs the values of collections by position and `ZipWith` combines
them with a function; both stop at the shortest:

```go
// MonthlyTotals adds up two series of monthly figures, month by month.
func MonthlyTotals(shop, web []float64) []float64 {
	return collection.ZipWith(collection.New(shop), func(month []float64) float64 {
		return month[0] + month[1]
	}, collection.New(web)).ToList()
}
```

`Transpose` turns rows into columns and returns `ErrUnevenRows` for rows
of different lengths. `CartesianProduct` lists every combination of one
value per row; filter and transform the combinations with `Filter` and
`Map`. `Insert` sets one value from a second collection into each element
in turn, with `Setter[V]("a.b")` for map rows or a function of your own.

## Map-reduce

`MapReduce` runs a mapper over each element, which emits values into
buckets (or final results), then a reducer over each bucket:

```go
// BuyersBySKU builds, with a map-reduce, the customers who ordered each
// SKU, keyed by SKU in the order the SKUs first appear.
func BuyersBySKU(orders []Order) (map[any][]string, error) {
	type emitter = collection.Emitter[string, string, []string]
	index, err := collection.MapReduce(collection.New(orders),
		func(o Order, _ int, e *emitter) {
			for _, item := range o.Items {
				e.EmitIntermediate(o.Customer, item.SKU)
			}
		},
		func(customers collection.Collection[any, string], sku string, e *emitter) {
			e.EmitKey(customers.Unique(nil).ToList(), sku)
		})
	if err != nil {
		return nil, err
	}
	return index.ToMap(), nil
}
```

A mapper that emits only final results needs no reducer (pass `nil`); one
that emits into buckets without a reducer gets `ErrNoReducer`.

## Saving a collection

A collection writes itself as JSON (an array when its keys are 0, 1, 2,
..., else an object) and reads itself back with `json.Unmarshal`, keys and
order included, so it can be stored in a cache or a session.

## Differences from CakePHP

- Callbacks get the value and the key, not the inner iterator.
- `When` and `Unless` take a `bool`: Go has no truthiness of `0`, `null`
  or `""`.
- `Take(n)` has no offset: `Skip(offset).Take(n)` says it.
- Invalid lengths (`TakeLast(0)`, a negative `Take`) panic, as
  `slices.Chunk` does: they are mistakes in the code, not in data.
- `Unfold` and a `{*}` path number their results from zero, which is what
  CakePHP's `toArray` returns for them.
- `countBy` returns an error for a `nil` key, as `groupBy` does; CakePHP
  counts those under `""`.
- `Nest` and `MapReduce` read the collection at once and return an
  error; CakePHP reads it on the first iteration.
- A tree position's index counts siblings from zero, also at the top
  level, where CakePHP passes the element's key.
- `CartesianProduct` takes rows as slices: a CakePHP row with string keys
  is the slice of its values.
