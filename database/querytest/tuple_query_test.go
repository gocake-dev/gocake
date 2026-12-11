package querytest

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// authoredArticlesFixture creates the id and author_id columns of
// CakePHP's articles fixture: articles 1 and 3 by author 1, 2 by author 3.
func authoredArticlesFixture(t *testing.T, c *database.Connection) {
	t.Helper()
	ctx := context.Background()
	for _, stmt := range []string{
		"CREATE TABLE articles (id INTEGER PRIMARY KEY, author_id INTEGER, title VARCHAR(255))",
		"INSERT INTO articles (id, author_id, title) VALUES (1, 1, 'First Article'), (2, 3, 'Second Article'), (3, 1, 'Third Article')",
	} {
		if _, err := c.Execute(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
}

// tupleArticles selects articles.id and articles.author_id as integers
// where the two match value with operator.
func tupleArticles(t *testing.T, c *database.Connection, value any, types []string, operator string) *database.SelectQuery {
	t.Helper()
	tuple := dbtest.NewTuple(t, []string{"articles.id", "articles.author_id"}, value, types, operator)
	return c.SelectQuery().Select("articles.id", "articles.author_id").From("articles").
		Where(tuple).OrderByAsc("articles.id").
		SetSelectTypeMap(database.NewTypeMap(map[string]string{"id": "integer", "author_id": "integer"}))
}

// aliasSubquery selects ArticlesAlias.id and ArticlesAlias.author_id of
// articles where conditions hold.
func aliasSubquery(c *database.Connection, conditions map[string]any) *database.SelectQuery {
	return c.SelectQuery().Select("ArticlesAlias.id", "ArticlesAlias.author_id").
		FromAs("ArticlesAlias", "articles").Where(conditions)
}

// fetchTuples runs q and returns its rows.
func fetchTuples(t *testing.T, q *database.SelectQuery) []map[string]any {
	t.Helper()
	stmt, err := q.Execute(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	rows, err := stmt.FetchAllAssoc()
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

// Ports: Database/QueryTests/TupleComparisonQueryTest::testInWithMultiResultSubquery, Database/QueryTests/TupleComparisonQueryTest::testInWithSingleResultSubquery, Database/QueryTests/TupleComparisonQueryTest::testEqualWithSingleResultSubquery
// Composite keys are matched against a subquery's rows (the ORM's
// subquery strategy for associations with two-column keys): every
// database finds the same rows, SQLite through the rewritten subquery.
func TestTupleComparisonSubquery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		authoredArticlesFixture(t, c)
		for _, tc := range []struct {
			operator   string
			conditions map[string]any
			want       []map[string]any
		}{
			{"IN", map[string]any{"ArticlesAlias.author_id": 1}, []map[string]any{
				{"id": int64(1), "author_id": int64(1)}, {"id": int64(3), "author_id": int64(1)},
			}},
			{"IN", map[string]any{"ArticlesAlias.id": 1}, []map[string]any{{"id": int64(1), "author_id": int64(1)}}},
			{"=", map[string]any{"ArticlesAlias.id": 1}, []map[string]any{{"id": int64(1), "author_id": int64(1)}}},
		} {
			got := fetchTuples(t, tupleArticles(t, c, aliasSubquery(c, tc.conditions), nil, tc.operator))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%s %v: %#v, want %#v", tc.operator, tc.conditions, got, tc.want)
			}
		}
	})
}

// Ports: Database/QueryTests/TupleComparisonQueryTest::testInWithMultiArrayValues, Database/QueryTests/TupleComparisonQueryTest::testEqualWithSingleArrayValue
// Lists of composite keys (the ORM loading rows by two-column keys) run on
// every database, SQLite included, which cannot take a list of row values
// on the right of IN.
func TestTupleComparisonArrayValues(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		c := dbtest.Open(t, dsn)
		authoredArticlesFixture(t, c)
		types := []string{"integer", "integer"}
		got := fetchTuples(t, tupleArticles(t, c, [][]int{{1, 1}, {3, 1}}, types, "IN"))
		want := []map[string]any{{"id": int64(1), "author_id": int64(1)}, {"id": int64(3), "author_id": int64(1)}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("IN: %#v, want %#v", got, want)
		}
		got = fetchTuples(t, tupleArticles(t, c, []int{1, 1}, types, "="))
		want = want[:1]
		if !reflect.DeepEqual(got, want) {
			t.Errorf("=: %#v, want %#v", got, want)
		}
	})
}

// Ports: Database/QueryTests/TupleComparisonQueryTest::testTransformWithInvalidOperator
// SQLite's rewrite has no form for NOT IN, so the query fails with an
// error naming the operator rather than running something else; MySQL and
// PostgreSQL run the comparison as written (the PHP case is skipped there).
func TestTupleComparisonInvalidOperator(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		authoredArticlesFixture(t, c)
		q := tupleArticles(t, c, aliasSubquery(c, map[string]any{"ArticlesAlias.author_id": 1}), nil, "NOT IN")
		stmt, err := q.Execute(context.Background())
		if kind == "sqlite" {
			if !errors.Is(err, database.ErrInvalidExpression) || !strings.Contains(err.Error(), "only supports the `IN` and `=` operators, `NOT IN` given") {
				t.Fatalf("NOT IN on SQLite: %v", err)
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		rows, err := stmt.FetchAllAssoc()
		if err != nil {
			t.Fatal(err)
		}
		if want := []map[string]any{{"id": int64(2), "author_id": int64(3)}}; !reflect.DeepEqual(rows, want) {
			t.Errorf("NOT IN: %#v, want %#v", rows, want)
		}
	})
}

// Ports: Database/QueryTests/TupleComparisonQueryTest::testEqualWithMultiResultSubquery
// A tuple = a subquery of several rows is a cardinality violation the
// server reports on MySQL and PostgreSQL; SQLite's rewrite compares with
// the first matching row and does not fail (the PHP case is skipped there),
// so the query returns rows rather than an error.
func TestTupleComparisonEqualMultiRowSubquery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		authoredArticlesFixture(t, c)
		q := tupleArticles(t, c, aliasSubquery(c, map[string]any{"ArticlesAlias.author_id": 1}), nil, "=")
		err := dbtest.StatementFailure(q.Execute(context.Background()))
		if kind == "sqlite" {
			if err != nil {
				t.Fatalf("SQLite: %v", err)
			}
			return
		}
		// SQLSTATE 21000 is the standard's cardinality violation.
		if err == nil || !strings.Contains(err.Error(), "21000") {
			t.Fatalf("%s: want a cardinality violation, got %v", kind, err)
		}
	})
}

// SQLite's rewrite of a tuple comparison, which the queries above run:
// a list of tuples becomes the conditions themselves with each value bound
// once with its position's type, a subquery selects 1 where its columns
// match the fields, and the portable tree is left as it was, so it can
// still be compiled for MySQL or PostgreSQL. Other drivers keep the tuple.
// A nil in a tuple is refused on SQLite, as the rewrite's field => nil
// condition is in CakePHP.
func TestTupleComparisonSqliteRewrite(t *testing.T) {
	sqlite, mysql := dbtest.NewDriver(t, "Sqlite"), dbtest.NewDriver(t, "Mysql")
	list := dbtest.NewTuple(t, []string{"a", "b"}, [][]any{{1, "x"}, {2, "y"}}, []string{"integer", "string"}, "IN")
	sql, b := dbtest.SQLOf(t, database.Translate(sqlite, list))
	if sql != "(((a = :c0 AND b = :c1) OR (a = :c2 AND b = :c3)))" {
		t.Errorf("list: %s", sql)
	}
	if got := b.Bindings(); len(got) != 4 || got[0].Type != "integer" || got[1].Type != "string" || got[2].Value != 2 || got[3].Value != "y" {
		t.Errorf("list bindings: %+v", got)
	}
	if sql, _ := dbtest.SQLOf(t, list); sql != "(a, b) IN ((:tuple0,:tuple1), (:tuple2,:tuple3))" {
		t.Errorf("the portable tuple changed: %s", sql)
	}
	if sql, _ := dbtest.SQLOf(t, database.Translate(mysql, list)); !strings.HasPrefix(sql, "(a, b) IN (") {
		t.Errorf("MySQL: %s", sql)
	}
	withNil := dbtest.NewTuple(t, []string{"a", "b"}, []any{1, nil}, nil, "=")
	if _, err := database.Translate(sqlite, withNil).SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
		t.Errorf("nil in a tuple on SQLite: %v", err)
	}
	// A tuple shorter or longer than the fields is refused, not rewritten
	// into conditions on the fields it has values for, which would drop
	// the rest of the filter (review 250).
	for name, value := range map[string]any{"short": []any{5}, "long": []any{5, 6, 7}} {
		short := dbtest.NewTuple(t, []string{"tenant_id", "id"}, value, nil, "=")
		if _, err := database.Translate(sqlite, short).SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
			t.Errorf("%s tuple on SQLite: %v", name, err)
		}
	}
	shortList := dbtest.NewTuple(t, []string{"tenant_id", "id"}, [][]any{{5, 1}, {6}}, nil, "IN")
	if _, err := database.Translate(sqlite, shortList).SQL(&database.ValueBinder{}); !errors.Is(err, database.ErrInvalidExpression) {
		t.Errorf("short tuple in a list on SQLite: %v", err)
	}

	c, err := database.Open("test", "sqlite:///:memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	sub := c.SelectQuery().Select("s.c", "s.d").FromAs("s", "t").Where(map[string]any{"s.e": 5})
	q := c.SelectQuery().Select("a").From("u").Where(dbtest.NewTuple(t, []string{"a", "b"}, sub, nil, "IN"))
	wantSQL(t, q, "SELECT a FROM u WHERE (1) = (SELECT (1) FROM t s WHERE (s.e = :c0 AND a = s.c AND b = s.d))")
}
