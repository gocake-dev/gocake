package database

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"maps"
	"reflect"
	"slices"
)

// TypedValue is an argument of Execute or Query that is converted by a
// database type before it is sent, as the $types of CakePHP's
// Connection::execute($sql, $params, $types) cast each parameter. Build it
// with Typed.
type TypedValue struct {
	// Value is the Go value, a time.Time for "date" say.
	Value any
	// Type names the type it is converted with, as BuildType names them;
	// a name nothing is mapped to converts as a string, as TypeFactory
	// does.
	Type string
}

// Typed returns an argument of Execute or Query that is sent as
// BuildType(typeName).ToDatabase(value) converts it:
// c.Query(ctx, "SELECT * FROM posts WHERE published = ?", database.Typed(day, "date")).
func Typed(value any, typeName string) TypedValue {
	return TypedValue{Value: value, Type: typeName}
}

// castArgs replaces each TypedValue of args by its database value for d.
// The slice is copied only when one is found.
func castArgs(args []any, d Driver) ([]any, error) {
	var out []any
	for i, a := range args {
		tv, ok := a.(TypedValue)
		if !ok {
			continue
		}
		if out == nil {
			out = slices.Clone(args)
		}
		v, err := Binding{Param: "?", Value: tv.Value, Type: tv.Type}.databaseValue(d, BuildType)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	if out == nil {
		return args, nil
	}
	return out, nil
}

// Insert inserts one row into table, Connection::insert: values maps
// column to value, and types names the type a column's value is bound
// with. The columns are written in name order (a Go map has none of its
// own), so types are given by column, never by position. An empty values
// is ErrEmptyInsert.
func (c *Connection) Insert(ctx context.Context, table string, values map[string]any, types map[string]string) (sql.Result, error) {
	columns := slices.Sorted(maps.Keys(values))
	cols := make([]any, len(columns))
	for i, name := range columns {
		cols[i] = name
	}
	q := c.InsertQuery(table).Insert(cols...)
	if len(types) > 0 {
		q.Types(types)
	}
	return q.Values(values).Execute(ctx)
}

// Update sets values on the rows of table that match conditions,
// Connection::update. conditions takes what UpdateQuery.Where takes; nil
// updates every row. types names the type of a column, for the values and
// the conditions alike.
func (c *Connection) Update(ctx context.Context, table string, values map[string]any, conditions any, types map[string]string) (sql.Result, error) {
	q := c.UpdateQuery(table)
	if len(values) > 0 {
		q.SetValues(values, types)
	}
	return q.Where(conditions, types).Execute(ctx)
}

// Delete deletes the rows of table that match conditions,
// Connection::delete. conditions takes what DeleteQuery.Where takes; nil
// deletes every row. types names the type of a column in the conditions.
func (c *Connection) Delete(ctx context.Context, table string, conditions any, types map[string]string) (sql.Result, error) {
	return c.DeleteQuery(table).Where(conditions, types).Execute(ctx)
}

// resolveValuers evaluates each Valuer once; checkText and database/sql then use
// that same checked value. Driver conversion failures retain their cause.
func resolveValuers(args []any) ([]any, error) {
	var out []any
	for i, arg := range args {
		rv := reflect.ValueOf(arg)
		for rv.IsValid() && rv.Kind() == reflect.Pointer && !rv.IsNil() && !rv.Type().Implements(reflect.TypeFor[driver.Valuer]()) {
			rv = rv.Elem()
		}
		if !rv.IsValid() || !rv.CanInterface() {
			continue
		}
		valuer, ok := rv.Interface().(driver.Valuer)
		if !ok {
			continue
		}
		value, err := driver.DefaultParameterConverter.ConvertValue(valuer)
		if err != nil {
			return nil, err
		}
		if out == nil {
			out = slices.Clone(args)
		}
		out[i] = value
	}
	if out == nil {
		return args, nil
	}
	return out, nil
}
