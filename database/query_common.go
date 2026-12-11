package database

import (
	"fmt"
	"strconv"
	"strings"
)

// queryCommon holds the parts every kind of query has, CakePHP's Query
// base class: the connection, the first error met while building, the
// comment, the common table expressions, optimizer hints, modifiers and
// the epilog. SelectQuery and DeleteQuery embed it; each keeps its own
// exported methods, which return the query for chaining, and calls these.
type queryCommon struct {
	conn      *Connection
	prepared  bool // a quoted and translated copy, ready to compile
	err       error
	comment   string
	with      []*CommonTableExpression
	hints     []string
	modifiers []any // strings and Expressions
	epilog    any   // a string or an Expression; nil for none
	binder    ValueBinder
	typeMap   *TypeMap // TypeMapTrait's map; nil until first needed
	role      Role     // the connection role; "" is RoleWrite
	// typeBuilder builds the types bound values are converted with by
	// name; nil means BuildType (SetTypeBuilder).
	typeBuilder func(name string) Type
	ran         *ranStatement // the statement last run; nil until run, and in a clone
}

// ConnectionRole returns the connection role the query runs with
// (Query::getConnectionRole): RoleWrite unless a SelectQuery was given
// the read role.
func (q *queryCommon) ConnectionRole() Role {
	if q.role == "" {
		return RoleWrite
	}
	return q.role
}

// typeBuilderOrDefault is the function the query's bound values are
// converted with: its TypeBuilder, or BuildType.
func (q *queryCommon) typeBuilderOrDefault() func(string) Type {
	if q.typeBuilder == nil {
		return BuildType
	}
	return q.typeBuilder
}

// roleDriver is the driver of the query's connection role.
func (q *queryCommon) roleDriver() Driver { return q.conn.RoleDriver(q.ConnectionRole()) }

// queryTypeMap returns the query's type map, created empty when unset
// (TypeMapTrait::getTypeMap).
func (q *queryCommon) queryTypeMap() *TypeMap {
	if q.typeMap == nil {
		q.typeMap = NewTypeMap(nil)
	}
	return q.typeMap
}

// setTypeMap is TypeMapTrait::setTypeMap; nil means an empty map.
func (q *queryCommon) setTypeMap(m *TypeMap) {
	if m == nil {
		m = NewTypeMap(nil)
	}
	q.typeMap = m
}

// setDefaultTypes is TypeMapTrait::setDefaultTypes on a new map, so the
// expressions and clones already given the old one keep it.
func (q *queryCommon) setDefaultTypes(types map[string]string) {
	q.typeMap = q.queryTypeMap().Clone().SetDefaults(types)
}

// defaultTypes is TypeMapTrait::getDefaultTypes, never nil.
func (q *queryCommon) defaultTypes() map[string]string {
	d := q.queryTypeMap().Defaults()
	if d == nil {
		d = map[string]string{}
	}
	return d
}

func (q *queryCommon) fail(err error) {
	if q.err == nil {
		q.err = err
	}
}

// part checks that v is a string, an Expression or a number (written as
// it is, as PHP's select(['one' => 1])).
func (q *queryCommon) part(what, alias string, v any) queryPart {
	if nilExpression(v) {
		q.fail(fmt.Errorf("%w: nil %s", ErrInvalidQuery, what))
		return queryPart{alias: alias, value: invalidExpression{}}
	}
	switch n := v.(type) {
	case string, Expression:
	case int:
		v = number(strconv.Itoa(n))
	case int64:
		v = number(strconv.FormatInt(n, 10))
	case float64:
		v = number(strconv.FormatFloat(n, 'g', -1, 64))
	default:
		q.fail(fmt.Errorf("%w: %s must be a string or an Expression, got %T", ErrInvalidQuery, what, v))
	}
	return queryPart{alias: alias, value: v}
}

// addModifiers is Query::modifier: strings and Expressions.
func (q *queryCommon) addModifiers(modifiers []any) {
	for _, m := range modifiers {
		switch m.(type) {
		case string, Expression:
			q.modifiers = append(q.modifiers, m)
		default:
			q.fail(fmt.Errorf("%w: a modifier must be a string or an Expression, got %T", ErrInvalidQuery, m))
		}
	}
}

// setEpilog is Query::epilog: a string, an Expression or nil.
func (q *queryCommon) setEpilog(expression any) {
	switch expression.(type) {
	case nil, string, Expression:
		q.epilog = expression
	default:
		q.fail(fmt.Errorf("%w: an epilog must be a string or an Expression, got %T", ErrInvalidQuery, expression))
	}
}

// addWith is Query::with: each CTE is a *CommonTableExpression or a
// CTEFunc, which is given a new expression and a new SelectQuery on the
// same connection.
func (q *queryCommon) addWith(ctes []any) {
	for _, cte := range ctes {
		var c *CommonTableExpression
		switch v := cte.(type) {
		case *CommonTableExpression:
			c = v
		case CTEFunc:
			c = v(NewCommonTableExpression("", nil), q.conn.SelectQuery())
		default:
			q.fail(fmt.Errorf("%w: a common table expression must be a *CommonTableExpression or a CTEFunc, got %T", ErrInvalidQuery, cte))
			continue
		}
		if c == nil {
			q.fail(fmt.Errorf("%w: you must return a `CommonTableExpression` from a func passed to With", ErrInvalidQuery))
			continue
		}
		q.with = append(q.with, c)
	}
}

// bind is Query::bind: param is a named placeholder (":name") written in
// the query's SQL text; anything else fails the query.
func (q *queryCommon) bind(param string, value any, typ []string) {
	if len(typ) > 1 {
		q.fail(fmt.Errorf("%w: Bind takes one type, got %d", ErrInvalidQuery, len(typ)))
		return
	}
	if !isPlaceholder(param) {
		q.fail(fmt.Errorf("%w: a bound parameter must be a placeholder such as \":name\", got %q", ErrInvalidQuery, param))
		return
	}
	t := ""
	if len(typ) == 1 {
		t = typ[0]
	}
	q.binder.Bind(param, value, t)
}

// ownBinder is the binder a statement compiles into when no other is
// given: a copy of the values bound by Bind with the placeholder counter
// restarted, as Query::sql uses the query's own binder after resetCount.
// The values bound by Bind are there before the builder's own, so a
// subquery's value for the same placeholder does not replace them.
func (q *queryCommon) ownBinder() *ValueBinder {
	b := q.binder.clone()
	b.count = 0
	return &b
}

// isPlaceholder reports whether param is ":" and a name of letters,
// digits and "_" that does not start with a digit, as Positional reads one.
func isPlaceholder(param string) bool {
	if len(param) < 2 || param[0] != ':' || (param[1] >= '0' && param[1] <= '9') {
		return false
	}
	for i := 1; i < len(param); i++ {
		if !isNameByte(param[i]) {
			return false
		}
	}
	return true
}

// propagateBindings adds to b the values bound to the query by Bind whose
// placeholder sql contains and b has no value for, as
// QueryCompiler::compile propagates a subquery's bindings.
func (q *queryCommon) propagateBindings(sql string, b *ValueBinder) {
	for _, bd := range q.binder.bindings {
		if _, ok := b.index[bd.Param]; ok || !containsPlaceholder(sql, bd.Param) {
			continue
		}
		b.Bind(bd.Param, bd.Value, bd.Type)
	}
}

// containsPlaceholder reports whether param occurs in sql followed by a
// character that cannot continue its name (PHP's '/:name(?:\W|$)/').
func containsPlaceholder(sql, param string) bool {
	for i := 0; ; {
		k := strings.Index(sql[i:], param)
		if k < 0 {
			return false
		}
		end := i + k + len(param)
		if end == len(sql) || !isNameByte(sql[end]) {
			return true
		}
		i = end
	}
}

// reset empties one of the common clauses and reports whether c is one.
func (q *queryCommon) reset(c Clause) bool {
	switch c {
	case ClauseComment:
		q.comment = ""
	case ClauseWith:
		q.with = nil
	case ClauseOptimizerHint:
		q.hints = nil
	case ClauseModifier:
		q.modifiers = nil
	case ClauseEpilog:
		q.epilog = nil
	default:
		return false
	}
	return true
}

// cloneCommon returns a copy whose CTEs, hints, modifiers and epilog are
// copies.
func (q *queryCommon) cloneCommon() queryCommon {
	c := *q
	c.ran = nil
	c.hints = append([]string(nil), q.hints...)
	c.modifiers = make([]any, len(q.modifiers))
	for i, m := range q.modifiers {
		c.modifiers[i] = cloneOperand(m)
	}
	c.epilog = cloneOperand(q.epilog)
	c.binder = q.binder.clone()
	if q.with != nil {
		c.with = make([]*CommonTableExpression, len(q.with))
		for i, cte := range q.with {
			c.with[i] = cte.Clone().(*CommonTableExpression)
		}
	}
	return c
}

// compileHead writes the comment and the WITH clause, the parts before
// the statement's keyword.
func (q *queryCommon) compileHead(sql *strings.Builder, b *ValueBinder) error {
	for _, hint := range q.hints {
		if err := checkComment("an optimizer hint", hint); err != nil {
			return err
		}
	}
	if q.comment != "" {
		if err := checkComment("a query comment", q.comment); err != nil {
			return err
		}
		sql.WriteString("/* " + q.comment + " */ ")
	}
	if len(q.with) > 0 {
		with, err := compileWith(q.with, b)
		if err != nil {
			return err
		}
		sql.WriteString(with)
	}
	return nil
}

// compileKeywordTail writes the optimizer hints and the modifiers that
// follow the statement's keyword (SELECT, DELETE, ...).
func (q *queryCommon) compileKeywordTail(sql *strings.Builder, b *ValueBinder) error {
	hint, err := compileOptimizerHint(q.hints, q.conn.Driver())
	if err != nil {
		return err
	}
	sql.WriteString(hint)
	for _, m := range q.modifiers {
		s, err := compileOperand("a modifier", m, b)
		if err != nil {
			return err
		}
		sql.WriteString(" " + s)
	}
	return nil
}

// compileEpilog writes the epilog, last in the statement.
func (q *queryCommon) compileEpilog(sql *strings.Builder, b *ValueBinder) error {
	if q.epilog == nil {
		return nil
	}
	epilog, err := compileOperand("an epilog", q.epilog, b)
	if err != nil {
		return err
	}
	sql.WriteString(" " + epilog)
	return nil
}

// prepareCommon returns a copy whose CTEs, modifiers and epilog are
// quoted and translated for d (prepareTree, which copies them).
func (q *queryCommon) prepareCommon(d Driver) queryCommon {
	c := *q
	c.hints = append([]string(nil), q.hints...)
	c.modifiers = make([]any, len(q.modifiers))
	for i, m := range q.modifiers {
		c.modifiers[i] = m
		if e, ok := m.(Expression); ok {
			c.modifiers[i] = prepareTree(d, e)
		}
	}
	if e, ok := q.epilog.(Expression); ok {
		c.epilog = prepareTree(d, e)
	}
	if q.with != nil {
		c.with = make([]*CommonTableExpression, len(q.with))
		for i, cte := range q.with {
			c.with[i] = prepareTree(d, cte).(*CommonTableExpression)
		}
	}
	return c
}

// cloneClause returns a copy of a clause expression, nil for nil.
func cloneClause(e *QueryExpression) *QueryExpression {
	if e == nil {
		return nil
	}
	return e.Clone().(*QueryExpression)
}

// writeWhere writes " WHERE " and the conditions, nothing when there are
// none.
func writeWhere(sql *strings.Builder, where *QueryExpression, b *ValueBinder) error {
	if where == nil {
		return nil
	}
	s, err := where.SQL(b)
	if err != nil {
		return err
	}
	if s != "" {
		sql.WriteString(" WHERE " + s)
	}
	return nil
}
