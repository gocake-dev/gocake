package tabletest

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/ormtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// JSONDoc is a row of json_test, whose data column SQLite declares
// JSON_TEXT.
type JSONDoc struct {
	orm.Entity
	ID   int            `json:"id"`
	Data map[string]any `json:"data"`
}

// Ports: Database/Driver/SqliteTest::testJSON
// SQLite has no JSON type; with ORM.mapJsonTypeForSqlite on, a column
// declared JSON_TEXT describes as json, so a map saved through the ORM is
// stored as JSON text and read back as the same map. The case is
// SQLite-only in CakePHP too (the option means nothing to the other
// drivers), so it runs on SQLite alone.
func TestSqliteMapJSONType(t *testing.T) {
	if err := core.AppConfig().Write("ORM.mapJsonTypeForSqlite", true); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = core.AppConfig().Write("ORM.mapJsonTypeForSqlite", false) })
	ctx := context.Background()
	name := ormtest.Connect(t, "sqlite", testdb.New(t, "sqlite"))
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.(*database.Connection).Execute(ctx, "CREATE TABLE json_test (id INTEGER PRIMARY KEY, data JSON_TEXT)"); err != nil {
		t.Fatal(err)
	}
	table := orm.NewTable[JSONDoc](orm.TableConfig{Alias: "JsonTest", Table: "json_test", Connection: name})
	columns, err := table.Columns(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := columns[1]; got.Name != "data" || got.Type != "json" {
		t.Errorf("data column = %s %q, want data json", got.Name, got.Type)
	}

	data := map[string]any{"foo": "bar", "baz": 1, "qux": map[string]any{"0": "a", "1": "b", "c": true}}
	if saved, err := table.Save(ctx, &JSONDoc{Data: data}); err != nil || !saved {
		t.Fatal(saved, err)
	}
	got, err := table.Find().First(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"foo": "bar", "baz": int64(1), "qux": map[string]any{"0": "a", "1": "b", "c": true}}
	if !reflect.DeepEqual(got.Data, want) {
		t.Errorf("data = %#v, want %#v", got.Data, want)
	}
}

// JSONSettings is a row of json_settings: the same json column read into
// a typed map, a typed slice, an interface and the raw text.
type JSONSettings struct {
	orm.Entity
	ID    int            `json:"id"`
	Prefs map[string]int `json:"prefs"`
	Tags  []string       `json:"tags"`
	Meta  any            `json:"meta"`
	Raw   string         `json:"raw"`
}

// A json column is read as JsonType::toPHP reads it, into whatever Go
// value the field holds: a map[string]int, a []string, an any (integers
// as int64, as json_decode reads them), or the text itself for a string
// field; NULL leaves them empty. Without this a json column could be
// written through the ORM but never read back. MariaDB (the test MySQL
// server) stores JSON as LONGTEXT, which describes as text, as it does in
// CakePHP (specs/schema.md); there the columns are only checked to
// describe so.
func TestJSONColumnDecodesIntoFields(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		jsonType := map[string]string{"sqlite": "JSON_TEXT", "mysql": "JSON", "postgres": "JSON"}[kind]
		if kind == "sqlite" {
			if err := core.AppConfig().Write("ORM.mapJsonTypeForSqlite", true); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = core.AppConfig().Write("ORM.mapJsonTypeForSqlite", false) })
		}
		cols := "prefs " + jsonType + ", tags " + jsonType + ", meta " + jsonType + ", raw " + jsonType
		name := ormtest.CreateTable(t, kind, dsn, cols, "json_settings")
		table := orm.NewTable[JSONSettings](orm.TableConfig{Alias: "JsonSettings", Connection: name})
		columns, err := table.Columns(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if kind == "mysql" && columns[1].Type == "text" {
			for _, col := range columns[1:] {
				if col.Type != "text" {
					t.Errorf("MariaDB column %s describes as %q, want text", col.Name, col.Type)
				}
			}
			return
		}
		for _, col := range columns[1:] {
			if col.Type != "json" {
				t.Errorf("column %s describes as %q, want json", col.Name, col.Type)
			}
		}
		c, _ := datasource.Get(name)
		if _, err := c.(*database.Connection).Execute(ctx,
			`INSERT INTO json_settings (prefs, tags, meta, raw) VALUES ('{"width":3,"height":4}', '["a","b"]', '[1,{"x":null}]', '{"k":1}'), (NULL, NULL, NULL, NULL)`); err != nil {
			t.Fatal(err)
		}
		rows, err := table.Find().OrderBy("id").All(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := rows[0]
		if !reflect.DeepEqual(got.Prefs, map[string]int{"width": 3, "height": 4}) {
			t.Errorf("prefs = %#v", got.Prefs)
		}
		if !reflect.DeepEqual(got.Tags, []string{"a", "b"}) {
			t.Errorf("tags = %#v", got.Tags)
		}
		if want := []any{int64(1), map[string]any{"x": nil}}; !reflect.DeepEqual(got.Meta, want) {
			t.Errorf("meta = %#v, want %#v", got.Meta, want)
		}
		if got.Raw != `{"k":1}` && got.Raw != `{"k": 1}` {
			t.Errorf("raw = %q, want the JSON text", got.Raw)
		}
		if null := rows[1]; null.Prefs != nil || null.Tags != nil || null.Meta != nil || null.Raw != "" {
			t.Errorf("NULL row = %+v", null)
		}
	})
}
