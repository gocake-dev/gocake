package savetest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Fleet has dependent ships by fleet_id.
type Fleet struct {
	orm.Entity
	ID    int
	Name  string
	Ships []FleetShip
}

// FleetShip belongs to a Fleet.
type FleetShip struct {
	orm.Entity
	ID      int
	FleetID int
	Name    string
}

// Table::_processDelete reads the entity's primary key for its DELETE after
// Model.beforeDelete and the cascades ran, and the cascades read the same
// entity. A listener that changes the key therefore moves the whole delete
// to the new key. Reading the key before the callbacks split one delete
// across two rows: the cascades removed one fleet's ships and the DELETE
// removed another fleet, leaving orphans behind.
func TestDeleteUsesOneIdentityAfterBeforeDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.CreateTable(t, kind, dsn, "name VARCHAR(50)", "fleets")
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		for _, stmt := range []string{
			"CREATE TABLE fleet_ships (id " + pk + ", fleet_id INTEGER NOT NULL, name VARCHAR(50))",
			"INSERT INTO fleets (name) VALUES ('first'), ('second')",
			"INSERT INTO fleet_ships (fleet_id, name) VALUES (1, 'a1'), (1, 'a2'), (2, 'b1')",
		} {
			if _, err := conn.Execute(ctx, stmt); err != nil {
				t.Fatal(err)
			}
		}
		fleets := orm.NewTable[Fleet](orm.TableConfig{Alias: "Fleets", Connection: name})
		ships := orm.NewTable[FleetShip](orm.TableConfig{Alias: "FleetShips", Connection: name})
		orm.AddHasMany(fleets, "Ships", ships, orm.HasManyConfig{Property: "ships", ForeignKey: []string{"fleet_id"}, Dependent: true})
		fleets.OnBeforeDelete(func(_ context.Context, _ *event.Event, f *Fleet) error {
			f.ID = 2
			return nil
		})

		first, err := fleets.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if ok, err := fleets.Delete(ctx, first); err != nil || !ok {
			t.Fatalf("Delete = %v, %v", ok, err)
		}
		left, err := fleets.Find().OrderBy("id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(left) != 1 || left[0].ID != 1 {
			t.Errorf("fleets left = %+v, want only fleet 1", left)
		}
		rest, err := ships.Find().OrderBy("id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var names []string
		for _, s := range rest {
			names = append(names, s.Name)
		}
		if len(names) != 2 || names[0] != "a1" || names[1] != "a2" {
			t.Errorf("ships left = %v, want [a1 a2] (fleet 2's ship deleted with fleet 2)", names)
		}
	})
}
