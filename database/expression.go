package database

import (
	"errors"
	"fmt"
	"reflect"
	"regexp"
	"strings"
)

// ErrInvalidExpression is returned when an expression cannot be built or
// compiled: a collation that is not a simple name, a field or operand that
// is neither SQL text nor an Expression, or a list comparison with no values.
var ErrInvalidExpression = errors.New("invalid expression")

// Expression is a part of a query that compiles to SQL (CakePHP's
// ExpressionInterface). SQL writes the expression, binding its values to
// placeholders of b; Traverse calls visit for each expression it contains;
// Clone returns a deep copy, whose contained expressions are copies too (PHP's
// clone with the expressions' __clone), so a copy can be changed without
// changing the original.
type Expression interface {
	SQL(b *ValueBinder) (string, error)
	Traverse(visit func(Expression))
	Clone() Expression
}

// cloneOperand copies v when it is an Expression, and copies a slice or
// array that can hold Expressions (a []any list value, a tuple of tuples)
// with each Expression in it copied, at any depth. Anything else is a
// value and is returned as it is, as PHP's __clone shares values.
func cloneOperand(v any) any {
	if nilExpression(v) {
		return invalidExpression{}
	}
	switch x := v.(type) {
	case nil:
		return nil
	case Expression:
		return x.Clone()
	}
	r := reflect.ValueOf(v)
	if c, ok := cloneList(r); ok {
		return c.Interface()
	}
	return v
}

var expressionType = reflect.TypeFor[Expression]()

// cloneList copies the slice or array r when its items can hold an
// Expression; ok is false when r is no such list and needs no copy.
func cloneList(r reflect.Value) (reflect.Value, bool) {
	if r.Kind() != reflect.Slice && r.Kind() != reflect.Array {
		return r, false
	}
	elem := r.Type().Elem()
	if elem.Kind() != reflect.Interface && !elem.Implements(expressionType) {
		return r, false
	}
	if r.Kind() == reflect.Slice && r.IsNil() {
		return r, false
	}
	var c reflect.Value
	if r.Kind() == reflect.Slice {
		c = reflect.MakeSlice(r.Type(), r.Len(), r.Len())
	} else {
		c = reflect.New(r.Type()).Elem()
	}
	for i := range r.Len() {
		item := r.Index(i)
		if item.Kind() == reflect.Interface && item.IsNil() || item.Kind() == reflect.Pointer && item.IsNil() {
			continue
		}
		cv := reflect.ValueOf(cloneOperand(item.Interface()))
		if !cv.IsValid() || !cv.Type().AssignableTo(elem) {
			cv = item
		}
		c.Index(i).Set(cv)
	}
	return c, true
}

var (
	simpleString = regexp.MustCompile(`^(?:[a-zA-Z0-9_.]+|'[a-zA-Z0-9_.]+'|"[a-zA-Z0-9_.]+")$`)
	plainWord    = regexp.MustCompile(`^[a-zA-Z0-9_]+$`)
)

// ensureSimpleString is QueryExpression::ensureSimpleString: names that are
// written into SQL unquoted (collations) must be plain words, optionally in
// a matching pair of quotes. CakePHP's pattern takes a quote at either end
// alone ("'x"), which opens a literal; gocake refuses it.
func ensureSimpleString(parameter, value string) error {
	if simpleString.MatchString(value) {
		return nil
	}
	return fmt.Errorf("%w: argument `%s` must be an alphanumeric string, got %q", ErrInvalidExpression, parameter, value)
}

// ensurePlainWord holds a date part or an interval unit to letters, digits
// and "_": PostgreSQL writes the unit inside a quoted literal
// (INTERVAL '5 day'), where any quote would end it.
func ensurePlainWord(parameter, value string) error {
	if plainWord.MatchString(value) {
		return nil
	}
	return fmt.Errorf("%w: argument `%s` must be a plain word, got %q", ErrInvalidExpression, parameter, value)
}

// compileOperand writes a field or operand: a string is SQL written as is,
// an Expression is compiled.
func compileOperand(what string, v any, b *ValueBinder) (string, error) {
	if nilExpression(v) {
		return "", fmt.Errorf("%w: nil %s", ErrInvalidExpression, what)
	}
	switch v := v.(type) {
	case string:
		return v, nil
	case Expression:
		return v.SQL(b)
	}
	return "", fmt.Errorf("%w: %s must be a string or an Expression, got %T", ErrInvalidExpression, what, v)
}

// parenthesizeQuery writes the SQL of v in parentheses when v is a query,
// as CakePHP's `$part instanceof Query` checks do where a query is a
// subquery (a condition, a CASE value, an ORDER BY field, a function
// argument).
func parenthesizeQuery(v any, sql string) string {
	if _, ok := v.(*SelectQuery); ok {
		return "(" + sql + ")"
	}
	return sql
}

// bindValue binds value to a new ":c<n>" placeholder and returns it.
func bindValue(value any, b *ValueBinder, typ string) string {
	placeholder := b.Placeholder("c")
	b.Bind(placeholder, value, typ)
	return placeholder
}

// IdentifierExpression is a name written into SQL as it is, a column such
// as "Articles.title", optionally with a collation.
type IdentifierExpression struct {
	identifier string
	collation  string
}

// NewIdentifierExpression returns the expression for an identifier.
func NewIdentifierExpression(identifier string) *IdentifierExpression {
	return &IdentifierExpression{identifier: identifier}
}

// SetIdentifier replaces the identifier.
func (e *IdentifierExpression) SetIdentifier(identifier string) { e.identifier = identifier }

// Identifier returns the identifier.
func (e *IdentifierExpression) Identifier() string { return e.identifier }

// SetCollation sets the collation written after the identifier. It must be
// a simple name (letters, digits, "_" and ".", optionally quoted), because
// it is written into the SQL unquoted.
func (e *IdentifierExpression) SetCollation(collation string) error {
	if err := ensureSimpleString("collation", collation); err != nil {
		return err
	}
	e.collation = collation
	return nil
}

// Collation returns the collation, "" for none.
func (e *IdentifierExpression) Collation() string { return e.collation }

// SQL writes the identifier and its collation.
func (e *IdentifierExpression) SQL(*ValueBinder) (string, error) {
	if e.collation != "" {
		return e.identifier + " COLLATE " + e.collation, nil
	}
	return e.identifier, nil
}

// Traverse visits nothing: an identifier has no parts.
func (e *IdentifierExpression) Traverse(func(Expression)) {}

// Clone returns a copy of e.
func (e *IdentifierExpression) Clone() Expression {
	c := *e
	return &c
}

// StringExpression is a string value with a collation, ":c0 COLLATE name".
type StringExpression struct {
	value     string
	collation string
}

// NewStringExpression returns the expression for value compared under
// collation, which must be a simple name (see IdentifierExpression).
func NewStringExpression(value, collation string) (*StringExpression, error) {
	e := &StringExpression{value: value}
	if err := e.SetCollation(collation); err != nil {
		return nil, err
	}
	return e, nil
}

// SetCollation replaces the collation; it must be a simple name.
func (e *StringExpression) SetCollation(collation string) error {
	if err := ensureSimpleString("collation", collation); err != nil {
		return err
	}
	e.collation = collation
	return nil
}

// Collation returns the collation.
func (e *StringExpression) Collation() string { return e.collation }

// SQL binds the string as type "string" and writes its collation.
func (e *StringExpression) SQL(b *ValueBinder) (string, error) {
	return bindValue(e.value, b, "string") + " COLLATE " + e.collation, nil
}

// Traverse visits nothing.
func (e *StringExpression) Traverse(func(Expression)) {}

// Clone returns a copy of e.
func (e *StringExpression) Clone() Expression {
	c := *e
	return &c
}

// ComparisonExpression compares a field with a value: "field = :c0". The
// field is SQL text or an Expression. The value is bound to a placeholder,
// unless it is an Expression: an IdentifierExpression is written as it is
// ("a = b"), any other Expression in parentheses ("a = (SELECT ...)"). A
// type ending in "[]" ("integer[]") makes the value a list, written
// "field IN (:c0,:c1)" with the operator given; Expressions in the list are
// written first, then the bound values.
type ComparisonExpression struct {
	field      any
	value      any
	typ        string
	operator   string
	multiple   bool
	valueExprs []Expression
	values     []any
	castErr    error
}

// NewComparisonExpression returns field <operator> value; typ names the
// value's type ("" for none) and operator is "=" when empty.
func NewComparisonExpression(field, value any, typ, operator string) *ComparisonExpression {
	if operator == "" {
		operator = "="
	}
	e := &ComparisonExpression{field: field, typ: typ, operator: operator}
	e.SetValue(value)
	return e
}

// SetField replaces the field: SQL text or an Expression.
func (e *ComparisonExpression) SetField(field any) { e.field = field }

// Field returns the field.
func (e *ComparisonExpression) Field() any { return e.field }

// SetValue replaces the value. A value of an ExpressionType becomes its
// Expression (each item of a list, for a list type); an error doing so is
// returned by SQL. With a list type ("integer[]") a slice is split into its
// Expressions and its values.
func (e *ComparisonExpression) SetValue(value any) {
	value, e.castErr = castToExpression(value, e.typ)
	e.setValue(value)
}

// setValue stores a value that is already cast.
func (e *ComparisonExpression) setValue(value any) {
	e.value = value
	e.multiple = strings.Contains(e.typ, "[]")
	e.valueExprs, e.values = nil, nil
	if !e.multiple {
		return
	}
	if _, ok := value.(Expression); ok {
		return
	}
	list := reflect.ValueOf(value)
	if list.Kind() != reflect.Slice && list.Kind() != reflect.Array {
		return
	}
	for i := range list.Len() {
		item := list.Index(i).Interface()
		if expr, ok := item.(Expression); ok {
			e.valueExprs = append(e.valueExprs, expr)
		} else {
			e.values = append(e.values, item)
		}
	}
}

// Value returns the value.
func (e *ComparisonExpression) Value() any { return e.value }

// SetOperator replaces the operator.
func (e *ComparisonExpression) SetOperator(operator string) { e.operator = operator }

// Operator returns the operator.
func (e *ComparisonExpression) Operator() string { return e.operator }

// SQL writes the comparison.
func (e *ComparisonExpression) SQL(b *ValueBinder) (string, error) {
	field, op, value, err := e.parts(b)
	if err != nil {
		return "", err
	}
	return field + " " + op + " " + value, nil
}

// parts compiles the field, the operator and the value as they are joined.
func (e *ComparisonExpression) parts(b *ValueBinder) (field, op, value string, err error) {
	if e.castErr != nil {
		return "", "", "", e.castErr
	}
	if nilExpression(e.value) {
		return "", "", "", fmt.Errorf("%w: nil comparison value", ErrInvalidExpression)
	}
	field, err = compileOperand("the field of a comparison", e.field, b)
	if err != nil {
		return "", "", "", err
	}
	switch v := e.value.(type) {
	case *IdentifierExpression:
		value, err = v.SQL(b)
	case Expression:
		value, err = v.SQL(b)
		value = "(" + value + ")"
	default:
		value, err = e.bindValues(b)
	}
	if err != nil {
		return "", "", "", err
	}
	if fe, ok := e.field.(Expression); ok {
		if _, ident := fe.(*IdentifierExpression); !ident && !isExpression(e.value) {
			field = "(" + field + ")"
		}
	}
	return field, e.operator, value, nil
}

func isExpression(v any) bool {
	_, ok := v.(Expression)
	return ok
}

// bindValues binds a plain value, or each item of a list.
func (e *ComparisonExpression) bindValues(b *ValueBinder) (string, error) {
	if !e.multiple {
		if _, list := listValue(e.value); list && e.typ == "" {
			// PHP hands the array to PDO, which cannot bind it.
			field, err := compileOperand("the field of a comparison", e.field, b)
			if err != nil {
				return "", err
			}
			return "", fmt.Errorf("%w: a list of values for `%s` needs the IN operator or a list type", ErrInvalidExpression, field)
		}
		return bindValue(e.value, b, e.typ), nil
	}
	if kind := reflect.ValueOf(e.value).Kind(); kind != reflect.Slice && kind != reflect.Array {
		return "", fmt.Errorf("%w: a comparison of type %s needs a list of values, got %T", ErrInvalidExpression, e.typ, e.value)
	}
	parts := make([]string, 0, len(e.valueExprs)+len(e.values))
	for _, expr := range e.valueExprs {
		sql, err := expr.SQL(b)
		if err != nil {
			return "", err
		}
		parts = append(parts, sql)
	}
	parts = append(parts, b.GenerateManyNamed(e.values, strings.ReplaceAll(e.typ, "[]", ""))...)
	if len(parts) == 0 {
		field, err := compileOperand("the field of a comparison", e.field, b)
		if err != nil {
			return "", err
		}
		return "", fmt.Errorf("%w: impossible to generate condition with empty list of values for field (%s)", ErrInvalidExpression, field)
	}
	return "(" + strings.Join(parts, ",") + ")", nil
}

// Traverse visits the field, the value and the Expressions of a list value,
// each followed by what it contains.
func (e *ComparisonExpression) Traverse(visit func(Expression)) {
	walk := func(v any) {
		if expr, ok := v.(Expression); ok {
			visit(expr)
			expr.Traverse(visit)
		}
	}
	walk(e.field)
	walk(e.value)
	for _, expr := range e.valueExprs {
		walk(expr)
	}
}

// Clone returns a copy of e with copies of its field and value Expressions.
func (e *ComparisonExpression) Clone() Expression {
	c := e.cloneComparison()
	return &c
}

func (e *ComparisonExpression) cloneComparison() ComparisonExpression {
	c := *e
	c.field = cloneOperand(e.field)
	c.setValue(cloneOperand(e.value))
	return c
}

// DistinctComparisonExpression is a null-safe comparison, written with an
// operator such as "IS DISTINCT FROM" or "IS NOT DISTINCT FROM"; with
// SetNot(true) the comparison is wrapped in NOT (...).
type DistinctComparisonExpression struct {
	ComparisonExpression
	not bool
}

// NewDistinctComparisonExpression returns field <operator> value, as
// NewComparisonExpression does.
func NewDistinctComparisonExpression(field, value any, typ, operator string) *DistinctComparisonExpression {
	return &DistinctComparisonExpression{ComparisonExpression: *NewComparisonExpression(field, value, typ, operator)}
}

// SetNot sets whether the comparison is negated, and returns e.
func (e *DistinctComparisonExpression) SetNot(not bool) *DistinctComparisonExpression {
	e.not = not
	return e
}

// SQL writes the comparison, negated when SetNot(true) was called.
func (e *DistinctComparisonExpression) SQL(b *ValueBinder) (string, error) {
	sql, err := e.ComparisonExpression.SQL(b)
	if err != nil || !e.not {
		return sql, err
	}
	return "NOT (" + sql + ")", nil
}

// Clone returns a copy of e with copies of its field and value Expressions.
func (e *DistinctComparisonExpression) Clone() Expression {
	return &DistinctComparisonExpression{ComparisonExpression: e.cloneComparison(), not: e.not}
}

// UnaryPosition says on which side of its operand a unary operator goes.
type UnaryPosition int

// The positions of a unary operator.
const (
	Prefix UnaryPosition = iota
	Postfix
)

// UnaryExpression is an operator applied to one operand: "NOT (cond)" or,
// postfix, "(field) IS NULL". The operand is SQL text or an Expression.
type UnaryExpression struct {
	operator string
	operand  any
	position UnaryPosition
}

// NewUnaryExpression returns operator applied to operand at position.
func NewUnaryExpression(operator string, operand any, position UnaryPosition) *UnaryExpression {
	return &UnaryExpression{operator: operator, operand: operand, position: position}
}

// SQL writes the operator and the operand in parentheses.
func (e *UnaryExpression) SQL(b *ValueBinder) (string, error) {
	operand, err := compileOperand("the operand of "+e.operator, e.operand, b)
	if err != nil {
		return "", err
	}
	if e.position == Postfix {
		return "(" + operand + ") " + e.operator, nil
	}
	return e.operator + " (" + operand + ")", nil
}

// Traverse visits the operand when it is an Expression, then its parts.
func (e *UnaryExpression) Traverse(visit func(Expression)) {
	if expr, ok := e.operand.(Expression); ok {
		visit(expr)
		expr.Traverse(visit)
	}
}

// Clone returns a copy of e with a copy of an Expression operand.
func (e *UnaryExpression) Clone() Expression {
	return &UnaryExpression{operator: e.operator, operand: cloneOperand(e.operand), position: e.position}
}

// BetweenExpression is "field BETWEEN :c0 AND :c1", or NOT BETWEEN. The
// field is SQL text or an Expression; each bound is bound with the type
// unless it is an Expression, which is written as it compiles.
type BetweenExpression struct {
	field    any
	from, to any
	typ      string
	not      bool
	castErr  error
}

// NewBetweenExpression returns field BETWEEN from AND to (NOT BETWEEN when
// not is true); typ names the bounds' type, "" for none. Bounds of an
// ExpressionType become their Expressions; an error doing so is returned
// by SQL.
func NewBetweenExpression(field, from, to any, typ string, not bool) *BetweenExpression {
	e := &BetweenExpression{field: field, from: from, to: to, typ: typ, not: not}
	var fromErr, toErr error
	e.from, fromErr = castToExpression(from, typ)
	e.to, toErr = castToExpression(to, typ)
	e.castErr = errors.Join(fromErr, toErr)
	return e
}

// SetField replaces the field: SQL text or an Expression.
func (e *BetweenExpression) SetField(field any) { e.field = field }

// Field returns the field.
func (e *BetweenExpression) Field() any { return e.field }

// SQL writes the comparison, binding the bounds in order.
func (e *BetweenExpression) SQL(b *ValueBinder) (string, error) {
	if e.castErr != nil {
		return "", e.castErr
	}
	field, err := compileOperand("the field of BETWEEN", e.field, b)
	if err != nil {
		return "", err
	}
	bounds := [2]string{}
	for i, bound := range [2]any{e.from, e.to} {
		if expr, ok := bound.(Expression); ok {
			if bounds[i], err = expr.SQL(b); err != nil {
				return "", err
			}
			continue
		}
		bounds[i] = bindValue(bound, b, e.typ)
	}
	operator := "BETWEEN"
	if e.not {
		operator = "NOT BETWEEN"
	}
	return field + " " + operator + " " + bounds[0] + " AND " + bounds[1], nil
}

// Traverse visits the field and the bounds that are Expressions. Like
// CakePHP's, it does not descend into them.
func (e *BetweenExpression) Traverse(visit func(Expression)) {
	for _, part := range [3]any{e.field, e.from, e.to} {
		if expr, ok := part.(Expression); ok {
			visit(expr)
		}
	}
}

// Clone returns a copy of e with copies of the field and bounds that are
// Expressions.
func (e *BetweenExpression) Clone() Expression {
	return &BetweenExpression{field: cloneOperand(e.field), from: cloneOperand(e.from), to: cloneOperand(e.to), typ: e.typ, not: e.not, castErr: e.castErr}
}

// listValue returns value as a list when it is a slice or an array (other
// than []byte, which is a single binary value).
func listValue(value any) ([]any, bool) {
	if value == nil {
		return nil, false
	}
	if _, ok := value.([]byte); ok {
		return nil, false
	}
	v := reflect.ValueOf(value)
	if v.Kind() != reflect.Slice && v.Kind() != reflect.Array {
		return nil, false
	}
	out := make([]any, v.Len())
	for i := range out {
		out[i] = v.Index(i).Interface()
	}
	return out, true
}

// nilExpression detects an interface containing a nil expression pointer.
func nilExpression(v any) bool {
	if _, ok := v.(Expression); !ok {
		return false
	}
	return isNil(v)
}
func isNil(v any) bool {
	if v == nil {
		return true
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface, reflect.Func:
		return r.IsNil()
	}
	return false
}

type invalidExpression struct{}

func (invalidExpression) SQL(*ValueBinder) (string, error) {
	return "", fmt.Errorf("%w: nil expression", ErrInvalidExpression)
}
func (invalidExpression) Traverse(func(Expression)) {}
func (e invalidExpression) Clone() Expression       { return e }
