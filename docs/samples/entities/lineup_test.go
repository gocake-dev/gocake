package entities

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// TestLineup books a stored act and a new one, drops an unknown id, and
// saves the links, on every database.
func TestLineup(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := "entities_lineup_" + kind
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
			"CREATE TABLE festivals (id " + pk + ", name VARCHAR(50))",
			"CREATE TABLE acts (id " + pk + ", name VARCHAR(50))",
			"CREATE TABLE acts_festivals (festival_id INTEGER NOT NULL, act_id INTEGER NOT NULL, PRIMARY KEY (festival_id, act_id))",
			"INSERT INTO acts (name) VALUES ('The Regulars')",
		} {
			if _, err := c.(*database.Connection).Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		festivals := NewFestivalsTable(name)
		f, err := Lineup(ctx, festivals, map[string]any{
			"name": "Summer",
			"acts": []any{
				map[string]any{"id": "1"},
				map[string]any{"name": "Newcomers"},
				map[string]any{"id": 99, "name": "Gatecrashers"},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(f.Acts) != 2 || f.Acts[0].Name != "The Regulars" || f.Acts[1].Name != "Newcomers" {
			t.Fatalf("acts %+v; want the stored act, then the new one", f.Acts)
		}
		if saved, err := festivals.Save(ctx, f); err != nil || !saved {
			t.Fatal(saved, err)
		}
		got, err := festivals.Find().Contain("Acts").Where(map[string]any{"Festivals.id": f.ID}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(got.Acts) != 2 {
			t.Errorf("linked acts %+v, want two", got.Acts)
		}

		// A keyed row patches the stored act it names: saving renames it.
		renamed, err := Lineup(ctx, festivals, map[string]any{"name": "Autumn", "acts": []any{map[string]any{"id": 1, "name": "Renamed"}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(renamed.Acts) != 1 || renamed.Acts[0].Name != "Renamed" {
			t.Errorf("Lineup acts %+v, want act 1 patched with the new name", renamed.Acts)
		}

		// Book reads "_ids" only: the row beside them is ignored.
		if err := Book(ctx, festivals, got, map[string]any{"acts": map[string]any{
			"_ids": []any{1}, "0": map[string]any{"id": 1, "name": "Renamed"},
		}}); err != nil {
			t.Fatal(err)
		}
		if len(got.Acts) != 1 || got.Acts[0].ID != 1 || got.Acts[0].Name != "The Regulars" {
			t.Fatalf("Book acts %+v, want stored act 1 unchanged", got.Acts)
		}
		if saved, err := festivals.Save(ctx, got); err != nil || !saved {
			t.Fatal(saved, err)
		}
		act, err := orm.NewTable[Act](orm.TableConfig{Alias: "Acts", Connection: name}).Get(ctx, 1)
		if err != nil || act.Name != "The Regulars" {
			t.Errorf("stored act 1 = %+v, %v; want The Regulars", act, err)
		}
	})
}
