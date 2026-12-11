package expressiontest

import (
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

func TestReviewNilAndZeroExpressions(t *testing.T) {
	var nilQuery *database.QueryExpression
	for _, expr := range []database.Expression{
		database.NewQueryExpression(nil, nil, "").Add(nilQuery, nil),
		database.NewQueryExpression(nil, nil, "").Exists(nilQuery),
		database.NewUnaryExpression("NOT", nilQuery, database.Prefix),
		&database.TupleComparison{}, &database.WhenThenExpression{}, &database.QueryExpression{},
	} {
		if _, err := expr.SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("%T: %v", expr, err)
		}
	}
	tuple, err := database.NewTupleComparison([]string{"a"}, []any{1}, nil, "=")
	if err != nil {
		t.Fatal(err)
	}
	if err := tuple.SetValue(nilQuery); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value         any
		initial, next string
	}{{[]any{1}, "=", "IN"}, {[][]any{{1}}, "IN", "="}} {
		tuple, err := database.NewTupleComparison([]string{"a"}, tc.value, nil, tc.initial)
		if err != nil {
			t.Fatal(err)
		}
		tuple.SetOperator(tc.next)
		if _, err := tuple.SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
			t.Fatalf("shape change accepted: %v", err)
		}
	}
}

func TestReviewNullConditionCallbacksAndCaseErrors(t *testing.T) {
	var value *int
	for _, op := range []string{"IS", "IS NOT"} {
		expr := database.NewQueryExpression(map[string]any{"a " + op: value}, nil, "")
		sql, err := expr.SQL(&database.ValueBinder{})
		if err != nil || !strings.Contains(sql, op+" NULL") {
			t.Fatalf("typed NULL: %s %v", sql, err)
		}
	}
	for _, conditions := range []any{map[string]any{"a": value}, map[string]any{"a": func(int) bool { return true }}} {
		if _, err := database.NewQueryExpression(conditions, nil, "").SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
			t.Fatalf("bad condition: %v", err)
		}
	}
	bad := database.NewWhenThenExpression(nil).When([]any{}).Then(1)
	for _, clause := range []any{bad, func(*database.WhenThenExpression) *database.WhenThenExpression { return bad }} {
		if err := database.NewCaseStatementExpression().When(clause).Err(); !errors.Is(err, database.ErrInvalidExpression) {
			t.Fatalf("bad WHEN error lost: %v", err)
		}
	}
}

func TestReviewDistinctNegationAndAggregateChains(t *testing.T) {
	mysql, _ := database.NewDriver("Mysql", nil)
	expr := database.NewDistinctComparisonExpression("a", 1, "", "IS DISTINCT FROM").SetNot(true)
	got, err := database.Translate(mysql, expr).SQL(&database.ValueBinder{})
	if err != nil || got != "a <=> :c0" {
		t.Fatalf("double negation: %s %v", got, err)
	}
	fb := database.FunctionsBuilder{}
	agg := fb.Count("*").SetReturnType("integer").Filter(map[string]any{"n >": 0}, map[string]string{"n": "integer"})
	agg.Filter(func(fresh, parent *database.QueryExpression) any {
		if fresh.TypeMap().Type("n") != "" {
			t.Error("filter callback inherited type map")
		}
		return fresh.Eq("n", 1)
	}, nil)
	str := database.NewStringAggExpression([]any{database.Literal("a"), ","}, nil, nil).
		SetName("STRING_AGG").SetReturnType("string").Filter(nil, nil).Over("").SetAggregateOrderBy("a")
	if str.ReturnType() != "string" || agg.ReturnType() != "integer" {
		t.Fatal("chain lost concrete type")
	}
	ordered := database.NewOrderByExpression(map[string]any{"a": "ASC"}).Add(map[string]any{"b": "DESC"}).Add(map[string]any{"a": "DESC"})
	if sql, err := ordered.SQL(&database.ValueBinder{}); err != nil || sql != "ORDER BY a DESC, b DESC" {
		t.Fatalf("order replacement: %s %v", sql, err)
	}
}

func TestReviewBinderPreservesExplicitAndPositionalValues(t *testing.T) {
	b := &database.ValueBinder{}
	b.Bind(":c0", "explicit", "")
	generated := b.Placeholder("c")
	if generated == ":c0" {
		t.Fatal("generated placeholder collides")
	}
	b.Bind("?", 1, "")
	b.Bind("?", 2, "")
	_, args, err := b.Positional("SELECT ?, ?, :c0", nil)
	if err != nil || len(args) != 3 || args[0] != 1 || args[1] != 2 || args[2] != "explicit" {
		t.Fatalf("bindings: %#v %v", args, err)
	}
}
