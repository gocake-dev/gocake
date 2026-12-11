package migrations

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database/schema"
)

// MysqlFirst, given to Column.SetAfter, places a column first (the plugin's
// MysqlAdapter::FIRST).
const MysqlFirst = "FIRST"

// ExecuteActions implements Adapter: the column and index changes of one
// table run as one ALTER TABLE statement, FULLTEXT indexes after it.
func (a *MysqlAdapter) ExecuteActions(ctx context.Context, table *TableDef, actions []Action) error {
	return executeActions(ctx, a, table, actions)
}

func (a *MysqlAdapter) instructions(ctx context.Context, table *TableDef, action Action) (alterInstructions, error) {
	switch action.Kind {
	case ActionAddColumn:
		def, err := a.columnDefinitionSQL(action.Column)
		if err != nil {
			return alterInstructions{}, err
		}
		return alterInstructions{alter: []string{"ADD " + def + a.afterClause(action.Column)}}, nil
	case ActionChangeColumn:
		def, err := a.columnDefinitionSQL(action.Column)
		if err != nil {
			return alterInstructions{}, err
		}
		return alterInstructions{alter: []string{fmt.Sprintf("CHANGE %s %s%s",
			a.QuoteColumnName(action.ColumnName), def, a.afterClause(action.Column))}}, nil
	case ActionRenameColumn:
		return a.renameColumnInstructions(ctx, table.Name(), action.Column.Name(), action.NewName)
	case ActionRemoveColumn:
		return alterInstructions{alter: []string{"DROP COLUMN " + a.QuoteColumnName(action.Column.Name())}}, nil
	case ActionAddIndex:
		def := "ADD " + a.indexSQLDefinition(action.Index)
		if action.Index.Type() == IndexFulltext {
			// InnoDB creates one FULLTEXT index at a time.
			return alterInstructions{post: sqlSteps("ALTER TABLE " + a.QuoteTableName(table.Name()) + " " + def)}, nil
		}
		return alterInstructions{alter: []string{def}}, nil
	case ActionDropIndex:
		return a.dropIndexInstructions(ctx, table.Name(), action.Index)
	case ActionAddForeignKey:
		def, err := a.foreignKeySQL(action.ForeignKey)
		if err != nil {
			return alterInstructions{}, err
		}
		return alterInstructions{alter: []string{"ADD " + def}}, nil
	case ActionDropForeignKey:
		return dropForeignKeyInstructions(ctx, a.dialect, table.Name(), action.ForeignKey, true, func(name string) string {
			return "DROP FOREIGN KEY " + a.QuoteColumnName(name)
		})
	case ActionChangePrimaryKey:
		return a.changePrimaryKeyInstructions(ctx, table.Name(), action.PrimaryKey)
	case ActionRenameTable:
		a.updateCreatedTableName(a.QuoteTableName(table.Name()), a.QuoteTableName(action.NewName))
		return alterInstructions{post: sqlSteps(fmt.Sprintf("RENAME TABLE %s TO %s", a.QuoteTableName(table.Name()), a.QuoteTableName(action.NewName)))}, nil
	case ActionChangeComment:
		comment := ""
		if action.Comment != nil {
			comment = *action.Comment
		}
		return alterInstructions{alter: []string{"COMMENT=" + a.conn.Driver().Quote(comment)}}, nil
	}
	return alterInstructions{}, unknownAction(action)
}

// afterClause places a column with FIRST or AFTER.
func (a *MysqlAdapter) afterClause(c *Column) string {
	switch c.After() {
	case "":
		return ""
	case MysqlFirst:
		return " FIRST"
	}
	return " AFTER " + a.QuoteColumnName(c.After())
}

// renameColumnInstructions renames the column with RENAME COLUMN (MySQL
// 8.0, MariaDB 10.5.2), which keeps everything else about it: type,
// character set, collation, expression default, generated expression,
// comment, keys. The plugin rebuilds the definition from SHOW FULL COLUMNS
// with CHANGE COLUMN, losing the collation and quoting expression
// defaults (REV-40). The column must exist (compared case-insensitively).
func (a *MysqlAdapter) renameColumnInstructions(ctx context.Context, table, column, newName string) (alterInstructions, error) {
	rows, err := fetchAll(ctx, a.conn, "SHOW COLUMNS FROM "+a.QuoteTableName(table))
	if err != nil {
		return alterInstructions{}, err
	}
	for _, row := range rows {
		if strings.EqualFold(row["Field"].String, column) {
			return alterInstructions{alter: []string{fmt.Sprintf("RENAME COLUMN %s TO %s",
				a.QuoteColumnName(row["Field"].String), a.QuoteColumnName(newName))}}, nil
		}
	}
	return alterInstructions{}, fmt.Errorf("%w: the specified column doesn't exist: %s", ErrInvalidArgument, column)
}

// dropIndexInstructions drops the index named like index, or the one on
// exactly its columns (lowercased, as in the plugin).
func (a *MysqlAdapter) dropIndexInstructions(ctx context.Context, table string, index *Index) (alterInstructions, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return alterInstructions{}, err
	}
	if index.Name() != "" {
		if slices.ContainsFunc(indexes, func(ix schema.Index) bool { return ix.Name == index.Name() }) {
			return alterInstructions{alter: []string{"DROP INDEX " + a.QuoteColumnName(index.Name())}}, nil
		}
		return alterInstructions{}, fmt.Errorf("%w: the specified index name `%s` does not exist", ErrInvalidArgument, index.Name())
	}
	lower := make([]string, len(index.Columns()))
	for i, c := range index.Columns() {
		lower[i] = strings.ToLower(c)
	}
	for _, ix := range indexes {
		if slices.Equal(ix.Columns, lower) {
			return alterInstructions{alter: []string{"DROP INDEX " + a.QuoteColumnName(ix.Name)}}, nil
		}
	}
	return alterInstructions{}, fmt.Errorf("%w: the specified index on columns `%s` does not exist", ErrInvalidArgument, strings.Join(lower, ","))
}

// foreignKeySQL is the plugin's MySQL getForeignKeySqlDefinition. MySQL
// names a key without a name itself (`<table>_ibfk_<n>`).
func (a *MysqlAdapter) foreignKeySQL(fk *ForeignKey) (string, error) {
	ref, err := referencedTableName(fk)
	if err != nil {
		return "", err
	}
	def := ""
	if fk.Name() != "" {
		def = "CONSTRAINT " + a.QuoteColumnName(fk.Name()) + " "
	}
	def += "FOREIGN KEY (" + quoteAll(fk.Columns(), a.QuoteColumnName, ",") + ")" +
		" REFERENCES " + a.QuoteTableName(ref) + " (" + quoteAll(fk.ReferencedColumns(), a.QuoteColumnName, ",") + ")"
	if fk.OnDelete() != "" {
		def += " ON DELETE " + fk.OnDelete()
	}
	if fk.OnUpdate() != "" {
		def += " ON UPDATE " + fk.OnUpdate()
	}
	return def, nil
}

// HasForeignKey implements Adapter: names compare exactly, columns
// case-insensitively.
func (a *MysqlAdapter) HasForeignKey(ctx context.Context, table string, columns []string, constraint string) (bool, error) {
	return hasForeignKey(ctx, a.dialect, table, columns, constraint, foreignKeyMatch{fold: true})
}

// HasPrimaryKey implements Adapter as the plugin's MySQL adapter does: a
// table without a primary key has none whatever is asked; the key is named
// "primary"; columns match when each is one of the key's (exactly).
func (a *MysqlAdapter) HasPrimaryKey(ctx context.Context, table string, columns []string, constraint string) (bool, error) {
	pk, ok, err := primaryKey(ctx, a.dialect, table)
	if err != nil || !ok || pk.Name == "" {
		return false, err
	}
	if constraint != "" {
		return pk.Name == constraint, nil
	}
	return subsetOf(columns, pk.Columns), nil
}

// changePrimaryKeyInstructions drops the table's primary key, if any, and
// adds one on columns unless there are none.
func (a *MysqlAdapter) changePrimaryKeyInstructions(ctx context.Context, table string, columns []string) (alterInstructions, error) {
	var ins alterInstructions
	pk, ok, err := primaryKey(ctx, a.dialect, table)
	if err != nil {
		return ins, err
	}
	if ok && len(pk.Columns) > 0 {
		ins.alter = append(ins.alter, "DROP PRIMARY KEY")
	}
	if len(columns) > 0 {
		ins.alter = append(ins.alter, "ADD PRIMARY KEY ("+quoteAll(columns, a.QuoteColumnName, ",")+")")
	}
	return ins, nil
}
