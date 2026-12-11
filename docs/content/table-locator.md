---
title: "Table Locator"
linkTitle: "Table Locator"
group: "ORM"
weight: 10
description: "Finding tables by name: orm.TableLocator builds each registered table once, and datasource.ModelAware fetches a model by name from the locator of its repository type."
---

Most gocake code holds its tables in typed fields: a controller gets
`*model.ArticlesTable` when the application is built. Code that only
knows a table's name (a plugin, a generic command, a component that
works on whatever model its controller names) asks a locator instead.
The locator types live in `github.com/gocake-dev/gocake/datasource`;
the locator of tables is `orm.TableLocator` in
`github.com/gocake-dev/gocake/orm`.

| CakePHP | gocake |
|---|---|
| `TableLocator`, `$this->getTableLocator()` | `*orm.TableLocator`, `orm.Tables()` |
| a table class found from its alias | `tables.Register("Articles", builder)` |
| `$locator->get('Articles')` | `tables.Get("Articles")` |
| `$locator->set()`, `exists()`, `remove()`, `clear()` | `Set`, `Exists`, `Remove`, `Clear` |
| `LocatorInterface`, `AbstractLocator` | `datasource.Locator`, `*datasource.RepositoryLocator` |
| `FactoryLocator::add('Table', ...)`, `get()`, `drop()` | `datasource.AddFactoryLocator`, `FactoryLocator`, `DropFactoryLocator` |
| `ModelAwareTrait`, `$this->fetchModel()` | embed `datasource.ModelAware`, `FetchModel(name, type)` |
| `$locator->get('Articles', $options)`, `setConfig()`, `getConfig()` | `tables.GetWith("Articles", options)`, `SetConfig`, `Config`, `Configs` |
| `setFallbackClassName()`, `allowFallbackClass()`, `genericInstances()` | `SetFallback(builder)`, `AllowFallback`, `GenericInstances` |
| `TableRegistry::getTableLocator()`, `setTableLocator()` | `orm.Tables()`, `orm.SetTables` |
| `LocatorAwareTrait`, `$this->fetchTable()` | embed `orm.LocatorAware`, `FetchTable(alias)` |
| `TableContainer` | `*orm.TableContainer`, delegated to by a `core.Container` |
| `MissingTableClassException`, `MissingModelException` | `*orm.MissingTableClassError`, `*datasource.MissingModelError` |

## Registering tables

PHP finds a table's class from its alias. Go cannot look a type up by
name, so an application registers a builder under each table's name. A
builder runs the first time its table is asked for, and every later
`Get` returns the same table; a builder may ask the locator for the
tables its own table depends on. It receives the table's configuration
(its alias, the name it is kept under, and any options) and passes it
on to `orm.NewTable`.

```go
// RegisterTables registers a builder for each table of the application.
// A builder runs the first time its table is asked for; the Articles
// builder asks the same locator for the Tags table it depends on.
func RegisterTables(tables *orm.TableLocator) {
	tables.Register("Tags", func(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[Tag](config), nil
	})
	tables.Register("Articles", func(tables *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
		tags, err := tables.Get("Tags")
		if err != nil {
			return nil, err
		}
		return &ArticlesTable{
			Table: orm.NewTable[Article](config),
			Tags:  tags.(*orm.Table[Tag]),
		}, nil
	})
}
```

`orm.Tables()` is the application's locator, registered as the `Table`
repository type; `orm.SetTables` replaces it. A plugin's tables are
registered under `"Plugin.Name"`: the table's alias is `Name`, and
`RegistryAlias()` returns the long form it is kept under.

## Options, configuration and fallback tables

`GetWith(alias, orm.TableOptions{...})` builds a table with options: a
database table name, a connection, validators, or a `ClassName` naming
the builder to use when it is not the alias. `SetConfig` stores options
for an alias ahead of its first use; options given to `GetWith` win.
Once a table is built its options are fixed: configuring it again is a
`*orm.TableConstructedError`, and asking for it with other options a
`*datasource.RepositoryExistsError`.

An alias with no builder of its own is built by the fallback builder,
with a table named after the alias. CakePHP falls back to a generic
table class; a gocake table needs an entity type, so there is no
fallback until `SetFallback` sets one, and without one (or after
`AllowFallback(false)`) such an alias is a `*orm.MissingTableClassError`.
`GenericInstances` lists the tables the fallback built.

```go
// ConfigureTables stores the options the Articles table is built with
// and lets the locator build any alias it has no builder for as a table
// of Rows, named after the alias.
func ConfigureTables(tables *orm.TableLocator) error {
	tables.SetFallback(func(_ *orm.TableLocator, config orm.TableConfig) (datasource.Repository, error) {
		return orm.NewTable[Row](config), nil
	})
	return tables.SetConfig("Articles", orm.TableOptions{
		TableConfig: orm.TableConfig{Table: "blog_articles", Connection: "blog"},
	})
}
```

## Fetching tables by alias

A type that embeds `orm.LocatorAware` fetches tables by alias, from
`orm.Tables()` unless `SetTableLocator` gives it another locator.
`FetchTable("")` fetches its default table; with none set it is
`orm.ErrNoTableAlias`.

```go
// Digest fetches its tables by alias; its default table is Articles.
type Digest struct {
	orm.LocatorAware
}

// NewDigest returns a digest that fetches from tables.
func NewDigest(tables *orm.TableLocator) *Digest {
	d := &Digest{}
	d.SetTableLocator(tables)
	d.SetDefaultTable("Articles")
	return d
}
```

A service container can resolve tables too: `container.Delegate(&orm.TableContainer{})`
answers ids such as `"ArticlesTable"` with the table registered as
`Articles`.

## Fetching a model by name

A type that embeds `datasource.ModelAware` fetches a repository by name.
Its default model is set once with `SetDefaultModelClass`; `FetchModel`
with an empty name fetches that one, and with an empty type fetches a
table. `ModelFactory` gives one object a locator of its own for a type,
ahead of the registered one.

```go
// Report fetches its model by name, as CakePHP's fetchModel does. Its
// zero value fetches tables from orm.Tables().
type Report struct {
	datasource.ModelAware
}

// Subject returns the alias of the table the report is about.
func (r *Report) Subject() (string, error) {
	repo, err := r.FetchModel("", "")
	if err != nil {
		return "", err
	}
	return repo.Alias(), nil
}
```

A repository type other than tables gets its locator with
`datasource.AddFactoryLocator("Feeds", locator)`; `FetchModel("Latest",
"Feeds")` then asks it. A type with no locator is a
`*datasource.UnknownRepositoryTypeError`.
