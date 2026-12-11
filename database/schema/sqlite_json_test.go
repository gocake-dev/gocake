package schema

import (
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
)

// SQLite has no JSON type, so a JSON or JSON_TEXT column describes as
// text until the application sets ORM.mapJsonTypeForSqlite; then it
// describes as json, which the ORM encodes and decodes. JSONB never
// maps (SQLite's binary JSON is not text the json type can read).
func TestSqliteMapJSONTypeOption(t *testing.T) {
	conn, err := database.Open("offline_sqlite_json", "sqlite://"+t.TempDir()+"/offline.db")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	d, err := NewSqliteDialect(conn)
	if err != nil {
		t.Fatal(err)
	}
	describe := func(declared string) string {
		t.Helper()
		c, err := d.convertColumn(declared)
		if err != nil {
			t.Fatal(err)
		}
		return c.Type
	}
	t.Cleanup(func() { _ = core.AppConfig().Delete("ORM.mapJsonTypeForSqlite") })
	for _, setting := range []any{nil, false, "true"} {
		if err := core.AppConfig().Write("ORM.mapJsonTypeForSqlite", setting); err != nil {
			t.Fatal(err)
		}
		if got := describe("JSON_TEXT"); got != TypeText {
			t.Errorf("with the option %#v, JSON_TEXT describes as %q, want text", setting, got)
		}
	}
	if err := core.AppConfig().Write("ORM.mapJsonTypeForSqlite", true); err != nil {
		t.Fatal(err)
	}
	for declared, want := range map[string]string{"JSON_TEXT": TypeJSON, "json": TypeJSON, "JSONB": TypeText, "TEXT": TypeText} {
		if got := describe(declared); got != want {
			t.Errorf("%s describes as %q, want %q", declared, got, want)
		}
	}
}
