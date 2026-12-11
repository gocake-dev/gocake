package typetest

import (
	"errors"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

func countFunctions(e database.Expression) (n int, last bool) {
	e.Traverse(func(x database.Expression) {
		_, last = x.(*database.FunctionExpression)
		if last {
			n++
		}
	})
	return n, last
}

// A type can decide that its values are written as SQL (a function call)
// instead of being bound: a comparison on a field of that type compiles the
// type's expression, with the value bound inside it, and the expression is
// part of the tree that visitors walk.
//
// Ports: Database/ExpressionTypeCastingTest::testComparisonSimple, Database/ExpressionTypeCastingTest::testComparisonMultiple
func TestExpressionTypeCastingComparison(t *testing.T) {
	dbtest.MapExpressionTypes(t)

	simple := database.NewComparisonExpression("field", "the thing", "test", "=")
	var b database.ValueBinder
	sql, err := simple.SQL(&b)
	if err != nil {
		t.Fatal(err)
	}
	if sql != "field = (CONCAT(:param0, :param1))" {
		t.Errorf("SQL = %s", sql)
	}
	if v := dbtest.BoundValue(t, &b, ":param0"); v != "the thing" {
		t.Errorf(":param0 = %v", v)
	}
	if _, last := countFunctions(simple); !last {
		t.Error("the expression is not included in the tree")
	}

	multiple := database.NewComparisonExpression("field", []string{"2", "3"}, "test[]", "IN")
	b = database.ValueBinder{}
	sql, err = multiple.SQL(&b)
	if err != nil {
		t.Fatal(err)
	}
	if sql != "field IN (CONCAT(:param0, :param1),CONCAT(:param2, :param3))" {
		t.Errorf("SQL = %s", sql)
	}
	if v := dbtest.BoundValue(t, &b, ":param0"); v != "2" {
		t.Errorf(":param0 = %v", v)
	}
	if v := dbtest.BoundValue(t, &b, ":param2"); v != "3" {
		t.Errorf(":param2 = %v", v)
	}
	if _, last := countFunctions(multiple); !last {
		t.Error("the expressions are not included in the tree")
	}

	// A clone keeps the cast expression and does not cast it again.
	sql, err = multiple.Clone().SQL(&database.ValueBinder{})
	if err != nil || sql != "field IN (CONCAT(:param0, :param1),CONCAT(:param2, :param3))" {
		t.Errorf("clone SQL = %s, %v", sql, err)
	}
}

// Both bounds of a BETWEEN on such a type become its expression.
//
// Ports: Database/ExpressionTypeCastingTest::testBetween
func TestExpressionTypeCastingBetween(t *testing.T) {
	dbtest.MapExpressionTypes(t)
	between := database.NewBetweenExpression("field", "from", "to", "test", false)
	var b database.ValueBinder
	sql, err := between.SQL(&b)
	if err != nil {
		t.Fatal(err)
	}
	if sql != "field BETWEEN CONCAT(:param0, :param1) AND CONCAT(:param2, :param3)" {
		t.Errorf("SQL = %s", sql)
	}
	if v := dbtest.BoundValue(t, &b, ":param0"); v != "from" {
		t.Errorf(":param0 = %v", v)
	}
	if v := dbtest.BoundValue(t, &b, ":param2"); v != "to" {
		t.Errorf(":param2 = %v", v)
	}
	if n, _ := countFunctions(between); n != 2 {
		t.Errorf("%d expressions in the tree, want 2", n)
	}
}

// A function argument of such a type is written as the type's expression.
//
// Ports: Database/ExpressionTypeCastingTest::testFunctionExpression
func TestExpressionTypeCastingFunction(t *testing.T) {
	dbtest.MapExpressionTypes(t)
	function := database.NewFunctionExpression("DATE", []any{"2016-01"}, []string{"test"}, "")
	var b database.ValueBinder
	sql, err := function.SQL(&b)
	if err != nil {
		t.Fatal(err)
	}
	if sql != "DATE(CONCAT(:param0, :param1))" {
		t.Errorf("SQL = %s", sql)
	}
	if v := dbtest.BoundValue(t, &b, ":param0"); v != "2016-01" {
		t.Errorf(":param0 = %v", v)
	}
	if n, _ := countFunctions(function); n != 1 {
		t.Errorf("%d expressions in the tree, want 1", n)
	}
}

// Every part of a CASE (the simple case's value, the conditions, results
// and the ELSE result, NULL included) is cast to the type's expression; in
// a searched case the condition's field type comes from the When types.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testExpressionTypeCastingSimpleCase, Database/Expression/CaseStatementExpressionTest::testExpressionTypeCastingNullValues, Database/Expression/CaseStatementExpressionTest::testExpressionTypeCastingSearchedCase
func TestExpressionTypeCastingCase(t *testing.T) {
	dbtest.MapExpressionTypes(t)
	const simpleWant = "CASE CUSTOM(:param0) WHEN CUSTOM(:param1) THEN CUSTOM(:param2) ELSE CUSTOM(:param3) END"
	for _, tc := range []struct {
		name string
		expr *database.CaseStatementExpression
		want string
	}{
		{"simple", database.NewSimpleCaseStatementExpression(1, "custom").
			When(1, "custom").Then(2, "custom").Else(3, "custom"), simpleWant},
		{"null values", database.NewSimpleCaseStatementExpression(nil, "custom").
			When(1, "custom").Then(nil, "custom").Else(nil, "custom"), simpleWant},
		{"searched", database.NewCaseStatementExpression().
			When(map[string]any{"Table.column": true}, map[string]string{"Table.column": "custom"}).
			Then(1, "custom").Else(2, "custom"),
			"CASE WHEN Table.column = (CUSTOM(:param0)) THEN CUSTOM(:param1) ELSE CUSTOM(:param2) END"},
	} {
		sql, err := tc.expr.SQL(&database.ValueBinder{})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if sql != tc.want {
			t.Errorf("%s: SQL = %s", tc.name, sql)
		}
	}
}

// A type that refuses a value makes the SQL of the expression holding it
// fail, instead of writing something else.
func TestExpressionTypeCastingRefused(t *testing.T) {
	dbtest.MapExpressionTypes(t)
	for name, e := range map[string]database.Expression{
		"comparison": database.NewComparisonExpression("field", 5, "loweronly", "="),
		"list":       database.NewComparisonExpression("field", []any{"a", 5}, "loweronly[]", "IN"),
		"not a list": database.NewComparisonExpression("field", "a", "loweronly[]", "IN"),
		"between":    database.NewBetweenExpression("field", "a", 5, "loweronly", false),
		"function":   database.NewFunctionExpression("F", []any{5}, []string{"loweronly"}, ""),
		"case":       database.NewSimpleCaseStatementExpression("a", "loweronly").When(5, "loweronly").Then("b", "loweronly"),
		"case then":  database.NewSimpleCaseStatementExpression("a", "loweronly").When("a", "loweronly").Then(5, "loweronly"),
	} {
		if _, err := e.SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrTypeConversion) {
			t.Errorf("%s: err = %v, want ErrTypeConversion", name, err)
		}
	}
}

// Values bound with a type reach the driver as the type writes them (a
// time.Time bound as "datetime" is sent as its text), as CakePHP's
// statement casts each binding; untyped values are sent as they are.
func TestValueBinderPositionalConvertsTypes(t *testing.T) {
	when := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	var b database.ValueBinder
	b.Bind(":c0", when, "datetime")
	b.Bind(":c1", "7", "integer")
	b.Bind(":c2", 7, "")
	sql, args, err := b.Positional("SELECT :c0, :c1, :c2", nil)
	if err != nil {
		t.Fatal(err)
	}
	if sql != "SELECT ?, ?, ?" || len(args) != 3 || args[0] != "2024-01-02 03:04:05" || args[1] != int64(7) || args[2] != 7 {
		t.Fatalf("Positional = %q %#v", sql, args)
	}

	b.Bind(":c3", []int{1}, "integer")
	if _, _, err := b.Positional("SELECT :c3", nil); !errors.Is(err, database.ErrTypeConversion) {
		t.Fatalf("refused conversion: err = %v", err)
	}

	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		var b database.ValueBinder
		p := b.Placeholder("c")
		b.Bind(p, when, "datetime")
		got := dbtest.QueryOne(t, c, &b, "SELECT "+p)
		if got != "2024-01-02 03:04:05" {
			t.Errorf("%s: selected %q", kind, got)
		}
	})
}
