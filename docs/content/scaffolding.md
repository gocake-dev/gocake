---
title: "Scaffolding and baking"
linkTitle: "Scaffolding"
group: "Getting Started"
weight: 40
description: "Working pages for a table with no actions and no templates, and the bake commands that turn them into code of your own."
---

A scaffolded controller has index and view pages for one table as soon as
it is registered and routed, and add, edit and delete pages as soon as its
write policy enables them, with no action methods and no templates in the
application. The pages are built on every request from the table's columns
and associations. It is the quickest way to get data into a
prototype; when the pages need to do more, the bake commands write the
controller and templates that produce the same pages, and those become yours
to change.

CakePHP 2 had this feature (`public $scaffold;`) and CakePHP 3 removed it.
gocake brings it back, with CSRF-protected forms and entity field
accessibility. The `examples/depot` application in the repository uses it
for its HTML pages, and the samples below come from there.

## A scaffolded controller

Embed `*scaffold.Scaffold[E]` in the controller, next to
`controller.BaseController`, and set it with `scaffold.New` and the table:

```go
// CategoriesController is scaffolded: /categories lists, shows, adds,
// edits and deletes categories with no action methods and no templates
// of its own, as a CakePHP 2 controller with `public $scaffold;` did.
type CategoriesController struct {
	controller.BaseController
	*scaffold.Scaffold[model.Category]
}

// NewCategoriesController returns the scaffolded controller of the
// categories table. A scaffold is read-only until its writes are enabled;
// the depot is a public demonstration without sign-in, so it serves every
// write to anyone (AllowPublicWrites) and names the fields a form may set.
func NewCategoriesController(categories *model.CategoriesTable) *CategoriesController {
	s := scaffold.New(categories.Table)
	s.Writes = scaffold.AllowAllWrites
	s.AllowPublicWrites = true
	s.FormFields = []string{"name", "group", "order"}
	return &CategoriesController{Scaffold: s}
}
```

`scaffold.New(table)` alone is read-only: index and view are served, and
add, edit and delete answer 403. The three lines after it are the
[write policy](#the-write-policy) of a public demonstration.

The import path of the package is `github.com/gocake-dev/gocake/scaffold`.
Register the controller like any other, and connect routes that reach its
actions:

```go
Register("Categories", func() controller.Controller {
	return depotcontroller.NewCategoriesController(tables.Categories)
}).
Register("Products", func() controller.Controller {
	return depotcontroller.NewProductsController(tables.Products)
}).
Register("Admin/Suppliers", func() controller.Controller {
	return admin.NewSuppliersController(tables.Suppliers)
}).
```

```go
// pages connects the HTML pages of the controllers: /<controller> is the
// index and /<controller>/<action>/<id> any action. They are connected
// one by one rather than with catch-all fallbacks, so that an unknown
// path under /api is a 404 from the API's side and never meets the
// pages' CSRF check.
func pages(builder *routing.RouteBuilder, controllers ...string) {
	for _, name := range controllers {
		builder.Scope("/"+utility.Dasherize(name), map[string]string{"controller": name}, func(b *routing.RouteBuilder) {
			b.Connect("/", map[string]string{"action": "index"}, routing.RouteOptions{})
			b.Connect("/{action}/*", nil, routing.RouteOptions{})
		})
	}
}
```

When a request names an action the controller has no method for, the
dispatcher asks the scaffold to serve it. A method the controller does
define always wins, so you can replace one page at a time.

## What the pages do

| Action | URL | What it does |
|---|---|---|
| index (or list) | `/categories` | A paginated table of the rows; every column can be sorted with `?sort=` and `?direction=`. |
| view | `/categories/view/3` | One row, then the hasOne, hasMany and belongsToMany records of the associations named in `ReadAssociations`. |
| add (or create) | `/categories/add` | A form; on POST it saves and redirects to the index with "The Category has been saved". |
| edit (or update) | `/categories/edit/3` | The same form, filled in; on POST, PUT or PATCH it saves. |
| delete | `/categories/delete/3` | POST only (anything else is 405); deletes and redirects to the index. |

- Add, edit and delete are served only when the scaffold's
  [write policy](#the-write-policy) enables them; otherwise they answer
  403 and the pages show no link or button for them.
- The columns of the index and view pages come from the table's schema,
  read on each request. A form shows the fields its allowlist names
  (`FormFields`, or `AddFields` and `EditFields`), without the primary key
  and the `created`, `modified` and `updated` columns; it chooses the input
  from the column type (number, textarea, date, time, datetime-local) and
  patches only the fields the entity makes accessible.
- A form saves only what its own controls send. Anything else in the
  request is ignored: the primary key, the timestamps, nested data for an
  associated table such as `supplier[id]` (a belongsToMany select sends
  only its `_ids`), and columns that `BeforeScaffold` removed from
  `scaffoldFields`.
- A field the entity hides from JSON (`Password string` tagged
  `json:"-"`, as bake writes it) is hidden from the scaffold too: no
  column in the index, the view page or a Related table, and no control
  in the form. A posted value for it is ignored. The scaffold cannot hash
  a password, so it never writes one, blank or not: set passwords in a
  controller of your own, as the tutorial's users controller does.
- A belongsTo key is shown as the related row's display field, linked to
  that row's page, when `ReadAssociations` names the association. In a
  form it is a select, and a belongsToMany property a multiple select, of
  the choices `AssociationOptions` returns (see
  [Associations](#associations)).
- A key that does not exist, is not a number for an integer key, or names
  a row outside the scaffold's `ScopeQuery`, is a 404 "Invalid category". Invalid data shows the form again with the
  validation errors and "Please correct errors below."
- Every form carries the CSRF token, so the routes need the CSRF
  middleware (the depot applies it to the scopes of its HTML pages).

## The write policy

A scaffold serves no write until its configuration says which, to whom
and of what. `Writes` is a set of `scaffold.AllowAdd`, `scaffold.AllowEdit`
and `scaffold.AllowDelete` (`scaffold.AllowAllWrites` for the three); its
zero value is read-only.

| Configuration | Index and view | Add, edit and delete |
|---|---|---|
| `scaffold.New(table)` or `scaffold.NewAPI(table)` | Served | 403 |
| `Writes = AllowEdit`, no `Authorize` | Served | 403 |
| `Writes = AllowEdit`, `Authorize` set | Authorized | Edit only, authorized |
| `Writes = AllowAllWrites`, `Authorize` set | Authorized | Authorized |
| `Writes = AllowAllWrites`, `AllowPublicWrites = true` | Served | Served to anyone |
| `Authorize` returns an error | That error | That error |

An enabled write action needs three things:

1. Its bit in `Writes`.
2. `Authorize`, or the explicit `AllowPublicWrites = true` of an
   application without sign-in, such as the depot. `AllowPublicWrites`
   never bypasses an `Authorize` that is set: the callback runs for every
   action either way.
3. For add and edit, an explicit list of the fields a request may set:
   `AddFields` or `EditFields`, falling back to `FormFields`. There is no
   default, so a column added to the table later is not writable until a
   list names it. Delete needs no list.

A request for an action the policy does not enable is denied with 403
before anything else runs, whatever it is called (`create` is `add`,
`update` is `edit`), whatever its method, in HTML and in JSON. The pages
leave out the links and buttons of the actions that are not served. The
method restrictions and the CSRF check of the served actions are
unchanged.

The scaffold only answers for the actions it serves itself. A method the
controller defines for an action wins over the scaffold's, and enforces
its own authorization.

## Associations

Which associations a scaffold reads and which choices it offers are two
separate settings, and both start empty.

`ReadAssociations` names the associations, by their alias exactly as the
table declares it (`"Suppliers"`, not `"suppliers"`), that the pages may
load and show: the related row's name in place of a belongsTo key on the
index, in the CSV export and on the view page, the view page's "Related"
tables, and the links to the associated controllers. An association that
is not listed is not loaded at all. Listing one loads it as the ORM
defines it, so list only what every caller of the scaffold may see.

`AssociationOptions` returns the choices of a belongsTo or belongsToMany
association for the current request. The form offers exactly those, and a
submitted foreign key or `_ids` list must be among them:

| `AssociationOptions` | The form | A submitted ID |
|---|---|---|
| Not set, and the field list names the association | 403 | 403 |
| Returns `(nil, nil)` or an empty list | No choices | Rejected with 422 |
| Returns options | Exactly those choices | Must be one of them, or 422 |
| Returns an error | That error | That error |

There is no fallback to the whole target table. An application with one
set of choices for everybody says so, as the depot's products do below;
`scaffold.OptionsFromList` turns a `FindList` result into options. A
multi-tenant application returns the current tenant's rows.

- A list with one ID outside the choices, or a malformed one, is rejected
  as a whole (the field's error is `inScope`) and nothing is saved. A flat
  `tag_ids` list is checked the same way as `tags._ids`.
- An empty foreign key and an empty `_ids` list are accepted: they clear
  the relationship.
- A value is compared with the choices exactly as it was submitted and as it
  is saved: nothing is trimmed, so `" 7"` is not the choice `"7"` and a key
  made of spaces is not an empty one.
- `_ids` must be a list. A single value in its place (`"tags": {"_ids": 3}`,
  `"tag_ids": 3`) is rejected with `inScope` and the links are left as they
  were; only the empty string, which the hidden input of a multiple select
  sends, counts as the empty list.
- A JSON add or edit answers with the saved row. Its associations are part
  of the answer only when `ReadAssociations` names them: linking a row is
  not reading it.
- A value that `BeforeMarshal` sets for an association is checked against
  the same choices whenever `AssociationOptions` is set, so return the
  stamped row among the options of its association.
- A query-string prefill (`/products/add?supplier_id=3`) selects the value
  only when the foreign key is writable and the value is among the choices.
- An edit form needs the selected rows of a belongsToMany it can write. When
  the association is not in `ReadAssociations`, the scaffold loads only the
  linked rows that are among the choices.

## Paginating and linking

`Scaffold` exposes configuration fields set after `scaffold.New`. `Paginate`
holds the index's settings, as a controller's `$paginate` did:

```go
// NewSuppliersController returns the scaffolded controller of the
// suppliers table. The Admin prefix is routing only: it does not sign
// anyone in. The depot is a public demonstration, so the writes are served
// to anyone (AllowPublicWrites); an application with real administrators
// sets Authorize instead. A supplier's page lists its products.
func NewSuppliersController(suppliers *model.SuppliersTable) *SuppliersController {
	s := scaffold.New(suppliers.Table)
	s.Paginate = paging.Settings{Order: []paging.Order{{Field: "id", Direction: "desc"}}}
	s.Writes = scaffold.AllowAllWrites
	s.AllowPublicWrites = true
	s.FormFields = []string{"name", "email"}
	s.ReadAssociations = []string{"Products"}
	return &SuppliersController{Scaffold: s}
}
```

That controller is registered as `Admin/Suppliers` and routed under the
`Admin` prefix, so its pages are at `/admin/suppliers` and their links and
redirects stay there. CakePHP 2 wrote `admin_index` style actions for prefix
scaffolding; in gocake a prefix is a controller namespace, as in CakePHP 3
and later.

Links to associated tables are reverse routed. When a target controller is
reachable only under a prefix, name it in `Prefixes` (controller name to
prefix, `""` for none):

```go
// NewProductsController returns the scaffolded controller of the
// products table. Suppliers have pages only under the Admin prefix, so
// the links to a product's supplier go there.
//
// The depot is a public demonstration without sign-in: every write is
// served to anyone (AllowPublicWrites), limited to the fields FormFields
// names. The pages show a product's associations (ReadAssociations), and
// its forms offer every supplier and category (AssociationOptions): the
// depot has one tenant, so the whole tables are the choices.
func NewProductsController(products *model.ProductsTable) *ProductsController {
	s := scaffold.New(products.Table)
	s.Prefixes = map[string]string{"Suppliers": "Admin"}
	s.Writes = scaffold.AllowAllWrites
	s.AllowPublicWrites = true
	s.FormFields = []string{"supplier_id", "name", "price", "categories"}
	s.ReadAssociations = []string{
		"Suppliers",
		"ProductDetails",
		"Categories",
		"StockMovements",
	}
	s.AssociationOptions = func(
		ctx context.Context,
		_ controller.Controller,
		alias string,
	) ([]view.Option, error) {
		switch alias {
		case "Suppliers", "Categories":
			a, err := products.GetAssociation(alias)
			if err != nil {
				return nil, err
			}
			rows, err := a.TargetTable().FindList(ctx)
			if err != nil {
				return nil, err
			}
			return scaffold.OptionsFromList(rows), nil
		default:
			return []view.Option{}, nil
		}
	}
	return &ProductsController{Scaffold: s}
}
```

Without an entry the scaffold tries the current prefix, then none. A
controller that no route reaches gets no links.

## Overriding a page

The scaffold's pages are templates like any other, looked up in this
order:

1. `templates/<Controller>/scaffold.<page>.html`, for one controller;
2. `templates/Scaffolds/<page>.html`, for every scaffolded controller;
3. the framework's own `Scaffolds/<page>.html`.

The pages are `index`, `view` and `form` (add and edit share it). An
override sees the same variables as the built-in page: `scaffoldRecords`
or `scaffoldRecord` (rows prepared for display, with their view, edit and
delete URLs), `scaffoldInputs`, `scaffoldRelated`, `scaffoldURL`, the
names `singularHumanName` and `pluralHumanName`, and the typed entity
itself under its variable name, so it can use the struct's fields. The
depot replaces the view page of a category with
`templates/Categories/scaffold.view.html`:

```html
{{assign "title" .title_for_layout -}}
<article class="category card">
<h1>Category card</h1>
<p class="name">{{.category.Name}}</p>
<dl>
	<dt>Group</dt>
	<dd>{{with .category.Group}}{{.}}{{else}}none{{end}}</dd>
	<dt>Order</dt>
	<dd>{{.category.Order}}</dd>
</dl>
</article>
```

## The look

The built-in pages are written in Bootstrap 5's markup: one `<h1>`, the
index as a `table` inside `.table-responsive` with its pagination in a
`.pagination` list, and the actions (view, edit, add, the related tables)
as buttons. Delete is a button in a POST form of its own,
`(form).PostButton`, so the pages need no inline script and work under a
strict Content-Security-Policy. The forms, the pagination items and the
flash alerts are written with the template set the application chose;
the depot picks Bootstrap's when it loads its templates:

```go
templates := view.NewTemplates(os.DirFS("templates"), debug).
	UseTemplateSet(view.TemplateSetBootstrap)
```

The layout is the application's own (`templates/layout/default.html`); it
links the Bootstrap stylesheet that `view.Assets()` serves.

## Hooks

A scaffolded controller can take part by implementing any of these
interfaces; the scaffold checks for them on each request:

| Method | Called | Its answer |
|---|---|---|
| `BeforeScaffold(ctx, action string) (bool, error)` | before every action the write policy serves, after the page's variables are set | `false` denies the action. It may set `scaffoldFields` to choose the columns shown; on add and edit it can remove fields from the configured allowlist, never add to it. |
| `ScaffoldError(ctx, action string) (bool, error)` | when `BeforeScaffold` denied the action | `false` renders the scaffold's error page; `true` means the controller handled it (if it neither renders nor redirects, its own template for the action is rendered, or without one the scaffold's page). |
| `AfterScaffoldSave(ctx, action string) (bool, error)` | after add or edit saved the row | `true` flashes the message and redirects; `false` calls `AfterScaffoldSaveError`. |
| `AfterScaffoldSaveError(ctx, action string) error` | when `AfterScaffoldSave` answered `false` | Render or redirect; if it does neither, the controller's own template for the action is rendered, or without one the scaffold's form again. |

`action` is `index`, `view`, `add`, `edit` or `delete`, whichever name the
request used.

## Baking code

Scaffolded pages cannot be changed beyond templates and hooks. The bake
commands (`github.com/gocake-dev/gocake/bake`) read the database schema
through `github.com/gocake-dev/gocake/database/schema`, whose dialects
for SQLite, MySQL and PostgreSQL describe a table's columns, indexes and
constraints, and write ordinary Go and template files that you then own. An application adds the commands it wants to its console, or registers all
built-in commands (`version`, `server`, `routes`, `migrations *`, and `bake *`)
in one call with `command.AddDefaultCommands` as the depot does:

```go
// Console adds the depot's commands.
func (a *Application) Console(commands *console.CommandCollection) *console.CommandCollection {
	return command.AddDefaultCommands(commands, a, a.routes, depotmigrations.Source()).
		Add("stock receive", depotcommand.NewStockReceiveCommand(a.tables)).
		Add("stock report", depotcommand.NewStockReportCommand(a.tables))
}
```

Run them from the module's root, after the tables have been migrated. They
connect to the application's default database:

| Command | Writes |
|---|---|
| `cake bake model Suppliers` | `model/suppliers_table.go`, `model/supplier_entity.go` and a test: columns, associations guessed from names and foreign keys, validation from the column types, application rules, and the Timestamp behavior when there is a `created` or `modified` column. |
| `cake bake controller Suppliers` | `controller/suppliers_controller.go` with index, view, add, edit and delete, and a test. `--prefix Admin` writes to `controller/admin`. |
| `cake bake template Suppliers` | `templates/Suppliers/{index,view,add,edit}.html`, and the theme stylesheet `webroot/css/style.css` (next to `templates/`; `--webroot` names another directory) if the application has none. |
| `cake bake all Suppliers` | All three. Without a name it lists the tables; `--everything` bakes them all. |
| `cake bake migration AddWeightToProducts weight:decimal` | A migration under `config/migrations` and its entry in `migrations.go`. `migrations create` is the same command. |
| `cake bake command StockCheck` | The skeleton of a console command; `middleware`, `component`, `helper`, `behavior` and `form` likewise. |
| `go run github.com/gocake-dev/gocake/cmd/bake --dsn <url> ...` | Standalone CLI that runs every `bake` command without importing your application's `model` package (useful to rebake after upstream API changes). |

Generated Go is formatted with `go/format`. A table with a composite
primary key (a plain join table) cannot be baked, since gocake's ORM needs
a single-column key; bake reports it and `--everything --force` carries on
with the other tables.

Because a Go program cannot look up tables and controllers by name at run
time, bake also keeps two wiring files up to date: `model/tables.go`
(`Tables` and `NewTables`, which makes every table and calls their
`Associate` methods) and `controller/controllers.go` (`Register`, which
registers every baked controller with a `controller.Factory`). Both are
marked `Code generated by cake bake. DO NOT EDIT.`; a package that declares
those names itself, as the depot's model package does, gets no wiring file.

## From scaffold to code

A baked controller's constructor has the same shape as a scaffolded one,
`NewCategoriesController(*model.CategoriesTable)`, so it can take the
scaffolded controller's place without touching the registration or the
routes:

```shell
cake bake controller Categories --force
cake bake template Categories
```

The first replaces the scaffolded controller with one that has the five
action methods; the second writes the four pages, which link and paginate
as the scaffolded ones did and use the same Bootstrap markup (a striped
table, button actions, the pagination component, deletes that ask for
confirmation), so restyling one restyles both.

The theme stylesheet that the first `bake template` writes sets
Bootstrap's `--bs-*` variables, with a block for readers whose system is
set to dark; the bootstrap template set's layouts link it after Bootstrap.
Bake writes it only when `webroot/css/style.css` does not exist, so once
the application has one, even `--force` leaves it alone: it is yours to
change.

One thing differs from CakePHP: bake reads the associations from the
database schema, as `bake model` guesses them, not from the table type you
wrote, because a Go program cannot load a table by name. The baked
controller and pages contain and list those associations. If your table
was written by hand with other associations, the baked code names one the
table does not have, and the page fails with "unknown association". In
the depot, for example, the schema's `categories_products` join table makes
bake give categories a `Products` association, which the depot's
`CategoriesTable` does not define. Either bake the model as well
(`cake bake all Categories`) or edit the baked controller and templates to
the associations your table has. From there the code is the
application's own, to change like any other controller.

## Declarative scaffold customization

Before copying a scaffold template or writing a `BeforeScaffold` hook,
you can configure `scaffold.Scaffold[E]` directly:

- `IndexFields`, `ViewFields` and `ExcludeFields`: choose which columns
  appear on the index and view pages (in order) or exclude columns globally.
- `FormFields`, `AddFields`, `EditFields`: the explicit allowlist of the
  fields add and edit may set, required by the
  [write policy](#the-write-policy). `AddFields` and `EditFields` override
  `FormFields` for their respective actions when set. A belongsToMany
  property (`"categories"`) is writable only when the list names it.
- `Writes`, `AllowPublicWrites`, `ReadAssociations`: see
  [The write policy](#the-write-policy) and [Associations](#associations).
- `RelatedFields`: `map[string][]string` keyed by association alias (e.g.
  `"Deals"`) or target controller name to choose columns shown in each
  `Related ...` table on `view`. By default, `view` omits the redundant
  parent foreign key and framework timestamps (`created`, `modified`,
  `updated`) and pre-fills `?<fk>=<parent_id>` on `New <Child>` links.
- `FieldOptions`: `map[string][]any` forwarded to `FormHelper.Control`
  for a specific column (e.g. `"stage": {"options", []view.Option{...}}`
  or `"value": {"step", "0.01", "min", "0"}`). Form controls also emit
  HTML5 `required` and `maxlength` from schema metadata and pre-populate
  schema `DEFAULT` values on `GET /<resource>/add`.
- `FieldFormatters`: `map[string]func(any) string` to override display
  formatting for a column (numeric `DECIMAL(p, s)` columns preserve their
  declared scale automatically, and `DATE` columns format as `2006-01-02`).
- `ScopeQuery`, `ScopeMember`, `Authorize`, `BeforeMarshal`, `AfterSave`, and
  `AssociationOptions`: build production multi-tenant CRUD controllers with
  zero hand-written actions. `ScopeQuery` filters the index and every member
  lookup (view, edit, delete and `LoadAuthorized`): a row outside it is the
  same 404 as a missing one, while a row inside it that `Authorize` denies is
  a 403. `ScopeMember`, when set, replaces `ScopeQuery` for member lookups
  and receives the action, for applications whose member permissions differ
  by action; it must apply the tenant filter itself. A scope that returns a
  nil query without an error fails the request (`scaffold.ErrNilScope`)
  instead of querying unscoped. A scope that returns `q.Limit(0)` is the
  empty scope and stays empty: member lookups are a 404, the index has no
  rows and a CSV export only its header. `BeforeMarshal` injects server-owned fields
  (`organization_id`, `requester_id`, `status`) before marshaling and
  validation even when omitted from form fields; `AssociationOptions` (with
  `scaffold.OptionsFromList`) supplies the choices of `BelongsTo` and
  `BelongsToMany` selects and rejects any other submitted ID; `AfterSave`
  runs side effects with the saved `*E`.
- `Filters`: declare exact-match dropdown filters (`scaffold.FilterExact`)
  or case-insensitive substring search filters (`scaffold.FilterSearch`,
  portable across SQLite, PostgreSQL, and MySQL) to render a Bootstrap
  filter bar on `index` and apply validated `WHERE` clauses automatically.
- **Named UI slots**: the built-in `Scaffolds/*.html` templates expose
  `scaffold.index.actions` / `<scope>.index.actions`,
  `scaffold.view.sidebar` / `<scope>.view.sidebar`,
  `scaffold.view.after_details` / `<scope>.view.after_details`, and
  `scaffold.form.after_fields` / `<scope>.form.after_fields` so plugins can
  inject panels and actions with zero template overrides.
- **Soft-delete awareness**: when the table has an attached
  `*orm.SoftDeleteBehavior`, its `deleted_at` column is automatically omitted
  from index tables, detail views, and CSV exports unless explicitly named
  in `IndexFields` or `ViewFields`; a form shows it only when its field
  list names it.
- **Custom fields**: when the table has an attached `*orm.CustomFieldsBehavior`
  (or `CustomFields` / `CustomFieldsFunc` is set on `Scaffold[E]`), add/edit
  forms automatically render typed `custom_fields[<key>]` controls with
  field-level validation errors, marshal HTML form and nested JSON payloads
  into the `json.RawMessage` column, display labeled values on `view`, and
  expand active custom fields into individual labeled columns in CSV exports.
  Custom fields are written through their column, so the column
  (`custom_fields` by default) must be in the form's field list like any
  other writable field: left out of `FormFields` / `AddFields` /
  `EditFields`, named in `ExcludeFields` or removed by `BeforeScaffold`, the
  form shows no custom field controls and submitted custom field values are
  ignored.
- **Opt-in CSV export**: set `ExportCSV: true` (and optional `ExportCSVMaxRows`,
  default `10000`) to stream RFC 4180 CSV via `cakehttp.StreamResponse` in
  bounded batches on `GET /<controller>?format=csv` or `Accept: text/csv`,
  deterministically ordered and honoring `Authorize("index")`, `ScopeQuery`,
  `Filters`, `IndexFields`, `CustomFields`, and `FieldFormatters`. Leading
  formula triggers (`=`, `+`, `-`, `@`, `\t`, `\r`) are neutralized with a
  leading `'` by default (set `ExportCSVAllowFormulas: true` to opt out).
- Failed `AddDelete` application rules and database foreign-key conflicts
  flash an error alert (`alert-danger`) and redirect back to the index (or
  return `409 Conflict` JSON in API mode).

## JSON / REST API mode

Set `s.JSON = true` or construct with `scaffold.NewAPI(table)` to serve a
full JSON REST API with no templates required (scaffolds also auto-negotiate
JSON when a request sends `Accept: application/json` or uses the `.json`
route extension):

- `GET /` → `200` `{"<pluralVar>": [...], "paging": {...}}`
- `GET /{id}` → `200` `{"<singularVar>": {...}}` (or `404` JSON)
- `POST /` → `201` `{"<singularVar>": {...}}` or `422` `{"errors": {...}}`
- `PUT` / `PATCH /{id}` → `200` or `422` JSON
- `DELETE /{id}` → `200` `{"deleted": true}` or `409` JSON on conflict

The writes are subject to the [write policy](#the-write-policy): until
`Writes` enables them, `POST`, `PUT`, `PATCH` and `DELETE` answer `403`.

Custom actions on a scaffolded controller can reuse the scaffold's `ScopeQuery`
and `Authorize` configuration without duplicating policy checks via
`c.ScopedFind(ctx, c)` (collection queries) and `c.LoadAuthorized(ctx, c, action, id)`
(single-record member actions and sub-resources; the lookup runs through the
member scope, so a record of another tenant is not found). `LoadAuthorized`
enforces the write policy before any lookup when `action` is `"add"`, `"edit"`,
or `"delete"`, and requires `Authorize` (or `AllowPublicWrites`) for any custom
non-read action (`action != "index" && action != "view"`). Bootstrap a template-free JSON
API skeleton with `gocake new --api <app>`.

```go
// NewTicketsAPI returns a tenant-scoped JSON REST scaffold controller.
func NewTicketsAPI(tickets *orm.Table[Ticket], onCreate func(*Ticket)) *TicketsController {
	s := scaffold.NewAPI(tickets)
	s.Writes = scaffold.AllowAllWrites
	s.AddFields = []string{"subject", "priority"}
	s.EditFields = []string{"subject", "status", "priority"}
	s.ScopeQuery = func(_ context.Context, ctrl controller.Controller, q *orm.Query[Ticket]) (*orm.Query[Ticket], error) {
		tc := ctrl.(*TicketsController)
		return q.Where(map[string]any{"Tickets.organization_id": tc.OrgID}), nil
	}
	s.Authorize = func(_ context.Context, ctrl controller.Controller, _ string, t *Ticket) error {
		tc := ctrl.(*TicketsController)
		if t != nil && t.OrganizationID != 0 && t.OrganizationID != tc.OrgID {
			return cakehttp.NewForbiddenError("cross-tenant access denied")
		}
		return nil
	}
	s.BeforeMarshal = func(_ context.Context, ctrl controller.Controller, action string, data map[string]any) error {
		if action == "add" {
			tc := ctrl.(*TicketsController)
			data["organization_id"] = tc.OrgID
			data["requester_id"] = tc.UserID
			data["status"] = "open"
		}
		return nil
	}
	s.AfterSave = func(_ context.Context, _ controller.Controller, action string, entity *Ticket) error {
		if action == "add" && onCreate != nil {
			onCreate(entity)
		}
		return nil
	}
	s.Filters = []scaffold.Filter{
		{Field: "status", Options: []view.Option{{Value: "open", Text: "Open"}, {Value: "closed", Text: "Closed"}}},
		{Field: "subject", Mode: scaffold.FilterSearch, Param: "q"},
	}
	return &TicketsController{Scaffold: s}
}
```
