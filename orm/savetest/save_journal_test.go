package savetest

import (
	"context"
	"errors"
	"testing"

	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// A Save run by an afterSaveCommit listener happens after the first save
// is over, so it is an operation of its own: when it fails, the entities
// it saved before failing get their keys back, as with any failed Save.
// Otherwise a child keeps the id of a row that was rolled back, and the
// corrected retry updates nothing instead of inserting it.
func TestSaveInAfterSaveCommitOwnsItsJournal(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		shops, items, _, _ := ormtest.ShopTables(t, kind, dsn, false)
		branch := ormtest.MustNewEntity(t, shops, map[string]any{"name": "branch", "owner": map[string]any{"name": "bob"}})
		branch.Items = []ormtest.Item{
			*ormtest.MustNewEntity(t, items, map[string]any{"name": "first"}),
			*ormtest.MustNewEntity(t, items, map[string]any{"name": "broken"}),
		}
		branch.SetDirty("items", true)
		var branchOK bool
		var branchErr error
		shops.OnAfterSaveCommit(func(ctx context.Context, _ *event.Event, s *ormtest.Shop, _ bool) error {
			if s.Name == "main" {
				branchOK, branchErr = shops.Save(ctx, branch)
			}
			return nil
		})
		main := ormtest.MustNewEntity(t, shops, map[string]any{"name": "main", "owner": map[string]any{"name": "ann"}})
		if ok, err := shops.Save(ctx, main); err != nil || !ok {
			t.Fatalf("Save = %v, %v", ok, err)
		}
		if branchErr != nil || branchOK {
			t.Fatalf("the listener's Save = %v, %v; want false", branchOK, branchErr)
		}
		if branch.ID != 0 || branch.OwnerID != 0 || branch.Owner.ID != 0 {
			t.Errorf("branch id %d, owner_id %d, owner id %d; want all zero", branch.ID, branch.OwnerID, branch.Owner.ID)
		}
		if first := branch.Items[0]; first.ID != 0 || first.ShopID != 0 || !first.IsDirty("name") {
			t.Errorf("first item id %d, shop_id %d, dirty %v; want zero, zero, name dirty", first.ID, first.ShopID, first.Dirty())
		}
	})
}

// A panic in a listener rolls the transaction back; the entities must not
// keep the keys of rows that were never committed, or a recovered handler
// that saves them again would update rows that do not exist.
func TestPanickingSaveRestoresEntities(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		shops, items, _, conn := ormtest.ShopTables(t, kind, dsn, false)
		items.OnAfterSave(func(_ context.Context, _ *event.Event, i *ormtest.Item, _ bool) error {
			if i.Name == "boom" {
				panic("listener exploded")
			}
			return nil
		})
		shop := ormtest.MustNewEntity(t, shops, map[string]any{"name": "corner", "owner": map[string]any{"name": "ann"}})
		shop.Items = []ormtest.Item{
			*ormtest.MustNewEntity(t, items, map[string]any{"name": "first"}),
			*ormtest.MustNewEntity(t, items, map[string]any{"name": "boom"}),
		}
		shop.SetDirty("items", true)
		func() {
			defer func() {
				if r := recover(); r != "listener exploded" {
					t.Errorf("recovered %v; want the listener's panic", r)
				}
			}()
			_, _ = shops.Save(ctx, shop)
		}()
		if shop.ID != 0 || shop.OwnerID != 0 || shop.Owner.ID != 0 {
			t.Errorf("shop id %d, owner_id %d, owner id %d; want all zero", shop.ID, shop.OwnerID, shop.Owner.ID)
		}
		for i, item := range shop.Items {
			if item.ID != 0 || item.ShopID != 0 {
				t.Errorf("item %d: id %d, shop_id %d; want zero", i, item.ID, item.ShopID)
			}
		}
		for _, table := range []string{"owners", "shops", "items"} {
			rows, err := conn.SelectQuery().Select("id").From(table).All(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != 0 {
				t.Errorf("%s has %d rows after the panic; want 0", table, len(rows))
			}
		}
	})
}

// The row is committed before afterSaveCommit runs, so an error from its
// listener does not undo the save: the entity is clean and not new, and
// saving it again without changes writes nothing rather than inserting a
// second row.
func TestAfterSaveCommitErrorStillCleans(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		shops, _, _, conn := ormtest.ShopTables(t, kind, dsn, false)
		failure := errors.New("mail server down")
		var dirtyInListener bool
		shops.OnAfterSaveCommit(func(_ context.Context, _ *event.Event, s *ormtest.Shop, _ bool) error {
			dirtyInListener = s.IsDirty("name")
			return failure
		})
		shop := ormtest.MustNewEntity(t, shops, map[string]any{"name": "corner", "owner": map[string]any{"name": "ann"}})
		ok, err := shops.Save(ctx, shop)
		if !ok || !errors.Is(err, failure) {
			t.Fatalf("Save = %v, %v; want true and the listener's error", ok, err)
		}
		if !dirtyInListener {
			t.Error("the listener saw a clean entity; it runs before the entity is cleaned")
		}
		if shop.ID == 0 || len(shop.Dirty()) != 0 {
			t.Errorf("shop id %d, dirty %v; want a key and nothing dirty", shop.ID, shop.Dirty())
		}
		if ok, err := shops.Save(ctx, shop); !ok || err != nil {
			t.Fatalf("second Save = %v, %v; want true, nil (nothing to write)", ok, err)
		}
		rows, err := conn.SelectQuery().Select("id").From("shops").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 {
			t.Errorf("shops has %d rows; want 1", len(rows))
		}
	})
}
