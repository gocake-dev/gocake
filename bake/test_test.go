package bake

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// testApp is an application with bake test and the class generators.
type testApp struct{}

func (testApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	commands.Add("bake test", NewTestCommand())
	return classApp{}.Console(commands)
}

// runBakeTest runs `cake bake test <argv>` and returns the exit code, the
// output and the error the runner returned.
func runBakeTest(t *testing.T, argv ...string) (int, string, error) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(testApp{}, "cake").Run(context.Background(), append([]string{"cake", "bake", "test"}, argv...), io)
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n"), err
}

// Without a type bake test lists the types; with a type and no name it
// lists the classes of that type it finds in the type's directory, as
// TestCommandTest's testExecuteNoArgsPrintsTypeOptions and
// testExecuteOneArgPrintsClassOptions: a user learns what can be tested
// without reading bake's source.
func TestTestCommandListsTypesAndClasses(t *testing.T) {
	code, out, err := runBakeTest(t)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v\n%s", code, err, out)
	}
	for _, want := range []string{"You must provide a class type to bake a test for. The valid types are:", "1. entity", "2. table", "8. middleware", "Re-run your command as `cake bake <type> <classname>`"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"model/model.go": "package model\n\ntype ArticlesTable struct{}\ntype UsersTable struct{}\ntype Table struct{}\ntype Article struct {\n\tID int `orm:\"id\"`\n}\n"})
	code, out, err = runBakeTest(t, "Table", "--path", filepath.Join(dir, "model"))
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v\n%s", code, err, out)
	}
	if !strings.Contains(out, "Some possible options are:\n\n1. ArticlesTable\n2. UsersTable\n\nRe-run your command as `cake bake table <classname>`") {
		t.Errorf("table classes:\n%s", out)
	}
	if _, out, _ = runBakeTest(t, "entity", "--path", filepath.Join(dir, "model")); !strings.Contains(out, "1. Article\n\n") {
		t.Errorf("entity classes:\n%s", out)
	}
	if code, out, err = runBakeTest(t, "bogus", "Foo"); code == console.CodeSuccess || err == nil || !strings.Contains(err.Error(), "invalid object type: bogus") {
		t.Errorf("bogus: exit %d, %v\n%s", code, err, out)
	}
}

// The class name gets its type's suffix unless it has it, and the file is
// named after the class and its type, TestCommandTest's
// testGetRealClassname and testTestCaseFileName: `bake test table
// articles` finds ArticlesTable and writes articles_table_test.go.
func TestTestTypeNames(t *testing.T) {
	cases := []struct{ typ, name, class, file string }{
		{"table", "articles", "ArticlesTable", "articles_table_test.go"},
		{"Table", "ArticlesTable", "ArticlesTable", "articles_table_test.go"},
		{"entity", "Article", "Article", "article_entity_test.go"},
		{"controller", "blog_posts", "BlogPostsController", "blog_posts_controller_test.go"},
		{"command_", "StockCheckCommand", "StockCheckCommand", "stock_check_command_test.go"},
		{"middleware", "timing", "TimingMiddleware", "timing_middleware_test.go"},
	}
	for _, c := range cases {
		tt, ok := LookupTestType(c.typ)
		if !ok {
			t.Fatalf("type %q unknown", c.typ)
		}
		class, err := tt.ClassName(c.name)
		if err != nil || class != c.class || tt.File(class) != c.file {
			t.Errorf("%s %s: %q %q, %v", c.typ, c.name, class, tt.File(class), err)
		}
	}
	if _, err := TestTypes[1].ClassName("Plugin.Articles"); !errors.Is(err, ErrBake) {
		t.Errorf("Plugin.Articles: %v", err)
	}
}

// The skeleton makes the class with its constructor, giving each
// parameter what bake knows how to make, and lists the class's methods
// still to test, as Bake's test_case lists one incomplete test per
// method (testMethodIntrospection, testGenerateConstructor). A class that
// does not exist, or whose constructor takes a value bake cannot make, is
// an error rather than a skeleton that does not compile
// (testBakeUnknownClass bakes one anyway: PHP does not compile it).
func TestTestCaseSource(t *testing.T) {
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"model/articles_table.go": `package model

import (
	"context"

	"github.com/gocake-dev/gocake/orm"
)

type Article struct {
	ID    int    ` + "`orm:\"id\"`" + `
	Title string ` + "`json:\"title\" orm:\"title\"`" + `
	Body  string
}

type ArticlesTable struct{ *orm.Table[Article] }

func NewArticlesTable() *ArticlesTable { return &ArticlesTable{} }

func (t *ArticlesTable) Publish(ctx context.Context, id int) error { return nil }
func (t *ArticlesTable) Archive() {}
func (t *ArticlesTable) internal() {}

type ReportsTable struct{}

func NewReportsTable(db *orm.Table[Article]) *ReportsTable { return nil }
`,
		"controller/articles_controller.go": `package controller

import (
	"github.com/gocake-dev/gocake/controller"
	m "example.com/app/model"
)

type ArticlesController struct {
	controller.BaseController
	Articles *m.ArticlesTable
}

func NewArticlesController(articles *m.ArticlesTable) (*ArticlesController, error) {
	return &ArticlesController{Articles: articles}, nil
}

func (c *ArticlesController) Index() error { return nil }
`,
	})
	source := func(typ, class, sub string) (string, error) {
		tt, _ := LookupTestType(typ)
		src, err := TestCase{Type: tt, Class: class, Package: filepath.Base(sub), Dir: filepath.Join(dir, sub)}.Source()
		return string(src), err
	}
	src, err := source("table", "ArticlesTable", "model")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"func TestArticlesTable(t *testing.T) {", "articlesTable := NewArticlesTable()",
		`if got := articlesTable.Alias(); got != "Articles" {`,
		"// Methods of ArticlesTable still to test: Publish and Archive.",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("table test lacks %q:\n%s", want, src)
		}
	}
	src, err = source("entity", "Article", "model")
	if err != nil || !strings.Contains(src, "article := &Article{}") || !strings.Contains(src, `range []string{"id", "title"}`) || strings.Contains(src, "still to test") {
		t.Errorf("entity test (%v):\n%s", err, src)
	}
	src, err = source("controller", "ArticlesController", "controller")
	for _, want := range []string{`m "example.com/app/model"`, "articlesController, err := NewArticlesController(m.NewArticlesTable())", "t.Fatalf(\"NewArticlesController: %v\", err)", "still to test: Index."} {
		if err != nil || !strings.Contains(src, want) {
			t.Errorf("controller test lacks %q (%v):\n%s", want, err, src)
		}
	}
	if _, err := source("table", "ReportsTable", "model"); !errors.Is(err, ErrBake) || !strings.Contains(err.Error(), "NewReportsTable takes a *orm.Table[Article], which bake test cannot make") {
		t.Errorf("ReportsTable: %v", err)
	}
	if _, err := source("table", "CommentsTable", "model"); !errors.Is(err, ErrBake) || !strings.Contains(err.Error(), "declares no type CommentsTable") {
		t.Errorf("CommentsTable: %v", err)
	}
}

// The generators bake the class's test next to it, as Bake's
// SimpleBakeCommand::bakeTest does, unless --no-test is given; bake test
// writes it on its own, with Done, and --all tests every class of a type
// (testExecuteWithAll).
func TestGeneratorsBakeTests(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "command")
	if code, out, err := runBakeClass(t, "command", "Report", "--path", dir); err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v\n%s", code, err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "report_command_test.go")); err != nil {
		t.Errorf("bake command baked no test: %v", err)
	}
	if code, out, err := runBakeClass(t, "command", "Export", "--path", dir, "--no-test"); err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v\n%s", code, err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "export_command_test.go")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("--no-test baked a test: %v", err)
	}
	code, out, err := runBakeTest(t, "command", "export", "--path", dir)
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "Baking test case for command.ExportCommand ...") || !strings.Contains(out, "<success>Done</success>") {
		t.Errorf("bake test command export: exit %d, %v\n%s", code, err, out)
	}
	if err := os.Remove(filepath.Join(dir, "report_command_test.go")); err != nil {
		t.Fatal(err)
	}
	code, out, err = runBakeTest(t, "command", "--all", "--path", dir, "--force")
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "Done - ExportCommand") || !strings.Contains(out, "Done - ReportCommand") || !strings.Contains(out, "Bake finished") {
		t.Errorf("--all: exit %d, %v\n%s", code, err, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "report_command_test.go")); err != nil {
		t.Errorf("--all: %v", err)
	}
}
