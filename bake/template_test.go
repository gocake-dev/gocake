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

// templateApp is an application with the bake template command.
type templateApp struct{}

func (templateApp) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.Add("bake template", NewTemplateCommand())
}

// runBakeTemplate runs `cake bake template <argv>` and returns the exit
// code, the output and the error.
func runBakeTemplate(t *testing.T, argv ...string) (int, string, error) {
	t.Helper()
	out, errOut := consoletest.NewStubOutput(), consoletest.NewStubOutput()
	io := console.NewConsoleIo(out, errOut, nil)
	code, err := console.NewCommandRunner(templateApp{}, "cake").Run(context.Background(), append([]string{"cake", "bake", "template"}, argv...), io)
	return code, strings.Join(append(out.Messages(), errOut.Messages()...), "\n"), err
}

// readFile returns a file's content.
func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// Without a template, bake template writes the four pages of the
// controller under templates/<Controller>; the pages read the view
// variables the baked controller sets, link to their own actions and to
// the associated controllers, and the forms make selects of the lists.
func TestTemplateCommandWritesThePages(t *testing.T) {
	name, _ := fixture(t)
	dir := t.TempDir()
	code, out, err := runBakeTemplate(t, "Articles", "--connection", name, "--path", dir)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	pages := map[string]string{}
	for _, page := range TemplateActions() {
		pages[page] = readFile(t, filepath.Join(dir, "Articles", page+".html"))
		if !strings.Contains(out, "Baking `"+page+"` view template file...") {
			t.Errorf("output lacks %s:\n%s", page, out)
		}
	}
	for page, wants := range map[string][]string{
		"index": {
			`<a class="btn btn-primary" href="/articles/add">New Article</a>`,
			`<table class="table table-striped align-middle">`,
			`{{(paginator).Sort "user_id"}}`,
			`{{- range $article := .articles.Items}}`,
			`<td>{{with $article.User}}<a href="/users/view/{{.ID}}">{{.Username}}</a>{{end}}</td>`,
			`<td>{{with $article.Price}}{{.}}{{end}}</td>`,
			`<td>{{$article.Published}}</td>`,
			`<td>{{with $article.Created}}{{.Format "2006-01-02 15:04:05"}}{{end}}</td>`,
			`<a class="btn btn-sm btn-outline-primary" href="/articles/edit/{{$article.ID}}">Edit</a>`,
			`{{(form).PostButton "Delete" (printf "/articles/delete/%v" $article.ID) "confirm" (printf "Are you sure you want to delete # %v?" $article.ID) "form.class" "d-inline" "class" "btn btn-sm btn-outline-danger"}}`,
			`{{(paginator).Numbers}}`,
			`{{(paginator).Next "next >"}}`,
			`<a class="btn btn-sm btn-outline-secondary" href="/users">List Users</a>`,
			`<a class="btn btn-sm btn-outline-secondary" href="/tags/add">New Tag</a>`,
		},
		"view": {
			`{{- $article := .article}}`,
			`<h1>{{$article.Title}}</h1>`,
			"<dt class=\"col-sm-3\">User</dt>\n\t<dd class=\"col-sm-9\">{{with $article.User}}",
			`<dt class="col-sm-3">Rating</dt>`,
			"<dt class=\"col-sm-3\">Body</dt>\n\t<dd class=\"col-sm-9\">{{with $article.Body}}{{.}}{{end}}&nbsp;</dd>",
			`<h2 class="h4">Related Tags</h2>`,
			`{{- range $tag := $article.Tags}}`,
			`<a class="btn btn-sm btn-outline-secondary" href="/comments/view/{{$comment.ID}}">View</a>`,
			`<a class="btn btn-sm btn-outline-secondary" href="/comments/add">New Comment</a>`,
			`<a class="btn btn-primary" href="/articles/edit/{{$article.ID}}">Edit Article</a>`,
		},
		"add": {
			`<h1>Add Article</h1>`,
			`<legend class="visually-hidden">Add Article</legend>`,
			`{{(form).Create $article}}`,
			`{{(form).Control "user_id" "options" .users "required" true}}`,
			`{{(form).Control "body" "type" "textarea"}}`,
			`{{(form).Control "price" "type" "number" "step" "any"}}`,
			`{{(form).Control "tags._ids" "options" .tags}}`,
			`{{(form).Submit "Submit"}}`,
		},
		"edit": {
			`<legend class="visually-hidden">Edit Article</legend>`,
			`{{(form).PostButton "Delete" (printf "/articles/delete/%v" $article.ID) "confirm"`,
		},
	} {
		for _, want := range wants {
			if !strings.Contains(pages[page], want) {
				t.Errorf("%s lacks %q:\n%s", page, want, pages[page])
			}
		}
	}
	// Bake leaves text columns out of the index, the key and timestamps
	// out of the forms, and the junction's hasMany out of the view.
	for page, unwanted := range map[string][]string{
		"index": {`Sort "body"`},
		"add":   {`"id"`, `"created"`, `"modified"`, "PostButton", "PostLink"},
		"view":  {"ArticlesTags", "Articles Tags"},
	} {
		for _, u := range unwanted {
			if strings.Contains(pages[page], u) {
				t.Errorf("%s has %q:\n%s", page, u, pages[page])
			}
		}
	}
}

// Hidden fields (password) stay out of index and view but are in the
// forms; a nullable belongsTo key gets an empty first choice; a
// self-association reads its list from the alias's variable and is not a
// navigation link.
func TestTemplateFieldsAndLists(t *testing.T) {
	s := scanner(t)
	users := &Templates{Name: "Users", Model: model(t, s, "Users", ModelOptions{}), ModelPkg: "model",
		Targets: map[string]*Model{"Profiles": model(t, s, "Profiles", ModelOptions{}), "Articles": model(t, s, "Articles", ModelOptions{})}}
	for _, page := range []string{"index", "view"} {
		src, err := users.Source(page)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "Password") || strings.Contains(string(src), "password") {
			t.Errorf("%s shows the password:\n%s", page, src)
		}
	}
	src, err := users.Source("add")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `{{(form).Control "password" "required" true "maxlength" "255"}}`) {
		t.Errorf("the form has no password:\n%s", src)
	}
	view, err := users.Source("view")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(view), "<dt class=\"col-sm-3\">Profile</dt>\n\t<dd class=\"col-sm-9\">{{with $user.Profile}}<a href=\"/profiles/view/{{.ID}}\">{{.ID}}</a>{{end}}&nbsp;</dd>") {
		t.Errorf("the hasOne profile is not linked:\n%s", view)
	}

	comments := &Templates{Name: "Comments", Model: model(t, s, "Comments", ModelOptions{}), ModelPkg: "model",
		Targets: map[string]*Model{"Articles": model(t, s, "Articles", ModelOptions{}), "Users": model(t, s, "Users", ModelOptions{})}}
	src, err = comments.Source("edit")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `{{(form).Control "author_id" "options" .authors "empty" "true"}}`) {
		t.Errorf("nullable author_id:\n%s", src)
	}
	categories := &Templates{Name: "Categories", Prefix: "Admin", Model: model(t, s, "Categories", ModelOptions{}), ModelPkg: "model"}
	src, err = categories.Source("add")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), `{{(form).Control "parent_id" "options" .parentCategories "empty" "true"}}`) ||
		!strings.Contains(string(src), `<a class="btn btn-outline-secondary" href="/admin/categories">List Categories</a>`) ||
		strings.Contains(string(src), "List Parent") {
		t.Errorf("categories form:\n%s", src)
	}
	if dir, err := categories.Dir(); err != nil || dir != "Admin/Categories" {
		t.Errorf("Dir() = %q, %v", dir, err)
	}
	if _, err := categories.Source("delete"); !errors.Is(err, ErrBake) {
		t.Errorf("a delete template: %v", err)
	}
	if _, err := comments.Source("view"); err != nil {
		t.Fatal(err)
	}
	noTargets := &Templates{Name: "Comments", Model: comments.Model, ModelPkg: "model"}
	if _, err := noTargets.Source("index"); !errors.Is(err, ErrBake) {
		t.Errorf("a target without its model: %v", err)
	}
}

// One template can be baked on its own, and under another file name;
// --index-columns limits the index; without a name the command lists the
// tables.
func TestTemplateCommandOneTemplate(t *testing.T) {
	name, _ := fixture(t)
	dir := t.TempDir()
	code, out, err := runBakeTemplate(t, "Tags", "index", "my_tags", "--connection", name, "--path", dir, "--prefix", "Admin", "--index-columns", "1")
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	src := readFile(t, filepath.Join(dir, "Admin", "Tags", "my_tags.html"))
	if !strings.Contains(src, `{{(paginator).Sort "id"}}`) || strings.Contains(src, `Sort "name"`) ||
		!strings.Contains(src, `<a class="btn btn-sm btn-outline-secondary" href="/admin/tags/view/{{$tag.ID}}">View</a>`) {
		t.Errorf("my_tags.html:\n%s", src)
	}
	entries, _ := os.ReadDir(filepath.Join(dir, "Admin", "Tags"))
	if len(entries) != 1 {
		t.Errorf("wrote %v", entries)
	}
	if _, _, err := runBakeTemplate(t, "Tags", "delete", "--connection", name, "--path", dir); !errors.Is(err, ErrBake) {
		t.Errorf("a delete template: %v", err)
	}
	if _, _, err := runBakeTemplate(t, "Tags", "--connection", name, "--path", dir, "--index-columns", "x"); !errors.Is(err, ErrBake) {
		t.Errorf("--index-columns x: %v", err)
	}
	code, out, err = runBakeTemplate(t, "--connection", name)
	if err != nil || code != console.CodeSuccess || !strings.Contains(out, "Possible tables to bake view templates for based on your current database:") || !strings.Contains(out, "- Tags") {
		t.Errorf("listing: %d %v\n%s", code, err, out)
	}
}

// An order's lines are keyed (order_id, line_no). Bake reads an
// association target's key as an array (AssociationFilter) and its
// templates use the first column, so the order's pages are written, the
// related lines linking by order_id, instead of failing because the
// target has no single-column key.
func TestTemplateCompositeKeyTarget(t *testing.T) {
	name, _ := fixture(t)
	conn := openConn(t, name)
	for _, stmt := range []string{
		`CREATE TABLE orders (id INTEGER PRIMARY KEY AUTOINCREMENT, reference VARCHAR(20) NOT NULL)`,
		`CREATE TABLE order_lines (order_id INTEGER NOT NULL REFERENCES orders (id), line_no INTEGER NOT NULL, quantity INTEGER NOT NULL, PRIMARY KEY (order_id, line_no))`,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	dir := t.TempDir()
	code, out, err := runBakeTemplate(t, "Orders", "--connection", name, "--path", dir)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	for _, page := range TemplateActions() {
		readFile(t, filepath.Join(dir, "Orders", page+".html"))
	}
	view := readFile(t, filepath.Join(dir, "Orders", "view.html"))
	for _, want := range []string{`<h2 class="h4">Related Order Lines</h2>`, `href="/order-lines/view/{{$orderLine.OrderID}}">View</a>`, `<th scope="col">Line No</th>`} {
		if !strings.Contains(view, want) {
			t.Errorf("view lacks %q:\n%s", want, view)
		}
	}
	// The target's own model is still refused: the ORM needs one key.
	s, err := NewScanner(conn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Model(context.Background(), "OrderLines", ModelOptions{}); !errors.Is(err, ErrBake) {
		t.Errorf("OrderLines model: %v", err)
	}
}

// A new application gets the default look's theme stylesheet with its
// first baked pages: webroot/css/style.css next to the templates
// directory, setting Bootstrap's variables for light and dark. The file
// is the application's from then on, so later bakes, even with --force,
// leave it alone while they rewrite the pages.
func TestTemplateCommandWritesTheThemeStylesheetOnce(t *testing.T) {
	name, _ := fixture(t)
	app := t.TempDir()
	templatesDir := filepath.Join(app, "templates")
	code, out, err := runBakeTemplate(t, "Tags", "--connection", name, "--path", templatesDir)
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("exit %d, %v:\n%s", code, err, out)
	}
	stylesheet := filepath.Join(app, "webroot", "css", "style.css")
	css := readFile(t, stylesheet)
	for _, want := range []string{":root {", "--bs-primary:", "--bs-link-color:", "@media (prefers-color-scheme: dark) {", "--bs-body-bg:"} {
		if !strings.Contains(css, want) {
			t.Errorf("style.css lacks %q:\n%s", want, css)
		}
	}
	if !strings.Contains(out, "Baking the theme stylesheet...") {
		t.Errorf("output does not mention the stylesheet:\n%s", out)
	}

	const own = ":root { --bs-primary: #800000; }\n"
	if err := os.WriteFile(stylesheet, []byte(own), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, err = runBakeTemplate(t, "Tags", "--connection", name, "--path", templatesDir, "--force")
	if err != nil || code != console.CodeSuccess {
		t.Fatalf("second bake: exit %d, %v:\n%s", code, err, out)
	}
	if got := readFile(t, stylesheet); got != own {
		t.Errorf("the second bake changed the stylesheet:\n%s", got)
	}
	if strings.Contains(out, "theme stylesheet") || !strings.Contains(out, "Baking `index` view template file...") {
		t.Errorf("second bake output:\n%s", out)
	}

	// --webroot names another directory; one template is enough to get it.
	other := filepath.Join(t.TempDir(), "public")
	if code, out, err := runBakeTemplate(t, "Tags", "index", "--connection", name, "--path", templatesDir, "--force", "--webroot", other); err != nil || code != console.CodeSuccess {
		t.Fatalf("--webroot: exit %d, %v:\n%s", code, err, out)
	}
	if got := readFile(t, filepath.Join(other, "css", "style.css")); got != css {
		t.Errorf("--webroot wrote:\n%s", got)
	}
}
