package schema

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// ColumnSQL writes the named column; a ColumnSchemaAware type writes its
// own. An integer type that alone is the
// primary key auto-increments; in a composite primary key no column does,
// since SQLite cannot.
func (d *SqliteDialect) ColumnSQL(t *TableSchema, name string) (string, error) {
	if sql, ok, err := typeSpecificColumnSQL(t, name, d.driver); err != nil || ok {
		return sql, err
	}
	c, err := t.sqlColumn(name)
	if err != nil {
		return "", err
	}
	if slices.Contains(autoIncrementTypes, c.Type) && t.primaryKeyIs(name) {
		c.AutoIncrement = true
	}
	if len(t.PrimaryKey()) > 1 {
		c.AutoIncrement = false
	}
	return d.ColumnDefinitionSQL(c)
}

// ConstraintSQL writes the named constraint as `CONSTRAINT "name" ...`. A
// primary key on one INTEGER column is "": the column's own PRIMARY KEY
// AUTOINCREMENT declares it.
func (d *SqliteDialect) ConstraintSQL(t *TableSchema, name string) (string, error) {
	c, err := t.Constraint(name)
	if err != nil {
		return "", err
	}
	quoted := d.driver.QuoteIdentifier(name)
	switch v := c.(type) {
	case *Index:
		if v.Definition != "" {
			return "", nil
		}
		if v.Type == ConstraintPrimary && len(v.Columns) == 1 && t.ColumnType(v.Columns[0]) == TypeInteger {
			return "", nil
		}
		kind := "PRIMARY KEY"
		if v.Type == ConstraintUnique {
			kind = "UNIQUE"
		}
		return fmt.Sprintf("CONSTRAINT %s %s (%s)", quoted, kind, quoteList(d.driver, v.Columns)), nil
	case *ForeignKey:
		refs, err := referencesSQL(d.driver, v)
		if err != nil {
			return "", err
		}
		out := fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) %s", quoted, quoteList(d.driver, v.Columns), refs)
		if v.Deferrable != "" {
			out += " " + v.Deferrable
		}
		return out, nil
	case *CheckConstraint:
		return fmt.Sprintf("CONSTRAINT %s CHECK (%s)", quoted, v.Expression), nil
	}
	return "", fmt.Errorf("%w: unknown constraint `%s`", ErrSchema, name)
}

// IndexSQL writes CREATE INDEX for the named index.
func (d *SqliteDialect) IndexSQL(t *TableSchema, name string) (string, error) {
	idx, err := t.Index(name)
	if err != nil {
		return "", err
	}
	return d.indexDefinitionSQL(t, idx), nil
}

// CreateTableSQL writes CREATE [TEMPORARY] TABLE with the column and
// constraint lines (empty ones left out), followed by the CREATE INDEX
// statements.
func (d *SqliteDialect) CreateTableSQL(t *TableSchema, columns, constraints, indexes []string) ([]string, error) {
	lines := slices.DeleteFunc(slices.Concat(columns, constraints), func(s string) bool { return s == "" })
	temporary := " "
	if t.temporary {
		temporary = " TEMPORARY "
	}
	out := []string{fmt.Sprintf("CREATE%sTABLE %s (\n%s\n)", temporary, d.driver.QuoteIdentifier(t.name), strings.Join(lines, ",\n"))}
	out = append(out, indexes...)
	for _, name := range t.constNames {
		if idx, ok := t.constraints[name].(*Index); ok && idx.Definition != "" {
			out = append(out, d.indexDefinitionSQL(t, *idx))
		}
	}
	return out, nil
}

// DropTableSQL writes DROP TABLE.
func (d *SqliteDialect) DropTableSQL(t *TableSchema) []string {
	return []string{"DROP TABLE " + d.driver.QuoteIdentifier(t.name)}
}

// TruncateTableSQL writes the DELETE that empties the table, preceded,
// when the database has a sqlite_sequence table, by the DELETE that resets
// the table's auto-increment counter.
func (d *SqliteDialect) TruncateTableSQL(ctx context.Context, t *TableSchema) ([]string, error) {
	var out []string
	has, err := d.hasSequences(ctx)
	if err != nil {
		return nil, err
	}
	if has {
		out = append(out, "DELETE FROM sqlite_sequence WHERE name="+sqliteString(t.name))
	}
	return append(out, "DELETE FROM "+d.driver.QuoteIdentifier(t.name)), nil
}

// hasSequences reports whether the database has a sqlite_sequence table,
// which SQLite creates with the first AUTOINCREMENT table.
func (d *SqliteDialect) hasSequences(ctx context.Context) (bool, error) {
	names, err := d.names(ctx, "SELECT name FROM sqlite_master WHERE name = 'sqlite_sequence'")
	if err != nil {
		return false, fmt.Errorf("%w: could not read sqlite_sequence: %w", ErrSchema, err)
	}
	return len(names) > 0, nil
}

// sqliteString writes s as a single-quoted SQL string literal.
func sqliteString(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// AddConstraintSQL returns no statements: SQLite cannot add a constraint
// to an existing table.
func (d *SqliteDialect) AddConstraintSQL(*TableSchema) ([]string, error) { return nil, nil }

// DropConstraintSQL returns no statements: SQLite cannot drop a constraint
// from an existing table.
func (d *SqliteDialect) DropConstraintSQL(*TableSchema) []string { return nil }

func (d *SqliteDialect) indexDefinitionSQL(t *TableSchema, idx Index) string {
	kind := "INDEX"
	if idx.Type == ConstraintUnique {
		kind = "UNIQUE INDEX"
	}
	definition := idx.Definition
	if definition == "" {
		definition = "(" + quoteList(d.driver, idx.Columns) + ")"
	}
	return fmt.Sprintf("CREATE %s %s ON %s %s", kind, d.driver.QuoteIdentifier(idx.Name), d.driver.QuoteIdentifier(t.name), definition)
}
