package database_test

import (
	"errors"
	"math"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// authorsJoin joins the authors fixture as "a" on the article's author.
func authorsJoin(q *database.SelectQuery) *database.SelectQuery {
	on := database.NewQueryExpression(nil, nil, "AND").EqualFields("author_id", "a.id")
	return q.Join(database.JoinInner, "authors", "a", on)
}

// Ports: Database/Query/SelectQueryTest::testSelectGroupBy
// GROUP BY takes names (quoted) after those of earlier calls, and
// Reset(ClauseGroup) is CakePHP's overwrite; the counts per group are the
// fixture's on every database.
func TestSelectGroupBy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery().SelectAs("total", "count(author_id)").Select("author_id").From("articles").
			Join(database.JoinInner, "authors", "a", "author_id = a.id").
			GroupBy("author_id").OrderBy(map[string]any{"total": "desc"})
		dbtest.WantRows(t, "by author", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{
			{"total": int64(2), "author_id": int64(1)}, {"total": int64(1), "author_id": int64(3)},
		})
		q.Reset(database.ClauseSelect, database.ClauseGroup).SelectAs("total", "count(title)").Select("name").
			GroupBy("name").OrderBy(map[string]any{"total": "asc"})
		dbtest.WantRows(t, "by name", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{
			{"total": int64(1), "name": "larry"}, {"total": int64(2), "name": "mariano"},
		})
		q.Select("articles.id").GroupBy("articles.id")
		if rows := dbtest.FetchAll(t, q); len(rows) != 3 {
			t.Errorf("grouped by article: %d rows, want 3", len(rows))
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectHaving
// HAVING filters the groups with typed conditions; Reset(ClauseHaving)
// replaces them, and a ConditionsFunc builds them as for WHERE.
func TestSelectHaving(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		typ := map[string]string{"count(author_id)": "integer"}
		q := authorsJoin(c.SelectQuery().SelectAs("total", "count(author_id)").Select("author_id").From("articles")).
			GroupBy("author_id").
			Having(map[string]any{"count(author_id) <": 2}, typ)
		dbtest.WantRows(t, "fewer than 2", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"total": int64(1), "author_id": int64(3)}})
		q.Reset(database.ClauseHaving).Having(map[string]any{"count(author_id)": 2}, typ)
		dbtest.WantRows(t, "exactly 2", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"total": int64(2), "author_id": int64(1)}})
		q.Reset(database.ClauseHaving).Having(func(e, _ *database.QueryExpression) any {
			return e.Add("count(author_id) = 1 + 1", nil)
		})
		dbtest.WantRows(t, "func", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"total": int64(2), "author_id": int64(1)}})
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectAndHaving
// Each Having call is joined to the earlier ones by AND (CakePHP's
// andHaving is gocake's Having), so contradicting conditions find no group.
func TestSelectAndHaving(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		typ := map[string]string{"count(author_id)": "integer"}
		base := func() *database.SelectQuery {
			return authorsJoin(c.SelectQuery().SelectAs("total", "count(author_id)").Select("author_id").From("articles")).
				GroupBy("author_id")
		}
		q := base().Having(map[string]any{"count(author_id) >": 2}, typ).Having(map[string]any{"count(author_id) <": 2}, typ)
		if rows := dbtest.FetchAll(t, q); len(rows) != 0 {
			t.Errorf("> 2 and < 2: %v, want no rows", rows)
		}
		q = base().Having(map[string]any{"count(author_id)": 2}, typ).Having(map[string]any{"count(author_id) >": 1}, typ)
		dbtest.WantRows(t, "= 2 and > 1", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"total": int64(2), "author_id": int64(1)}})
		q = base().Having(func(e, _ *database.QueryExpression) any {
			return e.Add("count(author_id) = 2 - 1", nil)
		})
		dbtest.WantRows(t, "func", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"total": int64(1), "author_id": int64(3)}})
	})
}

// Ports: Database/Query/SelectQueryTest::testHavingAliasCasingStringExpression
// A function written as text in a condition key keeps its spacing and
// DISTINCT in WHERE and HAVING alike when names are not quoted.
func TestHavingAliasCasingStringExpression(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.SelectQuery().Select("id").FromAs("Authors", "authors").
		Where(map[string]any{"FUNC( Authors.id) =": 1, "FUNC( Authors.id) IS NOT": nil}).
		Having(map[string]any{"COUNT(DISTINCT Authors.id) =": 1})
	got, err := database.CompileSelect(q, &database.ValueBinder{})
	want := "SELECT id FROM authors Authors WHERE (FUNC( Authors.id) = :c0 AND (FUNC( Authors.id)) IS NOT NULL) " +
		"HAVING COUNT(DISTINCT Authors.id) = :c1"
	if err != nil || got != want {
		t.Errorf("SQL = %s, %v\nwant  %s", got, err, want)
	}
}

// PostgreSQL refuses a select alias in HAVING, so the alias of a function
// field is replaced by the function there (PostgresCompiler), while the
// other databases accept the alias; the groups found are the same.
func TestHavingFunctionAlias(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery()
		q.SelectAs("total", q.Func().Count("author_id")).Select("author_id").From("articles").
			GroupBy("author_id").Having(map[string]any{"total >": 1}, map[string]string{"total": "integer"})
		sql, err := q.SQL(nil)
		if err != nil {
			t.Fatal(err)
		}
		having := sql[strings.Index(sql, " HAVING "):]
		if kind == "postgres" {
			if !regexp.MustCompile(`^ HAVING COUNT\(author_id\) > :c\d+$`).MatchString(having) {
				t.Errorf("postgres HAVING = %q, want the alias replaced by the function", having)
			}
		} else if !strings.Contains(having, c.QuoteIdentifier("total")) {
			t.Errorf("HAVING = %q, want the alias", having)
		}
		dbtest.WantRows(t, "rows", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"total": int64(2), "author_id": int64(1)}})
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectDistinctON, Database/Query/SelectQueryTest::testQuotingDistinctOn
// DISTINCT ON keeps one row per value: PostgreSQL writes it, SQLite and
// MySQL group by its fields instead; both return one row per author, and
// the fields are quoted.
func TestSelectDistinctOn(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		for _, q := range []*database.SelectQuery{
			c.SelectQuery().Select("author_id").DistinctOn("author_id").FromAs("a", "articles").OrderBy(map[string]any{"author_id": "ASC"}),
			c.SelectQuery().Select("author_id").DistinctOn().DistinctOn("author_id").FromAs("a", "articles").OrderBy(map[string]any{"author_id": "ASC"}),
		} {
			dbtest.WantRows(t, "authors", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"author_id": int64(1)}, {"author_id": int64(3)}})
		}
		sql, err := c.SelectQuery().Select("*").DistinctOn("something").SQL(nil)
		want := "SELECT * GROUP BY " + c.QuoteIdentifier("something")
		if kind == "postgres" {
			want = "SELECT DISTINCT ON (" + c.QuoteIdentifier("something") + ") *"
		}
		if err != nil || sql != want {
			t.Errorf("SQL = %s, %v; want %s", sql, err, want)
		}
		q := c.SelectQuery().Select("*").DistinctOn("a").Distinct(true)
		if got := dbtest.UnquotedSQL(t, q); got != "SELECT DISTINCT *" {
			t.Errorf("Distinct(true) after DistinctOn = %s, want plain DISTINCT", got)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testQuotingGroupBy
// GROUP BY names are quoted, an Expression is written in parentheses as
// it is, and an IdentifierExpression in it is quoted too.
func TestQuotingGroupBy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := func(field any) string {
			sql, err := c.SelectQuery().Select("*").GroupBy(field).SQL(nil)
			if err != nil {
				t.Fatal(err)
			}
			return sql
		}
		if got, want := q("something"), "GROUP BY "+c.QuoteIdentifier("something"); !strings.HasSuffix(got, want) {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		if got := q(database.NewQueryExpression("bar", nil, "")); !strings.HasSuffix(got, "GROUP BY (bar)") {
			t.Errorf("SQL = %s, want GROUP BY (bar)", got)
		}
		if got, want := q(database.NewIdentifierExpression("bar")), "GROUP BY ("+c.QuoteIdentifier("bar")+")"; !strings.HasSuffix(got, want) {
			t.Errorf("SQL = %s, want %s", got, want)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectModifiers
// Modifiers are written after SELECT as they are, in the order added,
// an Expression without parentheses, and are not quoted.
func TestSelectModifiers(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		base := func() *database.SelectQuery {
			return c.SelectQuery().Select("city", "state", "country").From("addresses")
		}
		for _, tc := range []struct {
			q    *database.SelectQuery
			want string
		}{
			{base().Modifier("DISTINCTROW"), "SELECT DISTINCTROW city, state, country FROM addresses"},
			{base().Modifier("DISTINCTROW", "SQL_NO_CACHE"), "SELECT DISTINCTROW SQL_NO_CACHE city, state, country FROM addresses"},
			{base().Modifier("DISTINCTROW").Modifier("SQL_NO_CACHE"), "SELECT DISTINCTROW SQL_NO_CACHE city, state, country FROM addresses"},
			{base().Modifier("TOP 10"), "SELECT TOP 10 city, state, country FROM addresses"},
			{base().Modifier(database.NewQueryExpression("EXPRESSION", nil, "")), "SELECT EXPRESSION city, state, country FROM addresses"},
		} {
			if got := dbtest.UnquotedSQL(t, tc.q); got != tc.want {
				t.Errorf("SQL = %s, want %s", got, tc.want)
			}
		}
		if _, err := base().Modifier(1).SQL(nil); !errors.Is(err, database.ErrInvalidQuery) {
			t.Errorf("an int modifier: %v, want ErrInvalidQuery", err)
		}
	})
}

// Ports: Database/QueryCompilerTest::testSelectWithHint
// Optimizer hints are a /*+ */ comment after SELECT where the database
// reads them (MySQL, PostgreSQL) and are left out on SQLite; the statement
// runs either way. A hint that would end its comment is refused.
func TestSelectWithHint(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery().Select("*").From("articles").OptimizerHint("TEST_HINT1(param)", "TEST_HINT2(param)")
		got, err := database.CompileSelect(q, &database.ValueBinder{})
		want := "SELECT /*+ TEST_HINT1(param) TEST_HINT2(param) */ * FROM articles"
		if kind == "sqlite" {
			want = "SELECT * FROM articles"
		}
		if err != nil || got != want {
			t.Errorf("compile = %s, %v; want %s", got, err, want)
		}
		if rows := dbtest.FetchAll(t, q); len(rows) != 3 {
			t.Errorf("%d rows, want 3", len(rows))
		}
		if kind != "sqlite" {
			if _, err := c.SelectQuery().Select("*").OptimizerHint("x */ DROP").SQL(nil); !errors.Is(err, database.ErrInvalidQuery) {
				t.Errorf("a hint with */: %v, want ErrInvalidQuery", err)
			}
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testAppendSelect
// The epilog is written at the very end of the statement, after WHERE.
func TestSelectEpilog(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().Select("id", "title").From("articles").Where(map[string]any{"id": 1}).Limit(1).Epilog("FOR UPDATE")
		sql := dbtest.UnquotedSQL(t, q)
		if want := "SELECT id, title FROM articles WHERE id = :c0 LIMIT 1 FOR UPDATE"; sql != want {
			t.Errorf("SQL = %s, want %s", sql, want)
		}
		q.Epilog(database.NewQueryExpression("/* end */", nil, ""))
		if got := dbtest.UnquotedSQL(t, q); !strings.HasSuffix(got, " /* end */") {
			t.Errorf("SQL = %s, want the expression epilog", got)
		}
		if got := dbtest.UnquotedSQL(t, q.Reset(database.ClauseEpilog)); strings.Contains(got, "end") {
			t.Errorf("SQL after Reset = %s, want no epilog", got)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectOffset
// OFFSET skips rows in the query's order on every database, and changing
// limit and offset on a query that already ran changes what it finds.
func TestSelectOffset(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		for offset, want := range []int64{1, 2, 3} {
			q := c.SelectQuery().Select("id").From("comments").Limit(1).Offset(offset).OrderBy(map[string]any{"id": "ASC"})
			dbtest.WantRows(t, "comments", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"id": want}})
		}
		q := c.SelectQuery().Select("id").From("articles").OrderBy(map[string]any{"id": "DESC"}).Limit(1).Offset(0)
		dbtest.WantRows(t, "first", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"id": int64(3)}})
		q.Limit(2).Offset(1)
		dbtest.WantRows(t, "next two", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"id": int64(2)}, {"id": int64(1)}})
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectPage, Database/Query/SelectQueryTest::testSelectPageWithOrder, Database/Query/SelectQueryTest::testPageShouldStartAtOne
// Page turns a page number into the offset of the query's limit (25 when
// it has none, or the limit given), pages start at 1, and a page of an
// ordered query holds the rows of that page in that order.
func TestSelectPage(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery().Select("id").From("comments").Limit(1).Page(1).OrderBy(map[string]any{"id": "asc"})
		dbtest.WantRows(t, "page 1", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"id": int64(1)}})
		q = c.SelectQuery().Select("id").From("comments").Limit(1).Page(2).OrderBy(map[string]any{"id": "asc"})
		dbtest.WantRows(t, "page 2", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"id": int64(2)}})

		for _, tc := range []struct {
			q    *database.SelectQuery
			want string
		}{
			{c.SelectQuery().Select("id").From("comments").Page(3, 10), "LIMIT 10 OFFSET 20"},
			{c.SelectQuery().Select("id").From("comments").Page(1), "LIMIT 25"},
			{c.SelectQuery().Select("id").From("comments").Page(1).Page(2), "LIMIT 25 OFFSET 25"},
			{c.SelectQuery().Select("id").From("comments").Page(math.MaxInt, 10), "LIMIT 10 OFFSET " + "9223372036854775807"},
		} {
			if got := dbtest.UnquotedSQL(t, tc.q); !strings.HasSuffix(got, tc.want) {
				t.Errorf("SQL = %s, want it to end %s", got, tc.want)
			}
		}

		ordered := c.SelectQuery()
		ordered.Select("id").SelectAs("ids_added", database.NewQueryExpression("(user_id + article_id)", nil, "")).
			From("comments").OrderBy(map[string]any{"ids_added": "asc"}).Limit(2).Page(3)
		dbtest.WantRows(t, "page 3 by sum", dbtest.Numbers(dbtest.FetchAll(t, ordered)), []map[string]any{
			{"id": int64(6), "ids_added": int64(4)}, {"id": int64(2), "ids_added": int64(5)},
		})

		_, err := c.SelectQuery().Select("*").From("comments").Page(0).SQL(nil)
		if !errors.Is(err, database.ErrInvalidQuery) || !strings.Contains(err.Error(), "pages must start at 1") {
			t.Errorf("Page(0): %v, want ErrInvalidQuery", err)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testCloneDistinctExpression, Database/Query/SelectQueryTest::testCloneGroupExpression, Database/Query/SelectQueryTest::testCloneHavingExpression, Database/Query/SelectQueryTest::testCloneModifierExpression, Database/Query/SelectQueryTest::testCloneEpilogExpression
// A clone owns the expressions of its DISTINCT ON, GROUP BY, HAVING,
// modifiers and epilog: changing them in the original (as the ORM does
// with a query it cloned to count) leaves the clone as it was.
func TestCloneGroupClauses(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	distinct := database.NewQueryExpression("distinct", nil, "AND")
	group := database.NewQueryExpression("group", nil, "AND")
	having := database.NewQueryExpression("having", nil, "AND")
	modifier := database.NewQueryExpression("modifier", nil, "AND")
	epilog := database.NewQueryExpression("epilog", nil, "AND")
	q := c.SelectQuery().Select("*").DistinctOn(distinct).GroupBy(group).Having(having).Modifier(modifier).Epilog(epilog)
	clone := q.Clone().(*database.SelectQuery)
	before := dbtest.UnquotedSQL(t, clone)
	if want := "SELECT modifier * GROUP BY (distinct) HAVING having epilog"; before != want {
		t.Errorf("clone = %s, want %s", before, want)
	}
	for _, e := range []*database.QueryExpression{distinct, group, having, modifier, epilog} {
		e.Add("changed", nil)
	}
	if got := dbtest.UnquotedSQL(t, clone); got != before {
		t.Errorf("clone after changing the original = %s, want %s", got, before)
	}
	if got := dbtest.UnquotedSQL(t, q); got == before {
		t.Errorf("original = %s, want it changed", got)
	}
}

// Ports: Database/Expression/FunctionExpressionTest::testFunctionWithDatabaseQuery
// A query given to a function is a subquery, written in parentheses.
func TestFunctionWithDatabaseQuery(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	f := database.NewFunctionExpression("MyFunction", []any{c.SelectQuery().Select("column")}, nil, "")
	sql, err := f.SQL(&database.ValueBinder{})
	if got := strings.NewReplacer(`"`, "", "`", "").Replace(sql); err != nil || got != "MyFunction((SELECT column))" {
		t.Errorf("SQL = %s, %v; want MyFunction((SELECT column))", sql, err)
	}
}

// A grouped or HAVING query is counted as a subquery, since its count is
// the number of groups, not of rows.
func TestSelectCountGrouped(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery().Select("author_id").From("articles").GroupBy("author_id")
		if n, err := q.Count(t.Context()); err != nil || n != 2 {
			t.Errorf("Count = %d, %v; want 2 groups", n, err)
		}
		q.Having(map[string]any{"count(author_id) >": 1}, map[string]string{"count(author_id)": "integer"})
		if n, err := q.Count(t.Context()); err != nil || n != 1 {
			t.Errorf("Count with HAVING = %d, %v; want 1", n, err)
		}
	})
}

// Ports: Database/QueryTests/AggregatesQueryTest::testFilters
// An aggregate's FILTER counts only the rows it matches on SQLite and
// PostgreSQL; MySQL has no FILTER clause (CakePHP skips it there), so
// the server refuses the statement instead of counting every row.
func TestAggregateFilters(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := c.SelectQuery()
		q.SelectAs("num_rows", q.Func().Count("*").Filter(map[string]any{"article_id": 2}, nil)).From("comments")
		if kind == "mysql" {
			if err := dbtest.StatementFailure(q.Execute(t.Context())); err == nil {
				t.Error("FILTER ran on MySQL, want a syntax error")
			}
			return
		}
		dbtest.WantRows(t, "filtered count", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"num_rows": int64(2)}})
	})
}
