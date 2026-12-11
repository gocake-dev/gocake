package database

import (
	"fmt"
	"reflect"
	"strings"
)

// ExpressionType is a Type whose values are written into SQL as an
// expression instead of a bound value (CakePHP's ExpressionTypeInterface):
// a geometry built with a function call, or a value the database must
// transform. ComparisonExpression, BetweenExpression, FunctionExpression
// and the CASE expressions call ToExpression for a value of such a type,
// and compile what it returns. An error is returned by the SQL of the
// expression that holds the value.
type ExpressionType interface {
	Type
	ToExpression(value any) (Expression, error)
}

// castToExpression is CakePHP's ExpressionTypeCasterTrait::_castToExpression:
// a value of an ExpressionType becomes its Expression; for a list type
// ("point[]") value must be a slice or array, and each item becomes one,
// returned as []any. Any other value, or a type that is not an
// ExpressionType, comes back as it is.
func castToExpression(value any, typ string) (any, error) {
	if typ == "" {
		return value, nil
	}
	base := strings.ReplaceAll(typ, "[]", "")
	converter, ok := BuildType(base).(ExpressionType)
	if !ok {
		return value, nil
	}
	if typ == base {
		expr, err := converter.ToExpression(value)
		if err != nil {
			return value, err
		}
		return expr, nil
	}
	list := reflect.ValueOf(value)
	if list.Kind() != reflect.Slice && list.Kind() != reflect.Array {
		return value, fmt.Errorf("%w: a value of type %s must be a list, got %T", ErrTypeConversion, typ, value)
	}
	out := make([]any, list.Len())
	for i := range list.Len() {
		expr, err := converter.ToExpression(list.Index(i).Interface())
		if err != nil {
			return value, err
		}
		out[i] = expr
	}
	return out, nil
}
