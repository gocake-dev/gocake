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

func newExpr(conditions any) *database.QueryExpression {
	return database.NewQueryExpression(conditions, nil, "")
}

// The conjunction is the word written between the conditions; it is
// upper-cased and the whole list is parenthesised when there are several.
//
// Ports: Database/Expression/QueryExpressionTest::testConjunction, Database/Expression/QueryExpressionTest::testSqlWhenEmpty
func TestQueryExpressionConjunction(t *testing.T) {
	e := newExpr([]string{"1", "2"})
	if e.SetConjunction("+") != e || e.Conjunction() != "+" {
		t.Fatalf("Conjunction() = %q", e.Conjunction())
	}
	if sql, _ := dbtest.SQLOf(t, e); sql != "(1 + 2)" {
		t.Fatalf("SQL = %q", sql)
	}
	if newExpr([]any{"a = b"}).SetConjunction("or").Conjunction() != "OR" {
		t.Fatal("conjunction not upper-cased")
	}
	if sql, _ := dbtest.SQLOf(t, newExpr(nil)); sql != "" {
		t.Fatalf("empty SQL = %q", sql)
	}
}

// The operator is whatever follows the field in the key, so a dialect's
// own operators (PostgreSQL's @>, !~) and multi-word ones work without the
// framework knowing them; IS NOT with a value means !=.
//
// Ports: Database/Expression/QueryExpressionTest::testMultiWordOperators, Database/Expression/QueryExpressionTest::testSymbolOperators
func TestQueryExpressionOperators(t *testing.T) {
	cases := map[string]string{
		"FUNC(Users.first + Users.last) is not":      "FUNC(Users.first + Users.last) != :c0",
		"FUNC(Users.name + Users.id) NOT SIMILAR TO": "FUNC(Users.name + Users.id) NOT SIMILAR TO :c0",
		"Users.name =":  "Users.name = :c0",
		"Users.name !=": "Users.name != :c0",
		"Users.name <>": "Users.name <> :c0",
		"Users.name >=": "Users.name >= :c0",
		"Users.name <=": "Users.name <= :c0",
		"Users.name !~": "Users.name !~ :c0",
		"Users.name *":  "Users.name * :c0",
		"Users.name -":  "Users.name - :c0",
		`Users.name \`:  `Users.name \ :c0`,
		"Users.name @>": "Users.name @> :c0",
	}
	for key, want := range cases {
		if sql, _ := dbtest.SQLOf(t, newExpr(map[string]any{key: "pattern"})); sql != want {
			t.Errorf("%q: SQL = %q, want %q", key, sql, want)
		}
	}
}

// And and Or build a group to pass on, without adding it; an empty Or
// adds nothing, and an empty OR key is dropped rather than written "()".
//
// Ports: Database/Expression/QueryExpressionTest::testAndOrCalls, Database/Expression/QueryExpressionTest::testEmptyOr
func TestQueryExpressionAndOr(t *testing.T) {
	e := newExpr(nil)
	if e.And([]any{}, nil) == nil || e.Or([]any{}, nil) == nil || e.Count() != 0 {
		t.Fatal("And/Or must return a new expression and leave e alone")
	}
	or := e.Or([]any{}, nil).Or([]any{}, nil)
	if or.Count() != 0 || or.Conjunction() != "OR" {
		t.Fatalf("empty or: Count %d, conjunction %q", or.Count(), or.Conjunction())
	}
	if n := newExpr(map[string]any{"OR": []any{}}).Count(); n != 0 {
		t.Fatalf("OR => []: Count = %d", n)
	}
	built := e.Or(func(x, _ *database.QueryExpression) any { return x.Eq("a", 1).Eq("b", 2) }, nil)
	if sql, _ := dbtest.SQLOf(t, built); sql != "(a = :c0 OR b = :c1)" {
		t.Fatalf("Or with a function: SQL = %q", sql)
	}
}

// The types passed with conditions decide how each value is bound.
//
// Ports: Database/Expression/QueryExpressionTest::testSqlGenerationOneClause, Database/Expression/QueryExpressionTest::testSqlGenerationMultipleClauses
func TestQueryExpressionAddTypes(t *testing.T) {
	e := newExpr(nil).Add(map[string]any{"Users.username": "sally"}, map[string]string{"Users.username": "string"})
	sql, b := dbtest.SQLOf(t, e)
	if sql != "Users.username = :c0" || b.Bindings()[0].Type != "string" {
		t.Fatalf("SQL = %q, bindings %#v", sql, b.Bindings())
	}

	// A list of maps keeps the order a map cannot.
	e = newExpr(nil).Add([]any{
		map[string]any{"Users.username": "sally"},
		map[string]any{"Users.active": 1},
	}, map[string]string{"Users.username": "string", "Users.active": "boolean"})
	sql, b = dbtest.SQLOf(t, e)
	if sql != "(Users.username = :c0 AND Users.active = :c1)" {
		t.Fatalf("SQL = %q", sql)
	}
	if got := b.Bindings(); got[0].Type != "string" || got[1].Type != "boolean" {
		t.Fatalf("bindings %#v", got)
	}
}

// A copy must not share its parts: the ORM changes a query's conditions in
// place and a cloned query must not change with it.
//
// Ports: Database/Expression/QueryExpressionTest::testDeepCloning, Database/Expression/ComparisonExpressionTest::testClone
func TestQueryExpressionDeepCloning(t *testing.T) {
	e := newExpr(nil).Add(newExpr("1 + 1"), nil).IsNull("deleted").Like("title", "things%")
	dupe := e.Clone().(*database.QueryExpression)
	if dupe == e || !reflect.DeepEqual(dupe, e) {
		t.Fatal("clone must be equal and not the same")
	}
	var original []any
	e.IterateParts(func(part any, _ int) any { original = append(original, part); return part })
	dupe.IterateParts(func(part any, i int) any {
		if part == original[i] {
			t.Errorf("part %d is shared", i)
		}
		return part
	})

	c := database.NewComparisonExpression(newExpr("field1"), 1, "integer", "<")
	c2 := c.Clone().(*database.ComparisonExpression)
	if c.Field() == c2.Field() {
		t.Fatal("the cloned comparison shares its field")
	}
}

// Conditions in array form become expressions; SQL text does not.
//
// Ports: Database/Expression/QueryExpressionTest::testHasNestedExpression
func TestQueryExpressionHasNestedExpression(t *testing.T) {
	e := newExpr(nil)
	if e.HasNestedExpression() {
		t.Fatal("empty expression has a nested expression")
	}
	if !e.Add(map[string]any{"a": "b"}, nil).HasNestedExpression() {
		t.Fatal("a => b is a comparison")
	}
	e = newExpr(nil).Add("a = b", nil)
	if e.HasNestedExpression() {
		t.Fatal("SQL text is not an expression")
	}
	if !e.Add(newExpr("1 = 1"), nil).HasNestedExpression() {
		t.Fatal("added expression not seen")
	}
}

// Every builder looks the field's type up in the type map, so a value is
// bound as the column's type without the caller naming it.
//
// Ports: Database/Expression/QueryExpressionTest::testTypeMapUsage
func TestQueryExpressionTypeMapUsage(t *testing.T) {
	builders := map[string]func(*database.QueryExpression){
		"eq":                func(e *database.QueryExpression) { e.Eq("created", "foo") },
		"notEq":             func(e *database.QueryExpression) { e.NotEq("created", "foo") },
		"gt":                func(e *database.QueryExpression) { e.Gt("created", "foo") },
		"lt":                func(e *database.QueryExpression) { e.Lt("created", "foo") },
		"gte":               func(e *database.QueryExpression) { e.Gte("created", "foo") },
		"lte":               func(e *database.QueryExpression) { e.Lte("created", "foo") },
		"like":              func(e *database.QueryExpression) { e.Like("created", "foo") },
		"notLike":           func(e *database.QueryExpression) { e.NotLike("created", "foo") },
		"in":                func(e *database.QueryExpression) { e.In("created", "foo") },
		"notIn":             func(e *database.QueryExpression) { e.NotIn("created", "foo") },
		"inOrNull":          func(e *database.QueryExpression) { e.InOrNull("created", "foo") },
		"notInOrNull":       func(e *database.QueryExpression) { e.NotInOrNull("created", "foo") },
		"isDistinctFrom":    func(e *database.QueryExpression) { e.IsDistinctFrom("created", "foo") },
		"isNotDistinctFrom": func(e *database.QueryExpression) { e.IsNotDistinctFrom("created", "foo") },
	}
	for name, build := range builders {
		e := database.NewQueryExpression(nil, database.NewTypeMap(map[string]string{"created": "date"}), "")
		build(e)
		_, b := dbtest.SQLOf(t, e)
		if got := b.Bindings(); len(got) == 0 || got[0].Type != "date" {
			t.Errorf("%s: bindings %#v", name, got)
		}
	}
	// An explicit type wins over the map.
	e := database.NewQueryExpression(nil, database.NewTypeMap(map[string]string{"created": "date"}), "").Eq("created", "x", "string")
	if _, b := dbtest.SQLOf(t, e); b.Bindings()[0].Type != "string" {
		t.Fatalf("explicit type: %#v", b.Bindings())
	}
}

// The list and range builders, and their negations.
//
// Ports: Database/Expression/QueryExpressionTest::testInOrNull, Database/Expression/QueryExpressionTest::testNotInOrNull, Database/Expression/QueryExpressionTest::testBetween, Database/Expression/QueryExpressionTest::testNotBetween
func TestQueryExpressionListBuilders(t *testing.T) {
	cases := []struct {
		e    *database.QueryExpression
		want string
	}{
		{newExpr(nil).InOrNull("test", []string{"one", "two"}), "(test IN (:c0,:c1) OR (test) IS NULL)"},
		{newExpr(nil).NotInOrNull("test", []string{"one", "two"}), "(test NOT IN (:c0,:c1) OR (test) IS NULL)"},
		{newExpr(nil).Between("age", 18, 65), "age BETWEEN :c0 AND :c1"},
		{newExpr(nil).NotBetween("age", 18, 65), "age NOT BETWEEN :c0 AND :c1"},
	}
	for _, c := range cases {
		if sql, _ := dbtest.SQLOf(t, c.e); sql != c.want {
			t.Errorf("SQL = %q, want %q", sql, c.want)
		}
	}
}

// IS [NOT] DISTINCT FROM is the null-safe comparison: nil is a value to
// bind there, not a missing operator, from the builder and the array form.
//
// Ports: Database/Expression/QueryExpressionTest::testIsDistinctFrom, Database/Expression/QueryExpressionTest::testIsNotDistinctFrom, Database/Expression/QueryExpressionTest::testParseIsDistinctFrom, Database/Expression/QueryExpressionTest::testParseIsNotDistinctFrom
func TestQueryExpressionDistinctFrom(t *testing.T) {
	for _, value := range []any{"2021-01-01", nil} {
		cases := []struct {
			e    *database.QueryExpression
			want string
		}{
			{newExpr(nil).IsDistinctFrom("deleted_at", value), "deleted_at IS DISTINCT FROM :c0"},
			{newExpr(nil).IsNotDistinctFrom("deleted_at", value), "deleted_at IS NOT DISTINCT FROM :c0"},
			{newExpr(map[string]any{"deleted_at IS DISTINCT FROM": value}), "deleted_at IS DISTINCT FROM :c0"},
			{newExpr(map[string]any{"deleted_at IS NOT DISTINCT FROM": value}), "deleted_at IS NOT DISTINCT FROM :c0"},
		}
		for _, c := range cases {
			if sql, _ := dbtest.SQLOf(t, c.e); sql != c.want {
				t.Errorf("value %v: SQL = %q, want %q", value, sql, c.want)
			}
		}
	}
}

// A comparison with a QueryExpression value or field: the value is a
// parenthesised sub-expression, a field next to an identifier is not.
//
// Ports: Database/Expression/ComparisonExpressionTest::testIdentifiers, Database/Expression/DistinctComparisonExpressionTest::testSqlWithExpressionValue
func TestComparisonWithQueryExpression(t *testing.T) {
	cases := []struct {
		e    database.Expression
		want string
	}{
		{database.NewComparisonExpression("field", database.NewIdentifierExpression("other_field"), "", ""), "field = other_field"},
		{database.NewComparisonExpression(database.NewIdentifierExpression("field"), database.NewIdentifierExpression("other_field"), "", ""), "field = other_field"},
		{database.NewComparisonExpression(database.NewIdentifierExpression("field"), newExpr([]string{"other_field"}), "", ""), "field = (other_field)"},
		{database.NewComparisonExpression(database.NewIdentifierExpression("field"), "value", "", ""), "field = :c0"},
		{database.NewComparisonExpression(newExpr([]string{"field"}), database.NewIdentifierExpression("other_field"), "", ""), "field = other_field"},
		{database.NewDistinctComparisonExpression(database.NewIdentifierExpression("field"), newExpr(map[string]any{"other_field": "value"}), "", "IS DISTINCT FROM"), "field IS DISTINCT FROM (other_field = :c0)"},
	}
	for _, c := range cases {
		if sql, _ := dbtest.SQLOf(t, c.e); sql != c.want {
			t.Errorf("SQL = %q, want %q", sql, c.want)
		}
	}
}

// The array form: operator keys nest groups, NOT negates one, IS with nil
// is IS NULL, IN binds each item, a nil value without an operator and an
// item of an unknown kind are errors (CakePHP drops the latter, which
// would silently widen a filter).
func TestQueryExpressionArrayForm(t *testing.T) {
	e := newExpr(map[string]any{
		"a":          1,
		"or":         map[string]any{"b >": 2, "c IS": nil},
		"NOT":        []any{"d = e", map[string]any{"f IN": []int{1, 2}}},
		"g IS NOT":   nil,
		"h IS":       3,
		"xor":        []any{},
		"i NOT LIKE": "x%",
	})
	// Map keys are added in sorted order ("NOT" before "a").
	sql, b := dbtest.SQLOf(t, e)
	wantSorted := "(NOT ((d = e AND f IN (:c0,:c1))) AND a = :c2 AND (g) IS NOT NULL AND h = :c3 AND i NOT LIKE :c4 AND (b > :c5 OR (c) IS NULL))"
	if sql != wantSorted {
		t.Fatalf("SQL = %q\nwant  %q", sql, wantSorted)
	}
	if n := len(b.Bindings()); n != 6 {
		t.Fatalf("%d bindings", n)
	}

	// A type with [] makes "=" an IN.
	e = database.NewQueryExpression(map[string]any{"id": 5}, database.NewTypeMap(map[string]string{"id": "integer[]"}), "")
	if sql, _ := dbtest.SQLOf(t, e); sql != "id IN (:c0)" {
		t.Fatalf("list type: SQL = %q", sql)
	}

	var bb database.ValueBinder
	if _, err := newExpr(map[string]any{"title": nil}).SQL(&bb); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("nil without operator: err = %v", err)
	}
	if _, err := newExpr([]any{42}).SQL(&bb); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("int item: err = %v", err)
	}
	if _, err := newExpr(map[string]any{"or": map[string]any{"x": nil}}).SQL(&bb); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("nested nil: err = %v", err)
	}
	// Empty items in a list are skipped, as PHP's empty().
	if sql, _ := dbtest.SQLOf(t, newExpr([]any{"", "0", nil, []any{}, "a = b"})); sql != "a = b" {
		t.Fatalf("empty items: SQL = %q", sql)
	}
	// A function in a list builds a group with the parent's type map.
	e = database.NewQueryExpression([]any{
		func(x, _ *database.QueryExpression) any { return x.Eq("n", "1") },
	}, database.NewTypeMap(map[string]string{"n": "integer"}), "")
	if sql, b := dbtest.SQLOf(t, e); sql != "n = :c0" || b.Bindings()[0].Type != "integer" {
		t.Fatalf("function: SQL = %q, %#v", sql, b.Bindings())
	}
}

// IterateParts rewrites conditions in place and drops those mapped to nil.
func TestQueryExpressionIterateParts(t *testing.T) {
	e := newExpr([]string{"a = 1", "b = 2", "c = 3"})
	e.IterateParts(func(part any, i int) any {
		if i == 1 {
			return nil
		}
		return part.(string) + "0"
	})
	if sql, _ := dbtest.SQLOf(t, e); sql != "(a = 10 AND c = 30)" {
		t.Fatalf("SQL = %q", sql)
	}
}

// The conditions the array form and the builders write must run on every
// database once the placeholders are made positional.
func TestQueryExpressionOnDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE qe_nums (n INTEGER, label VARCHAR(10))"); err != nil {
			t.Fatal(err)
		}
		for i, label := range []string{"zero", "one", "two", "three", "four", ""} {
			var v any = label
			if label == "" {
				v = nil
			}
			if _, err := c.Execute(ctx, "INSERT INTO qe_nums (n, label) VALUES (?, ?)", i, v); err != nil {
				t.Fatal(err)
			}
		}
		types := database.NewTypeMap(map[string]string{"n": "integer", "label": "string"})
		e := database.NewQueryExpression(map[string]any{
			"OR": []any{
				map[string]any{"n IN": []int{1, 2, 3}, "label !=": "two"},
				map[string]any{"label IS": nil},
			},
		}, types, "")
		e.Not(map[string]any{"n": 3}, nil).Add(e.Or(nil, nil).Gte("n", 0).IsNull("n"), nil)
		var b database.ValueBinder
		where, err := e.SQL(&b)
		if err != nil {
			t.Fatal(err)
		}
		query, args, err := b.Positional("SELECT n FROM qe_nums WHERE "+where+" ORDER BY n", c.Driver())
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Query(ctx, query, args...)
		if err != nil {
			t.Fatalf("%s: %v\n%s", kind, err, query)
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
		if !reflect.DeepEqual(got, []int{1, 5}) {
			t.Fatalf("%s: rows %v, want [1 5]\n%s", kind, got, query)
		}
	})
}
