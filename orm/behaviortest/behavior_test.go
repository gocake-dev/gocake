package behaviortest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Stamped is an entity with the Timestamp behavior's default columns.
type Stamped struct {
	orm.Entity
	ID       int
	Name     string
	Created  *time.Time
	Modified *time.Time
}

// Unstamped has neither created nor modified.
type Unstamped struct {
	orm.Entity
	ID   int
	Name string
}

var fixedTS = time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)

func fixedBehavior() *orm.TimestampBehavior {
	return &orm.TimestampBehavior{Now: func() time.Time { return fixedTS }}
}

// saveEvent is the Model.beforeSave event a save dispatches for e.
func saveEvent(e any, isNew bool) *event.Event {
	return event.New(orm.EventBeforeSave, nil, map[string]any{"entity": e, "isNew": isNew})
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testCreatedAbsent, ORM/Behavior/TimestampBehaviorTest::testCreatedNotNew, ORM/Behavior/TimestampBehaviorTest::testModifiedAbsent
// A new row gets its creation time; an existing row keeps it and only its
// modification time moves, so `created` never lies about a record's age.
func TestTimestampNewAndExisting(t *testing.T) {
	ctx := context.Background()
	e := &Stamped{Name: "Foo"}
	if err := fixedBehavior().HandleEvent(ctx, saveEvent(e, true)); err != nil {
		t.Fatal(err)
	}
	if e.Created == nil || !e.Created.Equal(fixedTS) {
		t.Errorf("created = %v, want %v", e.Created, fixedTS)
	}

	e = &Stamped{ID: 1, Name: "Foo"}
	if err := fixedBehavior().HandleEvent(ctx, saveEvent(e, false)); err != nil {
		t.Fatal(err)
	}
	if e.Created != nil {
		t.Errorf("created is untouched on an existing entity, got %v", e.Created)
	}
	if e.Modified == nil || !e.Modified.Equal(fixedTS) {
		t.Errorf("modified = %v, want %v", e.Modified, fixedTS)
	}
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testCreatedPresent, ORM/Behavior/TimestampBehaviorTest::testModifiedPresent
// A value the application set (a dirty field) wins over the behavior; a
// value that was only read from the database (clean) is replaced.
func TestTimestampDirtyFieldsWin(t *testing.T) {
	ctx := context.Background()
	name := ormtest.SqliteSchema(t, "CREATE TABLE stamped (id INTEGER PRIMARY KEY, name VARCHAR(50), created DATETIME NULL, modified DATETIME NULL)")
	stamped := orm.NewTable[Stamped](orm.TableConfig{Alias: "Stamped", Connection: name})
	existing := time.Date(2011, 11, 11, 0, 0, 0, 0, time.UTC)

	e := ormtest.MustNewEntity(t, stamped, map[string]any{"name": "Foo", "created": existing})
	if err := fixedBehavior().HandleEvent(ctx, saveEvent(e, true)); err != nil {
		t.Fatal(err)
	}
	if !e.Created.Equal(existing) {
		t.Errorf("created = %v, want the value that was set, %v", e.Created, existing)
	}

	e = ormtest.MustNewEntity(t, stamped, map[string]any{"name": "Foo", "modified": existing})
	e.Clean()
	e.ID = 1
	if err := fixedBehavior().HandleEvent(ctx, saveEvent(e, false)); err != nil {
		t.Fatal(err)
	}
	if !e.Modified.Equal(fixedTS) {
		t.Errorf("a clean modified is updated: %v, want %v", e.Modified, fixedTS)
	}
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testModifiedMissingColumn
// Tables without the columns can still use the behavior.
func TestTimestampMissingColumns(t *testing.T) {
	e := &Unstamped{Name: "Foo"}
	if err := fixedBehavior().HandleEvent(context.Background(), saveEvent(e, true)); err != nil {
		t.Fatal(err)
	}
	if e.Name != "Foo" || e.IsDirty("created") || e.IsDirty("modified") {
		t.Errorf("entity = %+v", e)
	}
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testInvalidEventConfig
// A typo in the configuration is reported, not silently ignored.
func TestTimestampInvalidWhen(t *testing.T) {
	b := &orm.TimestampBehavior{Events: map[string][]orm.TimestampField{orm.EventBeforeSave: {{Column: "created", When: "fat fingers"}}}}
	err := b.HandleEvent(context.Background(), saveEvent(&Stamped{}, true))
	if !errors.Is(err, orm.ErrInvalidWhen) {
		t.Fatalf("err = %v", err)
	}
	const want = "When should be one of \"always\", \"new\" or \"existing\". The passed value `fat fingers` is invalid"
	if err.Error() != want {
		t.Errorf("message = %q, want %q", err.Error(), want)
	}
}

// Ports: ORM/EntityTest::testClean
// Dirty state is what the Timestamp behavior and later partial updates
// rely on: patched fields are dirty, Clean and a save forget it.
func TestEntityDirtyAndClean(t *testing.T) {
	stamped := orm.NewTable[Stamped](orm.TableConfig{Alias: "Stamped"})
	e := ormtest.MustNewEntity(t, stamped, map[string]any{"id": "1", "name": "Foo"})
	if !e.IsDirty("id") || !e.IsDirty("name") || e.IsDirty("created") {
		t.Errorf("dirty after NewEntity: id %v, name %v, created %v", e.IsDirty("id"), e.IsDirty("name"), e.IsDirty("created"))
	}
	e.Clean()
	if e.IsDirty("id") || e.IsDirty("name") {
		t.Error("Clean should leave no field dirty")
	}
	ormtest.MustPatchEntity(t, stamped, e, map[string]any{"name": "Foo"})
	if e.IsDirty("name") {
		t.Error("patching a field with the value it has does not make it dirty")
	}
	ormtest.MustPatchEntity(t, stamped, e, map[string]any{"name": "Bar"})
	if !e.IsDirty("name") {
		t.Error("a changed field is dirty")
	}
	e.SetDirty("name", false)
	if e.IsDirty("name") {
		t.Error("SetDirty(false)")
	}
}

// Ports: ORM/Behavior/TimestampBehaviorTest::testSaveTriggersInsert
// Through Save the behavior's values reach the database, on every driver;
// an update moves only the modification time.
func TestTimestampSave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		ctx := context.Background()
		if _, err := conn.Execute(ctx, "CREATE TABLE stamped (id "+pk+", name VARCHAR(50), created TIMESTAMP NULL, modified TIMESTAMP NULL)"); err != nil {
			t.Fatal(err)
		}
		now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
		table := orm.NewTable[Stamped](orm.TableConfig{Alias: "Stamped", Connection: name})
		table.AddBehavior("Timestamp", &orm.TimestampBehavior{Now: func() time.Time { return now }})
		if !table.HasBehavior("Timestamp") {
			t.Fatal("HasBehavior")
		}
		e := ormtest.MustNewEntity(t, table, map[string]any{"name": "timestamp test"})
		if saved, err := table.Save(ctx, e); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if e.IsDirty("name") || e.IsDirty("created") {
			t.Error("a saved entity is clean")
		}
		row, err := table.Find().Where(map[string]any{"id": e.ID}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if row.Created == nil || !row.Created.Equal(now) || row.Modified == nil || !row.Modified.Equal(now) {
			t.Fatalf("created %v, modified %v, want %v", row.Created, row.Modified, now)
		}

		now = now.Add(time.Hour)
		ormtest.MustPatchEntity(t, table, row, map[string]any{"name": "edited"})
		if saved, err := table.Save(ctx, row); err != nil || !saved {
			t.Fatal(saved, err)
		}
		row, err = table.Find().Where(map[string]any{"id": e.ID}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !row.Created.Equal(now.Add(-time.Hour)) || !row.Modified.Equal(now) || row.Name != "edited" {
			t.Errorf("after update: %+v, created %v, modified %v", row, row.Created, row.Modified)
		}
	})
}

// A query that must find a record answers 404 when it does not, so a URL
// naming a missing record is a missing page, not a server error.
func TestFirstOrFail(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		articles := orm.NewTable[ormtest.Article](orm.TableConfig{Alias: "Articles", Connection: name})
		ctx := context.Background()
		a, err := articles.Find().Where(map[string]any{"id": 2}).FirstOrFail(ctx)
		if err != nil || a.Title != "Second" {
			t.Fatalf("found %+v, %v", a, err)
		}
		_, err = articles.Find().Where(map[string]any{"id": 99}).FirstOrFail(ctx)
		nf, ok := errors.AsType[*datasource.RecordNotFoundError](err)
		if !ok || nf.StatusCode() != 404 || err.Error() != "record not found in table `articles`" {
			t.Errorf("err = %v", err)
		}
	})
}

// Behaviors run before the table's own callbacks, as CakePHP's Table
// subscribes to its events after initialize() added the behaviors, so a
// callback sees the Timestamp behavior's modified; an error stops the save.
func TestOnBeforeSave(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		ctx := context.Background()
		if _, err := conn.Execute(ctx, "CREATE TABLE stamped (id "+pk+", name VARCHAR(50), created TIMESTAMP NULL, modified TIMESTAMP NULL)"); err != nil {
			t.Fatal(err)
		}
		table := orm.NewTable[Stamped](orm.TableConfig{Alias: "Stamped", Connection: name})
		var order []string
		table.AddBehavior("Timestamp", &orm.TimestampBehavior{Now: func() time.Time { order = append(order, "behavior"); return fixedTS }})
		stop := errors.New("stop")
		table.OnBeforeSave(func(_ context.Context, _ *event.Event, e *Stamped, isNew bool) error {
			order = append(order, "table")
			if !isNew {
				t.Error("isNew should be true for an insert")
			}
			if e.Modified == nil || !e.Modified.Equal(fixedTS) {
				t.Errorf("the callback should see modified set, got %v", e.Modified)
			}
			if e.Name == "refused" {
				return stop
			}
			e.Name += "!"
			return nil
		})
		e := &Stamped{Name: "hello"}
		if saved, err := table.Save(ctx, e); err != nil || !saved || e.Name != "hello!" {
			t.Fatal(saved, err, e.Name)
		}
		if len(order) != 2 || order[0] != "behavior" || order[1] != "table" {
			t.Errorf("order = %v", order)
		}
		saved, err := table.Save(ctx, &Stamped{Name: "refused"})
		if saved || !errors.Is(err, stop) {
			t.Errorf("saved %v, err %v", saved, err)
		}
		if n, _ := table.Find().All(ctx); len(n) != 1 {
			t.Errorf("rows = %d, want 1", len(n))
		}
	})
}
