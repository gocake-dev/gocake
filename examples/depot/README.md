# GoCake Depot — Scaffolding, JSON REST API & CLI Example

An inventory management application (`Suppliers`, `Products`, `ProductDetails`, `Categories`, and `StockMovements`) demonstrating how GoCake combines **zero-boilerplate HTML scaffolding**, **prefix routing**, **stateless JSON REST endpoints**, **rich ORM associations**, and **custom CLI commands** in one binary.

![GoCake Scaffold CRUD Demo](../../docs/assets/readme/scaffold-crud.gif)

## What You'll Learn Here

- **Dynamic Scaffolding (`scaffold`)** — full Bootstrap 5 index, view, add, edit, and delete pages for `Categories`, `Products`, and `Admin/Suppliers` with **0 CRUD action methods** and **0 CRUD templates**, and an explicit write policy (this example's writes are [intentionally public](#this-examples-crud-is-intentionally-public))
- **Per-Controller Template Overrides** — customize a single scaffold page (`templates/Categories/scaffold.view.html`) without touching the others
- **Prefix Routing & Scoped Middleware** — apply CSRF protection to HTML scopes (`/` and `/admin`) while keeping `/api` completely stateless and cookie-free
- **RESTful JSON API (`routing.Resources`)** — top-level and nested resources (`/api/products/{product_id}/movements`) with `.json` extension support
- **All 4 ORM Association Types + Virtual Fields** — `BelongsTo`, `HasOne`, `HasMany`, `BelongsToMany`, SQL-keyword column quoting (`"group"`, `"order"`), and computed virtual fields (`Product.Stock`)
- **One-Line Built-in CLI + Custom Commands** — `command.AddDefaultCommands` (`server`, `routes`, `migrations *`, `bake *`) plus custom `stock receive` and `stock report` commands

---

## Run It in 3 Commands

From the repository root:

```bash
cd examples/depot
go run ./cmd/cake migrations migrate
go run ./cmd/cake server
```

Open **http://localhost:8765/products** (or `/categories`, `/admin/suppliers`) in your browser. By default it creates `tmp/depot.sqlite` automatically.

### Try the CLI Commands

```bash
go run ./cmd/cake routes                                  # List all HTML + JSON API routes
go run ./cmd/cake stock report                            # Print a formatted stock table
go run ./cmd/cake stock receive SKU-001 25 --note "Restock"
go run ./cmd/cake migrations status                       # Check migration state
go run ./cmd/cake bake all --help                         # Inspect schema code-generation commands
```

### Try the Stateless JSON API

```bash
# Create a supplier
curl -s -X POST http://localhost:8765/api/suppliers \
  -H "Content-Type: application/json" \
  -d '{"name":"Nordic Roasters","email":"orders@nordicroasters.example"}'

# Create a product with nested HasOne detail
curl -s -X POST http://localhost:8765/api/products \
  -H "Content-Type: application/json" \
  -d '{"supplier_id":1,"name":"Espresso Grinder","price":"249.00","product_detail":{"sku":"SKU-001","weight":1850}}'

# Record and list nested stock movements
curl -s -X POST http://localhost:8765/api/products/1/movements \
  -H "Content-Type: application/json" \
  -d '{"quantity":40,"note":"Initial delivery"}'

curl -s http://localhost:8765/api/products/1/movements
```

---

## Project Layout

| Path | Purpose |
|---|---|
| [`cmd/cake/main.go`](cmd/cake/main.go) | CLI entrypoint (`console.CommandRunner`) |
| [`app/application.go`](app/application.go) | App bootstrap, controller registration, middleware queue, and `command.AddDefaultCommands` |
| [`config/routes.go`](config/routes.go) | HTML scopes (with CSRF), `Admin` prefix, and stateless `/api` REST `Resources` |
| [`config/migrations/`](config/migrations) | 6 migrations creating `suppliers`, `products`, `product_details`, `categories`, `categories_products`, and `stock_movements` |
| [`model/`](model) | Entities & tables wiring `BelongsTo`, `HasOne`, `HasMany`, `BelongsToMany`, validation, rules, and `FindWithStock` |
| [`controller/`](controller) | Scaffolded HTML controllers (`Categories`, `Products`, `Admin/Suppliers`) + JSON REST controllers under [`controller/api/`](controller/api) |
| [`command/`](command) | Custom CLI commands: [`stock_receive_command.go`](command/stock_receive_command.go) and [`stock_report_command.go`](command/stock_report_command.go) |
| [`templates/`](templates) | Layout ([`layout/default.html`](templates/layout/default.html)) plus one single scaffold override ([`Categories/scaffold.view.html`](templates/Categories/scaffold.view.html)) |

---

## Key Patterns Explained

### 1. Zero-Action HTML Scaffolding ([`controller/products_controller.go`](controller/products_controller.go))

Embedding `*scaffold.Scaffold[model.Product]` gives `ProductsController` working `index` and `view` pages, and `add`, `edit`, and `delete` pages once its write policy enables them. Setting `Prefixes` tells the scaffold to link each product's `Supplier` to `/admin/suppliers/view/{id}`:

```go
type ProductsController struct {
	controller.BaseController
	*scaffold.Scaffold[model.Product]
}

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

A scaffold is closed by default, so the constructor says what the depot opens:

| Setting | What it opens |
|---|---|
| `Writes = scaffold.AllowAllWrites` | The add, edit, and delete actions (a scaffold is read-only without it) |
| `AllowPublicWrites = true` | Those writes to anyone, without an `Authorize` callback |
| `FormFields` | The only fields a form may set |
| `ReadAssociations` | The associations the pages load and show |
| `AssociationOptions` | The choices the forms offer for `supplier_id` and `categories`; any other submitted ID is rejected with 422 |

#### This example's CRUD is intentionally public

The depot has no users and no sign-in: it is a demonstration you run on your own machine. Its three scaffolded controllers (`Categories`, `Products`, `Admin/Suppliers`) therefore set `AllowPublicWrites = true`, which serves their writes to anyone who can reach the server. That is a deliberate, visible opt-in. **Do not copy it into an application that holds real data**: set `Authorize` instead (or `authorization.BindScaffold`), and leave `AllowPublicWrites` unset.

`Admin` in `/admin/suppliers` is a **routing prefix**, not authentication. A prefix chooses the controller namespace and the URL (`Admin/Suppliers` → `/admin/suppliers`); it does not sign anyone in or restrict who may call the controller. Protecting a prefix takes authentication middleware on its routes plus `Authorize` on its scaffolds. The CSRF middleware on the HTML scopes is still required for every form post, public or not.

The handwritten JSON controllers under [`controller/api/`](controller/api) are not scaffolds and do their own request handling.

### 2. Overriding a Single Scaffold Page ([`templates/Categories/scaffold.view.html`](templates/Categories/scaffold.view.html))

Drop a template at `templates/<Controller>/scaffold.<page>.html` to customize just that view—all other pages continue using the built-in Bootstrap 5 scaffold templates.

### 3. Scoped CSRF Middleware ([`config/routes.go`](config/routes.go))

Instead of putting CSRF globally and adding exclusions, `config/routes.go` registers `"csrf"` on the `RouteBuilder` and applies it only to the HTML scopes (`/` and `Admin`). Requests under `/api` never start a session or require a CSRF token:

```go
routes.RegisterMiddleware("csrf", cakehttp.NewCsrfProtectionMiddleware(cakehttp.CsrfConfig{HTTPOnly: true}))
routes.Prefix("Api", nil, func(builder *routing.RouteBuilder) {
	builder.SetExtensions("json")
	builder.Resources("Suppliers", routing.ResourceOptions{}, nil)
	builder.Resources("Products", routing.ResourceOptions{}, func(products *routing.RouteBuilder) {
		products.Resources("StockMovements", routing.ResourceOptions{
			Path: "movements", Only: []string{"index", "create"},
		}, nil)
	})
	builder.Resources("Categories", routing.ResourceOptions{}, nil)
})
```

### 4. One-Line Built-in CLI + Custom Commands ([`app/application.go`](app/application.go))

`command.AddDefaultCommands` registers `version`, `server`, `routes`, `migrations *`, and every `bake *` generator in one line, then chains the app's own commands:

```go
func (a *Application) Console(commands *console.CommandCollection) *console.CommandCollection {
	return command.AddDefaultCommands(commands, a, a.routes, depotmigrations.Source()).
		Add("stock receive", depotcommand.NewStockReceiveCommand(a.tables)).
		Add("stock report", depotcommand.NewStockReportCommand(a.tables))
}
```

---

## Configuration & Tests

| Environment Variable | Default | Description |
|---|---|---|
| `DATABASE_URL` | `sqlite:///.../tmp/depot.sqlite` | SQLite, PostgreSQL, or MySQL DSN |
| `SECURITY_SALT` | Random per run | Signing key for CSRF tokens |
| `APP_BASE_URL` | *(empty)* | Optional public base URL for absolute redirects |
| `DEBUG` | `false` | Set `true` to reload templates on every request and show detailed errors |

```bash
# Run unit tests
go test ./examples/depot/...

# Run black-box acceptance suite (HTML scaffold + JSON API + CLI)
(cd ../../acceptance/depot && ACCEPTANCE_DB=sqlite go test -count=1 .)
```

See also: [`docs/content/scaffolding.md`](../../docs/content/scaffolding.md) · [`examples/quickstart`](../quickstart) · [`examples/blog`](../blog)
