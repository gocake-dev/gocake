package collections

import (
	"maps"
	"reflect"
	"slices"
	"testing"
)

var orders = []Order{
	{ID: 1, Customer: "ana", Total: 120, Paid: true, Items: []Item{{"A-1", 2}}},
	{ID: 2, Customer: "bo", Total: 80, Items: []Item{{"B-7", 1}, {"A-1", 1}}},
	{ID: 3, Customer: "cy", Total: 300, Items: []Item{{"C-3", 5}}},
	{ID: 4, Customer: "di", Total: 150},
	{ID: 5, Customer: "ed", Total: 500},
}

func TestBiggestUnpaid(t *testing.T) {
	got := BiggestUnpaid(orders, 100, 2)
	if want := map[int]float64{2: 300, 3: 150}; !maps.Equal(got, want) {
		t.Errorf("BiggestUnpaid = %v", got)
	}
}

func TestAverageTotal(t *testing.T) {
	if avg, ok := AverageTotal(orders); !ok || avg != 230 {
		t.Errorf("AverageTotal = %v, %v", avg, ok)
	}
	if _, ok := AverageTotal(nil); ok {
		t.Error("AverageTotal(nil) ok")
	}
}

func TestSKUs(t *testing.T) {
	if got := SKUs(orders); !reflect.DeepEqual(got, []any{"A-1", "B-7", "A-1", "C-3"}) {
		t.Errorf("SKUs = %v", got)
	}
}

func TestCustomers(t *testing.T) {
	rows := []map[string]any{
		{"customer": "ana", "address": map[string]any{"country": "RO"}},
		{"customer": "bo", "address": map[string]any{"country": "NL"}},
		{"customer": "cy", "address": map[string]any{"country": "RO"}},
	}
	if got := Customers(rows, map[string]any{"address.country": "RO"}); got != "ana, cy" {
		t.Errorf("Customers = %q", got)
	}
}

func TestReplayable(t *testing.T) {
	read := false
	once := func(yield func(Order) bool) {
		if read {
			return
		}
		read = true
		for _, o := range orders {
			if !yield(o) {
				return
			}
		}
	}
	count, ids := Replayable(once)
	if count != 5 || !slices.Equal(ids, []int{1, 2, 3, 4, 5}) {
		t.Errorf("Replayable = %d, %v", count, ids)
	}
}

func TestLargest(t *testing.T) {
	ids, most := Largest(orders)
	if !slices.Equal(ids, []int{5, 3, 4, 1, 2}) || most.ID != 2 {
		t.Errorf("Largest = %v, %v", ids, most.ID)
	}
}

func TestByCustomer(t *testing.T) {
	two := append(slices.Clone(orders), Order{ID: 6, Customer: "ana", Total: 10})
	groups, unpaid, err := ByCustomer(two)
	if err != nil || len(groups["ana"]) != 2 || len(groups) != 5 {
		t.Fatalf("ByCustomer groups = %v, %v", groups, err)
	}
	if want := map[string]int{"ana": 1, "bo": 1, "cy": 1, "di": 1, "ed": 1}; !maps.Equal(unpaid, want) {
		t.Errorf("ByCustomer unpaid = %v", unpaid)
	}
}

func TestBatches(t *testing.T) {
	if got := Batches(orders, 2); !reflect.DeepEqual(got, [][]int{{1, 2}, {3, 4}, {5}}) {
		t.Errorf("Batches = %v", got)
	}
}

func TestOutline(t *testing.T) {
	options, order, err := Outline([]Category{
		{ID: 1, Name: "Books"},
		{ID: 2, ParentID: 1, Name: "Novels"},
		{ID: 3, Name: "Music"},
		{ID: 4, ParentID: 2, Name: "Crime"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[int]string{1: "Books", 2: "-- Novels", 4: "-- -- Crime", 3: "Music"}
	if !maps.Equal(options, want) || !slices.Equal(order, []int{1, 2, 4, 3}) {
		t.Errorf("Outline = %v, %v", options, order)
	}
}

func TestMonthlyTotals(t *testing.T) {
	if got := MonthlyTotals([]float64{1, 2, 3}, []float64{10, 20}); !slices.Equal(got, []float64{11, 22}) {
		t.Errorf("MonthlyTotals = %v", got)
	}
}

func TestBuyersBySKU(t *testing.T) {
	got, err := BuyersBySKU(orders)
	if err != nil {
		t.Fatal(err)
	}
	want := map[any][]string{"A-1": {"ana", "bo"}, "B-7": {"bo"}, "C-3": {"cy"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("BuyersBySKU = %v", got)
	}
}
