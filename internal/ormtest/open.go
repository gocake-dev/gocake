package ormtest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

// OpenDB registers a fresh database connection of kind under a unique name,
// runs stmts on it, and returns both the connection and its datasource name.
func OpenDB(t *testing.T, kind, dsn string, stmts ...string) (*database.Connection, string) {
	t.Helper()
	name := fmt.Sprintf("orm_%s_%s", strings.ReplaceAll(t.Name(), "/", "_"), kind)
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	ctx := context.Background()
	for _, stmt := range stmts {
		if _, err := conn.Execute(ctx, stmt); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	return conn, name
}
