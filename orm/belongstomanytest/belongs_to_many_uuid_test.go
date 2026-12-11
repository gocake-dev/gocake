package belongstomanytest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/utility"
)

// BuTag is a tag keyed by a binary UUID.
type BuTag struct {
	orm.Entity
	ID   string
	Name string
}

// BuItem is an item keyed by a binary UUID, linked to tags through a
// junction whose keys are binary UUIDs too.
type BuItem struct {
	orm.Entity
	ID             string
	Name           string
	Published      bool
	BinaryUuidTags []BuTag //nolint:revive // named after the association, as the property is
}

// Ports: ORM/Association/BelongsToManyTest::testReplaceLinkBinaryUuid
// Replacing the links of a row keyed by a binary UUID compares the
// junction's stored key bytes with the entities' text UUIDs: a tag that
// stays linked is recognised as linked, a new one is inserted, and the
// one dropped from the list is unlinked.
func TestBelongsToManyReplaceLinkBinaryUUID(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		key := "BINARY(16)"
		if kind == "postgres" {
			key = "UUID"
		}
		for _, ddl := range []string{
			"CREATE TABLE binary_uuid_items (id " + key + " NOT NULL PRIMARY KEY, name VARCHAR(50) NOT NULL, published BOOLEAN NOT NULL)",
			"CREATE TABLE binary_uuid_tags (id " + key + " NOT NULL PRIMARY KEY, name VARCHAR(50) NOT NULL)",
			"CREATE TABLE binary_uuid_items_binary_uuid_tags (id " + pk + ", binary_uuid_item_id " + key + " NOT NULL, binary_uuid_tag_id " + key + " NOT NULL)",
		} {
			if _, err := conn.Execute(ctx, ddl); err != nil {
				t.Fatal(err)
			}
		}
		items := orm.NewTable[BuItem](orm.TableConfig{Alias: "BinaryUuidItems", Connection: name})
		tags := orm.NewTable[BuTag](orm.TableConfig{Alias: "BinaryUuidTags", Connection: name})
		orm.AddBelongsToMany(items, "BinaryUuidTags", tags, orm.BelongsToManyConfig{})

		for _, n := range []string{"Item 1", "Item 2"} {
			if _, err := items.Save(ctx, &BuItem{ID: utility.UUID(), Name: n, Published: true}); err != nil {
				t.Fatal(err)
			}
		}
		for _, n := range []string{"Defect", "Enhancement"} {
			if _, err := tags.Save(ctx, &BuTag{ID: utility.UUID(), Name: n}); err != nil {
				t.Fatal(err)
			}
		}
		item, err := items.Find().Where(map[string]any{"BinaryUuidItems.name": "Item 1"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		existing, err := tags.Find().Where(map[string]any{"BinaryUuidTags.name": "Defect"}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}

		item.BinaryUuidTags = []BuTag{*existing, {Name: "net new"}}
		item.SetDirty("binary_uuid_tags", true)
		item.Name = "Updated"
		item.SetDirty("name", true)
		if saved, err := items.Save(ctx, item); err != nil || !saved {
			t.Fatalf("saved %v, %v", saved, err)
		}

		refresh, err := items.Find().Where(map[string]any{"id": item.ID}).Contain("BinaryUuidTags").FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(refresh.BinaryUuidTags) != 2 {
			t.Fatalf("tags %+v, want two", refresh.BinaryUuidTags)
		}

		refresh.BinaryUuidTags = refresh.BinaryUuidTags[:1]
		refresh.SetDirty("binary_uuid_tags", true)
		if saved, err := items.Save(ctx, refresh); err != nil || !saved {
			t.Fatalf("saved %v, %v", saved, err)
		}
		refresh, err = items.Get(ctx, item.ID, orm.GetOptions{Options: orm.FindOptions{Contain: []string{"BinaryUuidTags"}}})
		if err != nil {
			t.Fatal(err)
		}
		if len(refresh.BinaryUuidTags) != 1 {
			t.Fatalf("tags %+v, want one to remain", refresh.BinaryUuidTags)
		}
	})
}
