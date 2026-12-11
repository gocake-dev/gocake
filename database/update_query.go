package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sort"
	"strings"
)

// ErrEmptyUpdate is returned when an UPDATE has no table or nothing to set.
var ErrEmptyUpdate = errors.New("an update query needs a table and fields to set")

// UpdateQuery builds an UPDATE statement, CakePHP's
// Database\Query\UpdateQuery: common table expressions, optimizer hints,
// modifiers, the table, the fields to set, the conditions of the rows to
// change (in the forms SelectQuery.Where takes) and an epilog. Without
// conditions every row is changed.
//
// As CakePHP's driver does, the "alias." prefix of the conditions' fields
// is dropped (outside subqueries), since most databases accept no alias
// in an UPDATE; for the same reason a query with joins is refused.
type UpdateQuery struct {
	queryCommon
	table any // a string or an Expression; nil for none
	joins []joinPart
	set   *QueryExpression // nil until the first assignment
	where *QueryExpression // nil until the first condition
}

// UpdateQuery returns an UPDATE of table for c, Connection::updateQuery;
// "" leaves the table to Update.
func (c *Connection) UpdateQuery(table string) *UpdateQuery {
	q := &UpdateQuery{queryCommon: queryCommon{conn: c}}
	if table != "" {
		q.Update(table)
	}
	return q
}

// TypeMap returns the query's type map, TypeMapTrait::getTypeMap: the
// types that the values of assignments, conditions and join conditions
// added from now on are bound with when the call names none.
func (q *UpdateQuery) TypeMap() *TypeMap { return q.queryTypeMap() }

// SetTypeMap replaces the query's type map (nil for an empty one),
// TypeMapTrait::setTypeMap. The SET and WHERE clauses created before keep
// the map they were given.
func (q *UpdateQuery) SetTypeMap(m *TypeMap) *UpdateQuery {
	q.setTypeMap(m)
	return q
}

// SetDefaultTypes sets the default types of the query's type map on a new
// map, as SelectQuery.SetDefaultTypes: set them before the first Set or
// Where.
func (q *UpdateQuery) SetDefaultTypes(types map[string]string) *UpdateQuery {
	q.setDefaultTypes(types)
	return q
}

// DefaultTypes returns a copy of the default types of the query's type
// map, TypeMapTrait::getDefaultTypes.
func (q *UpdateQuery) DefaultTypes() map[string]string { return q.defaultTypes() }

// SetTypeBuilder sets the function that builds, by name, the types the
// query's bound values are converted with when it runs; nil means
// BuildType. The ORM gives its queries one whose date-time types write
// in the connection's session zone. A subquery's values are bound by
// the query that runs it, with that query's builder.
func (q *UpdateQuery) SetTypeBuilder(build func(name string) Type) *UpdateQuery {
	q.typeBuilder = build
	return q
}

// setClause returns the SET expression, created on first use with the
// query's type map (UpdateQuery::set's newExpr()).
func (q *UpdateQuery) setClause() *QueryExpression {
	if q.set == nil {
		q.set = NewQueryExpression(nil, q.TypeMap(), ",")
	}
	return q.set
}

// whereClause returns the WHERE expression, created on first use with the
// query's type map (Query::_conjugate's newExpr()).
func (q *UpdateQuery) whereClause() *QueryExpression {
	if q.where == nil {
		q.where = NewQueryExpression(nil, q.TypeMap(), "AND")
	}
	return q.where
}

// Update sets the table to change, a name (quoted when the SQL is built)
// or an Expression, replacing an earlier one (UpdateQuery::update).
func (q *UpdateQuery) Update(table any) *UpdateQuery {
	switch table.(type) {
	case string, Expression:
		q.table = table
	default:
		q.fail(fmt.Errorf("%w: the table of an update must be a string or an Expression, got %T", ErrInvalidQuery, table))
	}
	return q
}

// Set adds "column = value" to the SET clause, the value bound with the
// optional type, else the column's type in the query's type map
// (UpdateQuery::set($key, $value, $type)). The value may be an Expression,
// such as a SelectQuery, which is written in parentheses. column must be
// a column name, as for InsertQuery.Insert; anything else is
// ErrInvalidQuery.
func (q *UpdateQuery) Set(column string, value any, typ ...string) *UpdateQuery {
	if !q.checkColumn(column) {
		return q
	}
	q.setClause().Eq(column, value, typ...)
	return q
}

// SetValues adds "column = value" for each entry of values, in the order
// of the column names (a Go map has none of its own), each bound with its
// type from types or the query's type map: set(['title' => 'mark', ...],
// $types). The keys are
// column names as they are, never parsed for operators, so a name may
// contain spaces; a key that is not a column name is ErrInvalidQuery.
func (q *UpdateQuery) SetValues(values map[string]any, types ...map[string]string) *UpdateQuery {
	set := q.setClause()
	typeMap := set.TypeMap().withTypes(mergeTypes(types))
	columns := make([]string, 0, len(values))
	for c := range values {
		columns = append(columns, c)
	}
	sort.Strings(columns)
	for _, c := range columns {
		if !q.checkColumn(c) {
			return q
		}
	}
	for _, c := range columns {
		set.Add(NewComparisonExpression(c, values[c], typeMap.Type(c), "="), nil)
	}
	return q
}

// checkColumn records ErrInvalidQuery and reports false when name is not
// a column name (columnName): the quoter would copy the rest of such a
// name into the SET clause as SQL.
func (q *UpdateQuery) checkColumn(name string) bool {
	if columnName(name) {
		return true
	}
	q.fail(fmt.Errorf("%w: column `%s` of an update is not a column name", ErrInvalidQuery, name))
	return false
}

// SetExpression adds assignments built otherwise: an Expression (such as
// QueryExpression.EqualFields, or SQL text like "count = count + 1" in a
// QueryExpression), a list of conditions, or a ConditionsFunc, which is
// given a new expression joined by commas and returns what to add
// (UpdateQuery::set with an expression, a list or a Closure).
func (q *UpdateQuery) SetExpression(assignments any, types ...map[string]string) *UpdateQuery {
	set := q.setClause()
	if fn, ok := assignments.(ConditionsFunc); ok {
		assignments = fn(NewQueryExpression(nil, set.TypeMap(), ","), set)
	}
	set.Add(assignments, mergeTypes(types))
	return q
}

// Where adds conditions, joined by AND to each other and to earlier
// calls, as SelectQuery.Where does; a ConditionsFunc builds on a new
// expression.
func (q *UpdateQuery) Where(conditions any, types ...map[string]string) *UpdateQuery {
	conjugate(q.whereClause(), conditions, types)
	return q
}

// Join adds a join, as SelectQuery.Join. CakePHP's compiler writes no
// joins in an UPDATE and its driver refuses a query that has them, since
// the conditions lose their aliases: SQL returns ErrInvalidQuery while a
// join is set.
func (q *UpdateQuery) Join(kind JoinType, table any, alias string, conditions any, types ...map[string]string) *UpdateQuery {
	on := NewQueryExpression(nil, q.TypeMap(), "AND")
	if conditions != nil {
		on.Add(conditions, mergeTypes(types))
	}
	q.joins = append(q.joins, joinPart{kind: kind, table: q.part("a joined table", alias, table), conditions: on})
	return q
}

// With adds common table expressions written before UPDATE, as
// SelectQuery.With. MariaDB accepts none in an UPDATE.
func (q *UpdateQuery) With(ctes ...any) *UpdateQuery {
	q.addWith(ctes)
	return q
}

// Modifier adds words written after UPDATE, such as MySQL's
// LOW_PRIORITY or IGNORE, as SelectQuery.Modifier.
func (q *UpdateQuery) Modifier(modifiers ...any) *UpdateQuery {
	q.addModifiers(modifiers)
	return q
}

// OptimizerHint adds optimizer hints written after UPDATE, as
// SelectQuery.OptimizerHint.
func (q *UpdateQuery) OptimizerHint(hints ...string) *UpdateQuery {
	q.hints = append(q.hints, hints...)
	return q
}

// Comment sets the comment written before the statement, as
// SelectQuery.Comment.
func (q *UpdateQuery) Comment(text string) *UpdateQuery {
	q.comment = text
	return q
}

// Epilog sets SQL written at the end of the statement, such as
// "RETURNING id" on PostgreSQL and SQLite, as SelectQuery.Epilog.
func (q *UpdateQuery) Epilog(expression any) *UpdateQuery {
	q.setEpilog(expression)
	return q
}

// Reset empties the given clauses (comment, with, optimizer hints,
// modifiers, update, join, set, where, epilog), CakePHP's $overwrite. Any
// other clause makes SQL return ErrInvalidQuery.
func (q *UpdateQuery) Reset(clauses ...Clause) *UpdateQuery {
	for _, c := range clauses {
		if q.reset(c) {
			continue
		}
		switch c {
		case ClauseUpdate:
			q.table = nil
		case ClauseJoin:
			q.joins = nil
		case ClauseSet:
			q.set = nil
		case ClauseWhere:
			q.where = nil
		default:
			q.fail(fmt.Errorf("%w: an update query has no %q clause", ErrInvalidQuery, c))
		}
	}
	return q
}

// Clone returns a copy of q whose parts are copies, so changing one does
// not change the other.
func (q *UpdateQuery) Clone() *UpdateQuery {
	c := &UpdateQuery{
		queryCommon: q.cloneCommon(),
		table:       cloneOperand(q.table),
		set:         cloneClause(q.set),
		where:       cloneClause(q.where),
	}
	if q.joins != nil {
		c.joins = make([]joinPart, len(q.joins))
		for i, j := range q.joins {
			c.joins[i] = joinPart{
				kind:       j.kind,
				table:      queryPart{alias: j.table.alias, value: cloneOperand(j.table.value)},
				conditions: j.conditions.Clone().(*QueryExpression),
			}
		}
	}
	return c
}

// SQL returns the statement with CakePHP's named placeholders (":c0"),
// its values bound to b, Query::sql: comment, WITH, UPDATE with optimizer
// hints and modifiers, the table, SET, WHERE and the epilog
// (_updateParts). Names are quoted on a copy, so q is not changed.
func (q *UpdateQuery) SQL(b *ValueBinder) (string, error) {
	if b == nil {
		b = q.ownBinder()
	}
	if q.err != nil {
		return "", q.err
	}
	if len(q.joins) > 0 {
		return "", fmt.Errorf("%w: aliases are being removed from conditions for UPDATE/DELETE queries, this can break references to joined tables", ErrInvalidQuery)
	}
	if q.table == nil || q.set == nil || q.set.Count() == 0 {
		return "", ErrEmptyUpdate
	}
	p := q.prepare(q.conn.Driver())
	var sql strings.Builder
	if err := p.compileHead(&sql, b); err != nil {
		return "", err
	}
	sql.WriteString("UPDATE")
	if err := p.compileKeywordTail(&sql, b); err != nil {
		return "", err
	}
	table, err := stringifyPart(p.table, b)
	if err != nil {
		return "", err
	}
	sql.WriteString(" " + table)
	set, err := compileSet(p.set, b)
	if err != nil {
		return "", err
	}
	sql.WriteString(" SET " + set)
	if err := writeWhere(&sql, p.where, b); err != nil {
		return "", err
	}
	if err := p.compileEpilog(&sql, b); err != nil {
		return "", err
	}
	q.propagateBindings(sql.String(), b)
	return sql.String(), nil
}

// compileSet writes the assignments without the parentheses a list of
// several conditions gets, QueryCompiler::_buildSetPart. CakePHP cuts the
// first and last character of any SET text starting with "("; gocake cuts
// them only when they are the list's own, found through the expressions
// that hold a single expression (as a ConditionsFunc's result is held).
func compileSet(set *QueryExpression, b *ValueBinder) (string, error) {
	list := set
	for len(list.conditions) == 1 {
		inner, ok := list.conditions[0].(*QueryExpression)
		if !ok {
			break
		}
		list = inner
	}
	sql, err := set.SQL(b)
	if err != nil {
		return "", err
	}
	if len(list.conditions) > 1 {
		sql = sql[1 : len(sql)-1]
	}
	return sql, nil
}

// prepare returns a copy of q translated and quoted for d, the driver's
// transformQuery: Driver::_updateQueryTranslator removes the aliases of
// the conditions' fields, then names are quoted.
func (q *UpdateQuery) prepare(d Driver) *UpdateQuery {
	c := &UpdateQuery{
		queryCommon: q.prepareCommon(d),
		table:       q.table,
	}
	switch t := q.table.(type) {
	case string:
		c.table = d.QuoteIdentifier(t)
	case Expression:
		c.table = prepareTree(d, t)
	}
	if q.where != nil {
		c.where = q.where.Clone().(*QueryExpression)
		removeAliasesFromConditions(c.where)
		c.where = prepareTree(d, c.where).(*QueryExpression)
	}
	c.set = prepareTree(d, q.set).(*QueryExpression)
	return c
}

// Statement returns the statement as the connection runs it: "?"
// placeholders and the values bound to them, converted through their
// types.
func (q *UpdateQuery) Statement() (string, []any, error) {
	b := q.ownBinder()
	query, err := q.SQL(b)
	if err != nil {
		return "", nil, err
	}
	return b.positional(query, q.conn.Driver(), q.typeBuilderOrDefault())
}

// Execute runs the statement; Result.RowsAffected counts the rows changed.
func (q *UpdateQuery) Execute(ctx context.Context) (sql.Result, error) {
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
