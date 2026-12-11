package savetest

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// A save that fails after associated entities were saved rolls back their
// rows, and must roll back the entities too: a supplier that kept the id of
// a row that no longer exists, and was clean, would be linked, not
// inserted, when the user corrects the form and saves again.
func TestFailedSaveRestoresAssociatedEntities(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		shops, items, _, conn := ormtest.ShopTables(t, kind, dsn, false)
		shop := ormtest.MustNewEntity(t, shops, map[string]any{
			"name":    "corner",
			"owner":   map[string]any{"name": "ann"},
			"profile": map[string]any{"body": "since 1990"},
		})
		// hasMany data is not marshalled yet: the items are built apart.
		shop.Items = []ormtest.Item{
			*ormtest.MustNewEntity(t, items, map[string]any{"name": "first"}),
			*ormtest.MustNewEntity(t, items, map[string]any{"name": "broken"}),
		}
		shop.SetDirty("items", true)
		if ok, err := shops.Save(ctx, shop); err != nil || ok {
			t.Fatalf("Save = %v, %v; want false", ok, err)
		}
		if shop.ID != 0 || shop.OwnerID != 0 || shop.IsDirty("owner_id") {
			t.Errorf("shop id %d, owner_id %d (dirty %v); want both zero and owner_id clean", shop.ID, shop.OwnerID, shop.IsDirty("owner_id"))
		}
		if !shop.IsDirty("owner") || !shop.IsDirty("profile") || !shop.IsDirty("items") {
			t.Errorf("the shop's association properties are not dirty: %v", shop.Dirty())
		}
		if shop.Owner.ID != 0 || !shop.Owner.IsDirty("name") {
			t.Errorf("owner id %d, dirty %v; want zero and name dirty", shop.Owner.ID, shop.Owner.Dirty())
		}
		if shop.Profile.ID != 0 || shop.Profile.ShopID != 0 || !shop.Profile.IsDirty("body") {
			t.Errorf("profile id %d, shop_id %d, dirty %v", shop.Profile.ID, shop.Profile.ShopID, shop.Profile.Dirty())
		}
		first := shop.Items[0]
		if first.ID != 0 || first.ShopID != 0 || !first.IsDirty("name") {
			t.Errorf("first item id %d, shop_id %d, dirty %v", first.ID, first.ShopID, first.Dirty())
		}
		if !shop.Items[1].HasErrors() {
			t.Error("the item that broke the rule lost its error")
		}

		shop.Items[1].Name = "second"
		shop.Items[1].SetDirty("name", true)
		if ok, err := shops.Save(ctx, shop); err != nil || !ok {
			t.Fatalf("retry Save = %v, %v", ok, err)
		}
		for table, want := range map[string]int{"owners": 1, "shops": 1, "profiles": 1, "items": 2} {
			rows, err := conn.SelectQuery().Select("id").From(table).All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if n := len(rows); n != want {
				t.Errorf("%s has %d rows, want %d", table, n, want)
			}
		}
		stored, err := shops.Find().Contain("Owners", "Profiles", "Items").Where(map[string]any{"Shops.id": shop.ID}).First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if stored.Owner == nil || stored.Owner.ID != shop.Owner.ID || stored.Profile == nil || stored.Profile.ID != shop.Profile.ID || len(stored.Items) != 2 {
			t.Errorf("stored shop %+v does not link the saved owner %d, profile and items", stored, shop.Owner.ID)
		}
	})
}

// Labels saved before their junction row fails are
// rolled back with it, and lose the ids of rows that are gone.
func TestFailedLinkRestoresBelongsToManyTargets(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		shops, items, labels, _ := ormtest.ShopTables(t, kind, dsn, true)
		shop := ormtest.MustNewEntity(t, shops, map[string]any{
			"name":  "corner",
			"owner": map[string]any{"name": "ann"},
		})
		shop.Items = []ormtest.Item{*ormtest.MustNewEntity(t, items, map[string]any{"name": "first"})}
		shop.SetDirty("items", true)
		shop.Labels = []ormtest.Label{*ormtest.MustNewEntity(t, labels, map[string]any{"name": "local"})}
		shop.SetDirty("labels", true)
		if ok, err := shops.Save(ctx, shop); err == nil || ok {
			t.Fatalf("Save = %v, %v; want the junction insert's error", ok, err)
		}
		label := shop.Labels[0]
		if label.ID != 0 || !label.IsDirty("name") {
			t.Errorf("label id %d, dirty %v; want zero and name dirty", label.ID, label.Dirty())
		}
		if shop.ID != 0 || shop.Items[0].ID != 0 || shop.Items[0].ShopID != 0 || !shop.IsDirty("labels") {
			t.Errorf("shop %d, item %d/%d, dirty %v", shop.ID, shop.Items[0].ID, shop.Items[0].ShopID, shop.Dirty())
		}
	})
}
