package schema

import (
	"context"
	"fmt"
	"slices"
	"strings"
)

// ColumnSQL writes the named column; a ColumnSchemaAware type writes its
// own. An integer column named id that alone
// is the primary key auto-increments.
func (d *MysqlDialect) ColumnSQL(t *TableSchema, name string) (string, error) {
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

// ConstraintSQL writes the named constraint as a CREATE TABLE line:
// PRIMARY KEY (...), UNIQUE KEY `name` (...), CONSTRAINT `name` FOREIGN KEY
// or CONSTRAINT `name` CHECK.
func (d *MysqlDialect) ConstraintSQL(t *TableSchema, name string) (string, error) {
	c, err := t.Constraint(name)
	if err != nil {
		return "", err
	}
	quoted := d.driver.QuoteIdentifier(name)
	switch v := c.(type) {
	case *Index:
		if v.Type == ConstraintPrimary {
			return "PRIMARY KEY" + d.indexColumns(*v), nil
		}
		return "UNIQUE KEY " + quoted + d.indexColumns(*v), nil
	case *ForeignKey:
		refs, err := referencesSQL(d.driver, v)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("CONSTRAINT %s FOREIGN KEY (%s) %s", quoted, quoteList(d.driver, v.Columns), refs), nil
	case *CheckConstraint:
		return fmt.Sprintf("CONSTRAINT %s CHECK (%s)", quoted, v.Expression), nil
	}
	return "", fmt.Errorf("%w: unknown constraint `%s`", ErrSchema, name)
}

// keyColumns writes ` (col, col(n))`: quoted columns, each with its prefix
// length when it has one (MysqlSchemaDialect::_keySql).
func (d *MysqlDialect) keyColumns(columns []string, length map[string]int) string {
	quoted := make([]string, len(columns))
	for i, col := range columns {
		quoted[i] = d.driver.QuoteIdentifier(col)
		if n, ok := length[col]; ok {
			quoted[i] += fmt.Sprintf("(%d)", n)
		}
	}
	return " (" + strings.Join(quoted, ", ") + ")"
}

// IndexSQL writes the named index as a CREATE TABLE line: KEY `name` (...)
// or FULLTEXT KEY `name` (...).
func (d *MysqlDialect) IndexSQL(t *TableSchema, name string) (string, error) {
	idx, err := t.Index(name)
	if err != nil {
		return "", err
	}
	prefix := "KEY "
	if idx.Type == IndexFulltext {
		prefix = "FULLTEXT KEY "
	}
	return prefix + d.driver.QuoteIdentifier(name) + d.indexColumns(idx), nil
}

// CreateTableSQL writes one CREATE [TEMPORARY] TABLE holding the columns,
// constraints and indexes, followed by the engine, charset and collate
// table options when they are set.
func (d *MysqlDialect) CreateTableSQL(t *TableSchema, columns, constraints, indexes []string) ([]string, error) {
	temporary := " "
	if t.temporary {
		temporary = " TEMPORARY "
	}
	sql := fmt.Sprintf("CREATE%sTABLE %s (\n%s\n)", temporary, d.driver.QuoteIdentifier(t.name),
		strings.Join(slices.Concat(columns, constraints, indexes), ",\n"))
	for _, option := range []struct{ key, clause string }{
		{"engine", " ENGINE=%v"}, {"charset", " DEFAULT CHARSET=%v"}, {"collate", " COLLATE=%v"},
	} {
		v, ok := t.options[option.key]
		if option.key == "collate" && !ok {
			v, ok = t.options["collation"]
		}
		if ok && v != nil {
			text, valid := v.(string)
			if !valid || !ddlWord.MatchString(text) {
				return nil, fmt.Errorf("%w: invalid MySQL table option %s", ErrSchema, option.key)
			}
			sql += fmt.Sprintf(option.clause, text)
		}
	}
	return []string{sql}, nil
}

// DropTableSQL writes DROP TABLE.
func (d *MysqlDialect) DropTableSQL(t *TableSchema) []string {
	return []string{"DROP TABLE " + d.driver.QuoteIdentifier(t.name)}
}

// TruncateTableSQL writes TRUNCATE TABLE, which also restarts the
// auto-increment counter.
func (d *MysqlDialect) TruncateTableSQL(_ context.Context, t *TableSchema) ([]string, error) {
	return []string{"TRUNCATE TABLE " + d.driver.QuoteIdentifier(t.name)}, nil
}

// AddConstraintSQL writes an ALTER TABLE ... ADD for each foreign key.
func (d *MysqlDialect) AddConstraintSQL(t *TableSchema) ([]string, error) {
	return addForeignKeysSQL(d, d.driver, t)
}

// DropConstraintSQL writes an ALTER TABLE ... DROP FOREIGN KEY for each
// foreign key.
func (d *MysqlDialect) DropConstraintSQL(t *TableSchema) []string {
	return dropForeignKeysSQL(d.driver, t, "FOREIGN KEY")
}

func (d *MysqlDialect) indexColumns(idx Index) string {
	if len(idx.Expressions) == 0 {
		return d.keyColumns(idx.Columns, idx.Length)
	}
	parts := make([]string, len(idx.Columns)+len(idx.Expressions))
	column := 0
	for i := range parts {
		if expression, ok := idx.Expressions[i]; ok {
			parts[i] = "(" + expression + ")"
			continue
		}
		if column >= len(idx.Columns) {
			continue
		}
		name := idx.Columns[column]
		column++
		parts[i] = d.driver.QuoteIdentifier(name)
		if n, ok := idx.Length[name]; ok {
			parts[i] += fmt.Sprintf("(%d)", n)
		}
	}
	return " (" + strings.Join(parts, ", ") + ")"
}
