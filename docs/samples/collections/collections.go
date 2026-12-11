// Package collections is the sample of the Collections page: a list of
// orders summarised with chains of collection steps.
package collections

import (
	"iter"

	"github.com/gocake-dev/gocake/collection"
)

// Order is one line of the sample data.
type Order struct {
	ID       int
	Customer string
	Total    float64
	Paid     bool
	Items    []Item
}

// Item is a product on an order.
type Item struct {
	SKU      string
	Quantity int
}

// BiggestUnpaid returns the totals of the first n unpaid orders over a limit,
// keyed by their position in orders.
func BiggestUnpaid(orders []Order, limit float64, n int) map[int]float64 {
	unpaid := collection.New(orders).
		Reject(func(o Order, _ int) bool { return o.Paid }).
		Filter(func(o Order, _ int) bool { return o.Total > limit }).
		Take(n)
	return collection.Map(unpaid, func(o Order, _ int) float64 { return o.Total }).ToMap()
}

// AverageTotal returns the mean order total, and false when there are no
// orders.
func AverageTotal(orders []Order) (float64, bool) {
	totals := collection.Map(collection.New(orders), func(o Order, _ int) float64 { return o.Total })
	return collection.Avg(totals)
}

// SKUs lists the SKU of every item of every order, read with a path.
func SKUs(orders []Order) []any {
	return collection.New(orders).Extract("items.{*}.sku").ToList()
}

// Customers joins the names of the customers who match the conditions.
func Customers(rows []map[string]any, conditions map[string]any) string {
	return collection.New(rows).Match(conditions).Extract("customer").Implode(", ")
}

// Replayable wraps a source that can be read only once, such as a stream
// of decoded records, so that it can be counted and then listed.
func Replayable(next iter.Seq[Order]) (count int, ids []int) {
	orders := collection.FromSeq(next).Buffered()
	ids = collection.Map(orders.Collection, func(o Order, _ int) int { return o.ID }).ToList()
	return orders.Count(), ids
}

// Largest returns the IDs of the orders by total, largest first, and the
// order with the most items.
func Largest(orders []Order) (ids []int, most Order) {
	byTotal := collection.New(orders).SortBy(collection.Path[Order]("total"), collection.Desc, collection.SortNumeric)
	ids = collection.Map(byTotal, func(o Order, _ int) int { return o.ID }).ToList()
	most, _ = collection.New(orders).Max(func(o Order) any { return len(o.Items) }, collection.SortNumeric)
	return ids, most
}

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

// Batches splits the order IDs into batches of size, as for a job that
// handles a few orders at a time.
func Batches(orders []Order, size int) [][]int {
	ids := collection.Map(collection.New(orders), func(o Order, _ int) int { return o.ID })
	return collection.Chunk(ids, size).ToList()
}

// Category is a row of a categories table linked to its parent by ID.
type Category struct {
	ID       int
	ParentID int
	Name     string
	Children []Category
}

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

// MonthlyTotals adds up two series of monthly figures, month by month.
func MonthlyTotals(shop, web []float64) []float64 {
	return collection.ZipWith(collection.New(shop), func(month []float64) float64 {
		return month[0] + month[1]
	}, collection.New(web)).ToList()
}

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
