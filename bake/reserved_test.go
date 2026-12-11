package bake

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// reservedColumnsTest runs in the baked module: the entity of a table
// whose columns are named like orm.Entity and its methods is still an
// ErrorHolder and a DirtyTracker, and each renamed field still maps to
// its column.
const reservedColumnsTest = `package model

import (
	"testing"

	"github.com/gocake-dev/gocake/orm"
)

var (
	_ orm.ErrorHolder  = (*Note)(nil)
	_ orm.DirtyTracker = (*Note)(nil)
)

func TestReservedColumns(t *testing.T) {
	n := &Note{EntityField: "e", AccessibleField: "a", ErrorsField: "x", DirtyField: true, Title: "t"}
	for column, want := range map[string]any{"entity": "e", "accessible": "a", "errors": "x", "dirty": true, "title": "t"} {
		if got, ok := orm.ColumnValue(n, column); !ok || got != want {
			t.Errorf("column %s = %v, %v; want %v", column, got, ok, want)
		}
	}
	if !n.Accessible()["errors"] || !n.Accessible()["entity"] {
		t.Errorf("accessible: %v", n.Accessible())
	}
}
`

// A column named entity, accessible, errors or dirty becomes an entity
// field that would collide with the embedded orm.Entity (a duplicate
// field), the Accessible method bake writes (a field and a method of one
// name), or hide a method so that the entity stops being an
// orm.ErrorHolder and Save loses its errors. Bake suffixes those fields
// with Field and keeps the column in the orm tag, so the baked model and
// controller type-check (go vet) and keep their behaviour.
func TestBakedEntityAvoidsReservedNames(t *testing.T) {
	name, _ := fixture(t)
	if _, err := openConn(t, name).Execute(context.Background(), `CREATE TABLE notes (id INTEGER PRIMARY KEY AUTOINCREMENT, entity VARCHAR(20) NOT NULL, accessible VARCHAR(20) NOT NULL, errors VARCHAR(20) NOT NULL, dirty BOOLEAN NOT NULL, title VARCHAR(50) NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	dir := tempModule(t, map[string]string{"model/reserved_test.go": reservedColumnsTest})
	t.Chdir(dir)
	if code, out := runBake(t, "Notes", "--connection", name, "--no-test"); code != console.CodeSuccess {
		t.Fatalf("bake model: exit %d\n%s", code, out)
	}
	if code, out := runBakeController(t, "Notes", "--connection", name, "--no-test"); code != console.CodeSuccess {
		t.Fatalf("bake controller: exit %d\n%s", code, out)
	}
	entity := readFile(t, filepath.Join(dir, "model", "note_entity.go"))
	if !regexp.MustCompile("ErrorsField +string +`json:\"errors\" orm:\"errors\"`").MatchString(entity) {
		t.Errorf("entity:\n%s", entity)
	}
	goRun(t, dir, nil, []string{filepath.Join(dir, "model", "note_entity.go"), filepath.Join(dir, "controller", "notes_controller.go")})
}

// A column whose Go name is not an identifier ("_2fa" → "2fa") is refused
// by bake model with an error naming the column, before any file is
// written.
func TestBakeRefusesColumnWithoutGoName(t *testing.T) {
	name, _ := fixture(t)
	if _, err := openConn(t, name).Execute(context.Background(), `CREATE TABLE codes (id INTEGER PRIMARY KEY AUTOINCREMENT, "_2fa" VARCHAR(20) NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	s, err := NewScanner(openConn(t, name))
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Model(context.Background(), "Codes", ModelOptions{})
	if !errors.Is(err, ErrBake) || !strings.Contains(err.Error(), "the column _2fa of codes has no Go name") {
		t.Fatalf("err = %v", err)
	}
}

// Once the application declares Tables itself, the tables.go bake
// generated earlier would declare it a second time and the package would
// not compile; the next bake model removes it. A controllers.go with
// nothing left to register goes the same way, and a file bake did not
// generate is never removed.
func TestStaleWiringIsRemoved(t *testing.T) {
	name, _ := fixture(t)
	dir := tempModule(t, map[string]string{})
	t.Chdir(dir)
	if code, out := runBake(t, "Categories", "--connection", name, "--no-test"); code != console.CodeSuccess {
		t.Fatalf("bake model: exit %d\n%s", code, out)
	}
	tables := filepath.Join(dir, "model", TablesFile)
	if !strings.Contains(readFile(t, tables), "func NewTables()") {
		t.Fatalf("tables.go:\n%s", readFile(t, tables))
	}
	writeFiles(t, filepath.Join(dir, "model"), map[string]string{"model.go": "// Package model holds the tables.\npackage model\n\n// Tables holds the tables.\ntype Tables struct{ Categories *CategoriesTable }\n\n// NewTables makes them.\nfunc NewTables() *Tables {\n\tt := &Tables{Categories: NewCategoriesTable()}\n\tt.Categories.Associate()\n\treturn t\n}\n"})
	code, out := runBake(t, "Categories", "--connection", name, "--no-test", "--force")
	if code != console.CodeSuccess {
		t.Fatalf("bake model again: exit %d\n%s", code, out)
	}
	if _, err := os.Stat(tables); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the stale tables.go is still there (%v):\n%s", err, out)
	}
	goRun(t, dir, nil, []string{filepath.Join(dir, "model", "model.go")})

	// writeWiring with nothing to write: a generated file goes, the
	// application's own stays.
	io := console.NewConsoleIo(consoletest.NewStubOutput(), consoletest.NewStubOutput(), nil)
	ctrlDir := t.TempDir()
	writeFiles(t, ctrlDir, map[string]string{ControllersFile: generatedHeader + "package controller\n\nfunc Register() {}\n"})
	if err := writeWiring(io, ctrlDir, ControllersFile, &Wiring{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ctrlDir, ControllersFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the generated controllers.go was kept: %v", err)
	}
	own := "package controller\n\n// Register is mine.\nfunc Register() {}\n"
	writeFiles(t, ctrlDir, map[string]string{ControllersFile: own})
	if err := writeWiring(io, ctrlDir, ControllersFile, &Wiring{}); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(ctrlDir, ControllersFile)); got != own {
		t.Fatalf("the application's controllers.go changed: %q", got)
	}
}

// bake model --package store --path model writes a package whose name is
// not its directory's. The controller, its wiring and the templates refer
// to it by its package clause, importing it under that name, so the
// baked application compiles.
func TestBakedControllerUsesModelPackageClause(t *testing.T) {
	name, _ := fixture(t)
	dir := tempModule(t, map[string]string{})
	t.Chdir(dir)
	if code, out := runBake(t, "Categories", "--connection", name, "--no-test", "--package", "store", "--path", "model"); code != console.CodeSuccess {
		t.Fatalf("bake model: exit %d\n%s", code, out)
	}
	if code, out := runBakeController(t, "Categories", "--connection", name, "--no-test"); code != console.CodeSuccess {
		t.Fatalf("bake controller: exit %d\n%s", code, out)
	}
	src := readFile(t, filepath.Join(dir, "controller", "categories_controller.go"))
	if !strings.Contains(src, `store "example.com/baked/model"`) || !strings.Contains(src, "*store.CategoriesTable") {
		t.Errorf("controller:\n%s", src)
	}
	wiring := readFile(t, filepath.Join(dir, "controller", ControllersFile))
	if !strings.Contains(wiring, `store "example.com/baked/model"`) || !strings.Contains(wiring, "tables *store.Tables") {
		t.Errorf("controllers.go:\n%s", wiring)
	}
	if code, out, err := runBakeTemplate(t, "Categories", "--connection", name); err != nil || code != console.CodeSuccess {
		t.Fatalf("bake template: exit %d, %v\n%s", code, err, out)
	}
	goRun(t, dir, nil, []string{filepath.Join(dir, "controller", "categories_controller.go"), filepath.Join(dir, "controller", ControllersFile)})
}
