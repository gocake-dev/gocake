package querytest

import (
	"sync"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

// isolationTree is a condition holding Expressions inside list values (an
// IN list, IN tuples, BETWEEN bounds, a CASE and function arguments), the
// places a shallow copy would share with the original.
func isolationTree() *database.QueryExpression {
	fb := database.FunctionsBuilder{}
	tuple, err := database.NewTupleComparison([]any{"a", "b"}, []any{[]any{fb.Now(""), 1}}, []string{"datetime", "integer"}, "IN")
	if err != nil {
		panic(err)
	}
	q := database.NewQueryExpression(nil, nil, "")
	q.Add(database.NewComparisonExpression("created", []any{fb.Now("")}, "datetime[]", "IN"), nil)
	q.Add(tuple, nil)
	q.Between("modified", fb.Now(""), fb.DateAdd("modified", 5, "day"))
	q.Add(database.NewComparisonExpression(fb.Coalesce([]any{fb.Now(""), "x"}), fb.Extract("year", "created"), "", "="), nil)
	q.Add(q.Case().When(map[string]any{"published": true}).Then(fb.Now("")).Else(fb.Now("")), nil)
	return q
}

// Translate promises that the tree it is given is not changed, so that one
// condition can be compiled for several drivers. An Expression inside a
// list value was once shared by the copy and rewritten in the original
// (NOW() became DATETIME('now') in the caller's tree).
func TestTranslateLeavesListValuesAlone(t *testing.T) {
	e := database.NewComparisonExpression("created", []any{database.FunctionsBuilder{}.Now("")}, "datetime[]", "IN")
	before, _ := dbtest.SQLOf(t, e)
	translated, _ := dbtest.SQLOf(t, database.Translate(dbtest.NewDriver(t, "Sqlite"), e))
	after, _ := dbtest.SQLOf(t, e)
	if before != "created IN (NOW())" || after != before {
		t.Fatalf("before %q, after Translate %q", before, after)
	}
	if translated != "created IN (DATETIME('now'))" {
		t.Fatalf("translated = %q", translated)
	}

	q := isolationTree()
	before, _ = dbtest.SQLOf(t, q)
	dbtest.SQLOf(t, database.Translate(dbtest.NewDriver(t, "Sqlite"), q))
	dbtest.SQLOf(t, database.Translate(dbtest.NewDriver(t, "Postgres"), q))
	if after, _ = dbtest.SQLOf(t, q); after != before {
		t.Fatalf("Translate changed the tree:\n%s\n%s", before, after)
	}
}

// A condition may be built once and shared between requests that compile
// it for different databases at the same time; under -race this fails if
// translating or walking the tree writes to any part of the original.
func TestTranslateConcurrently(t *testing.T) {
	q := isolationTree()
	want, _ := dbtest.SQLOf(t, q)
	pending := database.NewCaseStatementExpression().When(map[string]any{"a": 1})
	drivers := []database.Driver{dbtest.NewDriver(t, "Sqlite"), dbtest.NewDriver(t, "Postgres"), dbtest.NewDriver(t, "Mysql")}
	var wg sync.WaitGroup
	for range 4 {
		for _, d := range drivers {
			wg.Go(func() {
				var b database.ValueBinder
				if _, err := database.Translate(d, q).SQL(&b); err != nil {
					t.Error(err)
				}
				pending.Traverse(func(database.Expression) {})
				if pending.Err() == nil {
					t.Error("an incomplete case reports no error")
				}
			})
		}
	}
	wg.Wait()
	if got, _ := dbtest.SQLOf(t, q); got != want {
		t.Fatalf("the shared tree changed:\n%s\n%s", want, got)
	}
}

// Types given to Add are q's own: a clone, the expression that made a Case
// and later conditions without types do not lose or gain them. (CakePHP
// replaces the types of a map all of these share.)
func TestAddTypesStayOnTheirExpression(t *testing.T) {
	q := database.NewQueryExpression(nil, database.NewTypeMap(map[string]string{"a": "integer"}), "")
	q.Add(map[string]any{"x": 1}, map[string]string{"x": "integer"})
	q.Add(map[string]any{"y": 2}, nil)
	caseExpr := q.Case()
	clone := q.Clone().(*database.QueryExpression)
	clone.Add(map[string]any{"b": 3}, map[string]string{"b": "string", "x": "float"})
	q.Eq("x", 4).Eq("b", 5)
	_, b := dbtest.SQLOf(t, q)
	dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: ""}, dbtest.Bound{Value: 4, Typ: "integer"}, dbtest.Bound{Value: 5, Typ: ""})
	_, b = dbtest.SQLOf(t, clone)
	dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: ""}, dbtest.Bound{Value: 3, Typ: "string"})
	if got := caseExpr.TypeMap().Type("b"); got != "" {
		t.Fatalf("the case sees the clone's type %q", got)
	}
	if got := q.TypeMap().Type("a"); got != "integer" {
		t.Fatalf("default lost: %q", got)
	}

	// And/Or with types leave q's types alone.
	q.And(map[string]any{"z": 1}, map[string]string{"z": "integer"})
	if got := q.TypeMap().Type("z"); got != "" {
		t.Fatalf("And changed q's types: %q", got)
	}
}

// A TypeMap never aliases a caller's map: changing the map given to it or
// returned by it does not change the types of conditions built later.
func TestTypeMapCopiesMaps(t *testing.T) {
	defaults := map[string]string{"a": "integer"}
	m := database.NewTypeMap(defaults)
	defaults["a"] = "string"
	types := map[string]string{"b": "integer"}
	m.SetTypes(types)
	types["b"] = "string"
	m.Defaults()["a"] = "float"
	m.Types()["b"] = "float"
	if m.Type("a") != "integer" || m.Type("b") != "integer" {
		t.Fatalf("type map = %v", m.ToMap())
	}
	defaults = map[string]string{"c": "date"}
	m.SetDefaults(defaults)
	defaults["c"] = "time"
	if m.Type("c") != "date" {
		t.Fatalf("SetDefaults kept the caller's map: %v", m.ToMap())
	}
}
