---
title: "Coming from CakePHP"
group: "Getting Started"
weight: 50
description: "How CakePHP's application layout, classes and idioms map to gocake: the application, controllers, tables and entities, templates, routes, migrations, commands and configuration."
---

gocake keeps CakePHP's conventions and names wherever Go allows: tables
are named after their alias, controllers after their URL, actions after
their method, and templates sit at `templates/<Controller>/<action>`. What
changes is how things are found. PHP looks classes up by name at run time;
a Go program is compiled, so an application constructs its tables and
controllers itself and hands them to the framework. This page goes through
an application layer by layer, with samples from `examples/blog`, the
port of CakePHP's CMS tutorial.

## The application's layout

| CakePHP | gocake (as `examples/blog` lays it out) |
|---|---|
| `src/Application.php` | `app/application.go`: a type with `Bootstrap`, `Middleware`, `Handle` and `Console` methods |
| `bin/cake` | `cmd/cake/main.go`, the application's own binary: `go build ./cmd/cake` |
| `config/routes.php` | `config/routes.go`, a function taking a `*routing.RouteBuilder` |
| `config/app.php`, `config/app_local.php` | Go code in `Bootstrap`, reading environment variables |
| `config/Migrations/` | `config/migrations/`, one Go file per migration and a `Source()` listing them |
| `src/Controller/` | `controller/` |
| `src/Model/Table/`, `src/Model/Entity/` | `model/<name>_table.go` and `model/<name>_entity.go` in one package |
| `templates/`, `templates/layout/`, `templates/element/` | the same directories, with `.html` files in Go's `html/template` syntax |
| `webroot/` | `webroot/`, served by `routing.NewAssetMiddleware` |
| `src/Command/` | `command/` (the depot's) |

The directory names are the examples' choice, not the framework's: the
framework is told where things are, so any Go package layout works.

## The application

CakePHP's `Application` class builds the middleware queue, and the
framework then finds the controller for a routed request. In gocake the
application does the last step too, through a `controller.Factory` it
filled at start:

```go
// Handle passes a routed request to its controller.
func (a *Application) Handle(req *cakehttp.ServerRequest) (*cakehttp.Response, error) {
	return a.controllers.Handle(req)
}
```

The factory maps controller names (`"Articles"`, `"Admin/Suppliers"` with
a prefix) to functions that make a new controller for each request; this
is where a controller gets its tables, as constructor arguments rather
than through `fetchTable()`. The `Middleware` method builds the queue
much as `Application::middleware()` does, with `cakehttp`, `routing` and
`authentication` middleware in place of CakePHP's.

`bin/cake` becomes a `main` package that hands the application to the
console runner:

```go
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code, err := console.NewCommandRunner(app.New(), "cake").Run(ctx, os.Args, nil)
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
	}
	os.Exit(code)
}
```

The same binary is the web server (`cake server`) and the console.

## Configuration

There is no `Configure` class and no `config/app.php`. An application
configures the framework in Go, in its `Bootstrap` method, and takes what
varies between machines from the environment. The blog reads
`DATABASE_URL`, `SECURITY_SALT` and `APP_BASE_URL`:

| CakePHP | gocake |
|---|---|
| `ConnectionManager::setConfig('default', [...])` or `DATABASE_URL` | `datasource.ParseDSN(url)` then `datasource.SetConfig("default", config)` |
| `Security::setSalt()` | `utility.SetSalt(salt)` |
| `App.fullBaseUrl` | `routing.SetFullBaseURL(url)` |
| `debug` | the blog's `DEBUG=true`, which makes `view.NewTemplates` re-read templates on every request |

Connection URLs look like CakePHP's: `sqlite:///path/to/file.sqlite`,
`mysql://user:password@host/database`,
`postgres://user:password@host/database`.

## Routes

`RouteBuilder` has CakePHP's methods under Go names: `Scope`, `Prefix`,
`Connect`, `Fallbacks`, `Resources`, `SetExtensions`, `SetRouteClass`,
`RegisterMiddleware` and `ApplyMiddleware`. A closure takes the place of
the PHP callback:

```go
func Routes(routes *routing.RouteBuilder) {
	routes.SetRouteClass(routing.DashedRouteClass)
	routes.SetExtensions("json")
	routes.Scope("/articles", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/tagged/*", map[string]string{"controller": "Articles", "action": "tags"}, routing.RouteOptions{})
	})
	routes.Scope("/", nil, func(builder *routing.RouteBuilder) {
		builder.Connect("/", map[string]string{"controller": "Articles", "action": "index"}, routing.RouteOptions{})
		builder.Fallbacks(nil)
	})
}
```

Route defaults are a `map[string]string` where PHP had an array, and
options a `routing.RouteOptions` struct. `cake routes` lists them as
CakePHP's command does.

## Controllers

A controller is a struct that embeds `controller.BaseController`; its
tables are fields. An action is an exported method that takes a
`context.Context` and the passed parameters, typed, and returns an error:

```go
// View shows the article with the slug and its tags, or answers 404.
func (c *ArticlesController) View(ctx context.Context, slug string) error {
	article, err := c.Articles.Find().Contain("Tags").Where(map[string]any{c.Articles.AliasField("slug"): slug}).FirstOrFail(ctx)
	if err != nil {
		return err
	}
	c.Set("article", article)
	c.ViewBuilder().SetOption("serialize", []string{"article"})
	return nil
}
```

| CakePHP | gocake |
|---|---|
| `public function view($slug)` | `func (c *ArticlesController) View(ctx context.Context, slug string) error`; an `int` parameter answers 404 for a non-number, `...string` takes the rest of the path |
| `$this->set('article', $article)` | `c.Set("article", article)` |
| `return $this->redirect([...])` | `return c.Redirect("/articles")` |
| `$this->Flash->success()` | `c.Flash().Success(...)` |
| `$this->request->is('post')`, `getData()` | `c.Request().IsMethod("post")`, `c.Request().ParsedBody()` |
| `$this->paginate($query)` | `controller.Paginate(ctx, c, query, paging.Settings{...})` |
| `beforeFilter(EventInterface $event)` | `BeforeFilter(ctx context.Context) error` |
| throwing `NotFoundException` | returning `cakehttp.NewNotFoundError(...)`; an error from `FirstOrFail` is a 404 already |
| `$this->addViewClasses([JsonView::class])` | `c.AddViewClasses(view.JSONView)` |

An action that renders nothing explicitly renders
`templates/<Controller>/<action>.html` in `templates/layout/default.html`,
as in CakePHP.

## Tables and entities

An entity is a struct that embeds `orm.Entity`, with one typed field per
column; a table embeds `*orm.Table[E]`, so its queries return `*E`.
Accessible fields, which CakePHP declares in `$_accessible`, are a method:

```go
// Accessible opens the title, body, published flag and tag string to
// form data. The
// slug comes from the title, the author from the login, and the key and
// timestamps from the table, so a form cannot set any of them.
func (Article) Accessible() map[string]bool {
	return map[string]bool{"title": true, "body": true, "published": true, "tag_string": true}
}
```

What `initialize()` does in a CakePHP table, the constructor does here:
associations, validation, behaviors and callbacks.

```go
// NewArticlesTable returns the articles table on the default connection:
// articles are validated, get a slug from their title when they are
// created, keep their created and modified times, and have many tags
// through articles_tags, which a save replaces with the tags of the
// article's tag string.
func NewArticlesTable(tags *TagsTable) *ArticlesTable {
	t := &ArticlesTable{Table: orm.NewTable[Article](orm.TableConfig{Alias: "Articles"}), Tags: tags}
	orm.AddBelongsToMany(t.Table, "Tags", tags.Table, orm.BelongsToManyConfig{
		ForeignKey:       "article_id",
		TargetForeignKey: "tag_id",
	})
	t.SetValidator(orm.DefaultValidator, t.validationDefault(validation.NewValidator()))
	t.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	t.OnBeforeSave(t.beforeSave)
	return t
}
```

| CakePHP | gocake |
|---|---|
| `$this->belongsToMany('Tags')` | `orm.AddBelongsToMany(t.Table, "Tags", tags.Table, config)`, and `AddBelongsTo`, `AddHasOne`, `AddHasMany` |
| `validationDefault(Validator $v)` | a method that fills a `*validation.Validator`, set with `SetValidator` |
| `$this->addBehavior('Timestamp')` | `t.AddBehavior("Timestamp", &orm.TimestampBehavior{})` |
| `beforeSave(EventInterface $e, $entity, $options)` | `t.OnBeforeSave(func(ctx, ev, entity, isNew) error)`; afterSave, afterSaveCommit, beforeDelete, afterDelete, afterDeleteCommit, beforeRules and afterRules have `OnAfterSave`, ... `OnAfterRules` |
| `find()->where([...])->contain([...])` | `Find().Where(map[string]any{...}).Contain("Tags")` |
| `findTagged(SelectQuery $q, array $tags)` | an ordinary method returning `*orm.Query[Article]` |
| `patchEntity()`, `save()` | `PatchEntity(ctx, entity, data)`, `Save(ctx, entity)` |
| `$entity->isDirty('title')` | `entity.IsDirty("title")` |
| virtual fields | a struct field tagged `orm:"tag_string,virtual"` |

The table name comes from the alias (`Articles` → `articles`) unless
`TableConfig` names it. `setTable`, `setAlias`, `setDisplayField` and
`setConnection` are the `Table`, `Alias`, `DisplayField` and `Connection`
fields of `TableConfig`: a table is configured once, before requests
share it. `__debugInfo()` is `t.DebugInfo()`, and the entity class is
the table's type parameter, so there is no `setEntityClass`.

## Templates and helpers

Templates are Go's `html/template`, so output is escaped by default and
there is no `h()`. Helpers are functions the template calls:

| CakePHP | gocake template |
|---|---|
| `<?= $this->Form->create($article) ?>` | `{{(form).Create .article}}`, then `(form).Control`, `(form).Button`, `(form).End` |
| `$this->Form->postLink(...)` | `{{(form).PostLink "Delete" url "confirm" "Are you sure?"}}`; writes an inline `onclick`, so strict-CSP pages use PostButton |
| `$this->Form->postButton(...)` | `{{(form).PostButton "Delete" url "confirm" "Are you sure?" "form.class" "d-inline"}}`; with the bootstrap set no inline script (`view.ConfirmScript` asks) |
| `$this->Paginator->sort('title')` | `{{(paginator).Sort "title"}}`, `(paginator).Prev`, `(paginator).Next` |
| `$this->Flash->render()` | `{{(flash).Render "flash"}}` |
| `$this->element('name', [...])` | `{{element "name" "key" value}}` |
| `$this->assign('title', ...)`, `$this->fetch('content')` | `{{assign "title" "..."}}`, `{{fetch "content"}}` |
| `$this->Identity->isLoggedIn()` | `{{(identity).IsLoggedIn}}`, a helper the blog adds with `AddHelper` |

Options are name/value pairs after the positional arguments, where PHP
had an options array. Entities are passed as typed values, so a template
reads their Go fields: `{{.article.Title}}`.

## Migrations

A migration is a type embedding `migrations.BaseMigration` with a `Change`
(or `Up` and `Down`) method, and the table builder of the Migrations
plugin: `m.Table("articles", nil).AddColumn(...).AddIndex(...).Create(ctx)`.
Since nothing is discovered by file name, each package of migrations has a
`Source` that lists them with their versions:

```go
// Source returns the migrations of the package.
func Source() *migration.Source {
	return migration.NewSource().
		Add(20240101000000, &CreateCmsSchema{})
}
```

`cake bake migration` writes a new migration file and keeps that list up
to date. The application adds `migrations migrate`, `rollback` and
`status` to its console with that source; they take the plugin's options
(`--target`, `--date`, `--count`, `--fake`).

## Console commands

A command embeds `console.BaseCommand` and has an `Execute` method;
`Description` and `BuildOptionParser` are optional, as in CakePHP:

```go
// StockReportCommand prints every product with its SKU and stock, the sum
// of its movements: `cake stock report`.
type StockReportCommand struct {
	console.BaseCommand
	tables *model.Tables
}
```

```go
// Execute prints a table of the products, ordered by id: id, SKU, name
// and stock, the stock aligned right.
func (c *StockReportCommand) Execute(ctx context.Context, _ *console.Arguments, io *console.ConsoleIo) (int, error) {
```

The application registers commands by name in its `Console` method
(`commands.Add("stock report", ...)`) rather than having them discovered
in `src/Command`. `console.ConsoleIo` has `Out`, `Err`, `Ask` and the
helpers (`console.NewTableHelper(io)`), and `console.CodeSuccess` and
`console.CodeError` are the exit codes.

For tests, `github.com/gocake-dev/gocake/console/consoletest` has the
stand-ins for a terminal: `consoletest.NewStubOutput()` records the lines
a command writes, and `consoletest.NewStubInput("y", "n")` answers its
questions in order, failing with `consoletest.ErrMissingInput` when it
asks more than it was given.

## Network

`github.com/gocake-dev/gocake/network` ports `Cake\Network\Socket` over
Go's `net` and `crypto/tls` (`NewSocket`, `Connect`, `Read`, `Write`,
`EnableCrypto`, TCP/UDP/TLS/Unix sockets and flat `ssl_*` options).

## Authentication

The Authentication plugin is `github.com/gocake-dev/gocake/authentication`:
a `Service` with session and form authenticators, a password identifier
over an ORM resolver, the middleware, a component for controllers
(`AllowUnauthenticated`) and the identity helper for templates. The blog
logs users in with it. The Authorization plugin is not ported yet.

## Where the ported tests are

CakePHP's tests are ported as Go tests, and the larger test directories are
split by area into packages that hold only tests. They exercise the
framework through its public API on SQLite, MySQL and PostgreSQL, so they
are a place to look for a worked example of a feature. Each test names the
CakePHP case it ports in a `// Ports:` comment.

For `tests/TestCase/ORM`:

| Mostly ports | gocake package |
|---|---|
| `Association/HasManyTest`, `BelongsToTest`, `AssociationCollectionTest` | `github.com/gocake-dev/gocake/orm/associationtest` |
| `Association/BelongsToManyTest` and its marshalling | `github.com/gocake-dev/gocake/orm/belongstomanytest` |
| `Behavior/*Test`, `BehaviorRegistryTest` | `github.com/gocake-dev/gocake/orm/behaviortest` |
| `CompositeKeysTest`, composite `BelongsToMany` and `MarshallerTest` cases | `github.com/gocake-dev/gocake/orm/compositekeytest` |
| `Query/SelectQueryTest` contain cases, `EagerLoaderTest` | `github.com/gocake-dev/gocake/orm/containtest` |
| `MarshallerTest`, `EntityTest` | `github.com/gocake-dev/gocake/orm/marshaltest` |
| `Query/SelectQueryTest`, `ResultSetTest` | `github.com/gocake-dev/gocake/orm/querytest` |
| `Query/QueryRegressionTest` | `github.com/gocake-dev/gocake/orm/regressiontest` |
| `RulesCheckerIntegrationTest`, `Rule/*Test` | `github.com/gocake-dev/gocake/orm/rulestest` |
| `TableTest` save and delete cases | `github.com/gocake-dev/gocake/orm/savetest` |
| `TableTest` find cases, `TableComplexIdTest`, `ColumnSchemaAwareTypeIntegrationTest` | `github.com/gocake-dev/gocake/orm/tablefindtest` |
| the rest of `TableTest`, `Locator/TableLocatorTest` | `github.com/gocake-dev/gocake/orm/tabletest` |
| `Behavior/TranslateBehavior*Test`, `TranslateTraitTest` | `github.com/gocake-dev/gocake/orm/translatetest` |
| `Behavior/TreeBehaviorTest` | `github.com/gocake-dev/gocake/orm/treetest` |

For `tests/TestCase/Database`, the tests that need the package's internals
stay in `github.com/gocake-dev/gocake/database` itself: the driver
configuration cases, part of `ConnectionTest` and `SelectQueryTest`'s core
cases. The rest are here:

| Mostly ports | gocake package |
|---|---|
| `ConnectionTest`, `Log/LoggedQueryTest`, `DriverTest`, `Exception/QueryExceptionTest` | `github.com/gocake-dev/gocake/database/connectiontest` |
| `Expression/*Test`, `FunctionsBuilderTest`, `ValueBinderTest` | `github.com/gocake-dev/gocake/database/expressiontest` |
| `Query/SelectQueryTest`, `QueryTest`, `QueryTests/*Test` | `github.com/gocake-dev/gocake/database/querytest` |
| `Type/*Test`, `TypeFactoryTest` | `github.com/gocake-dev/gocake/database/typetest` |
| `Query/InsertQueryTest`, `UpdateQueryTest`, `DeleteQueryTest` | `github.com/gocake-dev/gocake/database/writetest` |

For `tests/TestCase/Http`, the HTTP client lives in `github.com/gocake-dev/gocake/cakehttp/client`, and the ported public-API tests are split by area:

| Mostly ports | gocake package |
|---|---|
| `ClientTest`, `Client/*Test`, `TestSuite/HttpClientTraitTest` | `github.com/gocake-dev/gocake/cakehttp/client` |
| `Cookie/*Test`, `HeaderUtilityTest`, `LinkTest`, `LinkProviderTest` | `github.com/gocake-dev/gocake/cakehttp/cookietest` |
| `Middleware/*Test`, `MiddlewareQueueTest`, `Session/*Test`, `BaseApplicationTest`, `ServerTest`, `RunnerTest` | `github.com/gocake-dev/gocake/cakehttp/middlewaretest` |
| `ServerRequestTest`, `ServerRequestFactoryTest`, `*FactoryTest` | `github.com/gocake-dev/gocake/cakehttp/requesttest` |
| `ResponseTest`, `CorsBuilderTest`, `ResponseEmitterTest`, `Response/*Test` | `github.com/gocake-dev/gocake/cakehttp/responsetest` |

For `tests/TestCase/View`, the ported public-API tests are split by area:

| Mostly ports | gocake package |
|---|---|
| `ViewTest`, `ViewBuilderTest`, `ViewVarsTraitTest`, `CellTest`, `XmlViewTest`, `StringTemplateTest`, `StringTemplateTraitTest` | `github.com/gocake-dev/gocake/view/viewtest` |
| `HelperTest`, `HelperRegistryTest`, `HtmlHelperTest`, `UrlHelperTest`, `TimeHelperTest`, `TextHelperTest`, `NumberHelperTest`, `BreadcrumbsHelperTest`, `FlashHelperTest` | `github.com/gocake-dev/gocake/view/helpertest` |
| `Helper/PaginatorHelperTest` | `github.com/gocake-dev/gocake/view/paginatortest` |
| `Widget/*Test` (`WidgetLocator`, `Basic`, `Button`, `Checkbox`, `DateTime`, `File`, `Label`, `MultiCheckbox`, `Radio`, `SelectBox`, `Textarea`) | `github.com/gocake-dev/gocake/view/widgettest` |
| `Form/*ContextTest`, `Form/ContextFactoryTest`, `Helper/FormHelperTest` | `github.com/gocake-dev/gocake/view/formtest` |

For `tests/TestCase` in the Migrations plugin, the tests that exercise adapter
internals stay in `github.com/gocake-dev/gocake/migrations`, and the public
API tests are split into:

| Mostly ports | gocake package |
|---|---|
| `Db/Adapter/*Test`, `Db/Table/*Test` (public API) | `github.com/gocake-dev/gocake/migrations/adaptertest` |
| `Migration/*Test`, `MigrationsTest`, `Config/*Test`, `Util/*Test`, `Middleware/*Test`, `TestSuite/MigratorTest` | `github.com/gocake-dev/gocake/migrations/managertest` |
| `Command/*Test`, `View/Helper/MigrationHelperTest`, `MigrationsPluginTest` | `github.com/gocake-dev/gocake/migrations/commandtest` |

## What is not here

The [not-ported](/not-ported/) page lists PHP-specific pieces that are left
out or done differently in Go and why, and [scaffolding](/scaffolding/)
covers the scaffold and the bake commands.
