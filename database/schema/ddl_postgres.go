package schema

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// ColumnSQL writes the named column; a ColumnSchemaAware type writes its
// own. An integer column named id that alone
// is the primary key is an identity column.
func (d *PostgresDialect) ColumnSQL(t *TableSchema, name string) (string, error) {
	if sql, ok, err := typeSpecificColumnSQL(t, name, d.driver); err != nil || ok {
		return sql, err
	}
	c, err := t.sqlColumn(name)
	if err != nil {
		return "", err
	}
	if slices.Contains(autoIncrementTypes, c.Type) && t.primaryKeyIs(name) && name == "id" {
		c.AutoIncrement = true
	}
	return d.ColumnDefinitionSQL(c)
}

// ConstraintSQL writes the named constraint as a CREATE TABLE line. A
// foreign key with no deferrable mode is DEFERRABLE INITIALLY IMMEDIATE, as
// CakePHP has always written it.
func (d *PostgresDialect) ConstraintSQL(t *TableSchema, name string) (string, error) {
	c, err := t.Constraint(name)
	if err != nil {
		return "", err
	}
	prefix := "CONSTRAINT " + d.driver.QuoteIdentifier(name)
	switch v := c.(type) {
	case *Index:
		if v.Type == ConstraintPrimary {
			return fmt.Sprintf("PRIMARY KEY (%s)", quoteList(d.driver, v.Columns)), nil
		}
		return fmt.Sprintf("%s UNIQUE (%s)", prefix, quoteList(d.driver, v.Columns)), nil
	case *ForeignKey:
		refs, err := referencesSQL(d.driver, v)
		if err != nil {
			return "", err
		}
		deferrable := v.Deferrable
		if deferrable == "" {
			deferrable = Immediate
		}
		deferrable, err = normalizeDeferrable(deferrable)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%s FOREIGN KEY (%s) %s %s", prefix, quoteList(d.driver, v.Columns), refs, deferrable), nil
	case *CheckConstraint:
		return fmt.Sprintf("%s CHECK (%s)", prefix, v.Expression), nil
	}
	return "", fmt.Errorf("%w: unknown constraint `%s`", ErrSchema, name)
}

// IndexSQL writes CREATE INDEX for the named index, with USING for an
// access method other than btree and INCLUDE for its non-key columns.
func (d *PostgresDialect) IndexSQL(t *TableSchema, name string) (string, error) {
	idx, err := t.Index(name)
	if err != nil {
		return "", err
	}
	using := ""
	if idx.AccessMethod != "" {
		if !ddlWord.MatchString(idx.AccessMethod) {
			return "", fmt.Errorf("%w: invalid access method", ErrSchema)
		}
		using = " USING " + idx.AccessMethod
	}
	include := ""
	if len(idx.Include) > 0 {
		include = fmt.Sprintf(" INCLUDE (%s)", quoteList(d.driver, idx.Include))
	}
	return fmt.Sprintf("CREATE INDEX %s ON %s%s (%s)%s", d.driver.QuoteIdentifier(name),
		d.driver.QuoteIdentifier(t.name), using, quoteList(d.driver, idx.Columns), include), nil
}

// CreateTableSQL writes CREATE [TEMPORARY] TABLE, in the connection's
// schema when that is not public, followed by the CREATE INDEX statements
// and a COMMENT ON COLUMN for each column with a comment.
func (d *PostgresDialect) CreateTableSQL(t *TableSchema, columns, constraints, indexes []string) ([]string, error) {
	lines := slices.DeleteFunc(slices.Concat(columns, constraints), func(s string) bool { return s == "" })
	table := d.driver.QuoteIdentifier(t.name)
	if schema := d.Schema(); schema != "public" {
		table = d.driver.QuoteIdentifier(schema) + "." + table
	}
	temporary := " "
	if t.temporary {
		temporary = " TEMPORARY "
	}
	out := []string{fmt.Sprintf("CREATE%sTABLE %s (\n%s\n)", temporary, table, strings.Join(lines, ",\n"))}
	out = append(out, indexes...)
	for _, name := range t.columnNames {
		comment := t.columns[name].Comment
		if comment == "" {
			continue
		}
		value, err := database.SchemaValue(d.driver, comment)
		if err != nil {
			return nil, err
		}
		out = append(out, fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s", table, d.driver.QuoteIdentifier(name), value))
	}
	return out, nil
}

// DropTableSQL writes DROP TABLE ... CASCADE, which also drops the foreign
// keys and views that depend on the table.
func (d *PostgresDialect) DropTableSQL(t *TableSchema) []string {
	return []string{fmt.Sprintf("DROP TABLE %s CASCADE", d.driver.QuoteIdentifier(t.name))}
}

// TruncateTableSQL writes TRUNCATE ... RESTART IDENTITY CASCADE.
func (d *PostgresDialect) TruncateTableSQL(_ context.Context, t *TableSchema) ([]string, error) {
	return []string{fmt.Sprintf("TRUNCATE %s RESTART IDENTITY CASCADE", d.driver.QuoteIdentifier(t.name))}, nil
}

// AddConstraintSQL writes an ALTER TABLE ... ADD for each foreign key.
func (d *PostgresDialect) AddConstraintSQL(t *TableSchema) ([]string, error) {
	return addForeignKeysSQL(d, d.driver, t)
}

// DropConstraintSQL writes an ALTER TABLE ... DROP CONSTRAINT for each
// foreign key.
func (d *PostgresDialect) DropConstraintSQL(t *TableSchema) []string {
	return dropForeignKeysSQL(d.driver, t, "CONSTRAINT")
}
