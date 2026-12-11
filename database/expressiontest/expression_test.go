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

// The identifier quoter and the ORM rename the identifiers of a tree in
// place, so an identifier must be readable and replaceable.
//
// Ports: Database/Expression/IdentifierExpressionTest::testGetAndSet, Database/Expression/IdentifierExpressionTest::testSQL
func TestIdentifierExpression(t *testing.T) {
	e := database.NewIdentifierExpression("foo")
	if e.Identifier() != "foo" {
		t.Fatalf("Identifier() = %q", e.Identifier())
	}
	if sql, _ := dbtest.SQLOf(t, e); sql != "foo" {
		t.Fatalf("SQL = %q", sql)
	}
	e.SetIdentifier("bar")
	if e.Identifier() != "bar" {
		t.Fatalf("after SetIdentifier, Identifier() = %q", e.Identifier())
	}
}

// A collation is written into the SQL unquoted, so anything but a simple
// name must be refused: otherwise it is a way to inject SQL.
//
// Ports: Database/Expression/IdentifierExpressionTest::testCollation, Database/Expression/IdentifierExpressionTest::testCollationRejectNonSimpleCollation, Database/Expression/StringExpressionTest::testCollationRejectNonSimpleCollation
func TestExpressionCollation(t *testing.T) {
	e := database.NewIdentifierExpression("test")
	if err := e.SetCollation("utf8_general_ci"); err != nil {
		t.Fatal(err)
	}
	if sql, _ := dbtest.SQLOf(t, e); sql != "test COLLATE utf8_general_ci" {
		t.Fatalf("SQL = %q", sql)
	}
	for _, collation := range []string{"spaces are not simple", "\ttabs", "\nnewline", "\rcarriagereturn", "dash-es", "abc\n"} {
		if err := database.NewIdentifierExpression("1=1").SetCollation(collation); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("IdentifierExpression collation %q: err = %v", collation, err)
		}
		if _, err := database.NewStringExpression("testString", collation); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("StringExpression collation %q: err = %v", collation, err)
		}
	}
}

// A string compared under a collation is still a bound value, typed as a
// string, never written into the SQL.
//
// Ports: Database/Expression/StringExpressionTest::testCollation
func TestStringExpressionCollation(t *testing.T) {
	e, err := database.NewStringExpression("testString", "utf8_general_ci")
	if err != nil {
		t.Fatal(err)
	}
	sql, b := dbtest.SQLOf(t, e)
	if sql != ":c0 COLLATE utf8_general_ci" {
		t.Fatalf("SQL = %q", sql)
	}
	want := []database.Binding{{Param: ":c0", Value: "testString", Type: "string", Placeholder: "c0"}}
	if got := b.Bindings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Bindings() = %#v", got)
	}
}

// BETWEEN binds both bounds, in order, with the type given, and accepts an
// identifier as its field.
//
// Ports: Database/Expression/BetweenExpressionTest::testBetween, Database/Expression/BetweenExpressionTest::testNotBetween, Database/Expression/BetweenExpressionTest::testBetweenWithIdentifierField, Database/Expression/BetweenExpressionTest::testNotBetweenWithIdentifierField, Database/Expression/BetweenExpressionTest::testBetweenWithType
func TestBetweenExpression(t *testing.T) {
	cases := []struct {
		e    *database.BetweenExpression
		want string
	}{
		{database.NewBetweenExpression("age", 18, 65, "", false), "age BETWEEN :c0 AND :c1"},
		{database.NewBetweenExpression("age", 18, 65, "", true), "age NOT BETWEEN :c0 AND :c1"},
		{database.NewBetweenExpression(database.NewIdentifierExpression("Users.age"), 18, 65, "", false), "Users.age BETWEEN :c0 AND :c1"},
		{database.NewBetweenExpression(database.NewIdentifierExpression("Users.age"), 18, 65, "", true), "Users.age NOT BETWEEN :c0 AND :c1"},
	}
	for _, c := range cases {
		if sql, _ := dbtest.SQLOf(t, c.e); sql != c.want {
			t.Errorf("SQL = %q, want %q", sql, c.want)
		}
	}

	_, b := dbtest.SQLOf(t, database.NewBetweenExpression("score", 10, 100, "integer", false))
	want := []database.Binding{
		{Param: ":c0", Value: 10, Type: "integer", Placeholder: "c0"},
		{Param: ":c1", Value: 100, Type: "integer", Placeholder: "c1"},
	}
	if got := b.Bindings(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Bindings() = %#v", got)
	}

	// A bound that is an expression is written, not bound.
	sql, b := dbtest.SQLOf(t, database.NewBetweenExpression("a", database.NewIdentifierExpression("lo"), 5, "", false))
	if sql != "a BETWEEN lo AND :c0" || len(b.Bindings()) != 1 {
		t.Fatalf("SQL = %q, bindings %v", sql, b.Bindings())
	}
}

// A null-safe comparison is written with the operator it is given, and
// SetNot negates the whole comparison.
//
// Ports: Database/Expression/DistinctComparisonExpressionTest::testSqlWithIdentifierValue, Database/Expression/DistinctComparisonExpressionTest::testSqlWithNotFlag
func TestDistinctComparisonExpression(t *testing.T) {
	e := database.NewDistinctComparisonExpression(database.NewIdentifierExpression("field"), database.NewIdentifierExpression("other_field"), "", "IS DISTINCT FROM")
	if sql, _ := dbtest.SQLOf(t, e); sql != "field IS DISTINCT FROM other_field" {
		t.Fatalf("SQL = %q", sql)
	}
	e = database.NewDistinctComparisonExpression(database.NewIdentifierExpression("field"), "value", "", "IS DISTINCT FROM").SetNot(true)
	if sql, _ := dbtest.SQLOf(t, e); sql != "NOT (field IS DISTINCT FROM :c0)" {
		t.Fatalf("SQL = %q", sql)
	}
}

// How a comparison writes its value decides whether it is bound or read as
// SQL: an identifier is a column, another expression a parenthesised
// sub-expression, anything else a bound value. A list type writes each
// value as its own placeholder, and an empty list is an error rather than
// SQL that some servers refuse and others read as false.
func TestComparisonExpression(t *testing.T) {
	cases := []struct {
		e    database.Expression
		want string
	}{
		{database.NewComparisonExpression("field", database.NewIdentifierExpression("other_field"), "", ""), "field = other_field"},
		{database.NewComparisonExpression(database.NewIdentifierExpression("field"), database.NewIdentifierExpression("other_field"), "", ""), "field = other_field"},
		{database.NewComparisonExpression(database.NewIdentifierExpression("field"), "value", "", ""), "field = :c0"},
		{database.NewComparisonExpression("field", database.NewUnaryExpression("NOT", "x", database.Prefix), "", "<>"), "field <> (NOT (x))"},
		{database.NewComparisonExpression(database.NewUnaryExpression("-", "x", database.Prefix), 3, "integer", ">"), "(- (x)) > :c0"},
		{database.NewComparisonExpression("id", []int{1, 2}, "integer[]", "IN"), "id IN (:c0,:c1)"},
		{database.NewComparisonExpression("id", []any{1, database.NewIdentifierExpression("x"), 2}, "integer[]", "IN"), "id IN (x,:c0,:c1)"},
	}
	for _, c := range cases {
		if sql, _ := dbtest.SQLOf(t, c.e); sql != c.want {
			t.Errorf("SQL = %q, want %q", sql, c.want)
		}
	}

	var b database.ValueBinder
	if _, err := database.NewComparisonExpression("id", []int{}, "integer[]", "IN").SQL(&b); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("empty list: err = %v", err)
	}
	if _, err := database.NewComparisonExpression("id", 1, "integer[]", "IN").SQL(&b); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("scalar with a list type: err = %v", err)
	}
	if _, err := database.NewComparisonExpression(42, 1, "", "").SQL(&b); !errors.Is(err, database.ErrInvalidExpression) {
		t.Fatalf("field of type int: err = %v", err)
	}

	_, bb := dbtest.SQLOf(t, database.NewComparisonExpression("id", []int{4, 5}, "integer[]", "IN"))
	if got := bb.Bindings(); len(got) != 2 || got[0].Type != "integer" || got[1].Value != 5 {
		t.Fatalf("list bindings = %#v", got)
	}
}

// Traverse is how the identifier quoter and the ORM find every part of a
// tree, so it must reach expressions nested in fields, values and lists.
func TestExpressionTraverse(t *testing.T) {
	inner := database.NewIdentifierExpression("inner")
	field := database.NewUnaryExpression("NOT", inner, database.Prefix)
	item := database.NewIdentifierExpression("item")
	e := database.NewComparisonExpression(field, []any{1, item}, "integer[]", "IN")
	var seen []database.Expression
	e.Traverse(func(x database.Expression) { seen = append(seen, x) })
	want := []database.Expression{field, inner, item}
	if !reflect.DeepEqual(seen, want) {
		t.Fatalf("visited %v, want %v", seen, want)
	}

	seen = nil
	lo := database.NewIdentifierExpression("lo")
	database.NewBetweenExpression("a", lo, 1, "", false).Traverse(func(x database.Expression) { seen = append(seen, x) })
	if len(seen) != 1 || seen[0] != lo {
		t.Fatalf("BETWEEN visited %v", seen)
	}
}

// Compiled expressions must run: the named placeholders become each
// driver's positional ones and the rows come back filtered on every
// database.
func TestExpressionsOnDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE expr_nums (n INTEGER, label VARCHAR(10))"); err != nil {
			t.Fatal(err)
		}
		for i, label := range []string{"zero", "one", "two", "three", "four"} {
			if _, err := c.Execute(ctx, "INSERT INTO expr_nums (n, label) VALUES (?, ?)", i, label); err != nil {
				t.Fatal(err)
			}
		}
		where := []database.Expression{
			database.NewBetweenExpression("n", 1, 3, "integer", false),
			database.NewComparisonExpression("n", []int{1, 3, 4}, "integer[]", "IN"),
			database.NewComparisonExpression("label", "two", "string", "<>"),
			database.NewUnaryExpression("NOT", database.NewComparisonExpression("n", 4, "integer", "="), database.Prefix),
		}
		var b database.ValueBinder
		sql := "SELECT n FROM expr_nums WHERE "
		for i, e := range where {
			part, err := e.SQL(&b)
			if err != nil {
				t.Fatal(err)
			}
			if i > 0 {
				sql += " AND "
			}
			sql += part
		}
		query, args, err := b.Positional(sql+" ORDER BY n", c.Driver())
		if err != nil {
			t.Fatal(err)
		}
		rows, err := c.Query(ctx, query, args...)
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
		if !reflect.DeepEqual(got, []int{1, 3}) {
			t.Fatalf("%s: rows %v, want [1 3]", kind, got)
		}
	})
}
