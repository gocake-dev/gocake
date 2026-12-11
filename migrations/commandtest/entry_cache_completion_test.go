package commandtest

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/cache"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

type testApp struct {
	commands *console.CommandCollection
}

func (a *testApp) Bootstrap(context.Context) error { return nil }
func (a *testApp) Console(c *console.CommandCollection) *console.CommandCollection {
	for _, k := range a.commands.Keys() {
		cmd, _ := a.commands.Get(k)
		c.Add(k, cmd)
	}
	return c
}

// Ports: Migrations/Command/EntryCommandTest::testExecuteHelp, Migrations/Command/EntryCommandTest::testExecuteMissingCommand, Migrations/MigrationsPluginTest::testConsoleBuiltinBackendUsesCorrectRollbackCommand
func TestEntryCommandAndPluginRegistration(t *testing.T) {
	src := makeTestSource()
	seeds := migrations.NewSeedSource()
	cc := console.NewCommandCollection()
	migrations.RegisterCommands(cc, src, seeds)

	if rb, err := cc.Get("migrations rollback"); err != nil {
		t.Fatalf("migrations rollback not registered: %v", err)
	} else if _, isBuiltin := rb.(*migrations.RollbackCommand); !isBuiltin {
		t.Fatalf("rollback command = %T, want *migrations.RollbackCommand", rb)
	}

	runner := console.NewCommandRunner(&testApp{commands: cc}, "cake")

	// Help output.
	io, out, _ := newTestIO()
	code, err := runner.Run(context.Background(), []string{"cake", "migrations", "--help"}, io)
	if err != nil || code != console.CodeSuccess || !strings.Contains(out.String(), "Using builtin backend.") || !strings.Contains(out.String(), "migrations migrate") {
		t.Fatalf("migrations --help: code=%d err=%v out=%q", code, err, out.String())
	}

	// Missing subcommand.
	io2, _, errBuf := newTestIO()
	code, err = runner.Run(context.Background(), []string{"cake", "migrations"}, io2)
	if err != nil || code != console.CodeError || !strings.Contains(errBuf.String(), "No command provided") {
		t.Fatalf("migrations no subcommand: code=%d err=%v stderr=%q", code, err, errBuf.String())
	}

	// Unknown subcommand.
	io3, _, errBuf3 := newTestIO()
	code, err = runner.Run(context.Background(), []string{"cake", "migrations", "doesnotexist"}, io3)
	if err != nil || code != console.CodeError || !strings.Contains(errBuf3.String(), "doesnotexist") {
		t.Fatalf("migrations unknown: code=%d err=%v stderr=%q", code, err, errBuf3.String())
	}
}

// Ports: Migrations/Command/CompletionTest::testMigrationsSubcommands, Migrations/Command/CompletionTest::testMigrationsOptionsMigrate, Migrations/Command/CompletionTest::testMigrationsOptionsRollback, Migrations/Command/CompletionTest::testMigrationsOptionsStatus, Migrations/Command/CompletionTest::testMigrationsOptionsMarkMigrated
func TestMigrationsShellCompletion(t *testing.T) {
	src := makeTestSource()
	cc := console.NewCommandCollection()
	cc.Add("completion", &command.CompletionCommand{})
	migrations.RegisterCommands(cc, src, migrations.NewSeedSource())
	runner := console.NewCommandRunner(&testApp{commands: cc}, "cake")

	execComp := func(argv ...string) string {
		t.Helper()
		io, out, _ := newTestIO()
		code, err := runner.Run(context.Background(), append([]string{"cake", "completion"}, argv...), io)
		if err != nil || code != console.CodeSuccess {
			t.Fatalf("completion %v: code=%d err=%v", argv, code, err)
		}
		return out.String()
	}

	subs := execComp("subcommands", "migrations")
	for _, want := range []string{"migrate", "rollback", "status", "mark_migrated", "seed", "dump"} {
		if !strings.Contains(subs, want) {
			t.Fatalf("subcommands missing %q in %q", want, subs)
		}
	}

	migOpts := execComp("options", "migrations", "migrate")
	for _, want := range []string{"--connection", "--target", "--date", "--count", "--fake", "--dry-run", "--no-lock", "--plugin", "--source"} {
		if !strings.Contains(migOpts, want) {
			t.Fatalf("migrate options missing %q in %q", want, migOpts)
		}
	}

	rbOpts := execComp("options", "migrations", "rollback")
	for _, want := range []string{"--connection", "--target", "--date", "--count", "--fake", "--force", "--dry-run", "--no-lock"} {
		if !strings.Contains(rbOpts, want) {
			t.Fatalf("rollback options missing %q in %q", want, rbOpts)
		}
	}

	stOpts := execComp("options", "migrations", "status")
	for _, want := range []string{"--connection", "--format", "--cleanup", "--plugin", "--source"} {
		if !strings.Contains(stOpts, want) {
			t.Fatalf("status options missing %q in %q", want, stOpts)
		}
	}

	mmOpts := execComp("options", "migrations", "mark_migrated")
	for _, want := range []string{"--connection", "--target", "--only", "--exclude", "--plugin", "--source"} {
		if !strings.Contains(mmOpts, want) {
			t.Fatalf("mark_migrated options missing %q in %q", want, mmOpts)
		}
	}
}

// Ports: Migrations/Command/Phinx/CacheClearTest::testExecute, Migrations/Command/Phinx/CacheBuildTest::testExecute
func TestCacheBuildAndClearCommands(t *testing.T) {
	ctx := context.Background()
	if err := cache.SetConfig("_cake_model_", cache.NewArrayEngine(0)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cache.Drop("_cake_model_") })

	cfg, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	cfg["cacheMetadata"] = true
	datasource.Drop("cached_db")
	if err := datasource.SetConfig("cached_db", cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop("cached_db") })

	if _, err := migrations.NewMigrations(migrations.Options{"connection": "cached_db"}, makeTestSource(), nil).Migrate(ctx, nil); err != nil {
		t.Fatal(err)
	}

	buildCmd := migrations.NewCacheBuildCommand()
	code, out, errOut := runCmd(t, buildCmd, "-c", "cached_db")
	if code != console.CodeSuccess || !strings.Contains(out, "Building metadata cache for articles") || !strings.Contains(out, "Cache build complete") {
		t.Fatalf("cache build: code=%d out=%q err=%q", code, out, errOut)
	}

	// Verify cache entry exists.
	conn, _ := datasource.Get("cached_db")
	desc, err := schema.CollectionFor(conn.(*database.Connection))
	if err != nil {
		t.Fatal(err)
	}
	cc := desc.(*schema.CachedCollection)
	if _, ok, _ := cc.Cacher().Get(ctx, cc.CacheKey("articles")); !ok {
		t.Fatal("expected articles metadata in cache after build")
	}

	clearCmd := migrations.NewCacheClearCommand()
	code, out, errOut = runCmd(t, clearCmd, "-c", "cached_db")
	if code != console.CodeSuccess || !strings.Contains(out, "Clearing metadata cache for articles") || !strings.Contains(out, "Cache clear complete") {
		t.Fatalf("cache clear: code=%d out=%q err=%q", code, out, errOut)
	}
	if _, ok, _ := cc.Cacher().Get(ctx, cc.CacheKey("articles")); ok {
		t.Fatal("expected articles metadata cleared from cache")
	}
}
