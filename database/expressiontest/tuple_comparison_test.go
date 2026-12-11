package expressiontest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// A tuple comparison is how composite keys are matched, so each value must
// be bound with the type of its position; expressions on either side share
// the binder's counter, so placeholders stay unique in the whole query.
//
// Ports: Database/Expression/TupleComparisonTest::testSimpleTuple, Database/Expression/TupleComparisonTest::testTupleWithExpressionFields, Database/Expression/TupleComparisonTest::testTupleWithExpressionValues
func TestTupleComparisonSQL(t *testing.T) {
	sql, b := dbtest.SQLOf(t, dbtest.NewTuple(t, []string{"field1", "field2"}, []int{1, 2}, []string{"integer", "integer"}, "="))
	if sql != "(field1, field2) = (:tuple0, :tuple1)" {
		t.Fatalf("SQL = %q", sql)
	}
	want := []database.Binding{
		{Param: ":tuple0", Value: 1, Type: "integer", Placeholder: "tuple0"},
		{Param: ":tuple1", Value: 2, Type: "integer", Placeholder: "tuple1"},
	}
	if got := b.Bindings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %#v", got)
	}

	field1 := database.NewQueryExpression(map[string]any{"a": 1}, nil, "")
	sql, b = dbtest.SQLOf(t, dbtest.NewTuple(t, []any{field1, "field2"}, []int{4, 5}, []string{"integer", "integer"}, ">"))
	if sql != "(a = :c0, field2) > (:tuple1, :tuple2)" {
		t.Fatalf("expression field: SQL = %q", sql)
	}
	if got := b.Bindings(); got[0].Value != 1 || got[1].Value != 4 || got[2].Value != 5 {
		t.Fatalf("expression field: bindings = %#v", got)
	}

	value1 := database.NewQueryExpression(map[string]any{"a": 1}, nil, "")
	sql, b = dbtest.SQLOf(t, dbtest.NewTuple(t, []string{"field1", "field2"}, []any{value1, 2}, []string{"integer", "integer"}, "="))
	if sql != "(field1, field2) = (a = :c0, :tuple1)" {
		t.Fatalf("expression value: SQL = %q", sql)
	}
	if got := b.Bindings(); got[0].Param != ":c0" || got[0].Value != 1 || got[1].Param != ":tuple1" || got[1].Value != 2 {
		t.Fatalf("expression value: bindings = %#v", got)
	}
}

// IN against a list of tuples is the batch lookup of composite keys (eager
// loading, marshalling many ids); each tuple is its own parenthesised group.
//
// Ports: Database/Expression/TupleComparisonTest::testTupleWithInComparison
func TestTupleComparisonIn(t *testing.T) {
	sql, b := dbtest.SQLOf(t, dbtest.NewTuple(t, []string{"field1", "field2"}, [][]int{{1, 2}, {3, 4}}, []string{"integer", "integer"}, "IN"))
	if sql != "(field1, field2) IN ((:tuple0,:tuple1), (:tuple2,:tuple3))" {
		t.Fatalf("SQL = %q", sql)
	}
	for i, binding := range b.Bindings() {
		if binding.Value != i+1 || binding.Type != "integer" {
			t.Fatalf("binding %d = %#v", i, binding)
		}
	}
}

// The identifier quoter and the ORM find expressions through Traverse, so
// it must reach expressions among the fields and inside tuples.
//
// Ports: Database/Expression/TupleComparisonTest::testTraverse
func TestTupleComparisonTraverse(t *testing.T) {
	value1 := database.NewQueryExpression(map[string]any{"a": 1}, nil, "")
	field2 := database.NewQueryExpression(map[string]any{"b": 2}, nil, "")
	var seen []database.Expression
	collect := func(e database.Expression) { seen = append(seen, e) }

	dbtest.NewTuple(t, []any{"field1", field2}, []any{value1, 2}, []string{"integer", "integer"}, "=").Traverse(collect)
	if len(seen) != 4 || seen[0] != field2 || seen[2] != value1 {
		t.Fatalf("single tuple visited %v", seen)
	}

	seen = nil
	dbtest.NewTuple(t, []any{"field1", field2}, []any{[]any{1, 2}, []any{3, value1}}, []string{"integer", "integer"}, "IN").Traverse(collect)
	if len(seen) != 4 || seen[0] != field2 || seen[2] != value1 {
		t.Fatalf("multi tuple visited %v", seen)
	}
}

// Either side may be a single expression: a subquery selecting the tuple,
// or SQL naming the fields together.
//
// Ports: Database/Expression/TupleComparisonTest::testValueAsSingleExpression, Database/Expression/TupleComparisonTest::testFieldAsSingleExpression
func TestTupleComparisonSingleExpression(t *testing.T) {
	value := database.NewQueryExpression("SELECT 1, 1", nil, "")
	if sql, _ := dbtest.SQLOf(t, dbtest.NewTuple(t, []string{"field1", "field2"}, value, nil, "")); sql != "(field1, field2) = (SELECT 1, 1)" {
		t.Fatalf("SQL = %q", sql)
	}
	if sql, _ := dbtest.SQLOf(t, dbtest.NewTuple(t, database.NewQueryExpression("a, b", nil, ""), []int{1, 1}, nil, "")); sql != "(a, b) = (:tuple0, :tuple1)" {
		t.Fatalf("SQL = %q", sql)
	}
}

// A value of the wrong shape for the operator would compile to SQL that
// compares the wrong things, so it is refused when the comparison is built.
//
// Ports: Database/Expression/TupleComparisonTest::testMultiTupleComparisonRequiresMultiTupleValue, Database/Expression/TupleComparisonTest::testSingleTupleComparisonRequiresSingleTupleValue
func TestTupleComparisonValueShape(t *testing.T) {
	_, err := database.NewTupleComparison([]string{"field1", "field2"}, []int{1, 1}, []string{"integer", "integer"}, "IN")
	if !errors.Is(err, database.ErrInvalidExpression) || err.Error() != "invalid expression: multi-tuple comparisons require a multi-tuple value, single-tuple given" {
		t.Fatalf("IN with one tuple: err = %v", err)
	}
	_, err = database.NewTupleComparison([]string{"field1", "field2"}, [][]int{{1, 1}, {2, 2}}, []string{"integer", "integer"}, "=")
	if !errors.Is(err, database.ErrInvalidExpression) || err.Error() != "invalid expression: single-tuple comparisons require a single-tuple value, multi-tuple given" {
		t.Fatalf("= with many tuples: err = %v", err)
	}
	// An empty list is no multi-tuple value either (PHP: current([]) is
	// false); accepting it wrote "(a, b) IN ()", which every database
	// rejects as a syntax error (review 200).
	_, err = database.NewTupleComparison([]string{"field1", "field2"}, []any{}, nil, "IN")
	if !errors.Is(err, database.ErrInvalidExpression) || err.Error() != "invalid expression: multi-tuple comparisons require a multi-tuple value, single-tuple given" {
		t.Fatalf("IN with an empty list: err = %v", err)
	}
	if _, err := database.NewTupleComparison([]string{"a"}, 1, nil, "="); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("scalar value: err = %v", err)
	}
	if _, err := database.NewTupleComparison(42, []int{1}, nil, "="); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("int field: err = %v", err)
	}
	if _, err := database.NewTupleComparison([]any{"a", 1}, []int{1, 2}, nil, "="); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("int in the field list: err = %v", err)
	}
	if _, err := database.NewTupleComparison([]string{"a", "b"}, []any{[]int{1, 2}, 3}, nil, "IN"); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("a scalar among tuples: err = %v", err)
	}
}

// A clone must not share the expressions it holds, so changing a copied
// query leaves the original's conditions alone.
func TestTupleComparisonClone(t *testing.T) {
	inner := database.NewQueryExpression(map[string]any{"a": 1}, nil, "")
	e := dbtest.NewTuple(t, []any{"x", inner}, [][]any{{1, inner}}, nil, "IN")
	c := e.Clone().(*database.TupleComparison)
	inner.Add("b = 2", nil)
	fields := c.Field().([]any)
	if fields[1] == inner || c.Value().([]any)[0].([]any)[1] == inner {
		t.Fatal("clone shares an expression")
	}
	if sql, _ := dbtest.SQLOf(t, c); sql != "(x, a = :c0) IN ((:tuple1,a = :c2))" {
		t.Fatalf("clone SQL = %q", sql)
	}
}

// Row values must run as compiled on every database: equality, IN over
// tuples and a subquery selecting the tuple.
func TestTupleComparisonOnDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE tuple_pairs (id INTEGER, author_id INTEGER)"); err != nil {
			t.Fatal(err)
		}
		for _, row := range [][2]int{{1, 1}, {2, 3}, {3, 1}, {4, 2}} {
			if _, err := c.Execute(ctx, "INSERT INTO tuple_pairs (id, author_id) VALUES (?, ?)", row[0], row[1]); err != nil {
				t.Fatal(err)
			}
		}
		fields := []string{"id", "author_id"}
		types := []string{"integer", "integer"}
		cases := []struct {
			e    *database.TupleComparison
			want []int
		}{
			{dbtest.NewTuple(t, fields, []int{2, 3}, types, "="), []int{2}},
			{dbtest.NewTuple(t, fields, [][]int{{1, 1}, {3, 1}, {4, 9}}, types, "IN"), []int{1, 3}},
			{dbtest.NewTuple(t, fields, [][]int{{1, 1}, {3, 1}}, types, "NOT IN"), []int{2, 4}},
			{dbtest.NewTuple(t, fields, database.NewQueryExpression("SELECT p.id, p.author_id FROM tuple_pairs p WHERE p.author_id = 1", nil, ""), nil, "IN"), []int{1, 3}},
		}
		for _, tc := range cases {
			var b database.ValueBinder
			where, err := tc.e.SQL(&b)
			if err != nil {
				t.Fatal(err)
			}
			query, args, err := b.Positional("SELECT id FROM tuple_pairs WHERE "+where+" ORDER BY id", c.Driver())
			if err != nil {
				t.Fatal(err)
			}
			got := queryInts(t, c, query, args...)
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s: %s: rows %v, want %v", kind, where, got, tc.want)
			}
		}
	})
}

func queryInts(t *testing.T, c *database.Connection, query string, args ...any) []int {
	t.Helper()
	rows, err := c.Query(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []int
	for rows.Next() {
		var n int
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		got = append(got, n)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return got
}
