package querytest

import (
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// Ports: Database/QueryTests/WindowQueryTest::testWindowSql
// Named windows are written after WHERE in the order they were added, a
// window may refine an earlier one by name, and Reset(ClauseWindow) is
// CakePHP's overwrite, so a query rebuilt by a func starts the clause again.
func TestWindowSQL(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().Select("*").Window("name", database.NewWindowExpression(""))
		if got, want := dbtest.UnquotedSQL(t, q), "SELECT * WINDOW name AS ()"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		q.Window("name2", database.NewWindowExpression("name"))
		if got, want := dbtest.UnquotedSQL(t, q), "SELECT * WINDOW name AS (), name2 AS (name)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		quoted, _ := q.SQL(nil)
		if want := c.QuoteIdentifier("name2") + " AS (" + c.QuoteIdentifier("name") + ")"; !strings.Contains(quoted, want) {
			t.Errorf("SQL = %s, want the names quoted as %s", quoted, want)
		}
		q.Reset(database.ClauseWindow).Window("name", func(w *database.WindowExpression, _ *database.SelectQuery) *database.WindowExpression {
			return w.Name("name3")
		})
		if got, want := dbtest.UnquotedSQL(t, q), "SELECT * WINDOW name AS (name3)"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
	})
}

// Ports: Database/QueryTests/WindowQueryTest::testMissingWindow
// A func that builds no window is a mistake in the caller's code; it is
// reported when the query is compiled instead of writing a broken clause.
func TestWindowMissing(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.SelectQuery().Select("*").Window("name", func(*database.WindowExpression, *database.SelectQuery) *database.WindowExpression {
		return nil
	})
	if _, err := q.SQL(nil); !errors.Is(err, database.ErrInvalidQuery) || !strings.Contains(err.Error(), "must return a `WindowExpression`") {
		t.Errorf("SQL error = %v, want ErrInvalidQuery about returning a WindowExpression", err)
	}
	q = c.SelectQuery().Select("*").Window("name", "PARTITION BY x")
	if _, err := q.SQL(nil); !errors.Is(err, database.ErrInvalidQuery) {
		t.Errorf("a string window: %v, want ErrInvalidQuery", err)
	}
	q = c.SelectQuery().Select("*").Window("a b", database.NewWindowExpression(""))
	if _, err := q.SQL(nil); !errors.Is(err, database.ErrInvalidExpression) {
		t.Errorf("a window name that is not a word: %v, want ErrInvalidExpression", err)
	}
}

// Ports: Database/QueryTests/WindowQueryTest::testPartitions, Database/QueryTests/WindowQueryTest::testNamedWindow, Database/QueryTests/WindowQueryTest::testWindowChaining
// Window functions count over the whole result, over a partition, over a
// running order, and over a named window or one refining another, with
// the same results on the three databases.
func TestWindowQueries(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.CoreFixtures(t, c, kind)
		numRows := func(rows []map[string]any) []int64 {
			out := make([]int64, len(rows))
			for i, r := range dbtest.Numbers(rows) {
				out[i], _ = r["num_rows"].(int64)
			}
			return out
		}
		q := c.SelectQuery()
		rows := dbtest.FetchAll(t, q.SelectAs("num_rows", q.Func().Count("*").Over("")).From("comments"))
		if got := numRows(rows); len(got) != 6 || got[0] != 6 {
			t.Errorf("over the whole result: %v, want six rows of 6", got)
		}

		q = c.SelectQuery()
		rows = dbtest.FetchAll(t, q.SelectAs("num_rows", q.Func().Count("*").Partition("article_id")).From("comments").OrderBy([]any{"article_id"}))
		if got := numRows(rows); got[0] != 4 {
			t.Errorf("over a partition: %v, want 4 first", got)
		}

		q = c.SelectQuery()
		rows = dbtest.FetchAll(t, q.SelectAs("num_rows", q.Func().Count("*").Partition("article_id").OrderBy("updated")).
			From("comments").OrderBy([]any{"updated"}))
		if got := numRows(rows); got[0] != 1 || got[3] != 4 || got[4] != 1 {
			t.Errorf("over an ordered partition: %v, want 1 at 0, 4 at 3 and 1 at 4", got)
		}

		q = c.SelectQuery()
		rows = dbtest.FetchAll(t, q.SelectAs("num_rows", q.Func().Count("*").Over("window1")).From("comments").
			Window("window1", database.NewWindowExpression("").Partition("article_id")).OrderBy([]any{"article_id"}))
		if got := numRows(rows); got[0] != 4 {
			t.Errorf("over a named window: %v, want 4 first", got)
		}

		q = c.SelectQuery()
		rows = dbtest.FetchAll(t, q.SelectAs("num_rows", q.Func().Count("*").Over("window2")).From("comments").
			Window("window1", database.NewWindowExpression("").Partition("article_id")).
			Window("window2", database.NewWindowExpression("window1")).OrderBy([]any{"article_id"}))
		if got := numRows(rows); got[0] != 4 {
			t.Errorf("over a window refining another: %v, want 4 first", got)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testCloneWindowExpression
// A clone owns its windows: refining the clone's window must not change
// the query it was cloned from (the ORM clones queries to count them).
func TestCloneWindowExpression(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	w := database.NewWindowExpression("")
	q := c.SelectQuery().Select("*").Window("window1", w).
		Window("window2", func(w *database.WindowExpression, _ *database.SelectQuery) *database.WindowExpression { return w })
	before := dbtest.UnquotedSQL(t, q)
	clone := q.Clone().(*database.SelectQuery)
	if got := dbtest.UnquotedSQL(t, clone); got != before {
		t.Errorf("clone = %s, want %s", got, before)
	}
	clone.Window("window3", database.NewWindowExpression(""))
	w.Partition("article_id")
	if got, want := dbtest.UnquotedSQL(t, clone), "SELECT * WINDOW window1 AS (), window2 AS (), window3 AS ()"; got != want {
		t.Errorf("clone after changes = %s, want %s", got, want)
	}
	if got, want := dbtest.UnquotedSQL(t, q), "SELECT * WINDOW window1 AS (PARTITION BY article_id), window2 AS ()"; got != want {
		t.Errorf("original = %s, want %s", got, want)
	}
}

// Ports: Database/QueryTests/CommonTableExpressionQueryTest::testWithCte
// A common table expression is written before SELECT with its name
// quoted, and the statement reads from it on every database.
func TestWithCte(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		q := c.SelectQuery().
			With(database.NewCommonTableExpression("cte", func() database.Expression {
				return c.SelectQuery().SelectAs("col", 1)
			})).
			Select("col").From("cte")
		if got, want := dbtest.UnquotedSQL(t, q), "WITH cte AS (SELECT 1 AS col) SELECT col FROM cte"; got != want {
			t.Errorf("SQL = %s, want %s", got, want)
		}
		quoted, _ := q.SQL(nil)
		if want := "WITH " + c.QuoteIdentifier("cte") + " AS"; !strings.HasPrefix(quoted, want) {
			t.Errorf("SQL = %s, want the name quoted", quoted)
		}
		dbtest.WantRows(t, "rows", dbtest.Numbers(dbtest.FetchAll(t, q)), []map[string]any{{"col": int64(1)}})
	})
}

// Ports: Database/QueryTests/CommonTableExpressionQueryTest::testWithCteOverwrite
// Reset(ClauseWith) is CakePHP's overwrite: the next With replaces the
// earlier definitions instead of adding to them. A CTEFunc builds the
// definition from a new expression and query; returning nil is refused.
func TestWithCteOverwrite(t *testing.T) {
	c := dbtest.Open(t, "sqlite:///:memory:")
	q := c.SelectQuery().
		With(func(cte *database.CommonTableExpression, sq *database.SelectQuery) *database.CommonTableExpression {
			return cte.Name("cte").Query(sq.SelectAs("col", "1"))
		}).
		Select("col").From("cte")
	if got, want := dbtest.UnquotedSQL(t, q), "WITH cte AS (SELECT 1 AS col) SELECT col FROM cte"; got != want {
		t.Errorf("SQL = %s, want %s", got, want)
	}
	q.Reset(database.ClauseWith, database.ClauseFrom).
		With(database.NewCommonTableExpression("cte2", nil)).From("cte2")
	if got, want := dbtest.UnquotedSQL(t, q), "WITH cte2 AS () SELECT col FROM cte2"; got != want {
		t.Errorf("SQL = %s, want %s", got, want)
	}

	q = c.SelectQuery().Select("*").With(func(*database.CommonTableExpression, *database.SelectQuery) *database.CommonTableExpression {
		return nil
	})
	if _, err := q.SQL(nil); !errors.Is(err, database.ErrInvalidQuery) {
		t.Errorf("a func returning nil: %v, want ErrInvalidQuery", err)
	}
	q = c.SelectQuery().Select("*").With("cte AS (SELECT 1)")
	if _, err := q.SQL(nil); !errors.Is(err, database.ErrInvalidQuery) {
		t.Errorf("a string: %v, want ErrInvalidQuery", err)
	}
	recursive := database.NewCommonTableExpression("r", nil).Recursive()
	q = c.SelectQuery().Select("*").With(database.NewCommonTableExpression("a", nil), recursive).From("r")
	if got, want := dbtest.UnquotedSQL(t, q), "WITH RECURSIVE a AS (), r AS () SELECT * FROM r"; got != want {
		t.Errorf("SQL = %s, want %s", got, want)
	}
}
