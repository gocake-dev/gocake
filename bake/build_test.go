package bake

import (
	"bytes"
	"context"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// bakeApp is an application with only the bake model command.
type bakeApp struct{}

func (bakeApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.Add("bake model", NewModelCommand())
}

// runBake runs `cake bake model <argv>` and returns the exit code and the
// output.
func runBake(t *testing.T, argv ...string) (int, string) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(bakeApp{}, "cake").Run(context.Background(), append([]string{"cake", "bake", "model"}, argv...), io)
	if err != nil {
		t.Fatalf("bake model %v: %v\n%s", argv, err, errOut.Messages())
	}
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n")
}

// Without a name, bake model lists the tables it can bake, as CamelCase
// model names.
func TestModelCommandListsTables(t *testing.T) {
	name, _ := fixture(t)
	code, out := runBake(t, "--connection", name)
	if code != console.CodeSuccess {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	for _, want := range []string{"Choose a model to bake from the following:", "- Articles", "- ArticlesTags", "- Users"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Phinxlog") {
		t.Fatalf("the migrations log is listed:\n%s", out)
	}
}

// bakedTest is the test the generated code must pass in its own module:
// the tables wire up, request data is validated as generated, rules
// refuse duplicates and unknown foreign keys, hidden fields stay out of
// JSON, and every association saves and finds.
const bakedTest = `package model

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"testing"

	_ "github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/orm"
)

func save[E any](t *testing.T, ok bool, err error, e *E) {
	t.Helper()
	if err != nil || !ok {
		t.Fatalf("save %+v: %v, %v", e, ok, err)
	}
}

func TestBakedModels(t *testing.T) {
	ctx := context.Background()
	config, err := datasource.ParseDSN(os.Getenv("BAKED_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(os.Getenv("BAKED_CONNECTION"), config); err != nil {
		t.Fatal(err)
	}
	tables := NewTables()
	users, profiles, articles, comments, tags, categories := tables.Users, tables.Profiles, tables.Articles, tables.Comments, tables.Tags, tables.Categories

	u, err := users.NewEntity(ctx, map[string]any{"email": "not an e-mail", "password": "secret"})
	if err != nil {
		t.Fatal(err)
	}
	if len(u.FieldErrors("username")) == 0 || len(u.FieldErrors("email")) == 0 {
		t.Fatalf("username and email should be invalid: %v", u.Errors())
	}
	// Timestamps and associations are omitted from Accessible() by default
	// so request data cannot mass-assign them without an explicit opt-in.
	guarded, err := users.NewEntity(ctx, map[string]any{
		"username": "ann", "email": "ann@example.com", "password": "secret",
		"created": "2000-01-01 00:00:00", "profile": map[string]any{"bio": "Should be ignored"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if guarded.Created != nil || guarded.Profile != nil {
		t.Fatalf("timestamps and associations must not be mass-assigned by default: %+v", guarded)
	}
	u, err = users.NewEntity(ctx, map[string]any{"username": "ann", "email": "ann@example.com", "password": "secret", "profile": map[string]any{"bio": "Writes."}}, orm.AccessibleFields(map[string]bool{"password": true, "profile": true}))
	if err != nil {
		t.Fatal(err)
	}
	ok, err := users.Save(ctx, u)
	save(t, ok, err, u)
	if u.ID == 0 || u.Created == nil || u.Profile == nil || u.Profile.UserID != u.ID {
		t.Fatalf("saved user %+v", u)
	}
	if b, _ := json.Marshal(u); strings.Contains(string(b), "secret") {
		t.Fatalf("the password reached JSON: %s", b)
	}
	dup, _ := users.NewEntity(ctx, map[string]any{"username": "ann", "email": "ann2@example.com", "password": "x"})
	if ok, err := users.Save(ctx, dup); ok || err != nil || len(dup.FieldErrors("username")) == 0 {
		t.Fatalf("a second ann: %v, %v, %v", ok, err, dup.Errors())
	}

	var tagIDs []any
	for _, name := range []string{"go", "php"} {
		tag, _ := tags.NewEntity(ctx, map[string]any{"name": name})
		ok, err := tags.Save(ctx, tag)
		save(t, ok, err, tag)
		tagIDs = append(tagIDs, tag.ID)
	}
	a, _ := articles.NewEntity(ctx, map[string]any{
		"user_id": strconv.Itoa(u.ID), "title": "Hello", "slug": "hello", "published": "1", "price": "9.50",
		"tags": map[string]any{"_ids": tagIDs},
	}, orm.AccessibleFields(map[string]bool{"tags": true}), orm.AssociatedWith("Tags", orm.OnlyIDs()))
	ok, err = articles.Save(ctx, a)
	save(t, ok, err, a)
	orphan, _ := articles.NewEntity(ctx, map[string]any{"user_id": "999", "title": "Lost", "slug": "lost", "published": "0"})
	if ok, err := articles.Save(ctx, orphan); ok || err != nil || len(orphan.FieldErrors("user_id")) == 0 {
		t.Fatalf("an article of no user: %v, %v, %v", ok, err, orphan.Errors())
	}
	again, _ := articles.NewEntity(ctx, map[string]any{"user_id": strconv.Itoa(u.ID), "title": "Again", "slug": "hello", "published": "0"})
	if ok, err := articles.Save(ctx, again); ok || err != nil || len(again.FieldErrors("slug")) == 0 {
		t.Fatalf("a second slug hello: %v, %v, %v", ok, err, again.Errors())
	}
	c, _ := comments.NewEntity(ctx, map[string]any{"article_id": strconv.Itoa(a.ID), "author_id": strconv.Itoa(u.ID), "body": "Nice."})
	ok, err = comments.Save(ctx, c)
	save(t, ok, err, c)

	ga, err := articles.Find().Contain("Users", "Comments", "Tags").Where(map[string]any{"Articles.id": a.ID}).FirstOrFail(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if ga.User == nil || ga.User.Username != "ann" || len(ga.Comments) != 1 || len(ga.Tags) != 2 || ga.Price == nil || !ga.Published {
		t.Fatalf("article %+v", ga)
	}
	gc, err := comments.Find().Contain("Articles", "Authors").FirstOrFail(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if gc.Article == nil || gc.Article.Title != "Hello" || gc.Author == nil || gc.Author.Username != "ann" {
		t.Fatalf("comment %+v", gc)
	}
	gu, err := users.Find().Contain("Profiles", "Articles").FirstOrFail(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if gu.Profile == nil || gu.Profile.Bio == nil || *gu.Profile.Bio != "Writes." || len(gu.Articles) != 1 {
		t.Fatalf("user %+v", gu)
	}
	gp, err := profiles.Find().Contain("Users").FirstOrFail(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if gp.User == nil || gp.User.ID != u.ID {
		t.Fatalf("profile %+v", gp)
	}
	gt, err := tags.Find().Contain("Articles").Where(map[string]any{"Tags.name": "go"}).FirstOrFail(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(gt.Articles) != 1 {
		t.Fatalf("tag %+v", gt)
	}

	root, _ := categories.NewEntity(ctx, map[string]any{"name": "Root"})
	ok, err = categories.Save(ctx, root)
	save(t, ok, err, root)
	child, _ := categories.NewEntity(ctx, map[string]any{"name": "Child", "parent_id": strconv.Itoa(root.ID)})
	ok, err = categories.Save(ctx, child)
	save(t, ok, err, child)
	gch, err := categories.Find().Contain("ParentCategories").Where(map[string]any{"Categories.id": child.ID}).FirstOrFail(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if gch.ParentCategory == nil || gch.ParentCategory.Name != "Root" {
		t.Fatalf("child category %+v", gch)
	}
	grt, err := categories.Find().Contain("ChildCategories").Where(map[string]any{"Categories.id": root.ID}).FirstOrFail(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(grt.ChildCategories) != 1 || grt.ChildCategories[0].Name != "Child" {
		t.Fatalf("root category %+v", grt)
	}
}
`

// The generated code is ordinary gocake code: bake model, bake controller
// and bake template for every table of a schema with all four association
// kinds, put the files in a module of their own that uses this checkout,
// and `go vet` and `go test` there pass bakedTest on the same database,
// bakedControllerTest on a second one and bakedPagesTest, which renders
// the baked templates, on a third.
func TestBakedCodeBuildsAndRuns(t *testing.T) {
	name, dsn := fixture(t)
	_, controllerDSN := fixtureNamed(t, name+"_controllers")
	_, pagesDSN := fixtureNamed(t, name+"_pages")
	dir := tempModule(t, map[string]string{
		"model/baked_test.go":      bakedTest,
		"controller/baked_test.go": bakedControllerTest,
		"controller/pages_test.go": bakedPagesTest,
		// The layout is the application's; bake writes none.
		"templates/layout/default.html": `{{fetch "content"}}`,
	})
	modelDir, controllerDir := filepath.Join(dir, "model"), filepath.Join(dir, "controller")
	for _, m := range []string{"Users", "Profiles", "Articles", "Comments", "Tags", "Categories"} {
		if code, out := runBake(t, m, "--connection", name, "--path", modelDir); code != console.CodeSuccess {
			t.Fatalf("bake model %s: exit %d\n%s", m, code, out)
		}
		if code, out := runBakeController(t, m, "--connection", name, "--path", controllerDir, "--model-path", modelDir); code != console.CodeSuccess {
			t.Fatalf("bake controller %s: exit %d\n%s", m, code, out)
		}
		if code, out, err := runBakeTemplate(t, m, "--connection", name, "--path", filepath.Join(dir, "templates"), "--model-path", modelDir); err != nil || code != console.CodeSuccess {
			t.Fatalf("bake template %s: exit %d, %v\n%s", m, code, err, out)
		}
	}
	// bake model and bake controller baked the tables' and controllers'
	// tests; the entities' come from bake test.
	if code, out, err := runBakeTest(t, "entity", "--all", "--path", modelDir); err != nil || code != console.CodeSuccess || strings.Contains(out, "Failed") {
		t.Fatalf("bake test entity --all: exit %d, %v\n%s", code, err, out)
	}
	pages, err := filepath.Glob(filepath.Join(dir, "templates", "*", "*.html"))
	if err != nil {
		t.Fatal(err)
	}
	if len(pages) != 25 { // four pages of six controllers, and the layout
		t.Fatalf("templates %v", pages)
	}
	generated, err := filepath.Glob(filepath.Join(dir, "*", "*_*.go"))
	if err != nil {
		t.Fatal(err)
	}
	if len(generated) != 39 { // six tables, six entities, six controllers, their 18 baked tests and three of this test's
		t.Fatalf("generated %v", generated)
	}
	for _, f := range generated {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if formatted, err := format.Source(src); err != nil || !bytes.Equal(formatted, src) {
			t.Fatalf("%s is not gofmt'd (%v):\n%s", f, err, src)
		}
	}
	goRun(t, dir, []string{"BAKED_DSN=" + dsn, "BAKED_CONNECTION=" + name, "BAKED_CONTROLLER_DSN=" + controllerDSN, "BAKED_PAGES_DSN=" + pagesDSN}, append(generated, pages...))
}

// bakedControllerTest drives the baked controllers through routing and
// the controller factory, as a browser would: the forms get the lists of
// their selects, saves flash bake's messages and redirect to the index,
// invalid data shows the form again, unknown keys are 404 and delete
// refuses GET.
const bakedControllerTest = `package controller

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	_ "github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"

	"example.com/baked/model"
)

type site struct {
	routes  *routing.RouteCollection
	factory *controller.Factory
}

func (s *site) do(t *testing.T, method, target string, data url.Values) (string, int, string, []cakehttp.FlashEntry, error) {
	t.Helper()
	body := ""
	if data != nil {
		body = data.Encode()
	}
	hr := httptest.NewRequest(method, target, strings.NewReader(body))
	if data != nil {
		hr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	req, err := cakehttp.ReadServerRequest(hr, cakehttp.FormLimits{})
	if err != nil {
		t.Fatal(err)
	}
	var handled *cakehttp.ServerRequest
	resp, err := routing.NewRoutingMiddleware(s.routes).Process(req, cakehttp.HandlerFunc(func(r *cakehttp.ServerRequest) (*cakehttp.Response, error) {
		handled = r
		return s.factory.Handle(r)
	}))
	if err != nil {
		return "", 0, "", nil, err
	}
	return string(resp.Body()), resp.StatusCode(), resp.Header().Get("Location"), handled.Flash().Consume("flash"), nil
}

func status(err error) int {
	if c, ok := errors.AsType[cakehttp.StatusCoder](err); ok {
		return c.StatusCode()
	}
	return 0
}

func TestBakedControllers(t *testing.T) {
	ctx := context.Background()
	config, err := datasource.ParseDSN(os.Getenv("BAKED_CONTROLLER_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(os.Getenv("BAKED_CONNECTION"))
	if err := datasource.SetConfig(os.Getenv("BAKED_CONNECTION"), config); err != nil {
		t.Fatal(err)
	}
	tables := model.NewTables()
	users, articles, tags := tables.Users, tables.Articles, tables.Tags

	bob := &model.User{Username: "bob", Email: "bob@example.com", Password: "secret"}
	if ok, err := users.Save(ctx, bob); !ok || err != nil {
		t.Fatalf("bob: %v %v", ok, err)
	}
	for _, name := range []string{"go", "web"} {
		tag, _ := tags.NewEntity(ctx, map[string]any{"name": name})
		if ok, err := tags.Save(ctx, tag); !ok || err != nil {
			t.Fatalf("tag: %v %v", ok, err)
		}
	}

	files := fstest.MapFS{
		"layout/default.html":  {Data: []byte(` + "`{{fetch \"content\"}}`" + `)},
		"Articles/index.html":  {Data: []byte(` + "`{{range .articles.Items}}[{{.Title}} by {{.User.Username}}]{{end}}`" + `)},
		"Articles/view.html":   {Data: []byte(` + "`{{.article.Title}}|{{.article.User.Username}}|{{len .article.Tags}}|{{len .article.Comments}}`" + `)},
		"Articles/add.html":    {Data: []byte(` + "`add|{{range .users}}{{.Value}};{{end}}|{{range .tags}}{{.Value}};{{end}}`" + `)},
		"Articles/edit.html":   {Data: []byte(` + "`edit|{{.article.Title}}|{{len .article.Tags}}|{{range .users}}{{.Value}};{{end}}`" + `)},
		"Categories/add.html":  {Data: []byte(` + "`{{len .parentCategories}}`" + `)},
		"Categories/view.html": {Data: []byte(` + "`{{.category.Name}}|{{len .category.ChildCategories}}`" + `)},
	}
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	s := &site{routes: routes, factory: Register(controller.NewFactory().SetTemplates(view.NewTemplates(files, false)), tables)}

	body, code, _, _, err := s.do(t, http.MethodGet, "/articles/add", nil)
	if err != nil || code != 200 || body != "add|bob;|go;web;" {
		t.Fatalf("add form: %d %q %v", code, body, err)
	}
	body, code, _, flash, err := s.do(t, http.MethodPost, "/articles/add", url.Values{"user_id": {"1"}, "slug": {"x"}})
	if err != nil || code != 200 || body != "add|bob;|go;web;" || len(flash) != 1 ||
		flash[0].Message != "The article could not be saved. Please, try again." || flash[0].Element != "flash/error" {
		t.Fatalf("invalid add: %d %q %+v %v", code, body, flash, err)
	}
	_, code, location, flash, err := s.do(t, http.MethodPost, "/articles/add", url.Values{
		"user_id": {"1"}, "title": {"Hello"}, "slug": {"hello"}, "published": {"1"}, "tags[_ids][0]": {"1"}, "tags[_ids][1]": {"2"},
	})
	if err != nil || code != 302 || location != "/articles" || len(flash) != 1 ||
		flash[0].Message != "The article has been saved." || flash[0].Element != "flash/success" {
		t.Fatalf("add: %d %q %+v %v", code, location, flash, err)
	}
	if body, _, _, _, err = s.do(t, http.MethodGet, "/articles", nil); err != nil || body != "[Hello by bob]" {
		t.Fatalf("index: %q %v", body, err)
	}
	if body, _, _, _, err = s.do(t, http.MethodGet, "/articles/view/1", nil); err != nil || body != "Hello|bob|2|0" {
		t.Fatalf("view: %q %v", body, err)
	}
	for _, target := range []string{"/articles/view/9", "/articles/view/abc", "/articles/edit/9", "/categories/view/1"} {
		if _, _, _, _, err := s.do(t, http.MethodGet, target, nil); status(err) != 404 {
			t.Errorf("%s: %v, want a 404", target, err)
		}
	}
	if body, _, _, _, err = s.do(t, http.MethodGet, "/articles/edit/1", nil); err != nil || body != "edit|Hello|2|bob;" {
		t.Fatalf("edit form: %q %v", body, err)
	}
	_, code, location, flash, err = s.do(t, http.MethodPut, "/articles/edit/1", url.Values{"title": {"Hello again"}})
	if err != nil || code != 302 || location != "/articles" || len(flash) != 1 || flash[0].Message != "The article has been saved." {
		t.Fatalf("edit: %d %q %+v %v", code, location, flash, err)
	}
	if a, err := articles.Get(ctx, 1); err != nil || a.Title != "Hello again" {
		t.Fatalf("edited: %+v %v", a, err)
	}
	if _, _, _, _, err := s.do(t, http.MethodGet, "/articles/delete/1", nil); status(err) != 405 {
		t.Fatalf("delete by GET: %v, want a 405", err)
	}
	_, code, location, flash, err = s.do(t, http.MethodPost, "/articles/delete/1", url.Values{})
	if err != nil || code != 302 || location != "/articles" || len(flash) != 1 || flash[0].Message != "The article has been deleted." {
		t.Fatalf("delete: %d %q %+v %v", code, location, flash, err)
	}
	if ok, err := articles.Exists(ctx, map[string]any{"Articles.id": 1}); ok || err != nil {
		t.Fatalf("the article is still there: %v", err)
	}

	_, code, _, _, err = s.do(t, http.MethodPost, "/categories/add", url.Values{"name": {"Root"}})
	if err != nil || code != 302 {
		t.Fatalf("category: %d %v", code, err)
	}
	if body, _, _, _, err = s.do(t, http.MethodGet, "/categories/add", nil); err != nil || body != "1" {
		t.Fatalf("category form: %q %v", body, err)
	}
	if _, _, _, _, err = s.do(t, http.MethodPost, "/categories/add", url.Values{"name": {"Child"}, "parent_id": {"1"}}); err != nil {
		t.Fatal(err)
	}
	if body, _, _, _, err = s.do(t, http.MethodGet, "/categories/view/1", nil); err != nil || body != "Root|1" {
		t.Fatalf("category view: %q %v", body, err)
	}
}
`

// bakedPagesTest serves the baked controllers with the baked templates and
// checks what a browser gets on each page: the fields of the records with
// belongsTo keys as links to their targets, the links to each action and
// to the associated controllers, related records on the view page, and
// forms whose selects list the associated rows.
const bakedPagesTest = `package controller

import (
	"context"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/view"

	"example.com/baked/model"
)

func page(t *testing.T, s *site, method, target string, data url.Values, wants ...string) string {
	t.Helper()
	body, code, _, _, err := s.do(t, method, target, data)
	if err != nil || code != 200 {
		t.Fatalf("%s %s: %d %v", method, target, code, err)
	}
	for _, want := range wants {
		if !strings.Contains(body, want) {
			t.Errorf("%s %s lacks %q:\n%s", method, target, want, body)
		}
	}
	return body
}

func TestBakedPages(t *testing.T) {
	config, err := datasource.ParseDSN(os.Getenv("BAKED_PAGES_DSN"))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(os.Getenv("BAKED_CONNECTION"))
	if err := datasource.SetConfig(os.Getenv("BAKED_CONNECTION"), config); err != nil {
		t.Fatal(err)
	}
	tables := model.NewTables()

	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	s := &site{routes: routes, factory: Register(controller.NewFactory().SetTemplates(view.NewTemplates(os.DirFS("../templates"), false)), tables)}

	// Every page renders with no rows yet.
	for _, c := range []string{"articles", "categories", "comments", "profiles", "tags", "users"} {
		page(t, s, http.MethodGet, "/"+c, nil, "<th scope=\"col\" class=\"actions\">Actions</th>")
		page(t, s, http.MethodGet, "/"+c+"/add", nil, "<legend class=\"visually-hidden\">Add ")
	}

	page(t, s, http.MethodPost, "/users/add", url.Values{"email": {"bob"}},
		"<h1>Add User</h1>", "form-error", "type=\"password\"")
	bob := &model.User{Username: "bob", Email: "bob@example.com", Password: "secret"}
	if ok, err := tables.Users.Save(context.Background(), bob); !ok || err != nil {
		t.Fatalf("add bob: %v %v", ok, err)
	}
	for _, name := range []string{"go", "web"} {
		if _, code, _, _, err := s.do(t, http.MethodPost, "/tags/add", url.Values{"name": {name}}); err != nil || code != 302 {
			t.Fatalf("add tag: %d %v", code, err)
		}
	}
	page(t, s, http.MethodGet, "/articles/add", nil,
		"<select name=\"user_id\" id=\"user-id\" required=\"required\"><option value=\"1\">bob</option></select>",
		"<select name=\"tags[_ids][]\" multiple=\"multiple\" id=\"tags-ids\"><option value=\"1\">go</option><option value=\"2\">web</option></select>",
		"<textarea name=\"body\" id=\"body\">",
		"<input type=\"number\" name=\"price\" id=\"price\" step=\"any\">",
		"<a class=\"btn btn-outline-secondary\" href=\"/users\">List Users</a>")
	if _, code, _, _, err := s.do(t, http.MethodPost, "/articles/add", url.Values{
		"user_id": {"1"}, "title": {"Hello <b>"}, "slug": {"hello"}, "published": {"1"}, "price": {"9.5"}, "body": {"Words."}, "tags[_ids][0]": {"1"}, "tags[_ids][1]": {"2"},
	}); err != nil || code != 302 {
		t.Fatalf("add article: %d %v", code, err)
	}
	if _, code, _, _, err := s.do(t, http.MethodPost, "/comments/add", url.Values{"article_id": {"1"}, "body": {"Nice."}}); err != nil || code != 302 {
		t.Fatalf("add comment: %d %v", code, err)
	}

	index := page(t, s, http.MethodGet, "/articles", nil,
		"<td>Hello &lt;b&gt;</td>",
		"<td><a href=\"/users/view/1\">bob</a></td>",
		"<td>9.5</td>", "<td>true</td>",
		"<a class=\"btn btn-sm btn-outline-secondary\" href=\"/articles/view/1\">View</a>", "<a class=\"btn btn-sm btn-outline-primary\" href=\"/articles/edit/1\">Edit</a>",
		"action=\"/articles/delete/1\"",
		"href=\"/articles?sort=title&amp;direction=asc\"",
		"<a class=\"btn btn-sm btn-outline-secondary\" href=\"/comments/add\">New Comment</a>",
		"<ul class=\"pagination\">", "data-confirm-message=\"Are you sure you want to delete # 1?\"")
	if strings.Contains(index, "Words.") {
		t.Errorf("the index shows the text column:\n%s", index)
	}
	page(t, s, http.MethodGet, "/articles/view/1", nil,
		"<h1>Hello &lt;b&gt;</h1>",
		"<dt class=\"col-sm-3\">User</dt>\n\t<dd class=\"col-sm-9\"><a href=\"/users/view/1\">bob</a>&nbsp;</dd>",
		"<dd class=\"col-sm-9\">Words.&nbsp;</dd>",
		"<h2 class=\"h4\">Related Tags</h2>", "<td>go</td>", "href=\"/tags/view/2\">View</a>",
		"<h2 class=\"h4\">Related Comments</h2>", "<td>Nice.</td>", "href=\"/comments/edit/1\">Edit</a>")
	page(t, s, http.MethodGet, "/articles/edit/1", nil,
		"<h1>Edit Article</h1>", "value=\"Hello &lt;b&gt;\"",
		"<option value=\"1\" selected=\"selected\">go</option>",
		"action=\"/articles/delete/1\"")
	page(t, s, http.MethodGet, "/comments", nil, "<td><a href=\"/articles/view/1\">Hello &lt;b&gt;</a></td>", "<td></td>")
	page(t, s, http.MethodGet, "/comments/add", nil, "<select name=\"author_id\" id=\"author-id\"><option value=\"\"></option><option value=\"1\">bob</option></select>")
	users1 := page(t, s, http.MethodGet, "/users/view/1", nil, "<h1>bob</h1>", "<h2 class=\"h4\">Related Articles</h2>")
	if strings.Contains(users1, "secret") || strings.Contains(users1, "Password") {
		t.Errorf("the user's page shows the password:\n%s", users1)
	}

	if _, code, _, _, err := s.do(t, http.MethodPost, "/categories/add", url.Values{"name": {"Root"}}); err != nil || code != 302 {
		t.Fatalf("add category: %d %v", code, err)
	}
	page(t, s, http.MethodGet, "/categories/add", nil, "<select name=\"parent_id\" id=\"parent-id\"><option value=\"\"></option><option value=\"1\">Root</option></select>")
}
`

// tempModule writes files to a new module that requires this checkout of
// gocake and returns its directory.
func tempModule(t *testing.T, files map[string]string) string {
	t.Helper()
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	gomod, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	goVersion := regexp.MustCompile(`(?m)^go \S+$`).Find(gomod)
	gosum, err := os.ReadFile(filepath.Join(root, "go.sum"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	files["go.mod"] = "module example.com/baked\n\n" + string(goVersion) + "\n\nrequire github.com/gocake-dev/gocake v0.0.0\n\nreplace github.com/gocake-dev/gocake => " + root + "\n"
	files["go.sum"] = string(gosum)
	for file, content := range files {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// goRun runs `go vet ./...` and `go test ./...` in the module dir with env
// added to the environment; on a failure it lists the generated files.
func goRun(t *testing.T, dir string, env, generated []string) {
	t.Helper()
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	env = append(append(os.Environ(), "GOFLAGS=-mod=mod"), env...)
	for _, args := range [][]string{{"vet", "./..."}, {"test", "-count=1", "./..."}} {
		cmd := exec.Command(goBin, args...)
		cmd.Dir = dir
		cmd.Env = env
		if out, err := cmd.CombinedOutput(); err != nil {
			listing := ""
			for _, f := range generated {
				src, _ := os.ReadFile(f)
				listing += "\n--- " + filepath.Base(filepath.Dir(f)) + "/" + filepath.Base(f) + "\n" + string(src)
			}
			t.Fatalf("go %v: %v\n%s%s", args, err, out, listing)
		}
	}
}
