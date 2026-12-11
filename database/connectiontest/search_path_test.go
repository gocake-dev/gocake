package connectiontest

import (
	"context"
	"net/url"
	"testing"

	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// The PostgreSQL schema setting is one schema name, as CakePHP passes it to
// SET search_path as a string: a name with a dot or capitals is found as
// it is, not split into a schema and a table.
func TestPostgresSchemaIsOneName(t *testing.T) {
	ctx := context.Background()
	dsn := testdb.New(t, "postgres")
	admin := dbtest.Open(t, dsn)
	if _, err := admin.Execute(ctx, `CREATE SCHEMA "My.Schema"`); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Execute(ctx, `CREATE TABLE "My.Schema".things (id INTEGER)`); err != nil {
		t.Fatal(err)
	}
	c := dbtest.Open(t, dsn+"?schema="+url.QueryEscape("My.Schema"))
	rows, err := c.Query(ctx, "SELECT current_schema(), (SELECT COUNT(*) FROM things)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var schema string
	var n int
	if !rows.Next() {
		t.Fatalf("no row: %v", rows.Err())
	}
	if err := rows.Scan(&schema, &n); err != nil {
		t.Fatal(err)
	}
	if schema != "My.Schema" || n != 0 {
		t.Errorf("current_schema() = %q, things has %d rows; want My.Schema, 0", schema, n)
	}
}
