package events

import (
	"context"

	"github.com/gocake-dev/gocake/orm"
)

// Writer is a row of the writers table, with the number of its books.
type Writer struct {
	orm.Entity
	ID        int
	Name      string
	BookCount int
}

// Book is a row of the books table.
type Book struct {
	orm.Entity
	ID       int
	Title    string
	WriterID *int
	Writer   *Writer
}

// BooksTable is the books table, keeping each writer's book_count.
type BooksTable struct {
	*orm.Table[Book]
	// Counts is the CounterCache behavior.
	Counts *orm.CounterCacheBehavior
}

// NewBooksTable returns the books table of connection, belonging to
// writers: saving or deleting a book counts its writer's books again.
func NewBooksTable(connection string, writers *orm.Table[Writer]) *BooksTable {
	t := &BooksTable{Table: orm.NewTable[Book](orm.TableConfig{Alias: "Books", Connection: connection})}
	orm.AddBelongsTo(t.Table, "Writers", writers, orm.BelongsToConfig{})
	t.Counts = &orm.CounterCacheBehavior{Counters: map[string][]orm.Counter{
		"Writers": {{Field: "book_count"}},
	}}
	t.AddBehavior("CounterCache", t.Counts)
	return t
}

// Import saves many books without counting after each one, then counts
// every writer's books once.
func (t *BooksTable) Import(ctx context.Context, books []*Book) error {
	quiet := orm.WithoutCounterCache(ctx)
	for _, b := range books {
		if _, err := t.Save(quiet, b); err != nil {
			return err
		}
	}
	return t.Counts.UpdateCounterCache(ctx, "Writers", 0, 0)
}
