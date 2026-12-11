package bake

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
)

// The package clause of a baked file comes from --package or from the last
// element of --path; either way a name Go cannot compile ("my-models", a
// keyword) is refused before anything is written, instead of producing a
// file that breaks the application's build.
func TestBakeRefusesAPackageThatIsNotAnIdentifier(t *testing.T) {
	name, _ := fixture(t)
	root := t.TempDir()
	for _, c := range []struct{ argv []string }{
		{[]string{"Users", "--connection", name, "--no-test", "--path", filepath.Join(root, "model"), "--package", "my-models"}},
		{[]string{"Users", "--connection", name, "--no-test", "--path", filepath.Join(root, "model"), "--package", "func"}},
		{[]string{"Users", "--connection", name, "--no-test", "--path", filepath.Join(root, "my-models")}},
	} {
		code, out, err := runBakeErr(t, c.argv...)
		if code == console.CodeSuccess || !errors.Is(err, ErrBake) || err == nil || !strings.Contains(err.Error(), "is not a Go package name") {
			t.Errorf("%v: exit %d, %v\n%s", c.argv, code, err, out)
		}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		files, _ := os.ReadDir(filepath.Join(root, e.Name()))
		if len(files) > 0 {
			t.Errorf("a refused bake wrote %s/%s", e.Name(), files[0].Name())
		}
	}
}

// bake test --all reports each class, but a test it could not write makes
// the command fail, so a script or CI job running it notices (Bake's
// _bakeAll returns success regardless; declared in specs/bake.md).
func TestBakeTestAllFailsWhenATestCannotBeBaked(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "command")
	for _, class := range []string{"Report", "Export"} {
		if code, out, err := runBakeClass(t, "command", class, "--path", dir, "--no-test"); err != nil || code != console.CodeSuccess {
			t.Fatalf("exit %d, %v\n%s", code, err, out)
		}
	}
	// A directory where the test file goes cannot be written over.
	if err := os.Mkdir(filepath.Join(dir, "report_command_test.go"), 0o750); err != nil {
		t.Fatal(err)
	}
	code, out, err := runBakeTest(t, "command", "--all", "--path", dir, "--force")
	if code == console.CodeSuccess || !errors.Is(err, ErrBake) {
		t.Fatalf("--all with a failure: exit %d, %v\n%s", code, err, out)
	}
	if !strings.Contains(err.Error(), "1 of 2 tests could not be baked: ReportCommand") {
		t.Errorf("error %q", err)
	}
	if !strings.Contains(out, "Done - ExportCommand") || !strings.Contains(out, "Failed - ReportCommand") {
		t.Errorf("--all did not report every class:\n%s", out)
	}
}

// IgnoredTables is a package variable an application may change; a pattern
// that does not compile is reported as an error rather than panicking the
// bake command.
func TestListUnskippedReportsAnInvalidIgnorePattern(t *testing.T) {
	saved := IgnoredTables
	t.Cleanup(func() { IgnoredTables = saved })
	IgnoredTables = []string{"/phinx(log/"}
	_, err := scanner(t).ListUnskipped(context.Background())
	if !errors.Is(err, ErrBake) || !strings.Contains(err.Error(), `"/phinx(log/"`) {
		t.Fatalf("err = %v", err)
	}
}

// The tables left out of the wiring are reported in the same order every
// run (by table name), so bake's output and its tests are reproducible.
func TestTablesWiringSkippedIsInAStableOrder(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{}
	var want []string
	for _, n := range []string{"A", "B", "C", "D", "E", "F", "G", "H"} {
		files[strings.ToLower(n)+"_table.go"] = fmt.Sprintf("package model\ntype %[1]sTable struct{}\nfunc New%[1]sTable() *%[1]sTable { return nil }\nfunc (t *%[1]sTable) Associate(m *Missing%[1]sTable) {}\n", n)
		want = append(want, fmt.Sprintf("%[1]sTable is not wired: its Associate takes *Missing%[1]sTable, which the package cannot make with NewMissing%[1]sTable(); bake the Missing%[1]s model too", n))
	}
	writeFiles(t, dir, files)
	for range 10 {
		w, err := TablesWiring(dir, "model")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(w.Skipped, want) {
			t.Fatalf("Skipped =\n%s\nwant\n%s", strings.Join(w.Skipped, "\n"), strings.Join(want, "\n"))
		}
	}
}
