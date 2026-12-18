package jobs_test

import (
	"context"
	"testing"

	"github.com/gocake-dev/gocake/authentication"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/internal/dbtest"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/jobs"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/realtime"
)

// An application registers the migrations of every package it uses in one
// source: their versions must not collide.
func TestPackageMigrationsShareOneSource(t *testing.T) {
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		ctx := context.Background()
		conn := dbtest.Open(t, dsn)

		// A database that created the cron locks table under the version the
		// migration had before: the renumbered migration must leave it alone.
		if err := jobs.EnsureSchema(ctx, conn); err != nil {
			t.Fatalf("EnsureSchema: %v", err)
		}
		adapter, err := migrations.NewAdapter(conn, migrations.DefaultSchemaTable)
		if err != nil {
			t.Fatal(err)
		}
		if err := adapter.Connect(ctx); err != nil {
			t.Fatal(err)
		}
		if err := adapter.DropTable(ctx, jobs.DefaultTable); err != nil {
			t.Fatalf("drop jobs table: %v", err)
		}

		src := realtime.RegisterMigrations(jobs.RegisterMigrations(authentication.RegisterTokenMigrations(migrations.NewSource())))
		out := consoletest.NewStubOutput()
		io := console.NewConsoleIo(out, out, consoletest.NewStubInput())
		if err := migrations.NewManager(adapter, src, io).Migrate(ctx, migrations.MigrateOptions{}); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		for _, tbl := range []string{jobs.DefaultTable, jobs.DefaultCronLocksTable, realtime.DefaultTable, authentication.DefaultTokenTable} {
			has, err := adapter.HasTable(ctx, tbl)
			if err != nil || !has {
				t.Fatalf("HasTable(%q) = %v, %v; want true", tbl, has, err)
			}
		}
	})
}
