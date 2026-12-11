package querytest

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// A query selecting an aggregate finds one row, so counting it must count
// that result, not the table: CakePHP's _performCount wraps a query whose
// fields are expressions as count_source. A paginated finder with a
// computed field depends on it.
func TestSelectCountExpressionFieldWraps(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		ctx := context.Background()
		q := c.SelectQuery()
		q.Select(q.Func().Max("id")).From("articles")
		n, err := q.Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if n != 1 {
			t.Errorf("Count = %d, want 1", n)
		}
		plain, err := c.SelectQuery().Select("id").From("articles").Count(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if plain != 3 {
			t.Errorf("plain Count = %d, want 3", plain)
		}
	})
}

// An ORDER BY holding an expression may carry bound values, so the count
// wraps the query (CakePHP checks hasNestedExpression on the order); the
// order itself is dropped and the count is unchanged.
func TestSelectCountOrderExpressionWraps(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		q := c.SelectQuery().Select("id").From("articles").
			OrderBy(database.NewQueryExpression(map[string]any{"id >": 1}, nil, "AND"))
		query, _, err := q.CountStatement()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(query, "count_source") {
			t.Errorf("count SQL = %s, want a count_source subquery", query)
		}
		n, err := q.Count(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if n != 3 {
			t.Errorf("Count = %d, want 3", n)
		}
		simple, _, err := c.SelectQuery().Select("id").From("articles").OrderBy("id").CountStatement()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(simple, "count_source") {
			t.Errorf("count SQL = %s, want no subquery for a plain order", simple)
		}
	})
}

// Joining an alias already joined replaces that join in its place, as
// CakePHP's join merges by alias: the second call turns the LEFT join into
// an INNER one instead of writing the alias twice, which every database
// refuses.
func TestSelectJoinSameAliasReplaces(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		commentsFixture(t, c)
		q := c.SelectQuery().Select("title").From("articles").
			Join(database.JoinLeft, "comments", "c", nil).
			Join(database.JoinInner, "comments", "c", map[string]any{"c.article_id": database.NewIdentifierExpression("articles.id")}).
			OrderBy("title")
		query, _, err := q.Statement()
		if err != nil {
			t.Fatal(err)
		}
		if strings.Count(query, "JOIN") != 1 || !strings.Contains(query, "INNER JOIN") {
			t.Errorf("SQL = %s, want one INNER JOIN", query)
		}
		got := titles(t, q)
		want := []string{"First Article", "First Article", "Second Article"}
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("rows = %v, want %v", got, want)
		}
	})
}
