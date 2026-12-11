package savetest

import (
	"context"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/event"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// Ports: ORM/MarshallerTest::testOneAccessibleProperties
// Mass assignment: a form cannot set fields the entity did not open, such
// as the owner of a row.
func TestNewEntityAccessibleFields(t *testing.T) {
	articles := orm.NewTable[ormtest.ProtectedArticle](orm.TableConfig{Alias: "Articles"})
	a := ormtest.MustNewEntity(t, articles, map[string]any{"title": "My title", "body": "My content", "author_id": "1", "not_in_schema": true, "id": "5"})
	if a.Title != "My title" || a.Body != "My content" || a.AuthorID != 0 || a.ID != 0 {
		t.Errorf("entity = %+v", *a)
	}
	open := ormtest.MustNewEntity(t, orm.NewTable[ormtest.User](orm.TableConfig{Alias: "Users"}), map[string]any{"username": "u", "id": "7"})
	if open.Username != "u" || open.ID != 7 {
		t.Errorf("an entity without Accessible is open to every field: %+v", *open)
	}
}

// TrackedUser is User with dirty tracking.
type TrackedUser struct {
	orm.Entity
	ID       int
	Username string
}

// Ports: ORM/MarshallerTest::testOneEmptyStringPrimaryKey
// An empty form field is null for non-text columns, so an empty id keeps
// the entity new, and is not even dirty; hostile values never fail
// marshalling.
func TestNewEntityConversions(t *testing.T) {
	name := ormtest.SqliteSchema(t, "CREATE TABLE users (id INTEGER PRIMARY KEY, username VARCHAR(50), password VARCHAR(255), created TIMESTAMP, updated TIMESTAMP NULL)")
	users := orm.NewTable[ormtest.User](orm.TableConfig{Alias: "Users", Connection: name})
	u := ormtest.MustNewEntity(t, users, map[string]any{"id": "", "username": "superuser", "password": "root", "created": "2013-10-10 00:00:00"})
	if u.ID != 0 || u.Username != "superuser" || u.Created.Year() != 2013 {
		t.Errorf("entity = %+v", *u)
	}
	tracked := ormtest.MustNewEntity(t, orm.NewTable[TrackedUser](orm.TableConfig{Alias: "Users"}), map[string]any{"id": "", "username": "superuser"})
	if tracked.IsDirty("id") || !tracked.IsDirty("username") || tracked.ID != 0 {
		t.Errorf("an empty primary key should not be dirty: %+v", *tracked)
	}
	u = ormtest.MustNewEntity(t, users, map[string]any{"id": "abc", "username": []any{"x"}, "updated": map[string]any{"a": "b"}})
	if u.ID != 0 || u.Username != "" || u.Updated != nil {
		t.Errorf("unconvertible values should be zero: %+v", *u)
	}
}

// Ports: ORM/TableTest::testSaveNewEntity
// Saving a new entity inserts it and gives it its id, on every database.
func TestSaveNewEntity(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name := ormtest.Connect(t, kind, dsn)
		c, _ := datasource.Get(name)
		conn := c.(*database.Connection)
		pk := map[string]string{"sqlite": "INTEGER PRIMARY KEY AUTOINCREMENT", "mysql": "INTEGER AUTO_INCREMENT PRIMARY KEY", "postgres": "SERIAL PRIMARY KEY"}[kind]
		ctx := context.Background()
		if _, err := conn.Execute(ctx, "CREATE TABLE users (id "+pk+", username VARCHAR(50), password VARCHAR(255), created TIMESTAMP NULL, updated TIMESTAMP NULL)"); err != nil {
			t.Fatal(err)
		}
		users := orm.NewTable[ormtest.User](orm.TableConfig{Alias: "Users", Connection: name})
		created := time.Date(2013, 10, 10, 0, 0, 0, 0, time.UTC)
		for want := 1; want <= 2; want++ {
			u := &ormtest.User{Username: "superuser", Password: "root", Created: created}
			if saved, err := users.Save(ctx, u); err != nil || !saved {
				t.Fatal(saved, err)
			}
			if u.ID != want {
				t.Errorf("id = %d, want %d", u.ID, want)
			}
		}
		u := &ormtest.User{ID: 2, Username: "baggins", Password: "root", Created: created}
		if saved, err := users.Save(ctx, u); err != nil || !saved {
			t.Fatal(saved, err)
		}
		rows, err := users.Find().All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 2 || rows[0].Username != "superuser" || !rows[0].Created.Equal(created) || rows[0].Updated != nil {
			t.Errorf("rows = %+v", rows)
		}
		if rows[1].Username != "baggins" {
			t.Errorf("update by primary key: %+v", rows[1])
		}
	})
}

// Note tracks its dirty fields; published has a column default.
type Note struct {
	orm.Entity
	ID        int
	Title     string
	Body      string
	Published bool
}

// notesTable creates a notes table whose published column defaults to
// true, and returns its Table and connection.
func notesTable(t *testing.T, kind, dsn string) (*orm.Table[Note], *database.Connection) {
	t.Helper()
	name := ormtest.CreateTable(t, kind, dsn, "title VARCHAR(50), body VARCHAR(50), published BOOLEAN DEFAULT TRUE", "notes")
	c, _ := datasource.Get(name)
	return orm.NewTable[Note](orm.TableConfig{Alias: "Notes", Connection: name}), c.(*database.Connection)
}

// Ports: ORM/TableTest::testSaveNewEmptyEntity
// An insert writes only what was set, so the database's column defaults
// apply to the rest; an entity with nothing set inserts nothing.
func TestSaveInsertsOnlyDirtyColumns(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		notes, _ := notesTable(t, kind, dsn)
		p := ormtest.MustNewEntity(t, notes, map[string]any{"title": "First"})
		if saved, err := notes.Save(ctx, p); err != nil || !saved {
			t.Fatal(saved, err)
		}
		got, err := notes.Find().Where(map[string]any{"id": p.ID}).FirstOrFail(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Published || got.Title != "First" {
			t.Errorf("the column default should apply to a field never set: %+v", *got)
		}
		off := ormtest.MustNewEntity(t, notes, map[string]any{"title": "Draft", "published": "0"})
		if saved, err := notes.Save(ctx, off); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if got, _ := notes.Find().Where(map[string]any{"id": off.ID}).FirstOrFail(ctx); got.Published {
			t.Error("a field set to false must be written, not left to the default")
		}
		empty := &Note{}
		if saved, err := notes.Save(ctx, empty); err != nil || saved || empty.ID != 0 {
			t.Errorf("an empty new entity: saved %v, err %v, id %d", saved, err, empty.ID)
		}
	})
}

// Ports: ORM/TableTest::testUpdateNoChange, ORM/TableTest::testUpdateDirtyNoActualChanges, ORM/TableTest::testSaveUpdateAuto
// An update sets only the changed columns, so two requests that edit
// different fields of one row both keep their change; a save with no
// change runs no query and no callback. A row built in code with its key
// updates the fields it sets.
func TestSaveUpdatesOnlyDirtyColumns(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		notes, _ := notesTable(t, kind, dsn)
		before := 0
		notes.OnBeforeSave(func(context.Context, *event.Event, *Note, bool) error { before++; return nil })
		if saved, err := notes.Save(ctx, &Note{Title: "Old title", Body: "Old body"}); err != nil || !saved {
			t.Fatal(saved, err)
		}
		find := func() *Note {
			p, err := notes.Find().FirstOrFail(ctx)
			if err != nil {
				t.Fatal(err)
			}
			return p
		}
		a, b := find(), find()
		ormtest.MustPatchEntity(t, notes, a, map[string]any{"title": "New title"})
		ormtest.MustPatchEntity(t, notes, b, map[string]any{"body": "New body"})
		for _, p := range []*Note{a, b} {
			if saved, err := notes.Save(ctx, p); err != nil || !saved {
				t.Fatal(saved, err)
			}
		}
		if got := find(); got.Title != "New title" || got.Body != "New body" {
			t.Errorf("lost update: %+v", *got)
		}

		before = 0
		c := find()
		ormtest.MustPatchEntity(t, notes, c, map[string]any{"title": c.Title, "body": c.Body})
		if saved, err := notes.Save(ctx, c); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if before != 0 {
			t.Errorf("a save with nothing changed ran beforeSave %d times", before)
		}

		hand := &Note{ID: c.ID, Title: "By hand"}
		if saved, err := notes.Save(ctx, hand); err != nil || !saved {
			t.Fatal(saved, err)
		}
		if got := find(); got.Title != "By hand" || got.Body != "New body" || !got.Published {
			t.Errorf("an entity built with its key: %+v", *got)
		}
		if saved, err := notes.Save(ctx, &Note{ID: c.ID}); err != nil || !saved || before != 1 {
			t.Errorf("a key alone: saved %v, err %v, beforeSave %d", saved, err, before)
		}
	})
}

// Flags has a boolean, integers of two widths and optional ones.
type Flags struct {
	ID      int
	Active  bool
	Count   int
	Small   int8
	Maybe   *bool
	Counted *int
}

// Ports: Database/Type/BoolTypeTest::testMarshal
// Checkboxes and APIs send on/off, yes/no, true/false and 1/0; each must
// mean what it says, and anything else is null (the zero value), never
// true.
func TestNewEntityMarshalsBooleans(t *testing.T) {
	flags := orm.NewTable[Flags](orm.TableConfig{Alias: "Flags"})
	cases := []struct {
		in   any
		want *bool
	}{
		{nil, nil}, {true, ormtest.Ptr(true)}, {int64(1), ormtest.Ptr(true)}, {"1", ormtest.Ptr(true)}, {"true", ormtest.Ptr(true)}, {"on", ormtest.Ptr(true)},
		{"YES", ormtest.Ptr(true)}, {" On ", ormtest.Ptr(true)}, {float64(1), ormtest.Ptr(true)},
		{false, ormtest.Ptr(false)}, {"false", ormtest.Ptr(false)}, {"0", ormtest.Ptr(false)}, {int64(0), ormtest.Ptr(false)}, {"off", ormtest.Ptr(false)}, {"no", ormtest.Ptr(false)},
		{"", nil}, {"not empty", nil}, {[]any{"2", "3"}, nil}, {int64(2), nil}, {float64(1.5), nil},
	}
	for _, c := range cases {
		f := ormtest.MustNewEntity(t, flags, map[string]any{"active": c.in, "maybe": c.in})
		if (c.want == nil) != (f.Maybe == nil) || (c.want != nil && *c.want != *f.Maybe) {
			t.Errorf("%#v: maybe = %v, want %v", c.in, ormtest.Deref(f.Maybe), ormtest.Deref(c.want))
		}
		if want := c.want != nil && *c.want; f.Active != want {
			t.Errorf("%#v: active = %v, want %v", c.in, f.Active, want)
		}
	}
}

// Ports: Database/Type/IntegerTypeTest::testMarshal
// Integers from forms and JSON are truncated as PHP's (int) does
// ("1.25" is 1), and text that is not a number is null, not an error.
func TestNewEntityMarshalsIntegers(t *testing.T) {
	flags := orm.NewTable[Flags](orm.TableConfig{Alias: "Flags"})
	cases := []struct {
		in   any
		want *int
	}{
		{"some data", nil}, {"", nil}, {"0", ormtest.Ptr(0)}, {"105", ormtest.Ptr(105)}, {int64(105), ormtest.Ptr(105)}, {"-105", ormtest.Ptr(-105)},
		{int64(-105), ormtest.Ptr(-105)}, {"1.25", ormtest.Ptr(1)}, {"2 monkeys", nil}, {[]any{"3", "4"}, nil}, {"+0123.45e2", ormtest.Ptr(12345)},
		{float64(1.5), ormtest.Ptr(1)}, {float64(-2.9), ormtest.Ptr(-2)}, {" 7 ", ormtest.Ptr(7)}, {".5", ormtest.Ptr(0)}, {true, nil}, {"0x1A", nil}, {"1e400", nil},
	}
	for _, c := range cases {
		f := ormtest.MustNewEntity(t, flags, map[string]any{"count": c.in, "counted": c.in})
		if (c.want == nil) != (f.Counted == nil) || (c.want != nil && *c.want != *f.Counted) {
			t.Errorf("%#v: counted = %v, want %v", c.in, ormtest.Deref(f.Counted), ormtest.Deref(c.want))
		}
		if want := 0; c.want != nil && *c.want != f.Count || c.want == nil && f.Count != want {
			t.Errorf("%#v: count = %d", c.in, f.Count)
		}
	}
	if f := ormtest.MustNewEntity(t, flags, map[string]any{"small": "300"}); f.Small != 0 {
		t.Errorf("a value outside int8 should be zero, got %d", f.Small)
	}
}
