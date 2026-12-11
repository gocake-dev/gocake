package dbtypes

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
)

// TestSaveLinks runs the page's SQLite JSON sample: with the option on, a
// JSON column round-trips a map through an entity field.
func TestSaveLinks(t *testing.T) {
	ctx := context.Background()
	t.Cleanup(func() { _ = core.AppConfig().Delete("ORM.mapJsonTypeForSqlite") })
	if err := UseJSONColumnsOnSqlite(); err != nil {
		t.Fatal(err)
	}
	config, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig("dbtypes_profiles", config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop("dbtypes_profiles") })
	c, err := datasource.Get("dbtypes_profiles")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.(*database.Connection).Execute(ctx, "CREATE TABLE profiles (id INTEGER PRIMARY KEY, links JSON)"); err != nil {
		t.Fatal(err)
	}
	profiles := orm.NewTable[Profile](orm.TableConfig{Alias: "Profiles", Connection: "dbtypes_profiles"})
	links := map[string]string{"site": "https://example.com", "feed": "https://example.com/feed"}
	got, err := SaveLinks(ctx, profiles, links)
	if err != nil || !maps.Equal(got, links) {
		t.Errorf("SaveLinks = %v, %v; want %v", got, err, links)
	}
}

// TestPreferencesTable runs the page's type override: a TEXT column typed
// json by the table stores a map as JSON text and reads it back, on the
// three databases.
func TestPreferencesTable(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		config, err := datasource.ParseDSN(dsn)
		if err != nil {
			t.Fatal(err)
		}
		name := "dbtypes_preferences_" + kind
		if err := datasource.SetConfig(name, config); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(name) })
		c, err := datasource.Get(name)
		if err != nil {
			t.Fatal(err)
		}
		conn := c.(*database.Connection)
		if _, err := conn.Execute(ctx, "CREATE TABLE preferences (id INTEGER NOT NULL PRIMARY KEY, "+conn.QuoteIdentifier("values")+" TEXT)"); err != nil {
			t.Fatal(err)
		}
		preferences, err := NewPreferencesTable(ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		values := map[string]any{"theme": "dark", "langs": []any{"en", "ro"}}
		if saved, err := preferences.Save(ctx, &Preference{ID: 1, Values: values}); err != nil || !saved {
			t.Fatal(saved, err)
		}
		stmt, err := conn.Query(ctx, "SELECT "+conn.QuoteIdentifier("values")+" FROM preferences")
		if err != nil {
			t.Fatal(err)
		}
		text, _, err := stmt.FetchColumn(0)
		if err != nil {
			t.Fatal(err)
		}
		if s := fmt.Sprintf("%s", text); s != `{"langs":["en","ro"],"theme":"dark"}` {
			t.Errorf("stored %s, want the JSON text", s)
		}
		got, err := preferences.Get(ctx, 1)
		if err != nil || !reflect.DeepEqual(got.Values, values) {
			t.Errorf("Get = %+v, %v; want %v", got, err, values)
		}
	})
}
