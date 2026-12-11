package tabletest

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// schemaConn connects to dsn and runs ddl on it, returning the
// connection's name and the connection.
func schemaConn(t *testing.T, kind, dsn string, ddl ...string) (string, *database.Connection) {
	t.Helper()
	name := ormtest.Connect(t, kind, dsn)
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	for _, stmt := range ddl {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name, conn
}

// Ports: ORM/TableTest::testSetSchema
// A table's schema is what the database describes, read once and kept,
// so the same object comes back on every call. An application may hand a
// table its schema instead: a described one, which the table keeps
// without reading the database (the table "stuff" does not exist), or
// one it builds itself, which also gives the table its columns.
func TestTableSetSchema(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name, conn := schemaConn(t, kind, dsn, "CREATE TABLE users (id INTEGER NOT NULL PRIMARY KEY, username VARCHAR(50))")
		collection, err := schema.NewCollection(conn)
		if err != nil {
			t.Fatal(err)
		}
		want, err := collection.Describe(ctx, "users")
		if err != nil {
			t.Fatal(err)
		}
		table := orm.NewTable[identityUser](orm.TableConfig{Table: "users", Connection: name})
		got, err := table.Schema(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Schema() = %+v, want %+v", got, want)
		}
		if again, err := table.Schema(ctx); err != nil || again != got {
			t.Errorf("Schema() again = %p, %v; want the kept %p", again, err, got)
		}

		stuff := orm.NewTable[identityUser](orm.TableConfig{Table: "stuff", Connection: name})
		if err := stuff.SetSchema(want); err != nil {
			t.Fatal(err)
		}
		if got, err := stuff.Schema(ctx); err != nil || got != want {
			t.Errorf("Schema() after SetSchema = %p, %v; want %p", got, err, want)
		}

		another := orm.NewTable[identityUser](orm.TableConfig{Table: "another", Connection: name})
		built := schema.NewTableSchema(another.TableName(), schema.Column{Name: "id", Type: schema.TypeInteger})
		if err := another.SetSchema(built); err != nil {
			t.Fatal(err)
		}
		if got, err := another.Schema(ctx); err != nil || !reflect.DeepEqual(got, schema.NewTableSchema("another", schema.Column{Name: "id", Type: schema.TypeInteger})) {
			t.Errorf("Schema() = %+v, %v; want another with id integer", got, err)
		}
		columns, err := another.Columns(ctx)
		if err != nil || len(columns) != 1 || columns[0].Name != "id" {
			t.Errorf("Columns() = %+v, %v; want id", columns, err)
		}
	})
}

// Ports: ORM/TableTest::testSetSchemaLongIdentifiers
// The ORM names every selected field Alias__column; on a driver that
// limits alias length (PostgreSQL's 63) a schema whose names exceed it
// would make queries that the database truncates or refuses, so setting
// it fails at once, naming the alias, the column and the room left.
// MySQL's 256 and SQLite's no limit take the schema.
func TestTableSetSchemaLongIdentifiers(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		name, conn := schemaConn(t, kind, dsn)
		long := schema.NewTableSchema("long_identifiers", schema.Column{Name: "this_is_invalid_because_it_is_very_very_very_long", Type: schema.TypeString})
		table := orm.NewTable[identityUser](orm.TableConfig{Table: "very_long_alias_name", Connection: name})
		err := table.SetSchema(long)
		limit := conn.Driver().MaxAliasLength()
		if limit == 0 || limit >= 72 {
			if err != nil {
				t.Fatalf("SetSchema: %v; want the schema taken (alias limit %d)", err, limit)
			}
			return
		}
		want := "ORM queries generate field aliases using the table name/alias and column name. " +
			"The table alias `very_long_alias_name` and column `this_is_invalid_because_it_is_very_very_very_long` create an alias longer than (61). " +
			"You must change the table schema in the database and shorten either the table or column " +
			"identifier so they fit within the database alias limits."
		var aliasErr *orm.AliasLengthError
		if !errors.As(err, &aliasErr) || err.Error() != want {
			t.Fatalf("SetSchema = %v; want %q", err, want)
		}
	})
}

// schemaNote is a row of notes, whose data column is plain text that the
// table types as json.
type schemaNote struct {
	ID   int
	Data map[string]any
}

// notesTable is an application's table that overrides a column type in
// its constructor, gocake's place for CakePHP's initialize.
type notesTable struct{ *orm.Table[schemaNote] }

func newNotesTable(t *testing.T, connection string) notesTable {
	t.Helper()
	table := notesTable{orm.NewTable[schemaNote](orm.TableConfig{Alias: "Notes", Connection: connection})}
	s, err := table.Schema(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetColumnType("data", "json"); err != nil {
		t.Fatal(err)
	}
	return table
}

// Ports: ORM/TableTest::testSchemaTypeOverrideInInitialize
// A column type changed on the table's schema while the table is set up
// stays changed, and is the type the table binds and hydrates with: a
// text column typed json stores a map as JSON text and reads it back as
// the map. CakePHP's case sets an unknown type name ("foobar"), which the
// schema keeps as it is.
func TestTableSchemaTypeOverride(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		name, conn := schemaConn(t, kind, dsn,
			"CREATE TABLE users (id INTEGER NOT NULL PRIMARY KEY, username VARCHAR(50))",
			"CREATE TABLE notes (id INTEGER NOT NULL PRIMARY KEY, data TEXT)")
		users := orm.NewTable[identityUser](orm.TableConfig{Alias: "Users", Table: "users", Connection: name})
		s, err := users.Schema(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SetColumnType("username", "foobar"); err != nil {
			t.Fatal(err)
		}
		if got, err := users.Schema(ctx); err != nil || got.ColumnType("username") != "foobar" {
			t.Errorf("username type = %q, %v; want foobar", got.ColumnType("username"), err)
		}

		notes := newNotesTable(t, name)
		data := map[string]any{"tags": []any{"a", "b"}, "n": "2"}
		if saved, err := notes.Save(ctx, &schemaNote{ID: 1, Data: data}); err != nil || !saved {
			t.Fatal(saved, err)
		}
		rows, err := conn.Query(ctx, "SELECT data FROM notes WHERE id = 1")
		if err != nil {
			t.Fatal(err)
		}
		all, err := rows.FetchAllNum()
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 1 || toString(all[0][0]) != `{"n":"2","tags":["a","b"]}` {
			t.Errorf("stored data = %v, want the JSON text", all)
		}
		got, err := notes.Get(ctx, 1)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got.Data, data) {
			t.Errorf("Data = %#v, want %#v", got.Data, data)
		}
	})
}

// toString reads a driver's text value.
func toString(v any) string {
	switch v := v.(type) {
	case []byte:
		return string(v)
	case string:
		return v
	}
	return ""
}
