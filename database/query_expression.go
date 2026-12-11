package database

import (
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"
)

// ConditionsFunc builds conditions inside a condition list: it receives a
// new, empty expression sharing the parent's type map, and the parent, and
// returns the conditions to add (usually expr itself after calling its
// builders). It is CakePHP's closure in an array of conditions.
type ConditionsFunc = func(expr, parent *QueryExpression) any

// QueryExpression is a list of conditions joined by a conjunction (AND by
// default): CakePHP's QueryExpression. Conditions are added in CakePHP's
// array form or with the builders (Eq, In, IsNull, ...).
//
// The array form, accepted by NewQueryExpression, Add, And, Or and Not, is
// one of:
//
//   - a string: SQL written as it is ("a = b");
//   - an Expression;
//   - a []any (or []string) list: each item is again a condition, a list or
//     map item being a nested group joined by AND;
//   - a map[string]any: each key is a field with an optional operator
//     ("title", "created >", "name NOT LIKE", "id IN") and its value is
//     bound; the keys "AND", "OR" and "XOR" (any case) nest a group joined
//     by that word, "NOT" negates a group. Go maps are unordered, so the
//     keys are added in sorted order; use a list of maps to order them;
//   - a ConditionsFunc, as an item or a map value.
//
// Keys and strings are written into the SQL, so they must come from code;
// only values are bound. An error found while adding conditions (a nil
// value without an IS operator, a condition of an unknown kind) is kept and
// returned by SQL and Err, so the builders can be chained.
type QueryExpression struct {
	conjunction string
	conditions  []any
	typeMap     *TypeMap
	err         error
}

// NewQueryExpression returns an expression holding conditions (nil for
// none), whose fields' types are looked up in typeMap (nil for an empty
// one) and which are joined by conjunction ("" for AND).
func NewQueryExpression(conditions any, typeMap *TypeMap, conjunction string) *QueryExpression {
	if typeMap == nil {
		typeMap = NewTypeMap(nil)
	}
	if conjunction == "" {
		conjunction = "AND"
	}
	q := &QueryExpression{typeMap: typeMap}
	q.SetConjunction(conjunction)
	if !isEmptyValue(conditions) {
		q.Add(conditions, nil)
	}
	return q
}

// SetConjunction sets the word that joins the conditions, upper-cased, and
// returns q.
func (q *QueryExpression) SetConjunction(conjunction string) *QueryExpression {
	q.conjunction = strings.ToUpper(conjunction)
	return q
}

// Conjunction returns the word that joins the conditions.
func (q *QueryExpression) Conjunction() string { return q.conjunction }

// SetTypeMap replaces the type map (nil for an empty one) and returns q.
func (q *QueryExpression) SetTypeMap(typeMap *TypeMap) *QueryExpression {
	if typeMap == nil {
		typeMap = NewTypeMap(nil)
	}
	q.typeMap = typeMap
	return q
}

// TypeMap returns the type map the fields' types are looked up in.
func (q *QueryExpression) TypeMap() *TypeMap { return q.typeMap }

// Err returns the first error found while adding conditions.
func (q *QueryExpression) Err() error { return q.err }

func (q *QueryExpression) fail(err error) {
	if q.err == nil {
		q.err = err
	}
}

// Add adds conditions in the array form and returns q. types gives the
// types of fields for these conditions; they are added to q's types and
// stay for later conditions, the types given before staying too (nil
// changes nothing). Unlike CakePHP, which replaces the types of the type
// map it shares with its clones, parents and nested expressions, q then
// holds a copy of its type map with the types added, so nothing else sees
// them.
func (q *QueryExpression) Add(conditions any, types map[string]string) *QueryExpression {
	if q.typeMap == nil {
		q.fail(fmt.Errorf("%w: uninitialized query expression", ErrInvalidExpression))
		return q
	}
	if nilExpression(conditions) {
		q.fail(fmt.Errorf("%w: %w: nil condition", ErrInvalidQuery, ErrInvalidExpression))
		return q
	}
	switch c := conditions.(type) {
	case string, Expression:
		q.conditions = append(q.conditions, c)
		return q
	}
	q.addConditions(conditions, types)
	return q
}

// condition is one entry of the array form: a field key or a position.
type condition struct {
	key     string
	numeric bool
	value   any
}

var numericKey = regexp.MustCompile(`^\s*[+-]?(\d+(\.\d*)?|\.\d+)([eE][+-]?\d+)?\s*$`)

// entries lists the conditions of a list or a map, in order.
func entries(conditions any) ([]condition, error) {
	switch c := conditions.(type) {
	case nil:
		return nil, nil
	case []any:
		out := make([]condition, len(c))
		for i, v := range c {
			out[i] = condition{numeric: true, value: v}
		}
		return out, nil
	case []string:
		out := make([]condition, len(c))
		for i, v := range c {
			out[i] = condition{numeric: true, value: v}
		}
		return out, nil
	case map[string]any:
		keys := make([]string, 0, len(c))
		for k := range c {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		out := make([]condition, len(keys))
		for i, k := range keys {
			// PHP turns a numeric string key into a position.
			out[i] = condition{key: k, numeric: numericKey.MatchString(k), value: c[k]}
		}
		return out, nil
	}
	return nil, fmt.Errorf("%w: conditions must be a string, an Expression, a list or a map, got %T", ErrInvalidExpression, conditions)
}

// isGroup reports whether v is a list or a map of conditions.
func isGroup(v any) bool {
	switch v.(type) {
	case []any, []string, map[string]any:
		return true
	}
	return false
}

// countOf returns the length of a group or of a QueryExpression, and
// whether v has one (PHP's array or Countable).
func countOf(v any) (int, bool) {
	switch c := v.(type) {
	case []any:
		return len(c), true
	case []string:
		return len(c), true
	case map[string]any:
		return len(c), true
	case *QueryExpression:
		return c.Count(), true
	}
	return 0, false
}

// isEmptyValue is PHP's empty() for a condition: nil, false, zero, "",
// "0", or an empty list or map. An Expression is never empty.
func isEmptyValue(v any) bool {
	if v == nil {
		return true
	}
	if _, ok := v.(Expression); ok {
		return false
	}
	if s, ok := v.(string); ok {
		return s == "" || s == "0"
	}
	r := reflect.ValueOf(v)
	switch r.Kind() {
	case reflect.Slice, reflect.Map:
		return r.Len() == 0
	case reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return r.IsZero()
	case reflect.Pointer, reflect.Interface, reflect.Func:
		return r.IsNil()
	}
	return false
}

// addConditions is CakePHP's _addConditions.
func (q *QueryExpression) addConditions(conditions any, types map[string]string) {
	list, err := entries(conditions)
	if err != nil {
		q.fail(err)
		return
	}
	q.typeMap = q.typeMap.withTypes(types)
	typeMap := q.typeMap
	for _, entry := range list {
		c := entry.value
		if nilExpression(c) {
			q.fail(fmt.Errorf("%w: %w: nil condition", ErrInvalidQuery, ErrInvalidExpression))
			continue
		}
		if reflect.ValueOf(c).Kind() == reflect.Func {
			if _, ok := c.(ConditionsFunc); !ok {
				q.fail(fmt.Errorf("%w: invalid condition callback %T", ErrInvalidExpression, c))
				continue
			}
		}
		if fn, ok := c.(ConditionsFunc); ok {
			c = fn(NewQueryExpression(nil, typeMap, ""), q)
		}
		if entry.numeric && isEmptyValue(c) {
			continue
		}
		normalized := strings.ToLower(entry.key)
		isOperator := !entry.numeric && (normalized == "and" || normalized == "or" || normalized == "xor")
		isNot := !entry.numeric && normalized == "not"
		if isOperator || isNot {
			if n, ok := countOf(c); ok && n == 0 {
				continue
			}
		}
		switch {
		case entry.numeric && isGroup(c), isOperator:
			conjunction := entry.key
			if entry.numeric {
				conjunction = "AND"
			}
			nested := NewQueryExpression(c, typeMap, conjunction)
			q.fail(nested.err)
			q.conditions = append(q.conditions, nested)
		case entry.numeric:
			switch c.(type) {
			case string, Expression:
				q.conditions = append(q.conditions, c)
			default:
				// PHP drops such an item silently, which would widen a
				// filter; gocake refuses it.
				q.fail(fmt.Errorf("%w: a condition must be a string, an Expression, a list or a map, got %T", ErrInvalidExpression, c))
			}
		case isNot:
			nested := NewQueryExpression(c, typeMap, "")
			q.fail(nested.err)
			q.conditions = append(q.conditions, NewUnaryExpression("NOT", nested, Prefix))
		default:
			parsed, err := q.parseCondition(entry.key, c)
			if err != nil {
				q.fail(err)
				continue
			}
			q.conditions = append(q.conditions, parsed)
		}
	}
}

// parseCondition is CakePHP's _parseCondition: the key "field operator"
// and its value become a comparison. The key must follow the grammar of
// splitKey (condition_key.go), a hardening against CakePHP, which writes
// any key as it is.
func (q *QueryExpression) parseCondition(condition string, value any) (Expression, error) {
	expression, operator, ok := splitKey(condition)
	if !ok {
		return nil, fmt.Errorf("%w: condition `%s` is not a field (a name or a function call) followed by an operator", ErrInvalidExpression, condition)
	}
	if operator == "" {
		operator = "="
	}

	typ := q.typeMap.Type(expression)
	typeMultiple := strings.Contains(typ, "[]")
	if operator == "IN" || operator == "NOT IN" || typeMultiple {
		if typ == "" {
			typ = "string"
		}
		if !typeMultiple {
			typ += "[]"
		}
		switch operator {
		case "=":
			operator = "IN"
		case "!=":
			operator = "NOT IN"
		}
		typeMultiple = true
	}
	if typeMultiple {
		value = toList(value)
	}

	switch {
	case operator == "IS" && isNil(value):
		return NewUnaryExpression("IS NULL", NewIdentifierExpression(expression), Postfix), nil
	case operator == "IS NOT" && isNil(value):
		return NewUnaryExpression("IS NOT NULL", NewIdentifierExpression(expression), Postfix), nil
	case operator == "IS":
		operator = "="
	case operator == "IS NOT":
		operator = "!="
	}
	if operator == "IS DISTINCT FROM" || operator == "IS NOT DISTINCT FROM" {
		return NewDistinctComparisonExpression(expression, value, typ, operator), nil
	}
	if isNil(value) && q.conjunction != "," {
		return nil, fmt.Errorf("%w: expression `%s` has invalid `null` value; if `null` is a valid value, operator (IS, IS NOT, IS DISTINCT FROM, IS NOT DISTINCT FROM) is missing", ErrInvalidExpression, expression)
	}
	return NewComparisonExpression(expression, value, typ, operator), nil
}

// toList is PHP's (array) cast of a list comparison's value: an Expression
// or a slice stays, nil is an empty list, anything else a list of one.
func toList(value any) any {
	if isNil(value) {
		return []any{}
	}
	if _, ok := value.(Expression); ok {
		return value
	}
	if kind := reflect.ValueOf(value).Kind(); kind == reflect.Slice || kind == reflect.Array {
		return value
	}
	return []any{value}
}

// calculateType returns the type of a field from the type map: the field
// is a name or an IdentifierExpression; any other Expression has none.
func (q *QueryExpression) calculateType(field any, typ []string) string {
	if q.typeMap == nil {
		q.fail(fmt.Errorf("%w: uninitialized query expression", ErrInvalidExpression))
		return ""
	}
	if len(typ) > 0 && typ[0] != "" {
		return typ[0]
	}
	switch f := field.(type) {
	case string:
		return q.typeMap.Type(f)
	case *IdentifierExpression:
		return q.typeMap.Type(f.Identifier())
	}
	return ""
}

func (q *QueryExpression) compare(field, value any, operator string, typ []string) *QueryExpression {
	return q.Add(NewComparisonExpression(field, value, q.calculateType(field, typ), operator), nil)
}

// Eq adds "field = value". The field is SQL text or an Expression; the
// value's type is typ when given, otherwise the field's type in the type
// map. The other comparison builders take the same arguments.
func (q *QueryExpression) Eq(field, value any, typ ...string) *QueryExpression {
	return q.compare(field, value, "=", typ)
}

// NotEq adds "field != value".
func (q *QueryExpression) NotEq(field, value any, typ ...string) *QueryExpression {
	return q.compare(field, value, "!=", typ)
}

// Gt adds "field > value".
func (q *QueryExpression) Gt(field, value any, typ ...string) *QueryExpression {
	return q.compare(field, value, ">", typ)
}

// Lt adds "field < value".
func (q *QueryExpression) Lt(field, value any, typ ...string) *QueryExpression {
	return q.compare(field, value, "<", typ)
}

// Gte adds "field >= value".
func (q *QueryExpression) Gte(field, value any, typ ...string) *QueryExpression {
	return q.compare(field, value, ">=", typ)
}

// Lte adds "field <= value".
func (q *QueryExpression) Lte(field, value any, typ ...string) *QueryExpression {
	return q.compare(field, value, "<=", typ)
}

// Like adds "field LIKE value".
func (q *QueryExpression) Like(field, value any, typ ...string) *QueryExpression {
	return q.compare(field, value, "LIKE", typ)
}

// NotLike adds "field NOT LIKE value".
func (q *QueryExpression) NotLike(field, value any, typ ...string) *QueryExpression {
	return q.compare(field, value, "NOT LIKE", typ)
}

// identifier wraps a name in an IdentifierExpression; an Expression stays.
func identifier(field any) any {
	if name, ok := field.(string); ok {
		return NewIdentifierExpression(name)
	}
	return field
}

// IsNull adds "(field) IS NULL"; a string field is an identifier.
func (q *QueryExpression) IsNull(field any) *QueryExpression {
	return q.Add(NewUnaryExpression("IS NULL", identifier(field), Postfix), nil)
}

// IsNotNull adds "(field) IS NOT NULL"; a string field is an identifier.
func (q *QueryExpression) IsNotNull(field any) *QueryExpression {
	return q.Add(NewUnaryExpression("IS NOT NULL", identifier(field), Postfix), nil)
}

// IsDistinctFrom adds "field IS DISTINCT FROM value", a comparison that is
// true when exactly one side is NULL.
func (q *QueryExpression) IsDistinctFrom(field, value any, typ ...string) *QueryExpression {
	return q.Add(NewDistinctComparisonExpression(field, value, q.calculateType(field, typ), "IS DISTINCT FROM"), nil)
}

// IsNotDistinctFrom adds "field IS NOT DISTINCT FROM value", a null-safe
// equality.
func (q *QueryExpression) IsNotDistinctFrom(field, value any, typ ...string) *QueryExpression {
	return q.Add(NewDistinctComparisonExpression(field, value, q.calculateType(field, typ), "IS NOT DISTINCT FROM"), nil)
}

func (q *QueryExpression) list(field, values any, operator string, typ []string) *QueryExpression {
	t := q.calculateType(field, typ)
	if t == "" {
		t = "string"
	}
	return q.Add(NewComparisonExpression(field, toList(values), t+"[]", operator), nil)
}

// In adds "field IN (values)": values is a slice, a single value or an
// Expression (a subquery). The items are bound with the field's type,
// "string" when it has none. An empty list is an error at SQL time.
func (q *QueryExpression) In(field, values any, typ ...string) *QueryExpression {
	return q.list(field, values, "IN", typ)
}

// NotIn adds "field NOT IN (values)", as In.
func (q *QueryExpression) NotIn(field, values any, typ ...string) *QueryExpression {
	return q.list(field, values, "NOT IN", typ)
}

// InOrNull adds "(field IN (values) OR (field) IS NULL)".
func (q *QueryExpression) InOrNull(field, values any, typ ...string) *QueryExpression {
	or := NewQueryExpression(nil, q.typeMap, "OR")
	or.In(field, values, typ...).IsNull(field)
	return q.Add(or, nil)
}

// NotInOrNull adds "(field NOT IN (values) OR (field) IS NULL)".
func (q *QueryExpression) NotInOrNull(field, values any, typ ...string) *QueryExpression {
	or := NewQueryExpression(nil, q.typeMap, "OR")
	or.NotIn(field, values, typ...).IsNull(field)
	return q.Add(or, nil)
}

// Case returns a new searched CaseStatementExpression sharing q's type map.
// It is not added to q: use it as a field, a value or a condition.
func (q *QueryExpression) Case() *CaseStatementExpression {
	return NewCaseStatementExpression().SetTypeMap(q.typeMap)
}

// SimpleCase returns a new simple CaseStatementExpression on value (see
// NewSimpleCaseStatementExpression) sharing q's type map. It is not added
// to q.
func (q *QueryExpression) SimpleCase(value any, typ string) *CaseStatementExpression {
	return NewSimpleCaseStatementExpression(value, typ).SetTypeMap(q.typeMap)
}

// Exists adds "EXISTS (expression)", usually a subquery.
func (q *QueryExpression) Exists(expression Expression) *QueryExpression {
	return q.Add(NewUnaryExpression("EXISTS", expression, Prefix), nil)
}

// NotExists adds "NOT EXISTS (expression)".
func (q *QueryExpression) NotExists(expression Expression) *QueryExpression {
	return q.Add(NewUnaryExpression("NOT EXISTS", expression, Prefix), nil)
}

// Between adds "field BETWEEN from AND to".
func (q *QueryExpression) Between(field, from, to any, typ ...string) *QueryExpression {
	return q.Add(NewBetweenExpression(field, from, to, q.calculateType(field, typ), false), nil)
}

// NotBetween adds "field NOT BETWEEN from AND to".
func (q *QueryExpression) NotBetween(field, from, to any, typ ...string) *QueryExpression {
	return q.Add(NewBetweenExpression(field, from, to, q.calculateType(field, typ), true), nil)
}

// group returns a new expression joined by conjunction holding conditions,
// for And and Or. It is not added to q.
func (q *QueryExpression) group(conditions any, types map[string]string, conjunction string) *QueryExpression {
	typeMap := q.typeMap.withTypes(types)
	if fn, ok := conditions.(ConditionsFunc); ok {
		expr := NewQueryExpression(nil, typeMap, conjunction)
		result := fn(expr, q)
		if built, ok := result.(*QueryExpression); ok {
			return built
		}
		conditions = result
	}
	return NewQueryExpression(conditions, typeMap, conjunction)
}

// And returns a new expression of conditions joined by AND, sharing q's
// type map; it does not add it to q. conditions take the array form or a
// ConditionsFunc, which receives the new expression; when the function
// returns something other than a *QueryExpression, that is taken as the
// conditions of the new expression.
func (q *QueryExpression) And(conditions any, types map[string]string) *QueryExpression {
	return q.group(conditions, types, "AND")
}

// Or returns a new expression of conditions joined by OR, as And.
func (q *QueryExpression) Or(conditions any, types map[string]string) *QueryExpression {
	return q.group(conditions, types, "OR")
}

// Not adds "NOT (conditions)" and returns q.
func (q *QueryExpression) Not(conditions any, types map[string]string) *QueryExpression {
	return q.Add(map[string]any{"NOT": conditions}, types)
}

// Count returns the number of conditions.
func (q *QueryExpression) Count() int { return len(q.conditions) }

// EqualFields adds "left = right", comparing two columns.
func (q *QueryExpression) EqualFields(left, right string) *QueryExpression {
	return q.Eq(NewIdentifierExpression(left), NewIdentifierExpression(right))
}

// SQL writes the conditions joined by the conjunction, in parentheses when
// there is more than one; "" when there are none. A condition compiling to
// "" is left out.
func (q *QueryExpression) SQL(b *ValueBinder) (string, error) {
	if q == nil || q.typeMap == nil {
		return "", fmt.Errorf("%w: uninitialized query expression", ErrInvalidExpression)
	}
	if q.err != nil {
		return "", q.err
	}
	if len(q.conditions) == 0 {
		return "", nil
	}
	parts := make([]string, 0, len(q.conditions))
	for _, c := range q.conditions {
		part, err := compileOperand("a condition", c, b)
		if err != nil {
			return "", err
		}
		part = parenthesizeQuery(c, part)
		if part != "" {
			parts = append(parts, part)
		}
	}
	sql := strings.Join(parts, " "+q.conjunction+" ")
	if len(q.conditions) == 1 {
		return sql, nil
	}
	return "(" + sql + ")", nil
}

// Traverse visits each condition that is an Expression, then its parts.
func (q *QueryExpression) Traverse(visit func(Expression)) {
	for _, c := range q.conditions {
		if expr, ok := c.(Expression); ok {
			visit(expr)
			expr.Traverse(visit)
		}
	}
}

// IterateParts calls fn with each condition (a string or an Expression)
// and its position, and keeps what fn returns in its place; a nil result
// removes the condition. It is how conditions are rewritten in place.
func (q *QueryExpression) IterateParts(fn func(part any, i int) any) *QueryExpression {
	parts := make([]any, 0, len(q.conditions))
	for i, c := range q.conditions {
		if part := fn(c, i); part != nil {
			parts = append(parts, part)
		}
	}
	q.conditions = parts
	return q
}

// HasNestedExpression reports whether a condition is an Expression rather
// than SQL text.
func (q *QueryExpression) HasNestedExpression() bool {
	for _, c := range q.conditions {
		if _, ok := c.(Expression); ok {
			return true
		}
	}
	return false
}

// Clone returns a copy of q whose conditions are copies; the type map is
// shared, as in CakePHP, but no expression changes it (see Add).
func (q *QueryExpression) Clone() Expression {
	c := *q
	c.conditions = make([]any, len(q.conditions))
	for i, cond := range q.conditions {
		c.conditions[i] = cloneOperand(cond)
	}
	return &c
}
