package dbtest

import (
	"fmt"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// ConcatType is CakePHP's TestApp TestType: a string type whose values are
// written as CONCAT(value, ' - foo').
type ConcatType struct{ *database.StringType }

func (ConcatType) ToExpression(value any) (database.Expression, error) {
	return database.NewFunctionExpression("CONCAT", []any{value, " - foo"}, nil, ""), nil
}

// CustomExpressionType is CakePHP's TestApp CustomExpressionType: values
// are written as CUSTOM(value).
type CustomExpressionType struct{ *database.StringType }

func (CustomExpressionType) ToExpression(value any) (database.Expression, error) {
	return database.NewFunctionExpression("CUSTOM", []any{value}, nil, ""), nil
}

// LowerOnlyType refuses values that are not strings, as CakePHP's
// ColumnSchemaAwareType::toExpression throws for them.
type LowerOnlyType struct{ *database.StringType }

func (LowerOnlyType) ToExpression(value any) (database.Expression, error) {
	s, ok := value.(string)
	if !ok {
		return nil, fmt.Errorf("%w: lower-only takes a string, %T given", database.ErrTypeConversion, value)
	}
	return database.NewFunctionExpression("LOWER", []any{s}, nil, ""), nil
}

func MapExpressionTypes(t *testing.T) {
	t.Helper()
	KeepTypeMap(t)
	database.SetType("test", ConcatType{database.NewStringType("test")})
	database.SetType("custom", CustomExpressionType{database.NewStringType("custom")})
	database.SetType("loweronly", LowerOnlyType{database.NewStringType("loweronly")})
}

// BoundValue returns the value bound to param.
func BoundValue(t *testing.T, b *database.ValueBinder, param string) any {
	t.Helper()
	for _, bd := range b.Bindings() {
		if bd.Param == param {
			return bd.Value
		}
	}
	t.Fatalf("nothing bound to %s in %v", param, b.Bindings())
	return nil
}
