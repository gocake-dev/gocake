package schema

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// CreateSQL returns the statements that create the table on conn's
// database: CREATE TABLE with its columns and constraints, then the
// statements its dialect writes separately (SQLite's and PostgreSQL's
// CREATE INDEX, PostgreSQL's column comments).
func (t *TableSchema) CreateSQL(conn *database.Connection) ([]string, error) {
	d, err := NewDialect(conn)
	if err != nil {
		return nil, err
	}
	columns := make([]string, 0, len(t.columnNames))
	for _, name := range t.columnNames {
		sql, err := d.ColumnSQL(t, name)
		if err != nil {
			return nil, err
		}
		columns = append(columns, sql)
	}
	constraints := make([]string, 0, len(t.constNames))
	for _, name := range t.constNames {
		sql, err := d.ConstraintSQL(t, name)
		if err != nil {
			return nil, err
		}
		constraints = append(constraints, sql)
	}
	indexes := make([]string, 0, len(t.indexNames))
	for _, name := range t.indexNames {
		sql, err := d.IndexSQL(t, name)
		if err != nil {
			return nil, err
		}
		indexes = append(indexes, sql)
	}
	return d.CreateTableSQL(t, columns, constraints, indexes)
}

// DropSQL returns the statements that drop the table on conn's database.
func (t *TableSchema) DropSQL(conn *database.Connection) ([]string, error) {
	d, err := NewDialect(conn)
	if err != nil {
		return nil, err
	}
	return d.DropTableSQL(t), nil
}

// TruncateSQL returns the statements that empty the table on conn's
// database and restart its auto-increment counter. On SQLite it asks the
// database whether there are counters to reset.
func (t *TableSchema) TruncateSQL(ctx context.Context, conn *database.Connection) ([]string, error) {
	d, err := NewDialect(conn)
	if err != nil {
		return nil, err
	}
	return d.TruncateTableSQL(ctx, t)
}

// AddConstraintSQL returns the ALTER TABLE statements that add the table's
// foreign keys to an existing table. SQLite cannot alter constraints, so
// there it returns none.
func (t *TableSchema) AddConstraintSQL(conn *database.Connection) ([]string, error) {
	d, err := NewDialect(conn)
	if err != nil {
		return nil, err
	}
	return d.AddConstraintSQL(t)
}

// DropConstraintSQL returns the ALTER TABLE statements that drop the
// table's foreign keys. SQLite cannot alter constraints, so there it
// returns none.
func (t *TableSchema) DropConstraintSQL(conn *database.Connection) ([]string, error) {
	d, err := NewDialect(conn)
	if err != nil {
		return nil, err
	}
	return d.DropConstraintSQL(t), nil
}

// sqlColumn returns a copy of the named column as the dialects write it
// (CakePHP's Column::toArray): a datetime or timestamp with a precision
// above zero is its fractional type.
func (t *TableSchema) sqlColumn(name string) (Column, error) {
	out, err := t.Column(name)
	if err != nil {
		return Column{}, err
	}
	out.Name = name
	if out.Precision != nil && *out.Precision > 0 {
		switch out.Type {
		case TypeTimestamp:
			out.Type = TypeTimestampFractional
		case TypeDatetime:
			out.Type = TypeDatetimeFractional
		}
	}
	return out, nil
}

// primaryKeyIs reports whether the table's primary key is exactly the named
// column.
func (t *TableSchema) primaryKeyIs(name string) bool {
	return slices.Equal(t.PrimaryKey(), []string{name})
}

// foreignKeys returns the table's foreign keys in order.
func (t *TableSchema) foreignKeys() []*ForeignKey {
	var out []*ForeignKey
	for _, name := range t.constNames {
		if fk, ok := t.constraints[name].(*ForeignKey); ok {
			out = append(out, fk)
		}
	}
	return out
}

// autoIncrementTypes are the column types that may auto-increment.
var autoIncrementTypes = []string{TypeTinyInteger, TypeSmallInteger, TypeInteger, TypeBigInteger}

// foreignOnClause writes a referential action as SQL
// (SchemaDialect::_foreignOnClause).
func foreignOnClause(on string) (string, error) {
	switch on {
	case ActionSetNull:
		return "SET NULL", nil
	case ActionSetDefault:
		return "SET DEFAULT", nil
	case ActionCascade:
		return "CASCADE", nil
	case ActionRestrict:
		return "RESTRICT", nil
	case ActionNoAction:
		return "NO ACTION", nil
	}
	return "", fmt.Errorf("%w: invalid value for \"on\": %s", ErrSchema, on)
}

// quoteList quotes each name and joins them with ", ".
func quoteList(driver database.Driver, names []string) string {
	quoted := make([]string, len(names))
	for i, name := range names {
		quoted[i] = driver.QuoteIdentifier(name)
	}
	return strings.Join(quoted, ", ")
}

// referencesSQL writes a foreign key's REFERENCES clause and its actions:
// `REFERENCES "t" ("id") ON UPDATE x ON DELETE y`.
func referencesSQL(driver database.Driver, fk *ForeignKey) (string, error) {
	update, err := foreignOnClause(fk.Update)
	if err != nil {
		return "", err
	}
	del, err := foreignOnClause(fk.Delete)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("REFERENCES %s (%s) ON UPDATE %s ON DELETE %s",
		driver.QuoteIdentifier(fk.ReferencedTable), quoteList(driver, fk.ReferencedColumns), update, del), nil
}

// addForeignKeysSQL writes `ALTER TABLE t ADD <constraint>;` for each
// foreign key, with the dialect's ConstraintSQL.
func addForeignKeysSQL(d Dialect, driver database.Driver, t *TableSchema) ([]string, error) {
	var out []string
	for _, fk := range t.foreignKeys() {
		sql, err := d.ConstraintSQL(t, fk.Name)
		if err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("ALTER TABLE %s ADD %s;", driver.QuoteIdentifier(t.name), sql))
	}
	return out, nil
}

// dropForeignKeysSQL writes `ALTER TABLE t DROP <clause> name;` for each
// foreign key.
func dropForeignKeysSQL(driver database.Driver, t *TableSchema, clause string) []string {
	var out []string
	for _, fk := range t.foreignKeys() {
		out = append(out, fmt.Sprintf("ALTER TABLE %s DROP %s %s;",
			driver.QuoteIdentifier(t.name), clause, driver.QuoteIdentifier(fk.Name)))
	}
	return out
}
