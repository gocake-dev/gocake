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

type ticketTier struct {
	orm.Entity
	ID            int     `orm:"id"`
	Name          string  `orm:"name"`
	ReservedCount int     `orm:"reserved_count"`
	Notes         *string `orm:"notes"`
}

func seedTicketTiers(t *testing.T, kind, dsn string) (*orm.Table[ticketTier], *database.Connection) {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	pk := map[string]string{
		"sqlite":   "INTEGER PRIMARY KEY AUTOINCREMENT",
		"mysql":    "INTEGER AUTO_INCREMENT PRIMARY KEY",
		"postgres": "SERIAL PRIMARY KEY",
	}[kind]
	ddl := "CREATE TABLE ticket_tiers (id " + pk + ", name VARCHAR(100) NOT NULL, reserved_count INTEGER NOT NULL DEFAULT 0, notes VARCHAR(255) NULL)"
	if _, err := conn.Execute(context.Background(), ddl); err != nil {
		t.Fatal(err)
	}
	table := orm.NewTable[ticketTier](orm.TableConfig{
		Alias:      "TicketTiers",
		Table:      "ticket_tiers",
		Connection: name,
	})
	return table, conn
}

func TestSaveDetectsDirectStructMutationWithoutSetDirty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tiers, conn := seedTicketTiers(t, kind, dsn)

		initial := &ticketTier{Name: "VIP", ReservedCount: 0}
		if saved, err := tiers.Save(ctx, initial); err != nil || !saved {
			t.Fatalf("initial Save: saved=%v err=%v", saved, err)
		}

		// 1. Load inside a transaction (with ForUpdate on dialects that support it),
		// mutate Go fields directly, and Save without SetDirty.
		err := conn.Transactional(ctx, func(txCtx context.Context) error {
			q := tiers.Find().Where(map[string]any{"TicketTiers.id": initial.ID})
			if kind != "sqlite" {
				q = q.ForUpdate()
			}
			tier, err := q.First(txCtx)
			if err != nil {
				return err
			}
			tier.ReservedCount += 3
			note := "reserved for VIPs"
			tier.Notes = &note
			saved, err := tiers.Save(txCtx, tier)
			if err != nil {
				return err
			}
			if !saved {
				t.Fatalf("expected Save to return true")
			}

			// 2. Second consecutive mutation on the same entity instance also saves (snapshot refreshed).
			tier.ReservedCount += 2
			tier.Notes = nil
			saved, err = tiers.Save(txCtx, tier)
			if err != nil {
				return err
			}
			if !saved {
				t.Fatalf("expected second Save to return true")
			}
			return nil
		})
		if err != nil {
			t.Fatalf("transaction failed: %v", err)
		}

		reloaded, err := tiers.Get(ctx, initial.ID)
		if err != nil {
			t.Fatalf("Get: %v", err)
		}
		if reloaded.ReservedCount != 5 {
			t.Errorf("ReservedCount = %d, want 5", reloaded.ReservedCount)
		}
		if reloaded.Notes != nil {
			t.Errorf("Notes = %q, want nil", *reloaded.Notes)
		}
	})
}

func TestSaveUnchangedEntityIsStillNoOpAndRespectsExplicitSetDirty(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tiers, _ := seedTicketTiers(t, kind, dsn)

		beforeSaveCalls := 0
		tiers.OnBeforeSave(func(_ context.Context, _ *event.Event, _ *ticketTier, _ bool) error {
			beforeSaveCalls++
			return nil
		})

		initial := &ticketTier{Name: "GA", ReservedCount: 1}
		if saved, err := tiers.Save(ctx, initial); err != nil || !saved {
			t.Fatalf("initial Save: saved=%v err=%v", saved, err)
		}
		if beforeSaveCalls != 1 {
			t.Fatalf("beforeSaveCalls = %d, want 1", beforeSaveCalls)
		}

		// Reloaded unchanged entity does not run beforeSave or UPDATE.
		loaded, err := tiers.Get(ctx, initial.ID)
		if err != nil {
			t.Fatal(err)
		}
		if saved, err := tiers.Save(ctx, loaded); err != nil || !saved {
			t.Fatalf("no-op Save: saved=%v err=%v", saved, err)
		}
		if beforeSaveCalls != 1 {
			t.Errorf("unchanged Save fired beforeSave: calls = %d, want 1", beforeSaveCalls)
		}

		// Mutating a field then explicitly marking SetDirty(field, false) opts it out.
		loaded.Name = "IgnoredChange"
		loaded.SetDirty("name", false)
		if saved, err := tiers.Save(ctx, loaded); err != nil || !saved {
			t.Fatalf("SetDirty(false) Save: saved=%v err=%v", saved, err)
		}
		if beforeSaveCalls != 1 {
			t.Errorf("SetDirty(false) Save fired beforeSave: calls = %d, want 1", beforeSaveCalls)
		}
		reloaded, err := tiers.Get(ctx, initial.ID)
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.Name != "GA" {
			t.Errorf("Name = %q, want GA", reloaded.Name)
		}

		// Explicit SetDirty(field, true) still forces save even when value is unchanged.
		reloaded.SetDirty("name", true)
		if saved, err := tiers.Save(ctx, reloaded); err != nil || !saved {
			t.Fatalf("SetDirty(true) Save: saved=%v err=%v", saved, err)
		}
		if beforeSaveCalls != 2 {
			t.Errorf("SetDirty(true) Save did not fire beforeSave: calls = %d, want 2", beforeSaveCalls)
		}
	})
}

func TestSaveDetectsDirectStructMutationInBeforeSave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		tiers, _ := seedTicketTiers(t, kind, dsn)

		tiers.OnBeforeSave(func(_ context.Context, _ *event.Event, e *ticketTier, isNew bool) error {
			if !isNew && e.ReservedCount >= 10 {
				e.Name = e.Name + " (Full)"
			}
			return nil
		})

		initial := &ticketTier{Name: "EarlyBird", ReservedCount: 0}
		if saved, err := tiers.Save(ctx, initial); err != nil || !saved {
			t.Fatalf("initial Save: saved=%v err=%v", saved, err)
		}

		loaded, err := tiers.Get(ctx, initial.ID)
		if err != nil {
			t.Fatal(err)
		}
		loaded.ReservedCount = 10
		if saved, err := tiers.Save(ctx, loaded); err != nil || !saved {
			t.Fatalf("update Save: saved=%v err=%v", saved, err)
		}

		reloaded, err := tiers.Get(ctx, initial.ID)
		if err != nil {
			t.Fatal(err)
		}
		if reloaded.ReservedCount != 10 || reloaded.Name != "EarlyBird (Full)" {
			t.Errorf("reloaded = %+v, want ReservedCount=10 Name='EarlyBird (Full)'", *reloaded)
		}
	})
}
