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

// A function name is written into the SQL unquoted, so anything but a plain
// word is refused: a name must not be able to carry a condition.
//
// Ports: Database/Expression/FunctionExpressionTest::testInvalidName
func TestFunctionExpressionInvalidName(t *testing.T) {
	f := database.NewFunctionExpression("OR 1 = 1", []any{1}, nil, "")
	if !errors.Is(f.Err(), database.ErrInvalidExpression) {
		t.Fatalf("Err = %v", f.Err())
	}
	if _, err := f.SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("SQL err = %v", err)
	}
	g := database.NewFunctionExpression("NOW", nil, nil, "")
	if g.SetName("x) OR (1"); !errors.Is(g.Err(), database.ErrInvalidExpression) {
		t.Fatalf("SetName: Err = %v", g.Err())
	}
	if h := database.NewFunctionExpression("NOW", nil, nil, "").SetName(""); h.Err() != nil {
		t.Fatalf(`SetName(""): Err = %v`, h.Err())
	}
}

// Function arguments are values by default and are bound, so user input
// passed to a function cannot change the SQL; a call without arguments
// still has its parentheses.
//
// Ports: Database/Expression/FunctionExpressionTest::testArityZero, Database/Expression/FunctionExpressionTest::testArityMultiplePlainValues
func TestFunctionExpressionArity(t *testing.T) {
	if sql, _ := dbtest.SQLOf(t, database.NewFunctionExpression("MyFunction", nil, nil, "")); sql != "MyFunction()" {
		t.Fatalf("no arguments: %q", sql)
	}
	sql, b := dbtest.SQLOf(t, database.NewFunctionExpression("MyFunction", []any{"foo", "bar"}, []string{"string"}, ""))
	if sql != "MyFunction(:param0, :param1)" {
		t.Fatalf("two values: %q", sql)
	}
	want := []database.Binding{
		{Param: ":param0", Value: "foo", Type: "string", Placeholder: "param0"},
		{Param: ":param1", Value: "bar", Type: "", Placeholder: "param1"},
	}
	if got := b.Bindings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("bindings = %#v", got)
	}
	sql, b = dbtest.SQLOf(t, database.NewFunctionExpression("MyFunction", []any{"bar"}, nil, ""))
	if sql != "MyFunction(:param0)" || b.Bindings()[0].Value != "bar" {
		t.Fatalf("one value: %q %#v", sql, b.Bindings())
	}
}

// Literal arguments are how a function is applied to a column or given a
// keyword or a number; they are written as they are, between bound values.
//
// Ports: Database/Expression/FunctionExpressionTest::testLiteralParams, Database/Expression/FunctionExpressionTest::testNumericLiteral
func TestFunctionExpressionLiterals(t *testing.T) {
	sql, b := dbtest.SQLOf(t, database.NewFunctionExpression("MyFunction", []any{database.Literal("foo"), "bar"}, nil, ""))
	if sql != "MyFunction(foo, :param0)" || len(b.Bindings()) != 1 {
		t.Fatalf("%q %#v", sql, b.Bindings())
	}
	sql, _ = dbtest.SQLOf(t, database.NewFunctionExpression("MyFunction", []any{database.Literal("a_field"), database.Literal("32")}, nil, ""))
	if sql != "MyFunction(a_field, 32)" {
		t.Fatalf("numeric literal: %q", sql)
	}
}

// Functions nest (COALESCE(SUM(x), 0)) and take conditions as arguments; a
// single condition is not wrapped in a second pair of parentheses.
//
// Ports: Database/Expression/FunctionExpressionTest::testFunctionNesting, Database/Expression/FunctionExpressionTest::testFunctionNestingQueryExpression
func TestFunctionExpressionNesting(t *testing.T) {
	f := database.NewFunctionExpression("MyFunction", []any{"foo", "bar"}, nil, "")
	g := database.NewFunctionExpression("Wrapper", []any{database.Literal("bar"), f}, nil, "")
	if sql, _ := dbtest.SQLOf(t, g); sql != "Wrapper(bar, MyFunction(:param0, :param1))" {
		t.Fatalf("nested function: %q", sql)
	}
	q := database.NewQueryExpression("a", nil, "")
	if sql, _ := dbtest.SQLOf(t, database.NewFunctionExpression("MyFunction", []any{q}, nil, "")); sql != "MyFunction(a)" {
		t.Fatalf("query expression: %q", sql)
	}
	id := database.NewIdentifierExpression("Articles.title")
	if sql, _ := dbtest.SQLOf(t, database.NewFunctionExpression("UPPER", []any{id}, nil, "")); sql != "UPPER(Articles.title)" {
		t.Fatalf("identifier: %q", sql)
	}
}

// The return type is what the result is read back as (COUNT is an
// integer, AVG a float), so it can be read and changed.
//
// Ports: Database/Expression/FunctionExpressionTest::testGetSetReturnType
func TestFunctionExpressionReturnType(t *testing.T) {
	f := database.NewFunctionExpression("MyFunction", nil, nil, "")
	if f.ReturnType() != "string" {
		t.Fatalf("default return type %q", f.ReturnType())
	}
	if f.SetReturnType("foo").ReturnType() != "foo" {
		t.Fatalf("return type %q", f.ReturnType())
	}
}

// The drivers rewrite functions for their dialect by renaming them and
// adding arguments before and after (EXTRACT(DAY FROM x)), so the name, the
// separator and both ends of the argument list can be changed; a copy must
// not share its arguments with the original.
func TestFunctionExpressionRewriteAndClone(t *testing.T) {
	f := database.NewFunctionExpression("EXTRACT", []any{database.Literal("created")}, nil, "integer")
	f.SetConjunction(" from").Prepend([]any{database.Literal("DAY"), database.Literal("x")}, nil)
	if sql, _ := dbtest.SQLOf(t, f); sql != "EXTRACT(DAY FROM x FROM created)" {
		t.Fatalf("prepend: %q", sql)
	}
	if f.Count() != 4 || f.Conjunction() != " FROM" || f.Name() != "EXTRACT" {
		t.Fatalf("count %d conjunction %q name %q", f.Count(), f.Conjunction(), f.Name())
	}

	inner := database.NewQueryExpression(map[string]any{"a": 1}, nil, "")
	g := database.NewFunctionExpression("F", []any{inner, 2}, nil, "")
	var visited []database.Expression
	g.Traverse(func(e database.Expression) { visited = append(visited, e) })
	if len(visited) != 2 || visited[0] != inner {
		t.Fatalf("traverse visited %#v", visited)
	}
	c := g.Clone().(*database.FunctionExpression)
	c.Add([]any{database.Literal("b")}, nil)
	var copied []database.Expression
	c.Traverse(func(e database.Expression) { copied = append(copied, e) })
	copied[0].(*database.QueryExpression).Eq("z", 3)
	if sql, _ := dbtest.SQLOf(t, g); sql != "F(a = :c0, :param1)" {
		t.Fatalf("original after changing the copy: %q", sql)
	}
	if sql, _ := dbtest.SQLOf(t, c); sql != "F((a = :c0 AND z = :c1), :param2, b)" {
		t.Fatalf("copy: %q", sql)
	}
}

// Compiled function calls must run on every database, with their values
// bound through each driver's placeholders.
func TestFunctionExpressionOnDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE fn_nums (n INTEGER, label VARCHAR(10))"); err != nil {
			t.Fatal(err)
		}
		for i, label := range []any{"a", nil, "c"} {
			if _, err := c.Execute(ctx, "INSERT INTO fn_nums (n, label) VALUES (?, ?)", i-1, label); err != nil {
				t.Fatal(err)
			}
		}
		label := database.NewFunctionExpression("COALESCE", []any{database.Literal("label"), "none"}, []string{"", "string"}, "")
		abs := database.NewFunctionExpression("ABS", []any{database.NewIdentifierExpression("n")}, nil, "integer")
		var b database.ValueBinder
		labelSQL, err := label.SQL(&b)
		if err != nil {
			t.Fatal(err)
		}
		absSQL, err := abs.SQL(&b)
		if err != nil {
			t.Fatal(err)
		}
		query, args, err := b.Positional("SELECT "+labelSQL+", "+absSQL+" FROM fn_nums ORDER BY n", c.Driver())
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Query(ctx, query, args...)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var got []string
		for rows.Next() {
			var l string
			var n int
			if err := rows.Scan(&l, &n); err != nil {
				t.Fatal(err)
			}
			got = append(got, l, string(rune('0'+n)))
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if want := []string{"a", "1", "none", "0", "c", "1"}; !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: rows %v, want %v", kind, got, want)
		}
	})
}
