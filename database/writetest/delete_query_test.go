package writetest

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// deleteSQL returns q's SQL with named placeholders and without quotes.
func deleteSQL(t *testing.T, q *database.DeleteQuery) string {
	t.Helper()
	sql, err := q.SQL(nil)
	if err != nil {
		t.Fatalf("SQL: %v", err)
	}
	return strings.NewReplacer(`"`, "", "`", "").Replace(sql)
}

// Ports: Database/Query/DeleteQueryTest::testDeleteWithAliasedFrom
// Most databases accept no table alias in a DELETE, so the alias is
// dropped and the conditions name the plain column; the statement then
// runs everywhere and deletes the rows.
func TestDeleteWithAliasedFrom(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.DeleteQuery("").FromAs("a", "authors").Where(map[string]any{"a.id !=": 99})
		if got, want := deleteSQL(t, q), "DELETE FROM authors WHERE id != :c0"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		res, err := q.Execute(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := res.RowsAffected(); n != 4 {
			t.Errorf("RowsAffected = %d, want 4", n)
		}
	})
}

// Ports: Database/Query/DeleteQueryTest::testDeleteStripAliasesFromConditions
// The aliases go from every comparison and identifier of the conditions,
// however deeply nested, but a subquery keeps its own: it reads its own
// tables, where the alias still means something.
func TestDeleteStripAliasesFromConditions(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.DeleteQuery("").FromAs("a", "authors")
	q.Where(map[string]any{"OR": []any{
		map[string]any{"a.id": 1},
		map[string]any{"a.name IS": nil},
		map[string]any{"a.email IS NOT": nil},
		map[string]any{"AND": []any{
			map[string]any{"b.name NOT IN": []string{"foo", "bar"}},
			map[string]any{"OR": []any{
				database.NewQueryExpression(nil, nil, "AND").Eq(database.NewIdentifierExpression("c.name"), "zap"),
				map[string]any{"d.name": "baz"},
				c.SelectQuery().Select("e.name").Where(map[string]any{"e.name": "oof"}),
			}},
		}},
	}})
	want := "DELETE FROM authors WHERE (" +
		"id = :c0 OR (name) IS NULL OR (email) IS NOT NULL OR (" +
		"name NOT IN (:c1,:c2) AND (" +
		"name = :c3 OR name = :c4 OR (SELECT e.name WHERE e.name = :c5)" +
		")))"
	if got := deleteSQL(t, q); got != want {
		t.Errorf("SQL =\n%s\nwant\n%s", got, want)
	}
}

// Ports: Database/Query/DeleteQueryTest::testAppendDelete
// The epilog ends the statement, so a RETURNING clause can follow the
// conditions.
func TestDeleteEpilog(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	sql := deleteSQL(t, c.DeleteQuery("articles").Where(map[string]any{"id": 1}).Epilog("RETURNING id"))
	if !strings.HasPrefix(sql, "DELETE FROM") || !strings.Contains(sql, "WHERE") || !strings.HasSuffix(sql, " RETURNING id") {
		t.Errorf("SQL = %s", sql)
	}
}

// Ports: Database/Query/DeleteQueryTest::testDeleteModifiers
// Modifiers follow DELETE in the order given, one call or several, so
// MySQL's IGNORE and QUICK can be asked for.
func TestDeleteModifiers(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.DeleteQuery("").From("authors").Where("1 = 1").Modifier("IGNORE")
	if got, want := deleteSQL(t, q), "DELETE IGNORE FROM authors WHERE 1 = 1"; got != want {
		t.Errorf("SQL = %s, want %s", got, want)
	}
	q = c.DeleteQuery("").From("authors").Where("1 = 1").Modifier("IGNORE", "QUICK")
	if got, want := deleteSQL(t, q), "DELETE IGNORE QUICK FROM authors WHERE 1 = 1"; got != want {
		t.Errorf("SQL = %s, want %s", got, want)
	}
	q.Reset(database.ClauseModifier).Comment("purge")
	if got, want := deleteSQL(t, q), "/* purge */ DELETE FROM authors WHERE 1 = 1"; got != want {
		t.Errorf("SQL = %s, want %s", got, want)
	}
	if _, err := q.Reset(database.ClauseOrder).SQL(nil); err == nil {
		t.Error("Reset(ClauseOrder) on a delete query: no error")
	}
}

// Ports: Database/QueryTests/CommonTableExpressionQueryTest::testWithInDeleteQuery
// A common table expression is written before DELETE, so the rows to
// delete can be chosen through it; the table's alias is dropped from the
// outer conditions but not from the CTE's or the subquery's. MariaDB has
// no CTE in a DELETE and refuses the statement (CakePHP skips it there).
func TestWithInDeleteQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.DeleteQuery("").
			With(func(cte *database.CommonTableExpression, sq *database.SelectQuery) *database.CommonTableExpression {
				sq.Select("articles.id").From("articles").Where(map[string]any{"articles.id !=": 1})
				return cte.Name("cte").Query(sq)
			}).
			FromAs("a", "articles").
			Where(func(exp, _ *database.QueryExpression) any {
				return exp.In("a.id", c.SelectQuery().Select("cte.id").From("cte"))
			})
		want := "WITH cte AS (SELECT articles.id FROM articles WHERE articles.id != :c0) " +
			"DELETE FROM articles WHERE id IN (SELECT cte.id FROM cte)"
		if got := deleteSQL(t, q); got != want {
			t.Errorf("SQL =\n%s\nwant\n%s", got, want)
		}
		_, err := q.Execute(context.Background())
		if kind == "mysql" && dbtest.IsMariaDB(t, c) {
			if err == nil {
				t.Error("MariaDB ran a DELETE with a CTE; want an error")
			}
			return
		}
		if err != nil {
			t.Fatal(err)
		}
		rows := dbtest.Numbers(dbtest.FetchAll(t, c.SelectQuery().Select("id", "author_id", "title", "body", "published").From("articles")))
		dbtest.WantRows(t, "articles left", rows, []map[string]any{{
			"id": int64(1), "author_id": int64(1), "title": "First Article", "body": "First Article Body", "published": "Y",
		}})
	})
}

// Ports: Database/QueryTests/CommonTableExpressionQueryTest::testWithRecursiveCte
// A recursive CTE is the anchor query UNION ALL the query that reads the
// CTE itself; WITH RECURSIVE is written for it, and the database counts
// from 1 to 3. MySQL and PostgreSQL get each query in parentheses.
func TestWithRecursiveCte(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().
			With(func(cte *database.CommonTableExpression, sq *database.SelectQuery) *database.CommonTableExpression {
				anchor := sq.Select(1)
				recursive := c.SelectQuery().
					Select(database.NewQueryExpression("col + 1", nil, "")).
					From("cte").
					Where(map[string]any{"col !=": 3}, map[string]string{"col": "integer"})
				return cte.Name("cte").Field("col").Query(anchor.UnionAll(recursive)).Recursive()
			}).
			Select("col").From("cte")
		want := "WITH RECURSIVE cte(col) AS (SELECT 1\nUNION ALL SELECT (col + 1) FROM cte WHERE col != :c0) SELECT col FROM cte"
		if kind != "sqlite" {
			want = "WITH RECURSIVE cte(col) AS ((SELECT 1)\nUNION ALL (SELECT (col + 1) FROM cte WHERE col != :c0)) SELECT col FROM cte"
		}
		if got := dbtest.UnquotedSQL(t, q); got != want {
			t.Errorf("SQL =\n%s\nwant\n%s", got, want)
		}
		dbtest.WantRows(t, "rows", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"col": int64(1)}, {"col": int64(2)}, {"col": int64(3)}})
	})
}

// Ports: Database/ConnectionTest::testDeleteQuery
// A connection's delete query takes the table, and its conditions take
// types, so a string id given for an integer column is bound as one.
func TestConnectionDeleteQuery(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		ctx := context.Background()
		for _, stmt := range []string{
			"CREATE TABLE things (id INTEGER PRIMARY KEY, title VARCHAR(20))",
			"INSERT INTO things (id, title) VALUES (1, 'a title'), (2, 'another title')",
		} {
			if _, err := c.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		types := map[string]string{"id": "integer"}
		if _, err := c.DeleteQuery("things").Where(map[string]any{"id": "1"}, types).Execute(ctx); err != nil {
			t.Fatal(err)
		}
		if _, err := c.DeleteQuery("things").Where(map[string]any{"id": 2}, types).Execute(ctx); err != nil {
			t.Fatal(err)
		}
		if n, err := c.SelectQuery().Select("*").From("things").Count(ctx); err != nil || n != 0 {
			t.Errorf("rows left = %d, %v; want 0", n, err)
		}
	})
}

// Ports: Database/QueryCompilerTest::testDelete, Database/QueryCompilerTest::testDeleteWithComment, Database/QueryCompilerTest::testDeleteWithOptimizerHint
// The compiler writes a comment before DELETE and optimizer hints after
// it (left out on SQLite, which has none), and each statement still runs
// on every database: a hint or comment must never make a delete invalid.
func TestDeleteCompile(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		hinted := "DELETE /*+ TEST_HINT1(param) TEST_HINT2(param) */ FROM articles WHERE id != :c0"
		if kind == "sqlite" {
			hinted = "DELETE FROM articles WHERE id != :c0"
		}
		for _, tc := range []struct {
			q    *database.DeleteQuery
			want string
		}{
			{c.DeleteQuery("").From("articles").Where(map[string]any{"id !=": 1}), "DELETE FROM articles WHERE id != :c0"},
			{c.DeleteQuery("").From("articles").Where(map[string]any{"id !=": 1}).Comment("This is a test"), "/* This is a test */ DELETE FROM articles WHERE id != :c0"},
			{c.DeleteQuery("").From("articles").Where(map[string]any{"id !=": 1}).OptimizerHint("TEST_HINT1(param)", "TEST_HINT2(param)"), hinted},
		} {
			if got := deleteSQL(t, tc.q); got != tc.want {
				t.Errorf("SQL = %s, want %s", got, tc.want)
			}
			if _, err := tc.q.Execute(context.Background()); err != nil {
				t.Errorf("%s: %v", tc.want, err)
			}
		}
		rows := dbtest.FetchAll(t, c.SelectQuery().Select("id").From("articles"))
		if len(rows) != 1 {
			t.Errorf("%d articles left, want 1", len(rows))
		}
	})
}
