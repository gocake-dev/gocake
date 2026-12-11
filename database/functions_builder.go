package database

import (
	"fmt"
	"regexp"
	"strconv"
)

// FunctionsBuilder makes the SQL functions CakePHP's FunctionsBuilder
// makes, in a portable spelling (NOW(), CONCAT(), DATE_ADD(), ...) that each
// driver rewrites into its own dialect (Translate). The zero value is ready
// to use.
//
// Where a method takes an expression, a string is SQL written as is (a
// column such as "Articles.created", which must come from code) and an
// Expression is compiled; anything else is kept as an error on the result.
// types are the types of the bound arguments by position; where CakePHP
// derives the return type from "the first type", gocake reads the first
// non-empty one. Errors are kept on the result (Err) and returned by SQL,
// so calls chain.
type FunctionsBuilder struct{}

// Call returns name(params...) for any function, as NewFunctionExpression
// takes its arguments: CakePHP's $func->MyFunc(...).
func (FunctionsBuilder) Call(name string, params []any, types []string, returnType string) *FunctionExpression {
	return NewFunctionExpression(name, params, types, returnType)
}

// Aggregate returns name(params...) as an aggregate, which can carry a
// FILTER clause. returnType "" is "float".
func (FunctionsBuilder) Aggregate(name string, params []any, types []string, returnType string) *AggregateExpression {
	if returnType == "" {
		returnType = "float"
	}
	return NewAggregateExpression(name, params, types, returnType)
}

// Rand returns RAND(), a random float.
func (FunctionsBuilder) Rand() *FunctionExpression {
	return NewFunctionExpression("RAND", nil, nil, "float")
}

// Sum returns SUM(expression): an integer when the first type is
// "integer", a float otherwise.
func (fb FunctionsBuilder) Sum(expression any, types ...string) *AggregateExpression {
	returnType := "float"
	if firstType(types) == "integer" {
		returnType = "integer"
	}
	return fb.literalAggregate("SUM", expression, types, returnType)
}

// Avg returns AVG(expression), a float.
func (fb FunctionsBuilder) Avg(expression any, types ...string) *AggregateExpression {
	return fb.literalAggregate("AVG", expression, types, "float")
}

// Max returns MAX(expression), of the first type ("float" without one).
func (fb FunctionsBuilder) Max(expression any, types ...string) *AggregateExpression {
	return fb.literalAggregate("MAX", expression, types, orDefault(firstType(types), "float"))
}

// Min returns MIN(expression), of the first type ("float" without one).
func (fb FunctionsBuilder) Min(expression any, types ...string) *AggregateExpression {
	return fb.literalAggregate("MIN", expression, types, orDefault(firstType(types), "float"))
}

// Count returns COUNT(expression), an integer ("*" counts rows).
func (fb FunctionsBuilder) Count(expression any, types ...string) *AggregateExpression {
	return fb.literalAggregate("COUNT", expression, types, "integer")
}

// StringAgg returns the values of expression joined by separator (a bound
// value), ordered by orderBy (nil for no order; as SetAggregateOrderBy
// takes it).
func (FunctionsBuilder) StringAgg(expression any, separator string, orderBy any, types ...string) *StringAggExpression {
	param, err := literalParam(expression)
	s := NewStringAggExpression([]any{param, separator}, types, orderBy)
	s.fail(err)
	return s
}

// RowNumber returns ROW_NUMBER() OVER (), the number of the row in its
// window, an integer.
func (FunctionsBuilder) RowNumber() *AggregateExpression {
	return NewAggregateExpression("ROW_NUMBER", nil, nil, "integer").Over("")
}

// Lag returns LAG(expression, offset[, def]) OVER (), the value of
// expression offset rows before the current one, or def (bound; nil for
// none) when there is no such row. typ is the type of the result and of
// def ("" for a float result and no type).
func (fb FunctionsBuilder) Lag(expression any, offset int, def any, typ string) *AggregateExpression {
	return fb.offsetFunction("LAG", expression, offset, def, typ)
}

// Lead returns LEAD(expression, offset[, def]) OVER (), the value of
// expression offset rows after the current one, as Lag takes its
// arguments.
func (fb FunctionsBuilder) Lead(expression any, offset int, def any, typ string) *AggregateExpression {
	return fb.offsetFunction("LEAD", expression, offset, def, typ)
}

// offsetFunction builds LAG and LEAD. CakePHP's array union drops the
// offset when the expression is an object; gocake always writes it.
func (FunctionsBuilder) offsetFunction(name string, expression any, offset int, def any, typ string) *AggregateExpression {
	param, err := literalParam(expression)
	params := []any{param, Literal(strconv.Itoa(offset))}
	if def != nil {
		params = append(params, def)
	}
	var types []string
	if typ != "" {
		types = []string{typ, "integer", typ}
	}
	a := NewAggregateExpression(name, params, types, orDefault(typ, "float")).Over("")
	a.fail(err)
	return a
}

// Concat returns CONCAT(args...), a string; args as NewFunctionExpression
// takes them.
func (FunctionsBuilder) Concat(args []any, types ...string) *FunctionExpression {
	return NewFunctionExpression("CONCAT", args, types, "string")
}

// Coalesce returns COALESCE(args...), of the first type ("string" without
// one).
func (FunctionsBuilder) Coalesce(args []any, types ...string) *FunctionExpression {
	return NewFunctionExpression("COALESCE", args, types, orDefault(firstType(types), "string"))
}

// castType is CakePHP's check that a cast's data type is a SQL type: a name,
// an optional second word, then array brackets or a precision.
var castType = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9_.]*(?:\s[a-zA-Z0-9_.]*)?(?:(?:[\[\]]*?)|(?:\(\s*\d+\s*(?:,\s*\d+\s*)?\)))?$`)

// Cast returns CAST(field AS dataType). dataType is written into the SQL,
// so it must look like a SQL type ("varchar(255)", "decimal(10, 2)",
// "int[]"); anything else is an error.
func (fb FunctionsBuilder) Cast(field any, dataType string) *FunctionExpression {
	f := fb.literalFunction("CAST", field, nil, "")
	f.SetConjunction(" AS").Add([]any{Literal(dataType)}, nil)
	if !castType.MatchString(dataType) {
		f.fail(fmt.Errorf("%w: cast() `dataType` must be a SQL data type, got %q", ErrInvalidExpression, dataType))
	}
	return f
}

// DateDiff returns DATEDIFF(args...), the days between two dates, an
// integer.
func (FunctionsBuilder) DateDiff(args []any, types ...string) *FunctionExpression {
	return NewFunctionExpression("DATEDIFF", args, types, "integer")
}

// DatePart is Extract.
func (fb FunctionsBuilder) DatePart(part string, expression any, types ...string) *FunctionExpression {
	return fb.Extract(part, expression, types...)
}

// Extract returns EXTRACT(part FROM expression), an integer. part ("day",
// "year", ...) must be a plain word.
func (fb FunctionsBuilder) Extract(part string, expression any, types ...string) *FunctionExpression {
	f := fb.literalFunction("EXTRACT", expression, types, "integer")
	f.SetConjunction(" FROM").Prepend([]any{Literal(part)}, nil)
	f.fail(ensurePlainWord("part", part))
	return f
}

// DateAdd returns DATE_ADD(expression, INTERVAL value unit), a datetime.
// unit ("day", "month", ...) must be a plain word. CakePHP also takes the
// value as a numeric string; gocake takes an int.
func (fb FunctionsBuilder) DateAdd(expression any, value int, unit string, types ...string) *FunctionExpression {
	f := fb.literalFunction("DATE_ADD", expression, types, "datetime")
	f.SetConjunction(", INTERVAL").Add([]any{Literal(strconv.Itoa(value) + " " + unit)}, nil)
	f.fail(ensurePlainWord("unit", unit))
	return f
}

// DayOfWeek returns DAYOFWEEK(expression): 1 for Sunday to 7 for Saturday.
func (fb FunctionsBuilder) DayOfWeek(expression any, types ...string) *FunctionExpression {
	return fb.literalFunction("DAYOFWEEK", expression, types, "integer")
}

// Weekday is DayOfWeek.
func (fb FunctionsBuilder) Weekday(expression any, types ...string) *FunctionExpression {
	return fb.DayOfWeek(expression, types...)
}

// Now returns the current "datetime" (NOW()), "date" (CURRENT_DATE()) or
// "time" (CURRENT_TIME()); "" is "datetime". Any other kind is an error.
func (FunctionsBuilder) Now(kind string) *FunctionExpression {
	switch kind {
	case "", "datetime":
		return NewFunctionExpression("NOW", nil, nil, "datetime")
	case "date":
		return NewFunctionExpression("CURRENT_DATE", nil, nil, "date")
	case "time":
		return NewFunctionExpression("CURRENT_TIME", nil, nil, "time")
	}
	f := NewFunctionExpression("NOW", nil, nil, "datetime")
	f.fail(fmt.Errorf("%w: invalid argument for Now(): %q", ErrInvalidExpression, kind))
	return f
}

// JSONValue returns JSON_VALUE(expression, jsonPath), the value at jsonPath
// ("$.scores[1]") in a JSON document, a string. The path is bound.
func (fb FunctionsBuilder) JSONValue(expression any, jsonPath string, types ...string) *FunctionExpression {
	param, err := literalParam(expression)
	f := NewFunctionExpression("JSON_VALUE", []any{param, jsonPath}, types, "")
	f.fail(err)
	return f
}

// literalFunction returns name(expression) with expression as
// literalParam makes it.
func (FunctionsBuilder) literalFunction(name string, expression any, types []string, returnType string) *FunctionExpression {
	param, err := literalParam(expression)
	f := NewFunctionExpression(name, []any{param}, types, returnType)
	f.fail(err)
	return f
}

func (FunctionsBuilder) literalAggregate(name string, expression any, types []string, returnType string) *AggregateExpression {
	param, err := literalParam(expression)
	a := NewAggregateExpression(name, []any{param}, types, returnType)
	a.fail(err)
	return a
}

// literalParam is CakePHP's toLiteralParam: a string is SQL text, an
// Expression is kept. Anything else is an error, and NULL stands in.
func literalParam(expression any) (any, error) {
	switch e := expression.(type) {
	case string:
		return Literal(e), nil
	case Expression:
		return e, nil
	}
	return Literal("NULL"), fmt.Errorf("%w: a function argument must be a string or an Expression, got %T", ErrInvalidExpression, expression)
}

// firstType is the first non-empty type, CakePHP's current($types).
func firstType(types []string) string {
	for _, t := range types {
		if t != "" {
			return t
		}
	}
	return ""
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
