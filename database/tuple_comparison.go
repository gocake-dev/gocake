package database

import (
	"fmt"
	"reflect"
	"strings"
)

// TupleComparison compares a tuple of fields with a tuple of values,
// "(a, b) = (:tuple0, :tuple1)", with a list of tuples, "(a, b) IN
// ((:tuple0,:tuple1), (:tuple2,:tuple3))", or with an expression such as a
// subquery, "(a, b) IN (SELECT ...)". It is CakePHP's TupleComparison, the
// condition the ORM uses for composite keys.
//
// The fields are a string (SQL written as it is), an Expression, or a list
// ([]string or []any) of strings and Expressions. The value is an
// Expression or a slice: with the operators IN and NOT IN (any case) a
// slice of tuples, each a slice; with any other operator one tuple. Types
// name the type of each position of a tuple ("" or a missing entry for
// none). Expressions among the values, and in IN whole tuples, are
// compiled rather than bound.
type TupleComparison struct {
	fields    []any
	fieldList bool
	value     any
	types     []string
	operator  string
	// translated and translateErr are set by SQLite's translation
	// (translateTupleComparison): the conditions written in place of the
	// comparison, or why it cannot be written.
	translated   *QueryExpression
	translateErr error
}

// NewTupleComparison returns fields <operator> values; operator is "=" when
// empty. A value of the wrong shape for the operator (one tuple for IN, a
// list of tuples for =) is ErrInvalidExpression, as is a field or value of
// a kind the comparison cannot write.
func NewTupleComparison(fields, values any, types []string, operator string) (*TupleComparison, error) {
	if operator == "" {
		operator = "="
	}
	e := &TupleComparison{types: types, operator: operator}
	if err := e.SetField(fields); err != nil {
		return nil, err
	}
	if err := e.SetValue(values); err != nil {
		return nil, err
	}
	return e, nil
}

// SetField replaces the fields: a string, an Expression, or a list of them.
func (e *TupleComparison) SetField(fields any) error {
	var list []any
	isList := true
	switch f := fields.(type) {
	case string, Expression:
		list, isList = []any{f}, false
	case []string:
		for _, s := range f {
			list = append(list, s)
		}
	case []any:
		for _, item := range f {
			switch item.(type) {
			case string, Expression:
			default:
				return fmt.Errorf("%w: a tuple field must be a string or an Expression, got %T", ErrInvalidExpression, item)
			}
		}
		list = append(list, f...)
	default:
		return fmt.Errorf("%w: the fields of a tuple comparison must be a string, an Expression or a list of them, got %T", ErrInvalidExpression, fields)
	}
	e.fields, e.fieldList = list, isList
	return nil
}

// Field returns the fields: the string or Expression given, or a []any for
// a list.
func (e *TupleComparison) Field() any {
	if !e.fieldList {
		return e.fields[0]
	}
	return append([]any(nil), e.fields...)
}

// SetValue replaces the value: an Expression, or a tuple or list of tuples
// matching the operator (see TupleComparison).
func (e *TupleComparison) SetValue(value any) error {
	if nilExpression(value) {
		return fmt.Errorf("%w: nil tuple value", ErrInvalidExpression)
	}
	if expr, ok := value.(Expression); ok {
		e.value = expr
		return nil
	}
	items, ok := sliceItems(value)
	if !ok {
		return fmt.Errorf("%w: the value of a tuple comparison must be an Expression or a slice, got %T", ErrInvalidExpression, value)
	}
	firstIsTuple := len(items) > 0 && isTuple(items[0])
	if e.IsMulti() {
		if !firstIsTuple {
			return fmt.Errorf("%w: multi-tuple comparisons require a multi-tuple value, single-tuple given", ErrInvalidExpression)
		}
		for i, item := range items {
			if _, ok := item.(Expression); ok {
				continue
			}
			tuple, ok := sliceItems(item)
			if !ok {
				return fmt.Errorf("%w: item %d of a multi-tuple value is %T, not a tuple", ErrInvalidExpression, i, item)
			}
			items[i] = tuple
		}
	} else if firstIsTuple {
		return fmt.Errorf("%w: single-tuple comparisons require a single-tuple value, multi-tuple given", ErrInvalidExpression)
	}
	e.value = items
	return nil
}

// Value returns the value: an Expression, a tuple as []any, or for IN a
// []any of tuples, each a []any.
func (e *TupleComparison) Value() any { return e.value }

// Types returns the types of the positions of a tuple.
func (e *TupleComparison) Types() []string { return e.types }

// SetOperator replaces the operator. SQL rechecks the value shape.
func (e *TupleComparison) SetOperator(operator string) { e.operator = operator }

// Operator returns the operator.
func (e *TupleComparison) Operator() string { return e.operator }

// IsMulti reports whether the value is a list of tuples: the operator is
// IN or NOT IN.
func (e *TupleComparison) IsMulti() bool {
	op := strings.ToLower(e.operator)
	return op == "in" || op == "not in"
}

// SQL writes "(fields) operator (values)", binding each value to a
// ":tuple<n>" placeholder with the type of its position.
func (e *TupleComparison) SQL(b *ValueBinder) (string, error) {
	if e == nil || len(e.fields) == 0 {
		return "", fmt.Errorf("%w: uninitialized tuple", ErrInvalidExpression)
	}
	checked := *e
	if err := checked.SetValue(e.value); err != nil {
		return "", err
	}
	e = &checked
	if e.translateErr != nil {
		return "", e.translateErr
	}
	if e.translated != nil {
		sql, err := e.translated.SQL(b)
		if err != nil {
			return "", err
		}
		return "(" + sql + ")", nil
	}
	fields := make([]string, len(e.fields))
	for i, field := range e.fields {
		sql, err := compileOperand("a tuple field", field, b)
		if err != nil {
			return "", err
		}
		fields[i] = sql
	}
	values, err := e.stringifyValues(b)
	if err != nil {
		return "", err
	}
	return "(" + strings.Join(fields, ", ") + ") " + e.operator + " (" + values + ")", nil
}

func (e *TupleComparison) stringifyValues(b *ValueBinder) (string, error) {
	if expr, ok := e.value.(Expression); ok {
		return expr.SQL(b)
	}
	items := tupleItems(e.value)
	parts := make([]string, 0, len(items))
	for i, item := range items {
		if expr, ok := item.(Expression); ok {
			sql, err := expr.SQL(b)
			if err != nil {
				return "", err
			}
			parts = append(parts, sql)
			continue
		}
		if !e.IsMulti() {
			parts = append(parts, e.bind(item, i, b))
			continue
		}
		tuple, _ := item.([]any)
		bound := make([]string, len(tuple))
		for k, v := range tuple {
			if expr, ok := v.(Expression); ok {
				sql, err := expr.SQL(b)
				if err != nil {
					return "", err
				}
				bound[k] = sql
				continue
			}
			bound[k] = e.bind(v, k, b)
		}
		parts = append(parts, "("+strings.Join(bound, ",")+")")
	}
	return strings.Join(parts, ", "), nil
}

// bind binds value, at position pos of its tuple, to a new placeholder.
func (e *TupleComparison) bind(value any, pos int, b *ValueBinder) string {
	typ := ""
	if pos < len(e.types) {
		typ = e.types[pos]
	}
	placeholder := b.Placeholder("tuple")
	b.Bind(placeholder, value, typ)
	return placeholder
}

// Traverse visits the fields and values that are Expressions, each followed
// by what it contains.
func (e *TupleComparison) Traverse(visit func(Expression)) {
	walk := func(v any) {
		if expr, ok := v.(Expression); ok {
			visit(expr)
			expr.Traverse(visit)
		}
	}
	if e.translated != nil {
		walk(e.translated)
		return
	}
	for _, field := range e.fields {
		walk(field)
	}
	if expr, ok := e.value.(Expression); ok {
		walk(expr)
		return
	}
	for _, item := range tupleItems(e.value) {
		if tuple, ok := item.([]any); ok && e.IsMulti() {
			for _, v := range tuple {
				walk(v)
			}
			continue
		}
		walk(item)
	}
}

// Clone returns a copy of e with copies of the Expressions among its fields
// and values.
func (e *TupleComparison) Clone() Expression {
	c := &TupleComparison{fieldList: e.fieldList, operator: e.operator, types: append([]string(nil), e.types...), translateErr: e.translateErr}
	if e.translated != nil {
		c.translated = e.translated.Clone().(*QueryExpression)
	}
	c.fields = make([]any, len(e.fields))
	for i, f := range e.fields {
		c.fields[i] = cloneOperand(f)
	}
	if expr, ok := e.value.(Expression); ok {
		c.value = expr.Clone()
		return c
	}
	items := tupleItems(e.value)
	copied := make([]any, len(items))
	for i, item := range items {
		if tuple, ok := item.([]any); ok {
			t := make([]any, len(tuple))
			for k, v := range tuple {
				t[k] = cloneOperand(v)
			}
			copied[i] = t
			continue
		}
		copied[i] = cloneOperand(item)
	}
	c.value = copied
	return c
}

// sliceItems returns the items of a slice or array as []any; a []byte is a
// value, not a list.
func sliceItems(v any) ([]any, bool) {
	if v == nil || !isTuple(v) {
		return nil, false
	}
	rv := reflect.ValueOf(v)
	items := make([]any, rv.Len())
	for i := range items {
		items[i] = rv.Index(i).Interface()
	}
	return items, true
}

// isTuple reports whether v is a slice or array other than []byte.
func isTuple(v any) bool {
	if _, ok := v.([]byte); ok || v == nil {
		return false
	}
	kind := reflect.TypeOf(v).Kind()
	return kind == reflect.Slice || kind == reflect.Array
}

func tupleItems(v any) []any { items, _ := v.([]any); return items }
