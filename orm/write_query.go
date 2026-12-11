package orm

import (
	"context"

	"github.com/gocake-dev/gocake/database"
)

// queryTypes returns the names of the table's column types by plain and
// by aliased name ("title" and "Articles.title"), CommonQueryTrait::
// addDefaultTypes: the default types the table's queries bind values
// with. CakePHP's third form, "Articles__title", names a selected field;
// gocake types those from the entity's targets instead. It also returns
// the queries' type builder, which builds the date-time types in the
// connection's session zone (columnTypes.buildType).
func (t *Table[E]) queryTypes(ctx context.Context) (map[string]string, func(string) database.Type, error) {
	types, err := t.columnTypes(ctx)
	if err != nil {
		return nil, nil, err
	}
	names := make(map[string]string, 2*len(types.types))
	for column, typ := range types.types {
		names[column] = typ.Name()
		names[t.alias+"."+column] = typ.Name()
	}
	return names, types.buildType, nil
}

// InsertQuery returns an INSERT into the table on its connection,
// Table::insertQuery: the database query with the table's column types
// as its default types, so that each value is bound as its column's
// type (a time.Time as the column's date-time text). It runs no rules,
// callbacks or validation; Save does.
//
//	res, err := q.Insert("title").Values(map[string]any{"title": "First"}).Execute(ctx)
func (t *Table[E]) InsertQuery(ctx context.Context) (*database.InsertQuery, error) {
	conn, err := t.Connection()
	if err != nil {
		return nil, err
	}
	types, build, err := t.queryTypes(ctx)
	if err != nil {
		return nil, err
	}
	return conn.InsertQuery(t.table).SetDefaultTypes(types).SetTypeBuilder(build), nil
}

// UpdateQuery returns an UPDATE of the table on its connection,
// Table::updateQuery, with the table's column types as its default
// types; UpdateAll is the short form. Update replaces the table (a
// database.Expression such as "articles, authors" for MySQL's
// multi-table UPDATE).
func (t *Table[E]) UpdateQuery(ctx context.Context) (*database.UpdateQuery, error) {
	conn, err := t.Connection()
	if err != nil {
		return nil, err
	}
	types, build, err := t.queryTypes(ctx)
	if err != nil {
		return nil, err
	}
	return conn.UpdateQuery(t.table).SetDefaultTypes(types).SetTypeBuilder(build), nil
}

// DeleteQuery returns a DELETE from the table on its connection,
// Table::deleteQuery, with the table's column types as its default
// types; DeleteAll is the short form. The table is read under its alias
// (ORM DeleteQuery::sql's from([alias => table])), which the database
// query drops when it writes the SQL, together with the "Alias." prefix
// of the fields in the conditions.
func (t *Table[E]) DeleteQuery(ctx context.Context) (*database.DeleteQuery, error) {
	conn, err := t.Connection()
	if err != nil {
		return nil, err
	}
	types, build, err := t.queryTypes(ctx)
	if err != nil {
		return nil, err
	}
	return conn.DeleteQuery("").FromAs(t.alias, t.table).SetDefaultTypes(types).SetTypeBuilder(build), nil
}
