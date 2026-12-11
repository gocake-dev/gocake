package querytest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/Query/SelectQueryTest::testBind
// Placeholders written into SQL text get their values from Bind, with a
// type that converts them (a time as a datetime) or without one; this is
// how raw SQL conditions take values without splicing them into the text.
func TestSelectBind(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		commentsFixture(t, c)
		want := "Second Comment for First Article"
		from := time.Date(2007, 3, 18, 10, 46, 0, 0, time.UTC)
		to := time.Date(2007, 3, 18, 10, 47, 0, 0, time.UTC)
		for name, q := range map[string]*database.SelectQuery{
			"typed": c.SelectQuery().Select("id", "comment").From("comments").
				Where([]any{"created BETWEEN :foo AND :bar"}).
				Bind(":foo", from, "datetime").Bind(":bar", to, "datetime"),
			"untyped": c.SelectQuery().Select("id", "comment").From("comments").
				Where([]any{"created BETWEEN :foo AND :bar"}).
				Bind(":foo", "2007-03-18 10:46:00").Bind(":bar", "2007-03-18 10:47:00"),
		} {
			rows := dbtest.FetchAll(t, q)
			if len(rows) != 1 || rows[0]["comment"] != want || asInt(t, rows[0]["id"]) != 2 {
				t.Errorf("%s: rows %v, want comment 2", name, rows)
			}
		}
		if got := bindingsOf(t, c.SelectQuery().Select("id").From("comments").Bind(":x", 1).ValueBinder()); got != ":x=1" {
			t.Errorf("ValueBinder holds %s", got)
		}
	})
}

// bindingsOf lists a binder's bindings as "param=value".
func bindingsOf(t *testing.T, b *database.ValueBinder) string {
	t.Helper()
	var out []string
	for _, bd := range b.Bindings() {
		out = append(out, fmt.Sprintf("%s=%v", bd.Param, bd.Value))
	}
	return strings.Join(out, ",")
}

// A subquery's bound values reach the statement that contains it (as
// QueryCompiler::compile propagates them), without overwriting a value the
// outer query bound itself; and a param that is not a placeholder is
// refused instead of reaching the database.
func TestSelectBindPropagation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		commentsFixture(t, c)
		sub := c.SelectQuery().Select("article_id").From("comments").Where("id = :wanted").Bind(":wanted", 3)
		q := c.SelectQuery().Select("id").From("comments").Where(map[string]any{"article_id IN": sub}).OrderBy([]any{"id"})
		wantIDs(t, "subquery binding", idList(t, q), 3)

		q.Bind(":wanted", 1)
		wantIDs(t, "outer binding wins", idList(t, q), 1, 2)

		for _, param := range []string{"foo", ":", ":1a", ":a-b", ":a b"} {
			_, err := c.SelectQuery().Select("id").From("comments").Bind(param, 1).SQL(nil)
			if !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("Bind(%q): err %v, want ErrInvalidQuery", param, err)
			}
		}
		del := c.DeleteQuery("comments").Where("id = :gone").Bind(":gone", 2)
		if _, err := del.Execute(context.Background()); err != nil {
			t.Fatal(err)
		}
		wantIDs(t, "after delete", idList(t, c.SelectQuery().Select("id").From("comments").OrderBy([]any{"id"})), 1, 3)
	})
}

// Ports: Database/QueryTests/CaseExpressionQueryTest::testBindValues
// Every part of a CASE may be a placeholder bound with a type, and the
// result is converted through the select type map. On PostgreSQL CASE ?
// WHEN ? types the placeholders as text, and the driver sends the integers
// as their text, as PDO does (specs/database-query.md).
func TestCaseBindValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		if _, err := c.Execute(context.Background(), "CREATE TABLE products (id INTEGER PRIMARY KEY, name VARCHAR(50))"); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Execute(context.Background(), "INSERT INTO products (id, name) VALUES (1, 'First product')"); err != nil {
			t.Fatal(err)
		}
		expr := func(s string) *database.QueryExpression {
			return database.NewQueryExpression(s, nil, "AND")
		}
		for _, tc := range []struct {
			when string
			want int64
		}{{"1", 3}, {"2", 4}} {
			cs := database.NewSimpleCaseStatementExpression(expr(":value"), "").
				When(expr(":when")).Then(expr(":then")).Else(expr(":else"))
			q := c.SelectQuery().SelectAs("val", cs).From("products").
				Bind(":value", "1", "integer").Bind(":when", tc.when, "integer").
				Bind(":then", "3", "integer").Bind(":else", "4", "integer").
				SetSelectTypeMap(database.NewTypeMap(map[string]string{"val": "integer"}))
			rows, err := q.All(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 1 || rows[0]["val"] != tc.want {
				t.Errorf("when %s: rows %v, want val %d", tc.when, rows, tc.want)
			}
		}
	})
}

// Ports: Database/QueryTest::testWhereEmptyValues, Database/Query/SelectQueryTest::testWhereEmptyValues
// Empty conditions add nothing, so a query built from optional filters
// never gets an empty or always-false condition.
func TestWhereEmptyValues(t *testing.T) {
	c := sqliteMemory(t)
	q := c.SelectQuery().Select("id").From("comments").Where("")
	where := clause(t, q, database.ClauseWhere).(*database.QueryExpression)
	if where.Count() != 0 {
		t.Errorf("where(\"\") added %d conditions", where.Count())
	}
	q.Where([]any{}).Where(map[string]any{}).Where(nil)
	if where.Count() != 0 {
		t.Errorf("empty conditions added %d conditions", where.Count())
	}
	if got := dbtest.UnquotedSQL(t, q); got != "SELECT id FROM comments" {
		t.Errorf("SQL %s", got)
	}
	q.Having("")
	if h := clause(t, q, database.ClauseHaving).(*database.QueryExpression); h.Count() != 0 {
		t.Errorf("having(\"\") added %d conditions", h.Count())
	}
}

func sqliteMemory(t *testing.T) *database.Connection {
	t.Helper()
	c, err := database.Open("test", "sqlite:///:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func clause(t *testing.T, q *database.SelectQuery, name database.Clause) any {
	t.Helper()
	v, err := q.Clause(name)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// Ports: Database/QueryTest::testClauseUndefined, Database/QueryTest::testGetValueBinder
// Clause reads a part of a query back; a clause the query does not have is
// an error that names the valid ones, so a typo is not read as "empty".
func TestQueryClause(t *testing.T) {
	c := sqliteMemory(t)
	q := c.SelectQuery()
	if w := clause(t, q, database.ClauseWhere); w.(*database.QueryExpression) != nil {
		t.Errorf("where of a new query = %v", w)
	}
	_, err := q.Clause("nope")
	if !errors.Is(err, database.ErrInvalidQuery) ||
		!strings.Contains(err.Error(), "the `nope` clause is not defined. Valid clauses are: `comment`, `with`, `select`") {
		t.Errorf("err %v", err)
	}
	if q.ValueBinder() == nil {
		t.Fatal("no value binder")
	}

	sub := c.SelectQuery().Select("id").From("articles")
	q.Select("id").SelectAs("one", 1).From("articles").FromAs("a", sub).
		Join(database.JoinLeft, "comments", "c", "c.article_id = a.id").
		GroupBy("id").Limit(5).Offset(10).Union(sub).Epilog("FOR UPDATE").DistinctOn("id")
	if got := fmt.Sprint(clause(t, q, database.ClauseSelect)); got != "[{ id} {one 1}]" {
		t.Errorf("select %s", got)
	}
	from := clause(t, q, database.ClauseFrom).([]database.QueryPart)
	if len(from) != 2 || from[1].Alias != "a" || from[1].Value != sub {
		t.Errorf("from %v", from)
	}
	joins := clause(t, q, database.ClauseJoin).([]database.JoinClause)
	if len(joins) != 1 || joins[0].Type != database.JoinLeft || joins[0].Table.Alias != "c" || joins[0].Conditions.Count() != 1 {
		t.Errorf("join %v", joins)
	}
	if clause(t, q, database.ClauseLimit) != 5 || clause(t, q, database.ClauseOffset) != 10 {
		t.Error("limit/offset")
	}
	if u := clause(t, q, database.ClauseUnion).([]database.SetOperation); len(u) != 1 || u[0].Query != sub || u[0].All {
		t.Errorf("union %v", u)
	}
	if d := clause(t, q, database.ClauseDistinct).([]database.QueryPart); len(d) != 1 || d[0].Value != "id" {
		t.Errorf("distinct %v", d)
	}
	if clause(t, q, database.ClauseEpilog) != "FOR UPDATE" {
		t.Error("epilog")
	}
}

// Ports: Database/QueryTest::testOptimizerHintClause, Database/QueryTest::testWithClause
// Hints and CTEs accumulate across calls, and Reset is the overwrite.
func TestQueryClauseHintsAndWith(t *testing.T) {
	c := sqliteMemory(t)
	q := c.SelectQuery()
	hints := func() []string { return clause(t, q, database.ClauseOptimizerHint).([]string) }
	q.OptimizerHint("single_hint()")
	if got := hints(); !slices.Equal(got, []string{"single_hint()"}) {
		t.Errorf("hints %v", got)
	}
	q.OptimizerHint("array_hint()", "array_hint()")
	if got := hints(); !slices.Equal(got, []string{"single_hint()", "array_hint()", "array_hint()"}) {
		t.Errorf("hints %v", got)
	}
	q.Reset(database.ClauseOptimizerHint).OptimizerHint("single_hint()")
	if got := hints(); !slices.Equal(got, []string{"single_hint()"}) {
		t.Errorf("hints %v", got)
	}
	q.Reset(database.ClauseOptimizerHint).OptimizerHint("array_hint()", "array_hint()")
	if got := hints(); !slices.Equal(got, []string{"array_hint()", "array_hint()"}) {
		t.Errorf("hints %v", got)
	}

	cte1 := database.NewCommonTableExpression("", nil)
	cte2 := database.NewCommonTableExpression("", nil)
	same := func() database.CTEFunc {
		return func(*database.CommonTableExpression, *database.SelectQuery) *database.CommonTableExpression {
			return cte1
		}
	}
	with := func() []*database.CommonTableExpression {
		return clause(t, q, database.ClauseWith).([]*database.CommonTableExpression)
	}
	q.With(cte1)
	if got := with(); !slices.Equal(got, []*database.CommonTableExpression{cte1}) {
		t.Errorf("with %v", got)
	}
	q.With(cte2, same())
	if got := with(); !slices.Equal(got, []*database.CommonTableExpression{cte1, cte2, cte1}) {
		t.Errorf("with %v", got)
	}
	q.Reset(database.ClauseWith).With(cte1)
	if got := with(); !slices.Equal(got, []*database.CommonTableExpression{cte1}) {
		t.Errorf("with %v", got)
	}
	q.Reset(database.ClauseWith).With(cte2, same())
	if got := with(); !slices.Equal(got, []*database.CommonTableExpression{cte2, cte1}) {
		t.Errorf("with %v", got)
	}
}

// Ports: Database/QueryTest::testTraverseExpressionsVisitsEachExpressionOnce
// A tree that holds an expression in many places (here a leaf shared by
// every level, and a subquery) is still visited once per expression, so a
// visitor that changes expressions does not change one twice, and the
// walk does not grow with the number of paths.
func TestTraverseExpressionsVisitsEachExpressionOnce(t *testing.T) {
	c := sqliteMemory(t)
	leaf := database.NewQueryExpression(map[string]any{"a": 1}, nil, "AND")
	conditions := leaf
	expressions := []database.Expression{leaf}
	for i := range 10 {
		right := database.NewQueryExpression(map[string]any{fmt.Sprintf("b%d", i): i}, nil, "OR")
		conditions = database.NewQueryExpression([]any{conditions, right}, nil, "AND")
		expressions = append(expressions, right, conditions)
	}
	sub := c.SelectQuery().Select("id").From("comments").Where(map[string]any{"id": 1})
	conditions.Add(sub, nil)
	conditions.Add(leaf, nil)
	q := c.SelectQuery().Select("id").From("articles").Where(conditions)

	visits := map[database.Expression]int{}
	q.TraverseExpressions(func(e database.Expression) { visits[e]++ })
	for i, e := range expressions {
		if visits[e] != 1 {
			t.Errorf("expression %d visited %d times", i, visits[e])
		}
	}
	subWhere := clause(t, sub, database.ClauseWhere).(*database.QueryExpression)
	if visits[subWhere] != 1 {
		t.Errorf("subquery's where visited %d times", visits[subWhere])
	}
	if visits[sub] != 0 {
		t.Error("the subquery itself was passed to the callback")
	}
	for e, n := range visits {
		if n != 1 {
			t.Errorf("%T visited %d times", e, n)
		}
	}
}

// Ports: Database/QueryTest::testTraverseExpressionsCanBeNested
// A callback may traverse the same query again: each traversal keeps its
// own record of what it visited, so both see every expression.
func TestTraverseExpressionsCanBeNested(t *testing.T) {
	c := sqliteMemory(t)
	q := c.SelectQuery().Select("id").From("articles").Where(map[string]any{"a": 1, "b": 2})
	var expected, outer, inner []database.Expression
	q.TraverseExpressions(func(e database.Expression) { expected = append(expected, e) })
	q.TraverseExpressions(func(e database.Expression) {
		outer = append(outer, e)
		if inner == nil {
			q.TraverseExpressions(func(n database.Expression) { inner = append(inner, n) })
		}
	})
	if len(expected) < 3 || !slices.Equal(expected, outer) || !slices.Equal(expected, inner) {
		t.Errorf("expected %d %v\nouter %v\ninner %v", len(expected), expected, outer, inner)
	}
	// Children come before the expression that holds them.
	if _, ok := expected[len(expected)-1].(*database.QueryExpression); !ok {
		t.Errorf("last visited %T, want the WHERE expression", expected[len(expected)-1])
	}
}

// Ports: Database/QueryTest::testIdentifierExpression, Database/QueryTest::testIdentifierInterface
// An identifier (Query::identifier in CakePHP) is an Expression whose name
// can be read and changed.
func TestIdentifierExpressionAccessors(t *testing.T) {
	var e database.Expression = database.NewIdentifierExpression("description")
	id := e.(*database.IdentifierExpression)
	if id.Identifier() != "description" {
		t.Errorf("identifier %q", id.Identifier())
	}
	id.SetIdentifier("title")
	if id.Identifier() != "title" {
		t.Errorf("identifier %q", id.Identifier())
	}
}
