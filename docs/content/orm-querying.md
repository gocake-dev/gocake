---
title: "Finding & Querying"
linkTitle: "Querying"
group: "ORM"
weight: 25
description: "Building typed ORM queries with Find, Contain, Where, OrderBy, custom finders, list and threaded results, and query caching."
---

The package `github.com/gocake-dev/gocake/orm` exposes typed `*orm.Query[E]`
builders from `Table.Find()`, porting CakePHP 5's `SelectQuery` and table
finders.

| CakePHP | gocake |
|---|---|
| `$table->find()->contain(['Authors', 'Tags'])` | `table.Find().Contain("Authors", "Tags")` |
| `$table->get($id)` | `table.Get(ctx, id, opts...)` |
| `$query->where([...])->orderBy([...])->all()` | `q.Where(...).OrderBy(...).All(ctx)` |
| `$table->find('list')` | `table.FindList(ctx, opts...)` |
| `$table->find('threaded')` | `table.Find().Find("threaded").All(ctx)` |
| `$query->matching('Tags', $cb)` | `q.Matching("Tags", cb)` |
| `$query->innerJoinWith(...)` / `notMatching(...)` | `q.InnerJoinWith(...)` / `q.NotMatching(...)` |

## Filtering, ordering, and eager loading

Chain `Contain`, `Where`, `OrderBy`, `Limit`, and `Offset` on `table.Find()`
and terminate with `All(ctx)`, `First(ctx)`, `FirstOrFail(ctx)`, or
`Count(ctx)`:

```go
// PublishedWithAuthor queries published articles eager-loading their author and tags.
func PublishedWithAuthor(ctx context.Context, articles *orm.Table[Article]) ([]Article, error) {
	return articles.Find().
		Contain("Authors", "Tags").
		Where(map[string]any{"Articles.published": true}).
		OrderBy(map[string]string{"Articles.id": "ASC"}).
		All(ctx)
}
```

## Custom finders and behavior finders

Register custom finders with `table.AddFinder("name", fn)` or attach behaviors
such as `TreeBehavior` that contribute named finders (`children`, `path`,
`treeList`), then invoke them via `q.Find("name", args...)`:

```go
// ChildNames queries all descendants of parentID using TreeBehavior's children finder.
func ChildNames(ctx context.Context, categories *orm.Table[Category], parentID int) ([]string, error) {
	rows, err := categories.Find().
		Find("children", orm.TreeChildrenOptions{For: parentID}).
		All(ctx)
	if err != nil {
		return nil, err
	}
	names := make([]string, len(rows))
	for i, c := range rows {
		names[i] = c.Name
	}
	return names, nil
}
```

For lower-level SQL expressions, CTEs, unions, and window functions, see
[The Query Builder](/query-builder/).
