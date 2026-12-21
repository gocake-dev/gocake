package bake

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/console/consoletest"
)

// allApp is an application with the bake commands.
type allApp struct{}

func (allApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("bake model", NewModelCommand()).
		Add("bake controller", NewControllerCommand()).
		Add("bake template", NewTemplateCommand()).
		Add("bake all", NewAllCommand())
}

// runBakeAll runs `cake bake all <argv>` and returns the exit code, the
// output and the error.
func runBakeAll(t *testing.T, argv ...string) (int, string, error) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(allApp{}, "cake").Run(context.Background(), append([]string{"cake", "bake", "all"}, argv...), io)
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n"), err
}

// Without a name, bake all lists the tables, as AllCommand does; with
// one it bakes the table's model, controller and templates, and the
// wiring of both packages.
func TestAllCommand(t *testing.T) {
	name, _ := fixture(t)
	code, out, err := runBakeAll(t, "--connection", name)
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "Choose a table to generate from the following:\n- Articles") {
		t.Fatalf("listing: %d %v\n%s", code, err, out)
	}
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/app\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, err = runBakeAll(t, "Tags", "--connection", name,
		"--model-path", filepath.Join(dir, "model"), "--controller-path", filepath.Join(dir, "controller"), "--templates-path", filepath.Join(dir, "templates"))
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "Bake All complete.") {
		t.Fatalf("bake all Tags: %d %v\n%s", code, err, out)
	}
	for _, f := range []string{"model/tags_table.go", "model/tag_entity.go", "controller/tags_controller.go", "templates/Tags/index.html", "templates/Tags/view.html", "templates/Tags/add.html", "templates/Tags/edit.html", "webroot/css/style.css"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("%s: %v", f, err)
		}
	}
	// Tags belong to many articles, which are not baked yet: the model
	// package's wiring leaves Tags out and says why, and so the
	// controller, whose table is not in Tables, waits too.
	if !strings.Contains(out, "TagsTable is not wired: its Associate takes *ArticlesTable") ||
		!strings.Contains(out, "NewTagsController is not registered: example.com/app/model's Tables has no TagsTable") {
		t.Errorf("no warning about the missing Articles table:\n%s", out)
	}
	code, out, err = runBakeAll(t, "Articles", "--connection", name,
		"--model-path", filepath.Join(dir, "model"), "--controller-path", filepath.Join(dir, "controller"), "--templates-path", filepath.Join(dir, "templates"))
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("bake all Articles: %d %v\n%s", code, err, out)
	}
	// Articles need Users, Comments and Tags, so neither is wired yet.
	if _, err := os.Stat(filepath.Join(dir, "model", TablesFile)); err == nil {
		t.Errorf("tables.go was written with tables whose associations are not baked:\n%s", readFile(t, filepath.Join(dir, "model", TablesFile)))
	}
	code, out, err = runBakeAll(t, "Nope", "--connection", name, "--model-path", filepath.Join(dir, "model"))
	if err == nil || code == console.CodeSuccess {
		t.Fatalf("an unknown table: %d %v\n%s", code, err, out)
	}
}

// The scaffolded application of TestBakeAllReplacesScaffold: the
// controllers have no actions and no templates, the scaffold serves them.
// A scaffold is read-only and shows no association by default, so each
// controller opens what the baked pages it is compared with do: every
// write, every visible column, every association and every row of an
// association's target as a choice.
const scaffoldedController = `package controller

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/view"

	"example.com/baked/model"
)

// {{.Name}}Controller is scaffolded.
type {{.Name}}Controller struct {
	controller.BaseController
	*scaffold.Scaffold[model.{{.Entity}}]
}

// New{{.Name}}Controller returns the scaffolded controller.
func New{{.Name}}Controller(t *model.{{.Name}}Table) *{{.Name}}Controller {
	s := scaffold.New(t.Table)
	s.Writes = scaffold.AllowAllWrites
	s.AllowPublicWrites = true
	if columns, err := t.Columns(context.Background()); err == nil {
		for _, col := range columns {
			s.FormFields = append(s.FormFields, col.Name)
		}
	}
	for _, a := range t.Associations().All() {
		s.ReadAssociations = append(s.ReadAssociations, a.Name())
		if a.Type() == orm.ManyToMany {
			s.FormFields = append(s.FormFields, a.Property())
		}
	}
	s.AssociationOptions = func(ctx context.Context, _ controller.Controller, alias string) ([]view.Option, error) {
		a, err := t.GetAssociation(alias)
		if err != nil {
			return nil, err
		}
		rows, err := a.TargetTable().FindList(ctx)
		if err != nil {
			return nil, err
		}
		return scaffold.OptionsFromList(rows), nil
	}
	return &{{.Name}}Controller{Scaffold: s}
}
`

const bakedApp = `package app

import (
	"context"
	"os"

	"github.com/gocake-dev/gocake/bake"
	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	gocontroller "github.com/gocake-dev/gocake/controller"
	_ "github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"

	"example.com/baked/controller"
	"example.com/baked/model"
)

type Application struct {
	routes      *routing.RouteCollection
	controllers *gocontroller.Factory
}

func New() *Application {
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	factory := gocontroller.NewFactory().SetTemplates(view.NewTemplates(os.DirFS("templates"), false))
	return &Application{routes: routes, controllers: controller.Register(factory, model.NewTables())}
}

func (a *Application) Bootstrap(context.Context) error {
	utility.SetSalt("a salt that is long enough for the tests of baked code")
	config, err := datasource.ParseDSN(os.Getenv("DATABASE_URL"))
	if err != nil {
		return err
	}
	return datasource.SetConfig(os.Getenv("BAKED_CONNECTION"), config)
}

func (a *Application) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("server", command.NewServerCommand(a)).
		Add("bake model", bake.NewModelCommand()).
		Add("bake controller", bake.NewControllerCommand()).
		Add("bake template", bake.NewTemplateCommand()).
		Add("bake all", bake.NewAllCommand())
}

func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(routing.NewRoutingMiddleware(a.routes))
}

func (a *Application) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}
`

const bakedMain = `package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/gocake-dev/gocake/console"

	"example.com/baked/app"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := console.NewCommandRunner(app.New(), "cake").Run(ctx, os.Args, nil)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
	}
	os.Exit(code)
}
`

// seed is the data both versions of the application show.
var seed = []string{
	`INSERT INTO users (id, username, email, password, created, modified) VALUES (1, 'bob', 'bob@example.com', 'secret', '2024-01-02 03:04:05', '2024-01-02 03:04:05')`,
	`INSERT INTO profiles (id, user_id, bio) VALUES (1, 1, 'Likes Go.')`,
	`INSERT INTO articles (id, user_id, title, slug, body, price, rating, published, created, modified) VALUES (1, 1, 'Hello <b>', 'hello', 'Long words.', 9.5, 4.25, 1, '2024-02-03 04:05:06', '2024-02-03 04:05:06')`,
	`INSERT INTO comments (id, article_id, author_id, body, created) VALUES (1, 1, 1, 'Nice.', '2024-03-04 05:06:07')`,
	`INSERT INTO tags (id, name) VALUES (1, 'go'), (2, 'web')`,
	`INSERT INTO articles_tags (article_id, tag_id) VALUES (1, 1), (1, 2)`,
	`INSERT INTO categories (id, parent_id, name) VALUES (1, NULL, 'Root'), (2, 1, 'Child')`,
}

// seededValues are the values of seed as the pages print them, with
// whether the column is text (which a baked index leaves out).
var seededValues = map[string]bool{
	"bob": false, "bob@example.com": false, "Likes Go.": true, "Hello &lt;b&gt;": false, "hello": false,
	"Long words.": true, "9.5": false, "4.25": false, "Nice.": true, "go": false, "web": false,
	"Root": false, "Child": false, "2024-01-02 03:04:05": false, "2024-02-03 04:05:06": false, "2024-03-04 05:06:07": false,
}

// bakedControllers are the controllers of TestBakeAllReplacesScaffold,
// with their entities.
var bakedControllers = [][2]string{{"Articles", "Article"}, {"Categories", "Category"}, {"Comments", "Comment"}, {"Profiles", "Profile"}, {"Tags", "Tag"}, {"Users", "User"}}

// The story of bake all: an application scaffolds its controllers; `cake
// bake all` with the application's own binary turns each into code; the
// application, rebuilt, serves pages with the same fields, links and
// forms. Both versions are built with go build, started with `cake
// server` and asked for every page over HTTP. Where Bake's pages differ
// from the scaffold's by design (specs/bake.md), the comparison says so.
func TestBakeAllReplacesScaffold(t *testing.T) {
	name, dsn := fixture(t)
	conn := openConn(t, name)
	for _, stmt := range seed {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"app/app.go":                    bakedApp,
		"cmd/cake/main.go":              bakedMain,
		"templates/layout/default.html": `<main>{{fetch "content"}}</main>`,
	}
	for _, c := range bakedControllers {
		files["controller/"+strings.ToLower(c[0])+"_controller.go"] = strings.NewReplacer("{{.Name}}", c[0], "{{.Entity}}", c[1]).Replace(scaffoldedController)
	}
	dir := tempModule(t, files)
	// The scaffolded application's tables are baked; its controllers
	// are its own, wired by the wiring bake model and bake controller
	// write for the package.
	for _, c := range bakedControllers {
		if code, out := runBake(t, c[0], "--connection", name, "--path", filepath.Join(dir, "model")); code != console.CodeSuccess {
			t.Fatalf("bake model %s: %d\n%s", c[0], code, out)
		}
	}
	w, err := ControllersWiring(filepath.Join(dir, "controller"), "controller", "", "example.com/baked/model", filepath.Join(dir, "model"))
	if err != nil || len(w.Skipped) > 0 {
		t.Fatalf("controllers wiring: %v %v", err, w.Skipped)
	}
	if err := os.WriteFile(filepath.Join(dir, "controller", ControllersFile), w.Source, 0o600); err != nil {
		t.Fatal(err)
	}

	env := append(os.Environ(), "GOFLAGS=-mod=mod", "DATABASE_URL="+dsn, "BAKED_CONNECTION="+name)
	bin := filepath.Join(dir, "bin", "cake")
	build := func() {
		t.Helper()
		cmd := exec.Command(goBin, "build", "-o", bin, "./cmd/cake")
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("go build: %v\n%s", err, out)
		}
	}
	var paths []string
	for _, c := range bakedControllers {
		base := "/" + strings.ToLower(c[0])
		paths = append(paths, base, base+"/view/1", base+"/add", base+"/edit/1")
	}

	build()
	scaffolded := serve(t, dir, bin, env, paths)

	for _, c := range bakedControllers {
		cmd := exec.Command(bin, "bake", "all", c[0], "--force", "--connection", name)
		cmd.Dir, cmd.Env = dir, env
		if out, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(out), "Bake All complete.") {
			t.Fatalf("cake bake all %s: %v\n%s", c[0], err, out)
		}
	}
	if src := readFile(t, filepath.Join(dir, "controller", "articles_controller.go")); strings.Contains(src, "scaffold") {
		t.Fatalf("the articles controller is still scaffolded:\n%s", src)
	}
	build()
	baked := serve(t, dir, bin, env, paths)

	for _, p := range paths {
		comparePages(t, p, scaffolded[p], baked[p])
	}
}

// serve starts `cake server` on a free port, gets every path and stops
// the server.
func serve(t *testing.T, dir, bin string, env, paths []string) map[string]string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "server", "--host", "127.0.0.1", "--port", fmt.Sprint(port))
	cmd.Dir, cmd.Env = dir, env
	var log strings.Builder
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	get := func(p string) (int, string, error) {
		resp, err := client.Get(base + p)
		if err != nil {
			return 0, "", err
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body), err
	}
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		if _, _, err := get("/"); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not start:\n%s", log.String())
		}
	}
	pages := map[string]string{}
	for _, p := range paths {
		code, body, err := get(p)
		if err != nil || code != http.StatusOK {
			t.Fatalf("GET %s: %d %v\n%s\n%s", p, code, err, body, log.String())
		}
		pages[p] = body
	}
	return pages
}

var (
	htmlTag     = regexp.MustCompile(`<(/?)([a-zA-Z][a-zA-Z0-9]*)\b([^>]*)>`)
	classAttr   = regexp.MustCompile(`\bclass="([^"]*)"`)
	controlName = regexp.MustCompile(`<(?:input|select|textarea)\b[^>]*\bname="([^"_][^"]*)"`)
	optionTag   = regexp.MustCompile(`<option value="([^"]*)"[^>]*>([^<]*)</option>`)
	hrefAttr    = regexp.MustCompile(`href="([^"#?]*)[^"]*"`)
)

// comparePages checks that the baked page at path shows what the
// scaffolded one shows: the same seeded values (but the text columns,
// which Bake's index leaves out), the same form controls and select
// options, and every link of the scaffold's but those specs/bake.md
// says differ.
func comparePages(t *testing.T, path, scaffolded, baked string) {
	t.Helper()
	index := !strings.Contains(path[1:], "/")
	form := strings.Contains(path, "/add") || strings.Contains(path, "/edit/")
	shown := 0
	for value, text := range seededValues {
		shows := regexp.MustCompile(`[>"]\s*` + regexp.QuoteMeta(value) + `\s*[<"]`)
		if shows.MatchString(scaffolded) {
			shown++
		}
		if index && text {
			if shows.MatchString(baked) {
				t.Errorf("%s: the baked index shows the text %q", path, value)
			}
			continue
		}
		if shows.MatchString(scaffolded) && !shows.MatchString(baked) {
			t.Errorf("%s: the scaffold shows %q, the baked page does not:\n--- scaffolded\n%s\n--- baked\n%s", path, value, scaffolded, baked)
		}
	}
	if shown == 0 && !strings.HasSuffix(path, "/add") {
		t.Errorf("%s: the scaffolded page shows none of the seeded values, so there is nothing to compare:\n%s", path, scaffolded)
	}
	if form {
		// The scaffold has no control for a hidden field (the users'
		// password, json:"-"), since it cannot hash what it would
		// write; the baked form keeps one for the controller to hash.
		if s, b := matches(controlName, scaffolded, 1), slices.DeleteFunc(matches(controlName, baked, 1), func(c string) bool {
			return strings.HasPrefix(path, "/users/") && c == "password"
		}); !slices.Equal(s, b) {
			t.Errorf("%s: form controls %v, the scaffold's are %v", path, b, s)
		}
		// Bake gives a nullable key's select an empty choice
		// ('empty' => true); the scaffold's has none, so a parent or
		// an author once chosen could not be taken away.
		if s, b := options(scaffolded), slices.DeleteFunc(options(baked), func(o string) bool { return o == "=" }); !slices.Equal(s, b) {
			t.Errorf("%s: select options %v, the scaffold's are %v", path, b, s)
		}
	}
	links := matches(hrefAttr, baked, 1)
	for _, link := range matches(hrefAttr, scaffolded, 1) {
		// The scaffold names an associated controller after the
		// association, Bake after its target: /authors and
		// /parent-categories have no controller, /users and
		// /categories do.
		// Bake leaves out the List/New links of self-associations,
		// which would lead back to the controller's own pages.
		self := false
		for alias, target := range map[string]string{"/authors": "/users", "/parent-categories": "/categories", "/child-categories": "/categories"} {
			if rest, ok := strings.CutPrefix(link, alias); ok && (rest == "" || rest[0] == '/') {
				link = target + rest
				self = target == "/categories" && (rest == "" || rest == "/add")
			}
		}
		if self {
			continue
		}
		// Bake shows a hasOne as a row linking to its view; the
		// scaffold's Related panel also links to its edit page.
		if path == "/users/view/1" && link == "/profiles/edit/1" {
			continue
		}
		if !slices.Contains(links, link) {
			t.Errorf("%s: the scaffold links to %s, the baked page does not (links %v)", path, link, links)
		}
	}
	// The same markup: every element path of one page is in the other,
	// but where the pages differ by design (above): categories have only
	// self-associations, so Bake's index has no Related links; a hasOne
	// is a linked row of the user's fields, not the scaffold's panel; the
	// scaffold's users form has no password control.
	allowed := map[string][]string{
		"/categories": {"main > div.actions"},
		"/users/view/1": {"main > div.mb-4.related > dl.row", "main > div.mb-4.related > div.actions > a.btn.btn-outline-primary.btn-sm",
			"main > div.users.view > dl.row > dd.col-sm-9 > a"},
		"/users/add":    {"main > div.form.users > form > fieldset > div.input.password"},
		"/users/edit/1": {"main > div.form.users > form > fieldset > div.input.password"},
	}
	differs := func(e string) bool {
		return slices.ContainsFunc(allowed[path], func(p string) bool { return strings.HasPrefix(e, p) })
	}
	s, b := skeleton(scaffolded), skeleton(baked)
	for _, e := range s {
		if !slices.Contains(b, e) && !differs(e) {
			t.Errorf("%s: the scaffold has %s, the baked page has not", path, e)
		}
	}
	for _, e := range b {
		if !slices.Contains(s, e) && !differs(e) {
			t.Errorf("%s: the baked page has %s, the scaffold has not", path, e)
		}
	}
	if len(s) < 10 {
		t.Errorf("%s: the scaffolded page has too little markup to compare: %v", path, s)
	}
}

// skeleton returns the structure of a page: for every element, the path
// of tag names and classes (sorted) from the outermost element down to
// it, as "div.index > div.table-responsive > table.align-middle.table",
// sorted and distinct. Two pages with the same skeleton use the same
// markup, whatever their texts, attributes and number of rows.
func skeleton(page string) []string {
	var stack, out []string
	void := map[string]bool{"input": true, "br": true, "hr": true, "img": true, "meta": true, "link": true}
	for _, m := range htmlTag.FindAllStringSubmatch(page, -1) {
		tag := strings.ToLower(m[2])
		if m[1] == "/" {
			for i := len(stack) - 1; i >= 0; i-- {
				if stack[i] == tag || strings.HasPrefix(stack[i], tag+".") {
					stack = stack[:i]
					break
				}
			}
			continue
		}
		el := tag
		if c := classAttr.FindStringSubmatch(m[3]); c != nil {
			classes := strings.Fields(c[1])
			slices.Sort(classes)
			el = strings.Join(append([]string{tag}, classes...), ".")
		}
		out = append(out, strings.Join(append(slices.Clone(stack), el), " > "))
		if !void[tag] && !strings.HasSuffix(m[3], "/") {
			stack = append(stack, el)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// matches returns the sorted, distinct submatches n of re in s.
func matches(re *regexp.Regexp, s string, n int) []string {
	var out []string
	for _, m := range re.FindAllStringSubmatch(s, -1) {
		out = append(out, m[n])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// options returns the select options of a page as "value=label", sorted.
func options(s string) []string {
	var out []string
	for _, m := range optionTag.FindAllStringSubmatch(s, -1) {
		out = append(out, m[1]+"="+m[2])
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// The Translate behavior keeps an articles' translations in
// articles_translations, which belongs to the articles' model: bake all
// does not offer it as a table of its own, as
// TableScanner::removeShadowTranslationTables, while a *_translations
// table without its base table is an ordinary table.
func TestAllCommandSkipsShadowTranslationTables(t *testing.T) {
	name, _ := fixture(t)
	conn := openConn(t, name)
	for _, stmt := range []string{
		`CREATE TABLE articles_translations (id INTEGER NOT NULL, locale VARCHAR(6) NOT NULL, title VARCHAR(255), PRIMARY KEY (id, locale))`,
		`CREATE TABLE notes_translations (id INTEGER PRIMARY KEY AUTOINCREMENT, body TEXT)`,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	code, out, err := runBakeAll(t, "--connection", name)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("listing: %d %v\n%s", code, err, out)
	}
	if strings.Contains(out, "- ArticlesTranslations") || !strings.Contains(out, "- NotesTranslations") || !strings.Contains(out, "- Articles\n") {
		t.Errorf("listing:\n%s", out)
	}
	// A table removed as a shadow no longer counts as a base (PHP unsets
	// as it goes): users_translations_translations stays.
	got := RemoveShadowTranslationTables([]string{"_translations", "articles", "articles_translations", "i18n_translations", "users", "users_translations", "users_translations_translations"})
	want := []string{"_translations", "articles", "i18n_translations", "users", "users_translations_translations"}
	if !slices.Equal(got, want) {
		t.Errorf("RemoveShadowTranslationTables = %q, want %q", got, want)
	}
}
