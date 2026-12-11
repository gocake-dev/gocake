package commandtest

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Command/DumpCommandTest::testExecuteSuccess, Migrations/Command/DumpCommandTest::testExecuteIncorrectConnection, Migrations/Command/DumpCommandTest::testExecuteNoMigrationsDirectory, Migrations/Command/DumpCommandTest::testExecutePlugin, Migrations/Command/DumpCommandTest::testExecuteIncorrectPlugin, Migrations/Command/Phinx/DumpTest::testExecuteTables
func TestDumpCommandExecution(t *testing.T) {
	ctx := context.Background()
	registerConn(t, "dump_db")
	src := makeTestSource()
	if _, err := migrations.NewMigrations(migrations.Options{"connection": "dump_db"}, src, nil).Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}

	baseDir := t.TempDir()
	migDir := filepath.Join(baseDir, "Migrations")
	pluginRoot := t.TempDir()
	pluginMigDir := filepath.Join(pluginRoot, "config", "Migrations")

	cmd := migrations.NewDumpCommand().SetBaseDir(baseDir).SetPluginDir("Blog", pluginRoot)

	// Missing migrations dir skips dump cleanly.
	code, out, _ := runCmd(t, cmd, "-c", "dump_db", "-v")
	if code != console.CodeSuccess || !strings.Contains(out, "skipping dump") {
		t.Fatalf("missing dir: code=%d out=%q", code, out)
	}

	// Create dir and dump successfully.
	if err := os.MkdirAll(migDir, 0o755); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCmd(t, cmd, "-c", "dump_db", "-v")
	if code != console.CodeSuccess {
		t.Fatalf("dump success: code=%d out=%q err=%q", code, out, errOut)
	}
	lockPath := filepath.Join(migDir, "schema-dump-dump_db.lock")
	dump, err := migrations.LoadSchemaDump(lockPath)
	if err != nil {
		t.Fatalf("LoadSchemaDump: %v", err)
	}
	if _, ok := dump["articles"]; !ok {
		t.Fatalf("articles missing from dump: %+v", dump)
	}
	if _, ok := dump["stores"]; !ok {
		t.Fatalf("stores missing from dump: %+v", dump)
	}
	if _, hasLog := dump["phinxlog"]; hasLog {
		t.Fatal("phinxlog should be excluded from dump")
	}

	// Incorrect connection.
	code, _, errOut = runCmd(t, cmd, "-c", "no_such_conn")
	if code != console.CodeError || errOut == "" {
		t.Fatalf("bad conn: code=%d err=%q", code, errOut)
	}

	// Plugin dump success & invalid plugin.
	if err := os.MkdirAll(pluginMigDir, 0o755); err != nil {
		t.Fatal(err)
	}
	code, _, errOut = runCmd(t, cmd, "-c", "dump_db", "-p", "Blog")
	if code != console.CodeSuccess {
		t.Fatalf("plugin dump: code=%d err=%q", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(pluginMigDir, "schema-dump-dump_db.lock")); err != nil {
		t.Fatalf("plugin lock file missing: %v", err)
	}
	code, _, errOut = runCmd(t, cmd, "-c", "dump_db", "-p", "InvalidPlugin")
	if code != console.CodeError || !strings.Contains(errOut, "InvalidPlugin") {
		t.Fatalf("invalid plugin: code=%d err=%q", code, errOut)
	}
}
