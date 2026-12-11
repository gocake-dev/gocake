package querying

import (
	"context"

	"github.com/gocake-dev/gocake/database"
)

// Thread returns the ids of a comment and of every reply below it, at any
// depth, with a recursive common table expression: the first query
// selects the root, the second the replies to rows already found, and
// UNION ALL repeats it until no reply is left.
func Thread(ctx context.Context, conn *database.Connection, root int64) ([]map[string]any, error) {
	q := conn.SelectQuery().
		With(func(cte *database.CommonTableExpression, start *database.SelectQuery) *database.CommonTableExpression {
			start.Select("id").From("comments").Where(map[string]any{"id": root})
			replies := conn.SelectQuery().Select("c.id").FromAs("c", "comments").
				Join(database.JoinInner, "thread", "t", "c.parent_id = t.id")
			return cte.Name("thread").Field("id").Query(start.UnionAll(replies)).Recursive()
		}).
		Select("id").From("thread").OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}

// RankedComments returns each comment with its rank among the comments of
// its article, by views (ROW_NUMBER over a partition), and the total
// views of that article, over the same partition through a named window.
func RankedComments(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	q := conn.SelectQuery()
	q.Select("id").
		SelectAs("place", q.Func().RowNumber().Partition("article_id").
			OrderBy(map[string]any{"views": "DESC"})).
		SelectAs("article_views", q.Func().Sum("views").Over("per_article")).
		From("comments").
		Window("per_article", database.NewWindowExpression("").Partition("article_id")).
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "place": "integer", "article_views": "integer"})
	return q.All(ctx)
}

// ArticleStats returns, for each article, its number of comments and its
// most viewed comment's views, with 0 for an article nobody commented on.
// The functions builder writes the SQL functions; COALESCE replaces the
// NULL that MAX gives over no rows.
func ArticleStats(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	q := conn.SelectQuery()
	fn := q.Func()
	q.Select("a.id").
		SelectAs("comments", fn.Count("c.id")).
		SelectAs("top_views", fn.Coalesce([]any{fn.Max("c.views"), 0}, "integer", "integer")).
		FromAs("a", "articles").
		Join(database.JoinLeft, "comments", "c", "c.article_id = a.id").
		GroupBy("a.id").
		OrderBy("a.id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "comments": "integer", "top_views": "integer"})
	return q.All(ctx)
}
