package database

import (
	"fmt"
	"sort"
	"strings"
)

// AggregateExpression is a call of an aggregate or window function,
// CakePHP's AggregateExpression: a FunctionExpression that can carry a
// FILTER (WHERE ...) clause and a window (OVER ...). The window methods
// (Over, Partition, OrderBy, Range, Rows, Groups, Frame, Exclude*) create
// the window on first use and pass the call on to it.
type AggregateExpression struct {
	FunctionExpression
	filter *QueryExpression
	window *WindowExpression
}

// NewAggregateExpression returns name(params...), as NewFunctionExpression
// takes them.
func NewAggregateExpression(name string, params []any, types []string, returnType string) *AggregateExpression {
	return &AggregateExpression{FunctionExpression: *NewFunctionExpression(name, params, types, returnType)}
}

// Filter adds conditions to the FILTER (WHERE ...) clause, in the array form
// QueryExpression.Add takes, and returns f. A ConditionsFunc is called with
// a new QueryExpression (and the filter as parent) and its result is added.
func (f *AggregateExpression) Filter(conditions any, types map[string]string) *AggregateExpression {
	if f.filter == nil {
		f.filter = NewQueryExpression(nil, nil, "")
	}
	if fn, ok := conditions.(ConditionsFunc); ok {
		conditions = fn(NewQueryExpression(nil, nil, ""), f.filter)
	}
	f.filter.Add(conditions, types)
	return f
}

// FilterExpression returns the FILTER conditions, nil when there are none.
func (f *AggregateExpression) FilterExpression() *QueryExpression { return f.filter }

// Window returns the window, nil when there is none.
func (f *AggregateExpression) Window() *WindowExpression { return f.window }

// getWindow returns the window, creating an empty one.
func (f *AggregateExpression) getWindow() *WindowExpression {
	if f.window == nil {
		f.window = NewWindowExpression("")
	}
	return f.window
}

// windowed keeps the window's error on f and returns f.
func (f *AggregateExpression) windowed() *AggregateExpression {
	f.fail(f.window.Err())
	return f
}

// Over adds an empty window, OVER (), or names it ("" keeps the name), and
// returns f.
func (f *AggregateExpression) Over(name string) *AggregateExpression {
	w := f.getWindow()
	if name != "" {
		w.Name(name)
	}
	return f.windowed()
}

// Partition adds partitions to the window, as WindowExpression.Partition
// takes them, and returns f.
func (f *AggregateExpression) Partition(partitions any) *AggregateExpression {
	f.getWindow().Partition(partitions)
	return f.windowed()
}

// OrderBy adds order fields to the window, as WindowExpression.OrderBy
// takes them, and returns f.
func (f *AggregateExpression) OrderBy(fields any) *AggregateExpression {
	f.getWindow().OrderBy(fields)
	return f.windowed()
}

// Range sets the window frame as WindowExpression.Range and returns f.
func (f *AggregateExpression) Range(start, end any) *AggregateExpression {
	f.getWindow().Range(start, end)
	return f.windowed()
}

// Rows sets the window frame as WindowExpression.Rows and returns f.
func (f *AggregateExpression) Rows(start, end int) *AggregateExpression {
	f.getWindow().Rows(start, end)
	return f.windowed()
}

// Groups sets the window frame as WindowExpression.Groups and returns f.
func (f *AggregateExpression) Groups(start, end int) *AggregateExpression {
	f.getWindow().Groups(start, end)
	return f.windowed()
}

// Frame sets the window frame as WindowExpression.Frame and returns f.
func (f *AggregateExpression) Frame(typ string, startOffset any, startDirection string, endOffset any, endDirection string) *AggregateExpression {
	f.getWindow().Frame(typ, startOffset, startDirection, endOffset, endDirection)
	return f.windowed()
}

// ExcludeCurrent excludes the current row from the window frame and
// returns f.
func (f *AggregateExpression) ExcludeCurrent() *AggregateExpression {
	f.getWindow().ExcludeCurrent()
	return f
}

// ExcludeGroup excludes the current row and its peers from the window
// frame and returns f.
func (f *AggregateExpression) ExcludeGroup() *AggregateExpression {
	f.getWindow().ExcludeGroup()
	return f
}

// ExcludeTies excludes the peers of the current row from the window frame
// and returns f.
func (f *AggregateExpression) ExcludeTies() *AggregateExpression {
	f.getWindow().ExcludeTies()
	return f
}

// Count returns the count of the function plus one for a window.
func (f *AggregateExpression) Count() int {
	n := f.FunctionExpression.Count()
	if f.window != nil {
		n++
	}
	return n
}

// SQL writes the function call followed by its FILTER and OVER clauses.
func (f *AggregateExpression) SQL(b *ValueBinder) (string, error) {
	sql, err := f.FunctionExpression.SQL(b)
	if err != nil {
		return "", err
	}
	return f.appendClauses(sql, b)
}

// appendClauses writes the clauses an aggregate adds after the call.
func (f *AggregateExpression) appendClauses(sql string, b *ValueBinder) (string, error) {
	if f.filter != nil {
		where, err := f.filter.SQL(b)
		if err != nil {
			return "", err
		}
		sql += " FILTER (WHERE " + where + ")"
	}
	if f.window != nil {
		window, err := f.window.SQL(b)
		if err != nil {
			return "", err
		}
		if f.window.IsNamedOnly() {
			sql += " OVER " + window
		} else {
			sql += " OVER (" + window + ")"
		}
	}
	return sql, nil
}

// Traverse visits the arguments, then the filter and the window, each
// followed by its parts.
func (f *AggregateExpression) Traverse(visit func(Expression)) {
	f.FunctionExpression.Traverse(visit)
	if f.filter != nil {
		visit(f.filter)
		f.filter.Traverse(visit)
	}
	if f.window != nil {
		visit(f.window)
		f.window.Traverse(visit)
	}
}

// Clone returns a copy of f whose arguments, filter and window are copies.
func (f *AggregateExpression) Clone() Expression {
	return f.cloneAggregate()
}

func (f *AggregateExpression) cloneAggregate() *AggregateExpression {
	c := &AggregateExpression{FunctionExpression: *f.FunctionExpression.Clone().(*FunctionExpression)}
	if f.filter != nil {
		c.filter = f.filter.Clone().(*QueryExpression)
	}
	if f.window != nil {
		c.window = f.window.cloneWindow()
	}
	return c
}

// OrderByExpression is an ORDER BY clause, CakePHP's OrderByExpression.
// Fields are given as:
//
//   - a string, SQL written as is ("title DESC");
//   - an Expression, compiled;
//   - a []any or []string of such items, in order;
//   - a map[string]any of field to direction, "ASC" or "DESC" (any case)
//     or an Expression, added in sorted key order (Go maps have no order;
//     use a list of one-entry maps where the order matters).
//
// A map direction that is any other string is refused, as CakePHP does, and
// a map key must be a name or a function call without spaces (gocake
// checks what CakePHP writes as it is), so that a map cannot carry SQL. Errors are kept and returned by SQL.
type OrderByExpression struct {
	parts []any // string or Expression
	err   error
}

// NewOrderByExpression returns an ORDER BY clause over fields.
func NewOrderByExpression(fields any) *OrderByExpression {
	o := &OrderByExpression{}
	if fields != nil {
		o.Add(fields)
	}
	return o
}

// Err returns the first error found while building o.
func (o *OrderByExpression) Err() error { return o.err }

// Add appends fields in the forms NewOrderByExpression takes and returns o.
func (o *OrderByExpression) Add(fields any) *OrderByExpression {
	if err := o.add(fields); err != nil && o.err == nil {
		o.err = err
	}
	return o
}

func (o *OrderByExpression) add(fields any) error {
	switch f := fields.(type) {
	case string, Expression:
		o.parts = append(o.parts, f)
	case []string:
		for _, s := range f {
			o.parts = append(o.parts, s)
		}
	case []any:
		for _, item := range f {
			if err := o.add(item); err != nil {
				return err
			}
		}
	case map[string]any:
		keys := make([]string, 0, len(f))
		for k := range f {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			if _, _, ok := splitKey(k); !ok || strings.ContainsAny(k, " \t\r\n") {
				return fmt.Errorf("%w: ORDER BY field %q given as a map key must be a name or a function call", ErrInvalidExpression, k)
			}
			switch d := f[k].(type) {
			case Expression:
				o.setEntry(orderEntry{field: k, direction: d})
			case string:
				if u := strings.ToUpper(d); u != "ASC" && u != "DESC" {
					return fmt.Errorf("%w: passing extra expressions by map (%q => %q) is not allowed to avoid SQL injection; use an Expression or a list instead", ErrInvalidExpression, k, d)
				}
				o.setEntry(orderEntry{field: k, direction: d})
			default:
				return fmt.Errorf("%w: an ORDER BY direction must be a string or an Expression, got %T", ErrInvalidExpression, d)
			}
		}
	case map[string]string:
		m := make(map[string]any, len(f))
		for k, v := range f {
			m[k] = v
		}
		return o.add(m)
	default:
		return fmt.Errorf("%w: ORDER BY fields must be a string, an Expression, a list or a map, got %T", ErrInvalidExpression, fields)
	}
	return nil
}

// orderEntry is a map entry: a field (quoted when the query is compiled)
// and its direction, "ASC"/"DESC" or an Expression.
type orderEntry struct {
	field     string
	direction any
}

// setEntry adds e, or gives an earlier entry of the same field e's
// direction in its place, as PHP's array_merge does with string keys:
// OrderBy(map{"total": "desc"}) then OrderBy(map{"total": "asc"}) orders
// by total ascending.
func (o *OrderByExpression) setEntry(e orderEntry) {
	for i, p := range o.parts {
		if old, ok := p.(orderEntry); ok && old.field == e.field {
			o.parts[i] = e
			return
		}
	}
	o.parts = append(o.parts, e)
}

// HasNestedExpression reports whether a field or a map entry's direction
// is an Expression rather than SQL text, QueryExpression::hasNestedExpression
// on CakePHP's OrderByExpression.
func (o *OrderByExpression) HasNestedExpression() bool {
	for _, p := range o.parts {
		switch p := p.(type) {
		case Expression:
			return true
		case orderEntry:
			if _, ok := p.direction.(Expression); ok {
				return true
			}
		}
	}
	return false
}

// SQL writes ORDER BY with the fields separated by commas.
func (o *OrderByExpression) SQL(b *ValueBinder) (string, error) {
	if o.err != nil {
		return "", o.err
	}
	order := make([]string, len(o.parts))
	for i, p := range o.parts {
		switch p := p.(type) {
		case string:
			order[i] = p
		case Expression:
			sql, err := p.SQL(b)
			if err != nil {
				return "", err
			}
			order[i] = sql
		case orderEntry:
			sql, err := compileOperand("an ORDER BY direction", p.direction, b)
			if err != nil {
				return "", err
			}
			order[i] = p.field + " " + sql
		}
	}
	return "ORDER BY " + strings.Join(order, ", "), nil
}

// EachPart calls fn with each part of the clause in order, a read-only
// OrderByExpression::iterateParts: a map entry as its field
// and direction ("ASC", "DESC" or an Expression), any other part (SQL
// text or an Expression, such as an OrderClauseExpression) with field ""
// and the part as value.
func (o *OrderByExpression) EachPart(fn func(field string, value any)) {
	for _, p := range o.parts {
		if e, ok := p.(orderEntry); ok {
			fn(e.field, e.direction)
			continue
		}
		fn("", p)
	}
}

// Traverse visits each Expression of the clause, then its parts.
func (o *OrderByExpression) Traverse(visit func(Expression)) {
	for _, p := range o.parts {
		var expr Expression
		switch p := p.(type) {
		case Expression:
			expr = p
		case orderEntry:
			e, ok := p.direction.(Expression)
			if !ok {
				continue
			}
			expr = e
		default:
			continue
		}
		visit(expr)
		expr.Traverse(visit)
	}
}

// Clone returns a copy of o whose Expressions are copies.
func (o *OrderByExpression) Clone() Expression {
	c := &OrderByExpression{parts: make([]any, len(o.parts)), err: o.err}
	for i, p := range o.parts {
		if e, ok := p.(orderEntry); ok {
			c.parts[i] = orderEntry{field: e.field, direction: cloneOperand(e.direction)}
			continue
		}
		c.parts[i] = cloneOperand(p)
	}
	return c
}

// StringAggSyntax is how a StringAggExpression is written.
type StringAggSyntax string

// The syntaxes of string aggregation.
const (
	// SyntaxStandard is STRING_AGG(value, separator ORDER BY ...).
	SyntaxStandard StringAggSyntax = "standard"
	// SyntaxWithinGroup is STRING_AGG(value, separator) WITHIN GROUP (ORDER BY ...).
	SyntaxWithinGroup StringAggSyntax = "within-group"
	// SyntaxGroupConcat is GROUP_CONCAT(value ORDER BY ... SEPARATOR separator).
	SyntaxGroupConcat StringAggSyntax = "group-concat"
)

// StringAggExpression joins the values of a group into one string with a
// separator, optionally ordered: CakePHP's StringAggExpression. It is
// written in the standard syntax until a driver translates it to its own
// (Translate): STRING_AGG on PostgreSQL and SQLite 3.44+, GROUP_CONCAT on
// MySQL, MariaDB and older SQLite.
type StringAggExpression struct {
	AggregateExpression
	orderBy *OrderByExpression
	syntax  StringAggSyntax
}

// NewStringAggExpression returns STRING_AGG(params[0], params[1]) ordered by
// orderBy (nil for no order, otherwise as SetAggregateOrderBy takes it).
// params are a value expression and a separator, as NewFunctionExpression
// takes them.
func NewStringAggExpression(params []any, types []string, orderBy any) *StringAggExpression {
	s := &StringAggExpression{
		AggregateExpression: *NewAggregateExpression("STRING_AGG", params, types, ""),
		syntax:              SyntaxStandard,
	}
	if orderBy != nil {
		s.SetAggregateOrderBy(orderBy)
	}
	return s
}

// SetAggregateOrderBy adds fields to the order of the aggregated values, in
// the forms NewOrderByExpression takes, and returns s. A field given as a
// string, and a map's field names and directions, must be plain words
// (CakePHP checks the strings but not a map's keys; gocake checks both).
func (s *StringAggExpression) SetAggregateOrderBy(fields any) *StringAggExpression {
	if err := checkOrderFields(fields); err != nil {
		s.fail(err)
		return s
	}
	if s.orderBy == nil {
		s.orderBy = NewOrderByExpression(nil)
	}
	s.orderBy.Add(fields)
	s.fail(s.orderBy.Err())
	return s
}

// checkOrderFields is the ensureSimpleString check of setAggregateOrderBy.
func checkOrderFields(fields any) error {
	switch f := fields.(type) {
	case string:
		return ensureSimpleString("fields", f)
	case []string:
		for _, s := range f {
			if err := ensureSimpleString("fields", s); err != nil {
				return err
			}
		}
	case []any:
		for _, item := range f {
			if _, ok := item.(Expression); ok {
				continue
			}
			if err := checkOrderFields(item); err != nil {
				return err
			}
		}
	case map[string]any:
		for k, v := range f {
			if err := ensureSimpleString("fields", k); err != nil {
				return err
			}
			if s, ok := v.(string); ok {
				if err := ensureSimpleString("fields", s); err != nil {
					return err
				}
			}
		}
	case map[string]string:
		for k, v := range f {
			if err := ensureSimpleString("fields", k); err != nil {
				return err
			}
			if err := ensureSimpleString("fields", v); err != nil {
				return err
			}
		}
	}
	return nil
}

// inlineSeparator writes a separator given as a string value as a literal,
// quoted by quote, instead of binding it: MySQL's SEPARATOR takes only a
// literal, and the server prepares statements (PDO's emulated prepares
// hide this from CakePHP). quote returns an error for a separator it
// cannot write safely; the error is kept.
func (s *StringAggExpression) inlineSeparator(quote func(string) (string, error)) {
	if len(s.params) < 2 {
		return
	}
	if p, ok := s.params[1].(functionParam); ok {
		if sep, ok := p.value.(string); ok {
			literal, err := quote(sep)
			if err != nil {
				s.fail(err)
				return
			}
			s.params[1] = literal
		}
	}
}

// AggregateOrderBy returns the order of the aggregated values, nil for none.
func (s *StringAggExpression) AggregateOrderBy() *OrderByExpression { return s.orderBy }

// SetSyntax sets how s is written and returns s; an unknown syntax is kept
// as an error.
func (s *StringAggExpression) SetSyntax(syntax StringAggSyntax) *StringAggExpression {
	switch syntax {
	case SyntaxStandard, SyntaxWithinGroup, SyntaxGroupConcat:
		s.syntax = syntax
	default:
		s.fail(fmt.Errorf("%w: unsupported string aggregation syntax %q", ErrInvalidExpression, syntax))
	}
	return s
}

// Syntax returns how s is written.
func (s *StringAggExpression) Syntax() StringAggSyntax { return s.syntax }

// Count returns the count of the aggregate plus one for an order.
func (s *StringAggExpression) Count() int {
	n := s.AggregateExpression.Count()
	if s.orderBy != nil {
		n++
	}
	return n
}

// SQL writes the aggregation in its syntax, followed by the FILTER clause.
func (s *StringAggExpression) SQL(b *ValueBinder) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	parts, err := s.compileParams(b)
	if err != nil {
		return "", err
	}
	parts = append(parts, "", "")
	value, separator := parts[0], parts[1]
	order := ""
	if s.orderBy != nil {
		if order, err = s.orderBy.SQL(b); err != nil {
			return "", err
		}
	}
	var sql string
	switch s.syntax {
	case SyntaxGroupConcat:
		if order != "" {
			order = " " + order
		}
		sql = fmt.Sprintf("%s(%s%s SEPARATOR %s)", s.name, value, order, separator)
	case SyntaxWithinGroup:
		if order != "" {
			order = " WITHIN GROUP (" + order + ")"
		}
		sql = fmt.Sprintf("%s(%s, %s)%s", s.name, value, separator, order)
	default:
		if order != "" {
			order = " " + order
		}
		sql = fmt.Sprintf("%s(%s, %s%s)", s.name, value, separator, order)
	}
	return s.appendClauses(sql, b)
}

// Traverse visits the arguments, the filter and the order, each followed by
// its parts.
func (s *StringAggExpression) Traverse(visit func(Expression)) {
	s.AggregateExpression.Traverse(visit)
	if s.orderBy != nil {
		visit(s.orderBy)
		s.orderBy.Traverse(visit)
	}
}

// Clone returns a copy of s whose arguments, filter and order are copies.
func (s *StringAggExpression) Clone() Expression {
	c := &StringAggExpression{AggregateExpression: *s.cloneAggregate(), syntax: s.syntax}
	if s.orderBy != nil {
		c.orderBy = s.orderBy.Clone().(*OrderByExpression)
	}
	return c
}

// SetName applies the builder and returns the concrete expression.
func (f *AggregateExpression) SetName(name string) *AggregateExpression {
	f.FunctionExpression.SetName(name)
	return f
}

// SetConjunction applies the builder and returns the concrete expression.
func (f *AggregateExpression) SetConjunction(conjunction string) *AggregateExpression {
	f.FunctionExpression.SetConjunction(conjunction)
	return f
}

// SetReturnType applies the builder and returns the concrete expression.
func (f *AggregateExpression) SetReturnType(returnType string) *AggregateExpression {
	f.FunctionExpression.SetReturnType(returnType)
	return f
}

// Add applies the builder and returns the concrete expression.
func (f *AggregateExpression) Add(params []any, types []string) *AggregateExpression {
	f.FunctionExpression.Add(params, types)
	return f
}

// Prepend applies the builder and returns the concrete expression.
func (f *AggregateExpression) Prepend(params []any, types []string) *AggregateExpression {
	f.FunctionExpression.Prepend(params, types)
	return f
}

// SetName applies the builder and returns the concrete expression.
func (s *StringAggExpression) SetName(name string) *StringAggExpression {
	s.AggregateExpression.SetName(name)
	return s
}

// SetConjunction applies the builder and returns the concrete expression.
func (s *StringAggExpression) SetConjunction(conjunction string) *StringAggExpression {
	s.AggregateExpression.SetConjunction(conjunction)
	return s
}

// SetReturnType applies the builder and returns the concrete expression.
func (s *StringAggExpression) SetReturnType(returnType string) *StringAggExpression {
	s.AggregateExpression.SetReturnType(returnType)
	return s
}

// Add applies the builder and returns the concrete expression.
func (s *StringAggExpression) Add(params []any, types []string) *StringAggExpression {
	s.AggregateExpression.Add(params, types)
	return s
}

// Prepend applies the builder and returns the concrete expression.
func (s *StringAggExpression) Prepend(params []any, types []string) *StringAggExpression {
	s.AggregateExpression.Prepend(params, types)
	return s
}

// Filter applies the builder and returns the concrete expression.
func (s *StringAggExpression) Filter(conditions any, types map[string]string) *StringAggExpression {
	s.AggregateExpression.Filter(conditions, types)
	return s
}

// Over applies the builder and returns the concrete expression.
func (s *StringAggExpression) Over(name string) *StringAggExpression {
	s.AggregateExpression.Over(name)
	return s
}

// Partition applies the builder and returns the concrete expression.
func (s *StringAggExpression) Partition(partitions any) *StringAggExpression {
	s.AggregateExpression.Partition(partitions)
	return s
}

// OrderBy applies the builder and returns the concrete expression.
func (s *StringAggExpression) OrderBy(fields any) *StringAggExpression {
	s.AggregateExpression.OrderBy(fields)
	return s
}

// Range applies the builder and returns the concrete expression.
func (s *StringAggExpression) Range(start, end any) *StringAggExpression {
	s.AggregateExpression.Range(start, end)
	return s
}

// Rows applies the builder and returns the concrete expression.
func (s *StringAggExpression) Rows(start, end int) *StringAggExpression {
	s.AggregateExpression.Rows(start, end)
	return s
}

// Groups applies the builder and returns the concrete expression.
func (s *StringAggExpression) Groups(start, end int) *StringAggExpression {
	s.AggregateExpression.Groups(start, end)
	return s
}

// Frame applies the builder and returns the concrete expression.
func (s *StringAggExpression) Frame(typ string, startOffset any, startDirection string, endOffset any, endDirection string) *StringAggExpression {
	s.AggregateExpression.Frame(typ, startOffset, startDirection, endOffset, endDirection)
	return s
}

// ExcludeCurrent applies the builder and returns the concrete expression.
func (s *StringAggExpression) ExcludeCurrent() *StringAggExpression {
	s.AggregateExpression.ExcludeCurrent()
	return s
}

// ExcludeGroup applies the builder and returns the concrete expression.
func (s *StringAggExpression) ExcludeGroup() *StringAggExpression {
	s.AggregateExpression.ExcludeGroup()
	return s
}

// ExcludeTies applies the builder and returns the concrete expression.
func (s *StringAggExpression) ExcludeTies() *StringAggExpression {
	s.AggregateExpression.ExcludeTies()
	return s
}
