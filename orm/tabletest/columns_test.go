package tabletest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Columns lists the columns of the table's schema as the database
// describes it, in declared order: the scaffold builds its pages from it.
// A missing table cannot be described and is an error.
func TestTableColumns(t *testing.T) {
	name := ormtest.Connect(t, "sqlite", testdb.New(t, "sqlite"))
	table := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
	columns, err := table.Columns(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, c := range columns {
		names = append(names, c.Name)
	}
	want := []string{"id", "user_id", "title", "body", "published", "score", "order", "created"}
	if len(names) != len(want) {
		t.Fatalf("columns %v, want %v", names, want)
	}
	for i := range want {
		if names[i] != want[i] {
			t.Fatalf("columns %v, want %v", names, want)
		}
	}
	if columns[0].Type != schema.TypeInteger || columns[3].Type != schema.TypeText {
		t.Fatalf("types: id %q, body %q", columns[0].Type, columns[3].Type)
	}

	missing := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Missing", Table: "missing_table", Connection: name})
	if _, err := missing.Columns(context.Background()); err == nil {
		t.Fatal("a table that does not exist has no columns: want an error")
	}
}
