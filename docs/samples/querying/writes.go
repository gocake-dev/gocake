package querying

import (
	"context"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// AddTag inserts a tag unless one with the same name exists, and reports
// whether a row was added. The name column is unique: MySQL skips the
// duplicate with the IGNORE modifier, written after INSERT; SQLite and
// PostgreSQL with an ON CONFLICT epilog, written at the end.
func AddTag(ctx context.Context, conn *database.Connection, name string) (bool, error) {
	q := conn.InsertQuery("tags").Insert("name").Values(map[string]any{"name": name})
	if conn.Driver().Name() == "Mysql" {
		q.Modifier("IGNORE")
	} else {
		q.Epilog("ON CONFLICT (name) DO NOTHING")
	}
	res, err := q.Execute(ctx)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// ArchiveComments copies the comments written before a time into
// archived_comments with one INSERT ... SELECT, then deletes them, in one
// transaction. The rows never travel through Go, and the time is bound
// in both statements.
func ArchiveComments(ctx context.Context, conn *database.Connection, before time.Time) (int64, error) {
	var archived int64
	err := conn.Transactional(ctx, func(ctx context.Context) error {
		old := conn.SelectQuery().Select("id", "body", "created").From("comments").
			Where(map[string]any{"created <": before}, map[string]string{"created": "datetime"})
		if _, err := conn.InsertQuery("archived_comments").
			Insert("id", "body", "created").Values(old).Execute(ctx); err != nil {
			return err
		}
		res, err := conn.DeleteQuery("comments").
			Where(map[string]any{"created <": before}, map[string]string{"created": "datetime"}).
			Execute(ctx)
		if err != nil {
			return err
		}
		archived, err = res.RowsAffected()
		return err
	})
	return archived, err
}

// CountView adds one to a comment's views in the database itself, so two
// requests counting at once both count: the assignment is SQL, and the
// id is bound.
func CountView(ctx context.Context, conn *database.Connection, id int64) error {
	_, err := conn.UpdateQuery("comments").
		SetExpression("views = views + 1").
		Where(map[string]any{"id": id}).
		Execute(ctx)
	return err
}
