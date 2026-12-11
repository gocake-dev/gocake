package migrations

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database/schema"
)

// ExecuteActions implements Adapter: the column changes of one table run as
// one ALTER TABLE statement; renames, comments and indexes are statements
// of their own after it.
func (a *PostgresAdapter) ExecuteActions(ctx context.Context, table *TableDef, actions []Action) error {
	return executeActions(ctx, a, table, actions)
}

func (a *PostgresAdapter) instructions(ctx context.Context, table *TableDef, action Action) (alterInstructions, error) {
	switch action.Kind {
	case ActionAddColumn:
		c := action.Column
		def, err := a.dialect.ColumnDefinitionSQL(postgresColumnData(schemaColumn(c), c))
		if err != nil {
			return alterInstructions{}, err
		}
		ins := alterInstructions{alter: []string{"ADD " + def}}
		if c.Comment() != "" {
			ins.post = append(ins.post, sqlSteps(a.columnCommentSQL(c, table.Name()))...)
		}
		return ins, nil
	case ActionChangeColumn:
		return a.changeColumnInstructions(ctx, table.Name(), action.ColumnName, action.Column)
	case ActionRenameColumn:
		return a.renameColumnInstructions(ctx, table.Name(), action.Column.Name(), action.NewName)
	case ActionRemoveColumn:
		return alterInstructions{alter: []string{"DROP COLUMN " + a.QuoteColumnName(action.Column.Name())}}, nil
	case ActionAddIndex:
		return alterInstructions{post: sqlSteps(a.indexSQLDefinition(action.Index, table.Name()))}, nil
	case ActionDropIndex:
		return a.dropIndexInstructions(ctx, table.Name(), action.Index)
	case ActionAddForeignKey:
		def, err := a.foreignKeySQL(action.ForeignKey, table.Name())
		if err != nil {
			return alterInstructions{}, err
		}
		return alterInstructions{alter: []string{"ADD " + def}}, nil
	case ActionDropForeignKey:
		return dropForeignKeyInstructions(ctx, a.dialect, table.Name(), action.ForeignKey, false, func(name string) string {
			return "DROP CONSTRAINT " + a.QuoteColumnName(name)
		})
	case ActionChangePrimaryKey:
		return a.changePrimaryKeyInstructions(ctx, table.Name(), action.PrimaryKey)
	case ActionRenameTable:
		a.updateCreatedTableName(a.QuoteTableName(table.Name()), a.QuoteTableName(action.NewName))
		return alterInstructions{post: sqlSteps(fmt.Sprintf("ALTER TABLE %s RENAME TO %s", a.QuoteTableName(table.Name()), a.QuoteColumnName(action.NewName)))}, nil
	case ActionChangeComment:
		val := "NULL"
		if action.Comment != nil {
			val = a.conn.Driver().Quote(*action.Comment)
		}
		return alterInstructions{post: sqlSteps(fmt.Sprintf("COMMENT ON TABLE %s IS %s", a.QuoteTableName(table.Name()), val))}, nil
	}
	return alterInstructions{}, unknownAction(action)
}

func (a *PostgresAdapter) renameColumnInstructions(ctx context.Context, table, column, newName string) (alterInstructions, error) {
	exists, err := a.HasColumn(ctx, table, column)
	if err != nil {
		return alterInstructions{}, err
	}
	if !exists {
		return alterInstructions{}, fmt.Errorf("%w: the specified column does not exist: %s", ErrInvalidArgument, column)
	}
	return alterInstructions{post: sqlSteps(a.renameColumnSQL(table, column, newName))}, nil
}

func (a *PostgresAdapter) renameColumnSQL(table, column, newName string) string {
	return fmt.Sprintf("ALTER TABLE %s RENAME COLUMN %s TO %s",
		a.QuoteTableName(table), a.QuoteColumnName(column), a.QuoteColumnName(newName))
}

func postgresBool(b bool) string {
	if b {
		return "TRUE"
	}
	return "FALSE"
}

// changeColumnInstructions ports the plugin's: the type is changed with a
// USING cast for integers, uuids and booleans, then identity, NULL and the
// default are set one by one; a new name and a comment come afterwards.
func (a *PostgresAdapter) changeColumnInstructions(ctx context.Context, table, column string, newColumn *Column) (alterInstructions, error) {
	var ins alterInstructions
	quoted := a.QuoteColumnName(column)
	if newColumn.Type() == TypeBoolean {
		ins.alter = append(ins.alter, "ALTER COLUMN "+quoted+" DROP DEFAULT")
	}
	// The identity, NULL and the default are set by clauses of their own
	// below and cannot be set while the type changes, so the TYPE clause is
	// written from the column without them. The plugin wrote the full
	// definition and cut them out of the text (DEFAULT .*), which stops at
	// a newline in a quoted default and let the rest run as SQL (REV-39).
	data := postgresColumnData(schemaColumn(newColumn), newColumn)
	data.AutoIncrement, data.Generated = false, ""
	data.Null, data.Default = nil, nil
	columnSQL, err := a.dialect.ColumnDefinitionSQL(data)
	if err != nil {
		return alterInstructions{}, err
	}
	// The definition starts with the quoted name, then a space and the type.
	columnType := strings.TrimPrefix(columnSQL, a.conn.Driver().QuoteIdentifier(data.Name)+" ")
	sql := "ALTER COLUMN " + quoted + " TYPE " + columnType
	switch newColumn.Type() {
	case TypeSmallInteger, TypeInteger, TypeBigInteger:
		sql += " USING (" + quoted + "::bigint)"
	case TypeUUID, TypeNativeUUID, TypeBinaryUUID:
		sql += " USING (" + quoted + "::uuid)"
	}
	if newColumn.Type() == TypeBoolean {
		sql += fmt.Sprintf(" USING (CASE WHEN %s IS NULL THEN NULL WHEN %s::int=0 THEN FALSE ELSE TRUE END)", quoted, quoted)
	}
	ins.alter = append(ins.alter, sql)

	columns, err := a.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return alterInstructions{}, err
	}
	at := slices.IndexFunc(columns, func(c schema.Column) bool { return c.Name == column })
	if at < 0 {
		return alterInstructions{}, fmt.Errorf("%w: the specified column does not exist: %s", ErrInvalidArgument, column)
	}
	existingIdentity := columns[at].AutoIncrement

	identity := "ALTER COLUMN " + quoted
	switch {
	case newColumn.IsIdentity() && newColumn.Generated() != "" && existingIdentity:
		identity += " SET GENERATED " + newColumn.Generated()
	case newColumn.IsIdentity() && newColumn.Generated() != "":
		identity += " ADD GENERATED " + newColumn.Generated() + " AS IDENTITY"
	default:
		identity += " DROP IDENTITY IF EXISTS"
	}
	ins.alter = append(ins.alter, identity)

	if !newColumn.IsIdentity() && !existingIdentity && newColumn.IsNull() {
		ins.alter = append(ins.alter, "ALTER COLUMN "+quoted+" DROP NOT NULL")
	} else {
		ins.alter = append(ins.alter, "ALTER COLUMN "+quoted+" SET NOT NULL")
	}

	switch {
	case newColumn.Default() != nil:
		ins.alter = append(ins.alter, "ALTER COLUMN "+quoted+" SET"+
			defaultValueDefinition(newColumn.Default(), newColumn.Type(), a.conn.Driver().Quote, postgresBool))
	case !newColumn.IsIdentity():
		ins.alter = append(ins.alter, "ALTER COLUMN "+quoted+" DROP DEFAULT")
	}

	if column != newColumn.Name() {
		ins.post = append(ins.post, sqlSteps(a.renameColumnSQL(table, column, newColumn.Name()))...)
	}
	if newColumn.Comment() != "" {
		ins.post = append(ins.post, sqlSteps(a.columnCommentSQL(newColumn, table))...)
	}
	return ins, nil
}

// dropIndexInstructions drops the index by name (IF EXISTS), or the first
// index that holds all of the given columns.
func (a *PostgresAdapter) dropIndexInstructions(ctx context.Context, table string, index *Index) (alterInstructions, error) {
	schemaName, _ := a.dialect.SplitTableName(table)
	drop := func(name string) alterInstructions {
		return alterInstructions{post: sqlSteps("DROP INDEX IF EXISTS " + a.QuoteSchemaName(schemaName) + "." + a.QuoteColumnName(name))}
	}
	if index.Name() != "" {
		return drop(index.Name()), nil
	}
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return alterInstructions{}, err
	}
	for _, ix := range indexes {
		if !slices.ContainsFunc(index.Columns(), func(c string) bool { return !slices.Contains(ix.Columns, c) }) {
			return drop(ix.Name), nil
		}
	}
	return alterInstructions{}, fmt.Errorf("%w: the specified index on columns `%s` does not exist", ErrInvalidArgument, strings.Join(index.Columns(), ","))
}

// foreignKeySQL is the plugin's PostgreSQL getForeignKeySqlDefinition. A
// key without a name is named `<table>_<columns>_fkey`, as PostgreSQL
// would.
func (a *PostgresAdapter) foreignKeySQL(fk *ForeignKey, table string) (string, error) {
	ref, err := referencedTableName(fk)
	if err != nil {
		return "", err
	}
	name := fk.Name()
	if name == "" {
		_, tableName := a.dialect.SplitTableName(table)
		name = tableName + "_" + strings.Join(fk.Columns(), "_") + "_fkey"
	}
	def := "CONSTRAINT " + a.QuoteColumnName(name) +
		" FOREIGN KEY (" + quoteAll(fk.Columns(), a.QuoteColumnName, ", ") + ")" +
		" REFERENCES " + a.QuoteTableName(ref) + " (" + quoteAll(fk.ReferencedColumns(), a.QuoteColumnName, ", ") + ")"
	if fk.OnDelete() != "" {
		def += " ON DELETE " + fk.OnDelete()
	}
	if fk.OnUpdate() != "" {
		def += " ON UPDATE " + fk.OnUpdate()
	}
	if fk.DeferrableMode() != "" {
		def += " " + fk.DeferrableMode()
	}
	return def, nil
}

// HasForeignKey implements Adapter: names and columns compare exactly.
func (a *PostgresAdapter) HasForeignKey(ctx context.Context, table string, columns []string, constraint string) (bool, error) {
	return hasForeignKey(ctx, a.dialect, table, columns, constraint, foreignKeyMatch{fold: false})
}

// HasPrimaryKey implements Adapter as the plugin's PostgreSQL adapter does:
// the key is found by its constraint name, or by columns that are each one
// of the key's (exactly). As in the plugin, no columns match a table
// without a primary key.
func (a *PostgresAdapter) HasPrimaryKey(ctx context.Context, table string, columns []string, constraint string) (bool, error) {
	pk, _, err := primaryKey(ctx, a.dialect, table)
	if err != nil {
		return false, err
	}
	if constraint != "" {
		return pk.Constraint == constraint, nil
	}
	return subsetOf(columns, pk.Columns), nil
}

// changePrimaryKeyInstructions drops the table's primary key constraint,
// if any, and adds one named <table>_pkey on columns unless there are
// none.
func (a *PostgresAdapter) changePrimaryKeyInstructions(ctx context.Context, table string, columns []string) (alterInstructions, error) {
	var ins alterInstructions
	pk, _, err := primaryKey(ctx, a.dialect, table)
	if err != nil {
		return ins, err
	}
	if pk.Constraint != "" {
		ins.alter = append(ins.alter, "DROP CONSTRAINT "+a.QuoteColumnName(pk.Constraint))
	}
	if len(columns) > 0 {
		_, name := a.dialect.SplitTableName(table)
		ins.alter = append(ins.alter, "ADD CONSTRAINT "+a.QuoteColumnName(name+"_pkey")+
			" PRIMARY KEY ("+quoteAll(columns, a.QuoteColumnName, ",")+")")
	}
	return ins, nil
}
