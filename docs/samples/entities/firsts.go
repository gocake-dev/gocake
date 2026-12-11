package entities

import (
	"context"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/orm"
)

// Entry is a line in a festival's guest book.
type Entry struct {
	orm.Entity
	ID     int
	Author string
	Body   string
}

// NewEntriesTable builds the guest book's table.
func NewEntriesTable(connection string) *orm.Table[Entry] {
	return orm.NewTable[Entry](orm.TableConfig{Alias: "Entries", Connection: connection})
}

// FirstEntries returns each author's first entry: a common table
// expression numbers every author's entries, its columns under their
// plain names, and the query reads its entities from it under the
// table's alias, keeping the rows numbered 1.
func FirstEntries(ctx context.Context, entries *orm.Table[Entry]) ([]Entry, error) {
	numbered := entries.Find()
	for _, column := range []string{"id", "author", "body"} {
		numbered.SelectAs(column, database.NewIdentifierExpression(column))
	}
	numbered.SelectAs("n", numbered.Func().RowNumber().
		Partition("author").
		OrderBy(map[string]string{"id": "ASC"}))
	cte, err := numbered.DatabaseQuery(ctx)
	if err != nil {
		return nil, err
	}
	return entries.Find().
		With(database.NewCommonTableExpression("numbered", cte)).
		FromAs(entries.Alias(), "numbered").
		Where(map[string]any{"n": 1}, map[string]string{"n": "integer"}).
		OrderByAsc("id").
		All(ctx)
}

// Retract replaces the text of every entry by author and returns how
// many it changed, in one UPDATE that runs no callbacks.
func Retract(ctx context.Context, entries *orm.Table[Entry], author string) (int64, error) {
	q, err := entries.UpdateQuery(ctx)
	if err != nil {
		return 0, err
	}
	res, err := q.Set("body", "(retracted)").Where(map[string]any{"author": author}).Execute(ctx)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
