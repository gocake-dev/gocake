package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
)

// ErrEmptyDelete is returned when a DELETE has no table.
var ErrEmptyDelete = errors.New("a delete query needs a table")

// DeleteQuery builds a DELETE statement, CakePHP's
// Database\Query\DeleteQuery: common table expressions, optimizer hints,
// modifiers, the table, the conditions of the rows to remove (in the forms
// SelectQuery.Where takes) and an epilog. Without conditions every row is
// deleted.
//
// When a table has an alias, the alias is dropped and the conditions lose
// the "alias." prefix of their fields, as CakePHP's driver does, since
// most databases accept no alias in a DELETE. A DeleteQuery has no joins:
// CakePHP's compiler never writes them (specs/database-query.md).
type DeleteQuery struct {
	queryCommon
	from  []queryPart
	where *QueryExpression // nil until the first condition
}

// DeleteQuery returns a DELETE from table for c, Connection::deleteQuery;
// "" leaves the table to From.
func (c *Connection) DeleteQuery(table string) *DeleteQuery {
	q := &DeleteQuery{queryCommon: queryCommon{conn: c}}
	if table != "" {
		q.From(table)
	}
	return q
}

// From adds tables to delete from, Query::from (and DeleteQuery::delete
// with a table): names, quoted when the SQL is built.
func (q *DeleteQuery) From(tables ...string) *DeleteQuery {
	for _, t := range tables {
		q.from = append(q.from, q.part("a table", "", t))
	}
	return q
}

// FromAs adds table under alias, CakePHP's from(['alias' => table]). The
// alias is dropped when the SQL is built, and with it the "alias." prefix
// of the fields in the conditions (outside subqueries).
func (q *DeleteQuery) FromAs(alias, table string) *DeleteQuery {
	q.from = append(q.from, q.part("a table", alias, table))
	return q
}

// TypeMap returns the query's type map, TypeMapTrait::getTypeMap: the
// types that the values of conditions added from now on are bound with
// when the call names none.
func (q *DeleteQuery) TypeMap() *TypeMap { return q.queryTypeMap() }

// SetTypeMap replaces the query's type map (nil for an empty one),
// TypeMapTrait::setTypeMap. A WHERE clause created before keeps the map
// it was given.
func (q *DeleteQuery) SetTypeMap(m *TypeMap) *DeleteQuery {
	q.setTypeMap(m)
	return q
}

// SetDefaultTypes sets the default types of the query's type map on a new
// map, as SelectQuery.SetDefaultTypes: set them before the first Where.
func (q *DeleteQuery) SetDefaultTypes(types map[string]string) *DeleteQuery {
	q.setDefaultTypes(types)
	return q
}

// DefaultTypes returns a copy of the default types of the query's type
// map, TypeMapTrait::getDefaultTypes.
func (q *DeleteQuery) DefaultTypes() map[string]string { return q.defaultTypes() }

// SetTypeBuilder sets the function that builds, by name, the types the
// query's bound values are converted with when it runs; nil means
// BuildType. The ORM gives its queries one whose date-time types write
// in the connection's session zone. A subquery's values are bound by
// the query that runs it, with that query's builder.
func (q *DeleteQuery) SetTypeBuilder(build func(name string) Type) *DeleteQuery {
	q.typeBuilder = build
	return q
}

// Where adds conditions, joined by AND to each other and to earlier
// calls, as SelectQuery.Where does; a ConditionsFunc builds on a new
// expression.
func (q *DeleteQuery) Where(conditions any, types ...map[string]string) *DeleteQuery {
	if q.where == nil {
		q.where = NewQueryExpression(nil, q.TypeMap(), "AND")
	}
	conjugate(q.where, conditions, types)
	return q
}

// With adds common table expressions written before DELETE, as
// SelectQuery.With. MariaDB accepts none in a DELETE.
func (q *DeleteQuery) With(ctes ...any) *DeleteQuery {
	q.addWith(ctes)
	return q
}

// Modifier adds words written after DELETE, such as MySQL's IGNORE or
// QUICK, as SelectQuery.Modifier.
func (q *DeleteQuery) Modifier(modifiers ...any) *DeleteQuery {
	q.addModifiers(modifiers)
	return q
}

// OptimizerHint adds optimizer hints written after DELETE, as
// SelectQuery.OptimizerHint.
func (q *DeleteQuery) OptimizerHint(hints ...string) *DeleteQuery {
	q.hints = append(q.hints, hints...)
	return q
}

// Comment sets the comment written before the statement, as
// SelectQuery.Comment.
func (q *DeleteQuery) Comment(text string) *DeleteQuery {
	q.comment = text
	return q
}

// Epilog sets SQL written at the end of the statement, such as
// "RETURNING id" on PostgreSQL and SQLite, as SelectQuery.Epilog.
func (q *DeleteQuery) Epilog(expression any) *DeleteQuery {
	q.setEpilog(expression)
	return q
}

// Reset empties the given clauses (comment, with, optimizer hints,
// modifiers, from, where, epilog), CakePHP's $overwrite. Any other clause
// makes SQL return ErrInvalidQuery.
func (q *DeleteQuery) Reset(clauses ...Clause) *DeleteQuery {
	for _, c := range clauses {
		if q.reset(c) {
			continue
		}
		switch c {
		case ClauseFrom:
			q.from = nil
		case ClauseWhere:
			q.where = nil
		default:
			q.fail(fmt.Errorf("%w: a delete query has no %q clause", ErrInvalidQuery, c))
		}
	}
	return q
}

// SQL returns the statement with CakePHP's named placeholders (":c0"),
// its values bound to b, Query::sql: comment, WITH, DELETE with optimizer
// hints and modifiers, FROM, WHERE and the epilog (_deleteParts). Names
// are quoted on a copy, so q is not changed.
func (q *DeleteQuery) SQL(b *ValueBinder) (string, error) {
	if b == nil {
		b = q.ownBinder()
	}
	if q.err != nil {
		return "", q.err
	}
	if len(q.from) == 0 {
		return "", ErrEmptyDelete
	}
	p := q.prepare(q.conn.Driver())
	var sql strings.Builder
	if err := p.compileHead(&sql, b); err != nil {
		return "", err
	}
	sql.WriteString("DELETE")
	if err := p.compileKeywordTail(&sql, b); err != nil {
		return "", err
	}
	from, err := stringifyParts(p.from, b, " ")
	if err != nil {
		return "", err
	}
	sql.WriteString(" FROM " + strings.Join(from, ", "))
	if err := writeWhere(&sql, p.where, b); err != nil {
		return "", err
	}
	if err := p.compileEpilog(&sql, b); err != nil {
		return "", err
	}
	q.propagateBindings(sql.String(), b)
	return sql.String(), nil
}

// prepare returns a copy of q translated and quoted for d, the driver's
// transformQuery: Driver::_deleteQueryTranslator drops the tables'
// aliases and, when there were any, the aliases of the conditions'
// fields; then names are quoted.
func (q *DeleteQuery) prepare(d Driver) *DeleteQuery {
	c := &DeleteQuery{queryCommon: q.prepareCommon(d), where: cloneClause(q.where)}
	c.from = make([]queryPart, len(q.from))
	hadAlias := false
	for i, p := range q.from {
		if p.alias != "" {
			hadAlias = true
		}
		c.from[i] = queryPart{value: p.value}
		if s, ok := p.value.(string); ok {
			c.from[i].value = d.QuoteIdentifier(s)
		}
	}
	if c.where != nil {
		if hadAlias {
			removeAliasesFromConditions(c.where)
		}
		c.where = prepareTree(d, c.where).(*QueryExpression)
	}
	return c
}

// removeAliasesFromConditions strips "alias." from the fields of the
// comparisons and the identifiers in where, Driver::
// _removeAliasesFromConditions. As in CakePHP, a subquery in the
// conditions keeps its own: its expressions are not reached.
func removeAliasesFromConditions(where *QueryExpression) {
	inSubquery := map[Expression]bool{}
	where.Traverse(func(e Expression) {
		if s, ok := e.(*SelectQuery); ok {
			s.Traverse(func(n Expression) {
				if reflect.TypeOf(n).Comparable() {
					inSubquery[n] = true
				}
			})
		}
	})
	unalias := func(name string) string {
		if _, after, found := strings.Cut(name, "."); found {
			return after
		}
		return name
	}
	where.Traverse(func(e Expression) {
		if reflect.TypeOf(e).Comparable() && inSubquery[e] {
			return
		}
		switch x := e.(type) {
		case *ComparisonExpression:
			if s, ok := x.field.(string); ok {
				x.field = unalias(s)
			}
		case *DistinctComparisonExpression:
			if s, ok := x.field.(string); ok {
				x.field = unalias(s)
			}
		case *IdentifierExpression:
			x.identifier = unalias(x.identifier)
		}
	})
}

// Statement returns the statement as the connection runs it: "?"
// placeholders and the values bound to them, converted through their
// types.
func (q *DeleteQuery) Statement() (string, []any, error) {
	b := q.ownBinder()
	query, err := q.SQL(b)
	if err != nil {
		return "", nil, err
	}
	return b.positional(query, q.conn.Driver(), q.typeBuilderOrDefault())
}

// Execute runs the statement; Result.RowsAffected counts the rows deleted.
func (q *DeleteQuery) Execute(ctx context.Context) (sql.Result, error) {
	query, args, err := q.Statement()
	if err != nil {
		return nil, err
	}
	res, err := q.conn.Execute(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	q.markRan(query, args)
	return res, nil
}
