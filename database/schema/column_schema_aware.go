package schema

import "github.com/gocake-dev/gocake/database"

// ColumnSchemaAware is a database.Type that declares and describes its own
// columns: CakePHP's ColumnSchemaAwareInterface. It lives here rather than
// in package database because its methods take a *TableSchema. A dialect
// consults it only for a type name mapped in the type factory
// (database.MappedType), and builds the type with database.BuildType.
type ColumnSchemaAware interface {
	// ColumnSQL writes the column's definition in a CREATE TABLE; ok
	// false leaves it to the dialect.
	ColumnSQL(t *TableSchema, column string, driver database.Driver) (sql string, ok bool, err error)
	// ConvertColumnDefinition turns a described column into the column
	// it reads as; ok false leaves it to the dialect. def carries the
	// database's type name (lower case) in Type, and the Length and
	// Precision written after it. The dialect then fills in the name,
	// nullability, default and the rest as for any column.
	ConvertColumnDefinition(def Column, driver database.Driver) (c Column, ok bool)
}

// columnSchemaAware returns the ColumnSchemaAware type mapped to name, if
// there is one (SchemaDialect::_getTypeSpecificColumnSql and
// _applyTypeSpecificColumnConversion).
func columnSchemaAware(name string) (ColumnSchemaAware, bool) {
	if _, ok := database.MappedType(name); !ok {
		return nil, false
	}
	aware, ok := database.BuildType(name).(ColumnSchemaAware)
	return aware, ok
}

// typeSpecificColumnSQL writes the named column through its type when the
// type is ColumnSchemaAware and writes it.
func typeSpecificColumnSQL(t *TableSchema, name string, driver database.Driver) (string, bool, error) {
	c, err := t.Column(name)
	if err != nil {
		return "", false, err
	}
	aware, ok := columnSchemaAware(c.Type)
	if !ok {
		return "", false, nil
	}
	return aware.ColumnSQL(t, name, driver)
}

// typeSpecificColumn converts a described column through the type mapped
// to the database's type name, when it is ColumnSchemaAware and converts it.
func typeSpecificColumn(dbType string, length, precision *int, driver database.Driver) (Column, bool) {
	aware, ok := columnSchemaAware(dbType)
	if !ok {
		return Column{}, false
	}
	return aware.ConvertColumnDefinition(Column{Type: dbType, Length: length, Precision: precision}, driver)
}
