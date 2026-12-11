package database

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
)

// RowDecorator changes one row of a SelectQuery's results, CakePHP's
// closure given to decorateResults: it receives the row (a map of column
// to value, already converted through the select type map) and returns the
// row to keep. An error stops All and is returned by it.
type RowDecorator func(row map[string]any) (map[string]any, error)

// selectResults is the typed-results state of a SelectQuery: the select
// type map, whether results are cast, the decorators, and All's cached
// rows with the statement they came from. The query's type map is
// queryCommon's.
type selectResults struct {
	selectTypeMap *TypeMap
	castDisabled  bool
	decorators    []RowDecorator
	cached        *cachedResults
}

// cachedResults is what All last returned and what it ran to get it.
type cachedResults struct {
	sql         string
	args        []any
	selectTypes map[string]string
	cast        bool
	rows        []map[string]any
}

// TypeMap returns the query's type map, TypeMapTrait::getTypeMap: the
// types of fields that conditions added from now on convert their values
// with (the defaults are usually the columns of the tables read).
func (q *SelectQuery) TypeMap() *TypeMap { return q.queryTypeMap() }

// SetTypeMap replaces the query's type map (nil for an empty one),
// TypeMapTrait::setTypeMap. Conditions added before keep the map they
// were given.
func (q *SelectQuery) SetTypeMap(m *TypeMap) *SelectQuery {
	q.setTypeMap(m)
	return q
}

// SetDefaultTypes sets the default types of the query's type map,
// TypeMapTrait::setDefaultTypes. The query gets a new map, so conditions
// added before (and clones made before) are not changed: set the defaults
// first.
func (q *SelectQuery) SetDefaultTypes(types map[string]string) *SelectQuery {
	q.setDefaultTypes(types)
	return q
}

// DefaultTypes returns a copy of the default types of the query's type
// map, TypeMapTrait::getDefaultTypes.
func (q *SelectQuery) DefaultTypes() map[string]string { return q.defaultTypes() }

// SetTypeBuilder sets the function that builds, by name, the types the
// query's bound values are converted with when it runs; nil means
// BuildType. The ORM gives its queries one whose date-time types write
// in the connection's session zone. A subquery's values are bound by
// the query that runs it, with that query's builder.
func (q *SelectQuery) SetTypeBuilder(build func(name string) Type) *SelectQuery {
	q.typeBuilder = build
	return q
}

// SelectTypeMap returns the map of selected fields (by alias) to the types
// All converts their values with, SelectQuery::getSelectTypeMap.
func (q *SelectQuery) SelectTypeMap() *TypeMap {
	if q.selectTypeMap == nil {
		q.selectTypeMap = NewTypeMap(nil)
	}
	return q.selectTypeMap
}

// SetSelectTypeMap replaces the select type map (nil for an empty one),
// SelectQuery::setSelectTypeMap; CakePHP's array form is
// NewTypeMap(types).
func (q *SelectQuery) SetSelectTypeMap(m *TypeMap) *SelectQuery {
	q.selectTypeMap = m
	return q
}

// DisableResultsCasting makes All return the values as the driver reads
// them, without the select type map, SelectQuery::disableResultsCasting.
func (q *SelectQuery) DisableResultsCasting() *SelectQuery {
	q.castDisabled = true
	return q
}

// EnableResultsCasting makes All convert values through the select type
// map again (the default), SelectQuery::enableResultsCasting.
func (q *SelectQuery) EnableResultsCasting() *SelectQuery {
	q.castDisabled = false
	return q
}

// ResultsCastingEnabled reports whether All converts values through the
// select type map, SelectQuery::isResultsCastingEnabled.
func (q *SelectQuery) ResultsCastingEnabled() bool { return !q.castDisabled }

// DecorateResults adds fn to the decorators every row goes through, after
// the type conversion and in the order they were added,
// SelectQuery::decorateResults. overwrite removes the decorators added
// before; a nil fn adds nothing (with overwrite: removes them all).
func (q *SelectQuery) DecorateResults(fn RowDecorator, overwrite bool) *SelectQuery {
	q.cached = nil
	if overwrite {
		q.decorators = nil
	}
	if fn != nil {
		q.decorators = append(q.decorators, fn)
	}
	return q
}

// ResultDecorators returns a copy of the decorators,
// SelectQuery::getResultDecorators.
func (q *SelectQuery) ResultDecorators() []RowDecorator { return slices.Clone(q.decorators) }

// All runs the query and returns its rows, each a map of selected field
// (alias) to value, converted through the select type map unless casting
// is disabled and then passed through the decorators, SelectQuery::all.
// The rows are kept: a second call returns them without running the query
// again, unless the query changed since (its SQL, values, select types or
// casting; a decorator added). Each call returns copies of the rows. Values of fields without a type are what
// the driver reads, with text read as bytes returned as string.
func (q *SelectQuery) All(ctx context.Context) ([]map[string]any, error) {
	query, args, err := q.Statement()
	if err != nil {
		return nil, err
	}
	selectTypes := q.SelectTypeMap().ToMap()
	if c := q.cached; c != nil && c.sql == query && c.cast == !q.castDisabled &&
		reflect.DeepEqual(c.args, args) && maps.Equal(c.selectTypes, selectTypes) {
		return copyRows(c.rows), nil
	}
	stmt, err := q.execute(ctx, query, args, selectTypes)
	if err != nil {
		return nil, err
	}
	out, err := stmt.FetchAllAssoc()
	if err != nil {
		return nil, err
	}
	q.cached = &cachedResults{sql: query, args: args, selectTypes: selectTypes, cast: !q.castDisabled, rows: out}
	return copyRows(out), nil
}

// copyRows copies the list and each row, so that a caller changing what
// All returned does not change the rows it keeps.
func copyRows(rows []map[string]any) []map[string]any {
	out := make([]map[string]any, len(rows))
	for i, row := range rows {
		out[i] = maps.Clone(row)
	}
	return out
}

// fieldConversion is one type and the fields converted through it.
type fieldConversion struct {
	typ    Type
	fields []string
}

// newFieldTypeConverter is CakePHP's FieldTypeConverter: a decorator that
// converts each field of the select type map through its type's ToGo
// (ManyToGo for a BatchCaster). Type names nothing is mapped to, and
// types that need no conversion (OptionalConverter), are skipped. Fields
// a row does not have are left out (PHP converts a null for them, with a
// warning).
func newFieldTypeConverter(selectTypes map[string]string, d Driver) RowDecorator {
	byType := map[string]*fieldConversion{}
	for _, field := range slices.Sorted(maps.Keys(selectTypes)) {
		name := selectTypes[field]
		if !HasType(name) {
			continue
		}
		t := BuildType(name)
		if o, ok := t.(OptionalConverter); ok && !o.RequiresToGoCast() {
			continue
		}
		if byType[name] == nil {
			byType[name] = &fieldConversion{typ: t}
		}
		byType[name].fields = append(byType[name].fields, field)
	}
	conversions := make([]*fieldConversion, 0, len(byType))
	for _, name := range slices.Sorted(maps.Keys(byType)) {
		conversions = append(conversions, byType[name])
	}
	return func(row map[string]any) (map[string]any, error) {
		for _, c := range conversions {
			if b, ok := c.typ.(BatchCaster); ok {
				if err := b.ManyToGo(row, c.fields, d); err != nil {
					return nil, err
				}
				continue
			}
			for _, field := range c.fields {
				v, ok := row[field]
				if !ok {
					continue
				}
				converted, err := c.typ.ToGo(v, d)
				if err != nil {
					return nil, fmt.Errorf("database: converting field %s: %w", field, err)
				}
				row[field] = converted
			}
		}
		return row, nil
	}
}
