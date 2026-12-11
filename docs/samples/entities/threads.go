package entities

import (
	"context"

	"github.com/gocake-dev/gocake/orm"
)

// Note is a message on a festival's notice board; a reply names the
// note it answers in ReplyTo, and Replies holds the answers once the
// board is read as threads.
type Note struct {
	orm.Entity
	ID      int
	ReplyTo *int
	Body    string
	Replies []Note
}

// NewNotesTable builds the notes table.
func NewNotesTable(connection string) *orm.Table[Note] {
	return orm.NewTable[Note](orm.TableConfig{Alias: "Notes", Connection: connection})
}

// Board reads the notice board as threads: the notes that answer none
// in the order posted, each with its replies nested under it.
func Board(ctx context.Context, notes *orm.Table[Note]) ([]Note, error) {
	return notes.Find().
		OrderByAsc("id").
		Threaded(ctx, orm.ThreadOptions{
			ParentField: []string{"reply_to"},
			NestingKey:  "replies",
		})
}
