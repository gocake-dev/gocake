package migrations_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

type appCreateItems struct{ migrations.BaseMigration }

func (m *appCreateItems) Change(ctx context.Context) error {
	return m.Table("app_items", nil).
		AddColumn("name", migrations.TypeString, migrations.Options{"limit": 100}).
		Create(ctx)
}

type pluginCreateNotes struct{ migrations.BaseMigration }

func (m *pluginCreateNotes) Change(ctx context.Context) error {
	return m.Table("crm_notes", nil).
		AddColumn("body", migrations.TypeText, nil).
		Create(ctx)
}

type notesMigrationsPlugin struct {
	*core.BasePlugin
	version int64
}

func (p *notesMigrationsPlugin) Migrations(src *migrations.Source) {
	src.Add(p.version, &pluginCreateNotes{})
}

func TestPluginMigrationsIsolatedVersionsAndSchemaTable(t *testing.T) {
	testdb.Run(t, func(t *testing.T, _, dsn string) {
		ctx := context.Background()
		const connName = "plugin_migrations_test"
		datasource.Drop(connName)
		if err := datasource.SetConfig(connName, map[string]any{"url": dsn}); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { datasource.Drop(connName) })

		plugins := core.NewPluginCollection(core.NewConfigure())
		enabled := &notesMigrationsPlugin{
			BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "CrmNotes"}),
			// Intentionally identical version to the app migration to prove zero collision.
			version: 20260101000000,
		}
		disabled := &notesMigrationsPlugin{
			BasePlugin: core.NewBasePlugin(core.PluginOptions{
				Name:  "DisabledPlugin",
				Hooks: map[core.Hook]bool{core.HookMigrations: false},
			}),
			version: 20260101000000,
		}
		if err := plugins.Add(enabled); err != nil {
			t.Fatal(err)
		}
		if err := plugins.Add(disabled); err != nil {
			t.Fatal(err)
		}

		src := migrations.NewSource().Add(20260101000000, &appCreateItems{})
		migrations.PluginMigrations(plugins, src)

		if _, ok := src.Plugin("CrmNotes"); !ok {
			t.Fatal("expected CrmNotes plugin source to be registered")
		}
		if _, ok := src.Plugin("DisabledPlugin"); ok {
			t.Fatal("disabled plugin migrations should not be registered")
		}

		fac := migrations.NewMigrations(migrations.Options{"connection": connName}, src, nil)
		ok, err := fac.MigrateAll(ctx, nil)
		if err != nil || !ok {
			t.Fatalf("MigrateAll: ok=%v err=%v", ok, err)
		}

		rawConn, err := datasource.Get(connName)
		if err != nil {
			t.Fatal(err)
		}
		dbConn := rawConn.(*database.Connection)
		adapter, err := migrations.NewAdapter(dbConn, migrations.DefaultSchemaTable)
		if err != nil {
			t.Fatal(err)
		}
		for _, tbl := range []string{"app_items", "crm_notes", "phinxlog", "crmnotes_phinxlog"} {
			has, err := adapter.HasTable(ctx, tbl)
			if err != nil || !has {
				t.Errorf("HasTable(%q) = %v, %v; want true", tbl, has, err)
			}
		}

		// Idempotent second run.
		if ok, err := fac.MigrateAll(ctx, nil); err != nil || !ok {
			t.Fatalf("second MigrateAll: ok=%v err=%v", ok, err)
		}
	})
}

func TestMigrateAndStatusCommandsAllFlag(t *testing.T) {
	ctx := context.Background()
	const connName = "plugin_cli_all_test"
	datasource.Drop(connName)
	if err := datasource.SetConfig(connName, map[string]any{"url": testdb.New(t, "sqlite")}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(connName) })

	plugins := core.NewPluginCollection(core.NewConfigure())
	if err := plugins.Add(&notesMigrationsPlugin{
		BasePlugin: core.NewBasePlugin(core.PluginOptions{Name: "CrmNotes"}),
		version:    20260101000000,
	}); err != nil {
		t.Fatal(err)
	}
	src := migrations.NewSource().Add(20260101000000, &appCreateItems{})
	migrations.PluginMigrations(plugins, src)

	runCmd := func(cmd console.Command, argv ...string) (int, string, string) {
		out := consoletest.NewStubOutput()
		errOut := consoletest.NewStubOutput()
		io := console.NewConsoleIo(out, errOut, consoletest.NewStubInput())
		code, err := console.RunCommand(ctx, cmd, argv, io)
		if err != nil {
			t.Fatalf("RunCommand(%v): %v", argv, err)
		}
		return code, out.Output(), errOut.Output()
	}

	// Conflicting --all and --plugin is rejected.
	if code, _, errOut := runCmd(migrations.NewMigrateCommand(src), "--connection", connName, "--all", "--plugin", "CrmNotes", "--no-lock"); code == console.CodeSuccess {
		t.Fatalf("expected error for --all + --plugin, got code=%d err=%q", code, errOut)
	}

	// migrate --all --no-lock applies both app and plugin migrations.
	code, _, errOut := runCmd(migrations.NewMigrateCommand(src), "--connection", connName, "--all", "--no-lock")
	if code != console.CodeSuccess {
		t.Fatalf("migrate --all failed: code=%d err=%s", code, errOut)
	}

	// status --all --format json reports both app ("") and plugin ("CrmNotes") entries as up.
	code, jsonOut, errOut := runCmd(migrations.NewStatusCommand(src), "--connection", connName, "--all", "--format", "json")
	if code != console.CodeSuccess {
		t.Fatalf("status --all json failed: code=%d err=%s", code, errOut)
	}
	var entries []struct {
		Plugin string `json:"plugin"`
		Status string `json:"status"`
		ID     int64  `json:"id"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(jsonOut)), &entries); err != nil {
		t.Fatalf("unmarshal status --all json (%q): %v", jsonOut, err)
	}
	if len(entries) != 2 {
		t.Fatalf("status --all entries = %+v, want 2", entries)
	}
	if entries[0].Plugin != "" || entries[0].Status != "up" || entries[1].Plugin != "CrmNotes" || entries[1].Status != "up" {
		t.Errorf("unexpected status --all entries: %+v", entries)
	}
}
