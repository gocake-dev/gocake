package events

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// TestBooksCounterCache counts books as the page says: on every save and
// delete, and once after an import.
func TestBooksCounterCache(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "counter_sample_" + kind
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		if err := datasource.SetConfig(name, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE writers (id " + pk + ", name VARCHAR(50), book_count INTEGER NOT NULL DEFAULT 0)",
			"CREATE TABLE books (id " + pk + ", title VARCHAR(50), writer_id INTEGER NULL)",
		} {
			if _, err := c.(*database.Connection).Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		writers := orm.NewTable[Writer](orm.TableConfig{Alias: "Writers", Connection: name})
		books := NewBooksTable(name, writers)
		w := &Writer{Name: "Ada"}
		if ok, err := writers.Save(ctx, w); !ok || err != nil {
			t.Fatal(ok, err)
		}
		count := func() int {
			got, err := writers.Get(ctx, w.ID)
			if err != nil {
				t.Fatal(err)
			}
			return got.BookCount
		}
		first := &Book{Title: "Notes", WriterID: &w.ID}
		if ok, err := books.Save(ctx, first); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if n := count(); n != 1 {
			t.Errorf("after a save: %d", n)
		}
		if err := books.Import(ctx, []*Book{{Title: "Sketches", WriterID: &w.ID}, {Title: "Letters", WriterID: &w.ID}}); err != nil {
			t.Fatal(err)
		}
		if n := count(); n != 3 {
			t.Errorf("after the import: %d", n)
		}
		if ok, err := books.Delete(ctx, first); !ok || err != nil {
			t.Fatal(ok, err)
		}
		if n := count(); n != 2 {
			t.Errorf("after a delete: %d", n)
		}
	})
}
