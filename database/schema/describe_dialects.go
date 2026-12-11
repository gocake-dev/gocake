package schema

import (
	"context"
	"fmt"
	"slices"
)

// The methods every dialect shares, written once in describe.go.

// Describe returns the TableSchema of a table, read from the database.
func (d *SqliteDialect) Describe(ctx context.Context, table string) (*TableSchema, error) {
	return describe(ctx, d, table)
}

// Describe returns the TableSchema of a table, read from the database.
func (d *MysqlDialect) Describe(ctx context.Context, table string) (*TableSchema, error) {
	return describe(ctx, d, table)
}

// Describe returns the TableSchema of a table, read from the database.
func (d *PostgresDialect) Describe(ctx context.Context, table string) (*TableSchema, error) {
	return describe(ctx, d, table)
}

// HasColumn reports whether the table has a column of that exact name. A
// missing table is false with no error.
func (d *SqliteDialect) HasColumn(ctx context.Context, table, column string) (bool, error) {
	return hasColumn(ctx, d, table, column)
}

// HasColumn reports whether the table has a column of that exact name. A
// missing table is false with no error.
func (d *MysqlDialect) HasColumn(ctx context.Context, table, column string) (bool, error) {
	return hasColumn(ctx, d, table, column)
}

// HasColumn reports whether the table has a column of that exact name. A
// missing table is false with no error.
func (d *PostgresDialect) HasColumn(ctx context.Context, table, column string) (bool, error) {
	return hasColumn(ctx, d, table, column)
}

// HasIndex reports whether the table has an index (or key) on exactly these
// columns, in this order, or, when columns is empty, one of that name. With
// both, the index on the columns must also have the name.
func (d *SqliteDialect) HasIndex(ctx context.Context, table string, columns []string, name string) (bool, error) {
	return hasIndexOf(ctx, d, table, columns, name)
}

// HasIndex reports whether the table has an index (or key) on exactly these
// columns, in this order, or, when columns is empty, one of that name. With
// both, the index on the columns must also have the name.
func (d *MysqlDialect) HasIndex(ctx context.Context, table string, columns []string, name string) (bool, error) {
	return hasIndexOf(ctx, d, table, columns, name)
}

// HasIndex reports whether the table has an index (or key, or primary key
// constraint name) on exactly these columns, in this order, or, when
// columns is empty, one of that name. With both, the index on the columns
// must also have the name.
func (d *PostgresDialect) HasIndex(ctx context.Context, table string, columns []string, name string) (bool, error) {
	return hasIndexOf(ctx, d, table, columns, name)
}

// HasForeignKey reports whether the table has a foreign key on exactly these
// columns, or, when columns is empty, one of that name. With both, the key
// on the columns must also have the name.
func (d *SqliteDialect) HasForeignKey(ctx context.Context, table string, columns []string, name string) (bool, error) {
	return hasForeignKey(ctx, d, table, columns, name)
}

// HasForeignKey reports whether the table has a foreign key on exactly these
// columns, or, when columns is empty, one of that name. With both, the key
// on the columns must also have the name.
func (d *MysqlDialect) HasForeignKey(ctx context.Context, table string, columns []string, name string) (bool, error) {
	return hasForeignKey(ctx, d, table, columns, name)
}

// HasForeignKey reports whether the table has a foreign key on exactly these
// columns, or, when columns is empty, one of that name. With both, the key
// on the columns must also have the name.
func (d *PostgresDialect) HasForeignKey(ctx context.Context, table string, columns []string, name string) (bool, error) {
	return hasForeignKey(ctx, d, table, columns, name)
}

// DescribeOptions returns no options: SQLite reports none.
func (d *SqliteDialect) DescribeOptions(context.Context, string) (map[string]any, error) {
	return map[string]any{}, nil
}

// DescribeOptions returns no options: CakePHP reads none from PostgreSQL.
func (d *PostgresDialect) DescribeOptions(context.Context, string) (map[string]any, error) {
	return map[string]any{}, nil
}

// DescribeOptions returns a table's engine and collation. A "db.table" name
// reads them from that database.
func (d *MysqlDialect) DescribeOptions(ctx context.Context, table string) (_ map[string]any, err error) {
	defer wrapDescribeError(&err, "options", table)
	database, name := d.splitTableName(table)
	rows, err := queryRows(ctx, d.conn, "SHOW TABLE STATUS FROM "+d.driver.QuoteIdentifier(database)+" WHERE Name = ?", name)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, fmt.Errorf("no table %s", table)
	}
	return map[string]any{"engine": rows[0]["Engine"].String, "collation": rows[0]["Collation"].String}, nil
}

// HasTableIn reports whether a table or view of that exact name exists in
// another database of the server.
func (d *MysqlDialect) HasTableIn(ctx context.Context, database, table string) (bool, error) {
	tables, err := d.ListTablesIn(ctx, database)
	return slices.Contains(tables, table), err
}

// HasTableIn reports whether a table or view of that exact name exists in a
// schema.
func (d *PostgresDialect) HasTableIn(ctx context.Context, schema, table string) (bool, error) {
	tables, err := d.ListTablesIn(ctx, schema)
	return slices.Contains(tables, table), err
}
