---
title: "Quickstart"
group: "Getting Started"
weight: 20
description: "A to-do list in the default look: a validated form, flash messages, CSRF protection and a POST-only action."
---

The [installation](/installation/) page served one page from one table. This
page builds a small application that changes data: a to-do list where you
add tasks through a form and mark them done. On the way it uses what most
pages of a real application need: validation with messages next to the
field, flash messages after a redirect, CSRF protection for every form, an
action that only answers POST, and a 404 for a row that does not exist.

The application is `examples/quickstart` in the gocake repository, where a
test runs everything this page describes on SQLite, MySQL and PostgreSQL.
To build it yourself, start a module as the installation page does
(`go mod init example.com/tasks`, `go get github.com/gocake-dev/gocake@latest`)
and create the files below in it. The Go files are all in package `main`;
the templates go under `templates/` and the stylesheet under `webroot/`.

## The migration

The `tasks` table has a title, a done flag that starts false, and the
`created` and `modified` times. `AddTimestamps` adds those two columns;
the id column is added by `Table` itself.

```go
package main

import (
	"context"

	"github.com/gocake-dev/gocake/migrations"
)

// CreateTasks creates the tasks table.
type CreateTasks struct{ migrations.BaseMigration }

// Change creates the table; rolling back drops it.
func (m *CreateTasks) Change(ctx context.Context) error {
	return m.Table("tasks", nil).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 100, "null": false}).
		AddColumn("done", migrations.TypeBoolean, migrations.Options{"default": false, "null": false}).
		AddTimestamps("created", "modified").
		Create(ctx)
}

// Migrations lists the migrations of the application by version.
func Migrations() *migrations.Source {
	return migrations.NewSource().Add(20260201000000, &CreateTasks{})
}
```

## The table and the entity

The entity, `Task`, has a field for each column. `Accessible` names the
columns that request data may set: only the title. A form that posts
`done=1` along with the title cannot create a task that is already done;
the field is silently ignored.

The table has a validator. `RequirePresence` with `OnCreate` wants a title
in the data of a new task; `NotEmptyString` refuses a blank one, here with a
message of the application's own; `MaxLength` matches the column. The
`Timestamp` behavior fills in `created` when a task is inserted and
`modified` on every save.

```go
package main

import (
	"time"

	"github.com/gocake-dev/gocake/orm"
	"github.com/gocake-dev/gocake/validation"
)

// Task is a row of the tasks table.
type Task struct {
	orm.Entity
	ID       int
	Title    string
	Done     bool
	Created  time.Time
	Modified time.Time
}

// Accessible lets a form set the title and nothing else: the key, the
// done flag and the times are the application's to set.
func (Task) Accessible() map[string]bool {
	return map[string]bool{"title": true}
}

// TasksTable is the gateway to the tasks table.
type TasksTable struct {
	*orm.Table[Task]
}

// NewTasksTable returns the tasks table on the default connection. A task
// needs a title of at most 100 characters, and the Timestamp behavior
// keeps its created and modified times.
func NewTasksTable() *TasksTable {
	t := &TasksTable{Table: orm.NewTable[Task](orm.TableConfig{Alias: "Tasks"})}
	t.SetValidator(orm.DefaultValidator, validation.NewValidator().
		RequirePresence("title", validation.On(validation.OnCreate)).
		NotEmptyString("title", validation.Message("Give the task a title.")).
		MaxLength("title", 100))
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	return t
}
```

`PatchEntity` copies the accessible fields from request data into an entity
and validates them; `Save` refuses an entity with errors and returns
`false`. The errors stay on the entity, which is how the form below finds
them.

## The controller

A controller is a struct that embeds `controller.BaseController`; each
exported method that takes a `context.Context` is an action. Arguments after
the context come from the URL: `/tasks/complete/3` calls `Complete` with
`id` 3, converted to the parameter's type.

```go
package main

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
)

// TasksController lists, adds and completes tasks.
type TasksController struct {
	controller.BaseController
	Tasks *TasksTable
}

// Index lists the open tasks first, then the done ones, each group oldest
// first, with templates/Tasks/index.html.
func (c *TasksController) Index(ctx context.Context) error {
	tasks, err := c.Tasks.Find().
		OrderByAsc("Tasks.done").
		OrderByAsc("Tasks.id").
		All(ctx)
	if err != nil {
		return err
	}
	c.Set("tasks", tasks)
	return nil
}

// Add shows the form for a new task and, on POST, saves it and goes back
// to the list. A task that does not validate shows the form again with
// the errors next to its fields.
func (c *TasksController) Add(ctx context.Context) error {
	task := &Task{}
	if c.Request().IsMethod("post") {
		if err := c.Tasks.PatchEntity(ctx, task, c.Request().ParsedBody()); err != nil {
			return err
		}
		saved, err := c.Tasks.Save(ctx, task)
		if err != nil {
			return err
		}
		if saved {
			c.Flash().Success("The task has been added.")
			return c.Redirect("/")
		}
		c.Flash().Error("The task could not be added.")
	}
	c.Set("task", task)
	return nil
}

// Complete marks the task with the id done and goes back to the list. It
// answers 405 to anything but POST, so following a link cannot change a
// task, and 404 when there is no such task.
func (c *TasksController) Complete(ctx context.Context, id int) error {
	if err := c.Request().AllowMethod("post"); err != nil {
		return err
	}
	task, err := c.Tasks.Get(ctx, id)
	if err != nil {
		return err
	}
	task.Done = true
	task.SetDirty("done", true)
	if _, err := c.Tasks.Save(ctx, task); err != nil {
		return err
	}
	c.Flash().Success("Well done: " + task.Title)
	return c.Redirect("/")
}
```

- `Index` sets the `tasks` view variable for its template.
- `Add` renders the form on GET. On POST it patches and saves; a saved
  task gets a success flash message and a redirect, an invalid one an error
  message and the form again.
- `Complete` answers 405 to any method but POST, so that a link (or a
  crawler following one) cannot change data. `Get` returns an error that
  becomes a 404 page when there is no row with the id. A field set by
  assignment is marked dirty with `SetDirty`, so that `Save` writes it.

## The templates

Templates are Go's `html/template`, found by controller and action:
`templates/Tasks/index.html` for `TasksController.Index`. The page is
rendered into `templates/layout/default.html`, where `{{fetch "content"}}`
places it and `{{(flash).Render "flash"}}` shows the flash messages that
an action queued before redirecting.

The application uses gocake's default look: Bootstrap 5, which the
framework embeds and serves, and the bootstrap template set, which makes
the form helper and the flash messages write Bootstrap's markup. The
layout links Bootstrap's stylesheet, then the application's own theme
stylesheet, then Bootstrap's script and the framework's script that asks
before a button with a `confirm` option submits its form:

```html
<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>Tasks: {{fetch "title"}}</title>
  <link rel="stylesheet" href="/bootstrap/5.3.9/bootstrap.min.css">
  <link rel="stylesheet" href="/css/style.css">
  <script src="/bootstrap/5.3.9/bootstrap.bundle.min.js" defer></script>
  <script src="/gocake/1/confirm.js" defer></script>
</head>
<body>
  <main class="container py-4">
    {{(flash).Render "flash"}}
    {{fetch "content"}}
  </main>
</body>
</html>
```

The theme stylesheet, `webroot/css/style.css`, changes the look with
Bootstrap's CSS variables only. Its dark block applies when the reader's
system is set to dark, without any script on the page:

```css
/*
 * The theme of the tasks application, linked after Bootstrap. It changes
 * the default look with Bootstrap's CSS variables only; the dark block
 * applies when the reader's system is set to dark.
 */
:root {
  --bs-primary: #3d5a98;
  --bs-primary-rgb: 61, 90, 152;
  --bs-link-color: #3d5a98;
  --bs-link-color-rgb: 61, 90, 152;
  --bs-link-hover-color: #2d4373;
  --bs-link-hover-color-rgb: 45, 67, 115;
}

@media (prefers-color-scheme: dark) {
  :root {
    color-scheme: dark;
    --bs-body-color: #dee2e6;
    --bs-body-color-rgb: 222, 226, 230;
    --bs-body-bg: #16181d;
    --bs-body-bg-rgb: 22, 24, 29;
    --bs-emphasis-color: #fff;
    --bs-secondary-color: rgba(222, 226, 230, 0.75);
    --bs-tertiary-bg: #22252c;
    --bs-border-color: #3b3f48;
    --bs-link-color: #8fa8dc;
    --bs-link-color-rgb: 143, 168, 220;
    --bs-link-hover-color: #b4c5e8;
    --bs-link-hover-color-rgb: 180, 197, 232;
  }
}

.btn-primary {
  --bs-btn-bg: var(--bs-primary);
  --bs-btn-border-color: var(--bs-primary);
  --bs-btn-hover-bg: #2d4373;
  --bs-btn-hover-border-color: #2d4373;
  --bs-btn-active-bg: #2d4373;
  --bs-btn-active-border-color: #2d4373;
}
```

A flash message needs no template of its own: the bootstrap set renders
`Success` as a green alert and `Error` as a red one. An application that
wants other markup puts `templates/element/flash/success.html` (or
`error.html`) in its own templates, which come first.

The list shows a "Done" button for each open task. `(form).PostButton`
writes a small form that posts to the URL, with the CSRF token in it, and
a button with the classes it is given:

```html
{{assign "title" "To do"}}
<h1>To do</h1>
<p><a class="btn btn-primary" href="/tasks/add">New task</a></p>
<ul class="list-group">
  {{range .tasks}}
  {{if .Done}}
  <li class="list-group-item text-body-secondary"><s>{{.Title}}</s></li>
  {{else}}
  <li class="list-group-item d-flex justify-content-between align-items-center">{{.Title}} {{(form).PostButton "Done" (printf "/tasks/complete/%d" .ID) "class" "btn btn-sm btn-outline-success"}}</li>
  {{end}}
  {{else}}
  <li class="list-group-item">Nothing to do.</li>
  {{end}}
</ul>
```

The form for a new task is made by the form helper. `Create` opens a form
for the entity, with the hidden CSRF token; `Control` writes the label and
the input for a column (with Bootstrap's `form-label` and `form-control`),
keeps the value that was posted, and adds the validation message under it
when the entity has one. (It does not yet read `maxlength` or `required`
from the schema and the validator, as CakePHP's does; the validator on the
server is what holds.)

```html
{{assign "title" "New task"}}
<h1>New task</h1>
{{(form).Create .task}}
{{(form).Control "title"}}
{{(form).Button "Add"}}
{{(form).End}}
<p class="mt-3"><a href="/">Back to the list</a></p>
```

## The application

`main.go` puts it together. The routes connect `/` to the list, and
`Fallbacks` connects `/<controller>/<action>/*` to every other action, with
dashed URLs. The middleware first serves the framework's assets
(`view.Assets()`, which holds Bootstrap) and the files in `webroot/`, which
`Bootstrap` opens; any other request is routed, its form body parsed and
its CSRF token checked: a POST without the token of the visitor's CSRF cookie
is refused with 403 before any controller runs. The token is signed with the
security salt, which `Bootstrap` takes from `SECURITY_SALT`.

```go
// Command tasks is the application of the quickstart: a to-do list with a
// form that is validated, flash messages and CSRF protection.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/controller"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/routing"
	"github.com/gocake-dev/gocake/utility"
	"github.com/gocake-dev/gocake/view"

	// The database drivers: SQLite, MySQL and PostgreSQL.
	_ "github.com/gocake-dev/gocake/database"
)

// Application is the tasks application: its routes, its controllers and
// the directory of its own static files.
type Application struct {
	routes      *routing.RouteCollection
	controllers *controller.Factory
	webroot     *os.Root
}

// New connects the home page to the task list, and every other
// /<controller>/<action>/<id> URL to that action (/tasks/add,
// /tasks/complete/3), then registers TasksController with the templates
// under templates/, written in the default look: Bootstrap's markup from
// the bootstrap template set.
func New() *Application {
	routes := routing.NewRouteCollection()
	builder := routing.NewRouteBuilder(routes, "/", nil)
	builder.SetRouteClass(routing.DashedRouteClass)
	builder.Connect("/", map[string]string{"controller": "Tasks", "action": "index"}, routing.RouteOptions{})
	builder.Fallbacks(nil)

	tasks := NewTasksTable()
	controllers := controller.NewFactory().
		SetTemplates(view.NewTemplates(os.DirFS("templates"), false).
			UseTemplateSet(view.TemplateSetBootstrap)).
		Register("Tasks", func() controller.Controller {
			return &TasksController{Tasks: tasks}
		})
	return &Application{routes: routes, controllers: controllers}
}

// Bootstrap opens webroot/ in the working directory, whose files (the
// theme stylesheet css/style.css) the server serves; sets the security
// salt, which signs the CSRF token, from SECURITY_SALT (without it, a
// random salt lasts until the process ends); and configures the default
// database connection from DATABASE_URL, or a SQLite file named
// tasks.sqlite in the working directory.
func (a *Application) Bootstrap(_ context.Context) error {
	webroot, err := os.OpenRoot("webroot")
	if err != nil {
		return fmt.Errorf("webroot: %w", err)
	}
	a.webroot = webroot
	salt := os.Getenv("SECURITY_SALT")
	if salt == "" {
		if salt, err = utility.RandomString(64); err != nil {
			return err
		}
	}
	utility.SetSalt(salt)
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		file, err := filepath.Abs("tasks.sqlite")
		if err != nil {
			return err
		}
		dsn = "sqlite:///" + file
	}
	config, err := datasource.ParseDSN(dsn)
	if err != nil {
		return fmt.Errorf("DATABASE_URL: %w", err)
	}
	return datasource.SetConfig("default", config)
}

// Console lists the commands of the binary.
func (a *Application) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("migrations migrate", migrations.NewMigrateCommand(Migrations())).
		Add("migrations status", migrations.NewStatusCommand(Migrations())).
		Add("migrations rollback", migrations.NewRollbackCommand(Migrations())).
		Add("routes", command.NewRoutesCommand(a.routes)).
		Add("server", command.NewServerCommand(a))
}

// Middleware serves the framework's assets (Bootstrap) and the files in
// webroot/, then routes each request, parses form bodies and refuses a
// POST without the CSRF token that the form helper puts in every form.
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
		cakehttp.NewBodyParserMiddleware(cakehttp.BodyParserConfig{}),
		cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true}),
	)
}

// Handle passes a routed request to its controller.
func (a *Application) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := console.NewCommandRunner(New(), "tasks").Run(ctx, os.Args, nil)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
	}
	os.Exit(code)
}
```

## Running it

```shell
go mod tidy
go build -o tasks .
./tasks migrations migrate
./tasks server
```

Open <http://localhost:8765/>, add a task, try to add one with no title,
and mark one done. Set `SECURITY_SALT` to a long random string in
production, so that the forms of open pages still work after a restart.

## Testing it

The repository's `examples/quickstart/main_test.go` is a test of the whole
application: it runs the migrate command, starts the application in an
`httptest.Server`, and drives it as a browser would, keeping cookies and
reading the CSRF token from the form. The part that adds a task:

```go
		status, body := b.get("/tasks/add")
		if status != http.StatusOK || !strings.Contains(body, `<input type="text" name="title" id="title" class="form-control" value="">`) {
			t.Fatalf("GET /tasks/add: %d\n%s", status, body)
		}
		token := b.token(body)
		status, body = b.post("/tasks/add", url.Values{"_csrfToken": {token}, "title": {""}})
		if status != http.StatusOK || !strings.Contains(body, "Give the task a title.") || !strings.Contains(body, "The task could not be added.") {
			t.Fatalf("POST /tasks/add with no title: %d\n%s", status, body)
		}
		if status, body = b.post("/tasks/add", url.Values{"_csrfToken": {token}, "title": {"Water the plants"}, "done": {"1"}}); status != http.StatusFound {
			t.Fatalf("POST /tasks/add: %d\n%s", status, body)
		}
		status, body = b.get("/")
		if status != http.StatusOK || !strings.Contains(body, "The task has been added.") || !strings.Contains(body, "Water the plants") || strings.Contains(body, "<s>") {
			t.Fatalf("GET / after adding (the form must not set done): %d\n%s", status, body)
		}
```

The same test shows that `GET /tasks/complete/1` answers 405, that a POST
without the token answers 403 and that a missing task answers 404.

## Where to go next

The [tutorial](/tutorial/) walks through the blog in `examples/blog`, which
adds users who log in, associations between tables, pagination and JSON
output. [Scaffolding](/scaffolding/) shows how to get the list, view, add,
edit and delete pages of a table without writing them. A scaffold is
read-only until you enable its writes: the list and view pages work at
once, and add, edit and delete answer 403 until the controller sets
`Writes`, the fields a form may set and who is authorized, as
[the write policy](/scaffolding/#the-write-policy) describes. An
application generated by `gocake new` starts that way; its `AGENTS.md`
shows the lines to add.
