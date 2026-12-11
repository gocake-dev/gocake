package expressiontest

import (
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
)

// The query of a CTE is any Expression; until SelectQuery is an Expression
// (DB-17) a QueryExpression holding SQL text stands for one. An empty one
// writes nothing, as CakePHP's empty selectQuery() does in these cases.
func emptyQuery() database.Expression { return database.NewQueryExpression(nil, nil, "") }

func selectOne() database.Expression {
	return database.NewQueryExpression("SELECT 1", nil, "")
}

// A CTE is named and defined by a query, given to the constructor or set
// later; either way the definition reads `name AS (query)`.
//
// Ports: Database/Expression/CommonTableExpressionTest::testCteConstructor
func TestCommonTableExpressionConstructor(t *testing.T) {
	dbtest.CheckSQL(t, database.NewCommonTableExpression("test", emptyQuery()), "test AS ()")
	cte := database.NewCommonTableExpression("", nil).Name("test").Query(emptyQuery())
	dbtest.CheckSQL(t, cte, "test AS ()")
}

// Column names give the CTE's result its own column list; they accumulate
// and may be names or identifier expressions.
//
// Ports: Database/Expression/CommonTableExpressionTest::testFields
func TestCommonTableExpressionFields(t *testing.T) {
	cte := database.NewCommonTableExpression("test", emptyQuery()).
		Field("col1").
		Field([]*database.IdentifierExpression{database.NewIdentifierExpression("col2")})
	dbtest.CheckSQL(t, cte, "test(col1, col2) AS ()")
	cte.Field([]any{"col3", database.NewIdentifierExpression("col4")}).Field([]string{"col5"})
	dbtest.CheckSQL(t, cte, "test(col1, col2, col3, col4, col5) AS ()")
}

// PostgreSQL lets a CTE be forced to be computed once or inlined; the
// later setting wins.
//
// Ports: Database/Expression/CommonTableExpressionTest::testMaterialized
func TestCommonTableExpressionMaterialized(t *testing.T) {
	cte := database.NewCommonTableExpression("test", emptyQuery()).Materialized()
	dbtest.CheckSQL(t, cte, "test AS MATERIALIZED ()")
	cte.NotMaterialized()
	dbtest.CheckSQL(t, cte, "test AS NOT MATERIALIZED ()")
}

// A recursive CTE makes the query write WITH RECURSIVE, so the flag must
// be readable by the query builder.
//
// Ports: Database/Expression/CommonTableExpressionTest::testRecursive
func TestCommonTableExpressionRecursive(t *testing.T) {
	cte := database.NewCommonTableExpression("test", emptyQuery())
	if cte.IsRecursive() {
		t.Fatal("new CTE is recursive")
	}
	if !cte.Recursive().IsRecursive() {
		t.Error("Recursive() did not mark the CTE")
	}
}

// A func builds the query when it is set, as CakePHP's closures do; one
// that returns nothing is an error rather than an empty definition.
//
// Ports: Database/Expression/CommonTableExpressionTest::testQueryClosures
func TestCommonTableExpressionQueryFunc(t *testing.T) {
	cte := database.NewCommonTableExpression("test", emptyQuery)
	dbtest.CheckSQL(t, cte, "test AS ()")
	cte.Query(selectOne)
	dbtest.CheckSQL(t, cte, "test AS (SELECT 1)")

	bad := database.NewCommonTableExpression("test", func() database.Expression { return nil })
	dbtest.CheckInvalid(t, "func returning nil", bad)
	if !errors.Is(bad.Err(), database.ErrInvalidExpression) {
		t.Errorf("Err() = %v", bad.Err())
	}
	var nilQuery *database.QueryExpression
	dbtest.CheckInvalid(t, "nil pointer query", database.NewCommonTableExpression("test", nilQuery))
	dbtest.CheckInvalid(t, "query of another type", database.NewCommonTableExpression("test", "SELECT 1"))
}

// Traversal visits the name, the fields and the query, so a compiler can
// find every expression in a WITH clause.
//
// Ports: Database/Expression/CommonTableExpressionTest::testTraverse
func TestCommonTableExpressionTraverse(t *testing.T) {
	query := selectOne()
	cte := database.NewCommonTableExpression("test", query).Field("field")
	var visited []database.Expression
	cte.Traverse(func(e database.Expression) { visited = append(visited, e) })
	if len(visited) < 3 {
		t.Fatalf("visited %d expressions, want at least 3", len(visited))
	}
	if id, ok := visited[0].(*database.IdentifierExpression); !ok || id.Identifier() != "test" {
		t.Errorf("visited[0] = %#v, want identifier test", visited[0])
	}
	if id, ok := visited[1].(*database.IdentifierExpression); !ok || id.Identifier() != "field" {
		t.Errorf("visited[1] = %#v, want identifier field", visited[1])
	}
	if visited[2] != query {
		t.Errorf("visited[2] = %#v, want the query", visited[2])
	}
}

// A clone is independent: renaming it or adding fields leaves the original
// as it was, and its query is a copy.
//
// Ports: Database/Expression/CommonTableExpressionTest::testClone
func TestCommonTableExpressionClone(t *testing.T) {
	cte := database.NewCommonTableExpression("test", selectOne)
	original, _ := dbtest.SQLOf(t, cte)

	renamed := cte.Clone().(*database.CommonTableExpression).Name("test2")
	if got, _ := dbtest.SQLOf(t, renamed); got == original {
		t.Errorf("renamed clone SQL = %q, same as the original", got)
	}
	widened := cte.Clone().(*database.CommonTableExpression).Field("col1")
	if got, _ := dbtest.SQLOf(t, widened); got == original {
		t.Errorf("clone with a field SQL = %q, same as the original", got)
	}
	dbtest.CheckSQL(t, cte, "test AS (SELECT 1)")

	var queries []database.Expression
	widened.Traverse(func(e database.Expression) {
		if _, ok := e.(*database.QueryExpression); ok {
			queries = append(queries, e)
		}
	})
	var originals []database.Expression
	cte.Traverse(func(e database.Expression) {
		if _, ok := e.(*database.QueryExpression); ok {
			originals = append(originals, e)
		}
	})
	if len(queries) != 1 || len(originals) != 1 || queries[0] == originals[0] {
		t.Error("the clone shares its query with the original")
	}
}

// The name and string fields are written unquoted, so anything but a plain
// word is refused rather than written into the statement.
func TestCommonTableExpressionRefusesUnsafeNames(t *testing.T) {
	dbtest.CheckInvalid(t, "name", database.NewCommonTableExpression("t; DROP TABLE x", emptyQuery()))
	dbtest.CheckInvalid(t, "field", database.NewCommonTableExpression("t", emptyQuery()).Field("a) AS (SELECT 1"))
	dbtest.CheckInvalid(t, "field type", database.NewCommonTableExpression("t", emptyQuery()).Field(42))
	dbtest.CheckInvalid(t, "field list item", database.NewCommonTableExpression("t", emptyQuery()).Field([]any{"a", 1}))
}
