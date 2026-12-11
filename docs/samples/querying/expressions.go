package querying

import (
	"context"

	"github.com/gocake-dev/gocake/database"
)

// CommentPopularity returns each comment's id with a label computed by
// the database: "popular" above a number of views, "read" when it has
// any, "unread" otherwise. The CASE branches and their labels are bound
// values, not SQL text.
func CommentPopularity(ctx context.Context, conn *database.Connection, popular int) ([]map[string]any, error) {
	q := conn.SelectQuery()
	label := database.NewQueryExpression(nil, q.TypeMap(), "AND").Case().
		When(map[string]any{"views >": popular}).Then("popular").
		When(map[string]any{"views >": 0}).Then("read").
		Else("unread")
	q.Select("id").SelectAs("label", label).From("comments").OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}

// EditedComments returns the ids of the comments changed after they were
// written. A ConditionsFunc compares two columns: the right-hand side is
// an IdentifierExpression, so it is quoted as a name instead of being
// bound as the text "created".
func EditedComments(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").
		Where(func(exp, _ *database.QueryExpression) any {
			return exp.Gt("modified", database.NewIdentifierExpression("created"))
		}).
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}

// CommentsAt returns the bodies of the comments at the given (article,
// position) pairs, compared as tuples. SQLite has no tuple IN, so there
// the comparison is written as ORed pairs of conditions.
func CommentsAt(ctx context.Context, conn *database.Connection, places [][2]int64) ([]map[string]any, error) {
	values := make([]any, len(places))
	for i, p := range places {
		values[i] = []any{p[0], p[1]}
	}
	in, err := database.NewTupleComparison([]string{"article_id", "position"}, values,
		[]string{"integer", "integer"}, "IN")
	if err != nil {
		return nil, err
	}
	return conn.SelectQuery().Select("body").From("comments").Where(in).OrderBy("id").All(ctx)
}

// ArticlesWithComments returns the ids of the articles that have a
// comment with at least a number of views. The subquery is an Expression
// written in parentheses; its value is bound with the outer query's.
func ArticlesWithComments(ctx context.Context, conn *database.Connection, views int) ([]map[string]any, error) {
	read := conn.SelectQuery().Select("article_id").From("comments").
		Where(map[string]any{"views >=": views})
	q := conn.SelectQuery().Select("id").From("articles").
		Where(map[string]any{"id IN": read}).
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
