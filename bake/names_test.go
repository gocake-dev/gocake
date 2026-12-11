package bake

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
)

// hostileJoin and hostileTarget are table names a schema someone else
// controls could hold: a join table between posts and tags whose name
// closes the Associate doc comment and declares a func init, and a table
// whose name breaks out of an HTML attribute.
const (
	hostileJoin   = "tags_posts\nfunc init(){panic(1)}\n//"
	hostileTarget = `x"><img/src/onerror=alert(1)>`
)

// hostileFixture adds posts, a join table to tags and a referenced table
// with hostile names to the fixture schema.
func hostileFixture(t *testing.T) string {
	t.Helper()
	name, _ := fixture(t)
	conn := openConn(t, name)
	quoted := `"` + strings.ReplaceAll(hostileTarget, `"`, `""`) + `"`
	for _, stmt := range []string{
		`CREATE TABLE ` + quoted + ` (id INTEGER PRIMARY KEY AUTOINCREMENT, name VARCHAR(50) NOT NULL)`,
		`CREATE TABLE posts (id INTEGER PRIMARY KEY AUTOINCREMENT, title VARCHAR(100) NOT NULL, evil_id INTEGER REFERENCES ` + quoted + ` (id))`,
		`CREATE TABLE "` + hostileJoin + `" (post_id INTEGER NOT NULL, tag_id INTEGER NOT NULL, PRIMARY KEY (post_id, tag_id))`,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	return name
}

// Bake writes table names into Go comments and string literals, HTML and
// paths. A name that is not an identifier must never get there: a join
// table's name in the Associate comment would declare a func init that
// runs on the developer's machine, and a target's name in a page would be
// stored XSS in the generated application.
func TestHostileTableNamesNeverReachGeneratedCode(t *testing.T) {
	name := hostileFixture(t)
	s, err := NewScanner(openConn(t, name))
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	tables, err := s.ListAll(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(tables, hostileJoin) || slices.Contains(tables, hostileTarget) || !slices.Contains(tables, "posts") {
		t.Fatalf("ListAll = %q", tables)
	}
	posts, err := s.Model(ctx, "Posts", ModelOptions{})
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range posts.Associations {
		if !identifier.MatchString(a.Target) || (a.JoinTable != "" && !identifier.MatchString(a.JoinTable)) {
			t.Errorf("association %+v names a hostile table", a)
		}
	}
	src, err := posts.TableSource(Target{Package: "model"})
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.ParseFile(token.NewFileSet(), "posts_table.go", src, parser.ParseComments)
	if err != nil {
		t.Fatalf("%v\n%s", err, src)
	}
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "init" {
			t.Errorf("the baked table declares func init:\n%s", src)
		}
	}
	if strings.Contains(string(src), "panic") {
		t.Errorf("the baked table carries the join table's name:\n%s", src)
	}

	// Asked for by name, a hostile table is refused, not baked.
	for _, table := range []string{hostileJoin, hostileTarget, "posts\n// x", "../../x"} {
		if _, err := s.Model(ctx, "Posts", ModelOptions{Table: table}); !errors.Is(err, ErrBake) {
			t.Errorf("Model with table %q: %v", table, err)
		}
	}
	if _, err := s.Model(ctx, "../../x", ModelOptions{Table: "posts"}); !errors.Is(err, ErrBake) {
		t.Errorf("Model named ../../x: %v", err)
	}

	// The pages of posts link no hostile target.
	dir := t.TempDir()
	code, out, err := runBakeTemplate(t, "Posts", "--connection", name, "--path", dir)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	for _, page := range TemplateActions() {
		html := readFile(t, filepath.Join(dir, "Posts", page+".html"))
		if strings.Contains(html, "onerror") || strings.Contains(html, "<img") {
			t.Errorf("%s carries the hostile table name:\n%s", page, html)
		}
	}
}

// A controller name or prefix becomes the directory under templates/:
// one that is not made of identifiers could write anywhere.
func TestTemplatesDirRefusesPaths(t *testing.T) {
	for _, tt := range []Templates{
		{Name: "../../x"},
		{Name: "Posts", Prefix: "../x"},
		{Name: "Posts", Prefix: "Admin/../../x"},
		{Name: "Posts\nx"},
		{Name: hostileTarget},
	} {
		if dir, err := tt.Dir(); !errors.Is(err, ErrBake) {
			t.Errorf("Dir of %q under %q = %q, %v", tt.Name, tt.Prefix, dir, err)
		}
		if _, err := tt.Source("index"); !errors.Is(err, ErrBake) {
			t.Errorf("Source of %q under %q: %v", tt.Name, tt.Prefix, err)
		}
	}
	ok := Templates{Name: "Categories", Prefix: "Admin/Reports"}
	if dir, err := ok.Dir(); err != nil || dir != "Admin/Reports/Categories" {
		t.Errorf("Dir = %q, %v", dir, err)
	}

	name, _ := fixture(t)
	root := t.TempDir()
	dir := filepath.Join(root, "app", "templates")
	for _, argv := range [][]string{
		{"Articles", "--controller", "../../x"},
		{"Articles", "--prefix", "../../x"},
		{"Articles", "--table", "../../x"},
	} {
		code, out, err := runBakeTemplate(t, append(argv, "--connection", name, "--path", dir)...)
		if code == console.CodeSuccess || !errors.Is(err, ErrBake) {
			t.Errorf("bake template %q: exit %d, %v\n%s", argv, code, err, out)
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Errorf("bake wrote %v (%v)", entries, err)
	}
}

// A package name and a prefix go into package clauses and the wiring's
// comments: a newline in either would add code to the generated file.
func TestGeneratorsRefuseBadPackagesAndPrefixes(t *testing.T) {
	s := scanner(t)
	articles := model(t, s, "Articles", ModelOptions{})
	const injected = "model\nfunc init() { panic(1) }\n//"
	if _, err := articles.TableSource(Target{Package: injected}); !errors.Is(err, ErrBake) {
		t.Errorf("TableSource: %v", err)
	}
	if _, err := articles.EntitySource(Target{Package: injected}); !errors.Is(err, ErrBake) {
		t.Errorf("EntitySource: %v", err)
	}
	for _, c := range []Controller{
		{Name: "Articles", Model: articles, ModelImport: "example.com/app/model", Prefix: "Admin\nfunc init() { panic(1) }\n//"},
		{Name: "Articles", Model: articles, ModelImport: "example.com/app/model", Prefix: "../x"},
		{Name: "../Articles", Model: articles, ModelImport: "example.com/app/model"},
	} {
		if _, err := c.Source("controller"); !errors.Is(err, ErrBake) {
			t.Errorf("Controller %q under %q: %v", c.Name, c.Prefix, err)
		}
	}
	c := Controller{Name: "Articles", Model: articles, ModelImport: "example.com/app/model"}
	for _, pkg := range []string{injected, "func", "_", ""} {
		if _, err := c.Source(pkg); !errors.Is(err, ErrBake) {
			t.Errorf("Controller in package %q: %v", pkg, err)
		}
	}
	dir := t.TempDir()
	if _, err := ControllersWiring(dir, "controller", "Admin\nfunc init() { panic(1) }\n//", "example.com/app/model", dir); !errors.Is(err, ErrBake) {
		t.Errorf("ControllersWiring with a newline prefix: %v", err)
	}
	if _, err := ControllersWiring(dir, injected, "", "example.com/app/model", dir); !errors.Is(err, ErrBake) {
		t.Errorf("ControllersWiring with a bad package: %v", err)
	}
	if _, err := TablesWiring(dir, injected); !errors.Is(err, ErrBake) {
		t.Errorf("TablesWiring: %v", err)
	}
	if _, err := CommandKind.Source("StockCheck", injected); !errors.Is(err, ErrBake) {
		t.Errorf("class Source: %v", err)
	}
	m, err := NewMigration("CreateWidgets", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Source(injected); !errors.Is(err, ErrBake) {
		t.Errorf("Migration Source: %v", err)
	}
	if _, err := (TestCase{Class: "ArticlesTable", Package: injected, Dir: dir}).Source(); !errors.Is(err, ErrBake) {
		t.Errorf("TestCase Source: %v", err)
	}
}

// --source names a directory under config/: one that leaves it is refused
// before anything is written.
func TestBakeMigrationRefusesSourceOutsideConfig(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.Mkdir("app", 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("app")
	for _, source := range []string{"../../x", "/tmp/x"} {
		code, out := runBakeMigration(t, nil, "bake", "migration", "CreateWidgets", "--source", source)
		if code == console.CodeSuccess || !strings.Contains(out, "must be a directory below") {
			t.Errorf("--source %q: exit %d\n%s", source, code, out)
		}
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
		t.Errorf("bake wrote %v (%v)", entries, err)
	}
}
