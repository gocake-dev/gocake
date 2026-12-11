package database

import (
	"fmt"
	"reflect"
	"strings"
	"time"
)

// TypedResult is an expression that knows the type of its result:
// CakePHP's TypedResultInterface (FunctionExpression, AggregateExpression,
// CaseStatementExpression).
type TypedResult interface {
	ReturnType() string
}

// WhenThenFunc builds one WHEN ... THEN ... clause of a case expression on
// the expression it is given (which shares the case's type map) and returns
// it: CakePHP's `when(function (WhenThenExpression $whenThen) {...})`.
type WhenThenFunc = func(*WhenThenExpression) *WhenThenExpression

// inferType is CaseExpressionTrait::inferType: the type a value is bound
// with when no type is given. An IdentifierExpression has its column's type
// from typeMap and a TypedResult its result type; anything else has none.
func inferType(value any, typeMap *TypeMap) string {
	switch v := value.(type) {
	case nil:
		return ""
	case time.Time, *time.Time:
		return "datetime"
	case *IdentifierExpression:
		if typeMap != nil {
			return typeMap.Type(v.Identifier())
		}
		return ""
	case TypedResult:
		return v.ReturnType()
	}
	switch reflect.TypeOf(value).Kind() {
	case reflect.String:
		return "string"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "integer"
	case reflect.Float32, reflect.Float64:
		return "float"
	case reflect.Bool:
		return "boolean"
	}
	if _, ok := value.(fmt.Stringer); ok {
		return "string"
	}
	return ""
}

// checkCaseValue refuses what PHP's `null|scalar|object` signatures refuse:
// functions (PHP's Closure), lists and maps (PHP's array) and channels.
// A []byte is a value.
func checkCaseValue(argument string, value any) error {
	if nilExpression(value) {
		return fmt.Errorf("%w: nil %s expression", ErrInvalidExpression, argument)
	}
	if value == nil {
		return nil
	}
	if _, ok := value.([]byte); ok {
		return nil
	}
	switch reflect.TypeOf(value).Kind() {
	case reflect.Func, reflect.Chan, reflect.Map, reflect.Slice, reflect.Array, reflect.UnsafePointer:
		return fmt.Errorf("%w: the `%s` argument must be nil, a scalar value, a struct or an Expression, %T given",
			ErrInvalidExpression, argument, value)
	}
	return nil
}

// oneType reads an optional type argument: at most one.
func oneType(typ []string) (string, error) {
	if len(typ) > 1 {
		return "", fmt.Errorf("%w: at most one type may be given, got %d", ErrInvalidExpression, len(typ))
	}
	if len(typ) == 1 {
		return typ[0], nil
	}
	return "", nil
}

// compileNullableValue is CaseExpressionTrait::compileNullableValue: a
// value of an ExpressionType (nil included) is first cast to its
// Expression; then nil is NULL, an Expression is compiled and anything
// else is bound with typ.
func compileNullableValue(b *ValueBinder, value any, typ string) (string, error) {
	if !isExpression(value) {
		cast, err := castToExpression(value, typ)
		if err != nil {
			return "", err
		}
		value = cast
	}
	switch v := value.(type) {
	case nil:
		return "NULL", nil
	case Expression:
		sql, err := v.SQL(b)
		return parenthesizeQuery(v, sql), err
	}
	return bindValue(value, b, typ), nil
}

func errIncompleteWhen() error {
	return fmt.Errorf("%w: case expression has incomplete when clause, missing Then() after When()", ErrInvalidExpression)
}

// WhenThenExpression is one `WHEN condition THEN result` clause of a
// CaseStatementExpression: CakePHP's WhenThenExpression.
//
// An error (a refused argument) is kept and returned by SQL and Err, so
// calls can be chained.
type WhenThenExpression struct {
	typeMap  *TypeMap
	when     any
	whenType string
	then     any
	thenType string
	hasThen  bool
	err      error
}

// NewWhenThenExpression returns an empty clause whose conditions look up
// their fields' types in typeMap (nil for an empty one).
func NewWhenThenExpression(typeMap *TypeMap) *WhenThenExpression {
	if typeMap == nil {
		typeMap = NewTypeMap(nil)
	}
	return &WhenThenExpression{typeMap: typeMap}
}

// Err returns the first error found while building w.
func (w *WhenThenExpression) Err() error { return w.err }

func (w *WhenThenExpression) fail(err error) {
	if err != nil && w.err == nil {
		w.err = err
	}
}

// When sets the condition and returns w. Conditions in QueryExpression's
// array form (map[string]any, []any, []string) become a QueryExpression;
// its optional type is a map[string]string of field types, used on a copy
// of the type map. Any other value (an Expression, or a value compared with
// a simple case's value) takes an optional type string; without one, a
// value that is not an Expression has its type inferred.
func (w *WhenThenExpression) When(when any, typ ...any) *WhenThenExpression {
	if w.typeMap == nil {
		w.typeMap = NewTypeMap(nil)
	}
	if len(typ) > 1 {
		w.fail(fmt.Errorf("%w: at most one type may be given, got %d", ErrInvalidExpression, len(typ)))
		return w
	}
	var t any
	if len(typ) == 1 {
		t = typ[0]
	}
	if isGroup(when) {
		if n, _ := countOf(when); n == 0 {
			w.fail(fmt.Errorf("%w: the `when` argument must be a non-empty list or map", ErrInvalidExpression))
			return w
		}
		types, ok := t.(map[string]string)
		if t != nil && !ok {
			w.fail(fmt.Errorf("%w: when the `when` argument is a list or map, the type must be a map[string]string too, %T given",
				ErrInvalidExpression, t))
			return w
		}
		// A copy, so that types given for one clause do not change the
		// case's type map or the next clause.
		typeMap := w.typeMap.Clone()
		if len(types) > 0 {
			typeMap.SetTypes(types)
		}
		w.when = NewQueryExpression(when, typeMap, "")
		w.whenType = ""
		return w
	}
	if when == nil {
		w.fail(fmt.Errorf("%w: the `when` argument must not be nil", ErrInvalidExpression))
		return w
	}
	if err := checkCaseValue("when", when); err != nil {
		w.fail(err)
		return w
	}
	whenType, ok := t.(string)
	if t != nil && !ok {
		w.fail(fmt.Errorf("%w: when the `when` argument is not a list or map, the type must be a string, %T given",
			ErrInvalidExpression, t))
		return w
	}
	if _, isExpr := when.(Expression); whenType == "" && !isExpr {
		whenType = inferType(when, w.typeMap)
	}
	w.when = when
	w.whenType = whenType
	return w
}

// Then sets the result and returns w. Without a type, the result's type is
// inferred (an IdentifierExpression's from the type map).
func (w *WhenThenExpression) Then(result any, typ ...string) *WhenThenExpression {
	if err := checkCaseValue("result", result); err != nil {
		w.fail(err)
		return w
	}
	t, err := oneType(typ)
	if err != nil {
		w.fail(err)
		return w
	}
	if t == "" {
		t = inferType(result, w.typeMap)
	}
	w.then = result
	w.thenType = t
	w.hasThen = true
	return w
}

// ResultType returns the type of the result, "" for none.
func (w *WhenThenExpression) ResultType() string { return w.thenType }

// WhenType returns the type the condition is bound with, "" for none and
// for conditions (whose types are their fields').
func (w *WhenThenExpression) WhenType() string { return w.whenType }

// WhenClause returns the condition: nil before When, a *QueryExpression
// for conditions, or the value or Expression given.
func (w *WhenThenExpression) WhenClause() any { return w.when }

// ThenClause returns the result, nil before Then.
func (w *WhenThenExpression) ThenClause() any { return w.then }

// SQL returns "WHEN condition THEN result".
func (w *WhenThenExpression) SQL(b *ValueBinder) (string, error) {
	if w.err != nil {
		return "", w.err
	}
	if isNil(w.when) {
		return "", fmt.Errorf("%w: case expression has incomplete when clause, missing When()", ErrInvalidExpression)
	}
	if !w.hasThen {
		return "", errIncompleteWhen()
	}
	var when string
	whenValue := w.when
	if !isExpression(whenValue) {
		cast, err := castToExpression(whenValue, w.whenType)
		if err != nil {
			return "", err
		}
		whenValue = cast
	}
	if expr, ok := whenValue.(Expression); ok {
		sql, err := expr.SQL(b)
		if err != nil {
			return "", err
		}
		when = parenthesizeQuery(expr, sql)
	} else {
		when = bindValue(whenValue, b, w.whenType)
	}
	then, err := compileNullableValue(b, w.then, w.thenType)
	if err != nil {
		return "", err
	}
	return "WHEN " + when + " THEN " + then, nil
}

// Traverse visits the condition and the result that are Expressions, each
// followed by its parts.
func (w *WhenThenExpression) Traverse(visit func(Expression)) {
	for _, part := range []any{w.when, w.then} {
		if expr, ok := part.(Expression); ok {
			visit(expr)
			expr.Traverse(visit)
		}
	}
}

// Clone returns a deep copy of w; the type map is shared.
func (w *WhenThenExpression) Clone() Expression {
	c := *w
	c.when = cloneOperand(w.when)
	c.then = cloneOperand(w.then)
	return &c
}

// pendingWhen is a When whose Then has not been given yet.
type pendingWhen struct {
	when any
	typ  []any
}

// CaseStatementExpression is SQL's CASE: CakePHP's CaseStatementExpression.
// A searched case (NewCaseStatementExpression) tests a condition per
// clause; a simple case (NewSimpleCaseStatementExpression) compares one
// value with each clause's value. Clauses are added with When then Then
// (or a *WhenThenExpression or a WhenThenFunc given to When), and the
// result for no match with Else (NULL without it).
//
// Values are bound, never written into the SQL. An error (a refused
// argument, or When/Then/Else called out of order) is kept and returned by
// SQL and Err, so calls can be chained.
type CaseStatementExpression struct {
	typeMap    *TypeMap
	simple     bool
	value      any
	valueType  string
	when       []*WhenThenExpression
	pending    *pendingWhen
	elseValue  any
	elseType   string
	returnType string
	err        error
}

// NewCaseStatementExpression returns a searched case: CASE WHEN condition
// THEN result ... ELSE result END.
func NewCaseStatementExpression() *CaseStatementExpression {
	return &CaseStatementExpression{typeMap: NewTypeMap(nil)}
}

// NewSimpleCaseStatementExpression returns a simple case on value: CASE
// value WHEN v THEN result ... ELSE result END. A nil value is NULL. typ is
// the value's type, "" to infer it from a value that is not an Expression.
func NewSimpleCaseStatementExpression(value any, typ string) *CaseStatementExpression {
	c := &CaseStatementExpression{typeMap: NewTypeMap(nil), simple: true}
	if err := checkCaseValue("value", value); err != nil {
		c.fail(err)
		return c
	}
	if _, isExpr := value.(Expression); typ == "" && !isExpr {
		typ = inferType(value, nil)
	}
	c.value = value
	c.valueType = typ
	return c
}

// Err returns the first error found while building c, or the error of a
// clause still waiting for Then.
func (c *CaseStatementExpression) Err() error {
	if c.err == nil && c.pending != nil {
		return errIncompleteWhen()
	}
	return c.err
}

func (c *CaseStatementExpression) fail(err error) {
	if err != nil && c.err == nil {
		c.err = err
	}
}

// SetTypeMap sets the type map the clauses' conditions and results look
// their columns' types up in (nil for an empty one), and returns c.
func (c *CaseStatementExpression) SetTypeMap(typeMap *TypeMap) *CaseStatementExpression {
	if typeMap == nil {
		typeMap = NewTypeMap(nil)
	}
	c.typeMap = typeMap
	return c
}

// TypeMap returns c's type map.
func (c *CaseStatementExpression) TypeMap() *TypeMap { return c.typeMap }

// When starts a clause and returns c. A *WhenThenExpression is a whole
// clause, and a WhenThenFunc is called to build one; anything else is the
// condition (see WhenThenExpression.When for the types it takes), and Then
// must follow.
func (c *CaseStatementExpression) When(when any, typ ...any) *CaseStatementExpression {
	if c.pending != nil {
		c.fail(fmt.Errorf("%w: cannot call When() between When() and Then()", ErrInvalidExpression))
		return c
	}
	if fn, ok := when.(WhenThenFunc); ok {
		built := fn(NewWhenThenExpression(c.TypeMap()))
		if built == nil {
			c.fail(fmt.Errorf("%w: When() functions must return a *WhenThenExpression, nil given", ErrInvalidExpression))
			return c
		}
		when = built
	}
	if w, ok := when.(*WhenThenExpression); ok {
		if w == nil {
			c.fail(fmt.Errorf("%w: When() was given a nil *WhenThenExpression", ErrInvalidExpression))
			return c
		}
		if w.Err() != nil {
			c.fail(w.Err())
			return c
		}
		c.when = append(c.when, w)
		return c
	}
	c.pending = &pendingWhen{when: when, typ: typ}
	return c
}

// Then ends the clause When started with its result, and returns c.
func (c *CaseStatementExpression) Then(result any, typ ...string) *CaseStatementExpression {
	if c.pending == nil {
		c.fail(fmt.Errorf("%w: cannot call Then() before When()", ErrInvalidExpression))
		return c
	}
	w := NewWhenThenExpression(c.TypeMap()).When(c.pending.when, c.pending.typ...).Then(result, typ...)
	c.pending = nil
	if w.Err() != nil {
		c.fail(w.Err())
		return c
	}
	c.when = append(c.when, w)
	return c
}

// Else sets the result when no clause matches, and returns c. Without a
// type, the result's type is inferred.
func (c *CaseStatementExpression) Else(result any, typ ...string) *CaseStatementExpression {
	if c.pending != nil {
		c.fail(fmt.Errorf("%w: cannot call Else() between When() and Then()", ErrInvalidExpression))
		return c
	}
	if err := checkCaseValue("result", result); err != nil {
		c.fail(err)
		return c
	}
	t, err := oneType(typ)
	if err != nil {
		c.fail(err)
		return c
	}
	if t == "" {
		t = inferType(result, c.TypeMap())
	}
	c.elseValue = result
	c.elseType = t
	return c
}

// ReturnType returns the type of the case's result: the one set with
// SetReturnType, else the one type all the results that have a type
// share, else "string".
func (c *CaseStatementExpression) ReturnType() string {
	if c.returnType != "" {
		return c.returnType
	}
	var types []string
	for _, w := range c.when {
		if t := w.ResultType(); t != "" {
			types = append(types, t)
		}
	}
	if c.elseType != "" {
		types = append(types, c.elseType)
	}
	if len(types) > 0 {
		first := types[0]
		same := true
		for _, t := range types[1:] {
			same = same && t == first
		}
		if same {
			return first
		}
	}
	return "string"
}

// SetReturnType sets the type of the case's result and returns c.
func (c *CaseStatementExpression) SetReturnType(typ string) *CaseStatementExpression {
	c.returnType = typ
	return c
}

// ValueClause returns a simple case's value, nil for a searched case.
func (c *CaseStatementExpression) ValueClause() any { return c.value }

// ValueType returns the type a simple case's value is bound with.
func (c *CaseStatementExpression) ValueType() string { return c.valueType }

// WhenClauses returns the complete clauses.
func (c *CaseStatementExpression) WhenClauses() []*WhenThenExpression {
	return append([]*WhenThenExpression(nil), c.when...)
}

// ElseClause returns the result for no match, nil when none was set.
func (c *CaseStatementExpression) ElseClause() any { return c.elseValue }

// ElseType returns the type the Else result is bound with.
func (c *CaseStatementExpression) ElseType() string { return c.elseType }

// SQL returns "CASE [value] WHEN ... THEN ... ELSE result END".
func (c *CaseStatementExpression) SQL(b *ValueBinder) (string, error) {
	if c.err != nil {
		return "", c.err
	}
	if c.pending != nil {
		return "", errIncompleteWhen()
	}
	if len(c.when) == 0 {
		return "", fmt.Errorf("%w: case expression must have at least one when statement", ErrInvalidExpression)
	}
	var sql strings.Builder
	sql.WriteString("CASE ")
	if c.simple {
		value, err := compileNullableValue(b, c.value, c.valueType)
		if err != nil {
			return "", err
		}
		sql.WriteString(value + " ")
	}
	for i, w := range c.when {
		part, err := w.SQL(b)
		if err != nil {
			return "", err
		}
		if i > 0 {
			sql.WriteString(" ")
		}
		sql.WriteString(part)
	}
	elseSQL, err := compileNullableValue(b, c.elseValue, c.elseType)
	if err != nil {
		return "", err
	}
	sql.WriteString(" ELSE " + elseSQL + " END")
	return sql.String(), nil
}

// Traverse visits the value, each clause and the Else result, each
// followed by its parts. With a clause still waiting for Then it visits
// nothing; Err reports the clause (CakePHP throws). Traverse changes
// nothing, so a tree can be walked from several goroutines.
func (c *CaseStatementExpression) Traverse(visit func(Expression)) {
	if c.pending != nil {
		return
	}
	if expr, ok := c.value.(Expression); ok {
		visit(expr)
		expr.Traverse(visit)
	}
	for _, w := range c.when {
		visit(w)
		w.Traverse(visit)
	}
	if expr, ok := c.elseValue.(Expression); ok {
		visit(expr)
		expr.Traverse(visit)
	}
}

// Clone returns a deep copy of c; the type map is shared. A clause still
// waiting for Then cannot be copied (CakePHP throws): the copy keeps that
// error.
func (c *CaseStatementExpression) Clone() Expression {
	out := *c
	if c.pending != nil {
		out.pending = nil
		out.fail(errIncompleteWhen())
	}
	out.value = cloneOperand(c.value)
	out.when = make([]*WhenThenExpression, len(c.when))
	for i, w := range c.when {
		out.when[i] = w.Clone().(*WhenThenExpression)
	}
	out.elseValue = cloneOperand(c.elseValue)
	return &out
}
