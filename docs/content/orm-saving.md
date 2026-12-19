---
title: "Tables, Marshaling & Saving"
linkTitle: "Saving"
group: "ORM"
weight: 15
description: "Defining ORM tables, marshaling request data into entities with NewEntity and PatchEntity, and persisting rows with Save and Delete."
---

The package `github.com/gocake-dev/gocake/orm` provides generic tables
(`*orm.Table[E]`) that port CakePHP 5's `Cake\ORM\Table` and `Marshaller`.

| CakePHP | gocake |
|---|---|
| `class ArticlesTable extends Table` | `orm.NewTable[Article](orm.TableConfig{...})` |
| `$table->newEntity($data)` | `table.NewEntity(ctx, data, opts...)` |
| `$table->patchEntity($entity, $data)` | `table.PatchEntity(ctx, entity, data, opts...)` |
| `$table->save($entity)` | `table.Save(ctx, entity, opts...)` |
| `$table->saveMany($entities)` | `table.SaveMany(ctx, entities, opts...)` |
| `$table->delete($entity)` | `table.Delete(ctx, entity, opts...)` |

## Declaring entities and access rules

An entity struct embeds `orm.Entity` and tags each database column with
`orm:"<column>"`. Implement `Accessible() map[string]bool` to control which
columns `NewEntity` and `PatchEntity` may populate from request data:

```go
// Article belongs to an author and has many tags through articles_tags.
type Article struct {
	orm.Entity
	ID        int       `orm:"id"`
	AuthorID  int       `orm:"author_id"`
	Title     string    `orm:"title"`
	Published bool      `orm:"published"`
	Created   time.Time `orm:"created"`
	Modified  time.Time `orm:"modified"`
	Author    *Author
	Tags      []Tag
}

// Accessible opens title, author_id, and published for request marshaling.
func (Article) Accessible() map[string]bool {
	return map[string]bool{
		"author_id": true,
		"title":     true,
		"published": true,
	}
}
```

## Marshaling and saving

`NewEntity` runs the table's default validator, respects `Accessible()` (or
per-call `orm.AccessibleFields` / `orm.Fields` options), and marks changed
fields dirty. `Save` wraps the write, application rules, behaviors, and
`Model.beforeSave` / `Model.afterSave` / `Model.afterSaveCommit` events in a
transaction by default:

```go
// CreateArticle marshals request data into a new Article and saves it.
func CreateArticle(ctx context.Context, articles *orm.Table[Article], data map[string]any) (*Article, error) {
	article, err := articles.NewEntity(ctx, data)
	if err != nil {
		return nil, err
	}
	if _, err := articles.Save(ctx, article); err != nil {
		return nil, err
	}
	return article, nil
}
```

For existing entities loaded from the database, `Table.Save` also compares
the struct's current column values against the snapshot captured on hydration
(or on the previous `Save`), so direct Go field assignments persist without
needing an explicit `SetDirty` call (while `SetDirty(field, false)` still opts
a column out). `orm.Original` and `orm.ExtractOriginalChanged` consult that same
snapshot, so hooks and domain code see the previous database value even for
plain struct field mutations:

```go
// PublishArticle loads an existing article, mutates a Go field directly, and
// saves it; Table.Save detects the change automatically against its hydrated snapshot.
func PublishArticle(ctx context.Context, articles *orm.Table[Article], id int) (*Article, error) {
	article, err := articles.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	article.Published = true
	if _, err := articles.Save(ctx, article); err != nil {
		return nil, err
	}
	return article, nil
}
```

When inserting a hand-built struct literal into `NOT NULL` columns without a
database default, pass `orm.WriteZero(cols...)` (or call `entity.SetDirty(col, true)`)
to force zero values (`0`, `""`, `false`) to be included in the `INSERT`:

```go
// CreateDraftArticle inserts a hand-built Article while explicitly writing
// zero-valued columns into NOT NULL columns that have no database default.
func CreateDraftArticle(ctx context.Context, articles *orm.Table[Article], authorID int) (*Article, error) {
	article := &Article{AuthorID: authorID, Title: "", Published: false}
	if err := articles.SaveOrFail(ctx, article, orm.WriteZero("title", "published")); err != nil {
		return nil, err
	}
	return article, nil
}
```

Use `SaveMany`, `SaveManyOrFail`, `Delete`, `DeleteMany`, and `FindOrCreate`
for batch writes and deletions, and see [Application Rules](/application-rules/)
for domain integrity checks on save and delete.
