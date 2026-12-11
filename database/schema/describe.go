package schema

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// describe builds the TableSchema of a table from what the dialect
// reports (SchemaDialect::describe): its columns, its indexes, with primary
// and unique keys as constraints, its foreign keys, check constraints and
// options. A "schema.table" name describes that table and names the
// TableSchema after the table alone. A table with no columns, which is how
// SQLite answers for a missing one, is an error wrapping ErrSchema, as is
// every other failure.
func describe(ctx context.Context, d Dialect, name string) (_ *TableSchema, err error) {
	defer wrapDescribeError(&err, "table", name)
	tableName := name
	if _, after, ok := strings.Cut(name, "."); ok {
		tableName = after
	}
	columns, err := d.DescribeColumns(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(columns) == 0 {
		return nil, fmt.Errorf("%w: cannot describe %s: it has 0 columns", ErrSchema, name)
	}
	table := NewTableSchema(tableName, columns...)
	indexes, err := d.DescribeIndexes(ctx, name)
	if err != nil {
		return nil, err
	}
	if err = addDescribedIndexes(table, indexes); err != nil {
		return nil, fmt.Errorf("describing %s: %w", name, err)
	}
	keys, err := d.DescribeForeignKeys(ctx, name)
	if err != nil {
		return nil, err
	}
	for _, fk := range keys {
		if err = table.AddConstraint(&fk); err != nil {
			return nil, fmt.Errorf("describing %s: %w", name, err)
		}
	}
	checks, err := d.DescribeCheckConstraints(ctx, name)
	if err != nil {
		return nil, err
	}
	for _, check := range checks {
		if err = table.AddConstraint(&check); err != nil {
			return nil, fmt.Errorf("describing %s: %w", name, err)
		}
	}
	options, err := d.DescribeOptions(ctx, name)
	if err != nil {
		return nil, err
	}
	if len(options) > 0 {
		table.SetOptions(options)
	}
	return table, nil
}

// addDescribedIndexes adds described indexes to a table: primary and unique
// keys as constraints, the others as indexes.
func addDescribedIndexes(table *TableSchema, indexes []Index) error {
	for _, idx := range indexes {
		var err error
		if idx.Type == ConstraintPrimary || idx.Type == ConstraintUnique {
			err = table.AddConstraint(&idx)
		} else {
			err = table.AddIndex(idx)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// missingTable answers a Has* question whose describe call failed: false
// with no error when the table does not exist (MySQL's SHOW fails on a
// missing table where SQLite and PostgreSQL answer nothing), the describe
// error otherwise. A qualified name is looked up in its own database or
// schema ("main" is SQLite's only one).
func missingTable(ctx context.Context, d Dialect, table string, err error) (bool, error) {
	var exists bool
	var herr error
	qualifier, name, qualified := strings.Cut(table, ".")
	switch in, ok := d.(interface {
		HasTableIn(ctx context.Context, schema, table string) (bool, error)
	}); {
	case qualified && ok:
		exists, herr = in.HasTableIn(ctx, qualifier, name)
	case qualified:
		exists, herr = d.HasTable(ctx, name)
	default:
		exists, herr = d.HasTable(ctx, table)
	}
	if herr == nil && !exists {
		return false, nil
	}
	return false, err
}

// hasColumn is SchemaDialect::hasColumn: a column of exactly that name.
func hasColumn(ctx context.Context, d Dialect, table, column string) (bool, error) {
	columns, err := d.DescribeColumns(ctx, table)
	if err != nil {
		return missingTable(ctx, d, table, err)
	}
	return slices.ContainsFunc(columns, func(c Column) bool { return c.Name == column }), nil
}

// hasIndexOf is SchemaDialect::hasIndex over a table's indexes, which include
// its primary and unique keys.
func hasIndexOf(ctx context.Context, d Dialect, table string, columns []string, name string) (bool, error) {
	indexes, err := d.DescribeIndexes(ctx, table)
	if err != nil {
		return missingTable(ctx, d, table, err)
	}
	return hasIndex(indexes, columns, name), nil
}

// hasIndex is SchemaDialect::hasIndex over described indexes. A name also
// matches a primary key's constraint name.
func hasIndex(indexes []Index, columns []string, name string) bool {
	for _, ix := range indexes {
		if len(columns) > 0 && slices.Equal(ix.Columns, columns) {
			return name == "" || ix.Name == name
		}
		if len(columns) == 0 && name != "" && (ix.Name == name || (ix.Constraint != "" && ix.Constraint == name)) {
			return true
		}
	}
	return false
}

// hasForeignKey is SchemaDialect::hasForeignKey: a foreign key on exactly
// these columns, or, when columns is empty, a key of that name. With both,
// the key on the columns must also have the name.
func hasForeignKey(ctx context.Context, d Dialect, table string, columns []string, name string) (bool, error) {
	keys, err := d.DescribeForeignKeys(ctx, table)
	if err != nil {
		return missingTable(ctx, d, table, err)
	}
	for _, k := range keys {
		if len(columns) > 0 && slices.Equal(k.Columns, columns) {
			return name == "" || k.Name == name, nil
		}
		if len(columns) == 0 && name != "" && k.Name == name {
			return true, nil
		}
	}
	return false, nil
}
