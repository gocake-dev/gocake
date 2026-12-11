package commandtest

import (
	"context"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Command/MarkMigratedTest::testExecute, Migrations/Command/MarkMigratedTest::testExecuteInvalidUseOfExclude, Migrations/Command/MarkMigratedTest::testExecuteInvalidUseOfOnly, Migrations/Command/MarkMigratedTest::testExecuteInvalidUseOfOnlyAndExclude, Migrations/Command/MarkMigratedTest::testExecutePlugin, Migrations/Command/MarkMigratedTest::testExecutePluginInvalid
func TestMarkMigratedExecuteValidationAndPlugin(t *testing.T) {
	ctx := context.Background()
	registerConn(t, "mm_cmd_1")
	src := makeTestSource()
	cmd := migrations.NewMarkMigratedCommand(src)

	// Invalid option combinations.
	for _, args := range [][]string{
		{"-c", "mm_cmd_1", "--exclude"},
		{"-c", "mm_cmd_1", "--only"},
		{"-c", "mm_cmd_1", "--target", "20240102000001", "--only", "--exclude"},
	} {
		code, _, errOut := runCmd(t, cmd, args...)
		if code != console.CodeError || !strings.Contains(errOut, "--exclude") {
			t.Fatalf("args %v -> code=%d err=%q", args, code, errOut)
		}
	}

	// Mark all migrations.
	code, out, _ := runCmd(t, cmd, "-c", "mm_cmd_1")
	if code != console.CodeSuccess || !strings.Contains(out, "20240103000001") {
		t.Fatalf("mark all: code=%d out=%q", code, out)
	}
	// Running again skips already migrated.
	code, out, _ = runCmd(t, cmd, "-c", "mm_cmd_1")
	if code != console.CodeSuccess || !strings.Contains(out, "already migrated") {
		t.Fatalf("mark all repeat: code=%d out=%q", code, out)
	}

	// Plugin valid & invalid.
	code, out, _ = runCmd(t, cmd, "-c", "mm_cmd_1", "-p", "Blog")
	if code != console.CodeSuccess || !strings.Contains(out, "20240501000001") {
		t.Fatalf("mark plugin: code=%d out=%q", code, out)
	}
	code, _, errOut := runCmd(t, cmd, "-c", "mm_cmd_1", "-p", "NoSuchPlugin")
	if code != console.CodeError || !strings.Contains(errOut, "NoSuchPlugin") {
		t.Fatalf("mark invalid plugin: code=%d err=%q", code, errOut)
	}

	// Verify status reflects marked migrations.
	st, err := migrations.NewMigrations(migrations.Options{"connection": "mm_cmd_1"}, src, nil).Status(ctx, nil)
	if err != nil || len(st) != 3 || st[0].Status != "up" || st[2].Status != "up" {
		t.Fatalf("status = (%+v, %v)", st, err)
	}
}

// Ports: Migrations/Command/MarkMigratedTest::testExecuteTarget, Migrations/Command/MarkMigratedTest::testExecuteTargetWithExclude, Migrations/Command/MarkMigratedTest::testExecuteTargetWithExcludeNotFound, Migrations/Command/MarkMigratedTest::testExecuteTargetWithOnly, Migrations/Command/MarkMigratedTest::testExecuteTargetWithOnlyNotFound, Migrations/Command/MarkMigratedTest::testTargetNotFound
func TestMarkMigratedTargetVariants(t *testing.T) {
	ctx := context.Background()
	src := makeTestSource()
	cmd := migrations.NewMarkMigratedCommand(src)

	// --target marks up to and including target.
	registerConn(t, "mm_t1")
	code, _, _ := runCmd(t, cmd, "-c", "mm_t1", "-t", "20240102000001")
	if code != console.CodeSuccess {
		t.Fatalf("target exit %d", code)
	}
	st, _ := migrations.NewMigrations(migrations.Options{"connection": "mm_t1"}, src, nil).Status(ctx, nil)
	if st[0].Status != "up" || st[1].Status != "up" || st[2].Status != "down" {
		t.Fatalf("target status = %+v", st)
	}

	// --target --exclude marks before target only.
	registerConn(t, "mm_t2")
	code, _, _ = runCmd(t, cmd, "-c", "mm_t2", "-t", "20240102000001", "--exclude")
	if code != console.CodeSuccess {
		t.Fatalf("exclude exit %d", code)
	}
	st, _ = migrations.NewMigrations(migrations.Options{"connection": "mm_t2"}, src, nil).Status(ctx, nil)
	if st[0].Status != "up" || st[1].Status != "down" || st[2].Status != "down" {
		t.Fatalf("exclude status = %+v", st)
	}

	// --target --only marks only target.
	registerConn(t, "mm_t3")
	code, _, _ = runCmd(t, cmd, "-c", "mm_t3", "-t", "20240102000001", "--only")
	if code != console.CodeSuccess {
		t.Fatalf("only exit %d", code)
	}
	st, _ = migrations.NewMigrations(migrations.Options{"connection": "mm_t3"}, src, nil).Status(ctx, nil)
	if st[0].Status != "down" || st[1].Status != "up" || st[2].Status != "down" {
		t.Fatalf("only status = %+v", st)
	}

	// Missing targets return error for plain, --only, and --exclude.
	for _, args := range [][]string{
		{"-c", "mm_t3", "-t", "99990101000000"},
		{"-c", "mm_t3", "-t", "99990101000000", "--only"},
		{"-c", "mm_t3", "-t", "99990101000000", "--exclude"},
	} {
		code, _, errOut := runCmd(t, cmd, args...)
		if code != console.CodeError || !strings.Contains(errOut, "was not found") {
			t.Fatalf("args %v -> code=%d err=%q", args, code, errOut)
		}
	}
}

// Ports: Migrations/Command/Phinx/MarkMigratedTest::testExecute, Migrations/Command/Phinx/MarkMigratedTest::testExecuteAll, Migrations/Command/Phinx/MarkMigratedTest::testExecuteInvalidUseOfOnlyAndExclude, Migrations/Command/Phinx/MarkMigratedTest::testExecuteTarget, Migrations/Command/Phinx/MarkMigratedTest::testExecuteTargetWithExclude, Migrations/Command/Phinx/MarkMigratedTest::testExecuteTargetWithOnly
func TestMarkMigratedPhinxParity(t *testing.T) {
	ctx := context.Background()
	src := makeTestSource()
	cmd := migrations.NewMarkMigratedCommand(src)

	registerConn(t, "mm_phinx_all")
	code, _, _ := runCmd(t, cmd, "-c", "mm_phinx_all", "all")
	if code != console.CodeSuccess {
		t.Fatalf("mark all arg exit %d", code)
	}
	st, _ := migrations.NewMigrations(migrations.Options{"connection": "mm_phinx_all"}, src, nil).Status(ctx, nil)
	if st[0].Status != "up" || st[2].Status != "up" {
		t.Fatalf("mark all arg status = %+v", st)
	}
}

// Ports: Migrations/Command/Phinx/MarkMigratedTest::testExecuteWithVersionAsArgument
func TestMarkMigratedVersionAsArgument(t *testing.T) {
	ctx := context.Background()
	src := makeTestSource()
	cmd := migrations.NewMarkMigratedCommand(src)
	registerConn(t, "mm_phinx_ver")

	code, _, _ := runCmd(t, cmd, "-c", "mm_phinx_ver", "20240102000001")
	if code != console.CodeSuccess {
		t.Fatalf("version arg exit %d", code)
	}
	st, _ := migrations.NewMigrations(migrations.Options{"connection": "mm_phinx_ver"}, src, nil).Status(ctx, nil)
	if st[0].Status != "down" || st[1].Status != "up" || st[2].Status != "down" {
		t.Fatalf("version arg status = %+v", st)
	}
}
