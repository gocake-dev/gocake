package migrations

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
)

// postgresColumnTypes are the column types the PostgreSQL adapter supports:
// the plugin's AbstractAdapter::getColumnTypes plus PostgresAdapter's
// specific types.
var postgresColumnTypes = []string{
	TypeString, TypeChar, TypeText, TypeTinyInteger, TypeSmallInteger, TypeInteger,
	TypeBigInteger, TypeBit, TypeFloat, TypeDecimal, TypeDouble, TypeDatetime,
	schema.TypeDatetimeFractional, TypeTimestamp, schema.TypeTimestampFractional,
	schema.TypeTimestampTimezone, TypeTime, TypeDate, TypeBlob, TypeBinary, TypeVarbinary,
	TypeBoolean, TypeUUID, TypeGeometry, TypePoint, TypeLinestring, TypePolygon,
	TypeJSON, TypeJSONB, TypeCIDR, TypeInet, TypeMacaddr, TypeInterval, TypeBinaryUUID,
	TypeNativeUUID,
}

// postgresArrayType matches an array column type such as "integer[]".
var postgresArrayType = regexp.MustCompile(`^([a-z]+)(?:\[\])+$`)

// PostgresAdapter is the migrations adapter for PostgreSQL. It ports the
// parts of the plugin's PostgresAdapter that create and inspect tables. A
// table name may carry its schema ("schema.table"); a bare name is in the
// connection's schema.
type PostgresAdapter struct {
	baseAdapter
	conn    *database.Connection
	dialect *schema.PostgresDialect
}

// NewPostgresAdapter returns the adapter for a PostgreSQL connection.
func NewPostgresAdapter(conn *database.Connection, schemaTable string) (*PostgresAdapter, error) {
	dialect, err := schema.NewPostgresDialect(conn)
	if err != nil {
		return nil, err
	}
	return &PostgresAdapter{
		baseAdapter: newBaseAdapter(schemaTable, "postgres"),
		conn:        conn,
		dialect:     dialect,
	}, nil
}

// Connection implements Adapter.
func (a *PostgresAdapter) Connection() *database.Connection { return a.conn }

// AdapterType implements Adapter.
func (a *PostgresAdapter) AdapterType() string { return "postgres" }

// SetOptions implements Adapter.
func (a *PostgresAdapter) SetOptions(options Options) Adapter {
	a.setOptions(options)
	return a
}

// Connect implements Adapter.
func (a *PostgresAdapter) Connect(ctx context.Context) error {
	if err := a.conn.Connect(ctx); err != nil {
		return err
	}
	exists, err := a.HasTable(ctx, a.schemaTable)
	if err != nil {
		return err
	}
	if !exists {
		return withMigrationLock(ctx, a, func(ctx context.Context) error {
			exists, err := a.HasTable(ctx, a.schemaTable)
			if err != nil || exists {
				return err
			}
			return a.CreateSchemaTable(ctx)
		})
	}
	return nil
}

// QuoteSchemaName quotes a schema name.
func (a *PostgresAdapter) QuoteSchemaName(name string) string { return a.QuoteColumnName(name) }

// QuoteTableName implements Adapter: the name is always qualified with its
// schema, as in "public"."articles".
func (a *PostgresAdapter) QuoteTableName(name string) string {
	schemaName, table := a.dialect.SplitTableName(name)
	return a.QuoteSchemaName(schemaName) + "." + a.QuoteColumnName(table)
}

// QuoteColumnName implements Adapter.
func (a *PostgresAdapter) QuoteColumnName(name string) string { return a.conn.QuoteIdentifier(name) }

// ColumnTypes implements Adapter.
func (a *PostgresAdapter) ColumnTypes() []string { return slices.Clone(postgresColumnTypes) }

// IsValidColumnType implements Adapter. An array of a supported type, such
// as "integer[]", is valid too.
func (a *PostgresAdapter) IsValidColumnType(c *Column) bool {
	if c.IsLiteralType() || slices.Contains(postgresColumnTypes, c.Type()) {
		return true
	}
	m := postgresArrayType.FindStringSubmatch(c.Type())
	return m != nil && slices.Contains(postgresColumnTypes, m[1])
}

// HasTable implements Adapter. Names compare exactly.
func (a *PostgresAdapter) HasTable(ctx context.Context, name string) (bool, error) {
	if a.IsDryRunEnabled() && a.hasCreatedTable(a.QuoteTableName(name)) {
		return true, nil
	}
	schemaName, table := a.dialect.SplitTableName(name)
	tables, err := a.dialect.ListTablesIn(ctx, schemaName)
	return slices.Contains(tables, table), err
}

// HasColumn implements Adapter. Column names compare exactly; a missing
// table has no columns.
func (a *PostgresAdapter) HasColumn(ctx context.Context, table, column string) (bool, error) {
	schemaName, name := a.dialect.SplitTableName(table)
	var count int
	err := a.queryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = ? AND table_name = ? AND column_name = ?`, []any{schemaName, name, column}, &count)
	return count > 0, err
}

// HasIndex implements Adapter (see indexCovers).
func (a *PostgresAdapter) HasIndex(ctx context.Context, table string, columns ...string) (bool, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(indexes, func(ix schema.Index) bool { return indexCovers(ix, columns) }), nil
}

// HasIndexByName implements Adapter. The primary key is found both as
// "primary" and by its constraint name (<table>_pkey).
func (a *PostgresAdapter) HasIndexByName(ctx context.Context, table, name string) (bool, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(indexes, func(ix schema.Index) bool {
		return ix.Name == name || (ix.Constraint != "" && ix.Constraint == name)
	}), nil
}

// CreateTable implements Adapter. The table options are the plugin's: `id`
// (an identity integer column, "id" unless false or a name), `primary_key`
// and `comment`. The primary key constraint is named <table>_pkey; column
// and table comments and the indexes are separate statements after CREATE
// TABLE.
func (a *PostgresAdapter) CreateTable(ctx context.Context, table *TableDef, columns []*Column, indexes []*Index) error {
	options := table.Options()
	idName, err := idColumnName(options)
	if err != nil {
		return err
	}
	primary, err := primaryKeyColumns(options)
	if err != nil {
		return err
	}
	if idName != "" {
		// The plugin's columns are NOT NULL by default
		// (Migrations.column_null_default); an identity column must be.
		id, err := NewColumn().SetName(idName).SetType(TypeInteger).SetOptions(Options{"identity": true, "null": false})
		if err != nil {
			return err
		}
		columns = append([]*Column{id}, columns...)
		if primary != nil && !slices.Equal(primary, []string{idName}) {
			return fmt.Errorf("%w: you cannot enable an auto incrementing ID field and a primary key", ErrInvalidArgument)
		}
		primary = []string{idName}
	}

	_, tableName := a.dialect.SplitTableName(table.Name())
	defs := make([]string, 0, len(columns)+1)
	var comments []string
	for _, c := range columns {
		def, err := a.dialect.ColumnDefinitionSQL(postgresColumnData(schemaColumn(c), c))
		if err != nil {
			return err
		}
		defs = append(defs, def)
		if c.Comment() != "" {
			comments = append(comments, a.columnCommentSQL(c, table.Name()))
		}
	}
	if len(primary) > 0 {
		quoted := make([]string, len(primary))
		for i, name := range primary {
			quoted[i] = a.QuoteColumnName(name)
		}
		defs = append(defs, "CONSTRAINT "+a.QuoteColumnName(tableName+"_pkey")+" PRIMARY KEY ("+strings.Join(quoted, ",")+")")
	}
	queries := []string{"CREATE TABLE " + a.QuoteTableName(table.Name()) + " (" + strings.Join(defs, ", ") + ")"}
	queries = append(queries, comments...)
	for _, index := range indexes {
		queries = append(queries, a.indexSQLDefinition(index, table.Name()))
	}
	if comment, ok := options["comment"]; ok && comment != nil {
		queries = append(queries, "COMMENT ON TABLE "+a.QuoteTableName(table.Name())+" IS "+a.conn.Driver().Quote(fmt.Sprint(comment)))
	}
	for _, q := range queries {
		if _, err := a.Execute(ctx, q); err != nil {
			return err
		}
	}
	a.addCreatedTable(a.QuoteTableName(table.Name()))
	return nil
}

// postgresColumnData is the plugin's PostgresAdapter::mapColumnData: a
// timestamp with the timezone option keeps its zone, jsonb is CakePHP's
// json (which PostgreSQL stores as JSONB), and boolean ignores limit.
func postgresColumnData(data schema.Column, c *Column) schema.Column {
	switch {
	case data.Type == TypeTimestamp && c.IsTimezone():
		data.Type = schema.TypeTimestampTimezone
	case data.Type == TypeJSONB:
		data.Type = schema.TypeJSON
	case data.Type == TypeBoolean:
		data.Length = nil
	}
	return data
}

// columnCommentSQL writes COMMENT ON COLUMN; the comment "NULL" (in any
// case) removes one.
func (a *PostgresAdapter) columnCommentSQL(c *Column, table string) string {
	comment := "NULL"
	if !strings.EqualFold(c.Comment(), "NULL") {
		comment = a.conn.Driver().Quote(c.Comment())
	}
	return fmt.Sprintf("COMMENT ON COLUMN %s.%s IS %s;", a.QuoteTableName(table), a.QuoteColumnName(c.Name()), comment)
}

// indexSQLDefinition writes CREATE [UNIQUE] INDEX [CONCURRENTLY] for an
// index. An index without a name is called <table>_<column>_...; column
// order, INCLUDE columns, a WHERE clause and the gin method are written as
// in the plugin.
func (a *PostgresAdapter) indexSQLDefinition(index *Index, table string) string {
	_, tableName := a.dialect.SplitTableName(table)
	name := index.Name()
	if name == "" {
		name = tableName + "_" + strings.Join(index.Columns(), "_")
	}
	order := index.Order()
	columns := make([]string, len(index.Columns()))
	for i, column := range index.Columns() {
		columns[i] = a.QuoteColumnName(column)
		if o := order[column]; o != "" {
			columns[i] += " " + o
		}
	}
	include := ""
	if len(index.Include()) > 0 {
		quoted := make([]string, len(index.Include()))
		for i, column := range index.Include() {
			quoted[i] = a.QuoteColumnName(column)
		}
		include = " INCLUDE (" + strings.Join(quoted, ",") + ")"
	}
	unique, concurrently := "", ""
	if index.Type() == IndexUnique {
		unique = "UNIQUE "
	}
	if index.Concurrently() {
		concurrently = " CONCURRENTLY"
	}
	head := fmt.Sprintf("CREATE %sINDEX%s %s ON %s ", unique, concurrently, a.QuoteColumnName(name), a.QuoteTableName(table))
	if index.Type() == IndexGin {
		return head + " USING gin(" + strings.Join(columns, ",") + ") " + include + ";"
	}
	where := ""
	if index.Where() != "" {
		where = " WHERE " + index.Where()
	}
	return head + "(" + strings.Join(columns, ",") + ")" + include + where + ";"
}

// Columns implements Adapter, porting PostgresAdapter::getColumns.
func (a *PostgresAdapter) Columns(ctx context.Context, table string) ([]*Column, error) {
	records, err := a.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return nil, err
	}
	columns := make([]*Column, 0, len(records))
	for _, rec := range records {
		col := NewColumn().
			SetName(rec.Name).
			SetType(rec.Type).
			SetNull(rec.Null == nil || *rec.Null).
			SetDefault(rec.Default).
			SetLimit(rec.Length).
			SetScale(rec.Precision).
			SetComment(rec.Comment).
			SetGenerated(rec.Generated)
		if rec.AutoIncrement {
			col.SetIdentity(true)
		}
		if rec.Type == schema.TypeTimestampFractional && rec.Precision != nil {
			col.SetPrecision(rec.Precision)
		}
		if rec.Type == schema.TypeTimestampTimezone {
			col.SetTimezone(true)
		}
		columns = append(columns, col)
	}
	return columns, nil
}

// DropTable implements Adapter.
func (a *PostgresAdapter) DropTable(ctx context.Context, name string) error {
	a.removeCreatedTable(a.QuoteTableName(name))
	_, err := a.Execute(ctx, "DROP TABLE "+a.QuoteTableName(name))
	return err
}

// TruncateTable implements Adapter: truncates the table and restarts
// identity sequences.
func (a *PostgresAdapter) TruncateTable(ctx context.Context, name string) error {
	_, err := a.Execute(ctx, "TRUNCATE TABLE "+a.QuoteTableName(name)+" RESTART IDENTITY")
	return err
}

// CreateSchema creates a PostgreSQL schema unless it exists.
func (a *PostgresAdapter) CreateSchema(ctx context.Context, name string) error {
	_, err := a.Execute(ctx, "CREATE SCHEMA IF NOT EXISTS "+a.QuoteSchemaName(name))
	return err
}

// HasSchema reports whether a PostgreSQL schema exists.
func (a *PostgresAdapter) HasSchema(ctx context.Context, name string) (bool, error) {
	var count int
	err := a.queryRow(ctx, "SELECT count(*) FROM pg_namespace WHERE nspname = ?", []any{name}, &count)
	return count > 0, err
}

// DropSchema drops a PostgreSQL schema and everything in it.
func (a *PostgresAdapter) DropSchema(ctx context.Context, name string) error {
	_, err := a.Execute(ctx, "DROP SCHEMA IF EXISTS "+a.QuoteSchemaName(name)+" CASCADE")
	return err
}

// AllSchemas returns all non-system schemas in the database that the
// current role owns (plus any schema owned by current_user; public is
// included when owned by current_user).
func (a *PostgresAdapter) AllSchemas(ctx context.Context) ([]string, error) {
	rows, err := a.FetchAll(ctx, "SELECT schema_name FROM information_schema.schemata WHERE schema_name <> 'information_schema' AND schema_name !~ '^pg_' AND (schema_name <> 'public' OR schema_owner = current_user)")
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, fmt.Sprint(r["schema_name"]))
	}
	return out, nil
}

// DropAllSchemas drops every non-system schema in the database.
func (a *PostgresAdapter) DropAllSchemas(ctx context.Context) error {
	schemas, err := a.AllSchemas(ctx)
	if err != nil {
		return err
	}
	for _, s := range schemas {
		if err := a.DropSchema(ctx, s); err != nil {
			return err
		}
	}
	return nil
}

// CreateDatabase implements Adapter.
func (a *PostgresAdapter) CreateDatabase(ctx context.Context, name string, options Options) error {
	charset := "utf8"
	if cs, ok := options["charset"].(string); ok && cs != "" {
		charset = cs
	}
	_, err := a.Execute(ctx, fmt.Sprintf("CREATE DATABASE %s WITH ENCODING = %s", a.QuoteSchemaName(name), a.conn.Driver().Quote(charset)))
	return err
}

// HasDatabase implements Adapter.
func (a *PostgresAdapter) HasDatabase(ctx context.Context, name string) (bool, error) {
	var count int
	err := a.queryRow(ctx, "SELECT count(*) FROM pg_database WHERE datname = ?", []any{name}, &count)
	return count > 0, err
}

// DropDatabase implements Adapter.
func (a *PostgresAdapter) DropDatabase(ctx context.Context, name string) error {
	_, err := a.Execute(ctx, "DROP DATABASE IF EXISTS "+a.QuoteSchemaName(name))
	a.clearCreatedTables()
	return err
}

// Execute implements Adapter.
func (a *PostgresAdapter) Execute(ctx context.Context, sql string, params ...any) (int64, error) {
	return a.executeSQL(ctx, a.conn, sql, params...)
}

// Query implements Adapter.
func (a *PostgresAdapter) Query(ctx context.Context, sql string, params ...any) (*database.Statement, error) {
	return a.conn.Query(ctx, sql, params...)
}

// FetchRow implements Adapter.
func (a *PostgresAdapter) FetchRow(ctx context.Context, sql string, params ...any) (map[string]any, error) {
	return fetchRowAny(ctx, a.conn, sql, params...)
}

// FetchAll implements Adapter.
func (a *PostgresAdapter) FetchAll(ctx context.Context, sql string, params ...any) ([]map[string]any, error) {
	return fetchAllAny(ctx, a.conn, sql, params...)
}

// SelectBuilder implements Adapter.
func (a *PostgresAdapter) SelectBuilder() *database.SelectQuery { return a.conn.SelectQuery() }

// InsertBuilder implements Adapter.
func (a *PostgresAdapter) InsertBuilder(table string) *database.InsertQuery {
	return a.conn.InsertQuery(table)
}

// UpdateBuilder implements Adapter.
func (a *PostgresAdapter) UpdateBuilder(table string) *database.UpdateQuery {
	return a.conn.UpdateQuery(table)
}

// DeleteBuilder implements Adapter.
func (a *PostgresAdapter) DeleteBuilder(table string) *database.DeleteQuery {
	return a.conn.DeleteQuery(table)
}

// CastToBool implements Adapter.
func (a *PostgresAdapter) CastToBool(v bool) any { return boolAsBool(v) }

// ToggleBreakpoint implements Adapter.
func (a *PostgresAdapter) ToggleBreakpoint(ctx context.Context, version int64) error {
	return toggleBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, version)
}

// SetBreakpoint implements Adapter.
func (a *PostgresAdapter) SetBreakpoint(ctx context.Context, version int64) error {
	return markBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsBool, version, true)
}

// UnsetBreakpoint implements Adapter.
func (a *PostgresAdapter) UnsetBreakpoint(ctx context.Context, version int64) error {
	return markBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsBool, version, false)
}

// ResetAllBreakpoints implements Adapter.
func (a *PostgresAdapter) ResetAllBreakpoints(ctx context.Context) (int64, error) {
	return resetAllBreakpointsSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsBool)
}

// CreateSchemaTable implements Adapter. The connection's schema is created
// first when it does not exist.
func (a *PostgresAdapter) CreateSchemaTable(ctx context.Context) error {
	exists, err := a.HasSchema(ctx, a.dialect.Schema())
	if err != nil {
		return err
	}
	if !exists {
		if err := a.CreateSchema(ctx, a.dialect.Schema()); err != nil {
			return err
		}
	}
	return createSchemaTable(ctx, a, a.schemaTable)
}

// VersionLog implements Adapter.
func (a *PostgresAdapter) VersionLog(ctx context.Context) ([]VersionLogEntry, error) {
	return versionLog(ctx, &a.baseAdapter, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName)
}

// Migrated implements Adapter.
func (a *PostgresAdapter) Migrated(ctx context.Context, version int64, name, direction string, start, end time.Time) error {
	return migrated(ctx, a, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, version, name, direction, start, end)
}

// queryRow scans the single row of a query into dest.
func (a *PostgresAdapter) queryRow(ctx context.Context, query string, args []any, dest ...any) error {
	rows, err := a.conn.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	if rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Transactional runs fn in a transaction of the adapter's connection.
func (a *PostgresAdapter) Transactional(ctx context.Context, fn func(ctx context.Context) error) error {
	return a.conn.Transactional(ctx, fn)
}
