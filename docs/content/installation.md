---
title: "Installation"
group: "Getting Started"
weight: 10
description: "From an empty directory to a running gocake application: a table, a migration, a controller, a route, a template and a theme."
---

This page takes you from an empty directory to a running application. It
has one table, a migration that creates it, a controller with one action,
a route to that action and a template that shows the result. Every command
below can be run as it stands, in order, in a new directory; together they
take a minute, most of it spent downloading and compiling.

## Requirements

- Go 1.27 or later (`go version` tells you which one you have).
- Nothing else for SQLite: the driver is written in Go and the database is a
  file next to the application. MySQL (or MariaDB) and PostgreSQL work too;
  [Configuring the database](#configuring-the-database) shows how to point
  the application at one.
- Named IANA time zones (such as `Europe/Paris`) work in minimal container
  images without `/usr/share/zoneinfo` because `database` and `i18n` embed
  Go's standard library `time/tzdata` package.

## Quick start with `gocake new`

To scaffold a complete, runnable GoCake application in one step (including
`application.go`, `cmd/cake/main.go`, `config/routes.go`, `migrations/`,
`controller/`, `templates/`, `AGENTS.md`, and an integration test), run the
scaffolder (`github.com/gocake-dev/gocake/cmd/gocake`):

<!-- docscheck: skip -->
```shell
go run github.com/gocake-dev/gocake/cmd/gocake new myapp
cd myapp
go mod tidy
go run ./cmd/cake migrations migrate
go run ./cmd/cake inspect --summary
go run ./cmd/cake dev
```

`cake dev` watches `.go`, `.html`, `.tmpl`, `.css`, and `.js` files for hot
reloading, picks the next free port automatically if `8765` is busy, writes
`tmp/dev-server.json`, and isolates SQLite databases, dev salts, and cookies per
worktree. Continue below if you prefer building the minimal application by hand.

## Creating the module

A gocake application is an ordinary Go module that imports the framework.
Make a directory for it, start the module and add gocake:

```shell
mkdir hello
cd hello
go mod init example.com/hello
go get github.com/gocake-dev/gocake@latest
```

The module path (`example.com/hello`) is yours to choose; it is the prefix
of the application's own import paths.

## The table and its migration

A table class is the gateway to one database table and an entity is one of
its rows. In gocake both are Go types: the entity is a struct that embeds
`orm.Entity`, with one field per column, and the table embeds
`*orm.Table[Note]`, so its queries return `*Note` values:

```shell
cat > notes_table.go <<'EOF'
package main

import "github.com/gocake-dev/gocake/orm"

// Note is a row of the notes table.
type Note struct {
	orm.Entity
	ID   int
	Body string
}

// NotesTable is the gateway to the notes table.
type NotesTable struct {
	*orm.Table[Note]
}

// NewNotesTable returns the notes table on the default connection.
func NewNotesTable() *NotesTable {
	return &NotesTable{Table: orm.NewTable[Note](orm.TableConfig{Alias: "Notes"})}
}
EOF
```

The table name, `notes`, comes from the alias `Notes`, as in CakePHP. The
table does not exist yet. A migration creates it, and inserts a first row
so that there is something to show:

```shell
cat > migrations.go <<'EOF'
package main

import (
	"context"

	"github.com/gocake-dev/gocake/migrations"
)

// CreateNotes creates the notes table with a first note in it.
type CreateNotes struct{ migrations.BaseMigration }

// Change creates the table; rolling back drops it.
func (m *CreateNotes) Change(ctx context.Context) error {
	return m.Table("notes", nil).
		AddColumn("body", migrations.TypeText, migrations.Options{"null": false}).
		Insert(migrations.Row{"body": "Hello from gocake"}).
		Create(ctx)
}

// Migrations lists the migrations of the application by version.
func Migrations() *migrations.Source {
	return migrations.NewSource().Add(20260101000000, &CreateNotes{})
}
EOF
```

`Change` describes the change in one direction; rolling the migration back
drops the table again. `Migrations` lists the application's migrations by
version, a number that orders them (the date and time it was written, by
convention).

## A controller, a route and a template

A controller is a struct that embeds `controller.BaseController` and holds
the tables it uses. Each exported method that takes a `context.Context` is
an action. `Index` loads the notes and hands them to its template with
`Set`:

```shell
cat > notes_controller.go <<'EOF'
package main

import (
	"context"

	"github.com/gocake-dev/gocake/controller"
)

// NotesController shows the notes.
type NotesController struct {
	controller.BaseController
	Notes *NotesTable
}

// Index lists the notes, oldest first, with templates/Notes/index.html.
func (c *NotesController) Index(ctx context.Context) error {
	notes, err := c.Notes.Find().OrderByAsc("Notes.id").All(ctx)
	if err != nil {
		return err
	}
	c.Set("notes", notes)
	return nil
}
EOF
```

An action renders `templates/<Controller>/<action>.html`, a Go
`html/template` file, inside the layout `templates/layout/default.html`.
The template sets the page title, which the layout prints, and the layout
prints the rendered template where it says `{{fetch "content"}}`.

The pages use gocake's default look, Bootstrap 5: the framework embeds it
and the application serves it (see `Middleware` below). The layout links
Bootstrap's stylesheet, then the application's own theme stylesheet, then
Bootstrap's script and the framework's script that asks before a button
with a `confirm` option submits its form:

```shell
mkdir -p templates/layout templates/Notes
```

```shell
cat > templates/layout/default.html <<'EOF'
<!DOCTYPE html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <meta name="viewport" content="width=device-width, initial-scale=1">
  <title>{{fetch "title"}}</title>
  <link rel="stylesheet" href="/bootstrap/5.3.9/bootstrap.min.css">
  <link rel="stylesheet" href="/css/style.css">
  <script src="/bootstrap/5.3.9/bootstrap.bundle.min.js" defer></script>
  <script src="/gocake/1/confirm.js" defer></script>
</head>
<body>
  <main class="container py-4">
    {{fetch "content"}}
  </main>
</body>
</html>
EOF
```

```shell
cat > templates/Notes/index.html <<'EOF'
{{assign "title" "Notes"}}
<h1>Notes</h1>
<ul class="list-group">
  {{range .notes}}
  <li class="list-group-item">{{.Body}}</li>
  {{else}}
  <li class="list-group-item">No notes yet.</li>
  {{end}}
</ul>
EOF
```

The theme stylesheet changes the look with Bootstrap's CSS variables. Its
dark block applies when the reader's system is set to dark; no script on
the page is involved. The server serves the files under `webroot/` at the
root of the site, so this one is `/css/style.css`:

```shell
mkdir -p webroot/css
```

```shell
cat > webroot/css/style.css <<'EOF'
/*
 * The application's theme, linked after Bootstrap. It changes the default
 * look with Bootstrap's CSS variables; the dark block applies when the
 * reader's system is set to dark.
 */
:root {
  --bs-primary: #2f6f4f;
  --bs-primary-rgb: 47, 111, 79;
  --bs-link-color: #2f6f4f;
  --bs-link-color-rgb: 47, 111, 79;
  --bs-link-hover-color: #23533b;
  --bs-link-hover-color-rgb: 35, 83, 59;
}

@media (prefers-color-scheme: dark) {
  :root {
    color-scheme: dark;
    --bs-body-color: #dee2e6;
    --bs-body-color-rgb: 222, 226, 230;
    --bs-body-bg: #171a18;
    --bs-body-bg-rgb: 23, 26, 24;
    --bs-emphasis-color: #fff;
    --bs-secondary-color: rgba(222, 226, 230, 0.75);
    --bs-tertiary-bg: #222724;
    --bs-border-color: #3b423e;
    --bs-link-color: #7cc7a0;
    --bs-link-color-rgb: 124, 199, 160;
    --bs-link-hover-color: #a6dabe;
    --bs-link-hover-color-rgb: 166, 218, 190;
  }
}
EOF
```

To keep CakePHP's plain markup instead, leave out the bootstrap template
set in `New`, the two asset middlewares and the links in the layout.

## The application

The application ties the parts together. `New` connects the URL `/` to the
`index` action of the Notes controller and tells the controller factory how
to make that controller, with the templates in the bootstrap template set
(which gives the form helper and the flash messages Bootstrap's markup).
`Bootstrap` runs before any command: it opens `webroot/` and configures the
database connection. `Console` lists the commands of the binary,
`Middleware` lists what each request passes through before `Handle` hands
it to its controller (the framework's assets, then the files in
`webroot/`, then routing), and `main` runs the command named on the
command line:

```shell
cat > main.go <<'EOF'
// Command hello is the application of the installation guide: one table,
// one migration, one controller, one route, one template and a theme
// stylesheet.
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
	"github.com/gocake-dev/gocake/view"

	// The database drivers: SQLite, MySQL and PostgreSQL.
	_ "github.com/gocake-dev/gocake/database"
)

// Application is the hello application: its routes, its controllers and
// the directory of its own static files.
type Application struct {
	routes      *routing.RouteCollection
	controllers *controller.Factory
	webroot     *os.Root
}

// New connects the home page to NotesController.Index and registers the
// controller with the templates under templates/, in the default look:
// Bootstrap's markup from the bootstrap template set.
func New() *Application {
	routes := routing.NewRouteCollection()
	builder := routing.NewRouteBuilder(routes, "/", nil)
	builder.Connect("/", map[string]string{"controller": "Notes", "action": "index"}, routing.RouteOptions{})

	notes := NewNotesTable()
	controllers := controller.NewFactory().
		SetTemplates(view.NewTemplates(os.DirFS("templates"), false).
			UseTemplateSet(view.TemplateSetBootstrap)).
		Register("Notes", func() controller.Controller {
			return &NotesController{Notes: notes}
		})
	return &Application{routes: routes, controllers: controllers}
}

// Bootstrap opens webroot/ in the working directory, whose files the
// server serves, and configures the default database connection from
// DATABASE_URL, or a SQLite file named hello.sqlite in the working
// directory.
func (a *Application) Bootstrap(_ context.Context) error {
	webroot, err := os.OpenRoot("webroot")
	if err != nil {
		return fmt.Errorf("webroot: %w", err)
	}
	a.webroot = webroot
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		file, err := filepath.Abs("hello.sqlite")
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
// webroot/, and routes every other request before it reaches Handle.
func (a *Application) Middleware(queue *cakehttp.MiddlewareQueue) *cakehttp.MiddlewareQueue {
	return queue.Add(
		routing.NewAssetMiddleware(view.Assets(), routing.AssetOptions{CacheTime: view.AssetCacheTime}),
		routing.NewAssetMiddleware(a.webroot.FS(), routing.AssetOptions{}),
		routing.NewRoutingMiddleware(a.routes),
	)
}

// Handle passes a routed request to its controller.
func (a *Application) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := console.NewCommandRunner(New(), "hello").Run(ctx, os.Args, nil)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
	}
	os.Exit(code)
}
EOF
```

Fetch the modules the application imports, and build it:

```shell
go mod tidy
go build -o hello .
```

## Migrating and serving

Run the migration. It creates `hello.sqlite` in the current directory and
the table in it:

```shell
./hello migrations migrate
./hello migrations status
```

`status` lists each migration with `up` or `down`. Then start the server,
which listens until you stop it with Ctrl-C. Its default port is 8765; here
`--port 8780` picks another, so that the walkthrough does not clash with
another application you may already be running on the default. It writes
what it logs to `server.log`; leave out `> server.log 2>&1` to see the log
in the terminal instead:

<!-- docscheck: background -->
```shell
./hello server --port 8780 > server.log 2>&1
```

Open <http://localhost:8780/> in a browser, or ask from a second terminal:

```shell
curl --fail --silent http://localhost:8780/ | grep 'Hello from gocake'
```

The page lists the note the migration inserted, in Bootstrap's look with
the colours of the theme. The server serves the stylesheets the layout
links:

```shell
curl --fail --silent --output /dev/null http://localhost:8780/bootstrap/5.3.9/bootstrap.min.css
curl --fail --silent http://localhost:8780/css/style.css | grep -- '--bs-primary'
```

`./hello server` alone listens on port 8765, and `./hello` alone lists all the commands.

## Configuring the database

`Bootstrap` reads the connection from the `DATABASE_URL` environment
variable, and uses the SQLite file when it is not set. The same application
runs on MySQL or PostgreSQL by setting it to a URL of the database:

<!-- docscheck: skip -->
```shell
DATABASE_URL='mysql://user:password@localhost:3306/hello' ./hello migrations migrate
DATABASE_URL='postgres://user:password@localhost:5432/hello' ./hello server
```

The database must exist; the migration creates the tables in it.

## Where to go next

The two applications under `examples/` in the gocake repository are larger
versions of the same pattern: `examples/blog` has articles with tags, users
who register and log in, forms with validation, pagination and JSON output;
`examples/depot` has a JSON API, scaffolded pages and console commands of its
own. The [quickstart](/quickstart/) builds a to-do list with a validated form,
and the [tutorial](/tutorial/) walks through the blog. If you know CakePHP, [Coming from CakePHP](/coming-from-cakephp/)
maps its classes and idioms to gocake's; [Scaffolding](/scaffolding/) shows
how to get pages for a table without writing them, and how to bake the code
for them. What is left out of CakePHP, and why, is on the
[not-ported](/not-ported/) page.
