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

// The fixture's row counts, CakePHP's SelectQueryTest constants.
const (
	articleCount = 3
	commentCount = 6
	authorCount  = 4
)

// commentsQuery selects fields from the comments fixture as "c".
func commentsQuery(c *database.Connection, fields ...any) *database.SelectQuery {
	return c.SelectQuery().Select(fields...).FromAs("c", "comments")
}

// refused asserts that the database rejects q: SQLite has no ORDER BY in
// the queries of a set operation (gocake does not parenthesise them there,
// as CakePHP does not) and no INTERSECT ALL or EXCEPT ALL.
func refused(t *testing.T, q *database.SelectQuery) {
	t.Helper()
	if err := dbtest.StatementFailure(q.Execute(context.Background())); err == nil {
		sql, _ := q.SQL(nil)
		t.Errorf("%s ran on SQLite; want an error", sql)
	}
}

// rowCount runs q and returns how many rows it found.
func rowCount(t *testing.T, q *database.SelectQuery) int {
	t.Helper()
	return len(dbtest.FetchAll(t, q))
}

// Ports: Database/Query/SelectQueryTest::testUnion
// UNION combines the rows of two queries without duplicates; a query
// added later joins the list, the combined query sees later changes to a
// query it holds (it holds the query, not a copy), and Reset(ClauseUnion)
// is CakePHP's overwrite.
func TestUnion(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		union := c.SelectQuery().Select("id", "title").FromAs("a", "articles")
		q := commentsQuery(c, "id", "comment").Union(union)
		rows := dbtest.FetchAll(t, q)
		if len(rows) != commentCount+articleCount {
			t.Fatalf("first union: %d rows, want %d", len(rows), commentCount+articleCount)
		}

		union.SelectAs("foo", "id").SelectAs("bar", "title")
		union = c.SelectQuery().Select("id", "name").SelectAs("other", "id").SelectAs("nameish", "name").
			FromAs("b", "authors").Where(map[string]any{"id": 1}).OrderBy(map[string]any{"id": "desc"})
		q.SelectAs("foo", "id").SelectAs("bar", "comment").Union(union)
		rows2 := dbtest.FetchAll(t, q)
		if len(rows2) != commentCount+authorCount {
			t.Errorf("two unions: %d rows, want %d", len(rows2), commentCount+authorCount)
		}
		if reflect.DeepEqual(rows, rows2) {
			t.Error("two unions found the rows of one")
		}

		union = c.SelectQuery().Select("id", "title").FromAs("c", "articles")
		q.Reset(database.ClauseSelect, database.ClauseUnion).Select("id", "comment").Union(union)
		if rows3 := dbtest.FetchAll(t, q); len(rows3) != commentCount+articleCount || !sameRows(rows, rows3) {
			t.Errorf("after reset: %v, want %v", rows3, rows)
		}
	})
}

// sameRows reports whether a and b hold the same rows in any order (a
// UNION's order is the database's).
func sameRows(a, b []map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	used := make([]bool, len(b))
next:
	for _, ra := range a {
		for i, rb := range b {
			if !used[i] && reflect.DeepEqual(ra, rb) {
				used[i] = true
				continue next
			}
		}
		return false
	}
	return true
}

// Ports: Database/Query/SelectQueryTest::testUnionOrderBy
// Where the database accepts it, each query of a UNION keeps its own
// ORDER BY, written in its own parentheses.
func TestUnionOrderBy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		union := c.SelectQuery().Select("id", "title").FromAs("a", "articles").OrderBy(map[string]any{"a.id": "asc"})
		q := commentsQuery(c, "id", "comment").OrderBy(map[string]any{"c.id": "asc"}).Union(union)
		if kind == "sqlite" {
			refused(t, q)
			return
		}
		if n := rowCount(t, q); n != commentCount+articleCount {
			t.Errorf("%d rows, want %d", n, commentCount+articleCount)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testUnionAll
// UNION ALL keeps the rows a UNION would remove, so mixing them adds the
// author's row to the rows of the others.
func TestUnionAll(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		union := c.SelectQuery().Select("id", "title").FromAs("a", "articles")
		q := commentsQuery(c, "id", "comment").Union(union)
		rows := dbtest.FetchAll(t, q)
		if len(rows) != articleCount+commentCount {
			t.Fatalf("union: %d rows, want %d", len(rows), articleCount+commentCount)
		}
		union.SelectAs("foo", "id").SelectAs("bar", "title")
		union = c.SelectQuery().Select("id", "name").SelectAs("other", "id").SelectAs("nameish", "name").
			FromAs("b", "authors").Where(map[string]any{"id": 1}).OrderBy(map[string]any{"id": "desc"})
		q.SelectAs("foo", "id").SelectAs("bar", "comment").UnionAll(union)
		rows2 := dbtest.FetchAll(t, q)
		if len(rows2) != 1+commentCount+articleCount {
			t.Errorf("union all: %d rows, want %d", len(rows2), 1+commentCount+articleCount)
		}
		if reflect.DeepEqual(rows, rows2) {
			t.Error("union all found the rows of the union")
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testIntersect
// INTERSECT keeps the rows both queries find; a second INTERSECT narrows
// the result further and Reset(ClauseIntersect) starts the list again.
func TestIntersect(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		intersect := commentsQuery(c, "id", "comment").Where(map[string]any{"article_id": 1})
		q := commentsQuery(c, "id", "comment").Intersect(intersect)
		rows := dbtest.FetchAll(t, q)
		if want := rowCount(t, intersect); len(rows) != want || want != 4 {
			t.Fatalf("intersect: %d rows, want %d (4)", len(rows), want)
		}

		intersect.SelectAs("foo", "id").SelectAs("bar", "comment")
		intersect = commentsQuery(c, "id", "comment").SelectAs("other", "id").SelectAs("nameish", "comment").
			Where(database.NewQueryExpression(nil, nil, "AND").Like("comment", "%First%")).
			OrderBy(map[string]any{"id": "desc"})
		expected := rowCount(t, q.SelectAs("foo", "id").SelectAs("bar", "comment"))
		q.SelectAs("foo", "id").SelectAs("bar", "comment").Intersect(intersect)
		rows2 := dbtest.FetchAll(t, q)
		if len(rows2) != expected {
			t.Errorf("two intersects: %d rows, want %d", len(rows2), expected)
		}
		if reflect.DeepEqual(rows, rows2) {
			t.Error("two intersects found the rows of one")
		}

		intersect = c.SelectQuery().Select("id", "comment").Where(map[string]any{"article_id": 1}).FromAs("c", "comments")
		q.Reset(database.ClauseSelect, database.ClauseIntersect).Select("id", "comment").Intersect(intersect)
		rows3 := dbtest.FetchAll(t, q)
		if want := rowCount(t, intersect); len(rows3) != want || !sameRows(rows, rows3) {
			t.Errorf("after reset: %v, want %v", rows3, rows)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testIntersectOrderBy
// Each query of an INTERSECT keeps its own ORDER BY where the database
// accepts it.
func TestIntersectOrderBy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		intersect := commentsQuery(c, "id", "comment").Where(map[string]any{"article_id": 1}).OrderBy(map[string]any{"c.id": "asc"})
		q := commentsQuery(c, "id", "comment").OrderBy(map[string]any{"c.id": "asc"}).Intersect(intersect)
		if kind == "sqlite" {
			refused(t, q)
			return
		}
		if got, want := rowCount(t, q), rowCount(t, intersect); got != want {
			t.Errorf("%d rows, want %d", got, want)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testIntersectAll
// INTERSECT ALL keeps duplicate rows: the user/article pairs of the
// comments that mention "First" appear as often as they occur.
func TestIntersectAll(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		intersect := commentsQuery(c, "id", "comment").Where(map[string]any{"article_id": 1})
		q := commentsQuery(c, "id", "comment").IntersectAll(intersect)
		if kind == "sqlite" {
			refused(t, q)
			return
		}
		rows := dbtest.FetchAll(t, q)
		if want := rowCount(t, intersect); len(rows) != want {
			t.Fatalf("intersect all: %d rows, want %d", len(rows), want)
		}
		intersect = commentsQuery(c, "article_id", "user_id").
			Where(database.NewQueryExpression(nil, nil, "AND").Like("comment", "%First%")).
			OrderBy(map[string]any{"id": "desc"})
		expected := rowCount(t, intersect)
		q.Reset(database.ClauseSelect, database.ClauseIntersect).Select("article_id", "user_id").IntersectAll(intersect)
		rows2 := dbtest.FetchAll(t, q)
		if len(rows2) != expected {
			t.Errorf("second intersect all: %d rows, want %d", len(rows2), expected)
		}
		if reflect.DeepEqual(rows, rows2) {
			t.Error("second intersect all found the rows of the first")
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testExcept
// EXCEPT removes the rows the second query finds, with aliased fields and
// the second query's ORDER BY ordering the result on SQLite;
// Reset(ClauseExcept) is CakePHP's overwrite.
func TestExcept(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		all := rowCount(t, commentsQuery(c, "id", "comment"))
		except := commentsQuery(c, "id", "comment").Where(map[string]any{"article_id": 1})
		q := commentsQuery(c, "id", "comment").Except(except)
		rows := dbtest.FetchAll(t, q)
		if want := all - rowCount(t, except); len(rows) != want || want != 2 {
			t.Fatalf("except: %d rows, want %d (2)", len(rows), want)
		}

		except = c.SelectQuery().SelectAs("foo", "id").SelectAs("bar", "comment").FromAs("c", "comments").
			Where(map[string]any{"article_id": 2}).OrderBy(map[string]any{"foo": "desc"})
		expected := rowCount(t, c.SelectQuery().SelectAs("foo", "id").SelectAs("bar", "comment").FromAs("c", "comments")) -
			rowCount(t, except)
		q = c.SelectQuery().SelectAs("foo", "id").SelectAs("bar", "comment").FromAs("c", "comments").Except(except)
		rows2 := dbtest.FetchAll(t, q)
		if len(rows2) != expected {
			t.Errorf("aliased except: %d rows, want %d", len(rows2), expected)
		}
		if reflect.DeepEqual(rows, rows2) {
			t.Error("aliased except found the rows of the first")
		}

		except = c.SelectQuery().Select("id", "comment").Where(map[string]any{"article_id": 1}).FromAs("c", "comments")
		q = commentsQuery(c, "id", "comment").Except(c.SelectQuery().Select("id", "comment").FromAs("c", "comments")).
			Reset(database.ClauseExcept).Except(except)
		rows3 := dbtest.FetchAll(t, q)
		if want := all - rowCount(t, except); len(rows3) != want || !sameRows(rows, rows3) {
			t.Errorf("after reset: %v, want %v", rows3, rows)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testExceptOrderBy
// Each query of an EXCEPT keeps its own ORDER BY where the database
// accepts it.
func TestExceptOrderBy(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		except := commentsQuery(c, "id", "comment").Where(map[string]any{"article_id": 1}).OrderBy(map[string]any{"c.id": "asc"})
		q := commentsQuery(c, "id", "comment").OrderBy(map[string]any{"c.id": "asc"}).Except(except)
		if kind == "sqlite" {
			refused(t, q)
			return
		}
		want := rowCount(t, commentsQuery(c, "id", "comment")) - rowCount(t, except)
		if got := rowCount(t, q); got != want {
			t.Errorf("%d rows, want %d", got, want)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testExceptAll
// EXCEPT ALL removes one occurrence for each row the second query finds.
func TestExceptAll(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		all := rowCount(t, commentsQuery(c, "id", "comment"))
		except := commentsQuery(c, "id", "comment").Where(map[string]any{"article_id": 1})
		q := commentsQuery(c, "id", "comment").ExceptAll(except)
		if kind == "sqlite" {
			refused(t, q)
			return
		}
		rows := dbtest.FetchAll(t, q)
		if want := all - rowCount(t, except); len(rows) != want {
			t.Fatalf("except all: %d rows, want %d", len(rows), want)
		}
		except = commentsQuery(c, "id", "comment").Where(map[string]any{"article_id": 2}).OrderBy(map[string]any{"id": "desc"})
		expected := all - rowCount(t, except)
		q = commentsQuery(c, "id", "comment").ExceptAll(except)
		rows2 := dbtest.FetchAll(t, q)
		if len(rows2) != expected {
			t.Errorf("second except all: %d rows, want %d", len(rows2), expected)
		}
		if reflect.DeepEqual(rows, rows2) {
			t.Error("second except all found the rows of the first")
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testCloneUnionExpression
// A clone owns copies of the queries it combines: changing the original's
// UNION query must not change the clone (the ORM clones queries to count
// them).
func TestCloneUnionExpression(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q2 := c.SelectQuery().Select("id").Where(map[string]any{"id": 2})
	q := c.SelectQuery().Select("id").Where(map[string]any{"id": 1}).Union(q2)
	before := dbtest.UnquotedSQL(t, q)
	clone := q.Clone().(*database.SelectQuery)
	if got := dbtest.UnquotedSQL(t, clone); got != before {
		t.Errorf("clone = %s, want %s", got, before)
	}
	q2.Where(map[string]any{"id >": 0})
	if got := dbtest.UnquotedSQL(t, clone); got != before {
		t.Errorf("clone after changing the union query = %s, want %s", got, before)
	}
	if got := dbtest.UnquotedSQL(t, q); got == before {
		t.Errorf("original did not see its union query change: %s", got)
	}
}

// The set operations are written after OFFSET in the order UNION, EXCEPT,
// INTERSECT, each query in parentheses where the driver accepts ORDER BY
// in them (the whole first query too, closed once), and a query that has
// set operations of its own joins the list. Anything but SQL text or an
// Expression is refused.
func TestSetOperationSQL(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		inner := c.SelectQuery().Select("c").From("t3").UnionAll("SELECT d FROM t4")
		q := c.SelectQuery().Select("a").From("t1").OrderBy("a").Limit(2).
			Intersect(c.SelectQuery().Select("b").From("t2")).
			Union(inner).
			Except("SELECT e FROM t5").
			Epilog("FOR UPDATE")
		want := "SELECT a FROM t1 ORDER BY a LIMIT 2\nUNION SELECT c FROM t3\nUNION ALL SELECT d FROM t4" +
			"\nEXCEPT SELECT e FROM t5\nINTERSECT SELECT b FROM t2 FOR UPDATE"
		if kind != "sqlite" {
			want = "(SELECT a FROM t1 ORDER BY a LIMIT 2)\nUNION (SELECT c FROM t3)\nUNION ALL (SELECT d FROM t4)" +
				"\nEXCEPT (SELECT e FROM t5)\nINTERSECT (SELECT b FROM t2) FOR UPDATE"
		}
		if got := dbtest.UnquotedSQL(t, q); got != want {
			t.Errorf("SQL =\n%s\nwant\n%s", got, want)
		}
		q.Reset(database.ClauseUnion, database.ClauseExcept, database.ClauseIntersect, database.ClauseEpilog)
		if got := dbtest.UnquotedSQL(t, q); got != "SELECT a FROM t1 ORDER BY a LIMIT 2" {
			t.Errorf("after reset: %s", got)
		}
		_, err := c.SelectQuery().Select("a").Union(42).SQL(nil)
		if !errors.Is(err, database.ErrInvalidQuery) || !strings.Contains(err.Error(), "UNION") {
			t.Errorf("a number to UNION: %v, want ErrInvalidQuery", err)
		}
	})
}

// Counting a query that combines others counts the combined rows, as a
// subquery, as the ORM's count does for UNION and INTERSECT.
func TestCountSetOperation(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		q := commentsQuery(c, "id", "comment").Union(c.SelectQuery().Select("id", "title").FromAs("a", "articles"))
		n, err := q.Count(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if n != commentCount+articleCount {
			t.Errorf("Count = %d, want %d", n, commentCount+articleCount)
		}
	})
}

// A field selected again under an alias it already has replaces the
// earlier one in its place, as PHP's array_merge replaces a string key, so
// re-selecting aliased fields does not change the column count of a query
// that is combined with others.
func TestSelectAsReplacesAlias(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.SelectQuery().SelectAs("foo", "id").Select("title").SelectAs("foo", "author_id").SelectAs("bar", "body")
	if got, want := dbtest.UnquotedSQL(t, q), "SELECT author_id AS foo, title, body AS bar"; got != want {
		t.Errorf("SQL = %s, want %s", got, want)
	}
}
