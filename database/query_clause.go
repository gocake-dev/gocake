package database

import (
	"fmt"
	"reflect"
	"strings"
)

// Bind binds value to a placeholder written in the query's SQL text
// (":name"), with an optional type that converts it, Query::bind:
//
//	q.Select("id").From("comments").Where([]any{"created BETWEEN :foo AND :bar"}).
//		Bind(":foo", from, "datetime").Bind(":bar", to, "datetime")
//
// When the query is a subquery its bound values go to the statement that
// contains it, for each placeholder that statement's SQL contains and has
// no value for yet. A param that is not a placeholder (":" and a name of
// letters, digits and "_", not starting with a digit), or more than one
// type, makes SQL return ErrInvalidQuery.
func (q *SelectQuery) Bind(param string, value any, typ ...string) *SelectQuery {
	q.bind(param, value, typ)
	return q
}

// Bind binds value to a placeholder written in the query's SQL text, as
// SelectQuery.Bind.
func (q *UpdateQuery) Bind(param string, value any, typ ...string) *UpdateQuery {
	q.bind(param, value, typ)
	return q
}

// Bind binds value to a placeholder written in the query's SQL text, as
// SelectQuery.Bind.
func (q *DeleteQuery) Bind(param string, value any, typ ...string) *DeleteQuery {
	q.bind(param, value, typ)
	return q
}

// Bind binds value to a placeholder written in the query's SQL text, as
// SelectQuery.Bind.
func (q *InsertQuery) Bind(param string, value any, typ ...string) *InsertQuery {
	q.bind(param, value, typ)
	return q
}

// ValueBinder returns the values bound to the query by Bind,
// Query::getValueBinder. The values the builder binds while compiling go
// to the binder given to SQL, never to this one.
func (q *queryCommon) ValueBinder() *ValueBinder { return &q.binder }

// QueryPart is a field or a table of a query as Clause returns it: a name
// (a string, also for a number written as it is) or an Expression, and its
// alias ("" for none).
type QueryPart struct {
	Alias string
	Value any
}

// JoinClause is one join as Clause returns it.
type JoinClause struct {
	Type       JoinType
	Table      QueryPart
	Conditions *QueryExpression
}

// NamedWindow is one definition of the WINDOW clause as Clause returns it.
type NamedWindow struct {
	Name   string
	Window *WindowExpression
}

// SetOperation is one query of a UNION, EXCEPT or INTERSECT as Clause
// returns it: SQL text or an Expression, and whether duplicates are kept.
type SetOperation struct {
	All   bool
	Query any
}

// selectClauses are the clauses of a SelectQuery, in CakePHP's order.
var selectClauses = []Clause{
	ClauseComment, ClauseWith, ClauseSelect, ClauseDistinct, ClauseModifier,
	ClauseOptimizerHint, ClauseFrom, ClauseJoin, ClauseWhere, ClauseGroup,
	ClauseHaving, ClauseWindow, ClauseOrder, ClauseLimit, ClauseOffset,
	ClauseUnion, ClauseExcept, ClauseIntersect, ClauseEpilog,
}

// Clause returns a part of the query, Query::clause. Lists are copies;
// the expressions in them are the query's own, so changing one changes the
// query, as in CakePHP. The value's type depends on the clause:
//
//   - comment: string
//   - with: []*CommonTableExpression
//   - select, from, group: []QueryPart
//   - distinct: bool, or []QueryPart for DistinctOn's fields
//   - modifier: []any (strings and Expressions)
//   - optimizerHint: []string
//   - join: []JoinClause
//   - where, having: *QueryExpression (nil before the first call)
//   - window: []NamedWindow
//   - order: *OrderByExpression (nil before the first call)
//   - limit: nil, an int or an Expression; offset: an int (0 when
//     unset) or an Expression
//   - union, except, intersect: []SetOperation
//   - epilog: nil, a string or an Expression
//
// A clause the query does not have is an ErrInvalidQuery that names the
// valid ones.
func (q *SelectQuery) Clause(name Clause) (any, error) {
	switch name {
	case ClauseComment:
		return q.comment, nil
	case ClauseWith:
		return append([]*CommonTableExpression(nil), q.with...), nil
	case ClauseSelect:
		return exportParts(q.fields), nil
	case ClauseDistinct:
		if len(q.distinctOn) > 0 {
			return exportParts(q.distinctOn), nil
		}
		return q.distinct, nil
	case ClauseModifier:
		return append([]any(nil), q.modifiers...), nil
	case ClauseOptimizerHint:
		return append([]string(nil), q.hints...), nil
	case ClauseFrom:
		return exportParts(q.from), nil
	case ClauseJoin:
		out := make([]JoinClause, len(q.joins))
		for i, j := range q.joins {
			out[i] = JoinClause{Type: j.kind, Table: exportPart(j.table), Conditions: j.conditions}
		}
		return out, nil
	case ClauseWhere:
		return q.where, nil
	case ClauseGroup:
		return exportParts(q.group), nil
	case ClauseHaving:
		return q.having, nil
	case ClauseWindow:
		out := make([]NamedWindow, len(q.windows))
		for i, w := range q.windows {
			out[i] = NamedWindow{Name: w.name.Identifier(), Window: w.window}
		}
		return out, nil
	case ClauseOrder:
		return q.order, nil
	case ClauseLimit:
		return q.limit, nil
	case ClauseOffset:
		if q.offset == nil {
			return 0, nil
		}
		return q.offset, nil
	case ClauseUnion:
		return exportSet(q.union), nil
	case ClauseExcept:
		return exportSet(q.except), nil
	case ClauseIntersect:
		return exportSet(q.intersect), nil
	case ClauseEpilog:
		return q.epilog, nil
	}
	return nil, undefinedClause(name, selectClauses)
}

func undefinedClause(name Clause, valid []Clause) error {
	names := make([]string, len(valid))
	for i, c := range valid {
		names[i] = "`" + string(c) + "`"
	}
	return fmt.Errorf("%w: the `%s` clause is not defined. Valid clauses are: %s", ErrInvalidQuery, name, strings.Join(names, ", "))
}

func exportPart(p queryPart) QueryPart {
	v := p.value
	if n, ok := v.(number); ok {
		v = string(n)
	}
	return QueryPart{Alias: p.alias, Value: v}
}

func exportParts(parts []queryPart) []QueryPart {
	out := make([]QueryPart, len(parts))
	for i, p := range parts {
		out[i] = exportPart(p)
	}
	return out
}

func exportSet(list []setOperand) []SetOperation {
	out := make([]SetOperation, len(list))
	for i, o := range list {
		out[i] = SetOperation{All: o.all, Query: o.query}
	}
	return out
}

// TraverseExpressions calls fn once for every Expression in the query's
// clauses, Query::traverseExpressions: depth first, each expression after
// the expressions it contains, and each only once however often the tree
// holds it. Subqueries are entered but not passed to fn themselves. fn may
// traverse the query again.
func (q *SelectQuery) TraverseExpressions(fn func(Expression)) *SelectQuery {
	visited := map[Expression]bool{}
	var visit func(Expression)
	visit = func(e Expression) {
		if e == nil {
			return
		}
		if r := reflect.ValueOf(e); r.Kind() == reflect.Pointer {
			if r.IsNil() || visited[e] {
				return
			}
			visited[e] = true
		}
		e.Traverse(visit)
		if _, isQuery := e.(*SelectQuery); !isQuery {
			fn(e)
		}
	}
	q.Traverse(visit)
	return q
}
