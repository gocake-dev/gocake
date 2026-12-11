package savetest

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
)

// Ports: ORM/TableTest::testSavePrimaryKeyEntityExists
// A new entity whose key was set in code (an imported row, a natural key)
// is inserted with that key when no row has it, and updates the row that
// has it; before, Save updated nothing and reported success.
func TestSaveNewEntityWithKey(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		notes, _ := notesTable(t, kind, dsn)
		before := []bool{}
		notes.OnBeforeSave(func(_ context.Context, _ *event.Event, _ *Note, isNew bool) error {
			before = append(before, isNew)
			return nil
		})
		n := &Note{ID: 999, Title: "Imported"}
		if saved, err := notes.Save(ctx, n); err != nil || !saved || n.ID != 999 {
			t.Fatalf("saved %v, err %v, id %d", saved, err, n.ID)
		}
		got, err := notes.Find().Where(map[string]any{"id": 999}).FirstOrFail(ctx)
		if err != nil || got.Title != "Imported" || !got.Published {
			t.Fatalf("row = %+v, %v", got, err)
		}
		same := &Note{ID: 999, Body: "Edited"}
		if saved, err := notes.Save(ctx, same); err != nil || !saved {
			t.Fatal(saved, err)
		}
		got, _ = notes.Find().Where(map[string]any{"id": 999}).FirstOrFail(ctx)
		if got.Title != "Imported" || got.Body != "Edited" {
			t.Errorf("an entity with an existing key updates its row: %+v", *got)
		}
		if n, _ := notes.Find().Count(ctx); n != 1 {
			t.Errorf("rows = %d, want 1", n)
		}
		if len(before) != 2 || !before[0] || before[1] {
			t.Errorf("beforeSave isNew = %v, want [true false]", before)
		}
	})
}

// UUIDItem is a row of a table whose key is a UUID.
type UUIDItem struct {
	orm.Entity
	ID        string
	Name      string
	Published bool
}

// uuidItems creates a table named table whose key column is keyType on
// the connection name and returns its Table.
func uuidItems(t *testing.T, name, table, keyType string) *orm.Table[UUIDItem] {
	t.Helper()
	c, _ := datasource.Get(name)
	ddl := "CREATE TABLE " + table + " (id " + keyType + " NOT NULL PRIMARY KEY, name VARCHAR(50), published BOOLEAN)"
	if _, err := c.(*database.Connection).Execute(context.Background(), ddl); err != nil {
		t.Fatal(err)
	}
	return orm.NewTable[UUIDItem](orm.TableConfig{Alias: "Items", Table: table, Connection: name})
}

// uuidKeyTypes are the key column types of the uuid tables on kind: a
// text UUID everywhere, and a binary one where the schema reflects
// BINARY(16) as binaryuuid (PostgreSQL has no such column).
func uuidKeyTypes(kind string) map[string]string {
	keys := map[string]string{"uuid_items": "CHAR(36)"}
	if kind == "postgres" {
		keys["uuid_items"] = "UUID"
	} else {
		keys["binary_uuid_items"] = "BINARY(16)"
	}
	return keys
}

// Ports: ORM/TableUuidTest::testSaveNew
// A new row of a table keyed by a UUID gets its key from the column type
// before the INSERT, since the database generates none.
func TestSaveNewUUID(t *testing.T) {
	uuid := regexp.MustCompile(`^[a-f0-9-]{36}$`)
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		for table, keyType := range uuidKeyTypes(kind) {
			items := uuidItems(t, name, table, keyType)
			e := &UUIDItem{Name: "shiny new", Published: true}
			if saved, err := items.Save(ctx, e); err != nil || !saved {
				t.Fatalf("%s: saved %v, err %v", table, saved, err)
			}
			if !uuid.MatchString(e.ID) {
				t.Fatalf("%s: id = %q, want a UUID", table, e.ID)
			}
			row, err := items.Find().Where(map[string]any{"id": e.ID}).FirstOrFail(ctx)
			if err != nil {
				t.Fatalf("%s: %v", table, err)
			}
			if strings.ToLower(row.ID) != e.ID || row.Name != e.Name || !row.Published {
				t.Errorf("%s: row = %+v, entity = %+v", table, *row, *e)
			}
		}
	})
}

// Ports: ORM/TableUuidTest::testSaveNewSpecificId
// A UUID chosen by the caller is kept and inserted, not replaced by a new
// one.
func TestSaveNewSpecificUUID(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		for table, keyType := range uuidKeyTypes(kind) {
			items := uuidItems(t, name, table, keyType)
			id := utility.UUID()
			e := &UUIDItem{ID: id, Name: "shiny and new", Published: true}
			if saved, err := items.Save(ctx, e); err != nil || !saved || e.ID != id {
				t.Fatalf("%s: saved %v, err %v, id %q", table, saved, err, e.ID)
			}
			row, err := items.Find().Where(map[string]any{"id": id}).FirstOrFail(ctx)
			if err != nil {
				t.Fatalf("%s: %v", table, err)
			}
			if strings.ToLower(row.ID) != id || row.Name != e.Name {
				t.Errorf("%s: row = %+v", table, *row)
			}
		}
	})
}

// Ports: ORM/TableUuidTest::testSaveUpdate, ORM/TableUuidTest::testDelete, ORM/TableUuidTest::testGetById, ORM/TableUuidTest::testEmptyUuid
// An existing row keyed by a UUID is updated, read back by key and deleted
// whatever the key column stores. A BINARY(16) key must be bound as its
// 16 bytes in the UPDATE and DELETE too: bound as text it matched no row,
// and Save and Delete went on as if they had written it.
func TestUUIDKeyUpdateAndDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		for table, keyType := range uuidKeyTypes(kind) {
			items := uuidItems(t, name, table, keyType)
			id := "481fc6d0-b920-43e0-a40d-6d1740cf8569"
			if saved, err := items.Save(ctx, &UUIDItem{ID: id, Name: "first", Published: false}); err != nil || !saved {
				t.Fatalf("%s: saved %v, err %v", table, saved, err)
			}
			// A new entity with an existing key updates that row.
			e := &UUIDItem{ID: id, Name: "shiny update", Published: true}
			if saved, err := items.Save(ctx, e); err != nil || !saved || e.ID != id {
				t.Fatalf("%s: saved %v, err %v, id %q", table, saved, err, e.ID)
			}
			row, err := items.Get(ctx, id)
			if err != nil {
				t.Fatalf("%s: %v", table, err)
			}
			if strings.ToLower(row.ID) != id || row.Name != "shiny update" || !row.Published {
				t.Errorf("%s: after the update the row is %+v", table, *row)
			}
			// A loaded entity, changed, updates its row.
			row.Name = "edited"
			row.SetDirty("name", true)
			if saved, err := items.Save(ctx, row); err != nil || !saved {
				t.Fatalf("%s: saved %v, err %v", table, saved, err)
			}
			if got, err := items.Get(ctx, id); err != nil || got.Name != "edited" {
				t.Errorf("%s: after editing a loaded entity: %+v, %v", table, got, err)
			}
			if got, err := items.Find().Where(map[string]any{"id": ""}).First(ctx); err != nil || got != nil {
				t.Errorf("%s: an empty uuid finds %+v, %v; want nothing", table, got, err)
			}
			if deleted, err := items.Delete(ctx, row); err != nil || !deleted {
				t.Fatalf("%s: deleted %v, err %v", table, deleted, err)
			}
			if n, err := items.Find().Count(ctx); err != nil || n != 0 {
				t.Errorf("%s: %d rows left after the delete, err %v", table, n, err)
			}
		}
	})
}
