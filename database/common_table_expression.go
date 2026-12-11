package database

import (
	"fmt"
	"reflect"
	"strings"
)

// CTEQueryFunc builds the query of a common table expression when it is
// set, as CakePHP's closure passed to query(); returning nil is an error.
type CTEQueryFunc = func() Expression

// CommonTableExpression is one definition of a WITH clause,
// `name(field, ...) AS [NOT] [MATERIALIZED] (query)`: CakePHP's
// CommonTableExpression. Recursive marks the definition so that the query
// writes WITH RECURSIVE (the query builder reads it with IsRecursive).
//
// The name and string fields are written into the SQL unquoted, so they
// must be plain words (letters, digits and "_"); an IdentifierExpression
// field is the caller's SQL. Errors are kept and returned by SQL and Err,
// so calls chain.
type CommonTableExpression struct {
	name         *IdentifierExpression
	fields       []*IdentifierExpression
	query        Expression
	materialized string
	recursive    bool
	err          error
}

// NewCommonTableExpression returns a common table expression named name
// ("" to name it later) with query, an Expression, a CTEQueryFunc, or nil
// to set it later.
func NewCommonTableExpression(name string, query any) *CommonTableExpression {
	c := (&CommonTableExpression{}).Name(name)
	if query != nil {
		c.Query(query)
	}
	return c
}

// Err returns the first error found while building c.
func (c *CommonTableExpression) Err() error { return c.err }

func (c *CommonTableExpression) fail(err error) {
	if err != nil && c.err == nil {
		c.err = err
	}
}

// Name sets the name the rest of the statement refers to c by, and
// returns c.
func (c *CommonTableExpression) Name(name string) *CommonTableExpression {
	if name != "" {
		c.fail(ensurePlainWord("name", name))
	}
	c.name = NewIdentifierExpression(name)
	return c
}

// Query sets the query that defines c, an Expression or a CTEQueryFunc
// called now, and returns c.
func (c *CommonTableExpression) Query(query any) *CommonTableExpression {
	if fn, ok := query.(CTEQueryFunc); ok {
		e := fn()
		if isNilExpression(e) {
			c.fail(fmt.Errorf("%w: the func passed to Query must return an Expression", ErrInvalidExpression))
			return c
		}
		query = e
	}
	switch q := query.(type) {
	case Expression:
		if isNilExpression(q) {
			c.fail(fmt.Errorf("%w: a common table expression query must not be nil", ErrInvalidExpression))
			return c
		}
		c.query = q
	default:
		c.fail(fmt.Errorf("%w: a common table expression query must be an Expression or a CTEQueryFunc, got %T", ErrInvalidExpression, query))
	}
	return c
}

// Field adds column names to c, a string, an *IdentifierExpression, or a
// list of them ([]string or []any), and returns c.
func (c *CommonTableExpression) Field(fields any) *CommonTableExpression {
	var items []any
	switch f := fields.(type) {
	case string, *IdentifierExpression:
		items = []any{f}
	case []string:
		for _, s := range f {
			items = append(items, s)
		}
	case []*IdentifierExpression:
		for _, e := range f {
			items = append(items, e)
		}
	case []any:
		items = f
	default:
		c.fail(fmt.Errorf("%w: a common table expression field must be a string, an IdentifierExpression or a list, got %T", ErrInvalidExpression, fields))
		return c
	}
	added := make([]*IdentifierExpression, 0, len(items))
	for _, item := range items {
		switch item := item.(type) {
		case string:
			if err := ensurePlainWord("field", item); err != nil {
				c.fail(err)
				return c
			}
			added = append(added, NewIdentifierExpression(item))
		case *IdentifierExpression:
			if item == nil {
				c.fail(fmt.Errorf("%w: a common table expression field must not be nil", ErrInvalidExpression))
				return c
			}
			added = append(added, item)
		default:
			c.fail(fmt.Errorf("%w: a common table expression field must be a string or an IdentifierExpression, got %T", ErrInvalidExpression, item))
			return c
		}
	}
	c.fields = append(c.fields, added...)
	return c
}

// Materialized makes c MATERIALIZED and returns c.
func (c *CommonTableExpression) Materialized() *CommonTableExpression {
	c.materialized = "MATERIALIZED"
	return c
}

// NotMaterialized makes c NOT MATERIALIZED and returns c.
func (c *CommonTableExpression) NotMaterialized() *CommonTableExpression {
	c.materialized = "NOT MATERIALIZED"
	return c
}

// Recursive marks c as recursive and returns c.
func (c *CommonTableExpression) Recursive() *CommonTableExpression {
	c.recursive = true
	return c
}

// IsRecursive reports whether c is recursive.
func (c *CommonTableExpression) IsRecursive() bool { return c.recursive }

// SQL writes `name(fields) AS [materialized ](query)`; a query not set yet
// gives empty parentheses, as CakePHP's.
func (c *CommonTableExpression) SQL(b *ValueBinder) (string, error) {
	if c.err != nil {
		return "", c.err
	}
	var sb strings.Builder
	name, err := c.name.SQL(b)
	if err != nil {
		return "", err
	}
	sb.WriteString(name)
	if len(c.fields) > 0 {
		parts := make([]string, len(c.fields))
		for i, f := range c.fields {
			if parts[i], err = f.SQL(b); err != nil {
				return "", err
			}
		}
		sb.WriteString("(" + strings.Join(parts, ", ") + ")")
	}
	sb.WriteString(" AS ")
	if c.materialized != "" {
		sb.WriteString(c.materialized + " ")
	}
	query := ""
	if c.query != nil {
		if query, err = c.query.SQL(b); err != nil {
			return "", err
		}
	}
	sb.WriteString("(" + query + ")")
	return sb.String(), nil
}

// Traverse visits the name, each field and the query (descending into it).
func (c *CommonTableExpression) Traverse(visit func(Expression)) {
	visit(c.name)
	for _, f := range c.fields {
		visit(f)
		f.Traverse(visit)
	}
	if c.query != nil {
		visit(c.query)
		c.query.Traverse(visit)
	}
}

// Clone returns a copy of c whose name, fields and query are copies.
func (c *CommonTableExpression) Clone() Expression {
	d := &CommonTableExpression{
		name:         c.name.Clone().(*IdentifierExpression),
		materialized: c.materialized,
		recursive:    c.recursive,
		err:          c.err,
	}
	if c.fields != nil {
		d.fields = make([]*IdentifierExpression, len(c.fields))
		for i, f := range c.fields {
			d.fields[i] = f.Clone().(*IdentifierExpression)
		}
	}
	if c.query != nil {
		d.query = c.query.Clone()
	}
	return d
}

// isNilExpression reports whether e is nil or a nil pointer in the
// interface, which would panic when compiled.
func isNilExpression(e Expression) bool {
	if e == nil {
		return true
	}
	v := reflect.ValueOf(e)
	return v.Kind() == reflect.Pointer && v.IsNil()
}
