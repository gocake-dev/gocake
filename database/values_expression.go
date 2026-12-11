package database

import (
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ValuesExpression is the VALUES part of an INSERT, CakePHP's
// Database\Expression\ValuesExpression: rows keyed by column name, or a
// query whose rows are inserted instead (INSERT ... SELECT). A row may
// leave columns out (they are inserted as NULL) and may hold Expressions,
// written in parentheses; any other value is bound with its column's type.
// A column whose type is an ExpressionType has its values turned into that
// type's expressions.
type ValuesExpression struct {
	columns []any // names (strings) and Expressions
	rows    []map[string]any
	query   Expression
	typeMap *TypeMap
	casted  bool
	castErr error
}

// NewValuesExpression returns an empty VALUES for columns (strings or
// Expressions), its values typed by typeMap (nil for none).
func NewValuesExpression(columns []any, typeMap *TypeMap) *ValuesExpression {
	if typeMap == nil {
		typeMap = NewTypeMap(nil)
	}
	return &ValuesExpression{columns: append([]any(nil), columns...), typeMap: typeMap}
}

// Add adds a row (a map of column to value) or sets the query whose rows
// are inserted (any Expression, normally a SelectQuery). Rows and a query
// cannot be mixed: that is ErrInvalidQuery, as CakePHP's exception.
func (e *ValuesExpression) Add(values any) error {
	switch v := values.(type) {
	case map[string]any:
		if e.query != nil {
			return fmt.Errorf("%w: you cannot mix subqueries and array values in inserts", ErrInvalidQuery)
		}
		e.rows = append(e.rows, maps.Clone(v))
		e.casted = false
	case Expression:
		if len(e.rows) > 0 {
			return fmt.Errorf("%w: you cannot mix subqueries and array values in inserts", ErrInvalidQuery)
		}
		e.query = v
	default:
		return fmt.Errorf("%w: insert values must be a map of column to value or a query, got %T", ErrInvalidQuery, values)
	}
	return nil
}

// SetColumns replaces the columns.
func (e *ValuesExpression) SetColumns(columns []any) *ValuesExpression {
	e.columns = append([]any(nil), columns...)
	e.casted = false
	return e
}

// Columns returns the columns.
func (e *ValuesExpression) Columns() []any { return append([]any(nil), e.columns...) }

// SetValues replaces the rows.
func (e *ValuesExpression) SetValues(rows []map[string]any) *ValuesExpression {
	e.rows = make([]map[string]any, len(rows))
	for i, r := range rows {
		e.rows[i] = maps.Clone(r)
	}
	e.casted = false
	return e
}

// Values returns the rows, with the values of ExpressionType columns
// turned into their expressions (getValues), and the first error doing so.
func (e *ValuesExpression) Values() ([]map[string]any, error) {
	e.processExpressions()
	return e.rows, e.castErr
}

// SetQuery sets the query whose rows are inserted.
func (e *ValuesExpression) SetQuery(q Expression) *ValuesExpression {
	e.query = q
	return e
}

// Query returns the query whose rows are inserted, nil for none.
func (e *ValuesExpression) Query() Expression { return e.query }

// TypeMap returns the types of the columns.
func (e *ValuesExpression) TypeMap() *TypeMap { return e.typeMap }

// SetTypeMap replaces the types of the columns.
func (e *ValuesExpression) SetTypeMap(m *TypeMap) *ValuesExpression {
	e.typeMap = m
	e.casted = false
	return e
}

// columnNames returns the columns as row keys; an Expression column has
// none (PHP cannot key an array by an object either).
func (e *ValuesExpression) columnNames() ([]string, error) {
	names := make([]string, len(e.columns))
	for i, c := range e.columns {
		s, ok := c.(string)
		if !ok {
			return nil, fmt.Errorf("%w: rows of values need named columns, column %d is a %T", ErrInvalidQuery, i, c)
		}
		names[i] = strings.Trim(s, "`[]\"")
	}
	return names, nil
}

// SQL returns " VALUES (...), (...)" with each value bound, or " " and the
// query's SQL; "" when there is neither.
func (e *ValuesExpression) SQL(b *ValueBinder) (string, error) {
	if len(e.rows) == 0 && e.query == nil {
		return "", nil
	}
	if e.query != nil {
		sql, err := e.query.SQL(b)
		if err != nil {
			return "", err
		}
		return " " + sql, nil
	}
	columns, err := e.columnNames()
	if err != nil {
		return "", err
	}
	if e.processExpressions(); e.castErr != nil {
		return "", e.castErr
	}
	rows := make([]string, len(e.rows))
	for i, row := range e.rows {
		values := make([]string, len(columns))
		for j, c := range columns {
			if x, ok := row[c].(Expression); ok {
				sql, err := x.SQL(b)
				if err != nil {
					return "", err
				}
				values[j] = "(" + sql + ")"
				continue
			}
			p := b.Placeholder("c")
			b.Bind(p, row[c], e.typeMap.Type(c))
			values[j] = p
		}
		rows[i] = strings.Join(values, ", ")
	}
	return " VALUES (" + strings.Join(rows, "), (") + ")", nil
}

// processExpressions turns the values of ExpressionType columns into
// their expressions, once (_processExpressions); a column missing from a
// row is turned from nil, as PHP's undefined index is.
func (e *ValuesExpression) processExpressions() {
	if e.casted {
		return
	}
	e.casted = true
	columns, err := e.columnNames()
	if err != nil {
		return
	}
	for _, c := range columns {
		typ := e.typeMap.Type(c)
		if typ == "" {
			continue
		}
		if _, ok := BuildType(strings.ReplaceAll(typ, "[]", "")).(ExpressionType); !ok {
			continue
		}
		for _, row := range e.rows {
			if _, done := row[c].(Expression); done {
				continue
			}
			v, err := castToExpression(row[c], typ)
			if err != nil && e.castErr == nil {
				e.castErr = err
			}
			row[c] = v
		}
	}
}

// Traverse visits the Expressions in the rows (after turning typed values
// into expressions) and the query. CakePHP does not descend into the
// query; gocake does, as every gocake expression reaches its subqueries.
func (e *ValuesExpression) Traverse(visit func(Expression)) {
	if e.query != nil {
		visit(e.query)
		e.query.Traverse(visit)
		return
	}
	e.processExpressions()
	for _, row := range e.rows {
		for _, k := range slices.Sorted(maps.Keys(row)) {
			if x, ok := row[k].(Expression); ok {
				visit(x)
				x.Traverse(visit)
			}
		}
	}
}

// Clone returns a copy of e whose rows, Expressions, query and types are
// copies.
func (e *ValuesExpression) Clone() Expression {
	c := *e
	c.columns = make([]any, len(e.columns))
	for i, col := range e.columns {
		c.columns[i] = cloneOperand(col)
	}
	c.rows = make([]map[string]any, len(e.rows))
	for i, row := range e.rows {
		r := make(map[string]any, len(row))
		for k, v := range row {
			r[k] = cloneOperand(v)
		}
		c.rows[i] = r
	}
	if e.query != nil {
		c.query = e.query.Clone()
	}
	c.typeMap = e.typeMap.Clone()
	return &c
}
