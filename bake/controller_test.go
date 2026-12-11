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

// controllerApp is an application with the bake controller command.
type controllerApp struct{}

func (controllerApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.Add("bake controller", NewControllerCommand())
}

// runBakeController runs `cake bake controller <argv>` and returns the
// exit code and the output.
func runBakeController(t *testing.T, argv ...string) (int, string) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(controllerApp{}, "cake").Run(context.Background(), append([]string{"cake", "bake", "controller"}, argv...), io)
	if err != nil {
		t.Fatalf("bake controller %v: %v\n%s", argv, err, errOut.Messages())
	}
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n")
}

// controllerSource bakes the controller of a fixture table.
func controllerSource(t *testing.T, s *Scanner, c Controller) string {
	t.Helper()
	c.Model = model(t, s, c.Name, ModelOptions{})
	if c.ModelImport == "" {
		c.ModelImport = "example.com/app/model"
	}
	src, err := c.Source("controller")
	if err != nil {
		t.Fatal(err)
	}
	return string(src)
}

// The baked actions are Bake's element templates in Go: the index
// paginates with the belongsTo associations, view contains every
// association but the junction, edit the belongsToMany ones; add and edit
// set the lists of belongsTo and belongsToMany targets for the form; the
// messages name the singular human name; delete is POST or DELETE only.
func TestControllerSourceOfArticles(t *testing.T) {
	src := controllerSource(t, scanner(t), Controller{Name: "Articles", Actions: ControllerActions()})
	for _, want := range []string{
		"type ArticlesController struct {\n\tcontroller.BaseController\n\tArticles *model.ArticlesTable\n}",
		"func NewArticlesController(articles *model.ArticlesTable) *ArticlesController",
		`query := c.Articles.Find().Contain("Users")`,
		"articles, err := controller.Paginate(ctx, c, query, paging.Settings{})",
		`c.Set("articles", articles)`,
		"func (c *ArticlesController) View(ctx context.Context, id int) error",
		`article, err := c.Articles.Find().Contain("Users", "Tags", "Comments").` + "\n\t\t" + `Where(map[string]any{c.Articles.AliasField("id"): id}).FirstOrFail(ctx)`,
		`article, err := c.Articles.Find().Contain("Tags").`,
		"article := &model.Article{}",
		`c.Flash().Success("The article has been saved.")`,
		`c.Flash().Error("The article could not be saved. Please, try again.")`,
		`return c.Redirect("/articles")`,
		`if c.Request().IsMethod("patch", "post", "put") {`,
		`if err := c.Request().AllowMethod("post", "delete"); err != nil {`,
		`article, err := c.Articles.Get(ctx, id)`,
		`c.Flash().Success("The article has been deleted.")`,
		`c.Flash().Error("The article could not be deleted. Please, try again.")`,
		"\"users\": \"Users\",\n\t\t\"tags\":  \"Tags\",",
		"a, err := c.Articles.GetAssociation(association)",
	} {
		if !strings.Contains(src, want) {
			t.Errorf("source lacks %q", want)
		}
	}
	if t.Failed() {
		t.Log(src)
	}
}

// A table with no associations reads by key with Get and sets no lists;
// only the chosen actions are written, and with none the file has the
// struct and its constructor alone. A prefix puts the index under it.
func TestControllerSourceOptions(t *testing.T) {
	s := scanner(t)
	src := controllerSource(t, s, Controller{Name: "Tags", Actions: []string{"view", "delete"}})
	if !strings.Contains(src, "tag, err := c.Tags.Get(ctx, id)") || strings.Contains(src, "func (c *TagsController) Index") ||
		strings.Contains(src, "Add(") || strings.Contains(src, "paging") {
		t.Errorf("view and delete of tags:\n%s", src)
	}
	src = controllerSource(t, s, Controller{Name: "Tags"})
	if strings.Contains(src, "context") || strings.Contains(src, "func (c") {
		t.Errorf("no actions:\n%s", src)
	}
	c := Controller{Name: "Categories", Prefix: "Admin/Reports", Actions: ControllerActions(), ModelImport: "example.com/app/model"}
	src = controllerSource(t, s, c)
	for _, want := range []string{
		`return c.Redirect("/admin/reports/categories")`, `"The category has been saved."`,
		`category, err := c.Categories.Find().Contain("ParentCategories", "ChildCategories")`,
		`"parentCategories": "ParentCategories"`,
	} {
		if !strings.Contains(src, want) {
			t.Errorf("categories lack %q:\n%s", want, src)
		}
	}
	c = Controller{Name: "Tags", Actions: []string{"login"}, Model: model(t, s, "Tags", ModelOptions{}), ModelImport: "example.com/app/model"}
	if _, err := c.Source("controller"); !errors.Is(err, ErrBake) {
		t.Errorf("an action bake has no template for: %v", err)
	}
	c.Actions = nil
	if _, err := c.Source("model"); !errors.Is(err, ErrBake) {
		t.Errorf("a controller in a package named like the model's: %v", err)
	}
}

// Names that would collide with Go or with the action's own variables
// get a suffix: a table field named like a BaseController method, a
// singular that equals the plural (bake's "Entity"), a list named like
// the entity variable (bake's "List"). A two-word name gives a two-word
// human name in the messages.
func TestControllerNames(t *testing.T) {
	m := &Model{Table: "news", Alias: "News", Entity: "News", PrimaryKey: "id",
		Columns: []Column{{Field: "ID", GoType: "int"}}}
	m.Columns[0].Name = "id"
	src, err := (&Controller{Name: "News", Actions: ControllerActions(), Model: m, ModelImport: "example.com/app/model"}).Source("controller")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "newsEntity, err := c.News.Get(ctx, id)") || !strings.Contains(string(src), `c.Set("news", news)`) {
		t.Errorf("news:\n%s", src)
	}
	m = &Model{Table: "flash", Alias: "Flash", Entity: "Flash", PrimaryKey: "code",
		Columns: []Column{{Field: "Code", GoType: "string"}}}
	m.Columns[0].Name = "code"
	src, err = (&Controller{Name: "Flash", Actions: ControllerActions(), Model: m, ModelImport: "example.com/app/model"}).Source("controller")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "FlashTable *model.FlashTable") || !strings.Contains(string(src), "View(ctx context.Context, id string)") {
		t.Errorf("flash:\n%s", src)
	}
	m = &Model{Table: "stock_movements", Alias: "StockMovements", Entity: "StockMovement", PrimaryKey: "id",
		Columns:      []Column{{Field: "ID", GoType: "int64"}},
		Associations: []Association{{Kind: BelongsTo, Alias: "StockMovement", Target: "StockMovements"}}}
	m.Columns[0].Name = "id"
	src, err = (&Controller{Name: "StockMovements", Actions: ControllerActions(), Model: m, ModelImport: "example.com/app/model"}).Source("controller")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"stockMovements, err := controller.Paginate", "stockMovement := &model.StockMovement{}", "View(ctx context.Context, id int)",
		`"The stock movement has been saved."`, `"stockMovementList": "StockMovement"`, `return c.Redirect("/stock-movements")`,
	} {
		if !strings.Contains(string(src), want) {
			t.Errorf("stock movements lack %q:\n%s", want, src)
		}
	}
}

// Without a name the command lists the tables; with one it writes
// <name>_controller.go under controller/, or controller/<prefix> with a
// prefix, importing the model package by the path go.mod gives it, and
// registers it in the package's controllers.go.
func TestControllerCommand(t *testing.T) {
	name, _ := fixture(t)
	code, out := runBakeController(t, "--connection", name)
	if code != console.CodeSuccess || !strings.Contains(out, "Possible controllers based on your current database:") || !strings.Contains(out, "- Comments") {
		t.Fatalf("listing: exit %d\n%s", code, out)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/shop\n\ngo 1.25\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	// The model package's Tables has the comments table, so the
	// controller is registered in controller/admin/controllers.go.
	writeFiles(t, dir, map[string]string{"model/" + TablesFile: "// Code generated by cake bake. DO NOT EDIT.\n\npackage model\n\ntype Tables struct{ Comments *CommentsTable }\n"})
	code, out = runBakeController(t, "comments", "--connection", name, "--prefix", "Admin")
	if code != console.CodeSuccess || !strings.Contains(out, "Baking controller class for Comments...") {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if wiring := readFile(t, filepath.Join(dir, "controller", "admin", ControllersFile)); !strings.Contains(wiring, `Register("Admin/Comments", func() controller.Controller { return NewCommentsController(tables.Comments) })`) {
		t.Errorf("controllers.go:\n%s", wiring)
	}
	src, err := os.ReadFile(filepath.Join(dir, "controller", "admin", "comments_controller.go"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"package admin\n", `"example.com/shop/model"`, `return c.Redirect("/admin/comments")`, `"authors":  "Authors"`} {
		if !strings.Contains(string(src), want) {
			t.Errorf("comments controller lacks %q:\n%s", want, src)
		}
	}
	if code, out := runBakeController(t, "Tags", "--connection", name, "--path", "web", "--model-path", "internal/model", "--actions", "index, view"); code != console.CodeSuccess {
		t.Fatalf("exit %d\n%s", code, out)
	}
	src, err = os.ReadFile(filepath.Join(dir, "web", "tags_controller.go"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "package web\n") || !strings.Contains(string(src), `"example.com/shop/internal/model"`) || strings.Contains(string(src), "Delete(") {
		t.Errorf("tags controller:\n%s", src)
	}
}

// A controller of static pages has no table. ControllerCommand bakes it
// with --no-actions all the same (the table locator makes a generic table
// for any name, and the template leaves the table property out without a
// table class), so gocake writes a controller without a table field,
// registers it, and the result builds. A name that has a table keeps it.
func TestControllerCommandWithoutTable(t *testing.T) {
	name, _ := fixture(t)
	dir := tempModule(t, map[string]string{"model/model.go": "// Package model holds the tables.\npackage model\n\n// Tables holds the tables.\ntype Tables struct{}\n"})
	t.Chdir(dir)
	if code, out := runBakeController(t, "Pages", "--connection", name, "--no-actions"); code != console.CodeSuccess {
		t.Fatalf("exit %d\n%s", code, out)
	}
	src := readFile(t, filepath.Join(dir, "controller", "pages_controller.go"))
	if strings.Contains(src, "example.com/baked/model") || !strings.Contains(src, "func NewPagesController() *PagesController {") {
		t.Errorf("pages controller:\n%s", src)
	}
	wiring := readFile(t, filepath.Join(dir, "controller", ControllersFile))
	if !strings.Contains(wiring, `Register("Pages", func() controller.Controller { return NewPagesController() })`) {
		t.Errorf("controllers.go:\n%s", wiring)
	}
	goRun(t, dir, nil, []string{filepath.Join(dir, "controller", "pages_controller.go"), filepath.Join(dir, "controller", ControllersFile)})

	if code, out := runBakeController(t, "Tags", "--connection", name, "--no-actions", "--no-test"); code != console.CodeSuccess {
		t.Fatalf("exit %d\n%s", code, out)
	}
	if src := readFile(t, filepath.Join(dir, "controller", "tags_controller.go")); !strings.Contains(src, "Tags *model.TagsTable") || strings.Contains(src, "func (c *TagsController)") {
		t.Errorf("tags controller:\n%s", src)
	}
	// Actions need the table.
	if _, err := (&Controller{Name: "Pages", Actions: []string{"index"}}).Source("controller"); !errors.Is(err, ErrBake) {
		t.Errorf("actions without a table: %v", err)
	}
}
