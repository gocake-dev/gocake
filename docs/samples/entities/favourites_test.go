package entities

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// TestStarredFavourites reads a visitor's starred performers only, finds
// the performers anybody starred, and clears the visitor's starred list
// without touching the unstarred favourite, on every database.
func TestStarredFavourites(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_favourites_" + kind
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
		conn := c.(*database.Connection)
		for _, stmt := range []string{
			"CREATE TABLE visitors (id INTEGER PRIMARY KEY, name VARCHAR(20))",
			"INSERT INTO visitors VALUES (1, 'Ada')",
			"CREATE TABLE performers (id INTEGER PRIMARY KEY, name VARCHAR(20))",
			"INSERT INTO performers VALUES (1, 'The Lanterns'), (2, 'Mira')",
			"CREATE TABLE favourites (visitor_id INTEGER NOT NULL, performer_id INTEGER NOT NULL, starred BOOLEAN NOT NULL, PRIMARY KEY (visitor_id, performer_id))",
			"INSERT INTO favourites VALUES (1, 1, TRUE), (1, 2, FALSE)",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		visitors, starred := NewVisitorsTable(name)
		ada, err := visitors.Find().Where(map[string]any{"Visitors.id": 1}).Contain("Performers").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(ada.Performers) != 1 || ada.Performers[0].ID != 1 {
			t.Fatalf("performers %+v, want the starred one", ada.Performers)
		}
		anyStarred, err := starred.Find().All(ctx)
		if err != nil || len(anyStarred) != 1 {
			t.Fatalf("Find = %+v, %v; want The Lanterns", anyStarred, err)
		}
		ada.Performers = []Performer{}
		ada.SetDirty("performers", true)
		if saved, err := visitors.Save(ctx, ada); err != nil || !saved {
			t.Fatal(saved, err)
		}
		rows, err := conn.SelectQuery().Select("performer_id").From("favourites").Where(map[string]any{"visitor_id": 1}).Execute(ctx)
		if err != nil {
			t.Fatal(err)
		}
		left, err := rows.FetchAllNum()
		if err != nil || len(left) != 1 {
			t.Fatalf("favourites left %v (%v), want the unstarred one", left, err)
		}
	})
}
