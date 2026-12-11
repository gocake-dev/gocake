package database

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
)

// ErrEmptySelect is returned when a SELECT has no fields.
var ErrEmptySelect = errors.New("a select query needs fields")

// ErrInvalidQuery is returned for a query the builder refuses to compile:
// a negative limit or offset, an offset without a limit, an unknown join
// type, a field or table that is neither a string nor an Expression, or a
// comment that would end its own comment. Conditions that cannot be
// compiled are ErrInvalidExpression.
var ErrInvalidQuery = errors.New("invalid query")

// SelectQuery builds a SELECT statement for one connection, CakePHP's
// Database\Query\SelectQuery on the expression tree: fields, tables,
// joins and conditions are strings (names, quoted when the query is
// compiled) or Expressions, and conditions take the forms of
// QueryExpression. A SelectQuery is itself an Expression, written in
// parentheses where it is a subquery (a FROM table, a field, a
// comparison's value) and combined with others by Union, Intersect and
// Except. All returns its rows converted through the select type map.
// A SelectQuery is not safe for concurrent use, including All, which caches
// rows and lazily creates type maps.
type SelectQuery struct {
	queryCommon
	selectResults
	distinct   bool
	distinctOn []queryPart
	fields     []queryPart
	from       []queryPart
	joins      []joinPart
	where      *QueryExpression
	group      []queryPart
	having     *QueryExpression
	windows    []namedWindow
	order      *OrderByExpression
	limit      any // nil, an int or an Expression
	offset     any // nil, an int or an Expression
	union      []setOperand
	except     []setOperand
	intersect  []setOperand
}

// setOperand is one query of a UNION, EXCEPT or INTERSECT: SQL text or an
// Expression (a SelectQuery), and whether the operation keeps duplicates
// (ALL).
type setOperand struct {
	all   bool
	query any
}

// namedWindow is one definition of the WINDOW clause: name AS (window).
type namedWindow struct {
	name   *IdentifierExpression
	window *WindowExpression
}

// number is a numeric field, written as it is and never quoted.
type number string

// queryPart is a field or a table: a string or an Expression, and its
// alias ("" for none).
type queryPart struct {
	alias string
	value any
}

// JoinType is the kind of a join: JoinInner, JoinLeft or JoinRight.
type JoinType string

// The join types, as CakePHP's SelectQuery::join takes them.
const (
	JoinInner JoinType = "INNER"
	JoinLeft  JoinType = "LEFT"
	JoinRight JoinType = "RIGHT"
)

type joinPart struct {
	kind       JoinType
	table      queryPart
	conditions *QueryExpression
}

// SelectQuery returns an empty SELECT for c, Connection::selectQuery.
func (c *Connection) SelectQuery() *SelectQuery {
	return &SelectQuery{queryCommon: queryCommon{conn: c}}
}

// Select adds fields to the SELECT clause, SelectQuery::select. A field
// is a column ("title"), a qualified column ("Articles.title"), "*", SQL
// such as "1 + 1", or an Expression (written in parentheses). Strings are
// quoted when they are names, so they must come from code, never from
// request input.
//
// A SelectFieldsFunc is called with q and the fields it returns are added
// in its place, SelectQuery::select's closure.
func (q *SelectQuery) Select(fields ...any) *SelectQuery {
	for _, f := range fields {
		if fn, ok := f.(SelectFieldsFunc); ok {
			if fn != nil {
				q.Select(fn(q)...)
			}
			continue
		}
		q.fields = append(q.fields, q.part("a field", "", f))
	}
	return q
}

// SelectFieldsFunc returns fields for Select from the query, CakePHP's
// closure given to select(). It may also call q.SelectAs for aliased
// fields.
type SelectFieldsFunc = func(q *SelectQuery) []any

// SelectQueryFunc builds part of a query from a new QueryExpression (with
// the query's type map, joined by AND) and the query: CakePHP's closure
// given to join, orderBy, orderByAsc and orderByDesc. Its result is used
// as the conditions or fields would be.
type SelectQueryFunc = func(expr *QueryExpression, q *SelectQuery) any

// callQueryFunc calls v when it is a SelectQueryFunc and returns its
// result, or returns v as it is.
func (q *SelectQuery) callQueryFunc(v any) any {
	if fn, ok := v.(SelectQueryFunc); ok && fn != nil {
		return fn(NewQueryExpression(nil, q.TypeMap(), "AND"), q)
	}
	return v
}

// SelectAs adds field to the SELECT clause under alias ("field AS
// alias"), CakePHP's select(['alias' => field]). A field already selected
// under the same alias is replaced in its place, as PHP's array_merge
// replaces a string key.
func (q *SelectQuery) SelectAs(alias string, field any) *SelectQuery {
	p := q.part("a field", alias, field)
	if alias != "" {
		for i := range q.fields {
			if q.fields[i].alias == alias {
				q.fields[i] = p
				return q
			}
		}
	}
	q.fields = append(q.fields, p)
	return q
}

// From adds tables to the FROM clause: a table name or an Expression
// (a subquery, written in parentheses).
func (q *SelectQuery) From(tables ...any) *SelectQuery {
	for _, t := range tables {
		q.from = append(q.from, q.part("a table", "", t))
	}
	return q
}

// FromAs adds table to the FROM clause under alias ("table alias"),
// CakePHP's from(['alias' => table]).
func (q *SelectQuery) FromAs(alias string, table any) *SelectQuery {
	q.from = append(q.from, q.part("a table", alias, table))
	return q
}

// Distinct makes the query return each distinct row once (SELECT
// DISTINCT), or not, SelectQuery::distinct without fields. It replaces
// the fields of DistinctOn.
func (q *SelectQuery) Distinct(on bool) *SelectQuery {
	q.distinct = on
	q.distinctOn = nil
	return q
}

// DistinctOn makes the query return one row for each distinct value of
// fields, SelectQuery::distinct with fields: PostgreSQL writes DISTINCT ON
// (fields); SQLite and MySQL have no DISTINCT ON, so there the fields
// replace the GROUP BY clause, as CakePHP's Driver::_transformDistinct
// does. Fields are names (quoted) or Expressions, added to those of
// earlier calls; Reset(ClauseDistinct) removes them.
//
//	q.Select("author_id").DistinctOn("author_id").From("articles")
func (q *SelectQuery) DistinctOn(fields ...any) *SelectQuery {
	q.distinct = false
	for _, f := range fields {
		q.distinctOn = append(q.distinctOn, q.part("a DISTINCT ON field", "", f))
	}
	return q
}

// Modifier adds words written after SELECT and before the fields, such as
// MySQL's SQL_NO_CACHE or DISTINCTROW, Query::modifier. Each is a string,
// written as it is, or an Expression, written without parentheses; they
// must come from code, never from request input.
func (q *SelectQuery) Modifier(modifiers ...any) *SelectQuery {
	q.addModifiers(modifiers)
	return q
}

// OptimizerHint adds optimizer hints, written as a "/*+ hints */" comment
// after SELECT on MySQL and PostgreSQL (pg_hint_plan) and left out on
// SQLite, which has none, Query::optimizerHint. A hint containing "*/"
// is refused when the query is compiled, so it cannot end its comment.
//
//	q.Select("*").From("articles").OptimizerHint("MAX_EXECUTION_TIME(1000)")
func (q *SelectQuery) OptimizerHint(hints ...string) *SelectQuery {
	q.hints = append(q.hints, hints...)
	return q
}

// Epilog sets SQL written at the end of the statement, such as "FOR
// UPDATE", Query::epilog: a string written as it is or an Expression; nil
// removes it. It must come from code, never from request input.
func (q *SelectQuery) Epilog(expression any) *SelectQuery {
	q.setEpilog(expression)
	return q
}

// GroupBy adds fields to the GROUP BY clause, SelectQuery::groupBy: names
// (quoted) or Expressions (written in parentheses), after those of earlier
// calls. CakePHP's $overwrite is Reset(ClauseGroup).
//
//	q.SelectAs("total", "COUNT(author_id)").Select("author_id").From("articles").GroupBy("author_id")
func (q *SelectQuery) GroupBy(fields ...any) *SelectQuery {
	for _, f := range fields {
		q.group = append(q.group, q.part("a GROUP BY field", "", f))
	}
	return q
}

// Having adds conditions to the HAVING clause, joined by AND to each other
// and to earlier calls, SelectQuery::having and ::andHaving. They take the
// forms Where takes. PostgreSQL does not accept a select alias in HAVING,
// so there an alias of a function field is replaced by the function
// (PostgresCompiler::_buildHavingPart). CakePHP's $overwrite is
// Reset(ClauseHaving).
func (q *SelectQuery) Having(conditions any, types ...map[string]string) *SelectQuery {
	if q.having == nil {
		q.having = NewQueryExpression(nil, q.TypeMap(), "AND")
	}
	conjugate(q.having, conditions, types)
	return q
}

// conjugate adds conditions to a clause's expression, Query::_conjugate:
// a ConditionsFunc builds on a new expression, and empty conditions (nil,
// "", an empty list or map) add nothing.
func conjugate(clause *QueryExpression, conditions any, types []map[string]string) {
	if emptyConditions(conditions) {
		return
	}
	if fn, ok := conditions.(ConditionsFunc); ok {
		conditions = fn(NewQueryExpression(nil, clause.TypeMap(), "AND"), clause)
	}
	clause.Add(conditions, mergeTypes(types))
}

// emptyConditions reports whether conditions is nil, "" or an empty slice
// or map, which PHP's _conjugate skips as falsy ("0", also falsy in PHP,
// stays SQL text here).
func emptyConditions(conditions any) bool {
	if conditions == nil || conditions == "" {
		return true
	}
	if _, ok := conditions.(Expression); ok {
		return false
	}
	r := reflect.ValueOf(conditions)
	switch r.Kind() {
	case reflect.Slice, reflect.Map:
		return r.Len() == 0
	case reflect.Func:
		return r.IsNil()
	}
	return false
}

// Comment sets the comment written before the statement ("/* text */
// SELECT ..."), Query::comment; "" removes it. Text containing "*/" is
// refused when the query is compiled, so a comment cannot end early and
// carry SQL (CakePHP writes it as it is).
func (q *SelectQuery) Comment(text string) *SelectQuery {
	q.comment = text
	return q
}

// Join adds "<kind> JOIN table alias ON conditions" to the FROM clause,
// Query::join. The table is a name or an Expression (a subquery); the
// conditions take any form QueryExpression takes (nil for none, which is
// written ON 1 = 1), with types for their fields, or a SelectQueryFunc,
// whose result becomes the conditions. A column compared with another
// column is an IdentifierExpression value:
//
//	q.Join(database.JoinInner, "comments", "Comments",
//		map[string]any{"Comments.article_id": database.NewIdentifierExpression("Articles.id")})
//
// Joins are written in the order they were added; a join with an alias
// already joined replaces that join in its place (Query::join merges its
// joins by alias), so a later call can change an association's join from
// LEFT to INNER. An unknown kind makes SQL return ErrInvalidQuery.
func (q *SelectQuery) Join(kind JoinType, table any, alias string, conditions any, types ...map[string]string) *SelectQuery {
	on := NewQueryExpression(nil, q.TypeMap(), "AND")
	if conditions = q.callQueryFunc(conditions); !emptyConditions(conditions) {
		on.Add(conditions, mergeTypes(types))
	}
	j := joinPart{kind: kind, table: q.part("a joined table", alias, table), conditions: on}
	if alias != "" {
		for i := range q.joins {
			if q.joins[i].table.alias == alias {
				q.joins[i] = j
				return q
			}
		}
	}
	q.joins = append(q.joins, j)
	return q
}

// RemoveJoin removes the join with the given alias, keeping the others in
// their order, SelectQuery::removeJoin. An alias nothing is joined as
// changes nothing.
func (q *SelectQuery) RemoveJoin(alias string) *SelectQuery {
	q.joins = slices.DeleteFunc(q.joins, func(j joinPart) bool { return j.table.alias == alias })
	return q
}

// mergeTypes merges optional type maps into one (nil for none).
func mergeTypes(types []map[string]string) map[string]string {
	if len(types) == 0 {
		return nil
	}
	out := map[string]string{}
	for _, m := range types {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

// Where adds conditions to the WHERE clause, joined by AND to each other
// and to earlier calls, Query::where. The conditions take any form
// QueryExpression takes: a map of "field operator" keys to values
// ("Users.email", "id >", "id IN", "deleted IS"), nested "AND", "OR" and
// "NOT" groups, a list, SQL text, an Expression or a ConditionsFunc;
// types give the types of fields, which convert their values:
//
//	q.Where(map[string]any{"OR": map[string]any{"Users.email": e, "Users.username": e}})
//
// Field names are quoted, not bound, so they must come from code, never
// from request input. Conditions that cannot be compiled make SQL and
// Execute return ErrInvalidExpression.
func (q *SelectQuery) Where(conditions any, types ...map[string]string) *SelectQuery {
	if q.where == nil {
		q.where = NewQueryExpression(nil, q.TypeMap(), "AND")
	}
	conjugate(q.where, conditions, types)
	return q
}

// WhereNull adds "(field) IS NULL" for each field to the WHERE clause,
// Query::whereNull. A field is a name (an identifier) or an Expression.
func (q *SelectQuery) WhereNull(fields ...any) *SelectQuery {
	e := NewQueryExpression(nil, q.TypeMap(), "AND")
	for _, f := range fields {
		e.IsNull(f)
	}
	return q.Where(e)
}

// WhereNotNull adds "(field) IS NOT NULL" for each field to the WHERE
// clause, Query::whereNotNull.
func (q *SelectQuery) WhereNotNull(fields ...any) *SelectQuery {
	e := NewQueryExpression(nil, q.TypeMap(), "AND")
	for _, f := range fields {
		e.IsNotNull(f)
	}
	return q.Where(e)
}

// InListOptions are the options of WhereInList, WhereNotInList and
// WhereNotInListOrNull: the types of fields (as Where's types), and
// whether an empty list is allowed. Without AllowEmpty an empty list is
// ErrInvalidExpression when the query is compiled, since "IN ()" is not SQL.
type InListOptions struct {
	Types      map[string]string
	AllowEmpty bool
}

// listIsEmpty reports whether values, which must be a slice, has no items;
// a value that is not a slice fails the query.
func (q *SelectQuery) listIsEmpty(what string, values any) (empty, ok bool) {
	r := reflect.ValueOf(values)
	if r.Kind() != reflect.Slice || r.Type().Elem().Kind() == reflect.Uint8 {
		q.fail(fmt.Errorf("%w: %s takes a slice of values, got %T", ErrInvalidQuery, what, values))
		return false, false
	}
	return r.Len() == 0, true
}

func inListOptions(opts []InListOptions) InListOptions {
	var o InListOptions
	for _, opt := range opts {
		o.AllowEmpty = o.AllowEmpty || opt.AllowEmpty
		o.Types = mergeTypes([]map[string]string{o.Types, opt.Types})
	}
	return o
}

// WhereInList adds "field IN (values)" to the WHERE clause,
// Query::whereInList; values is a slice. With AllowEmpty an empty list
// adds "1=0", a condition no row meets.
func (q *SelectQuery) WhereInList(field string, values any, opts ...InListOptions) *SelectQuery {
	o := inListOptions(opts)
	empty, ok := q.listIsEmpty("WhereInList", values)
	if !ok {
		return q
	}
	if o.AllowEmpty && empty {
		return q.Where("1=0")
	}
	return q.Where(map[string]any{field + " IN": values}, o.Types)
}

// WhereNotInList adds "field NOT IN (values)" to the WHERE clause,
// Query::whereNotInList. With AllowEmpty an empty list adds
// "(field) IS NOT NULL" instead.
func (q *SelectQuery) WhereNotInList(field string, values any, opts ...InListOptions) *SelectQuery {
	o := inListOptions(opts)
	empty, ok := q.listIsEmpty("WhereNotInList", values)
	if !ok {
		return q
	}
	if o.AllowEmpty && empty {
		return q.Where(map[string]any{field + " IS NOT": nil})
	}
	return q.Where(map[string]any{field + " NOT IN": values}, o.Types)
}

// WhereNotInListOrNull adds "(field NOT IN (values) OR (field) IS NULL)"
// to the WHERE clause, Query::whereNotInListOrNull, so rows where the
// field is NULL are kept. With AllowEmpty an empty list adds
// "(field) IS NOT NULL", as CakePHP.
func (q *SelectQuery) WhereNotInListOrNull(field string, values any, opts ...InListOptions) *SelectQuery {
	o := inListOptions(opts)
	empty, ok := q.listIsEmpty("WhereNotInListOrNull", values)
	if !ok {
		return q
	}
	if o.AllowEmpty && empty {
		return q.Where(map[string]any{field + " IS NOT": nil})
	}
	// A list keeps PHP's order (NOT IN first); a map would sort the keys.
	return q.Where(map[string]any{"OR": []any{
		map[string]any{field + " NOT IN": values},
		map[string]any{field + " IS": nil},
	}}, o.Types)
}

// Func returns the builder of SQL functions, Query::func.
func (q *SelectQuery) Func() FunctionsBuilder { return FunctionsBuilder{} }

// WindowQueryFunc builds a named window for SelectQuery.Window from a new
// WindowExpression and the query, as CakePHP's closure passed to window().
type WindowQueryFunc = func(window *WindowExpression, q *SelectQuery) *WindowExpression

// Window adds a named window to the WINDOW clause, "name AS (window)",
// SelectQuery::window. window is a *WindowExpression or a
// WindowQueryFunc; a func that returns nil makes SQL return
// ErrInvalidQuery. Aggregates refer to the window by its name
// (AggregateExpression.Over), and a window may refine an earlier one
// (NewWindowExpression("w1").OrderBy("id")). The name is quoted and must
// be a plain word. CakePHP's $overwrite is Reset(ClauseWindow).
//
//	q.Select(map[string]any{"n": q.Func().Count("*").Over("w")}).
//		Window("w", database.NewWindowExpression("").Partition("article_id"))
func (q *SelectQuery) Window(name string, window any) *SelectQuery {
	if err := ensurePlainWord("name", name); err != nil {
		q.fail(err)
		return q
	}
	var w *WindowExpression
	switch v := window.(type) {
	case *WindowExpression:
		w = v
	case WindowQueryFunc:
		w = v(NewWindowExpression(""), q)
	default:
		q.fail(fmt.Errorf("%w: a window must be a *WindowExpression or a WindowQueryFunc, got %T", ErrInvalidQuery, window))
		return q
	}
	if w == nil {
		q.fail(fmt.Errorf("%w: you must return a `WindowExpression` from a func passed to Window", ErrInvalidQuery))
		return q
	}
	q.windows = append(q.windows, namedWindow{name: NewIdentifierExpression(name), window: w})
	return q
}

// CTEFunc builds a common table expression for With from a new
// CommonTableExpression and a new SelectQuery on the same connection, as
// CakePHP's closure passed to with().
type CTEFunc = func(cte *CommonTableExpression, q *SelectQuery) *CommonTableExpression

// With adds common table expressions to the WITH clause written before
// the statement, Query::with. Each is a *CommonTableExpression or a
// CTEFunc; a func that returns nil makes SQL return ErrInvalidQuery. The
// clause is WITH RECURSIVE when any of them is recursive. CakePHP's
// $overwrite is Reset(ClauseWith).
//
//	q.With(database.NewCommonTableExpression("recent", c.SelectQuery().Select("id").From("articles"))).
//		Select("id").From("recent")
func (q *SelectQuery) With(ctes ...any) *SelectQuery {
	q.addWith(ctes)
	return q
}

// Union combines the rows of q with those of query, without duplicates,
// SelectQuery::union: query is a SelectQuery (any Expression) or SQL text,
// written as it is. Each call adds a query; Reset(ClauseUnion) removes
// them. On MySQL and PostgreSQL each query is written in parentheses, so
// each may have its own ORDER BY and LIMIT; SQLite does not accept them
// there, and an ORDER BY of the last query orders the whole result.
//
//	q.Select("id", "comment").From("comments").
//		Union(c.SelectQuery().Select("id", "title").From("articles"))
func (q *SelectQuery) Union(query any) *SelectQuery {
	q.union = q.setOperand(q.union, "UNION", false, query)
	return q
}

// UnionAll is Union keeping every row of each query, duplicates
// included, SelectQuery::unionAll.
func (q *SelectQuery) UnionAll(query any) *SelectQuery {
	q.union = q.setOperand(q.union, "UNION", true, query)
	return q
}

// Intersect keeps the rows of q that query also finds, without
// duplicates, SelectQuery::intersect; query takes the forms Union takes.
// Reset(ClauseIntersect) removes the queries.
func (q *SelectQuery) Intersect(query any) *SelectQuery {
	q.intersect = q.setOperand(q.intersect, "INTERSECT", false, query)
	return q
}

// IntersectAll is Intersect keeping duplicates, SelectQuery::intersectAll.
// SQLite has no INTERSECT ALL, and refuses the statement.
func (q *SelectQuery) IntersectAll(query any) *SelectQuery {
	q.intersect = q.setOperand(q.intersect, "INTERSECT", true, query)
	return q
}

// Except keeps the rows of q that query does not find, without
// duplicates, SelectQuery::except; query takes the forms Union takes.
// Reset(ClauseExcept) removes the queries.
func (q *SelectQuery) Except(query any) *SelectQuery {
	q.except = q.setOperand(q.except, "EXCEPT", false, query)
	return q
}

// ExceptAll is Except keeping duplicates, SelectQuery::exceptAll. SQLite
// has no EXCEPT ALL, and refuses the statement.
func (q *SelectQuery) ExceptAll(query any) *SelectQuery {
	q.except = q.setOperand(q.except, "EXCEPT", true, query)
	return q
}

// setOperand appends query to a set operation's list, refusing anything
// but SQL text or an Expression.
func (q *SelectQuery) setOperand(list []setOperand, operation string, all bool, query any) []setOperand {
	switch query.(type) {
	case string, Expression:
		return append(list, setOperand{all: all, query: query})
	default:
		q.fail(fmt.Errorf("%w: a query to %s must be a string or an Expression, got %T", ErrInvalidQuery, operation, query))
		return list
	}
}

// Clause names a part of a query for Reset.
type Clause string

// The clauses Reset clears.
const (
	ClauseComment       Clause = "comment"
	ClauseWith          Clause = "with"
	ClauseOptimizerHint Clause = "optimizerHint"
	ClauseModifier      Clause = "modifier"
	ClauseSelect        Clause = "select"
	ClauseDistinct      Clause = "distinct"
	ClauseUpdate        Clause = "update"
	ClauseSet           Clause = "set"
	ClauseInsert        Clause = "insert"
	ClauseValues        Clause = "values"
	ClauseFrom          Clause = "from"
	ClauseJoin          Clause = "join"
	ClauseWhere         Clause = "where"
	ClauseGroup         Clause = "group"
	ClauseHaving        Clause = "having"
	ClauseWindow        Clause = "window"
	ClauseOrder         Clause = "order"
	ClauseLimit         Clause = "limit"
	ClauseOffset        Clause = "offset"
	ClauseUnion         Clause = "union"
	ClauseExcept        Clause = "except"
	ClauseIntersect     Clause = "intersect"
	ClauseEpilog        Clause = "epilog"
)

// Reset empties the given clauses, so that the next call sets them
// afresh: CakePHP's $overwrite argument (select($fields, true)) as one
// method. An unknown clause makes SQL return ErrInvalidQuery.
//
//	q.Reset(database.ClauseSelect, database.ClauseOrder).Select("name").OrderBy("name")
func (q *SelectQuery) Reset(clauses ...Clause) *SelectQuery {
	for _, c := range clauses {
		if q.reset(c) {
			continue
		}
		switch c {
		case ClauseSelect:
			q.fields = nil
		case ClauseDistinct:
			q.distinct = false
			q.distinctOn = nil
		case ClauseFrom:
			q.from = nil
		case ClauseJoin:
			q.joins = nil
		case ClauseWhere:
			q.where = nil
		case ClauseGroup:
			q.group = nil
		case ClauseHaving:
			q.having = nil
		case ClauseWindow:
			q.windows = nil
		case ClauseOrder:
			q.order = nil
		case ClauseLimit:
			q.limit = nil
		case ClauseOffset:
			q.offset = nil
		case ClauseUnion:
			q.union = nil
		case ClauseExcept:
			q.except = nil
		case ClauseIntersect:
			q.intersect = nil
		default:
			q.fail(fmt.Errorf("%w: unknown clause %q", ErrInvalidQuery, c))
		}
	}
	return q
}

// OrderBy adds fields to the ORDER BY clause in the forms
// OrderByExpression takes, Query::orderBy, or a SelectQueryFunc returning
// them. Empty fields (nil, "", an empty list or map) add nothing.
// CakePHP's $overwrite is Reset(ClauseOrder).
func (q *SelectQuery) OrderBy(fields any) *SelectQuery {
	if fields = q.callQueryFunc(fields); emptyConditions(fields) {
		return q
	}
	if q.order == nil {
		q.order = NewOrderByExpression(nil)
	}
	q.order.Add(fields)
	return q
}

// OrderByAsc adds "field ASC" to the ORDER BY clause, after the fields
// ordered by so far, Query::orderByAsc. The field is a name (quoted), an
// Expression or a SelectQueryFunc returning one, so it must come from code
// (or be checked against a list of known columns, as the paginator does),
// never be request input as it stands. An empty field adds nothing.
func (q *SelectQuery) OrderByAsc(field any) *SelectQuery {
	return q.orderByDirection(field, "ASC")
}

// OrderByDesc adds "field DESC" to the ORDER BY clause,
// Query::orderByDesc.
func (q *SelectQuery) OrderByDesc(field any) *SelectQuery {
	return q.orderByDirection(field, "DESC")
}

func (q *SelectQuery) orderByDirection(field any, direction string) *SelectQuery {
	if field = q.callQueryFunc(field); emptyConditions(field) {
		return q
	}
	return q.OrderBy(NewOrderClauseExpression(field, direction))
}

// Limit sets the most rows the query returns, Query::limit: an int, an
// Expression (written as its SQL, so "LIMIT ?" can take a bound value or a
// subquery) or nil, which removes the LIMIT clause. A query without a
// call to Limit has no LIMIT clause; Limit(0) writes LIMIT 0 and finds no
// rows. A negative limit, or a value of another kind, is refused when the
// SQL is built.
func (q *SelectQuery) Limit(n any) *SelectQuery {
	q.limit = boundValue("limit", n, q.fail)
	return q
}

// Offset sets how many rows to skip, Query::offset: an int, an
// Expression or nil (no OFFSET). It needs a Limit to take effect on every
// dialect, so a query with an offset and no limit is refused, as is a
// negative offset. Offset(0) writes no OFFSET clause.
func (q *SelectQuery) Offset(n any) *SelectQuery {
	q.offset = boundValue("offset", n, q.fail)
	return q
}

// boundValue checks a LIMIT or OFFSET value: nil, an int or an
// Expression. Anything else fails the query and leaves the clause unset.
func boundValue(clause string, v any, fail func(error)) any {
	switch v.(type) {
	case nil, int, Expression:
		return v
	}
	fail(fmt.Errorf("%w: a %s must be an int or an Expression, got %T", ErrInvalidQuery, clause, v))
	return nil
}

// DefaultPageLimit is the limit Page sets on a query that has none.
const DefaultPageLimit = 25

// Page sets the offset for page num (from 1) of the query's limit,
// SelectQuery::page: an optional limit replaces the query's, and a query
// without a limit gets DefaultPageLimit. A page below 1 makes SQL return
// ErrInvalidQuery. An offset beyond the largest int is the largest int.
//
//	q.Select("id").From("comments").Page(3, 10) // LIMIT 10 OFFSET 20
func (q *SelectQuery) Page(num int, limit ...int) *SelectQuery {
	if num < 1 {
		q.fail(fmt.Errorf("%w: pages must start at 1", ErrInvalidQuery))
		return q
	}
	if len(limit) > 1 {
		q.fail(fmt.Errorf("%w: Page takes one limit, got %d", ErrInvalidQuery, len(limit)))
		return q
	}
	if len(limit) == 1 {
		q.Limit(limit[0])
	}
	if q.limit == nil {
		q.Limit(DefaultPageLimit)
	}
	n, ok := q.limit.(int)
	if !ok {
		q.fail(fmt.Errorf("%w: Page needs an int limit, not an Expression", ErrInvalidQuery))
		return q
	}
	if n > 0 && num-1 > math.MaxInt/n {
		q.offset = math.MaxInt
	} else {
		q.offset = (num - 1) * n
	}
	return q
}

// SQL implements Expression: the statement with CakePHP's named
// placeholders (":c0"), its values bound to b, Query::sql. Names are
// quoted and the expressions translated for the connection's driver on a
// copy, so q is not changed.
func (q *SelectQuery) SQL(b *ValueBinder) (string, error) {
	if err := expressionCycle(q); err != nil {
		return "", err
	}
	if q.err != nil {
		return "", q.err
	}
	if b == nil {
		b = q.ownBinder()
	}
	if !q.prepared {
		q = q.prepare(q.roleDriver())
	}
	sql, err := compileSelect(q, b)
	if err != nil {
		return "", err
	}
	q.propagateBindings(sql, b)
	return sql, nil
}

// prepare returns a copy of q with its names quoted and its expressions
// translated for d, the driver's transformQuery. A subquery met on the
// way is prepared by the same pass, which reaches its expressions too.
func (q *SelectQuery) prepare(d Driver) *SelectQuery {
	return prepareTree(d, q).(*SelectQuery)
}

// quoteParts quotes the names and aliases of the fields, tables, joins,
// DISTINCT ON and GROUP BY fields, turns DISTINCT ON into GROUP BY for a
// driver without it, and marks q prepared.
func (q *SelectQuery) quoteParts(d Driver) {
	q.prepared = true
	quote := func(p *queryPart) {
		if p.alias != "" {
			p.alias = d.QuoteIdentifier(p.alias)
		}
		if s, ok := p.value.(string); ok {
			p.value = d.QuoteIdentifier(s)
		}
	}
	for i := range q.fields {
		quote(&q.fields[i])
	}
	for i := range q.from {
		quote(&q.from[i])
	}
	for i := range q.joins {
		quote(&q.joins[i].table)
	}
	for i := range q.distinctOn {
		quote(&q.distinctOn[i])
	}
	for i := range q.group {
		quote(&q.group[i])
	}
	if len(q.distinctOn) > 0 && !d.supportsDistinctOn() {
		// Driver::_transformDistinct: the fields replace the GROUP BY.
		q.group, q.distinctOn = q.distinctOn, nil
	}
}

// Traverse implements Expression: it visits the Expressions of the
// common table expressions, modifiers, DISTINCT ON fields, fields, tables,
// joins, conditions, GROUP BY, HAVING, windows, order, limit, offset, the queries of
// UNION, EXCEPT and INTERSECT and the epilog, each followed by what it
// contains.
func (q *SelectQuery) Traverse(visit func(Expression)) {
	if expressionCycle(q) != nil {
		return
	}
	walk := func(v any) {
		if e, ok := v.(Expression); ok {
			visit(e)
			e.Traverse(visit)
		}
	}
	for _, c := range q.with {
		walk(c)
	}
	for _, m := range q.modifiers {
		walk(m)
	}
	for _, f := range q.distinctOn {
		walk(f.value)
	}
	for _, f := range q.fields {
		walk(f.value)
	}
	for _, t := range q.from {
		walk(t.value)
	}
	for _, j := range q.joins {
		walk(j.table.value)
		walk(j.conditions)
	}
	if q.where != nil {
		walk(q.where)
	}
	for _, g := range q.group {
		walk(g.value)
	}
	if q.having != nil {
		walk(q.having)
	}
	for _, w := range q.windows {
		walk(w.name)
		walk(w.window)
	}
	if q.order != nil {
		walk(q.order)
	}
	walk(q.limit)
	walk(q.offset)
	for _, list := range [][]setOperand{q.union, q.except, q.intersect} {
		for _, o := range list {
			walk(o.query)
		}
	}
	walk(q.epilog)
}

// Clone implements Expression: a copy whose parts and expressions are
// copies, Query::__clone.
func (q *SelectQuery) Clone() Expression { return q.cloneQuery() }

func (q *SelectQuery) cloneQuery() *SelectQuery {
	if err := expressionCycle(q); err != nil {
		return &SelectQuery{queryCommon: queryCommon{conn: q.conn, err: err}}
	}
	c := *q
	c.queryCommon = q.cloneCommon()
	c.cached = nil
	c.decorators = slices.Clone(q.decorators)
	if q.selectTypeMap != nil {
		c.selectTypeMap = q.selectTypeMap.Clone()
	}
	cloneParts := func(parts []queryPart) []queryPart {
		out := make([]queryPart, len(parts))
		for i, p := range parts {
			out[i] = queryPart{alias: p.alias, value: cloneOperand(p.value)}
		}
		return out
	}
	c.fields = cloneParts(q.fields)
	c.from = cloneParts(q.from)
	c.distinctOn = cloneParts(q.distinctOn)
	c.group = cloneParts(q.group)
	cloneSet := func(list []setOperand) []setOperand {
		if list == nil {
			return nil
		}
		out := make([]setOperand, len(list))
		for i, o := range list {
			out[i] = setOperand{all: o.all, query: cloneOperand(o.query)}
		}
		return out
	}
	c.union, c.except, c.intersect = cloneSet(q.union), cloneSet(q.except), cloneSet(q.intersect)
	if q.having != nil {
		c.having = q.having.Clone().(*QueryExpression)
	}
	c.joins = make([]joinPart, len(q.joins))
	for i, j := range q.joins {
		c.joins[i] = joinPart{
			kind:       j.kind,
			table:      queryPart{alias: j.table.alias, value: cloneOperand(j.table.value)},
			conditions: j.conditions.Clone().(*QueryExpression),
		}
	}
	if q.where != nil {
		c.where = q.where.Clone().(*QueryExpression)
	}
	if q.windows != nil {
		c.windows = make([]namedWindow, len(q.windows))
		for i, w := range q.windows {
			c.windows[i] = namedWindow{
				name:   w.name.Clone().(*IdentifierExpression),
				window: w.window.cloneWindow(),
			}
		}
	}
	if q.order != nil {
		c.order = q.order.Clone().(*OrderByExpression)
	}
	c.limit = cloneOperand(q.limit)
	c.offset = cloneOperand(q.offset)
	return &c
}

// Statement returns the statement as the connection runs it: "?"
// placeholders, and the values bound to them, converted through their
// types.
func (q *SelectQuery) Statement() (string, []any, error) {
	b := q.ownBinder()
	query, err := q.SQL(b)
	if err != nil {
		return "", nil, err
	}
	return b.positional(query, q.roleDriver(), q.typeBuilderOrDefault())
}

// countQuery is the query that counts the rows q finds, ignoring its
// ORDER BY, LIMIT and OFFSET, as the ORM's SelectQuery::count does:
// "SELECT COUNT(*) AS count" over q's tables, joins and conditions, or
// over the whole query as a subquery ("count_source") when it is DISTINCT,
// grouped, has HAVING conditions or combines queries (UNION, EXCEPT,
// INTERSECT), since then the count depends on the selected fields, and
// when a selected field is an Expression (it may aggregate the rows:
// SELECT MAX(id) finds one row) or the ORDER BY holds an Expression that
// binds values.
func (q *SelectQuery) countQuery() *SelectQuery {
	complex := q.distinct || len(q.distinctOn) > 0 || len(q.group) > 0 || (q.having != nil && q.having.Count() > 0) ||
		len(q.union) > 0 || len(q.except) > 0 || len(q.intersect) > 0 || q.orderBindsValues()
	for _, f := range q.fields {
		if _, ok := f.value.(Expression); ok {
			complex = true
		}
	}
	c := q.cloneQuery()
	c.order, c.limit, c.offset = nil, nil, nil
	if complex {
		return q.conn.SelectQuery().SetConnectionRole(q.ConnectionRole()).SelectAs("count", "COUNT(*)").FromAs("count_source", c)
	}
	c.fields = nil
	return c.SelectAs("count", "COUNT(*)")
}

// orderBindsValues reports whether q's ORDER BY holds an Expression that
// binds values, the case CakePHP's _performCount checks with
// hasNestedExpression once the query has a value binder.
func (q *SelectQuery) orderBindsValues() bool {
	if q.order == nil || !q.order.HasNestedExpression() {
		return false
	}
	var b ValueBinder
	if _, err := q.order.SQL(&b); err != nil {
		return false
	}
	return len(b.Bindings()) > 0
}

// CountStatement returns the statement Count runs and its values.
func (q *SelectQuery) CountStatement() (string, []any, error) {
	return q.countQuery().Statement()
}

// Count runs CountStatement and returns the number of rows the query
// finds.
func (q *SelectQuery) Count(ctx context.Context) (int64, error) {
	query, args, err := q.CountStatement()
	if err != nil {
		return 0, err
	}
	rows, err := q.conn.roleQuery(ctx, q.ConnectionRole(), query, args...)
	if err != nil {
		return 0, err
	}
	defer func() { _ = rows.Close() }()
	var n int64
	if rows.Next() {
		if err := rows.Scan(&n); err != nil {
			return 0, newQueryError(q.roleDriver(), query, args, fmt.Errorf("database: reading the count: %w", err))
		}
	}
	if err := rows.Err(); err != nil {
		return 0, newQueryError(q.roleDriver(), query, args, err)
	}
	return n, rows.Close()
}

// Execute runs the query and returns its result as a Statement, which
// converts rows through the select type map (unless results casting is
// disabled) and the result decorators, SelectQuery::execute. The caller
// closes it, or reads it to the end. Unlike All, nothing is kept: each
// call runs the query (CakePHP's unbuffered results).
func (q *SelectQuery) Execute(ctx context.Context) (*Statement, error) {
	query, args, err := q.Statement()
	if err != nil {
		return nil, err
	}
	return q.execute(ctx, query, args, q.SelectTypeMap().ToMap())
}

// execute runs the compiled statement and wraps its rows.
func (q *SelectQuery) execute(ctx context.Context, query string, args []any, selectTypes map[string]string) (*Statement, error) {
	run := q.conn.rerun(q.ConnectionRole(), query)
	rows, err := run(ctx, args)
	if err != nil {
		return nil, err
	}
	q.markRan(query, args)
	return newStatement(rows, run, query, args, selectTypes, !q.castDisabled, q.roleDriver(), slices.Clone(q.decorators))
}

// SetConnectionRole sets the connection role the query runs with
// (SelectQuery::setConnectionRole): RoleRead sends it to the read role's
// pool, outside a transaction or session of the connection, which keep
// the write role's. Any other role is an error of the query.
func (q *SelectQuery) SetConnectionRole(role Role) *SelectQuery {
	if role != RoleRead && role != RoleWrite {
		q.fail(fmt.Errorf("%w: unknown connection role %q", ErrInvalidConfig, role))
		return q
	}
	q.role = role
	return q
}

// UseReadRole runs the query with the read role
// (SelectQuery::useReadRole).
func (q *SelectQuery) UseReadRole() *SelectQuery { return q.SetConnectionRole(RoleRead) }

// UseWriteRole runs the query with the write role
// (SelectQuery::useWriteRole).
func (q *SelectQuery) UseWriteRole() *SelectQuery { return q.SetConnectionRole(RoleWrite) }

// checkComment refuses a comment or optimizer hint that would end its own
// comment.
func checkComment(what, comment string) error {
	if strings.Contains(comment, "*/") || strings.Contains(comment, "/*") {
		return fmt.Errorf("%w: %s must not contain */", ErrInvalidQuery, what)
	}
	return nil
}
