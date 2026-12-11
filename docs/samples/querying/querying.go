// Package querying is the sample of the Query builder page: writes,
// expressions, common table expressions, window functions, SQL functions,
// and rows read with their values converted to Go types, and decorated as
// they are read.
package querying

import (
	"context"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// RecentComments returns the comments written since a time, newest first.
// The default type of "created" binds since as that column's text; the
// select type map gives each row an int64 id and a time.Time "posted",
// whatever each database's driver returns for those columns.
func RecentComments(ctx context.Context, conn *database.Connection, since time.Time) ([]map[string]any, error) {
	q := conn.SelectQuery().
		SetDefaultTypes(map[string]string{"created": "datetime"}).
		Select("id", "body").SelectAs("posted", "created").
		From("comments").
		Where(map[string]any{"created >=": since}).
		OrderByDesc("created")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "posted": "datetime"})
	return q.All(ctx)
}

// CommentTeasers returns every comment with a "teaser" field added: the
// first words of its body. The decorator runs on each row after the type
// conversion.
func CommentTeasers(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id", "body").From("comments").OrderBy("id").
		DecorateResults(func(row map[string]any) (map[string]any, error) {
			words := strings.Fields(row["body"].(string))
			row["teaser"] = strings.Join(words[:min(3, len(words))], " ")
			return row, nil
		}, false)
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "body": "string"})
	return q.All(ctx)
}

// DatedCommentsExcept returns the ids of the comments that have a date,
// leaving out the ids in skip. An empty skip list leaves nothing out
// instead of making "NOT IN ()", which is not SQL.
func DatedCommentsExcept(ctx context.Context, conn *database.Connection, skip []int64) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").
		WhereNotNull("created").
		WhereNotInList("id", skip, database.InListOptions{AllowEmpty: true}).
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}

// CommentWindow returns the ids of size comments after the first skip,
// oldest first. LIMIT and OFFSET are placeholders bound as integers, so
// the statement text is the same whatever the window, and the numbers
// travel as values.
func CommentWindow(ctx context.Context, conn *database.Connection, skip, size int) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").OrderBy("id").
		Limit(database.NewQueryExpression(":size", nil, "AND")).
		Offset(database.NewQueryExpression(":skip", nil, "AND")).
		Bind(":size", size, "integer").
		Bind(":skip", skip, "integer")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}

// CommentsBetween returns the ids of the comments written between two
// times, with the range written as SQL text: the placeholders get their
// values from Bind, converted by the "datetime" type, and are never
// spliced into the text.
func CommentsBetween(ctx context.Context, conn *database.Connection, from, to time.Time) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").
		Where("created BETWEEN :from AND :to").
		Bind(":from", from, "datetime").
		Bind(":to", to, "datetime").
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}

// CommentsPinnedFirst returns the ids of the comments, the pinned one
// first and the others oldest first. The func given to OrderByDesc gets a
// new expression and the query, and returns what to order by: here the
// condition "id = pinned", true for the pinned comment only. The value is
// bound, as in a WHERE clause.
func CommentsPinnedFirst(ctx context.Context, conn *database.Connection, pinned int64) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").
		OrderByDesc(func(exp *database.QueryExpression, _ *database.SelectQuery) any {
			return exp.Eq("id", pinned)
		}).
		OrderByAsc("created")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}

// LongestComment reads the comments one row at a time and returns the id
// of the longest body, without holding every row in memory. Execute runs
// the query each time it is called and nothing is kept; ranging over
// Rows closes the cursor when the loop ends.
func LongestComment(ctx context.Context, conn *database.Connection) (int64, error) {
	q := conn.SelectQuery().Select("id", "body").From("comments").OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "body": "string"})
	stmt, err := q.Execute(ctx)
	if err != nil {
		return 0, err
	}
	var longest int64
	size := -1
	for row, err := range stmt.Rows() {
		if err != nil {
			return 0, err
		}
		if body := row["body"].(string); len(body) > size {
			longest, size = row["id"].(int64), len(body)
		}
	}
	return longest, nil
}
