package migrations

import "context"

// Names the external tests (package migrations_test) use for unexported
// API: the plugin's tests exercise these adapter internals directly, but
// they are not part of gocake's API.

type (
	SQLType         = sqlTypeSpec
	PhinxType       = phinxTypeSpec
	MysqlPhinxType  = mysqlPhinxTypeSpec
	PostgresSQLType = postgresSQLTypeSpec
)

var (
	TargetFromDate         = targetFromDate
	ParseMigrateDate       = parseMigrateDate
	DefaultValueDefinition = defaultValueDefinition
)

func (a *SqliteAdapter) SQLType(typ string, limit *int) (SQLType, error) {
	return a.sqlType(typ, limit)
}

func (a *SqliteAdapter) PhinxType(sqlType *string) PhinxType { return a.phinxType(sqlType) }

func (a *SqliteAdapter) GetColumns(ctx context.Context, table string) ([]*Column, error) {
	return a.getColumns(ctx, table)
}

func (a *MysqlAdapter) SQLType(typ string, limit *int) (SQLType, error) {
	return a.sqlType(typ, limit)
}

func (a *MysqlAdapter) PhinxType(sqlTypeDef string) (MysqlPhinxType, error) {
	return a.phinxType(sqlTypeDef)
}

func (a *PostgresAdapter) SQLType(typ string, limit *int) (PostgresSQLType, error) {
	return a.sqlType(typ, limit)
}

func (a *PostgresAdapter) PhinxType(sqlType string) (string, error) {
	return a.phinxType(sqlType)
}
