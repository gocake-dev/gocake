package orm

import (
	"context"

	"github.com/gocake-dev/gocake/database"
)

// queryFrom is a FROM entry FromAs added: source read under alias.
type queryFrom struct {
	alias  string
	source any
}

// With adds common table expressions to the WITH clause written before
// the SELECT, Query::with: each a *database.CommonTableExpression or a
// database.CTEFunc, as database.SelectQuery.With takes them; Reset
// (database.ClauseWith) removes them. An ORM query goes into a CTE as the
// database query DatabaseQuery builds. CTE names and SQL fragments inside
// them must come from code, never from request input. Read the CTE with
// FromAs:
//
//	cte, err := ranked.DatabaseQuery(ctx)
//	// handle err
//	q := articles.Find().
//		With(database.NewCommonTableExpression("cte", cte)).
//		FromAs("Articles", "cte")
func (q *Query[E]) With(ctes ...any) *Query[E] {
	q.dirty()
	q.ctes = append(q.ctes, ctes...)
	return q
}

// FromAs reads source (a table or CTE name, or a database.Expression
// such as a subquery) under alias, CakePHP's from([alias => source]):
// under the table's own alias it replaces the table the query reads
// (the entity's columns are then read from source), under another alias
// it adds source to the FROM clause. A later call for the same alias
// replaces the earlier one. alias and string source values are SQL
// identifiers from code, never request input.
func (q *Query[E]) FromAs(alias string, source any) *Query[E] {
	q.dirty()
	for i, f := range q.from {
		if f.alias == alias {
			q.from[i].source = source
			return q
		}
	}
	q.from = append(q.from, queryFrom{alias: alias, source: source})
	return q
}

// Func returns the builder of SQL functions, SelectQuery::func: an
// aggregate or a window function to select, group or order by.
//
//	q.SelectAs("total", q.Func().Count(database.NewIdentifierExpression("Articles.id")))
func (q *Query[E]) Func() database.FunctionsBuilder { return database.FunctionsBuilder{} }

// DatabaseQuery builds q as the database query it runs (after
// Model.beforeFind, on a copy, as a subquery is built), to embed in SQL
// the database package writes: a function's argument, a common table
// expression's query. Contained associations loaded by further queries
// are not part of it.
func (q *Query[E]) DatabaseQuery(ctx context.Context) (*database.SelectQuery, error) {
	return q.subquery(ctx)
}

// fromSource returns what the query reads under the table's alias: the
// table, or what FromAs gave for that alias.
func (q *Query[E]) fromSource() any {
	for _, f := range q.from {
		if f.alias == q.table.alias {
			return f.source
		}
	}
	return q.table.table
}

// addFrom adds the CTEs and the FROM entries under other aliases to sq.
func (q *Query[E]) addFrom(sq *database.SelectQuery) {
	if len(q.ctes) > 0 {
		sq.With(q.ctes...)
	}
	for _, f := range q.from {
		if f.alias != q.table.alias {
			sq.FromAs(f.alias, f.source)
		}
	}
}
