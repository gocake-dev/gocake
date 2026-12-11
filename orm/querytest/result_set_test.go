package querytest

import (
	"context"
	"encoding/json"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/collection"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// CakePHP's ResultSetDecorator makes any traversable look like a query
// result: a Collection that counts, gives its first row (again and again),
// converts to an array, encodes as JSON and survives serialization. In
// gocake a query's result is the []E of Query.All, and the decorator is
// collection.New over it (or collection.FromSeq over any sequence), so the
// rows a page shows can be counted, filtered, grouped and written as JSON
// without another type in between (specs/orm-query.md, "Result sets").
//
// Ports: Datasource/ResultSetDecoratorTest::testDecorateSimpleIterator, Datasource/ResultSetDecoratorTest::testToArray, Datasource/ResultSetDecoratorTest::testToJson, Datasource/ResultSetDecoratorTest::testSerialization, Datasource/ResultSetDecoratorTest::testFirst, Datasource/ResultSetDecoratorTest::testCount
func TestResultSetDecorator(t *testing.T) {
	// The reference's ArrayIterator: a sequence, decorated.
	simple := collection.FromSeq(slices.Values([]int{1, 2, 3}))
	var iterated []int
	for _, v := range simple.All() {
		iterated = append(iterated, v)
	}
	if !slices.Equal(iterated, []int{1, 2, 3}) || !slices.Equal(simple.ToList(), []int{1, 2, 3}) {
		t.Errorf("iterated %v, ToList %v", iterated, simple.ToList())
	}
	if first, ok := simple.First(); !ok || first != 1 {
		t.Errorf("First = %v, %v", first, ok)
	}
	if first, ok := simple.First(); !ok || first != 1 {
		t.Errorf("First again = %v, %v", first, ok)
	}
	if simple.Count() != 3 {
		t.Errorf("Count = %d", simple.Count())
	}
	if b, err := json.Marshal(simple); err != nil || string(b) != "[1,2,3]" {
		t.Errorf("JSON = %s, %v", b, err)
	}

	// The rows of a query, on every database.
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		rows, err := articles.Find().OrderByAsc("Articles.id").All(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		results := collection.New(rows)
		if results.Count() != 2 || len(results.ToList()) != 2 {
			t.Fatalf("Count = %d, ToList %d rows", results.Count(), len(results.ToList()))
		}
		for range 2 {
			if first, ok := results.First(); !ok || first.ID != 1 || first.Title != "First" {
				t.Errorf("First = %+v, %v", first, ok)
			}
		}
		titles := collection.Map(results, func(a ormtest.Article, _ int) string { return a.Title }).ToList()
		if !slices.Equal(titles, []string{"First", "Second"}) {
			t.Errorf("titles = %v", titles)
		}

		encoded, err := json.Marshal(results)
		if err != nil {
			t.Fatal(err)
		}
		direct, err := json.Marshal(rows)
		if err != nil {
			t.Fatal(err)
		}
		if string(encoded) != string(direct) {
			t.Errorf("JSON of the result set %s, of the rows %s", encoded, direct)
		}

		var back collection.Collection[int, ormtest.Article]
		if err := json.Unmarshal(encoded, &back); err != nil {
			t.Fatal(err)
		}
		again, err := json.Marshal(back.ToList())
		if err != nil {
			t.Fatal(err)
		}
		if string(again) != string(direct) {
			t.Errorf("after a round trip %s, want %s", again, direct)
		}
	})
}

// A query result in a log or a debugger shows how many rows it has but
// only its first few (CakePHP's App.ResultSetDebugLimit), so dumping a
// large result does not flood the output.
//
// Ports: Datasource/ResultSetDecoratorTest::testDebugInfo
func TestResultSetDecoratorDebugInfo(t *testing.T) {
	got := collection.New([]int{1, 2, 3}).DebugInfo(2)
	if got.Count != 3 || got.Lazy || len(got.Items) != 2 || got.Items[0] != 1 || got.Items[1] != 2 {
		t.Errorf("DebugInfo(2) = %+v, want 3 rows with items 1 and 2", got)
	}
}
