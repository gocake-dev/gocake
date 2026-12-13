# GoCake Quickstart — Tasks App

A minimal, single-package **To-Do List** web application showing how GoCake's core pieces fit together in ~250 lines of Go + HTML.

## What You'll Learn Here

- **Migrations** — create and roll back database tables in Go (`migrations.go`)
- **ORM, Validation & Mass-Assignment Protection** — define a typed entity, allowlist writable fields with `Accessible()`, add validation rules, and auto-manage timestamps (`tasks_table.go`)
- **Controllers & Routing** — handle `GET` / `POST`, typed URL parameters (`id int`), `405 Method Not Allowed` via `AllowMethod("post")`, `404` on missing records, and flash messages (`tasks_controller.go`)
- **Bootstrap 5 Templates & FormHelper** — render CSRF-protected forms, inline validation errors, and POST action buttons with zero JavaScript (`templates/`)
- **Middleware & CLI** — wire assets, routing, body parsing, CSRF protection, and built-in CLI commands (`main.go`)

---

## Run It in 3 Commands

From the repository root:

```bash
cd examples/quickstart
go run . migrations migrate
go run . server
```

Open **http://localhost:8765** in your browser. By default the app creates a local SQLite database (`tasks.sqlite`) in this directory—no external database setup required.

### Useful CLI Commands

```bash
go run . routes                # Print the connected route table
go run . migrations status     # Inspect applied / pending migrations
go run . migrations rollback   # Roll back the last migration
go run . server -p 9000        # Start the server on a custom port
go test -v .                   # Run the end-to-end integration test
```

---

## Project Layout

| File | Purpose |
|---|---|
| [`migrations.go`](migrations.go) | Defines the `tasks` table schema and registers migration versions |
| [`tasks_table.go`](tasks_table.go) | `Task` entity, `Accessible()` rules, `TasksTable`, validation, and `TimestampBehavior` |
| [`tasks_controller.go`](tasks_controller.go) | `Index`, `Add`, and `Complete` HTTP actions |
| [`main.go`](main.go) | Application wiring: routes, templates, database bootstrap, middleware, and CLI entrypoint |
| [`templates/layout/default.html`](templates/layout/default.html) | Shared Bootstrap 5 page shell (`{{fetch "content"}}` and flash alerts) |
| [`templates/Tasks/index.html`](templates/Tasks/index.html) | Task list with CSRF-protected **Done** buttons |
| [`templates/Tasks/add.html`](templates/Tasks/add.html) | New-task form rendered with `FormHelper` |
| [`webroot/css/style.css`](webroot/css/style.css) | Custom stylesheet served by `AssetMiddleware` |
| [`main_test.go`](main_test.go) | End-to-end tests covering migrations, validation, CSRF, POST-only enforcement, and completion |

---

## File-by-File Walkthrough

### 1. Database Migration ([`migrations.go`](migrations.go))

Migrations are plain Go structs embedding `migrations.BaseMigration`. Implementing `Change` makes the migration automatically reversible—`migrations migrate` creates `tasks`, and `migrations rollback` drops it:

```go
func (m *CreateTasks) Change(ctx context.Context) error {
	return m.Table("tasks", nil).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 100, "null": false}).
		AddColumn("done", migrations.TypeBoolean, migrations.Options{"default": false, "null": false}).
		AddTimestamps("created", "modified").
		Create(ctx)
}
```

> `m.Table(...)` automatically adds an auto-incrementing primary key `id` column.

### 2. Entity, Validation & Behavior ([`tasks_table.go`](tasks_table.go))

`Task` embeds `orm.Entity` (which gives it validation errors and dirty tracking). Two key conventions keep writes safe and concise:

- **`Accessible()`** allowlists which columns request data may populate. Because only `"title": true` is open, a forged form field like `done=1` or `id=99` is silently ignored by `PatchEntity`.
- **`TasksTable`** attaches a validator (required, non-empty, max 100 chars) and `orm.TimestampBehavior`, which automatically sets `created` on insert and `modified` on update.

```go
func (Task) Accessible() map[string]bool {
	return map[string]bool{"title": true}
}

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

### 3. Controller Actions ([`tasks_controller.go`](tasks_controller.go))

Each exported method on `TasksController` maps directly to a URL action:

| Route | Action | What it does |
|---|---|---|
| `GET /` or `GET /tasks` | `Index(ctx)` | Queries tasks (open first, oldest first) and passes them to `templates/Tasks/index.html` via `c.Set("tasks", tasks)` |
| `GET /tasks/add` | `Add(ctx)` | Renders the empty form in `templates/Tasks/add.html` |
| `POST /tasks/add` | `Add(ctx)` | Patches & validates the request body with `PatchEntity`, saves, flashes success, and redirects to `/` (or re-renders the form with inline field errors on validation failure) |
| `POST /tasks/complete/{id}` | `Complete(ctx, id int)` | Enforces POST (`AllowMethod("post")` → `405` on GET), loads the task (`Get(ctx, id)` → `404` if missing), marks `task.Done = true`, saves, flashes, and redirects |

Notice how GoCake automatically parses the `{id}` URL segment into the `id int` method argument—no manual `strconv.Atoi` needed.

### 4. Bootstrap 5 Templates ([`templates/`](templates))

Because `main.go` enables `view.TemplateSetBootstrap`, the view helpers automatically output Bootstrap 5 markup:

- **Layout ([`templates/layout/default.html`](templates/layout/default.html))**: loads Bootstrap 5 CSS/JS served directly from the framework's embedded assets (`view.Assets()`), renders flash alerts with `{{(flash).Render "flash"}}`, and injects the page body with `{{fetch "content"}}`.
- **Add Form ([`templates/Tasks/add.html`](templates/Tasks/add.html))**: `{{(form).Create .task}}` automatically embeds a hidden `_csrfToken` input, and `{{(form).Control "title"}}` renders the label, text input, and any validation error message attached to `.task`.
- **Task List ([`templates/Tasks/index.html`](templates/Tasks/index.html))**: `{{(form).PostButton "Done" (printf "/tasks/complete/%d" .ID) ...}}` renders a tiny self-contained POST form with its own CSRF token—so state-changing actions never happen over GET links.

### 5. Application Wiring & Middleware ([`main.go`](main.go))

`Application` connects the whole stack in four clean methods:

1. **`New()`** — connects `/` → `Tasks.index` plus dashed fallback routes (`/<controller>/<action>/<id>`), loads templates with `TemplateSetBootstrap`, and registers `TasksController`.
2. **`Bootstrap(ctx)`** — opens `webroot/`, initializes the CSRF signing salt (`SECURITY_SALT`, or generates a random dev salt), and configures the `"default"` database connection (`DATABASE_URL` or local `tasks.sqlite`).
3. **`Console(commands)`** — registers `migrations migrate/status/rollback`, `routes`, and `server` so one binary runs both CLI tasks and the HTTP server.
4. **`Middleware(queue)`** — runs middleware in order:
   1. `AssetMiddleware(view.Assets(), ...)` — serves bundled Bootstrap 5 assets
   2. `AssetMiddleware(webroot, ...)` — serves `webroot/css/style.css`
   3. `RoutingMiddleware` — matches URLs to controllers and actions
   4. `BodyParserMiddleware` — parses form and JSON request bodies
   5. `CsrfProtectionMiddleware` — rejects any POST/PUT/PATCH/DELETE missing a valid CSRF token

---

## Configuration

| Environment Variable | Default | Description |
|---|---|---|
| `DATABASE_URL` | `sqlite:///.../tasks.sqlite` | Database DSN — supports SQLite (`sqlite:///path.sqlite`), PostgreSQL (`postgres://user:pass@host:5432/db`), and MySQL (`mysql://user:pass@host:3306/db`) |
| `SECURITY_SALT` | Random per run | Secret used to sign CSRF tokens (set a persistent value in production so tokens survive restarts) |

---

## Next Steps

- **Full written guide**: [`docs/content/quickstart.md`](../../docs/content/quickstart.md)
- **Zero-boilerplate Scaffolding & JSON API**: [`examples/depot`](../depot) — full CRUD with 0 action methods and 0 CRUD templates
- **Full-featured CMS Tutorial**: [`examples/blog`](../blog) — authentication, tags, pagination, rate limiting, and security headers
