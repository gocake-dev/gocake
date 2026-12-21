package scaffold_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/datasource/paging"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/scaffold"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/validation"
	"github.com/gocake-dev/gocake/view"
)

// ScaffoldMock is a row of CakePHP 2's scaffold test fixture.
type ScaffoldMock struct {
	orm.Entity
	ID        int
	UserID    *int
	Title     string
	Body      *string
	Published *string
	Created   *time.Time
	Updated   *time.Time
	// The associations, which associatedFixture adds.
	User     *ScaffoldUser
	Comments []ScaffoldComment
	Tags     []ScaffoldTag
	// Editor is TestScaffoldAssociationVariables' plugin association.
	Editor *ScaffoldUser
}

// ScaffoldUser, ScaffoldComment and ScaffoldTag are the associated rows
// of CakePHP 2's fixture: a mock belongs to a user, has many comments and
// belongs to many tags.
type ScaffoldUser struct {
	orm.Entity
	ID       int
	User     string
	Password string
}

type ScaffoldComment struct {
	orm.Entity
	ID        int
	ArticleID int
	Comment   string
}

type ScaffoldTag struct {
	orm.Entity
	ID  int
	Tag string
}

func (ScaffoldMock) Accessible() map[string]bool {
	return map[string]bool{"title": true, "body": true, "user_id": true, "published": true, "tags": true}
}

// ScaffoldMockController is scaffolded and defines one action itself.
type ScaffoldMockController struct {
	controller.BaseController
	*scaffold.Scaffold[ScaffoldMock]
}

// Edit is the controller's own action, which wins over the scaffold's.
func (c *ScaffoldMockController) Edit(_ context.Context, id string) error {
	if id == "own" {
		c.DisableAutoRender()
		c.Response().SetBody("own edit")
		return nil
	}
	return nil
}

// fixture creates the scaffold_mocks table with two rows on a fresh
// SQLite database (the scaffold reads the schema through the schema
// dialect, which only SQLite has until DB-01 and DB-02) and returns the
// table.
func fixture(t *testing.T) *orm.Table[ScaffoldMock] {
	t.Helper()
	name := "scaffold_" + strings.ReplaceAll(t.Name(), "/", "_")
	config, err := datasource.ParseDSN(testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	if err := datasource.SetConfig(name, config); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	conn := c.(*database.Connection)
	for _, stmt := range []string{
		"CREATE TABLE scaffold_mocks (id INTEGER PRIMARY KEY AUTOINCREMENT, user_id INTEGER, title VARCHAR(255) NOT NULL, body TEXT, published CHAR(1), created DATETIME, updated DATETIME)",
		"INSERT INTO scaffold_mocks (user_id, title, body, published) VALUES (1, 'First Article', 'First Article Body', 'Y')",
		"INSERT INTO scaffold_mocks (user_id, title, body, published) VALUES (3, 'Second <b>Article</b>', 'Second Article Body', 'Y')",
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	table := orm.NewTable[ScaffoldMock](orm.TableConfig{Alias: "ScaffoldMock", Table: "scaffold_mocks", Connection: name})
	v := validation.NewValidator()
	v.RequirePresence("title", validation.On(validation.OnCreate)).NotEmptyString("title")
	table.SetValidator(orm.DefaultValidator, v)
	return table
}

// site is an application with routes to the scaffolded controller, a
// layout and a flash element; extra templates are added to it.
type site struct {
	routes    *routing.RouteCollection
	factory   *controller.Factory
	templates *view.Templates
}

func newSite(t *testing.T, table *orm.Table[ScaffoldMock], extra fstest.MapFS) *site {
	t.Helper()
	return newSiteWith(t, extra, func() controller.Controller {
		return &ScaffoldMockController{Scaffold: opened(t, table, scaffold.New(table))}
	})
}

// newSiteWith is newSite with the "ScaffoldMock" controller made by
// newController.
func newSiteWith(t *testing.T, extra fstest.MapFS, newController func() controller.Controller) *site {
	t.Helper()
	files := fstest.MapFS{
		"layout/default.html":        {Data: []byte(`<title>{{fetch "title"}}</title>{{(flash).Render "flash"}}{{fetch "content"}}`)},
		"element/flash/default.html": {Data: []byte(`<div class="message">{{.message}}</div>`)},
		"element/flash/success.html": {Data: []byte(`<div class="message success">{{.message}}</div>`)},
		"element/flash/error.html":   {Data: []byte(`<div class="message error">{{.message}}</div>`)},
	}
	for k, v := range extra {
		files[k] = v
	}
	routes := routing.NewRouteCollection()
	routing.NewRouteBuilder(routes, "/", nil).SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	templates := view.NewTemplates(files, false)
	factory := controller.NewFactory().
		SetTemplates(templates).
		Register("ScaffoldMock", newController)
	return &site{routes: routes, factory: factory, templates: templates}
}

// do sends a request with form data (nil for none) and returns the
// response, the request that was handled and the error.
func (s *site) do(t *testing.T, method, target string, data url.Values) (*cakehttp.Response, *cakehttp.ServerRequest, error) {
	t.Helper()
	var body *strings.Reader
	if data != nil {
		body = strings.NewReader(data.Encode())
	} else {
		body = strings.NewReader("")
	}
	hr := httptest.NewRequest(method, target, body)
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
	return resp, handled, err
}

func status(err error) int {
	if c, ok := errors.AsType[cakehttp.StatusCoder](err); ok {
		return c.StatusCode()
	}
	return 0
}

// The variables every scaffold page gets are CakePHP 2's, derived from
// the table and the controller as Scaffold::__construct derives them.
// Ports: Scaffold/Controller/ScaffoldTest::testScaffoldVariableSetting
func TestScaffoldVariables(t *testing.T) {
	s := newSite(t, fixture(t), fstest.MapFS{
		"ScaffoldMock/scaffold.index.html": {Data: []byte(
			`{{.title_for_layout}}|{{.singularHumanName}}|{{.pluralHumanName}}|{{.modelClass}}|{{.primaryKey}}|{{.singularVar}}|{{.pluralVar}}|{{.scaffoldFields}}|{{.scaffoldURL}}`)},
	})
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/list", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "Scaffold Mock|Scaffold Mock|Scaffold Mock|ScaffoldMock|id|scaffoldMock|scaffoldMock|[id user_id title body published created updated]|/scaffold-mock"
	if got := string(resp.Body()); !strings.Contains(got, want) {
		t.Errorf("body = %q, want it to contain %q", got, want)
	}
}

// A successful save tells the user with a flash message and goes back
// to the index; CakePHP 2's message names the model's human name.
//
// Ports: Scaffold/Controller/ScaffoldTest::testScaffoldFlashMessages
func TestScaffoldFlashMessages(t *testing.T) {
	table := fixture(t)
	s := newSite(t, table, nil)
	resp, req, err := s.do(t, http.MethodPost, "/scaffold-mock/update/1", url.Values{"title": {"New title"}, "body": {"new body"}})
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode() != http.StatusFound || resp.Header().Get("Location") != "/scaffold-mock" {
		t.Fatalf("status %d, Location %q", resp.StatusCode(), resp.Header().Get("Location"))
	}
	messages := req.Flash().Consume("flash")
	if len(messages) != 1 || messages[0].Message != "The Scaffold Mock has been updated" || messages[0].Element != "flash/success" {
		t.Fatalf("flash = %+v", messages)
	}
	got, err := table.Get(context.Background(), 1)
	if err != nil || got.Title != "New title" || got.Body == nil || *got.Body != "new body" {
		t.Fatalf("saved = %+v, %v", got, err)
	}
}

// The index lists every column, escaped, with view, edit and POST-only
// delete links per record; add creates a record from the form, and an
// invalid one shows the form again with "Please correct errors below.".
func TestScaffoldPages(t *testing.T) {
	table := fixture(t)
	s := newSite(t, table, nil)
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock?sort=id&direction=desc", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		`<h1 class="mb-0">Scaffold Mock</h1>`, "Second &lt;b&gt;Article&lt;/b&gt;", `href="/scaffold-mock/view/2"`, `href="/scaffold-mock/edit/2"`,
		`action="/scaffold-mock/delete/2"`, `href="/scaffold-mock/add">New Scaffold Mock</a>`, ">User</a>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("index should contain %q", want)
		}
	}
	if strings.Index(body, "Second &lt;b&gt;") > strings.Index(body, "First Article") {
		t.Error("the index should honour ?sort=id&direction=desc")
	}

	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock/add", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`name="title"`, `<textarea name="body"`, `type="number" name="user_id"`, "Add Scaffold Mock</legend>"} {
		if !strings.Contains(string(resp.Body()), want) {
			t.Errorf("add form should contain %q:\n%s", want, string(resp.Body()))
		}
	}
	for _, unwanted := range []string{`name="id"`, `name="created"`, `name="updated"`} {
		if strings.Contains(string(resp.Body()), unwanted) {
			t.Errorf("add form should leave out %s", unwanted)
		}
	}

	resp, _, err = s.do(t, http.MethodPost, "/scaffold-mock/add", url.Values{"title": {""}})
	if err != nil || resp.StatusCode() != http.StatusOK {
		t.Fatalf("invalid add: %v, %v", resp, err)
	}
	if !strings.Contains(string(resp.Body()), "Please correct errors below.") || !strings.Contains(string(resp.Body()), "error-message") {
		t.Errorf("an invalid record shows the form again with the errors:\n%s", string(resp.Body()))
	}
	resp, _, err = s.do(t, http.MethodPost, "/scaffold-mock/create", url.Values{"title": {"Third"}})
	if err != nil || resp.StatusCode() != http.StatusFound {
		t.Fatalf("add: %d %s, %v", resp.StatusCode(), resp.Body(), err)
	}
	if n, _ := table.Find().Count(context.Background()); n != 3 {
		t.Errorf("want 3 records after the add, got %d", n)
	}

	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock/view/2", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<h1>View Scaffold Mock</h1>", `<dt class="col-sm-3">User Id</dt>`, "Second Article Body", "Delete Scaffold Mock"} {
		if !strings.Contains(string(resp.Body()), want) {
			t.Errorf("view should contain %q:\n%s", want, string(resp.Body()))
		}
	}
}

// Missing records, keys that cannot be keys, and GET deletes are client
// errors; a delete by POST removes the record.
func TestScaffoldErrorsAndDelete(t *testing.T) {
	table := fixture(t)
	s := newSite(t, table, nil)
	for _, tc := range []struct {
		method, target string
		want           int
	}{
		{http.MethodGet, "/scaffold-mock/view/99", http.StatusNotFound},
		{http.MethodGet, "/scaffold-mock/view/abc", http.StatusNotFound},
		{http.MethodGet, "/scaffold-mock/view", http.StatusNotFound},
		{http.MethodGet, "/scaffold-mock/update/99", http.StatusNotFound},
		{http.MethodGet, "/scaffold-mock/delete/1", http.StatusMethodNotAllowed},
		{http.MethodPost, "/scaffold-mock/delete/99", http.StatusNotFound},
		{http.MethodGet, "/scaffold-mock/nosuchaction", http.StatusNotFound},
	} {
		if _, _, err := s.do(t, tc.method, tc.target, url.Values{}); status(err) != tc.want {
			t.Errorf("%s %s: %v, want %d", tc.method, tc.target, err, tc.want)
		}
	}
	resp, req, err := s.do(t, http.MethodPost, "/scaffold-mock/delete/1", url.Values{})
	if err != nil || resp.StatusCode() != http.StatusFound {
		t.Fatalf("delete: %v, %v", resp, err)
	}
	if m := req.Flash().Consume("flash"); len(m) != 1 || m[0].Message != "The ScaffoldMock with id: 1 has been deleted." {
		t.Errorf("flash = %+v", m)
	}
	if ok, _ := table.Exists(context.Background(), map[string]any{"id": 1}); ok {
		t.Error("the record should be gone")
	}
}

// Templates are looked up per controller (scaffold.<page>), then for the
// application (Scaffolds/<page>), then in the framework; add and edit
// share the form. An action the controller defines wins.
func TestScaffoldTemplateLookup(t *testing.T) {
	table := fixture(t)
	s := newSite(t, table, fstest.MapFS{
		"ScaffoldMock/scaffold.view.html": {Data: []byte(`controller view`)},
		"Scaffolds/view.html":             {Data: []byte(`app view`)},
		"Scaffolds/form.html":             {Data: []byte(`app form {{.scaffoldAction}}`)},
	})
	for target, want := range map[string]string{
		"/scaffold-mock/view/1": "controller view",
		"/scaffold-mock/add":    "app form add",
		"/scaffold-mock/index":  `<h1 class="mb-0">Scaffold Mock</h1>`,
	} {
		resp, _, err := s.do(t, http.MethodGet, target, nil)
		if err != nil {
			t.Fatalf("%s: %v", target, err)
		}
		if !strings.Contains(string(resp.Body()), want) {
			t.Errorf("%s: body %q, want %q", target, string(resp.Body()), want)
		}
	}
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/edit/own", nil)
	if err != nil || string(resp.Body()) != "own edit" {
		t.Errorf("the controller's own action should win: %v, %v", resp, err)
	}
	// With any other id, the controller's Edit renders its own
	// template, which this application lacks: the scaffold stays out.
	if _, _, err := s.do(t, http.MethodGet, "/scaffold-mock/edit/1", nil); !errors.Is(err, view.ErrMissingTemplate) {
		t.Errorf("edit/1: %v, want the controller's missing template", err)
	}
}

// associatedFixture is fixture with CakePHP 2's associations: the mocks
// belong to scaffold_users, have many scaffold_comments and belong to
// many scaffold_tags through scaffold_mocks_scaffold_tags.
func associatedFixture(t *testing.T) *orm.Table[ScaffoldMock] {
	t.Helper()
	table := fixture(t)
	name := "scaffold_" + strings.ReplaceAll(t.Name(), "/", "_")
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE scaffold_users (id INTEGER PRIMARY KEY AUTOINCREMENT, user VARCHAR(255) NOT NULL, password VARCHAR(255) NOT NULL)",
		"INSERT INTO scaffold_users (id, user, password) VALUES (1, 'mariano', 'secret'), (3, 'larry', 'secret')",
		"CREATE TABLE scaffold_comments (id INTEGER PRIMARY KEY AUTOINCREMENT, article_id INTEGER NOT NULL, comment TEXT)",
		"INSERT INTO scaffold_comments (article_id, comment) VALUES (1, 'First Comment for First Article'), (1, 'Second Comment for First Article')",
		"CREATE TABLE scaffold_tags (id INTEGER PRIMARY KEY AUTOINCREMENT, tag VARCHAR(255) NOT NULL)",
		"INSERT INTO scaffold_tags (id, tag) VALUES (1, 'tag1'), (2, 'tag2'), (3, 'tag3')",
		"CREATE TABLE scaffold_mocks_scaffold_tags (scaffold_mock_id INTEGER NOT NULL, scaffold_tag_id INTEGER NOT NULL)",
		"INSERT INTO scaffold_mocks_scaffold_tags VALUES (1, 1), (1, 3)",
	} {
		if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	users := orm.NewTable[ScaffoldUser](orm.TableConfig{Alias: "ScaffoldUsers", Connection: name})
	comments := orm.NewTable[ScaffoldComment](orm.TableConfig{Alias: "ScaffoldComments", Connection: name})
	tags := orm.NewTable[ScaffoldTag](orm.TableConfig{Alias: "ScaffoldTags", Connection: name, DisplayField: []string{"tag"}})
	orm.AddBelongsTo(table, "ScaffoldUsers", users, orm.BelongsToConfig{Property: "user", ForeignKey: []string{"user_id"}})
	orm.AddHasMany(table, "ScaffoldComments", comments, orm.HasManyConfig{Property: "comments", ForeignKey: []string{"article_id"}})
	orm.AddBelongsToMany(table, "ScaffoldTags", tags, orm.BelongsToManyConfig{
		Property: "tags", ForeignKey: "scaffold_mock_id", TargetForeignKey: "scaffold_tag_id",
	})
	return table
}

// Ports: Scaffold/Controller/ScaffoldTest::testScaffoldVariableSetting
// The display field and the associations are view variables too, so that
// an application's scaffold template can link related records itself.
// Plugin names the target's plugin ("" for an application table), so a
// link to a plugin table goes to the plugin's controller.
func TestScaffoldAssociationVariables(t *testing.T) {
	table := associatedFixture(t)
	name := "scaffold_" + strings.ReplaceAll(t.Name(), "/", "_")
	editors := orm.NewTable[ScaffoldUser](orm.TableConfig{
		Alias: "Editors", RegistryAlias: "TestPlugin.Editors", Table: "scaffold_users", Connection: name,
	})
	orm.AddBelongsTo(table, "Editors", editors, orm.BelongsToConfig{Property: "editor", ForeignKey: []string{"user_id"}})
	s := newSite(t, table, fstest.MapFS{
		"ScaffoldMock/scaffold.index.html": {Data: []byte(
			`{{.displayField}}|{{range $k, $v := .associations}}{{$k}}:{{range $v}}{{.Alias}},{{.PrimaryKey}},{{.DisplayField}},{{.ForeignKey}},{{.Plugin}},{{.Controller}},{{.URL}},{{.With}};{{end}}{{end}}`)},
	})
	routing.NewRouteBuilder(s.routes, "/", nil).SetRouteClass(routing.DashedRouteClass).
		Plugin("TestPlugin", nil, func(b *routing.RouteBuilder) { b.Fallbacks(nil) })
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := "title|belongsTo:ScaffoldUsers,id,user,user_id,,scaffold_users,/scaffold-users,;" +
		"Editors,id,user,user_id,test_plugin,editors,/test-plugin/editors,;" +
		"hasAndBelongsToMany:ScaffoldTags,id,tag,scaffold_mock_id,,scaffold_tags,/scaffold-tags,ScaffoldMocksScaffoldTags;" +
		"hasMany:ScaffoldComments,id,id,article_id,,scaffold_comments,/scaffold-comments,;"
	if got := string(resp.Body()); !strings.HasSuffix(got, want) {
		t.Errorf("got  %q\nwant %q", got, want)
	}
}

// Ports: Scaffold/View/ScaffoldViewTest::testViewScaffold
// The view page links a belongsTo key to the related record, by its
// display field, and lists hasMany and belongsToMany records under
// "Related ...", without the junction's columns.
func TestScaffoldViewShowsAssociations(t *testing.T) {
	s := newSite(t, associatedFixture(t), nil)
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		"<h1>View Scaffold Mock</h1>", `<dt class="col-sm-3">User</dt>`, `<a href="/scaffold-users/view/1">mariano</a>`,
		`href="/scaffold-mock/edit/1">Edit Scaffold Mock</a>`, ">Delete Scaffold Mock</button>",
		">Related Scaffold Comments</h2>", "First Comment for First Article", `href="/scaffold-comments/view/2">View</a>`,
		`href="/scaffold-comments/add?article_id=1">New Scaffold Comment</a>`,
		">Related Scaffold Tags</h2>", "<td>tag3</td>", `href="/scaffold-tags/edit/3">Edit</a>`,
		`href="/scaffold-users">List Scaffold Users</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("view should contain %q", want)
		}
	}
	for _, unwanted := range []string{"tag2", "Scaffold Mock Id"} {
		if strings.Contains(body, unwanted) {
			t.Errorf("view should not contain %q", unwanted)
		}
	}
	// The index shows the belongsTo key as the related record too.
	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(resp.Body()), `<a href="/scaffold-users/view/3">larry</a>`) {
		t.Errorf("index should link the user:\n%s", resp.Body())
	}
}

// Ports: Scaffold/Controller/ScaffoldTest::testHabtmFieldAdditionWithScaffoldForm
// The form offers the related records: a select of users for the
// belongsTo key with the current one selected, and a multiple select of
// tags with the linked ones selected; saving it relinks the tags.
func TestScaffoldFormSelectsAssociations(t *testing.T) {
	table := associatedFixture(t)
	s := newSite(t, table, fstest.MapFS{"ScaffoldMock/scaffold.form.html": {Data: []byte(
		`{{.scaffoldFields}}{{(form).Create .scaffoldEntity}}{{range .scaffoldInputs}}{{.Control (form)}}{{end}}{{(form).End}}`)}})
	// The mock controller has its own Edit; update is the scaffold's.
	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/update/2", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		"[id user_id title body published created updated tags]",
		`<label for="user-id">User</label><select name="user_id" id="user-id"><option value="1">mariano</option><option value="3" selected="selected">larry</option></select>`,
		`<input type="hidden" name="tags[_ids]" value=""><select name="tags[_ids][]" multiple="multiple" id="tags-ids"><option value="1">tag1</option>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("edit form should contain %q:\n%s", want, body)
		}
	}
	resp, _, err = s.do(t, http.MethodGet, "/scaffold-mock/update/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := `<option value="1" selected="selected">tag1</option><option value="2">tag2</option><option value="3" selected="selected">tag3</option>`; !strings.Contains(string(resp.Body()), want) {
		t.Errorf("the linked tags should be selected:\n%s", resp.Body())
	}

	resp, _, err = s.do(t, http.MethodPost, "/scaffold-mock/update/1", url.Values{"title": {"First"}, "user_id": {"3"}, "tags[_ids]": {""}, "tags[_ids][]": {"2"}})
	if err != nil || resp.StatusCode() != http.StatusFound {
		t.Fatalf("save: %v, %v", resp, err)
	}
	got, err := table.Find().Where(map[string]any{"ScaffoldMock.id": 1}).Contain("ScaffoldTags").FirstOrFail(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.UserID == nil || *got.UserID != 3 || len(got.Tags) != 1 || got.Tags[0].ID != 2 {
		t.Fatalf("saved user %v, tags %+v", got.UserID, got.Tags)
	}
}

// newAdminSite is newSite with the scaffolded controller registered as
// Admin/ScaffoldMock under the Admin routing prefix only; settings are its
// scaffold's paginate settings.
func newAdminSite(t *testing.T, table *orm.Table[ScaffoldMock], settings paging.Settings) *site {
	t.Helper()
	s := newSite(t, table, nil)
	s.routes = routing.NewRouteCollection()
	routing.NewRouteBuilder(s.routes, "/", nil).Prefix("Admin", nil, func(b *routing.RouteBuilder) {
		b.SetRouteClass(routing.DashedRouteClass).Fallbacks(nil)
	})
	s.factory.Register("Admin/ScaffoldMock", func() controller.Controller {
		sc := opened(t, table, scaffold.New(table))
		sc.Paginate = settings
		return &ScaffoldMockController{Scaffold: sc}
	})
	return s
}

// A controller under a routing prefix is scaffolded there: its links,
// form actions and redirects keep the prefix, so an admin section never
// sends its user to pages outside it, and the title names the model, not
// the prefix.
//
// Ports: Scaffold/View/ScaffoldViewTest::testAdminIndexScaffold, Scaffold/View/ScaffoldViewTest::testAdminEditScaffold
func TestScaffoldUnderPrefix(t *testing.T) {
	table := fixture(t)
	s := newAdminSite(t, table, paging.Settings{})
	resp, _, err := s.do(t, http.MethodGet, "/admin/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		"<title>Scaffold Mock</title>", `<h1 class="mb-0">Scaffold Mock</h1>`,
		`href="/admin/scaffold-mock/add">New Scaffold Mock</a>`, `href="/admin/scaffold-mock/view/1"`, `href="/admin/scaffold-mock/edit/1"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the prefixed index should contain %q:\n%s", want, body)
		}
	}

	// The test controller defines Edit itself, so its scaffolded edit is
	// reached as update.
	resp, _, err = s.do(t, http.MethodGet, "/admin/scaffold-mock/update/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`action="/admin/scaffold-mock/update/1"`, "Scaffold Mock"} {
		if !strings.Contains(string(resp.Body()), want) {
			t.Errorf("the prefixed edit form should contain %q:\n%s", want, resp.Body())
		}
	}

	resp, _, err = s.do(t, http.MethodPost, "/admin/scaffold-mock/add", url.Values{"title": {"Third"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Header().Get("Location"); !strings.HasSuffix(got, "/admin/scaffold-mock") {
		t.Errorf("a prefixed add redirects to the prefixed index, got %q", got)
	}
	if _, _, err := s.do(t, http.MethodGet, "/scaffold-mock", nil); status(err) != http.StatusNotFound {
		t.Errorf("the controller has no unprefixed pages: want 404, got %v", err)
	}
}

// The index paginates with the scaffold's settings, as CakePHP 2's
// scaffold paginated with the controller's $paginate: a default order
// puts the newest records first, and a requested sort still wins.
func TestScaffoldPaginateSettings(t *testing.T) {
	table := fixture(t)
	s := newAdminSite(t, table, paging.Settings{Order: []paging.Order{{Field: "id", Direction: "desc"}}, Limit: 1})
	resp, _, err := s.do(t, http.MethodGet, "/admin/scaffold-mock", nil)
	if err != nil {
		t.Fatal(err)
	}
	if body := string(resp.Body()); !strings.Contains(body, "Second &lt;b&gt;Article") || strings.Contains(body, "First Article") {
		t.Errorf("the default order and limit should show only the newest record:\n%s", body)
	}
	resp, _, err = s.do(t, http.MethodGet, "/admin/scaffold-mock?sort=id&direction=asc", nil)
	if err != nil {
		t.Fatal(err)
	}
	if body := string(resp.Body()); !strings.Contains(body, "First Article") {
		t.Errorf("a requested sort wins over the default order:\n%s", body)
	}
}

// pagesRoutes connects dashed routes to the controllers' pages one by
// one, /<controller> and /<controller>/<action>/*, in a scope of b.
func pagesRoutes(b *routing.RouteBuilder, controllers ...string) {
	b.SetRouteClass(routing.DashedRouteClass)
	for _, name := range controllers {
		b.Scope("/"+utility.Dasherize(name), map[string]string{"controller": name}, func(b *routing.RouteBuilder) {
			b.Connect("/", map[string]string{"action": "index"}, routing.RouteOptions{})
			b.Connect("/{action}/*", nil, routing.RouteOptions{})
		})
	}
}

// Links to associated tables' pages are reverse routed, not written under
// the current prefix: a controller that lives under another prefix is
// linked there (Scaffold.Prefixes), one without a prefix is found when the
// current prefix has no route to it, and a controller no route reaches
// gets no links, rather than links that are 404s.
func TestScaffoldLinksAssociatedControllersThroughRoutes(t *testing.T) {
	table := associatedFixture(t)
	s := newSiteWith(t, nil, func() controller.Controller {
		sc := opened(t, table, scaffold.New(table))
		sc.Prefixes = map[string]string{"ScaffoldUsers": "Admin"}
		return &ScaffoldMockController{Scaffold: sc}
	})
	s.routes = routing.NewRouteCollection()
	root := routing.NewRouteBuilder(s.routes, "/", nil)
	root.Scope("/", nil, func(b *routing.RouteBuilder) { pagesRoutes(b, "ScaffoldMock", "ScaffoldComments") })
	root.Prefix("Admin", nil, func(b *routing.RouteBuilder) { pagesRoutes(b, "ScaffoldUsers", "ScaffoldMock") })
	s.factory.Register("Admin/ScaffoldMock", func() controller.Controller {
		return &ScaffoldMockController{Scaffold: opened(t, table, scaffold.New(table))}
	})

	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		`<a href="/admin/scaffold-users/view/1">mariano</a>`, `href="/admin/scaffold-users">List Scaffold Users</a>`,
		`href="/admin/scaffold-users/add">New Scaffold User</a>`,
		`href="/scaffold-comments/view/2">View</a>`, `href="/scaffold-comments/add?article_id=1">New Scaffold Comment</a>`,
		"<td>tag3</td>",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("view should contain %q:\n%s", want, body)
		}
	}
	for _, unwanted := range []string{"/scaffold-users", "scaffold-tags", "List Scaffold Tags"} {
		if strings.Contains(strings.ReplaceAll(body, "/admin/scaffold-users", ""), unwanted) {
			t.Errorf("view should not contain %q:\n%s", unwanted, body)
		}
	}

	// Under Admin, without Prefixes: the users are found under the
	// current prefix, the comments, which Admin has no route to, without
	// one.
	resp, _, err = s.do(t, http.MethodGet, "/admin/scaffold-mock/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body = string(resp.Body())
	for _, want := range []string{
		`<a href="/admin/scaffold-users/view/1">mariano</a>`, `href="/scaffold-comments/view/2">View</a>`,
		`href="/admin/scaffold-mock/edit/1">Edit Scaffold Mock</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("admin view should contain %q:\n%s", want, body)
		}
	}
}

// An association is linked to the controller of its target table, not to
// one named after the association: "Authors" on the users table links to
// the users' pages, as Scaffold::_associations names the controller after
// the association's className. Otherwise every aliased association would
// lose its links (no Authors controller exists).
func TestScaffoldAssociationLinksNameTheTargetTable(t *testing.T) {
	table := fixture(t)
	name := "scaffold_" + strings.ReplaceAll(t.Name(), "/", "_")
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	for _, stmt := range []string{
		"CREATE TABLE scaffold_users (id INTEGER PRIMARY KEY AUTOINCREMENT, user VARCHAR(255) NOT NULL, password VARCHAR(255) NOT NULL)",
		"INSERT INTO scaffold_users (id, user, password) VALUES (1, 'mariano', 'secret'), (3, 'larry', 'secret')",
	} {
		if _, err := c.(*database.Connection).Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
	users := orm.NewTable[ScaffoldUser](orm.TableConfig{Alias: "ScaffoldUsers", Connection: name})
	orm.AddBelongsTo(table, "Authors", users, orm.BelongsToConfig{Property: "user", ForeignKey: []string{"user_id"}})
	s := newSite(t, table, nil)
	s.routes = routing.NewRouteCollection()
	routing.NewRouteBuilder(s.routes, "/", nil).Scope("/", nil, func(b *routing.RouteBuilder) {
		pagesRoutes(b, "ScaffoldMock", "ScaffoldUsers")
	})

	resp, _, err := s.do(t, http.MethodGet, "/scaffold-mock/view/1", nil)
	if err != nil {
		t.Fatal(err)
	}
	body := string(resp.Body())
	for _, want := range []string{
		`<a href="/scaffold-users/view/1">mariano</a>`,
		`href="/scaffold-users">List Scaffold Users</a>`, `href="/scaffold-users/add">New Author</a>`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("view should contain %q:\n%s", want, body)
		}
	}
}

func TestScaffoldMetadataAndNilSafety(t *testing.T) {
	var nilScaffold *scaffold.Scaffold[ScaffoldMock]
	if _, ok := nilScaffold.ScaffoldMetadata(); ok {
		t.Fatal("expected nil *Scaffold to return false")
	}

	table := orm.NewTable[ScaffoldMock](orm.TableConfig{Alias: "ScaffoldMocks", Table: "scaffold_mocks"})
	s := scaffold.NewAPI(table)
	s.IndexFields = []string{"id", "title"}
	s.Filters = []scaffold.Filter{
		{Field: "published"},
		{Field: "title", Mode: scaffold.FilterSearch, Param: "q"},
	}
	s.ScopeQuery = func(_ context.Context, _ controller.Controller, q *orm.Query[ScaffoldMock]) (*orm.Query[ScaffoldMock], error) {
		return q, nil
	}

	meta, ok := s.ScaffoldMetadata()
	if !ok {
		t.Fatal("expected non-nil *Scaffold to return true")
	}
	if meta.TableAlias != "ScaffoldMocks" || meta.TableName != "scaffold_mocks" || !meta.JSON || !meta.HasScopeQuery {
		t.Fatalf("unexpected ScaffoldMetadata: %+v", meta)
	}
	if !slices.Equal(meta.IndexFields, []string{"id", "title"}) || len(meta.Filters) != 2 || meta.Filters[1].Param != "q" {
		t.Fatalf("unexpected fields/filters in ScaffoldMetadata: %+v", meta)
	}
}
