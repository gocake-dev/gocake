package orm

import (
	"context"
	"fmt"
	"reflect"

	"github.com/gocake-dev/gocake/validation"
)

// ValidCount returns the rule "_validCount": the number of values the
// entity holds in field (usually a hasMany or belongsToMany property)
// compares to count with operator, RulesChecker::validCount. An article
// that needs at least one tag:
//
//	rules.Add(rules.ValidCount("tags", 0, validation.CompareGreater, ""))
//
// operator defaults to CompareGreater when empty. The error goes on field
// with message, by default "The count does not match >0" (operator and
// count). See ValidCountRule for what can be counted.
func (c *RulesChecker[E]) ValidCount(field string, count int, operator validation.CompareOp, message string) RuleInvoker[E] {
	if operator == "" {
		operator = validation.CompareGreater
	}
	if message == "" {
		message = fmt.Sprintf("The count does not match %s%d", operator, count)
	}
	return RuleInvoker[E]{Name: "_validCount", ErrorField: field, Message: message, unkeyed: true,
		Rule: c.ValidCountRule(field, count, operator)}
}

// ValidCountRule returns the rule function of a count check, CakePHP's
// ValidCount rule object, for a RuleInvoker of one's own. The value of
// field (a column, virtual field or association property) must be a
// slice, array or map whose length compares to count with operator
// (validation.Comparison). Anything else fails the rule: a field the
// entity lacks, a scalar, a struct, and a nil slice or map, which is
// gocake's unset property (PHP's null, not an empty array).
func (c *RulesChecker[E]) ValidCountRule(field string, count int, operator validation.CompareOp) RuleFunc[E] {
	return func(_ context.Context, entity *E) (bool, error) {
		v, ok := fieldValue(entity, field)
		if !ok || isNilValue(v) {
			return false, nil
		}
		switch rv := reflect.ValueOf(v); rv.Kind() {
		case reflect.Slice, reflect.Array, reflect.Map:
			return validation.Comparison(rv.Len(), operator, count), nil
		}
		return false, nil
	}
}
