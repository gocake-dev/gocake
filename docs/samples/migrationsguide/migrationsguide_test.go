package migrationsguide

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
)

func TestMigrationsGuideSamples(t *testing.T) {
	name := "migrationsguide_" + t.Name()
	cfg, err := datasource.ParseDSN("sqlite:///" + filepath.Join(t.TempDir(), "migr.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })

	raw, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := raw.(*database.Connection)
	adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
	if err != nil {
		t.Fatal(err)
	}
	src := migrations.NewSource()
	src.Add(20260101000001, &CreateNotes{})

	io := console.NewConsoleIo(consoletest.NewStubOutput(), consoletest.NewStubOutput(), nil)
	ctx := context.Background()
	if err := adapter.CreateSchemaTable(ctx); err != nil {
		t.Fatal(err)
	}
	mgr := migrations.NewManager(adapter, src, io)
	if err := mgr.Migrate(ctx, migrations.MigrateOptions{}); err != nil {
		t.Fatal(err)
	}

	tbl, err := DescribeNotes(ctx, conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tbl.Column("title"); err != nil {
		t.Fatalf("missing title column: %v", err)
	}
	if _, err := tbl.Column("body"); err != nil {
		t.Fatalf("missing body column: %v", err)
	}
}
