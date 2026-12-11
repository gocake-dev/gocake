package database_test

import (
	"context"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/QueryCompilerTest::testSelectFrom, Database/QueryCompilerTest::testSelectWhere, Database/QueryCompilerTest::testSelectWithComment
// The compiler writes the parts in order with named placeholders and
// leaves the names as the query holds them (quoting is the driver's step
// before compiling), and the compiled query finds the fixture's rows.
func TestQueryCompilerSelect(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		for _, tc := range []struct {
			q    *database.SelectQuery
			sql  string
			rows int
		}{
			{c.SelectQuery().Select("*").From("articles"), "SELECT * FROM articles", 3},
			{c.SelectQuery().Select("*").From("articles").Where(map[string]any{"author_id": 1}), "SELECT * FROM articles WHERE author_id = :c0", 2},
			{c.SelectQuery().Select("*").From("articles").Comment("This is a test"), "/* This is a test */ SELECT * FROM articles", 3},
		} {
			got, err := database.CompileSelect(tc.q, &database.ValueBinder{})
			if err != nil || got != tc.sql {
				t.Errorf("compile = %q, %v; want %q", got, err, tc.sql)
			}
			if rows := dbtest.FetchAll(t, tc.q); len(rows) != tc.rows {
				t.Errorf("%s: %d rows, want %d", tc.sql, len(rows), tc.rows)
			}
		}
		if _, _, err := c.SelectQuery().Select("*").From("articles").Comment("x */ DROP TABLE articles; /*").Statement(); err == nil {
			t.Error("a comment closing itself was written")
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectFieldsOnly, Database/Query/SelectQueryTest::testSelectFieldsFromTable, Database/Query/SelectQueryTest::testSelectAliasedFieldsFromTable, Database/Query/SelectQueryTest::testSelectAliasedTables
// Fields and tables add up across calls and Reset starts a clause again
// (CakePHP's $overwrite); aliases name the columns read back, and an
// expression is a field of its own.
func TestSelectFieldsAndTables(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)

		// gocake always quotes (CakePHP's test turns auto-quoting off), and
		// the quoter takes "1 + 1" for a name, so the sums are expressions.
		sum := func(s string) *database.QueryExpression { return database.NewQueryExpression(s, nil, "") }
		q := c.SelectQuery().Select(sum("1 + 1"))
		if got := firstRow(t, q); !reflect.DeepEqual(got, []int64{2}) {
			t.Errorf("1 + 1 = %v", got)
		}
		q.Select(sum("1 + 3"))
		if got := firstRow(t, q); !reflect.DeepEqual(got, []int64{2, 4}) {
			t.Errorf("1 + 1, 1 + 3 = %v", got)
		}
		q.Reset(database.ClauseSelect).Select(sum("1 + 2"), sum("1 + 5"))
		if got := firstRow(t, q); !reflect.DeepEqual(got, []int64{3, 6}) {
			t.Errorf("overwritten = %v", got)
		}

		q = c.SelectQuery().Select("body", "author_id").From("articles").OrderByAsc("articles.id")
		got := dbtest.FetchAll(t, q)
		dbtest.WantRows(t, "fields from table", got[:2], []map[string]any{
			{"body": "First Article Body", "author_id": int64(1)},
			{"body": "Second Article Body", "author_id": int64(3)},
		})
		q.Select("name").From("authors").Reset(database.ClauseOrder).OrderBy([]any{map[string]any{"name": "desc"}, map[string]any{"articles.id": "asc"}})
		got = dbtest.FetchAll(t, q)
		dbtest.WantRows(t, "appended table", got[:3], []map[string]any{
			{"body": "First Article Body", "author_id": int64(1), "name": "nate"},
			{"body": "Second Article Body", "author_id": int64(3), "name": "nate"},
			{"body": "Third Article Body", "author_id": int64(1), "name": "nate"},
		})
		q.Reset(database.ClauseSelect, database.ClauseFrom, database.ClauseOrder).Select("name").From("authors").OrderBy(map[string]any{"name": "desc"})
		got = dbtest.FetchAll(t, q)
		dbtest.WantRows(t, "overwritten tables", got[:2], []map[string]any{{"name": "nate"}, {"name": "mariano"}})

		got = dbtest.FetchAll(t, c.SelectQuery().SelectAs("text", "comment").Select("article_id").From("comments").OrderByAsc("id"))
		dbtest.WantRows(t, "aliased field", got[:2], []map[string]any{
			{"text": "First Comment for First Article", "article_id": int64(1)},
			{"text": "Second Comment for First Article", "article_id": int64(1)},
		})
		got = dbtest.FetchAll(t, c.SelectQuery().SelectAs("text", "comment").SelectAs("article", "article_id").From("comments").OrderByAsc("id"))
		dbtest.WantRows(t, "aliased fields", got[:1], []map[string]any{{"text": "First Comment for First Article", "article": int64(1)}})
		got = dbtest.FetchAll(t, c.SelectQuery().SelectAs("text", "comment").Select("article_id").SelectAs("foo", "comment").From("comments").OrderByAsc("id"))
		dbtest.WantRows(t, "appended aliases", got[:1], []map[string]any{
			{"foo": "First Comment for First Article", "text": "First Comment for First Article", "article_id": int64(1)},
		})
		got = dbtest.Numbers(dbtest.FetchAll(t, c.SelectQuery().SelectAs("text", "comment").
			SelectAs("two", database.NewQueryExpression("1 + 1", nil, "")).
			SelectAs("three", database.NewQueryExpression(map[string]any{"article_id +": 2}, nil, "")).
			From("comments").OrderByAsc("id")))
		dbtest.WantRows(t, "expressions", got[:1], []map[string]any{{"text": "First Comment for First Article", "two": int64(2), "three": int64(3)}})

		q = c.SelectQuery().SelectAs("text", "a.body").Select("a.author_id").FromAs("a", "articles").OrderByAsc("a.id")
		got = dbtest.FetchAll(t, q)
		dbtest.WantRows(t, "aliased table", got[:2], []map[string]any{
			{"text": "First Article Body", "author_id": int64(1)},
			{"text": "Second Article Body", "author_id": int64(3)},
		})
		q.SelectAs("name", "b.name").FromAs("b", "authors").Reset(database.ClauseOrder).
			OrderBy([]any{map[string]any{"text": "desc"}, map[string]any{"name": "desc"}})
		got = dbtest.FetchAll(t, q)
		dbtest.WantRows(t, "aliased tables", got[:2], []map[string]any{
			{"text": "Third Article Body", "author_id": int64(1), "name": "nate"},
			{"text": "Third Article Body", "author_id": int64(1), "name": "mariano"},
		})
	})
}

// firstRow runs q and returns its first row's columns as integers, by
// position (PostgreSQL names every computed column ?column?).
func firstRow(t *testing.T, q *database.SelectQuery) []int64 {
	t.Helper()
	stmt, err := q.Execute(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stmt.Close() }()
	row, err := stmt.FetchNum()
	if err != nil || row == nil {
		t.Fatalf("no row: %v", err)
	}
	out := make([]int64, len(row))
	for i := range row {
		if err := dbtest.ScanValues(row[i:i+1], &out[i]); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// Ports: Database/Query/SelectQueryTest::testSelectWithJoins, Database/Query/SelectQueryTest::testSelectAliasedJoins, Database/Query/SelectQueryTest::testSelectLeftJoin, Database/Query/SelectQueryTest::testSelectRightJoin
// Joins take conditions in every form, including typed values, a join
// without conditions is a cross join, and Reset replaces the joins.
func TestSelectJoins(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		expr := func() *database.QueryExpression { return database.NewQueryExpression(nil, nil, "") }

		q := c.SelectQuery().Select("title", "name").From("articles").
			Join(database.JoinInner, "authors", "a", expr().EqualFields("author_id", "a.id")).
			OrderBy(map[string]any{"title": "asc"})
		rows := dbtest.FetchAll(t, q)
		if len(rows) != 3 {
			t.Fatalf("joined rows = %v", rows)
		}
		dbtest.WantRows(t, "join", rows[:2], []map[string]any{{"title": "First Article", "name": "mariano"}, {"title": "Second Article", "name": "larry"}})
		q.Reset(database.ClauseJoin).Join(database.JoinInner, "authors", "", nil)
		if rows := dbtest.FetchAll(t, q); len(rows) != 12 {
			t.Errorf("a join without conditions found %d rows, want the 12 of a cross join", len(rows))
		}
		q.Reset(database.ClauseJoin).Join(database.JoinInner, "authors", "", expr().EqualFields("author_id", "authors.id"))
		rows = dbtest.FetchAll(t, q)
		if len(rows) != 3 {
			t.Fatalf("rejoined rows = %v", rows)
		}
		dbtest.WantRows(t, "rejoin", rows[:2], []map[string]any{{"title": "First Article", "name": "mariano"}, {"title": "Second Article", "name": "larry"}})

		rows = dbtest.FetchAll(t, c.SelectQuery().Select("title", "name").From("articles").
			Join(database.JoinInner, "authors", "a", nil).
			OrderBy([]any{map[string]any{"name": "desc"}, map[string]any{"articles.id": "asc"}}))
		dbtest.WantRows(t, "aliased cross join", rows[:2], []map[string]any{{"title": "First Article", "name": "nate"}, {"title": "Second Article", "name": "nate"}})
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("title", "name").From("articles").
			Join(database.JoinInner, "authors", "a", expr().Add("author_id = a.id", nil)).
			OrderBy(map[string]any{"title": "asc"}))
		dbtest.WantRows(t, "SQL condition", rows[:2], []map[string]any{{"title": "First Article", "name": "mariano"}, {"title": "Second Article", "name": "larry"}})

		at := time.Date(2007, 3, 18, 10, 45, 23, 0, time.UTC)
		types := map[string]string{"created": "datetime"}
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("title").SelectAs("name", "c.comment").From("articles").
			Join(database.JoinInner, "comments", "c", map[string]any{"created": at}, types).OrderByAsc("articles.id"))
		dbtest.WantRows(t, "typed join condition", rows[:1], []map[string]any{{"title": "First Article", "name": "First Comment for First Article"}})

		rows = dbtest.FetchAll(t, c.SelectQuery().Select("title").SelectAs("name", "c.comment").From("articles").
			Join(database.JoinLeft, "comments", "c", map[string]any{"created <": at}, types).OrderByAsc("articles.id"))
		dbtest.WantRows(t, "left join", rows[:1], []map[string]any{{"title": "First Article", "name": nil}})
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("title").SelectAs("name", "c.comment").From("articles").
			Join(database.JoinLeft, "comments", "c", map[string]any{"created >": at}, types).OrderBy([]any{map[string]any{"created": "asc"}, map[string]any{"articles.id": "asc"}}))
		dbtest.WantRows(t, "left join after", rows[:1], []map[string]any{{"title": "First Article", "name": "Second Comment for First Article"}})

		// CakePHP skips RIGHT joins on SQLite; the SQLite gocake links has them.
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("title").SelectAs("name", "c.comment").From("articles").
			Join(database.JoinRight, "comments", "c", map[string]any{"created <": at}, types).OrderByAsc("c.id"))
		if len(rows) != 6 {
			t.Fatalf("right join rows = %v", rows)
		}
		dbtest.WantRows(t, "right join", rows[:1], []map[string]any{{"title": nil, "name": "First Comment for First Article"}})
	})
}

// Ports: Database/Query/SelectQueryTest::testSuqueryInFrom, Database/Query/SelectQueryTest::testSubqueryInWhere, Database/Query/SelectQueryTest::testSubqueryInSelect, Database/Query/SelectQueryTest::testSubqueryInJoin, Database/Query/SelectQueryTest::testSubqueryExistsWhere
// A query is an expression: in FROM, in a condition, as a field, as a
// joined table and under EXISTS it is written in parentheses, quoted for
// the driver, with its values bound in the outer statement's order.
func TestSelectSubqueries(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		at := time.Date(2007, 3, 18, 10, 45, 23, 0, time.UTC)
		types := map[string]string{"created": "datetime"}

		sub := c.SelectQuery().Select("id", "comment").From("comments").Where(map[string]any{"created >": at}, types)
		rows := dbtest.FetchAll(t, c.SelectQuery().SelectAs("say", "comment").FromAs("b", sub).Where(map[string]any{"id !=": 3}).OrderByAsc("id"))
		dbtest.WantRows(t, "subquery in FROM", rows, []map[string]any{
			{"say": "Second Comment for First Article"},
			{"say": "Fourth Comment for First Article"},
			{"say": "First Comment for Second Article"},
			{"say": "Second Comment for Second Article"},
		})

		sub = c.SelectQuery().Select("id").From("authors").Where(map[string]any{"id": 1})
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("name").From("authors").Where(map[string]any{"id !=": sub}).OrderByAsc("id"))
		dbtest.WantRows(t, "subquery in WHERE", rows, []map[string]any{{"name": "nate"}, {"name": "larry"}, {"name": "garrett"}})
		sub = c.SelectQuery().Select("id").From("comments").Where(map[string]any{"created >": at}, types)
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("name").From("authors").Where(map[string]any{"id not in": sub}))
		dbtest.WantRows(t, "NOT IN subquery", rows, []map[string]any{{"name": "mariano"}})

		sub = c.SelectQuery().Select("name").FromAs("b", "authors").
			Where([]any{database.NewQueryExpression(nil, nil, "").EqualFields("b.id", "a.id")})
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("id").SelectAs("name", sub).FromAs("a", "comments").OrderByAsc("id"))
		dbtest.WantRows(t, "subquery as a field", rows, []map[string]any{
			{"id": int64(1), "name": "mariano"}, {"id": int64(2), "name": "nate"}, {"id": int64(3), "name": "larry"},
			{"id": int64(4), "name": "garrett"}, {"id": int64(5), "name": nil}, {"id": int64(6), "name": nil},
		})
		sub = c.SelectQuery().Select("name").FromAs("b", "authors").Where(map[string]any{"name": "mariano"}, map[string]string{"name": "string"})
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("id").SelectAs("name", sub).FromAs("a", "articles").OrderByAsc("id"))
		dbtest.WantRows(t, "typed subquery as a field", rows, []map[string]any{
			{"id": int64(1), "name": "mariano"}, {"id": int64(2), "name": "mariano"}, {"id": int64(3), "name": "mariano"},
		})

		sub = c.SelectQuery().Select("*").From("authors")
		q := c.SelectQuery().Select("title", "name").From("articles").Join(database.JoinInner, sub, "b", nil)
		if rows := dbtest.FetchAll(t, q); len(rows) != 12 {
			t.Errorf("cross join with a subquery: %d rows, want 12", len(rows))
		}
		sub.Where(map[string]any{"id": 1})
		if rows := dbtest.FetchAll(t, q); len(rows) != 3 {
			t.Errorf("subquery changed after joining: %d rows, want 3", len(rows))
		}
		q.Reset(database.ClauseJoin).Join(database.JoinInner, sub, "b", []any{database.NewQueryExpression(nil, nil, "").EqualFields("b.id", "articles.id")})
		if rows := dbtest.FetchAll(t, q); len(rows) != 1 {
			t.Errorf("joined subquery with conditions: %d rows, want 1", len(rows))
		}

		correlated := func() *database.SelectQuery {
			return c.SelectQuery().Select("id").From("articles").Where(func(exp, _ *database.QueryExpression) any {
				return exp.EqualFields("authors.id", "articles.author_id")
			})
		}
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("id").From("authors").Where(func(exp, _ *database.QueryExpression) any {
			return exp.Exists(correlated())
		}).OrderByAsc("id"))
		dbtest.WantRows(t, "EXISTS", rows, []map[string]any{{"id": int64(1)}, {"id": int64(3)}})
		rows = dbtest.FetchAll(t, c.SelectQuery().Select("id").From("authors").Where(func(exp, _ *database.QueryExpression) any {
			return exp.NotExists(correlated())
		}).OrderByAsc("id"))
		dbtest.WantRows(t, "NOT EXISTS", rows, []map[string]any{{"id": int64(2)}, {"id": int64(4)}})
	})
}

// Ports: Database/Query/SelectQueryTest::testQuotingSelectFieldsAndAlias, Database/Query/SelectQueryTest::testQuotingFromAndAlias, Database/Query/SelectQueryTest::testQuotingJoinsAndAlias, Database/Query/SelectQueryTest::testIsNullAutoQuoting
// Names and aliases in every clause are quoted for the driver, while SQL
// text that is not a name and expressions are written as they are.
func TestSelectQuoting(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		quoted := func(pattern string, q *database.SelectQuery) {
			t.Helper()
			var b database.ValueBinder
			sql, err := q.SQL(&b)
			pattern = strings.NewReplacer("<", "[`\"\\[]", ">", "[`\"\\]]").Replace(pattern)
			if err != nil || !regexp.MustCompile(pattern).MatchString(sql) {
				t.Errorf("SQL = %q, %v; want it to match %s", sql, err, pattern)
			}
		}
		expr := func(s string) *database.QueryExpression { return database.NewQueryExpression(s, nil, "") }
		quoted(`SELECT <something>$`, c.SelectQuery().Select("something"))
		quoted(`SELECT <something> AS <foo>$`, c.SelectQuery().SelectAs("foo", "something"))
		quoted(`SELECT 1 AS <foo>$`, c.SelectQuery().SelectAs("foo", 1))
		quoted(`SELECT <1 \+ 1> AS <foo>$`, c.SelectQuery().SelectAs("foo", "1 + 1"))
		quoted(`SELECT \(1 \+ 1\) AS <foo>$`, c.SelectQuery().SelectAs("foo", expr("1 + 1")))
		quoted(`<bar>`, c.SelectQuery().SelectAs("foo", database.NewIdentifierExpression("bar")))

		quoted(`FROM <something>`, c.SelectQuery().Select("*").From("something"))
		quoted(`FROM <something> <foo>$`, c.SelectQuery().Select("*").FromAs("foo", "something"))
		quoted(`FROM \(bar\) <foo>$`, c.SelectQuery().Select("*").FromAs("foo", expr("bar")))

		quoted(`JOIN <something>`, c.SelectQuery().Select("*").Join(database.JoinInner, "something", "", nil))
		quoted(`JOIN <something> <foo>`, c.SelectQuery().Select("*").Join(database.JoinInner, "something", "foo", nil))
		quoted(`JOIN \(bar\) <foo>`, c.SelectQuery().Select("*").Join(database.JoinInner, expr("bar"), "foo", nil))
		quoted(`JOIN <Order> <orders> ON 1 = 1`, c.SelectQuery().Select("*").Join(database.JoinInner, "Order", "orders", []any{"1 = 1"}))

		quoted(`WHERE \(<field>\) IS NULL`, c.SelectQuery().Select("*").From("things").Where(func(exp, _ *database.QueryExpression) any {
			return exp.IsNull("field")
		}))
		quoted(`WHERE \(<field>\) IS NOT NULL`, c.SelectQuery().Select("*").From("things").Where(func(exp, _ *database.QueryExpression) any {
			return exp.IsNotNull("field")
		}))
	})
}
