package querytest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// commentsFixture creates a slice of CakePHP's comments fixture: comments
// on the first and second article, created a minute apart from
// 2007-03-18 10:45:23 on.
func commentsFixture(t *testing.T, c *database.Connection) {
	t.Helper()
	ctx := context.Background()
	if _, err := c.Execute(ctx, "CREATE TABLE comments (id INTEGER PRIMARY KEY, article_id INTEGER, comment VARCHAR(255), created TIMESTAMP NULL)"); err != nil {
		t.Fatal(err)
	}
	base := time.Date(2007, 3, 18, 10, 45, 23, 0, time.UTC)
	for i, row := range []struct {
		article int
		comment string
	}{{1, "First Comment for First Article"}, {1, "Second Comment for First Article"}, {2, "First Comment for Second Article"}} {
		q := c.InsertQuery("comments").Insert("id", "article_id", "comment", "created").
			Values(map[string]any{"id": i + 1, "article_id": row.article, "comment": row.comment, "created": base.Add(time.Duration(i) * time.Minute).Format("2006-01-02 15:04:05")})
		if _, err := q.Execute(ctx); err != nil {
			t.Fatal(err)
		}
	}
}

// Ports: Database/Query/SelectQueryTest::testSelectInnerJoin
// An inner join keeps only the rows its conditions match: no comment is
// older than the first one, so the join finds nothing.
func TestSelectInnerJoin(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		commentsFixture(t, c)
		q := c.SelectQuery().Select("title").From("articles").
			Join(database.JoinInner, "comments", "c", map[string]any{"c.created <": "2007-03-18 10:45:23"})
		if got := titles(t, q); len(got) != 0 {
			t.Errorf("rows = %v, want none", got)
		}
	})
}

// A join condition that compares two columns quotes both and binds
// nothing, and the join's bound values come before the WHERE clause's,
// in the order the placeholders appear.
func TestSelectJoinSQL(t *testing.T) {
	c, err := database.Open("test", "sqlite:///:memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	got, args, err := c.SelectQuery().Select("Tags.title").FromAs("Tags", "tags").
		Join(database.JoinLeft, "articles_tags", "ArticlesTags", map[string]any{
			"Tags.id":              database.NewIdentifierExpression("ArticlesTags.tag_id"),
			"ArticlesTags.flag !=": 0,
		}).
		Where(map[string]any{"ArticlesTags.article_id IN": []int{3, 4}}).Statement()
	want := `SELECT "Tags"."title" FROM "tags" "Tags" LEFT JOIN "articles_tags" "ArticlesTags" ON ("ArticlesTags"."flag" != ? AND "Tags"."id" = "ArticlesTags"."tag_id") WHERE "ArticlesTags"."article_id" IN (?,?)`
	if err != nil || got != want {
		t.Errorf("SQL = %s, %v\nwant  %s", got, err, want)
	}
	// IN without a type binds its values as strings, as CakePHP does.
	if !slices.Equal(args, []any{0, "3", "4"}) {
		t.Errorf("args = %#v, want [0 \"3\" \"4\"]", args)
	}
	if _, _, err := c.SelectQuery().Select("a").From("t").Join("CROSS; DROP", "u", "", nil).Statement(); !errors.Is(err, database.ErrInvalidQuery) {
		t.Errorf("unknown join type: %v", err)
	}
}

// Joining on a column comparison reads the rows of both tables together
// on every database.
func TestSelectJoinExecute(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		dbtest.ArticlesFixture(t, c)
		commentsFixture(t, c)
		q := c.SelectQuery().Select("c.comment").FromAs("a", "articles").
			Join(database.JoinInner, "comments", "c", map[string]any{"c.article_id": database.NewIdentifierExpression("a.id")}).
			Where(map[string]any{"a.title": "First Article"})
		got := titles(t, q)
		slices.Sort(got)
		if want := []string{"First Comment for First Article", "Second Comment for First Article"}; !slices.Equal(got, want) {
			t.Errorf("comments = %v, want %v", got, want)
		}
	})
}

// Ports: Database/Query/SelectQueryTest::testSelectDistinct
// DISTINCT folds equal rows into one, and can be turned off again.
func TestSelectDistinct(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c := dbtest.Open(t, dsn)
		commentsFixture(t, c)
		q := c.SelectQuery().Select("article_id").FromAs("c", "comments")
		if got := titles(t, q); len(got) != 3 {
			t.Errorf("rows = %v, want 3", got)
		}
		if got := titles(t, q.Distinct(true)); len(got) != 2 {
			t.Errorf("distinct rows = %v, want 2", got)
		}
		if got := titles(t, q.Distinct(false)); len(got) != 3 {
			t.Errorf("rows = %v, want 3", got)
		}
	})
}
