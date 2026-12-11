package bake

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// runBakeErr runs `cake bake model <argv>` and returns the exit code, the
// output and the error the runner returns for the caller to report.
func runBakeErr(t *testing.T, argv ...string) (int, string, error) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(bakeApp{}, "cake").Run(context.Background(), append([]string{"cake", "bake", "model"}, argv...), io)
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n"), err
}

// runMigrationErr runs `cake bake migration <argv>` with the clock at at
// and returns the exit code, the output and the runner's error.
func runMigrationErr(at time.Time, argv ...string) (int, string, error) {
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(migrationApp{now: func() time.Time { return at }}, "cake").
		Run(context.Background(), append([]string{"cake", "bake", "migration"}, argv...), io)
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n"), err
}

// A file bake cannot write fails the command with the real cause. Before,
// bake printed "Permission denied" whatever the cause and exited 0, so a
// script that baked and then built carried on with the model missing.
func TestBakeModelFailsWhenAFileCannotBeWritten(t *testing.T) {
	name, _ := fixture(t)
	// A file where the output directory should be.
	dir := filepath.Join(t.TempDir(), "model")
	if err := os.WriteFile(dir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, err := runBakeErr(t, "Users", "--connection", name, "--path", dir, "--no-test")
	if code == console.CodeSuccess || !errors.Is(err, console.ErrConsole) || !errors.Is(err, syscall.ENOTDIR) {
		t.Fatalf("exit %d, error %v; want a failure caused by ENOTDIR\n%s", code, err, out)
	}
	if !strings.Contains(err.Error(), "could not write to `"+filepath.Join(dir, "users_table.go")+"`") {
		t.Errorf("error %q does not name the file", err)
	}

	// A read-only directory.
	if os.Geteuid() == 0 {
		return
	}
	ro := filepath.Join(t.TempDir(), "model")
	if err := os.Mkdir(ro, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(ro, 0o700) })
	code, out, err = runBakeErr(t, "Users", "--connection", name, "--path", ro, "--no-test")
	if code == console.CodeSuccess || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("read-only directory: exit %d, error %v\n%s", code, err, out)
	}
}

// bake model renders the table and the entity before writing either: a
// table whose entity cannot be generated (the column _2fa has the Go name
// 2fa, which is not an identifier) must not leave a table file that refers
// to an entity type nobody wrote, so the package would not compile.
func TestBakeModelWritesNothingWhenAFileCannotBeRendered(t *testing.T) {
	name, _ := fixture(t)
	if _, err := openConn(t, name).Execute(context.Background(), `CREATE TABLE secrets (id INTEGER PRIMARY KEY AUTOINCREMENT, _2fa VARCHAR(20))`); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "model")
	code, out, err := runBakeErr(t, "Secrets", "--connection", name, "--path", dir, "--no-test")
	if code == console.CodeSuccess || err == nil {
		t.Fatalf("exit %d, error %v; want a failure\n%s", code, err, out)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("bake wrote %v although the entity could not be generated", entries)
	}
}

// --force replaces a migration of the same name, but the old one goes only
// once the new one is written: a failed write keeps the old migration, and
// a failed delete is an error, since two migrations of one name would not
// compile together.
func TestBakeMigrationForceDeletesAfterWriting(t *testing.T) {
	t.Chdir(t.TempDir())
	if code, out := runBakeMigration(t, nil, "bake", "migration", "CreateUsers"); code != console.CodeSuccess {
		t.Fatalf("exit %d\n%s", code, out)
	}
	first, _ := bakedMigration(t, "create_users")
	code, out := runBakeMigrationAt(t, bakeClock.Add(time.Second), nil, "bake", "migration", "CreateUsers", "--force")
	if code != console.CodeSuccess {
		t.Fatalf("--force: exit %d\n%s", code, out)
	}
	second, _ := bakedMigration(t, "create_users")
	wrote, deleting := strings.Index(out, "Wrote</success> `"+second+"`"), strings.Index(out, "Deleting migration file `"+first+"`")
	if wrote < 0 || deleting < 0 || wrote > deleting {
		t.Errorf("the old migration was not deleted after the new one was written:\n%s", out)
	}

	// A migration that cannot be deleted (a non-empty directory with a
	// migration's name) fails the command; the new migration is written.
	stuck := filepath.Join("config", "migrations", "20200101000000_create_posts.go")
	if err := os.MkdirAll(filepath.Join(stuck, "keep"), 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, err := runMigrationErr(bakeClock.Add(time.Minute), "CreatePosts", "--force")
	if code == console.CodeSuccess || !errors.Is(err, ErrBake) || !strings.Contains(err.Error(), "an error occurred while deleting `"+stuck+"`") {
		t.Fatalf("failed delete: exit %d, error %v\n%s", code, err, out)
	}
	if _, err := os.Stat(filepath.Join("config", "migrations", "20260304050707_create_posts.go")); err != nil {
		t.Errorf("the new migration was not written: %v", err)
	}

	// A migration that cannot be written keeps the old one.
	if os.Geteuid() == 0 {
		return
	}
	if err := os.RemoveAll(stuck); err != nil {
		t.Fatal(err)
	}
	migrations := filepath.Join("config", "migrations")
	if err := os.Chmod(migrations, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(migrations, 0o700) })
	code, out, err = runMigrationErr(bakeClock.Add(time.Hour), "CreateUsers", "--force")
	if code == console.CodeSuccess || !errors.Is(err, fs.ErrPermission) {
		t.Fatalf("unwritable directory: exit %d, error %v\n%s", code, err, out)
	}
	if _, err := os.Stat(second); err != nil {
		t.Errorf("a failed write lost the old migration: %v", err)
	}
}
