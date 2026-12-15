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
| *(gocake extension)* | `table.AddBehavior("SoftDelete", &orm.SoftDeleteBehavior{...})` |
| *(gocake extension)* | `table.AddBehavior("CustomFields", &orm.CustomFieldsBehavior{...})` |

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

## Soft-Delete and GDPR erasure (`SoftDeleteBehavior`)

Attach `&orm.SoftDeleteBehavior{}` (configurable `Field`, default `"deleted_at"`)
to intercept `Table.Delete` and stamp `deleted_at` inside the transaction instead
of physically removing rows. Its `Model.beforeDelete` listener runs at low
priority (`orm.SoftDeletePriority`, `1000`) so application `OnBeforeDelete`
guards always execute first, and updates are guarded with
`WHERE <pk> = ? AND <field> IS NULL` so double/concurrent deletes return
`(false, nil)` without overwriting `deleted_at` or re-firing `Scrub` /
`Model.afterDelete`. Every query—including eager-loaded associations—
automatically filters `<alias>.<field> IS NULL` unless `q.ApplyOptions(orm.WithTrashed())`
or `q.ApplyOptions(orm.OnlyTrashed())` is applied. Use `table.Restore(ctx, entity)`
(or `orm.Restore(ctx, table, entity)`) to clear `deleted_at`, pass `orm.HardDelete()`
to `Table.Delete` for physical removal, set `Cascade: true` to run dependent
association cascades inside the soft-delete transaction, and configure `Scrub`
to erase or anonymize PII fields in the same transaction before stamping
`deleted_at` (GDPR Art. 17). Note that `Table.DeleteAll` bypasses entity
callbacks by design; use `Table.UpdateAll` for bulk soft-deletes.

## First-class custom fields (`CustomFieldsBehavior`)

Attach `&orm.CustomFieldsBehavior{}` (backed by a `json.RawMessage` column,
default `"custom_fields"`) with static `Fields`, a shared `*orm.CustomFieldRegistry`,
or a dynamic `FieldsFunc` to support typed custom attributes (`string`, `text`,
`int`, `decimal`, `bool`, `date`, `select`) without EAV tables or schema forks.
On `Model.beforeSave`, the behavior applies defaults for new entities, coerces
and validates values (required, max length, select allowlist, unknown-key
policy via `AllowUnknown` / `StripUnknown`), and attaches field-level errors
under `custom_fields.<key>`. `scaffold.Scaffold[E]` automatically detects
`CustomFieldsBehavior` to render typed form controls and labeled detail rows.
