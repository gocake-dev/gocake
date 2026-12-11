---
title: "Behaviors"
linkTitle: "Behaviors"
group: "ORM"
weight: 35
description: "Attaching built-in ORM behaviors (Timestamp, CounterCache, Tree, Translate) and writing custom table behaviors."
---

The package `github.com/gocake-dev/gocake/orm` ports CakePHP 5's built-in
behaviors and `BehaviorRegistry`:

| CakePHP | gocake |
|---|---|
| `$this->addBehavior('Timestamp')` | `table.AddBehavior("Timestamp", &orm.TimestampBehavior{})` |
| `$this->addBehavior('CounterCache', [...])` | `table.AddBehavior("CounterCache", &orm.CounterCacheBehavior{...})` |
| `$this->addBehavior('Tree', [...])` | `table.AddBehavior("Tree", &orm.TreeBehavior{...})` |
| `$this->addBehavior('Translate', [...])` | `table.AddBehavior("Translate", &orm.TranslateBehavior{...})` |

## Attaching Timestamp, CounterCache, and Tree

Attach behaviors during table initialization. `TimestampBehavior` populates
`created` and `modified`, `CounterCacheBehavior` keeps parent counts in sync on
save and delete, and `TreeBehavior` maintains MPTT `lft`/`rght` boundaries and
adds `children`, `path`, and `treeList` finders:

```go
	articles.AddBehavior("Timestamp", &orm.TimestampBehavior{})
	articles.AddBehavior("CounterCache", &orm.CounterCacheBehavior{
		Counters: map[string][]orm.Counter{
			"Authors": {{Field: "article_count"}},
		},
	})
	categories.AddBehavior("Tree", &orm.TreeBehavior{})
```

## Translating content with TranslateBehavior

`orm.TranslateBehavior` supports both `orm.TranslateShadowTable` (default,
storing localized columns in `<table_name>_translations`) and
`orm.TranslateEAV` (storing field/locale pairs in `i18n`), integrating with
[Internationalization & Localization](/i18n/) for active locale resolution.
