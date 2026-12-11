package orm

import (
	"context"
	"fmt"
	"maps"

	"github.com/gocake-dev/gocake/database"
)

// queryBind is a value Bind gives a placeholder.
type queryBind struct {
	param string
	value any
	typ   []string
}

// querySet is a query combined with the query's rows: UNION or INTERSECT,
// with all keeping duplicates.
type querySet struct {
	clause database.Clause
	all    bool
	query  any
}

// subquerier is a query that can stand in another one's SQL: an ORM
// Query of any entity type.
type subquerier interface {
	subquery(ctx context.Context) (*database.SelectQuery, error)
}

// activeQueriesKey tracks the ancestor *Query pointers currently being
// compiled so cyclic Union/Intersect/Select subqueries return an error
// instead of recursing until a stack overflow.
type activeQueriesKey struct{}

func enterQueryBuild(ctx context.Context, q any, alias string) (context.Context, error) {
	seen, _ := ctx.Value(activeQueriesKey{}).(map[any]bool)
	if seen[q] {
		return ctx, fmt.Errorf("orm: cyclic query reference in %s", alias)
	}
	next := make(map[any]bool, len(seen)+1)
	maps.Copy(next, seen)
	next[q] = true
	return context.WithValue(ctx, activeQueriesKey{}, next), nil
}

// subquery builds q as the database query it runs, after
// Model.beforeFind (compiling an ORM query in CakePHP dispatches it), on
// a copy so that q itself is not changed.
func (q *Query[E]) subquery(ctx context.Context) (*database.SelectQuery, error) {
	if q.err != nil {
		return nil, q.err
	}
	ctx, err := enterQueryBuild(ctx, q, q.table.alias)
	if err != nil {
		return nil, err
	}
	c := q.clone()
	if err := c.triggerBeforeFind(ctx); err != nil {
		return nil, err
	}
	sq, _, _, err := c.selectQuery(ctx)
	return sq, err
}

// GroupBy groups the rows by fields (names, SQL or Expressions),
// SelectQuery::groupBy, after the fields grouped by so far; Reset
// (database.ClauseGroup) drops those. Select the grouped fields and
// aggregates: an entity is filled from each group's row.
func (q *Query[E]) GroupBy(fields ...any) *Query[E] {
	q.dirty()
	q.group = append(q.group, fields...)
	return q
}

// Having adds HAVING conditions, in the forms Where takes, joined by AND
// to earlier ones, SelectQuery::having.
func (q *Query[E]) Having(conditions any, types ...map[string]string) *Query[E] {
	q.dirty()
	q.having = append(q.having, queryCond{conditions: conditions, types: types})
	return q
}

// Bind gives the placeholder param (":start") in SQL text of the query's
// conditions its value, converted with the type named typ,
// SelectQuery::bind. Binding again replaces the value, and the count
// Count kept is dropped.
//
//	articles.Find().Where("Articles.id >= :start").Bind(":start", 2, "integer")
func (q *Query[E]) Bind(param string, value any, typ ...string) *Query[E] {
	q.dirty()
	q.binds = append(q.binds, queryBind{param: param, value: value, typ: typ})
	return q
}

// OrderBy adds to the ORDER BY clause what database.SelectQuery.OrderBy
// takes: a field name, a map of fields to directions, SQL, an Expression
// (one that binds values, such as a condition, is allowed) or a function
// building one, SelectQuery::orderBy. Like OrderByAsc, it must come from
// code, never from request input.
func (q *Query[E]) OrderBy(fields any) *Query[E] {
	q.dirty()
	q.order = append(q.order, queryOrder{field: fields})
	return q
}

// Union adds the rows of query, without duplicates, SelectQuery::union.
// query is another ORM Query (of any table; it is built when q runs, its
// Model.beforeFind dispatched), a database.SelectQuery or SQL text; it
// must select as many columns as q.
func (q *Query[E]) Union(query any) *Query[E] { return q.addSet(database.ClauseUnion, false, query) }

// UnionAll is Union keeping duplicates, SelectQuery::unionAll.
func (q *Query[E]) UnionAll(query any) *Query[E] {
	return q.addSet(database.ClauseUnion, true, query)
}

// Intersect keeps the rows query finds too, SelectQuery::intersect; query
// is what Union takes.
func (q *Query[E]) Intersect(query any) *Query[E] {
	return q.addSet(database.ClauseIntersect, false, query)
}

// IntersectAll is Intersect keeping duplicates,
// SelectQuery::intersectAll.
func (q *Query[E]) IntersectAll(query any) *Query[E] {
	return q.addSet(database.ClauseIntersect, true, query)
}

// addSet adds a combined query.
func (q *Query[E]) addSet(clause database.Clause, all bool, query any) *Query[E] {
	q.dirty()
	q.sets = append(q.sets, querySet{clause: clause, all: all, query: query})
	return q
}

// UseReadRole runs the query on the connection's read role (its "read"
// configuration, a replica), Query::useReadRole; Count counts there too.
func (q *Query[E]) UseReadRole() *Query[E] {
	q.dirty()
	q.role = database.RoleRead
	return q
}

// UseWriteRole runs the query on the write role, the default,
// Query::useWriteRole.
func (q *Query[E]) UseWriteRole() *Query[E] {
	q.dirty()
	q.role = database.RoleWrite
	return q
}

// ConnectionRole returns the role the query runs with, RoleWrite unless
// UseReadRole was called (Query::getConnectionRole). The queries reading
// its contained associations run with the same role.
func (q *Query[E]) ConnectionRole() database.Role {
	if q.role == "" {
		return database.RoleWrite
	}
	return q.role
}

// Counter makes Count call counter instead of counting in the database,
// SelectQuery::counter: counter gets a copy of the query after
// Model.beforeFind, without order, limit, offset and counter, to change
// and count as it likes (a grouped query counted without its grouping).
// nil restores the default count.
func (q *Query[E]) Counter(counter func(ctx context.Context, q *Query[E]) (int, error)) *Query[E] {
	q.dirty()
	q.counter = counter
	return q
}

// Reset empties the given clauses, so that the next call sets them
// afresh: CakePHP's $overwrite argument (select($fields, true),
// groupBy([], true)) as one method, as database.SelectQuery.Reset.
// ClauseSelect, ClauseDistinct, ClauseJoin (the InnerJoinWith and
// LeftJoinWith joins), ClauseWhere, ClauseGroup, ClauseHaving,
// ClauseOrder, ClauseLimit, ClauseOffset, ClauseUnion, ClauseIntersect and
// ClauseWith can be reset; another clause makes the query fail with
// database.ErrInvalidQuery when it runs.
//
//	q.Reset(database.ClauseSelect, database.ClauseGroup).Count(ctx)
func (q *Query[E]) Reset(clauses ...database.Clause) *Query[E] {
	q.dirty()
	for _, c := range clauses {
		switch c {
		case database.ClauseSelect:
			q.fields = nil
		case database.ClauseDistinct:
			q.distinct = false
			q.distinctOn = nil
		case database.ClauseJoin:
			q.joins = nil
			q.rawJoins = nil
		case database.ClauseWhere:
			q.where = nil
		case database.ClauseGroup:
			q.group = nil
		case database.ClauseHaving:
			q.having = nil
		case database.ClauseOrder:
			q.order = nil
		case database.ClauseLimit:
			q.limit = nil
		case database.ClauseOffset:
			q.offset = 0
		case database.ClauseWith:
			q.ctes = nil
		case database.ClauseUnion, database.ClauseIntersect:
			kept := q.sets[:0:0]
			for _, s := range q.sets {
				if s.clause != c {
					kept = append(kept, s)
				}
			}
			q.sets = kept
		default:
			if q.err == nil {
				q.err = fmt.Errorf("%w: orm: the %q clause cannot be reset", database.ErrInvalidQuery, c)
			}
		}
	}
	return q
}

// buildClauses adds the group, having, bindings, combined queries and
// role to sq.
func (q *Query[E]) buildClauses(ctx context.Context, sq *database.SelectQuery) error {
	if len(q.group) > 0 {
		sq.GroupBy(q.group...)
	}
	for _, h := range q.having {
		sq.Having(h.conditions, h.types...)
	}
	for _, b := range q.binds {
		sq.Bind(b.param, b.value, b.typ...)
	}
	for _, s := range q.sets {
		query := s.query
		if sub, ok := query.(subquerier); ok {
			built, err := sub.subquery(ctx)
			if err != nil {
				return err
			}
			query = built
		}
		switch {
		case s.clause == database.ClauseUnion && s.all:
			sq.UnionAll(query)
		case s.clause == database.ClauseUnion:
			sq.Union(query)
		case s.all:
			sq.IntersectAll(query)
		default:
			sq.Intersect(query)
		}
	}
	if q.role != "" {
		sq.SetConnectionRole(q.role)
	}
	return nil
}
