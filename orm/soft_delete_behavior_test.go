package orm_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type sdCustomer struct {
	orm.Entity
	ID        int        `orm:"id"`
	Name      string     `orm:"name"`
	Email     string     `orm:"email"`
	DeletedAt *time.Time `orm:"deleted_at"`
	Notes     []sdNote   `orm:"notes"`
}

type sdNote struct {
	orm.Entity
	ID         int        `orm:"id"`
	CustomerID int        `orm:"customer_id"`
	Body       string     `orm:"body"`
	DeletedAt  *time.Time `orm:"deleted_at"`
}

func TestSoftDeleteBehaviorAllDatabases(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName := "orm_sd_" + kind
		datasource.Drop(connName)
		if err := datasource.SetConfig(connName, map[string]any{"url": dsn}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })

		raw, err := datasource.Get(connName)
		if err != nil {
			t.Fatal(err)
		}
		conn := raw.(*database.Connection)

		var stmts []string
		switch kind {
		case "mysql":
			stmts = []string{
				`CREATE TABLE sd_customers (id INT AUTO_INCREMENT PRIMARY KEY, name VARCHAR(100) NOT NULL, email VARCHAR(120) NOT NULL, deleted_at DATETIME NULL)`,
				`CREATE TABLE sd_notes (id INT AUTO_INCREMENT PRIMARY KEY, customer_id INT NOT NULL, body VARCHAR(200) NOT NULL, deleted_at DATETIME NULL)`,
			}
		case "postgres":
			stmts = []string{
				`CREATE TABLE sd_customers (id SERIAL PRIMARY KEY, name VARCHAR(100) NOT NULL, email VARCHAR(120) NOT NULL, deleted_at TIMESTAMP NULL)`,
				`CREATE TABLE sd_notes (id SERIAL PRIMARY KEY, customer_id INT NOT NULL, body VARCHAR(200) NOT NULL, deleted_at TIMESTAMP NULL)`,
			}
		default:
			stmts = []string{
				`CREATE TABLE sd_customers (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(100) NOT NULL, email VARCHAR(120) NOT NULL, deleted_at DATETIME NULL)`,
				`CREATE TABLE sd_notes (id INTEGER PRIMARY KEY AUTOINCREMENT, customer_id INTEGER NOT NULL, body VARCHAR(200) NOT NULL, deleted_at DATETIME NULL)`,
			}
		}
		for _, s := range stmts {
			if _, err := conn.Execute(ctx, s); err != nil {
				t.Fatal(err)
			}
		}

		fixedNow := time.Date(2026, 6, 15, 10, 30, 0, 0, time.UTC)
		customers := orm.NewTable[sdCustomer](orm.TableConfig{
			Alias: "SdCustomers", Table: "sd_customers", Connection: connName,
		})
		notes := orm.NewTable[sdNote](orm.TableConfig{
			Alias: "SdNotes", Table: "sd_notes", Connection: connName,
		})
		orm.AddHasMany(customers, "Notes", notes, orm.HasManyConfig{ForeignKey: []string{"customer_id"}})

		scrubErr := errors.New("scrub failed")
		failScrub := false
		customers.AddBehavior("SoftDelete", &orm.SoftDeleteBehavior{
			Now: func() time.Time { return fixedNow },
			Scrub: func(_ context.Context, entity any) error {
				if failScrub {
					return scrubErr
				}
				c := entity.(*sdCustomer)
				c.Name = "Erased"
				c.Email = "erased@deleted.invalid"
				return nil
			},
		})
		notes.AddBehavior("SoftDelete", &orm.SoftDeleteBehavior{
			Now: func() time.Time { return fixedNow },
		})

		alice := &sdCustomer{Name: "Alice", Email: "alice@example.com"}
		bob := &sdCustomer{Name: "Bob", Email: "bob@example.com"}
		if _, err := customers.Save(ctx, alice); err != nil {
			t.Fatal(err)
		}
		if _, err := customers.Save(ctx, bob); err != nil {
			t.Fatal(err)
		}
		n1 := &sdNote{CustomerID: alice.ID, Body: "Active note"}
		n2 := &sdNote{CustomerID: alice.ID, Body: "Deleted note"}
		if _, err := notes.Save(ctx, n1); err != nil {
			t.Fatal(err)
		}
		if _, err := notes.Save(ctx, n2); err != nil {
			t.Fatal(err)
		}

		// Soft-delete one note and verify eager loading (Contain) excludes soft-deleted notes.
		if ok, err := notes.Delete(ctx, n2); err != nil || !ok {
			t.Fatalf("soft delete note: ok=%v err=%v", ok, err)
		}
		loadedAlice, err := customers.Find().Where(map[string]any{"SdCustomers.id": alice.ID}).Contain("Notes").First(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(loadedAlice.Notes) != 1 || loadedAlice.Notes[0].Body != "Active note" {
			t.Fatalf("Contain(Notes) = %+v, want only Active note", loadedAlice.Notes)
		}

		// Scrub failure rolls back the delete transaction cleanly.
		failScrub = true
		if _, err := customers.Delete(ctx, bob); !errors.Is(err, scrubErr) {
			t.Fatalf("expected scrubErr, got %v", err)
		}
		failScrub = false
		stillBob, err := customers.Get(ctx, bob.ID)
		if err != nil || stillBob.Email != "bob@example.com" || stillBob.DeletedAt != nil {
			t.Fatalf("bob should be untouched after failed scrub: %+v, err=%v", stillBob, err)
		}

		// Soft-delete bob with GDPR scrub in the same transaction.
		ok, err := customers.Delete(ctx, bob)
		if err != nil || !ok {
			t.Fatalf("soft delete bob: ok=%v err=%v", ok, err)
		}
		if bob.DeletedAt == nil {
			t.Fatal("expected bob.DeletedAt to be set in memory")
		}

		// Default Find excludes bob.
		active, err := customers.Find().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(active) != 1 || active[0].ID != alice.ID {
			t.Fatalf("default Find = %+v, want only Alice", active)
		}

		// WithTrashed includes both, and bob has scrubbed PII.
		all, err := customers.Find().ApplyOptions(orm.WithTrashed()).OrderByAsc("SdCustomers.id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 2 || all[1].Name != "Erased" || all[1].Email != "erased@deleted.invalid" || all[1].DeletedAt == nil {
			t.Fatalf("WithTrashed = %+v", all)
		}

		// OnlyTrashed returns only bob.
		trashed, err := customers.Find().ApplyOptions(orm.OnlyTrashed()).All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(trashed) != 1 || trashed[0].ID != bob.ID {
			t.Fatalf("OnlyTrashed = %+v, want only Bob", trashed)
		}

		// Restore clears deleted_at and brings bob back to default Find.
		restored, err := orm.Restore(ctx, customers, &trashed[0])
		if err != nil || !restored {
			t.Fatalf("Restore: restored=%v err=%v", restored, err)
		}
		if trashed[0].DeletedAt != nil {
			t.Fatal("expected DeletedAt nil after Restore")
		}
		afterRestore, err := customers.Find().All(ctx)
		if err != nil || len(afterRestore) != 2 {
			t.Fatalf("after Restore Find = %d, err=%v", len(afterRestore), err)
		}

		// HardDelete physically removes the row so even WithTrashed does not see it.
		hardOK, err := customers.Delete(ctx, &trashed[0], orm.HardDelete())
		if err != nil || !hardOK {
			t.Fatalf("HardDelete: ok=%v err=%v", hardOK, err)
		}
		afterHard, err := customers.Find().ApplyOptions(orm.WithTrashed()).All(ctx)
		if err != nil || len(afterHard) != 1 || afterHard[0].ID != alice.ID {
			t.Fatalf("after HardDelete WithTrashed = %+v, err=%v", afterHard, err)
		}
	})
}

func TestSoftDeleteDoubleDeleteGuardAndBeforeDeletePriority(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		connName := "orm_sd_guard_" + kind
		datasource.Drop(connName)
		if err := datasource.SetConfig(connName, map[string]any{"url": dsn}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })
		raw, err := datasource.Get(connName)
		if err != nil {
			t.Fatal(err)
		}
		conn := raw.(*database.Connection)
		ddl := `CREATE TABLE sd_customers (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(100) NOT NULL, email VARCHAR(120) NOT NULL, deleted_at DATETIME NULL)`
		switch kind {
		case "mysql":
			ddl = `CREATE TABLE sd_customers (id INT AUTO_INCREMENT PRIMARY KEY, name VARCHAR(100) NOT NULL, email VARCHAR(120) NOT NULL, deleted_at DATETIME NULL)`
		case "postgres":
			ddl = `CREATE TABLE sd_customers (id SERIAL PRIMARY KEY, name VARCHAR(100) NOT NULL, email VARCHAR(120) NOT NULL, deleted_at TIMESTAMP NULL)`
		}
		if _, err := conn.Execute(ctx, ddl); err != nil {
			t.Fatal(err)
		}

		t1 := time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC)
		t2 := time.Date(2026, 6, 2, 10, 0, 0, 0, time.UTC)
		curTime := t1
		scrubCalls := 0
		afterDeleteCalls := 0
		blockDelete := true

		customers := orm.NewTable[sdCustomer](orm.TableConfig{
			Alias: "SdCustomers", Table: "sd_customers", Connection: connName,
		})
		// Add SoftDeleteBehavior FIRST (typical constructor order), then app-level OnBeforeDelete guard.
		customers.AddBehavior("SoftDelete", &orm.SoftDeleteBehavior{
			Now: func() time.Time { return curTime },
			Scrub: func(_ context.Context, entity any) error {
				scrubCalls++
				entity.(*sdCustomer).Email = "erased@deleted.invalid"
				return nil
			},
		})
		customers.OnBeforeDelete(func(_ context.Context, ev *event.Event, _ *sdCustomer) error {
			if blockDelete {
				ev.SetResult(false)
				ev.StopPropagation()
			}
			return nil
		})
		customers.OnAfterDelete(func(_ context.Context, _ *event.Event, _ *sdCustomer) error {
			afterDeleteCalls++
			return nil
		})

		alice := &sdCustomer{Name: "Alice", Email: "alice@example.com"}
		if _, err := customers.Save(ctx, alice); err != nil {
			t.Fatal(err)
		}

		// 1. App-level OnBeforeDelete guard runs BEFORE SoftDeleteBehavior and blocks delete.
		if ok, err := customers.Delete(ctx, alice); err != nil || ok {
			t.Fatalf("guarded delete: ok=%v err=%v; want false, nil", ok, err)
		}
		if scrubCalls != 0 || afterDeleteCalls != 0 {
			t.Fatalf("guarded delete ran scrub=%d afterDelete=%d", scrubCalls, afterDeleteCalls)
		}

		// 2. Allow delete: first soft-delete succeeds once at t1.
		blockDelete = false
		if ok, err := customers.Delete(ctx, alice); err != nil || !ok {
			t.Fatalf("first soft delete: ok=%v err=%v", ok, err)
		}
		if scrubCalls != 1 || afterDeleteCalls != 1 {
			t.Fatalf("first soft delete: scrub=%d afterDelete=%d", scrubCalls, afterDeleteCalls)
		}

		// 3. Second (stale/double) delete at t2 returns false, does NOT overwrite deleted_at or re-fire Scrub/AfterDelete.
		curTime = t2
		stale := &sdCustomer{ID: alice.ID, Name: "Alice", Email: "alice@example.com"}
		stale.Clean()
		if ok, err := customers.Delete(ctx, stale); err != nil || ok {
			t.Fatalf("double soft delete: ok=%v err=%v; want false, nil", ok, err)
		}
		if scrubCalls != 1 || afterDeleteCalls != 1 {
			t.Fatalf("double soft delete re-fired hooks: scrub=%d afterDelete=%d", scrubCalls, afterDeleteCalls)
		}
		stored, err := customers.Find().ApplyOptions(orm.WithTrashed()).Where(map[string]any{"SdCustomers.id": alice.ID}).First(ctx)
		if err != nil || stored.DeletedAt == nil || !stored.DeletedAt.Equal(t1) {
			t.Fatalf("deleted_at overwritten: got %v, want %v (err=%v)", stored.DeletedAt, t1, err)
		}
	})
}
