<div align="center">

# GoCake

**The batteries-included, convention-over-configuration web & JSON API framework for Go.**  
Modeled on CakePHP 5 — built for minimal boilerplate, type safety, and production multi-tenant apps.

[![Go Reference](https://pkg.go.dev/badge/github.com/gocake-dev/gocake.svg)](https://pkg.go.dev/github.com/gocake-dev/gocake)
[![Release](https://img.shields.io/github/v/release/gocake-dev/gocake)](https://github.com/gocake-dev/gocake/releases)
[![Go Version](https://img.shields.io/badge/Go-1.27%2B-00ADD8?logo=go)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg)](LICENSE)

<br>

![GoCake Scaffold CRUD Demo](docs/assets/readme/scaffold-crud.gif)

*Live Playwright recording of [`examples/depot`](examples/depot): sortable/paginated index, BelongsTo & BelongsToMany form controls, flash alerts, view page with related tables, and edit — powered by **0 CRUD actions** and **0 CRUD templates**.*

</div>

---

## Full CRUD in ~20 Lines of Go

Embed `*scaffold.Scaffold[E]` in your controller and GoCake builds index, view, add, edit, and delete pages at request time from your table schema — complete with Bootstrap 5 markup, sorting, pagination, CSRF protection, validation errors, `BelongsTo` selects, `BelongsToMany` multi-selects, and `Related` child tables.

### 1. Define your entity (`model/product_entity.go`)

```go
type Product struct {
	orm.Entity
	ID             int             `json:"id"`
	SupplierID     int             `json:"supplier_id"`
	Name           string          `json:"name"`
	Price          string          `json:"price"`
	Created        time.Time       `json:"created"`
	Modified       time.Time       `json:"modified"`
	Supplier       *Supplier       `json:"supplier,omitempty"`
	ProductDetail  *ProductDetail  `json:"product_detail,omitempty"`
	Categories     []Category      `json:"categories,omitzero"`
	StockMovements []StockMovement `json:"stock_movements,omitzero"`
}
```

### 2. Embed `*scaffold.Scaffold[E]` (`controller/products_controller.go`)

```go
type ProductsController struct {
	controller.BaseController
	*scaffold.Scaffold[model.Product]
}

func NewProductsController(products *model.ProductsTable) *ProductsController {
	s := scaffold.New(products.Table) // index and view; read-only until Writes is set
	s.Prefixes = map[string]string{"Suppliers": "Admin"}
	s.Writes = scaffold.AllowAllWrites // serve add, edit and delete
	s.AllowPublicWrites = true         // demo without sign-in; set s.Authorize in a real application
	s.FormFields = []string{"name", "price"} // the only fields a form may set
	return &ProductsController{Scaffold: s}
}
```

That's it — **no `Index`, `View`, `Add`, `Edit`, or `Delete` methods and no HTML templates needed**. A scaffold is closed by default: writes, writable fields, association choices (`AssociationOptions`) and the associations the pages show (`ReadAssociations`) are each opted into, as [`examples/depot`](examples/depot) does in full (see [Upgrading to 0.5](docs/content/upgrading-to-0-5.md)). Any action method or template you later define overrides the scaffold automatically, one page at a time.

---

## Visual Tour

<table>
  <tr>
    <td width="50%" valign="top">
      <strong>Index — Sortable, Paginated &amp; Linked</strong><br>
      <a href="docs/assets/readme/scaffold-index.png"><img src="docs/assets/readme/scaffold-index.png" alt="GoCake Scaffold Index"></a>
    </td>
    <td width="50%" valign="top">
      <strong>Add / Edit Form — Schema Validation &amp; Associations</strong><br>
      <a href="docs/assets/readme/scaffold-form.png"><img src="docs/assets/readme/scaffold-form.png" alt="GoCake Scaffold Form"></a>
    </td>
  </tr>
  <tr>
    <td colspan="2" align="center">
      <strong>View — BelongsTo Links + HasOne, HasMany &amp; BelongsToMany Related Tables</strong><br>
      <a href="docs/assets/readme/scaffold-view.png"><img src="docs/assets/readme/scaffold-view.png" alt="GoCake Scaffold View" width="82%"></a>
    </td>
  </tr>
</table>

---

## Production-Ready: Multi-Tenant HTML + JSON REST API

Scaffolding in GoCake isn't just for toy demos. Configure tenant scoping, authorization, server-owned fields, scoped dropdowns (with write validation so cross-tenant IDs cannot be submitted), index filters, callbacks, and full JSON REST API mode on the same `Scaffold[E]`:

```go
func NewTicketsController(tables *model.Tables, mailer *TicketMailer) *TicketsController {
	s := scaffold.NewAPI(tables.Tickets.Table) // or scaffold.New(...) for HTML + auto JSON on Accept: application/json
	s.Writes = scaffold.AllowAllWrites // authorized by s.Authorize below
	s.AddFields = []string{"subject", "priority", "tags"}
	s.EditFields = []string{"subject", "status", "priority", "assignee_id", "tags"}

	s.ScopeQuery = func(ctx context.Context, ctrl controller.Controller, q *orm.Query[model.Ticket]) (*orm.Query[model.Ticket], error) {
		u := ctrl.(*TicketsController).CurrentUser()
		return q.Where(map[string]any{"Tickets.organization_id": u.OrganizationID}), nil
	}
	s.Authorize = func(ctx context.Context, ctrl controller.Controller, action string, t *model.Ticket) error {
		return ctrl.(*TicketsController).Authz.Authorize(ctx, t, action)
	}
	s.BeforeMarshal = func(_ context.Context, ctrl controller.Controller, action string, data map[string]any) error {
		if action == "add" {
			u := ctrl.(*TicketsController).CurrentUser()
			data["organization_id"] = u.OrganizationID
			data["requester_id"] = u.ID
			data["status"] = "open"
		}
		return nil
	}
	s.AssociationOptions = func(ctx context.Context, ctrl controller.Controller, assoc string) ([]view.Option, error) {
		u := ctrl.(*TicketsController).CurrentUser()
		switch assoc {
		case "Tags":
			list, err := tables.Tags.Find().Where(map[string]any{"Tags.organization_id": u.OrganizationID}).List(ctx, orm.ListOptions{})
			return scaffold.OptionsFromList(list), err
		case "Assignees", "Requesters":
			list, err := tables.Users.Find().Where(map[string]any{"Users.organization_id": u.OrganizationID}).List(ctx, orm.ListOptions{})
			return scaffold.OptionsFromList(list), err
		}
		return nil, nil // no choices: any submitted ID is rejected
	}
	s.Filters = []scaffold.Filter{
		{Field: "status", Options: []view.Option{{Value: "open", Text: "Open"}, {Value: "closed", Text: "Closed"}}},
		{Field: "subject", Mode: scaffold.FilterSearch, Param: "q"},
	}
	s.AfterSave = func(ctx context.Context, _ controller.Controller, action string, t *model.Ticket) error {
		if action == "add" {
			return mailer.SendTicketCreated(ctx, t)
		}
		return nil
	}
	return &TicketsController{Scaffold: s}
}
```

With `scaffold.NewAPI(table)` (or `Accept: application/json` / `.json`), you automatically get:
- `GET /` → `200` `{"tickets": [...], "paging": {...}}`
- `GET /{id}` → `200` `{"ticket": {...}}` (or `404` JSON)
- `POST /` → `201` `{"ticket": {...}}` or `422` `{"errors": {...}}` (respecting `json:"-"` hidden fields)
- `PUT` / `PATCH /{id}` → `200` or `422` JSON
- `DELETE /{id}` → `200` `{"deleted": true}` or `409` JSON on FK/rule conflict

---

## Minimal App Plumbing: Auth, Authz, ORM & CLI

### Split Web Session + API Bearer Auth in 4 Lines

```go
authProvider := authentication.NewPrefixRouterProvider(map[string]authentication.ServiceProvider{
	"/api/": authentication.NewBearerProvider(tables.Users.Table, authentication.BearerAuthConfig{TokenField: "api_token"}),
	"/":     authentication.NewWebProvider(tables.Users.Table, authentication.WebAuthConfig{LoginURL: "/login"}),
})

// 401/403 JSON on /api/ or JSON requests, 302 login redirect for unauthenticated web, 403 for forbidden web
unauthorized := authorization.DefaultUnauthorizedHandler("/login")
```

### Generic ORM with Automatic Dirty Detection

```go
tier, err := tables.Tiers.Find().Where(map[string]any{"Tiers.id": id}).ForUpdate().First(txCtx)
if err != nil {
	return err
}
tier.ReservedCount += qty // tracked automatically against the hydrated snapshot — no manual SetDirty needed
_, err = tables.Tiers.Save(txCtx, tier)
```

### One-Line CLI Setup & Schema-Driven Code Generation (`bake`)

```go
func (a *Application) Console(c *console.CommandCollection) *console.CommandCollection {
	return command.AddDefaultCommands(c, a, a.routes, appmigrations.Source())
}
```

Or run the standalone `bake` generator directly against any SQLite, MySQL, or PostgreSQL database to generate models, tables, associations, validation, application rules, controllers, Bootstrap 5 templates, and tests:

```bash
go run github.com/gocake-dev/gocake/cmd/bake --dsn sqlite:///tmp/app.sqlite all --everything
```

---

## Install & Try an Example in 10 Seconds

Requires **Go 1.27+**.

```bash
go get github.com/gocake-dev/gocake@latest
```

Run the live Depot app shown in the GIF above:

```bash
git clone https://github.com/gocake-dev/gocake.git
cd gocake/examples/depot
go run ./cmd/cake migrations migrate
go run ./cmd/cake server
# Open http://localhost:8765/products
```

---

## Batteries Included

| Layer | Packages | What You Get |
|---|---|---|
| **ORM & Database** | `orm`, `database`, `datasource`, `datasource/paging` | Generic `*orm.Table[E]` & `*orm.Query[E]`, SQLite/MySQL/PostgreSQL, `BelongsTo`/`HasOne`/`HasMany`/`BelongsToMany`, `Contain`, `ForUpdate`, `Timestamp`/`CounterCache`/`Tree`/`Translate` behaviors, validation, application rules, auto dirty-tracking |
| **Web & REST API** | `cakehttp`, `routing`, `controller`, `scaffold`, `view` | Middleware pipeline, typed request helpers (`DataString`, `DataInt`, `DataBool`, `DataIntSlice`, `ParamInt`), dashed/prefix/REST `Resources` routing, multi-tenant HTML + JSON scaffolding, Bootstrap 5 `Form`/`Paginator`/`Flash`/`Html` helpers & view cells |
| **Security & Access** | `authentication`, `authorization`, `cakehttp/ratelimit` | `PrimaryKeySession`, `Form`, `Bearer`/`Token`, `JWT`, `Cookie` authenticators, `NewWebProvider`/`NewBearerProvider`/`NewPrefixRouterProvider`, typed policies & scopes, `DefaultUnauthorizedHandler`, CSRF, CSP, security headers, encrypted cookies, rate limiting |
| **CLI, Migrations & Bake** | `console`, `command`, `migrations`, `bake`, `cmd/bake` | `command.AddDefaultCommands`, versioned SQL migrations & rollbacks, schema-driven `bake model`/`controller`/`template`/`all`/`migration`/`test` generators |
| **Infrastructure** | `cache`, `mailer`, `i18n`, `event`, `collection`, `form`, `cakelog`, `cakeerror`, `cakehttp/client`, `network`, `testsuite` | Memory/File/Redis/Memcached caching, HTML+text mailers, gettext i18n, event bus, functional collections, modelless forms, structured logging, error pages, HTTP client, TCP/TLS sockets, fixtures & test helpers |

---

## Examples & Documentation

| Path | Description |
|---|---|
| [`examples/quickstart`](examples/quickstart) | Minimal single-package task list with migrations, validation, flash, and CSRF |
| [`examples/blog`](examples/blog) | Full CMS tutorial app with authentication, tags, rate limiting, and migrations |
| [`examples/depot`](examples/depot) | Inventory app with dynamic scaffolding, `Admin` prefix, JSON API, and CLI commands |
| [`docs/`](docs) | Full Hugo documentation site with 299 compiled, tested Go samples (`docs/samples/`) and generated `llms.txt` topic slices (root index committed at [`llms.txt`](llms.txt)) |
| [`skills/gocake/SKILL.md`](skills/gocake/SKILL.md) | Official GoCake Agent Skill for coding agents (`cake inspect`, `gocake new`, `cake dev`, canonical primitives) |
| [`acceptance/`](acceptance) | End-to-end black-box acceptance suites for the example applications |

### Running Tests & Docs Locally

```bash
go build ./...
go test ./...

# Verify documentation samples, package coverage, llms.txt feeds, and build the Hugo site
go -C scripts/docscheck test -race -count=1 ./...
go -C scripts/docscheck build -o ../../.cache/docscheck .
./.cache/docscheck samples
./.cache/docscheck packages
./.cache/docscheck pages
hugo -s docs
./.cache/docscheck llms docs/public --check-root
./.cache/docscheck links docs/public
```

To also run multi-dialect tests against local PostgreSQL and MySQL/MariaDB servers, run `scripts/db-setup.sh` once and source `scripts/env.sh`.

## License

MIT — see [`LICENSE`](LICENSE). GoCake is derived from CakePHP (MIT) and bundles Bootstrap 5 (MIT); their copyright notices are kept in [`NOTICE`](NOTICE).
