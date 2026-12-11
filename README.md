# GoCake

A full-stack web and JSON API framework for Go modeled on CakePHP 5: generic ORM with associations, validation, and application rules; routing and middleware; HTML templates with Bootstrap 5 helpers and view cells; dynamic multi-tenant HTML + REST JSON scaffolding; authentication and policy-based authorization; migrations; code generation (`bake`); caching; mail; i18n; an HTTP client; and a console CLI.

## Highlights

- **Generic ORM (`orm`)**: typed `*orm.Table[E]` and `*orm.Query[E]` across SQLite, MySQL/MariaDB, and PostgreSQL, with `BelongsTo`, `HasOne`, `HasMany`, `BelongsToMany`, eager `Contain`, `ForUpdate`, `Timestamp`/`CounterCache`/`Tree`/`Translate` behaviors, validation, application rules, and automatic dirty-tracking on direct Go struct mutations.
- **Multi-Tenant HTML + JSON REST Scaffolding (`scaffold`)**: zero-action CRUD controllers with `ScopeQuery`, `Authorize`, `BeforeMarshal`, `AfterSave`, `AddFields`/`EditFields`, scoped `AssociationOptions` (dropdown + write validation), declarative index `Filters`, and first-class JSON REST mode (`scaffold.NewAPI` or `Accept: application/json` / `.json`).
- **Batteries-Included Security & Auth (`cakehttp`, `authentication`, `authorization`)**: CSRF protection, security headers, CSP, rate limiting, encrypted cookies, typed `ServerRequest` helpers (`DataString`, `DataInt`, `DataBool`, `DataIntSlice`, `ParamInt`), `NewWebProvider` / `NewBearerProvider` / `NewPrefixRouterProvider`, and policy-based authorization with `DefaultUnauthorizedHandler`.
- **Schema-Driven Code Generation (`bake`) & Migrations (`migrations`)**: generate models, tables, associations, validation, rules, controllers, templates, migrations, tests, and classes directly from your database schema (`cake bake all` or `go run github.com/gocake-dev/gocake/cmd/bake`).
- **One-Line App CLI (`command`)**: `command.AddDefaultCommands` wires `version`, `server`, `routes`, `migrations migrate/status/rollback/create`, and all `bake *` commands in a single call.

## Installation

Requires Go 1.26+.

```bash
go get github.com/gocake-dev/gocake@latest
```

Run the standalone code generator against any SQLite, MySQL, or PostgreSQL database:

```bash
go run github.com/gocake-dev/gocake/cmd/bake --dsn sqlite:///tmp/app.sqlite all --everything
```

## Repository Layout

| Path | Description |
|---|---|
| `<package>/` | Framework packages (`orm`, `database`, `datasource`, `cakehttp`, `routing`, `controller`, `scaffold`, `view`, `authentication`, `authorization`, `validation`, `migrations`, `bake`, `command`, `console`, `cache`, `mailer`, `i18n`, `event`, `collection`, `form`, `core`, `cakelog`, `cakeerror`, `network`, `testsuite`, `utility`) |
| `cmd/bake/` | Standalone `bake` CLI |
| `examples/quickstart/` | Minimal single-package task list application |
| `examples/blog/` | Full CMS tutorial application (authentication, tags, rate limiting, migrations) |
| `examples/depot/` | Inventory app using dynamic scaffolding, prefixes, JSON API, and console commands |
| `docs/` | Documentation site (Hugo) and compiled, tested code samples (`docs/samples/`) |
| `acceptance/` | Black-box end-to-end tests for the example applications |

## Development & Testing

```bash
# Build everything
go build ./...

# Run unit tests (SQLite runs out of the box)
go test ./...

# Run documentation checks and build the Hugo site
go -C scripts/docscheck build -o ../../.cache/docscheck .
./.cache/docscheck samples
./.cache/docscheck packages
./.cache/docscheck pages
hugo -s docs
./.cache/docscheck links docs/public
```

To also run multi-dialect tests against local PostgreSQL and MySQL/MariaDB servers, run `scripts/db-setup.sh` once and source `scripts/env.sh`.

## License

MIT — see [`LICENSE`](LICENSE). GoCake is derived from CakePHP (MIT) and bundles Bootstrap 5 (MIT); their copyright notices are kept in [`NOTICE`](NOTICE).
