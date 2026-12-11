---
title: "The Query Builder"
linkTitle: "Query builder"
group: "Database"
weight: 20
description: "Conditions of a SelectQuery, inserts, updates and deletes, expressions, common table expressions, window functions and SQL functions, reading rows from a SelectQuery with their values converted to Go types, decorating rows as they are read, reading a row at a time, and how results are kept between calls."
---

Package `github.com/gocake-dev/gocake/database` builds SQL from Go
values: `conn.SelectQuery()`, `conn.InsertQuery(table)`,
`conn.UpdateQuery(table)` and `conn.DeleteQuery(table)` return builders
whose methods chain, and whose values are always bound, never written into
the SQL. This page covers building conditions, writing
rows, expressions, common table expressions, window functions and SQL
functions, and reading the rows of a select. A CakePHP
`SelectQuery` maps to `*database.SelectQuery`: `all()` is `All(ctx)`,
`setSelectTypeMap()` and `getSelectTypeMap()` are `SetSelectTypeMap` and
`SelectTypeMap`, `decorateResults()` is `DecorateResults`, and
`execute()` is `Execute(ctx)`, which returns a `*database.Statement`.

## Conditions

`Where` takes conditions as a map of `"field operator"` keys to values
(`"id >": 3`, `"title LIKE": "%go%"`, `"deleted IS": nil`), nested `"AND"`,
`"OR"` and `"NOT"` groups, or a `database.ConditionsFunc` that builds them
with the expression's methods (`Eq`, `Gt`, `In`, `Between`, `IsNull`, ...).
Every call adds to the same AND list: there is no separate `andWhere`, and
`Reset(database.ClauseWhere)` starts the clause again. A few helpers cover
common shapes:

- `WhereNull(fields...)` and `WhereNotNull(fields...)` test names or
  expressions for NULL.
- `WhereInList(field, values, opts...)`, `WhereNotInList` and
  `WhereNotInListOrNull` (which keeps rows where the field is NULL) take a
  slice. An empty slice cannot be written as SQL, so it is an error unless
  `database.InListOptions{AllowEmpty: true}` is given: then `WhereInList`
  matches no row and the NOT IN helpers match every row whose field is
  not NULL. `InListOptions.Types` gives the field's type, as `Where`'s
  types argument does.

```go
// DatedCommentsExcept returns the ids of the comments that have a date,
// leaving out the ids in skip. An empty skip list leaves nothing out
// instead of making "NOT IN ()", which is not SQL.
func DatedCommentsExcept(ctx context.Context, conn *database.Connection, skip []int64) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").
		WhereNotNull("created").
		WhereNotInList("id", skip, database.InListOptions{AllowEmpty: true}).
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
```

## Bound placeholders

A condition written as SQL text can name placeholders, `:name`, and take
their values from `Bind(param, value, type...)`. The value is sent apart
from the SQL, never spliced into it, and an optional type converts it
first, as the types of `Where` do. A placeholder in a subquery keeps the
value bound to the subquery, unless the outer query binds the same name
itself. `ValueBinder()` returns what has been bound.

```go
// CommentsBetween returns the ids of the comments written between two
// times, with the range written as SQL text: the placeholders get their
// values from Bind, converted by the "datetime" type, and are never
// spliced into the text.
func CommentsBetween(ctx context.Context, conn *database.Connection, from, to time.Time) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").
		Where("created BETWEEN :from AND :to").
		Bind(":from", from, "datetime").
		Bind(":to", to, "datetime").
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
```

PostgreSQL gives a placeholder the type its context implies. Where the
context implies none, as in `CASE :a WHEN :b`, the placeholder is text and
an integer cannot be sent for it: write `CAST(:a AS INTEGER)`.

## Limit and offset

`Limit` and `Offset` take an `int`, an Expression, or `nil` to remove
the clause. An Expression is written as its SQL, so a placeholder can
stand for the number and `Bind` can send it. `Offset(0)` writes no
OFFSET. An offset needs a limit, and a negative number or a value of
another kind is an `ErrInvalidQuery` when the SQL is built. `Page(n)`
needs an `int` limit. `RemoveJoin(alias)` takes a join back out.

```go
// CommentWindow returns the ids of size comments after the first skip,
// oldest first. LIMIT and OFFSET are placeholders bound as integers, so
// the statement text is the same whatever the window, and the numbers
// travel as values.
func CommentWindow(ctx context.Context, conn *database.Connection, skip, size int) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").OrderBy("id").
		Limit(database.NewQueryExpression(":size", nil, "AND")).
		Offset(database.NewQueryExpression(":skip", nil, "AND")).
		Bind(":size", size, "integer").
		Bind(":skip", skip, "integer")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
```

## Ordering and funcs

`OrderBy` takes a column name, SQL text, an Expression, a map of column
to `"ASC"` or `"DESC"`, or a list of these. A map direction that is any
other text is refused, so a map cannot carry SQL. `OrderByAsc` and
`OrderByDesc` add one field with its direction, and `Reset(ClauseOrder)`
starts the clause again.

Where CakePHP takes a closure, gocake takes a func. `OrderBy`,
`OrderByAsc`, `OrderByDesc` and `Join` take a `SelectQueryFunc`: it gets a
new `*QueryExpression`, using the query's types, and the query itself.
It returns what the method would otherwise have been given. `Select`
takes a `SelectFieldsFunc`, which gets the query and returns fields.

```go
// CommentsPinnedFirst returns the ids of the comments, the pinned one
// first and the others oldest first. The func given to OrderByDesc gets a
// new expression and the query, and returns what to order by: here the
// condition "id = pinned", true for the pinned comment only. The value is
// bound, as in a WHERE clause.
func CommentsPinnedFirst(ctx context.Context, conn *database.Connection, pinned int64) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").
		OrderByDesc(func(exp *database.QueryExpression, _ *database.SelectQuery) any {
			return exp.Eq("id", pinned)
		}).
		OrderByAsc("created")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
```

## Inserting, updating and deleting

`InsertQuery(table)` takes its columns from `Insert(columns...)` and a
row at a time from `Values(map)`: a column the map leaves out is
inserted as NULL, and `Types` names the types the values are bound
with. Given a `*SelectQuery` instead of a map, `Values` writes
`INSERT ... SELECT`, so the rows never leave the database.
`UpdateQuery(table)` sets columns with `Set(column, value, type...)` or
`SetValues(map)`, and with `SetExpression` when the new value is SQL, such
as a column's own value plus one. `DeleteQuery(table)` takes `Where` as a
select does. Each has `Execute(ctx)`, which returns the `sql.Result`;
`InsertQuery.ExecuteID(ctx, column)` inserts one row and returns its
auto-increment id on every database (with `RETURNING` on PostgreSQL).

```go
// ArchiveComments copies the comments written before a time into
// archived_comments with one INSERT ... SELECT, then deletes them, in one
// transaction. The rows never travel through Go, and the time is bound
// in both statements.
func ArchiveComments(ctx context.Context, conn *database.Connection, before time.Time) (int64, error) {
	var archived int64
	err := conn.Transactional(ctx, func(ctx context.Context) error {
		old := conn.SelectQuery().Select("id", "body", "created").From("comments").
			Where(map[string]any{"created <": before}, map[string]string{"created": "datetime"})
		if _, err := conn.InsertQuery("archived_comments").
			Insert("id", "body", "created").Values(old).Execute(ctx); err != nil {
			return err
		}
		res, err := conn.DeleteQuery("comments").
			Where(map[string]any{"created <": before}, map[string]string{"created": "datetime"}).
			Execute(ctx)
		if err != nil {
			return err
		}
		archived, err = res.RowsAffected()
		return err
	})
	return archived, err
}
```

```go
// CountView adds one to a comment's views in the database itself, so two
// requests counting at once both count: the assignment is SQL, and the
// id is bound.
func CountView(ctx context.Context, conn *database.Connection, id int64) error {
	_, err := conn.UpdateQuery("comments").
		SetExpression("views = views + 1").
		Where(map[string]any{"id": id}).
		Execute(ctx)
	return err
}
```

Words that belong to one database go in through `Modifier`, written
right after the verb (MySQL's `IGNORE`, `LOW_PRIORITY`), and `Epilog`,
written at the end of the statement (`ON CONFLICT ... DO NOTHING`,
`RETURNING id`). Both are SQL text, written as given: never build them
from a request's values. `Comment` writes a comment before the
statement, and `With` adds common table expressions to any of the three
(MySQL accepts none before an INSERT).

```go
// AddTag inserts a tag unless one with the same name exists, and reports
// whether a row was added. The name column is unique: MySQL skips the
// duplicate with the IGNORE modifier, written after INSERT; SQLite and
// PostgreSQL with an ON CONFLICT epilog, written at the end.
func AddTag(ctx context.Context, conn *database.Connection, name string) (bool, error) {
	q := conn.InsertQuery("tags").Insert("name").Values(map[string]any{"name": name})
	if conn.Driver().Name() == "Mysql" {
		q.Modifier("IGNORE")
	} else {
		q.Epilog("ON CONFLICT (name) DO NOTHING")
	}
	res, err := q.Execute(ctx)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n == 1, err
}
```

## Expressions

A condition's value can be an Expression instead of a value to bind,
and the select list, `OrderBy`, `GroupBy` and the values of an update
take Expressions too. The ones built most often:

- `exp.Case()` and `exp.SimpleCase(value, type)` on a `*QueryExpression`
  build `CASE`: `When(conditions)` takes conditions as `Where` does,
  `Then` and `Else` take values, which are bound. The type of the result
  comes from the values, or from `SetReturnType`.
- `database.NewIdentifierExpression(name)` is a quoted name, so a column
  can be compared with another column instead of with a string.
- `database.NewTupleComparison(fields, values, types, operator)` compares
  several columns at once, `(a, b) IN ((1, 2), (3, 4))`. SQLite has no
  tuple `IN`; there gocake writes the same test as ORed conditions.
- A `*SelectQuery` used as a value is a subquery, written in parentheses,
  for `"field IN"`, `exp.Exists` and comparisons. Its bound values travel
  with the outer query's.

```go
// CommentPopularity returns each comment's id with a label computed by
// the database: "popular" above a number of views, "read" when it has
// any, "unread" otherwise. The CASE branches and their labels are bound
// values, not SQL text.
func CommentPopularity(ctx context.Context, conn *database.Connection, popular int) ([]map[string]any, error) {
	q := conn.SelectQuery()
	label := database.NewQueryExpression(nil, q.TypeMap(), "AND").Case().
		When(map[string]any{"views >": popular}).Then("popular").
		When(map[string]any{"views >": 0}).Then("read").
		Else("unread")
	q.Select("id").SelectAs("label", label).From("comments").OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
```
```go
// EditedComments returns the ids of the comments changed after they were
// written. A ConditionsFunc compares two columns: the right-hand side is
// an IdentifierExpression, so it is quoted as a name instead of being
// bound as the text "created".
func EditedComments(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id").From("comments").
		Where(func(exp, _ *database.QueryExpression) any {
			return exp.Gt("modified", database.NewIdentifierExpression("created"))
		}).
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
```
```go
// CommentsAt returns the bodies of the comments at the given (article,
// position) pairs, compared as tuples. SQLite has no tuple IN, so there
// the comparison is written as ORed pairs of conditions.
func CommentsAt(ctx context.Context, conn *database.Connection, places [][2]int64) ([]map[string]any, error) {
	values := make([]any, len(places))
	for i, p := range places {
		values[i] = []any{p[0], p[1]}
	}
	in, err := database.NewTupleComparison([]string{"article_id", "position"}, values,
		[]string{"integer", "integer"}, "IN")
	if err != nil {
		return nil, err
	}
	return conn.SelectQuery().Select("body").From("comments").Where(in).OrderBy("id").All(ctx)
}
```
```go
// ArticlesWithComments returns the ids of the articles that have a
// comment with at least a number of views. The subquery is an Expression
// written in parentheses; its value is bound with the outer query's.
func ArticlesWithComments(ctx context.Context, conn *database.Connection, views int) ([]map[string]any, error) {
	read := conn.SelectQuery().Select("article_id").From("comments").
		Where(map[string]any{"views >=": views})
	q := conn.SelectQuery().Select("id").From("articles").
		Where(map[string]any{"id IN": read}).
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
```

## Common table expressions

`With` adds a `WITH` clause. It takes a
`*database.CommonTableExpression` or a func that gets a new one and a new
`*SelectQuery` on the same connection and returns the expression to add.
`Name` gives it the name the query reads from, `Field` names its columns,
`Query` sets the select that fills it, and `Materialized` or
`NotMaterialized` asks the planner to keep its rows or not, where the
database lets it choose. `Recursive` makes the clause `WITH RECURSIVE`:
the query is a `UnionAll` of a starting select and a select that joins
the expression's own name, repeated until it adds no row. Names and
fields must be plain words. Common table expressions need SQLite 3.8.3,
MySQL 8 or MariaDB 10.2; `conn.Supports(ctx, database.FeatureCTE)` says
whether the server has them.

```go
// Thread returns the ids of a comment and of every reply below it, at any
// depth, with a recursive common table expression: the first query
// selects the root, the second the replies to rows already found, and
// UNION ALL repeats it until no reply is left.
func Thread(ctx context.Context, conn *database.Connection, root int64) ([]map[string]any, error) {
	q := conn.SelectQuery().
		With(func(cte *database.CommonTableExpression, start *database.SelectQuery) *database.CommonTableExpression {
			start.Select("id").From("comments").Where(map[string]any{"id": root})
			replies := conn.SelectQuery().Select("c.id").FromAs("c", "comments").
				Join(database.JoinInner, "thread", "t", "c.parent_id = t.id")
			return cte.Name("thread").Field("id").Query(start.UnionAll(replies)).Recursive()
		}).
		Select("id").From("thread").OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer"})
	return q.All(ctx)
}
```

## Window functions

An aggregate from the functions builder becomes a window function with
`Over(name)` (an empty name writes `OVER ()`), `Partition`, `OrderBy`
and a frame (`Rows`, `Range`, `Groups`, `Frame`, `ExcludeCurrent`, ...).
`RowNumber`, `Lag` and `Lead` are always window functions. A window
several functions share is named once with `SelectQuery.Window(name,
window)` and used with `Over(name)`. `OrderBy` with a map orders by its
keys in sorted order, because a Go map has none: give a list of fields,
or one field per call, when the order matters. Window functions need
SQLite 3.28, MySQL 8 or MariaDB 10.2 (`database.FeatureWindow`).

```go
// RankedComments returns each comment with its rank among the comments of
// its article, by views (ROW_NUMBER over a partition), and the total
// views of that article, over the same partition through a named window.
func RankedComments(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	q := conn.SelectQuery()
	q.Select("id").
		SelectAs("place", q.Func().RowNumber().Partition("article_id").
			OrderBy(map[string]any{"views": "DESC"})).
		SelectAs("article_views", q.Func().Sum("views").Over("per_article")).
		From("comments").
		Window("per_article", database.NewWindowExpression("").Partition("article_id")).
		OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "place": "integer", "article_views": "integer"})
	return q.All(ctx)
}
```

## SQL functions

`q.Func()` returns the functions builder. It writes the functions every
supported database has under the name each one uses: aggregates (`Count`,
`Sum`, `Avg`, `Min`, `Max`, `StringAgg`), `Coalesce`, `Concat`, `Cast`,
date functions (`DateDiff`, `DatePart`, `Extract`, `DateAdd`,
`DayOfWeek`, `Now`), `JSONValue` and `Rand`, each in the spelling of the
connection's database. Where a method takes one expression (`Count`,
`Max`, `Extract`, ...), a string is SQL written as it is, such as a
column name from your code, never a request's value. In a list of
arguments (`Coalesce`, `Concat`, `Call`) a value is bound, typed by the
list of types that follows, and an Expression is written as SQL.
`Call(name, params, types, returnType)` writes any other function. Each
function knows the type of its result, which `Coalesce` and `Sum` take
from their first type.

```go
// ArticleStats returns, for each article, its number of comments and its
// most viewed comment's views, with 0 for an article nobody commented on.
// The functions builder writes the SQL functions; COALESCE replaces the
// NULL that MAX gives over no rows.
func ArticleStats(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	q := conn.SelectQuery()
	fn := q.Func()
	q.Select("a.id").
		SelectAs("comments", fn.Count("c.id")).
		SelectAs("top_views", fn.Coalesce([]any{fn.Max("c.views"), 0}, "integer", "integer")).
		FromAs("a", "articles").
		Join(database.JoinLeft, "comments", "c", "c.article_id = a.id").
		GroupBy("a.id").
		OrderBy("a.id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "comments": "integer", "top_views": "integer"})
	return q.All(ctx)
}
```

## Typed rows

`All` runs the query and returns each row as a `map[string]any` keyed by
the selected field, or by its alias. Drivers differ in what they return
for the same column (MySQL returns most values as text, SQLite a boolean
as an integer), so a query names the type of each field it wants
converted in its *select type map*, and `All` passes the values through
those types: an `"integer"` is an `int64`, a `"boolean"` a `bool`, a
`"datetime"` a `time.Time`. A field without a type keeps what the driver
read, with text returned as `string`.

The query's own type map does the same for the values of conditions:
with a default type of `"datetime"` for `created`, a `time.Time` compared
with that column is bound as the column's text. Set the default types
before adding the conditions that need them.

```go
// RecentComments returns the comments written since a time, newest first.
// The default type of "created" binds since as that column's text; the
// select type map gives each row an int64 id and a time.Time "posted",
// whatever each database's driver returns for those columns.
func RecentComments(ctx context.Context, conn *database.Connection, since time.Time) ([]map[string]any, error) {
	q := conn.SelectQuery().
		SetDefaultTypes(map[string]string{"created": "datetime"}).
		Select("id", "body").SelectAs("posted", "created").
		From("comments").
		Where(map[string]any{"created >=": since}).
		OrderByDesc("created")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "posted": "datetime"})
	return q.All(ctx)
}
```

Date and time columns without a zone are read in the default zone, which
is `time.Local` unless the type says otherwise.
`DisableResultsCasting` turns the conversion off, so that `All` returns
the values exactly as the driver reads them; `EnableResultsCasting` turns
it back on.

## Decorating rows

`DecorateResults(fn, overwrite)` adds a function that every row passes
through after its values are converted. Decorators run in the order they
were added, each on the row the one before returned; `overwrite` removes
the earlier ones first, and `DecorateResults(nil, true)` removes them all.
A decorator that returns an error stops `All`, which returns that error.

```go
// CommentTeasers returns every comment with a "teaser" field added: the
// first words of its body. The decorator runs on each row after the type
// conversion.
func CommentTeasers(ctx context.Context, conn *database.Connection) ([]map[string]any, error) {
	q := conn.SelectQuery().Select("id", "body").From("comments").OrderBy("id").
		DecorateResults(func(row map[string]any) (map[string]any, error) {
			words := strings.Fields(row["body"].(string))
			row["teaser"] = strings.Join(words[:min(3, len(words))], " ")
			return row, nil
		}, false)
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "body": "string"})
	return q.All(ctx)
}
```

## Results kept between calls

A query keeps the rows `All` returned. Calling `All` again returns them
without asking the database, until the query changes: different SQL or
bound values, another select type map, casting turned on or off, or a
decorator added. Each call returns copies, so changing a row does not
change what the query keeps. A clone of a query starts with no rows kept.

## Reading a row at a time

`Execute(ctx)` runs the query and returns a `*database.Statement` that
reads the rows from the database as you ask for them. The values are
converted through the select type map and the rows decorated, as with
`All`, but nothing is kept: every `Execute` runs the query again.

- `Rows()` is a range-over-func iterator of rows as maps. An error is
  yielded once, with a nil row, and ends the loop.
- `FetchAssoc()` reads the next row as a map, and an empty map once the
  rows are used up. `FetchNum()` reads it as a list in column order, and
  nil at the end. Decorators work on maps, so they are not applied to
  `FetchNum`.
- `FetchColumn(position)` returns one value of the next row, with a
  boolean saying whether there was a row and such a column.
- `FetchAllAssoc()` and `FetchAllNum()` read every remaining row.

Reading to the end, or leaving a `Rows` loop early, closes the cursor.
A statement read only in part must be closed with `Close()`, or it keeps
its database connection busy.

```go
// LongestComment reads the comments one row at a time and returns the id
// of the longest body, without holding every row in memory. Execute runs
// the query each time it is called and nothing is kept; ranging over
// Rows closes the cursor when the loop ends.
func LongestComment(ctx context.Context, conn *database.Connection) (int64, error) {
	q := conn.SelectQuery().Select("id", "body").From("comments").OrderBy("id")
	q.SelectTypeMap().SetTypes(map[string]string{"id": "integer", "body": "string"})
	stmt, err := q.Execute(ctx)
	if err != nil {
		return 0, err
	}
	var longest int64
	size := -1
	for row, err := range stmt.Rows() {
		if err != nil {
			return 0, err
		}
		if body := row["body"].(string); len(body) > size {
			longest, size = row["id"].(int64), len(body)
		}
	}
	return longest, nil
}
```
