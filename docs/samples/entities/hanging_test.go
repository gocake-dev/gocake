package entities

import (
	"context"
	"maps"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// TestHang gives each new painting its junction row with the room from
// the form, and nothing else from it.
func TestHang(t *testing.T) {
	exhibitions := NewExhibitionsTable("default")
	e, err := Hang(context.Background(), exhibitions, map[string]any{
		"title": "Light",
		"paintings": []any{
			map[string]any{"title": "Dawn", "_joinData": map[string]any{"room": "East", "exhibition_id": 7}},
			map[string]any{"title": "Dusk", "_joinData": map[string]any{"room": "West"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(e.Paintings) != 2 {
		t.Fatalf("paintings %+v, want two", e.Paintings)
	}
	for i, room := range []string{"East", "West"} {
		h := e.Paintings[i].Hanging
		if h == nil || h.Room != room || h.ExhibitionID != 0 {
			t.Errorf("painting %d hangs %+v, want room %s and nothing else", i, h, room)
		}
	}
}

// hangingDB creates the exhibition tables on a database of kind and
// returns the Exhibitions table on it.
func hangingDB(t *testing.T, kind, dsn, prefix string) *orm.Table[Exhibition] {
	t.Helper()
	name := prefix + kind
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
		"CREATE TABLE exhibitions (id " + pk + ", title VARCHAR(50))",
		"CREATE TABLE paintings (id " + pk + ", title VARCHAR(50))",
		"CREATE TABLE exhibitions_paintings (id " + pk + ", exhibition_id INTEGER NOT NULL, painting_id INTEGER NOT NULL, room VARCHAR(50))",
		"INSERT INTO exhibitions (title) VALUES ('Light'), ('Shadow')",
		"INSERT INTO paintings (title) VALUES ('Dawn'), ('Dusk')",
		"INSERT INTO exhibitions_paintings (exhibition_id, painting_id, room) VALUES (1, 1, 'East'), (1, 2, 'West'), (2, 2, 'North')",
	} {
		if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return NewExhibitionsTable(name)
}

// TestRooms reads the room of each painting of an exhibition from the
// junction rows, on every database.
func TestRooms(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		exhibitions := hangingDB(t, kind, dsn, "entities_rooms_")
		checkRooms(t, exhibitions, map[int]map[string]string{
			1: {"Dawn": "East", "Dusk": "West"},
			2: {"Dusk": "North"},
		})
	})
}

// TestRehang moves one painting of one exhibition, on every database; the
// other exhibition's room for it stays.
func TestRehang(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		exhibitions := hangingDB(t, kind, dsn, "entities_rehang_")
		if err := Rehang(context.Background(), exhibitions, 1, 2, "South"); err != nil {
			t.Fatal(err)
		}
		checkRooms(t, exhibitions, map[int]map[string]string{
			1: {"Dawn": "East", "Dusk": "South"},
			2: {"Dusk": "North"},
		})
	})
}

// checkRooms compares the rooms of each exhibition with want.
func checkRooms(t *testing.T, exhibitions *orm.Table[Exhibition], want map[int]map[string]string) {
	t.Helper()
	for id, rooms := range want {
		got, err := Rooms(context.Background(), exhibitions, id)
		if err != nil {
			t.Fatal(err)
		}
		if !maps.Equal(got, rooms) {
			t.Errorf("exhibition %d: rooms %v, want %v", id, got, rooms)
		}
	}
}
