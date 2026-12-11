package database

import "strings"

// Literal is an argument of a FunctionExpression written into the SQL as it
// is, CakePHP's `'field' => 'literal'` param: a column, a keyword or a number
// ("Articles.id", "DAY", "32"). It must come from code. Any other argument
// that is not an Expression is a value and is bound.
type Literal string

// functionParam is a bound argument: CakePHP's ['value' => .., 'type' => ..].
type functionParam struct {
	value any
	typ   string
}

// FunctionExpression is a call of a SQL function, NAME(arg, ...): CakePHP's
// FunctionExpression. Arguments are values (bound to ":param<n>"
// placeholders), Literal SQL, or Expressions (compiled in place; an
// IdentifierExpression for CakePHP's `'field' => 'identifier'`).
//
// An error (a name that is not a plain word) is kept and returned by SQL
// and Err, so calls can be chained.
type FunctionExpression struct {
	name        string
	params      []any
	conjunction string
	returnType  string
	err         error
}

// NewFunctionExpression returns name(params...). types[i] is the type of
// params[i] when it is a value ("" or missing for none); returnType is the
// type of the result ("" for "string").
func NewFunctionExpression(name string, params []any, types []string, returnType string) *FunctionExpression {
	if returnType == "" {
		returnType = "string"
	}
	f := &FunctionExpression{name: name, conjunction: ",", returnType: returnType}
	if err := ensureSimpleString("name", name); err != nil {
		f.err = err
	}
	return f.Add(params, types)
}

// Err returns the first error found while building f.
func (f *FunctionExpression) Err() error { return f.err }

// fail keeps err unless an earlier error is kept.
func (f *FunctionExpression) fail(err error) {
	if err != nil && f.err == nil {
		f.err = err
	}
}

// SetName sets the name of the function and returns f. "" leaves only the
// parenthesised arguments; any other name must be a plain word.
func (f *FunctionExpression) SetName(name string) *FunctionExpression {
	if name != "" {
		if err := ensureSimpleString("name", name); err != nil && f.err == nil {
			f.err = err
		}
	}
	f.name = name
	return f
}

// Name returns the name of the function.
func (f *FunctionExpression) Name() string { return f.name }

// SetConjunction sets what separates the arguments, upper-cased ("," by
// default; " AS" for CAST, " FROM" for EXTRACT), and returns f. A space
// is written after it.
func (f *FunctionExpression) SetConjunction(conjunction string) *FunctionExpression {
	f.conjunction = strings.ToUpper(conjunction)
	return f
}

// Conjunction returns what separates the arguments.
func (f *FunctionExpression) Conjunction() string { return f.conjunction }

// SetReturnType sets the type of the function's result and returns f.
func (f *FunctionExpression) SetReturnType(returnType string) *FunctionExpression {
	f.returnType = returnType
	return f
}

// ReturnType returns the type of the function's result.
func (f *FunctionExpression) ReturnType() string { return f.returnType }

// Add appends arguments, as NewFunctionExpression takes them, and returns f.
func (f *FunctionExpression) Add(params []any, types []string) *FunctionExpression {
	f.params = append(f.params, f.arguments(params, types)...)
	return f
}

// Prepend puts arguments before the others, in the order given, and
// returns f.
func (f *FunctionExpression) Prepend(params []any, types []string) *FunctionExpression {
	f.params = append(f.arguments(params, types), f.params...)
	return f
}

// arguments normalises params: a Literal becomes SQL text, an Expression is
// kept, a value of an ExpressionType becomes its Expression, anything else
// becomes a bound value with its type.
func (f *FunctionExpression) arguments(params []any, types []string) []any {
	out := make([]any, len(params))
	for i, p := range params {
		switch p := p.(type) {
		case Literal:
			out[i] = string(p)
		case Expression:
			out[i] = p
		default:
			typ := ""
			if i < len(types) {
				typ = types[i]
			}
			cast, err := castToExpression(p, typ)
			f.fail(err)
			if expr, ok := cast.(Expression); ok {
				out[i] = expr
				continue
			}
			out[i] = functionParam{value: cast, typ: typ}
		}
	}
	return out
}

// Count returns the number of arguments plus one for the name, as CakePHP.
func (f *FunctionExpression) Count() int { return 1 + len(f.params) }

// SQL writes NAME(arg<conjunction> arg ...), binding the values.
func (f *FunctionExpression) SQL(b *ValueBinder) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	parts, err := f.compileParams(b)
	if err != nil {
		return "", err
	}
	return f.name + "(" + strings.Join(parts, f.conjunction+" ") + ")", nil
}

// compileParams writes each argument: Literal SQL as is, an Expression
// compiled, a value bound to a ":param<n>" placeholder.
func (f *FunctionExpression) compileParams(b *ValueBinder) ([]string, error) {
	parts := make([]string, len(f.params))
	for i, p := range f.params {
		switch p := p.(type) {
		case string:
			parts[i] = p
		case Expression:
			sql, err := p.SQL(b)
			if err != nil {
				return nil, err
			}
			parts[i] = parenthesizeQuery(p, sql)
		case functionParam:
			placeholder := b.Placeholder("param")
			b.Bind(placeholder, p.value, p.typ)
			parts[i] = placeholder
		}
	}
	return parts, nil
}

// Traverse visits each argument that is an Expression, then its parts.
func (f *FunctionExpression) Traverse(visit func(Expression)) {
	for _, p := range f.params {
		if expr, ok := p.(Expression); ok {
			visit(expr)
			expr.Traverse(visit)
		}
	}
}

// Clone returns a copy of f whose Expression arguments are copies.
func (f *FunctionExpression) Clone() Expression {
	c := *f
	c.params = make([]any, len(f.params))
	for i, p := range f.params {
		c.params[i] = cloneOperand(p)
	}
	return &c
}
