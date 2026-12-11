package schema

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/gocake-dev/gocake/database"
)

// Dialect describes the tables of one connection and writes the SQL that
// declares them: CakePHP's SchemaDialect. NewDialect returns the one for a
// connection's driver.
//
// The *SQL methods that take a TableSchema and a name write one part of a
// CREATE TABLE; a name the table does not have is an error wrapping
// ErrSchema. TableSchema.CreateSQL and its siblings call them in order.
type Dialect interface {
	ListTables(ctx context.Context) ([]string, error)
	ListTablesWithoutViews(ctx context.Context) ([]string, error)
	DescribeColumns(ctx context.Context, table string) ([]Column, error)
	DescribeIndexes(ctx context.Context, table string) ([]Index, error)
	DescribeForeignKeys(ctx context.Context, table string) ([]ForeignKey, error)
	DescribeCheckConstraints(ctx context.Context, table string) ([]CheckConstraint, error)
	// DescribeOptions returns the table options the database reports
	// (MySQL's engine and collation; none elsewhere).
	DescribeOptions(ctx context.Context, table string) (map[string]any, error)
	// Describe builds the TableSchema of a table from the Describe*
	// methods. A table with no columns is an error wrapping ErrSchema.
	Describe(ctx context.Context, table string) (*TableSchema, error)
	HasTable(ctx context.Context, table string) (bool, error)
	HasColumn(ctx context.Context, table, column string) (bool, error)
	HasIndex(ctx context.Context, table string, columns []string, name string) (bool, error)
	HasForeignKey(ctx context.Context, table string, columns []string, name string) (bool, error)
	// ColumnDefinitionSQL writes a column as it is described, with no
	// table to consult.
	ColumnDefinitionSQL(c Column) (string, error)
	// ColumnSQL writes the named column of t, auto-incrementing it when it
	// alone is the integer primary key as the dialect requires. A column
	// whose type is mapped to a ColumnSchemaAware type is written by it.
	ColumnSQL(t *TableSchema, name string) (string, error)
	// ConstraintSQL writes the named constraint of t as a CREATE TABLE
	// line. SQLite writes "" for a lone INTEGER primary key, which its
	// column already declares.
	ConstraintSQL(t *TableSchema, name string) (string, error)
	// IndexSQL writes the named index of t: a CREATE TABLE line on MySQL,
	// a CREATE INDEX statement elsewhere.
	IndexSQL(t *TableSchema, name string) (string, error)
	// CreateTableSQL assembles the statements that create t from the
	// lines ColumnSQL, ConstraintSQL and IndexSQL wrote.
	CreateTableSQL(t *TableSchema, columns, constraints, indexes []string) ([]string, error)
	DropTableSQL(t *TableSchema) []string
	TruncateTableSQL(ctx context.Context, t *TableSchema) ([]string, error)
	AddConstraintSQL(t *TableSchema) ([]string, error)
	DropConstraintSQL(t *TableSchema) []string
}

// NewDialect returns the schema dialect of the connection's driver,
// Driver::schemaDialect. A driver without a dialect yet is an error
// wrapping ErrSchema.
func NewDialect(conn *database.Connection) (Dialect, error) {
	switch name := conn.Driver().Name(); name {
	case "Sqlite":
		return NewSqliteDialect(conn)
	case "Mysql":
		return NewMysqlDialect(conn)
	case "Postgres":
		return NewPostgresDialect(conn)
	default:
		return nil, fmt.Errorf("%w: no schema dialect for the %s driver yet", ErrSchema, name)
	}
}

var (
	_ Dialect = (*SqliteDialect)(nil)
	_ Dialect = (*MysqlDialect)(nil)
	_ Dialect = (*PostgresDialect)(nil)
)

// queryRows runs a query and returns every row as a map from column name to
// value, so that statements whose columns differ between server versions
// (MySQL's SHOW, PostgreSQL's catalogs) are read by name. Values arrive as
// database/sql converts them to strings: booleans read "true"/"false".
func queryRows(ctx context.Context, conn *database.Connection, query string, args ...any) ([]map[string]sql.NullString, error) {
	rows, err := conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names := rows.Columns()
	var out []map[string]sql.NullString
	for rows.Next() {
		values := make([]sql.NullString, len(names))
		dest := make([]any, len(names))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := make(map[string]sql.NullString, len(names))
		for i, name := range names {
			row[name] = values[i]
		}
		out = append(out, row)
	}
	return out, rows.Err()
}
