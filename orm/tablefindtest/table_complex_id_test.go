package tablefindtest

import (
	"context"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

type dateKeyEntity struct {
	orm.Entity
	ID    time.Time `orm:"id"`
	Title string    `orm:"title"`
}

func seedDateKeys(t *testing.T, kind, dsn string) *orm.Table[dateKeyEntity] {
	t.Helper()
	_, name := ormtest.OpenDB(t, kind, dsn, `CREATE TABLE date_keys (id DATE PRIMARY KEY, title VARCHAR(255))`)
	return orm.NewTable[dateKeyEntity](orm.TableConfig{
		Alias:      "DateKeys",
		Table:      "date_keys",
		Connection: name,
	})
}

// Ports: ORM/TableComplexIdTest::testSaveNew
// Saving a new entity whose primary key is a DATE column writes the date key
// and allows querying it back by that same time.Time value.
func TestTableComplexIdSaveNew(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := seedDateKeys(t, kind, dsn)

		now := time.Now().UTC().Truncate(time.Second)
		e := &dateKeyEntity{ID: now, Title: "shiny new"}
		ok, err := table.Save(ctx, e)
		if err != nil || !ok {
			t.Fatalf("Save = (%v, %v), want (true, nil)", ok, err)
		}
		if !e.ID.Equal(now) {
			t.Errorf("entity.ID = %v, want %v", e.ID, now)
		}

		row, err := table.Find().Where(map[string]any{"id": e.ID}).First(ctx)
		if err != nil || row == nil {
			t.Fatalf("First = (%v, %v)", row, err)
		}
		if row.ID.Format("2006-01-02") != e.ID.Format("2006-01-02") {
			t.Errorf("row.ID = %s, want %s", row.ID.Format("2006-01-02"), e.ID.Format("2006-01-02"))
		}
		if row.Title != "shiny new" {
			t.Errorf("row.Title = %q, want %q", row.Title, "shiny new")
		}
	})
}

// Ports: ORM/TableComplexIdTest::testSaveUpdate
// Loading an entity with a DATE primary key, modifying a field, and saving it
// performs an UPDATE keyed by the DATE column.
func TestTableComplexIdSaveUpdate(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := seedDateKeys(t, kind, dsn)

		id := time.Date(2025, 4, 15, 0, 0, 0, 0, time.UTC)
		e := &dateKeyEntity{ID: id, Title: "shiny update"}
		if ok, err := table.Save(ctx, e); err != nil || !ok {
			t.Fatalf("Save(insert) = (%v, %v)", ok, err)
		}

		row, err := table.Find().Where(map[string]any{"id": e.ID}).First(ctx)
		if err != nil || row == nil {
			t.Fatalf("First = (%v, %v)", row, err)
		}
		row.Title = "things"
		row.SetDirty("title", true)
		if ok, err := table.Save(ctx, row); err != nil || !ok {
			t.Fatalf("Save(update) = (%v, %v)", ok, err)
		}

		reloaded, err := table.Find().Where(map[string]any{"id": id}).First(ctx)
		if err != nil || reloaded == nil {
			t.Fatalf("reload = (%v, %v)", reloaded, err)
		}
		if reloaded.Title != "things" {
			t.Errorf("reloaded.Title = %q, want %q", reloaded.Title, "things")
		}
	})
}

// Ports: ORM/TableComplexIdTest::testDelete
// Deleting an entity with a DATE primary key removes the row from the table.
func TestTableComplexIdDelete(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		table := seedDateKeys(t, kind, dsn)

		id := time.Date(2025, 4, 16, 0, 0, 0, 0, time.UTC)
		e := &dateKeyEntity{ID: id, Title: "shiny delete"}
		if ok, err := table.Save(ctx, e); err != nil || !ok {
			t.Fatalf("Save = (%v, %v)", ok, err)
		}

		ok, err := table.Delete(ctx, e)
		if err != nil || !ok {
			t.Fatalf("Delete = (%v, %v), want (true, nil)", ok, err)
		}
		row, err := table.Find().Where(map[string]any{"id": e.ID}).First(ctx)
		if err != nil {
			t.Fatalf("First after delete: %v", err)
		}
		if row != nil {
			t.Errorf("expected no row left, got %+v", row)
		}
	})
}
