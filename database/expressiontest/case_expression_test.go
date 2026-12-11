package expressiontest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// checkCaseErr checks that e's SQL fails with ErrInvalidExpression saying
// message.
func checkCaseErr(t *testing.T, e database.Expression, message string) {
	t.Helper()
	_, err := e.SQL(&database.ValueBinder{})
	if !errors.Is(err, database.ErrInvalidExpression) || !strings.Contains(err.Error(), message) {
		t.Fatalf("SQL err = %v, want %q", err, message)
	}
}

// textObject is a value that prints itself (PHP's Stringable).
type textObject struct{}

func (textObject) String() string { return "text" }

// plainObject is a value with no type of its own (PHP's stdClass).
type plainObject struct{ N int }

var injection = "1 THEN 1 END; DELETE * FROM foo; --"

// The result type of a case lets the ORM convert the selected column: it
// is the one type every typed result shares, else "string".
//
// Ports: Database/Expression/CaseStatementExpressionTest::testGetReturnType, Database/Expression/CaseStatementExpressionTest::testSetReturnType
func TestCaseStatementReturnType(t *testing.T) {
	searched := func() *database.CaseStatementExpression { return database.NewCaseStatementExpression() }
	a := map[string]any{"Table.column_a": true}
	b := map[string]any{"Table.column_b": true}
	typeMap := database.NewTypeMap(map[string]string{
		"Table.column_a": "boolean", "Table.column_b": "boolean", "Table.column_c": "boolean",
	})
	cases := []struct {
		e    *database.CaseStatementExpression
		want string
	}{
		{searched().When(a).Then(1, "integer").When(b).Then(2, "integer").Else(3, "integer"), "integer"},
		{searched().When(a).Then(1).When(b).Then(2, "integer").Else(3, "integer"), "integer"},
		{searched().When(a).Then(1).When(b).Then(2).Else(3, "integer"), "integer"},
		{searched().When(a).Then(1, "integer").When(b).Then(2, "integer").Else(3), "integer"},
		{searched().When(a).Then(1).When(b).Then(2).Else(3), "integer"},
		{searched().SetTypeMap(typeMap).
			When(a).Then(database.NewIdentifierExpression("Table.column_a")).
			When(b).Then(database.NewIdentifierExpression("Table.column_b")).
			Else(database.NewIdentifierExpression("Table.column_c")), "boolean"},
		{searched().When(a).Then(1, "custom").When(b).Then(2, "custom").Else(3, "custom"), "custom"},
		{searched().When(a).Then(1, "integer").When(b).Then(2, "integer").Else(3, "integer").SetReturnType("string"), "string"},
		{searched().When(a).Then(true).When(b).Then(1).Else(nil), "string"},
	}
	for i, c := range cases {
		if c.e.Err() != nil {
			t.Fatalf("%d: %v", i, c.e.Err())
		}
		if got := c.e.ReturnType(); got != c.want {
			t.Errorf("%d: ReturnType = %q, want %q", i, got, c.want)
		}
	}
	e := searched().Else("1")
	if e.ReturnType() != "string" {
		t.Fatalf("ReturnType = %q", e.ReturnType())
	}
	if e.SetReturnType("float"); e.ReturnType() != "float" {
		t.Fatalf("after SetReturnType: %q", e.ReturnType())
	}
}

// A value bound without a type gets one from its Go type, so the driver
// converts it; Expressions are not bound, and results that are columns or
// typed functions take the column's or the function's type.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testInferValueType, Database/Expression/CaseStatementExpressionTest::testInferWhenType, Database/Expression/CaseStatementExpressionTest::testInferResultType, Database/Expression/CaseStatementExpressionTest::testInferElseType
func TestCaseStatementInferTypes(t *testing.T) {
	typeMap := func() *database.TypeMap { return database.NewTypeMap(map[string]string{"Table.column": "boolean"}) }
	sum := func() database.Expression {
		return database.NewFunctionExpression("SUM", []any{database.Literal("Table.column")}, nil, "integer")
	}
	common := []dbtest.Bound{
		{Value: "1", Typ: "string"}, {Value: 1, Typ: "integer"}, {Value: 1.0, Typ: "float"}, {Value: true, Typ: "boolean"}, {Value: time.Now(), Typ: "datetime"},
		{Value: textObject{}, Typ: "string"}, {Value: plainObject{}, Typ: ""},
	}
	with := func(extra ...dbtest.Bound) []dbtest.Bound {
		return append(append([]dbtest.Bound{}, common...), extra...)
	}

	if database.NewCaseStatementExpression().ValueType() != "" {
		t.Fatal("a searched case has a value type")
	}
	values := with(dbtest.Bound{Value: database.NewIdentifierExpression("Table.column"), Typ: ""}, dbtest.Bound{Value: sum(), Typ: ""}, dbtest.Bound{Value: nil, Typ: ""})
	for _, v := range values {
		e := database.NewSimpleCaseStatementExpression(v.Value, "").SetTypeMap(typeMap()).When(1).Then(2)
		if e.ValueType() != v.Typ {
			t.Errorf("value %#v: ValueType = %q, want %q", v.Value, e.ValueType(), v.Typ)
		}
	}

	whens := with(dbtest.Bound{Value: database.NewIdentifierExpression("Table.column"), Typ: ""}, dbtest.Bound{Value: sum(), Typ: ""},
		dbtest.Bound{Value: map[string]any{"Table.column": true}, Typ: ""})
	for _, v := range whens {
		e := database.NewCaseStatementExpression().SetTypeMap(typeMap())
		e.When(database.NewWhenThenExpression(e.TypeMap()))
		clause := e.WhenClauses()[0]
		if clause.WhenType() != "" {
			t.Fatal("a new clause has a when type")
		}
		clause.When(v.Value).Then(1)
		if clause.Err() != nil || clause.WhenType() != v.Typ {
			t.Errorf("when %#v: WhenType = %q (%v), want %q", v.Value, clause.WhenType(), clause.Err(), v.Typ)
		}
	}

	results := with(dbtest.Bound{Value: database.NewIdentifierExpression("Table.column"), Typ: "boolean"}, dbtest.Bound{Value: sum(), Typ: "integer"}, dbtest.Bound{Value: nil, Typ: ""})
	for _, v := range results {
		e := database.NewCaseStatementExpression().SetTypeMap(typeMap()).
			When(func(w *database.WhenThenExpression) *database.WhenThenExpression { return w })
		clause := e.WhenClauses()[0]
		if clause.ResultType() != "" {
			t.Fatal("a new clause has a result type")
		}
		clause.When(map[string]any{"Table.column": true}).Then(v.Value)
		if clause.ResultType() != v.Typ {
			t.Errorf("then %#v: ResultType = %q, want %q", v.Value, clause.ResultType(), v.Typ)
		}

		el := database.NewCaseStatementExpression().SetTypeMap(typeMap())
		if el.ElseType() != "" {
			t.Fatal("a new case has an else type")
		}
		if el.Else(v.Value); el.ElseType() != v.Typ {
			t.Errorf("else %#v: ElseType = %q, want %q", v.Value, el.ElseType(), v.Typ)
		}
	}
}

// Conditions in a clause take their fields' types from the case's type
// map, or from types given for that clause alone: one clause's types must
// not leak into the next clause or into the caller's type map.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testWhenArrayValueInheritTypeMap, Database/Expression/CaseStatementExpressionTest::testWhenArrayValueWithExplicitTypes, Database/Expression/CaseStatementExpressionTest::testWhenCallableArrayValueInheritTypeMap, Database/Expression/CaseStatementExpressionTest::testWhenCallableArrayValueWithExplicitTypes, Database/Expression/CaseStatementExpressionTest::testInternalTypeMapChangesAreNonPersistent
func TestCaseStatementWhenTypeMap(t *testing.T) {
	newTypeMap := func() *database.TypeMap {
		return database.NewTypeMap(map[string]string{"Table.column_a": "boolean", "Table.column_b": "string"})
	}
	const want = "CASE WHEN Table.column_a = :c0 THEN :c1 WHEN Table.column_b = :c2 THEN :c3 ELSE :c4 END"
	check := func(e *database.CaseStatementExpression, first dbtest.Bound) {
		t.Helper()
		sql, b := dbtest.SQLOf(t, e)
		if sql != want {
			t.Fatalf("SQL = %s", sql)
		}
		dbtest.CheckBindings(t, b, first, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: "foo", Typ: "string"}, dbtest.Bound{Value: 2, Typ: "integer"}, dbtest.Bound{Value: 3, Typ: "integer"})
	}
	check(database.NewCaseStatementExpression().SetTypeMap(newTypeMap()).
		When(map[string]any{"Table.column_a": true}).Then(1).
		When(map[string]any{"Table.column_b": "foo"}).Then(2).Else(3), dbtest.Bound{Value: true, Typ: "boolean"})
	check(database.NewCaseStatementExpression().SetTypeMap(newTypeMap()).
		When(map[string]any{"Table.column_a": 123}, map[string]string{"Table.column_a": "integer"}).Then(1).
		When(map[string]any{"Table.column_b": "foo"}).Then(2).Else(3), dbtest.Bound{Value: 123, Typ: "integer"})
	check(database.NewCaseStatementExpression().SetTypeMap(newTypeMap()).
		When(func(w *database.WhenThenExpression) *database.WhenThenExpression {
			return w.When(map[string]any{"Table.column_a": true}).Then(1)
		}).
		When(func(w *database.WhenThenExpression) *database.WhenThenExpression {
			return w.When(map[string]any{"Table.column_b": "foo"}).Then(2)
		}).Else(3), dbtest.Bound{Value: true, Typ: "boolean"})
	check(database.NewCaseStatementExpression().SetTypeMap(newTypeMap()).
		When(func(w *database.WhenThenExpression) *database.WhenThenExpression {
			return w.When(map[string]any{"Table.column_a": 123}, map[string]string{"Table.column_a": "integer"}).Then(1)
		}).
		When(func(w *database.WhenThenExpression) *database.WhenThenExpression {
			return w.When(map[string]any{"Table.column_b": "foo"}).Then(2)
		}).Else(3), dbtest.Bound{Value: 123, Typ: "integer"})

	typeMap := database.NewTypeMap(map[string]string{"Table.column": "integer"})
	e := database.NewCaseStatementExpression().SetTypeMap(typeMap).
		When(map[string]any{"Table.column": 123}).Then(1).
		When(map[string]any{"Table.column": "foo"}, map[string]string{"Table.column": "string"}).Then("bar").
		When(map[string]any{"Table.column": 456}).Then(2)
	_, b := dbtest.SQLOf(t, e)
	dbtest.CheckBindings(t, b, dbtest.Bound{Value: 123, Typ: "integer"}, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: "foo", Typ: "string"},
		dbtest.Bound{Value: "bar", Typ: "string"}, dbtest.Bound{Value: 456, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: "integer"})
	if e.TypeMap() != typeMap || typeMap.Types() != nil || typeMap.Type("Table.column") != "integer" {
		t.Fatalf("the type map changed: %v", typeMap.ToMap())
	}
}

// Conditions take a map of field types and a single value takes one type
// name; the wrong kind is refused rather than ignored, and an empty set of
// conditions is refused rather than matching everything.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testWhenArrayValueRequiresArrayTypeValue, Database/Expression/CaseStatementExpressionTest::testWhenNonArrayValueRequiresStringTypeValue, Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaTypedWhenArrayValueIsNotPossible, Database/Expression/CaseStatementExpressionTest::testInvalidWhenValue
func TestCaseStatementWhenTypeKind(t *testing.T) {
	checkCaseErr(t, database.NewCaseStatementExpression().When(map[string]any{"Table.column": 123}, "integer").Then(1),
		"the type must be a map[string]string too, string given")
	checkCaseErr(t, database.NewCaseStatementExpression().When(map[string]any{injection: "123"}, "integer").Then(1),
		"the type must be a map[string]string too, string given")
	checkCaseErr(t, database.NewCaseStatementExpression().When(123, map[string]string{"Table.column": "integer"}).Then(1),
		"the type must be a string, map[string]string given")
	checkCaseErr(t, database.NewCaseStatementExpression().When(map[string]any{}).Then(1),
		"must be a non-empty list or map")
	checkCaseErr(t, database.NewCaseStatementExpression().When([]any{}).Then(1),
		"must be a non-empty list or map")
}

// Values given for the case, a clause or a result are bound, never written
// into the SQL, whatever their type: a value cannot end the CASE.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaTypedCaseValueIsNotPossible, Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaUntypedCaseValueIsNotPossible, Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaTypedWhenValueIsNotPossible, Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaUntypedWhenValueIsNotPossible, Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaTypedThenValueIsNotPossible, Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaUntypedThenValueIsNotPossible
func TestCaseStatementSQLInjection(t *testing.T) {
	for _, typ := range []string{"integer", ""} {
		want := typ
		if want == "" {
			want = "string"
		}
		sql, b := dbtest.SQLOf(t, database.NewSimpleCaseStatementExpression(injection, typ).When(1).Then(2))
		if sql != "CASE :c0 WHEN :c1 THEN :c2 ELSE NULL END" {
			t.Fatalf("case value: %s", sql)
		}
		dbtest.CheckBindings(t, b, dbtest.Bound{Value: injection, Typ: want}, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: "integer"})

		e := database.NewCaseStatementExpression()
		if typ != "" {
			e.When(injection, typ)
		} else {
			e.When(injection)
		}
		sql, b = dbtest.SQLOf(t, e.Then(1))
		if sql != "CASE WHEN :c0 THEN :c1 ELSE NULL END" {
			t.Fatalf("when value: %s", sql)
		}
		dbtest.CheckBindings(t, b, dbtest.Bound{Value: injection, Typ: want}, dbtest.Bound{Value: 1, Typ: "integer"})

		e = database.NewSimpleCaseStatementExpression(1, "").When(2)
		if typ != "" {
			e.Then(injection, typ)
		} else {
			e.Then(injection)
		}
		sql, b = dbtest.SQLOf(t, e)
		if sql != "CASE :c0 WHEN :c1 THEN :c2 ELSE NULL END" {
			t.Fatalf("then value: %s", sql)
		}
		dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: "integer"}, dbtest.Bound{Value: injection, Typ: want})
	}
}

// The Else result is bound like the others.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaTypedElseValueIsNotPossible, Database/Expression/CaseStatementExpressionTest::testSqlInjectionViaUntypedElseValueIsNotPossible
func TestCaseStatementElseInjection(t *testing.T) {
	for _, typ := range []string{"integer", ""} {
		want := typ
		if want == "" {
			want = "string"
		}
		e := database.NewSimpleCaseStatementExpression(1, "").When(2).Then(3)
		if typ != "" {
			e.Else(injection, typ)
		} else {
			e.Else(injection)
		}
		sql, b := dbtest.SQLOf(t, e)
		if sql != "CASE :c0 WHEN :c1 THEN :c2 ELSE :c3 END" {
			t.Fatalf("SQL = %s", sql)
		}
		dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: "integer"}, dbtest.Bound{Value: 3, Typ: "integer"}, dbtest.Bound{Value: injection, Typ: want})
	}
}

// The parts of a case can be read back, so that code (the ORM, a
// translator) can inspect or rewrite them.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testGetValueClause, Database/Expression/CaseStatementExpressionTest::testGetWhenClause, Database/Expression/CaseStatementExpressionTest::testWhenArrayValueGetWhenClause, Database/Expression/CaseStatementExpressionTest::testWhenNonArrayValueGetWhenClause, Database/Expression/CaseStatementExpressionTest::testWhenGetThenClause, Database/Expression/CaseStatementExpressionTest::testGetElseClause
func TestCaseStatementClauses(t *testing.T) {
	if v := database.NewCaseStatementExpression().ValueClause(); v != nil {
		t.Fatalf("ValueClause = %v", v)
	}
	if v := database.NewSimpleCaseStatementExpression(1, "").When(1).Then(2).ValueClause(); v != 1 {
		t.Fatalf("ValueClause = %v", v)
	}

	when := map[string]any{"Table.column": true}
	e := database.NewCaseStatementExpression()
	if len(e.WhenClauses()) != 0 {
		t.Fatal("a new case has clauses")
	}
	e.When(when).Then(1)
	if len(e.WhenClauses()) != 1 {
		t.Fatalf("WhenClauses = %v", e.WhenClauses())
	}
	if got, want := e.WhenClauses()[0].WhenClause(), database.NewQueryExpression(when, nil, ""); !reflect.DeepEqual(got, want) {
		t.Fatalf("WhenClause = %#v, want %#v", got, want)
	}
	if got := database.NewCaseStatementExpression().When(1).Then(2).WhenClauses()[0].WhenClause(); got != 1 {
		t.Fatalf("WhenClause = %v", got)
	}

	e = database.NewCaseStatementExpression().
		When(func(w *database.WhenThenExpression) *database.WhenThenExpression { return w })
	if e.WhenClauses()[0].ThenClause() != nil {
		t.Fatal("a new clause has a result")
	}
	if e.WhenClauses()[0].Then(1); e.WhenClauses()[0].ThenClause() != 1 {
		t.Fatalf("ThenClause = %v", e.WhenClauses()[0].ThenClause())
	}

	e = database.NewCaseStatementExpression()
	if e.ElseClause() != nil {
		t.Fatal("a new case has an else")
	}
	if e.When(when).Then(1).Else(2); e.ElseClause() != 2 {
		t.Fatalf("ElseClause = %v", e.ElseClause())
	}
}

// A clause can be written as When/Then calls, as a function building it,
// or as a WhenThenExpression of its own; all three write the same SQL.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testWhenThenElse, Database/Expression/CaseStatementExpressionTest::testWhenCallables, Database/Expression/CaseStatementExpressionTest::testSelfContainedWhenThenExpressions
func TestCaseStatementWhenThenElse(t *testing.T) {
	a := map[string]any{"Table.column_a": true, "Table.column_b IS": nil}
	c := map[string]any{"Table.column_c": true, "Table.column_d IS NOT": nil}
	const want = "CASE WHEN (Table.column_a = :c0 AND (Table.column_b) IS NULL) THEN :c1 " +
		"WHEN (Table.column_c = :c2 AND (Table.column_d) IS NOT NULL) THEN :c3 ELSE :c4 END"
	forms := []*database.CaseStatementExpression{
		database.NewCaseStatementExpression().When(a).Then(1).When(c).Then(2).Else(3),
		database.NewCaseStatementExpression().
			When(func(w *database.WhenThenExpression) *database.WhenThenExpression { return w.When(a).Then(1) }).
			When(func(w *database.WhenThenExpression) *database.WhenThenExpression { return w.When(c).Then(2) }).
			Else(3),
		database.NewCaseStatementExpression().
			When(database.NewWhenThenExpression(nil).When(a).Then(1)).
			When(database.NewWhenThenExpression(nil).When(c).Then(2)).
			Else(3),
	}
	for i, e := range forms {
		if sql, _ := dbtest.SQLOf(t, e); sql != want {
			t.Errorf("%d: SQL = %s", i, sql)
		}
	}
}

// When, Then and Else must come in order; a call out of order is an error
// kept on the case rather than a clause silently lost.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testWhenBeforeClosingThenFails, Database/Expression/CaseStatementExpressionTest::testElseBeforeClosingThenFails, Database/Expression/CaseStatementExpressionTest::testThenBeforeOpeningWhenFails, Database/Expression/CaseStatementExpressionTest::testWhenCallablesWithInvalidReturnTypeFails
func TestCaseStatementOrderErrors(t *testing.T) {
	e := database.NewCaseStatementExpression().
		When(map[string]any{"Table.column_a": true}).When(map[string]any{"Table.column_b": true})
	checkCaseErr(t, e, "cannot call When() between When() and Then()")
	e = database.NewCaseStatementExpression().When(map[string]any{"Table.column": true}).Else(1)
	checkCaseErr(t, e, "cannot call Else() between When() and Then()")
	checkCaseErr(t, database.NewCaseStatementExpression().Then(1), "cannot call Then() before When()")
	e = database.NewCaseStatementExpression().
		When(func(*database.WhenThenExpression) *database.WhenThenExpression { return nil })
	checkCaseErr(t, e, "When() functions must return a *WhenThenExpression, nil given")
	if !errors.Is(e.Err(), database.ErrInvalidExpression) {
		t.Fatalf("Err = %v", e.Err())
	}
}

// A case without clauses, or with a clause missing its condition or its
// result, cannot be compiled, traversed or copied: it is never written as
// broken SQL.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testCompilingEmptyCaseExpressionFails, Database/Expression/CaseStatementExpressionTest::testCompilingNonClosedWhenFails, Database/Expression/CaseStatementExpressionTest::testCompilingWhenThenExpressionWithMissingWhenFails, Database/Expression/CaseStatementExpressionTest::testCompilingWhenThenExpressionWithMissingThenFails, Database/Expression/CaseStatementExpressionTest::testTraverseBeforeClosingThenFails, Database/Expression/CaseStatementExpressionTest::testCloneBeforeClosingThenFails
func TestCaseStatementIncomplete(t *testing.T) {
	checkCaseErr(t, database.NewCaseStatementExpression(), "must have at least one when statement")
	checkCaseErr(t, database.NewCaseStatementExpression().When(map[string]any{"Table.column": true}),
		"incomplete when clause, missing Then() after When()")
	checkCaseErr(t, database.NewCaseStatementExpression().
		When(func(w *database.WhenThenExpression) *database.WhenThenExpression { return w.Then(1) }),
		"incomplete when clause, missing When()")
	checkCaseErr(t, database.NewCaseStatementExpression().
		When(func(w *database.WhenThenExpression) *database.WhenThenExpression { return w.When(1) }),
		"incomplete when clause, missing Then() after When()")

	e := database.NewCaseStatementExpression().When(map[string]any{"Table.column": true})
	visited := 0
	e.Traverse(func(database.Expression) { visited++ })
	if visited != 0 || !errors.Is(e.Err(), database.ErrInvalidExpression) {
		t.Fatalf("Traverse visited %d, Err = %v", visited, e.Err())
	}

	e = database.NewCaseStatementExpression().When(map[string]any{"Table.column": true})
	clone := e.Clone().(*database.CaseStatementExpression)
	if err := clone.Err(); !errors.Is(err, database.ErrInvalidExpression) || !strings.Contains(err.Error(), "missing Then()") {
		t.Fatalf("clone Err = %v", err)
	}
}

// valueCase is one value of a "valid values" table: the SQL written for
// it when it is not bound, else the type it is bound with.
type valueCase struct {
	value any
	sql   string
	typ   string
}

func validValues(t *testing.T) []valueCase {
	c := dbtest.Open(t, "sqlite:///:memory:")
	return []valueCase{
		{c.SelectQuery().Select("a"), `(SELECT "a")`, ""},
		{nil, "NULL", ""},
		{"0", "", "string"},
		{0, "", "integer"},
		{0.0, "", "float"},
		{"foo", "", "string"},
		{true, "", "boolean"},
		{time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC), "", "datetime"},
		{database.NewIdentifierExpression("Table.column"), "Table.column", ""},
		{database.NewQueryExpression("Table.column", nil, ""), "Table.column", ""},
		{textObject{}, "", "string"},
		{plainObject{N: 1}, "", ""},
	}
}

// Every kind of value a case, a result or an Else can be is either
// written as SQL (NULL, an Expression) or bound with its type.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testValidCaseValue, Database/Expression/CaseStatementExpressionTest::testValidThenValue, Database/Expression/CaseStatementExpressionTest::testValidElseValue
func TestCaseStatementValidValues(t *testing.T) {
	for _, v := range validValues(t) {
		sql, b := dbtest.SQLOf(t, database.NewSimpleCaseStatementExpression(v.value, "").When(1).Then(2))
		if v.sql != "" {
			if sql != "CASE "+v.sql+" WHEN :c0 THEN :c1 ELSE NULL END" {
				t.Errorf("case %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: "integer"})
		} else {
			if sql != "CASE :c0 WHEN :c1 THEN :c2 ELSE NULL END" {
				t.Errorf("case %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: v.value, Typ: v.typ}, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: "integer"})
		}

		sql, b = dbtest.SQLOf(t, database.NewCaseStatementExpression().When(1).Then(v.value))
		if v.sql != "" {
			if sql != "CASE WHEN :c0 THEN "+v.sql+" ELSE NULL END" {
				t.Errorf("then %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"})
		} else {
			if sql != "CASE WHEN :c0 THEN :c1 ELSE NULL END" {
				t.Errorf("then %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: v.value, Typ: v.typ})
		}

		sql, b = dbtest.SQLOf(t, database.NewCaseStatementExpression().When(1).Then(2).Else(v.value))
		if v.sql != "" {
			if sql != "CASE WHEN :c0 THEN :c1 ELSE "+v.sql+" END" {
				t.Errorf("else %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: "integer"})
		} else {
			if sql != "CASE WHEN :c0 THEN :c1 ELSE :c2 END" {
				t.Errorf("else %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: 2, Typ: "integer"}, dbtest.Bound{Value: v.value, Typ: v.typ})
		}
	}
}

// A clause's condition is a bound value, an Expression, or conditions
// typed from the case's type map, in a simple and in a searched case.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testValidWhenValueSimpleCase, Database/Expression/CaseStatementExpressionTest::testValidWhenValueSearchedCase
func TestCaseStatementValidWhenValues(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	values := []valueCase{
		{c.SelectQuery().Select("a"), `(SELECT "a")`, ""},
		{"0", "", "string"}, {0, "", "integer"}, {0.0, "", "float"}, {"foo", "", "string"}, {true, "", "boolean"},
		{plainObject{N: 1}, "", ""}, {textObject{}, "", "string"},
		{time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC), "", "datetime"},
		{database.NewIdentifierExpression("Table.column"), "Table.column", ""},
		{database.NewQueryExpression("Table.column", nil, ""), "Table.column", ""},
	}
	typeMap := func() *database.TypeMap {
		return database.NewTypeMap(map[string]string{"Table.column_a": "integer", "Table.column_b": "string"})
	}
	for _, v := range values {
		sql, b := dbtest.SQLOf(t, database.NewSimpleCaseStatementExpression(true, "").SetTypeMap(typeMap()).When(v.value).Then(2))
		if v.sql != "" {
			if sql != "CASE :c0 WHEN "+v.sql+" THEN :c1 ELSE NULL END" {
				t.Errorf("simple %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: true, Typ: "boolean"}, dbtest.Bound{Value: 2, Typ: "integer"})
		} else {
			if sql != "CASE :c0 WHEN :c1 THEN :c2 ELSE NULL END" {
				t.Errorf("simple %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: true, Typ: "boolean"}, dbtest.Bound{Value: v.value, Typ: v.typ}, dbtest.Bound{Value: 2, Typ: "integer"})
		}

		sql, b = dbtest.SQLOf(t, database.NewCaseStatementExpression().SetTypeMap(typeMap()).When(v.value).Then(2))
		if v.sql != "" {
			if sql != "CASE WHEN "+v.sql+" THEN :c0 ELSE NULL END" {
				t.Errorf("searched %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: 2, Typ: "integer"})
		} else {
			if sql != "CASE WHEN :c0 THEN :c1 ELSE NULL END" {
				t.Errorf("searched %#v: %s", v.value, sql)
			}
			dbtest.CheckBindings(t, b, dbtest.Bound{Value: v.value, Typ: v.typ}, dbtest.Bound{Value: 2, Typ: "integer"})
		}
	}

	conditions := map[string]any{"Table.column_a": 1, "Table.column_b": "foo"}
	sql, b := dbtest.SQLOf(t, database.NewSimpleCaseStatementExpression(true, "").SetTypeMap(typeMap()).When(conditions).Then(2))
	if sql != "CASE :c0 WHEN (Table.column_a = :c1 AND Table.column_b = :c2) THEN :c3 ELSE NULL END" {
		t.Errorf("simple conditions: %s", sql)
	}
	dbtest.CheckBindings(t, b, dbtest.Bound{Value: true, Typ: "boolean"}, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: "foo", Typ: "string"}, dbtest.Bound{Value: 2, Typ: "integer"})
	sql, b = dbtest.SQLOf(t, database.NewCaseStatementExpression().SetTypeMap(typeMap()).When(conditions).Then(2))
	if sql != "CASE WHEN (Table.column_a = :c0 AND Table.column_b = :c1) THEN :c2 ELSE NULL END" {
		t.Errorf("searched conditions: %s", sql)
	}
	dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: "foo", Typ: "string"}, dbtest.Bound{Value: 2, Typ: "integer"})
}

// Lists, maps and functions are not values (PHP refuses arrays and
// closures); they are refused instead of being bound as something the
// driver cannot send.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testInvalidCaseValue, Database/Expression/CaseStatementExpressionTest::testInvalidThenValue, Database/Expression/CaseStatementExpressionTest::testInvalidElseValue
func TestCaseStatementInvalidValues(t *testing.T) {
	for _, v := range []any{[]any{}, map[string]any{}, func() {}, make(chan int)} {
		checkCaseErr(t, database.NewSimpleCaseStatementExpression(v, ""), "the `value` argument must be nil, a scalar value, a struct or an Expression")
		checkCaseErr(t, database.NewCaseStatementExpression().When(1).Then(v), "the `result` argument must be nil, a scalar value, a struct or an Expression")
		checkCaseErr(t, database.NewCaseStatementExpression().When(1).Then(1).Else(v), "the `result` argument must be nil, a scalar value, a struct or an Expression")
	}
	sql, b := dbtest.SQLOf(t, database.NewCaseStatementExpression().When(1).Then([]byte("raw")))
	if sql != "CASE WHEN :c0 THEN :c1 ELSE NULL END" {
		t.Fatalf("[]byte result: %s", sql)
	}
	dbtest.CheckBindings(t, b, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: []byte("raw"), Typ: ""})
}

// Traverse reaches every expression of a case, in order, so that
// translators and the ORM see the conditions inside its clauses; Clone
// copies them all.
//
// Ports: Database/Expression/CaseStatementExpressionTest::testTraverse, Database/Expression/CaseStatementExpressionTest::testClone
func TestCaseStatementTraverseClone(t *testing.T) {
	value := database.NewIdentifierExpression("Table.column")
	conditionsA := map[string]any{"Table.column_a": true, "Table.column_b IS": nil}
	resultA := database.NewQueryExpression("1", nil, "")
	conditionsB := map[string]any{"Table.column_c": true, "Table.column_d IS NOT": nil}
	resultB := database.NewQueryExpression("2", nil, "")
	elseValue := database.NewQueryExpression("3", nil, "")
	build := func() *database.CaseStatementExpression {
		return database.NewSimpleCaseStatementExpression(value, "").
			When(conditionsA).Then(resultA).When(conditionsB).Then(resultB).Else(elseValue)
	}
	e := build()
	var seen []database.Expression
	e.Traverse(func(x database.Expression) { seen = append(seen, x) })
	if len(seen) != 14 {
		t.Fatalf("visited %d: %#v", len(seen), seen)
	}
	compiled := func(x database.Expression) string {
		var b database.ValueBinder
		sql, err := x.SQL(&b)
		if err != nil {
			t.Fatal(err)
		}
		return sql
	}
	if seen[0] != value || seen[6] != resultA || seen[12] != resultB || seen[13] != elseValue {
		t.Fatalf("value/results not visited in place: %#v", seen)
	}
	for _, i := range []int{1, 7} {
		if _, ok := seen[i].(*database.WhenThenExpression); !ok {
			t.Fatalf("seen[%d] = %T", i, seen[i])
		}
	}
	checks := map[int]database.Expression{
		2: database.NewQueryExpression(conditionsA, nil, ""),
		3: database.NewComparisonExpression("Table.column_a", true, "", "="),
		8: database.NewQueryExpression(conditionsB, nil, ""),
		9: database.NewComparisonExpression("Table.column_c", true, "", "="),
	}
	for i, want := range checks {
		if compiled(seen[i]) != compiled(want) {
			t.Errorf("seen[%d] = %s, want %s", i, compiled(seen[i]), compiled(want))
		}
	}

	clone := e.Clone().(*database.CaseStatementExpression)
	if clone == e || !reflect.DeepEqual(clone, e) {
		t.Fatal("the clone is not an equal copy")
	}
	if clone.ValueClause() == any(value) || clone.ElseClause() == any(elseValue) || clone.WhenClauses()[0] == e.WhenClauses()[0] {
		t.Fatal("the clone shares expressions with the original")
	}
	before, _ := dbtest.SQLOf(t, e)
	clone.When(1).Then(2)
	if after, _ := dbtest.SQLOf(t, e); after != before {
		t.Fatalf("changing the clone changed the original: %s", after)
	}
}

// QueryExpression builds a case that shares its type map, so conditions
// inside the case are typed like the query's own.
//
// Ports: Database/Expression/QueryExpressionTest::testCaseWithoutValue, Database/Expression/QueryExpressionTest::testCaseWithNullValue, Database/Expression/QueryExpressionTest::testCaseWithValueAndType
func TestQueryExpressionCase(t *testing.T) {
	q := database.NewQueryExpression(nil, nil, "")
	if sql, _ := dbtest.SQLOf(t, q.Case().When(1).Then(2)); sql != "CASE WHEN :c0 THEN :c1 ELSE NULL END" {
		t.Fatalf("Case: %s", sql)
	}
	if sql, _ := dbtest.SQLOf(t, q.SimpleCase(nil, "").When(1).Then("Yes")); sql != "CASE NULL WHEN :c0 THEN :c1 ELSE NULL END" {
		t.Fatalf("SimpleCase(nil): %s", sql)
	}
	sql, b := dbtest.SQLOf(t, q.SimpleCase("1", "integer").When(1).Then("Yes"))
	if sql != "CASE :c0 WHEN :c1 THEN :c2 ELSE NULL END" {
		t.Fatalf("SimpleCase: %s", sql)
	}
	dbtest.CheckBindings(t, b, dbtest.Bound{Value: "1", Typ: "integer"}, dbtest.Bound{Value: 1, Typ: "integer"}, dbtest.Bound{Value: "Yes", Typ: "string"})
	typed := database.NewQueryExpression(nil, database.NewTypeMap(map[string]string{"n": "integer"}), "")
	if typed.Case().TypeMap() != typed.TypeMap() {
		t.Fatal("Case does not share the type map")
	}
}

// Searched and simple cases run on every database, and a result that
// looks like SQL comes back as text instead of ending the statement.
func TestCaseStatementOnDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(ctx, "CREATE TABLE case_nums (n INTEGER)"); err != nil {
			t.Fatal(err)
		}
		for n := 1; n <= 3; n++ {
			if _, err := c.Execute(ctx, "INSERT INTO case_nums (n) VALUES (?)", n); err != nil {
				t.Fatal(err)
			}
		}
		q := database.NewQueryExpression(nil, database.NewTypeMap(map[string]string{"n": "integer"}), "")
		searched := q.Case().When(map[string]any{"n": 1}).Then("one").When(map[string]any{"n >": 2}).Then("big").Else("other")
		simple := q.SimpleCase(database.NewIdentifierExpression("n"), "").
			When(1).Then(injection).When(2).Then("two")
		var b database.ValueBinder
		searchedSQL, err := searched.SQL(&b)
		if err != nil {
			t.Fatal(err)
		}
		simpleSQL, err := simple.SQL(&b)
		if err != nil {
			t.Fatal(err)
		}
		query, args, err := b.Positional("SELECT "+searchedSQL+", "+simpleSQL+" FROM case_nums ORDER BY n", c.Driver())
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
			var s string
			var v *string
			if err := rows.Scan(&s, &v); err != nil {
				t.Fatal(err)
			}
			if v == nil {
				null := "NULL"
				v = &null
			}
			got = append(got, s, *v)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		want := []string{"one", injection, "other", "two", "big", "NULL"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: got %q, want %q", kind, got, want)
		}
	})
}
