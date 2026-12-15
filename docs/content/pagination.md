---
title: "Pagination"
linkTitle: "Pagination"
group: "The Basics"
weight: 20
description: "The paging package: one page of a query at a time, chosen by the page, limit, sort and direction query parameters, with sort keys that only ever reach the database as fields you declared."
---

The package `github.com/gocake-dev/gocake/datasource/paging` splits
the results of a query into pages. It is the counterpart of CakePHP's
`Cake\Datasource\Paging`; a controller reaches it through
`controller.Paginate`.

| CakePHP | gocake |
|---|---|
| `$this->paginate($query, $settings)` | `controller.Paginate(ctx, c, query, paging.Settings{...})` |
| `NumericPaginator::paginate()` | `paging.Paginate(ctx, query, params, settings)` |
| `'order' => ['Articles.created' => 'desc']` | `Order: []paging.Order{{Field: "Articles.created", Direction: paging.Desc}}` |
| `'limit'`, `'maxLimit'`, `'page'`, `'allowedParameters'` | `Settings.Limit`, `MaxLimit`, `Page`, `AllowedParameters` |
| `PaginatedResultSet`, `$result->pagingParams()` | `*paging.PaginatedResultSet[T]`, `Items()`, `PagingParams()` |
| `SortField::desc('created', locked: true)` | `paging.SortDesc("created").Lock()` |
| `SortableFieldsBuilder`, `->add('newest', ...)` | `paging.NewSortableFields().Add("newest", ...)` |
| `PageOutOfBoundsException` | `*paging.PageOutOfBoundsError`, answered with a 404 |
| `'finder' => 'published'` | paginate the finder's query: `paging.Paginate(ctx, posts.FindPublished(), ...)` |
| `['Articles' => [...]]` (settings by alias) | `Settings.ByAlias: map[string]paging.Settings{"Articles": {...}}` |
| `'scope' => 'latest'` | `Settings.Scope: "latest"` |
| `SimplePaginator` | `paging.PaginateSimple(ctx, query, params, settings)` |

## Paging a query

The blog's article list is twenty to a page, newest first. The request's
`page`, `limit`, `sort` and `direction` parameters choose the page, its
size (never more than `MaxLimit`, 100 by default) and the order; the
`Order` of the settings is the order when the request asks for none, and
the tie-breaker after the one it asks for.

```go
// Index lists the articles twenty to a page, newest first; the page,
// sort and direction query parameters choose the page and the order.
// Articles written in the same second keep the order they were added in.
func (c *ArticlesController) Index(ctx context.Context) error {
	articles, err := controller.Paginate(ctx, c, c.Articles.Find(), paging.Settings{
		Order: []paging.Order{
			{Field: "Articles.created", Direction: paging.Desc},
			{Field: "Articles.id", Direction: paging.Desc},
		},
	})
	if err != nil {
		return err
	}
	c.Set("articles", articles)
	c.ViewBuilder().SetOption("serialize", []string{"articles"})
	return nil
}
```

A requested sort reaches the query only when it is a column of the
paginated table, so `?sort=Users.password`, or anything else that is
not one of its columns, is dropped instead of reaching SQL. When paginating a
repository that exposes `PrimaryKey() []string` (every `*orm.Table[E]`), the
paginator automatically appends `<alias>.<pk> <dir>` as a deterministic
tie-breaker whenever the active order does not already include the primary key,
preventing duplicate or skipped records across pages (`paging.ResolveOrder`
exposes the same validated total order for exports and reports). Every column
counts, the hidden ones too: without sort keys, `?sort=password` or
`?sort=reset_token` orders the page by a value the page never shows, and
the order of the rows tells a client something about it (which account's
token comes first, one guessed prefix at a time). Declare sort keys, as
the next section shows, on every paginated table that has a column a
client must not learn about.
A page after the last one is a `*paging.PageOutOfBoundsError`, which
`controller.Paginate` turns into a 404.

## Sort keys

A sort key is the name a link uses (`?sort=newest`); `paging.SortableFields`
says which keys exist and which fields each one sorts. A key may stand
for itself, for a field of a joined table, or for several fields with
their own direction rules:

```go
// ArticleSorts are the sort keys of the article list: two columns as they
// are, the author's name from the joined Users table, a "newest" key over
// two fields that one link toggles, and a "ranked" key whose score always
// runs from the highest down.
func ArticleSorts() *paging.SortableFields {
	return paging.NewSortableFields().
		Add("title").
		Add("created").
		Add("author", paging.SortBy("Users.name")).
		Add("newest", paging.SortDesc("Articles.created"), paging.SortAsc("Articles.title")).
		Add("ranked", paging.SortDesc("Articles.score").Lock(), paging.SortBy("Articles.title"))
}
```

Each field of a key follows one of three rules:

- `paging.SortBy(field)` sorts the way the request asks.
- `paging.SortAsc(field)` and `paging.SortDesc(field)` use their
  direction when the request names none. A request for `desc` toggles
  them: `newest` with `direction=desc` sorts `created` ascending and
  `title` descending, so one link flips the whole order.
- `.Lock()` keeps the field's direction whatever the request says, so the
  ranking's score always runs from the highest down.

`Resolve(key, direction, specified)` returns the order a request stands
for, and false for a key that was not declared: request input never
becomes a field name of its own. `paging.SortableFieldsOf("title",
"created")` is the short form in which each key stands for itself.

`Settings.SortableFields` hands the keys to the paginator. With them, a
request may sort only by a declared key, and the default `Order` may
name a key as well:

```go
// ArticleSettings page the article list ten at a time. The default order
// names the "newest" key, so the page opens newest first and marks that
// link as the sort in effect until the reader picks another key.
func ArticleSettings() paging.Settings {
	return paging.Settings{
		Limit:          10,
		SortableFields: ArticleSorts(),
		Order:          []paging.Order{{Field: "newest", Direction: paging.Asc}},
	}
}
```

A requested key comes first and the default order follows it, without
the fields the request already sorts. A sort with an undeclared key
(`?sort=password`) sorts nothing. The paging parameters carry the keys
too (`Params.SortableFields`), so `{{(paginator).Sort "newest"}}` starts
its link in the key's first direction and marks a locked key as locked.

## Finders and settings by table

CakePHP names a custom finder in the settings (`'finder' => 'published'`)
because it is handed a table. gocake is always handed a query, so a
finder is simply the query you pass: a method of your table that returns
`t.Find().Where(...)`. Its conditions limit both the page and the count.

`Settings.ByAlias` holds settings for particular tables. When the alias
of the paginated table has an entry, that entry is used instead of the
other settings, so one value can serve the lists of several tables.

## Several lists on one page, and pages without a count

A page that shows two paginated lists needs a `Scope` for one of them:
its parameters are then read as `latest[page]`, `latest[sort]` and so
on, and the paginator helper writes its links the same way, keeping the
request's other parameters.

`paging.PaginateSimple` pages without the count query, which is the slow
part on a large table. It reads one row more than the page holds to learn
whether a next page exists, and leaves `TotalCount` and `PageCount` 0, so
only previous and next links make sense. An empty page after the first is
a `*paging.PageOutOfBoundsError`, as with `Paginate`.

```go
// LatestArticles pages the "latest articles" box that sits beside another
// list: five at a time, newest first, without counting them, so the box
// has previous and next links only. Its parameters are read under
// "latest" (?latest[page]=2), so the other list keeps its own page.
func LatestArticles[Q paging.Query[string, Q]](ctx context.Context, q Q, params url.Values) (*paging.PaginatedResultSet[string], error) {
	return paging.PaginateSimple(ctx, q, params, paging.Settings{
		Limit: 5,
		Scope: "latest",
		Order: []paging.Order{{Field: "Articles.created", Direction: paging.Desc}},
	})
}
```
