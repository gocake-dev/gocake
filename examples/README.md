# GoCake Example Applications

Three complete, runnable GoCake applications—ordered from simplest to most feature-rich. Every example runs out of the box with local SQLite (no database setup required) and also supports PostgreSQL and MySQL/MariaDB via `DATABASE_URL`.

## Choose Where to Start

| Example | Best For | Key Features | Run |
|---|---|---|---|
| [**`quickstart/`**](quickstart) | First 5 minutes with GoCake | Single-package to-do list: migrations, ORM, validation, `Accessible()`, Bootstrap 5 `FormHelper`, flash messages, CSRF, POST-only actions | `cd quickstart && go run . migrations migrate && go run . server` |
| [**`depot/`**](depot) | Dynamic CRUD scaffolding + REST API + CLI | Inventory app with **0 CRUD actions & 0 CRUD templates** via `scaffold.Scaffold[E]`, `Admin` prefix, template overrides, stateless `/api` JSON REST resources, all 4 ORM association types, `command.AddDefaultCommands`, and custom CLI commands | `cd depot && go run ./cmd/cake migrations migrate && go run ./cmd/cake server` |
| [**`blog/`**](blog) | Full-featured web app (CakePHP CMS Tutorial) | User registration & session/form authentication, per-account login rate limiting, `BelongsToMany` tags, automatic slug generation, pagination, `.json` content negotiation, security headers & strict CSP | `cd blog && go run ./cmd/cake migrations migrate && go run ./cmd/cake server` |

---

## Testing the Examples

All examples ship with unit tests, and `blog` and `depot` also have black-box end-to-end acceptance suites in [`../acceptance/`](../acceptance):

```bash
# Unit & in-process tests for all three examples
go test ./examples/...

# Black-box acceptance suites (SQLite by default; set ACCEPTANCE_DB=postgres or mysql for server tests)
(cd acceptance/blog  && ACCEPTANCE_DB=sqlite go test -count=1 .)
(cd acceptance/depot && ACCEPTANCE_DB=sqlite go test -count=1 .)
```

---

## Database Configuration

By default, each example creates a local SQLite database file automatically. Point any example at PostgreSQL or MySQL/MariaDB by setting `DATABASE_URL`:

```bash
# PostgreSQL
DATABASE_URL="postgres://user:pass@127.0.0.1:5432/mydb" go run ./cmd/cake migrations migrate

# MySQL / MariaDB
DATABASE_URL="mysql://user:pass@127.0.0.1:3306/mydb" go run ./cmd/cake migrations migrate
```
