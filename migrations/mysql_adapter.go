package migrations

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
)

// Text, blob and integer limits of the plugin's MysqlAdapter: a column's
// limit picks MySQL's sized type.
const (
	MysqlTextTiny    = 255
	MysqlTextRegular = 65535
	MysqlTextMedium  = 16777215
	MysqlTextLong    = 2147483647
	MysqlBlobTiny    = schema.LengthTiny
	MysqlBlobRegular = 65535
	MysqlBlobMedium  = schema.LengthMedium
	MysqlBlobLong    = schema.LengthLong
	MysqlIntBig      = 2147483647
)

// mysqlColumnTypes are the column types the MySQL adapter supports: the
// plugin's AbstractAdapter::getColumnTypes plus MysqlAdapter's specific
// types.
var mysqlColumnTypes = []string{
	TypeString, TypeChar, TypeText, TypeTinyInteger, TypeSmallInteger, TypeInteger,
	TypeBigInteger, TypeBit, TypeFloat, TypeDecimal, TypeDouble, TypeDatetime,
	schema.TypeDatetimeFractional, TypeTimestamp, schema.TypeTimestampFractional,
	schema.TypeTimestampTimezone, TypeTime, TypeDate, TypeBlob, TypeBinary, TypeVarbinary,
	TypeBoolean, TypeUUID, TypeGeometry, TypePoint, TypeLinestring, TypePolygon,
	TypeEnum, TypeSet, TypeYear, TypeJSON, TypeBinaryUUID, TypeTinyBlob, TypeMediumBlob,
	TypeLongBlob, TypeMediumInteger,
}

// MysqlAdapter is the migrations adapter for MySQL and MariaDB. It ports the
// parts of the plugin's MysqlAdapter that create and inspect tables.
type MysqlAdapter struct {
	baseAdapter
	conn              *database.Connection
	dialect           *schema.MysqlDialect
	nativeUUIDVersion string
}

// NewMysqlAdapter returns the adapter for a MySQL connection.
func NewMysqlAdapter(conn *database.Connection, schemaTable string) (*MysqlAdapter, error) {
	dialect, err := schema.NewMysqlDialect(conn)
	if err != nil {
		return nil, err
	}
	return &MysqlAdapter{
		baseAdapter: newBaseAdapter(schemaTable, "mysql"),
		conn:        conn,
		dialect:     dialect,
	}, nil
}

// Connection implements Adapter.
func (a *MysqlAdapter) Connection() *database.Connection { return a.conn }

// AdapterType implements Adapter.
func (a *MysqlAdapter) AdapterType() string { return "mysql" }

// SetOptions implements Adapter.
func (a *MysqlAdapter) SetOptions(options Options) Adapter {
	a.setOptions(options)
	return a
}

// Connect implements Adapter.
func (a *MysqlAdapter) Connect(ctx context.Context) error {
	if err := a.conn.Connect(ctx); err != nil {
		return err
	}
	if row, err := a.FetchRow(ctx, "SELECT VERSION() AS v"); err == nil && row != nil {
		a.nativeUUIDVersion = fmt.Sprint(row["v"])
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

// QuoteTableName implements Adapter.
func (a *MysqlAdapter) QuoteTableName(name string) string { return a.conn.QuoteIdentifier(name) }

// QuoteColumnName implements Adapter.
func (a *MysqlAdapter) QuoteColumnName(name string) string { return a.conn.QuoteIdentifier(name) }

// ColumnTypes implements Adapter. Includes nativeuuid on MariaDB 10.7+.
func (a *MysqlAdapter) ColumnTypes() []string {
	types := slices.Clone(mysqlColumnTypes)
	if a.hasNativeUUID() {
		types = append(types, TypeNativeUUID)
	}
	return types
}

// IsValidColumnType implements Adapter.
func (a *MysqlAdapter) IsValidColumnType(c *Column) bool {
	if c.IsLiteralType() {
		return true
	}
	if c.Type() == TypeNativeUUID && a.hasNativeUUID() {
		return true
	}
	return slices.Contains(mysqlColumnTypes, c.Type())
}

// HasTable implements Adapter. A name "db.table" is looked up in that
// database first; names compare exactly.
func (a *MysqlAdapter) HasTable(ctx context.Context, name string) (bool, error) {
	if a.IsDryRunEnabled() && a.hasCreatedTable(a.QuoteTableName(name)) {
		return true, nil
	}
	if db, table, ok := strings.Cut(name, "."); ok {
		tables, err := a.dialect.ListTablesIn(ctx, db)
		if err == nil && slices.Contains(tables, table) {
			return true, nil
		}
		// A table name may itself contain a dot.
	}
	return a.dialect.HasTable(ctx, name)
}

// HasColumn implements Adapter. Column names compare case-insensitively. A
// missing table is an error.
func (a *MysqlAdapter) HasColumn(ctx context.Context, table, column string) (bool, error) {
	columns, err := a.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(columns, func(c schema.Column) bool { return strings.EqualFold(c.Name, column) }), nil
}

// HasIndex implements Adapter (see indexCovers).
func (a *MysqlAdapter) HasIndex(ctx context.Context, table string, columns ...string) (bool, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(indexes, func(ix schema.Index) bool { return indexCovers(ix, columns) }), nil
}

// HasIndexByName implements Adapter. The primary key is named "primary".
func (a *MysqlAdapter) HasIndexByName(ctx context.Context, table, name string) (bool, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(indexes, func(ix schema.Index) bool { return ix.Name == name }), nil
}

// CreateTable implements Adapter. The table options are the plugin's: `id`
// (an identity integer column, "id" unless false or a name), `signed` and
// `limit` for that column, `primary_key`, `engine` (InnoDB), `collation`
// (utf8mb4_unicode_ci, whose prefix is the character set), `comment` and
// `row_format`. Indexes are declared in the CREATE TABLE statement.
func (a *MysqlAdapter) CreateTable(ctx context.Context, table *TableDef, columns []*Column, indexes []*Index) error {
	options := Options{"engine": "InnoDB", "collation": "utf8mb4_unicode_ci"}
	for k, v := range table.Options() {
		options[k] = v
	}
	idName, err := idColumnName(options)
	if err != nil {
		return err
	}
	primary, err := primaryKeyColumns(options)
	if err != nil {
		return err
	}
	if idName != "" {
		useUnsigned, _ := core.AppConfig().Read("Migrations.unsigned_primary_keys").(bool)
		id := NewColumn().SetName(idName).SetType(TypeInteger)
		idOptions := Options{"identity": true, "signed": !useUnsigned}
		if signed, ok := options["signed"]; ok {
			idOptions["signed"] = signed
		}
		if limit, ok := options["limit"]; ok {
			idOptions["limit"] = limit
		}
		if _, err := id.SetOptions(idOptions); err != nil {
			return err
		}
		columns = append([]*Column{id}, columns...)
		if primary != nil && !slices.Equal(primary, []string{idName}) {
			return fmt.Errorf("%w: you cannot enable an auto incrementing ID field and a primary key", ErrInvalidArgument)
		}
		primary = []string{idName}
	}

	tableOptions, err := mysqlTableOptions(a.conn.Driver(), options)
	if err != nil {
		return err
	}
	defs := make([]string, 0, len(columns)+len(indexes)+1)
	for _, c := range columns {
		def, err := a.columnDefinitionSQL(c)
		if err != nil {
			return err
		}
		defs = append(defs, def)
	}
	if len(primary) > 0 {
		quoted := make([]string, len(primary))
		for i, name := range primary {
			quoted[i] = a.QuoteColumnName(name)
		}
		defs = append(defs, "PRIMARY KEY ("+strings.Join(quoted, ",")+")")
	}
	for _, index := range indexes {
		defs = append(defs, a.indexSQLDefinition(index))
	}
	sql := "CREATE TABLE " + a.QuoteTableName(table.Name()) + " (" + strings.Join(defs, ", ") + ") " + tableOptions
	if _, err = a.Execute(ctx, strings.TrimRight(sql, " ")); err != nil {
		return err
	}
	a.addCreatedTable(a.QuoteTableName(table.Name()))
	return nil
}

// mysqlTableOptions writes the ENGINE, CHARACTER SET, COLLATE, COMMENT and
// ROW_FORMAT clauses of CREATE TABLE. Engine, collation and row format are
// written into the statement as they are, so they must be names.
func mysqlTableOptions(driver database.Driver, options Options) (string, error) {
	word := func(key string) (string, error) {
		s, ok := options[key].(string)
		if !ok {
			return "", fmt.Errorf("%w: table option `%s` must be a string, not %T", ErrInvalidOption, key, options[key])
		}
		if s == "" || strings.ContainsFunc(s, func(r rune) bool {
			return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && r != '_'
		}) {
			return "", fmt.Errorf("%w: table option `%s` %q is not a name", ErrInvalidOption, key, s)
		}
		return s, nil
	}
	var b strings.Builder
	engine, err := word("engine")
	if err != nil {
		return "", err
	}
	b.WriteString("ENGINE = " + engine)
	if options["collation"] != nil {
		collation, err := word("collation")
		if err != nil {
			return "", err
		}
		charset, _, _ := strings.Cut(collation, "_")
		b.WriteString(" CHARACTER SET " + charset + " COLLATE " + collation)
	}
	if comment, ok := options["comment"]; ok && comment != nil {
		fmt.Fprintf(&b, " COMMENT=%s ", driver.Quote(fmt.Sprint(comment)))
	}
	if options["row_format"] != nil {
		format, err := word("row_format")
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, " ROW_FORMAT=%s ", format)
	}
	return b.String(), nil
}

// columnDefinitionSQL declares a column. enum and set columns, which the
// schema dialect does not know, are written here, as in the plugin.
func (a *MysqlAdapter) columnDefinitionSQL(c *Column) (string, error) {
	if c.Type() != TypeEnum && c.Type() != TypeSet {
		return a.dialect.ColumnDefinitionSQL(mysqlColumnData(schemaColumn(c), c.Type()))
	}
	quote := a.conn.Driver().Quote
	var b strings.Builder
	b.WriteString(a.QuoteColumnName(c.Name()) + " " + c.Type())
	if values := c.Values(); len(values) > 0 {
		quoted := make([]string, len(values))
		for i, v := range values {
			quoted[i] = quote(v)
		}
		b.WriteString("(" + strings.Join(quoted, ", ") + ")")
	}
	if c.Encoding() != "" {
		b.WriteString(" CHARACTER SET " + c.Encoding())
	}
	if c.Collation() != "" {
		b.WriteString(" COLLATE " + c.Collation())
	}
	if c.IsNull() {
		b.WriteString(" NULL")
	} else {
		b.WriteString(" NOT NULL")
	}
	if def := c.Default(); def != nil && def != "" && def != false {
		b.WriteString(" DEFAULT " + quote(fmt.Sprint(def)))
	}
	if c.Comment() != "" {
		b.WriteString(" COMMENT " + quote(c.Comment()))
	}
	return b.String(), nil
}

// mysqlColumnData is the plugin's MysqlAdapter::mapColumnData: it turns the
// plugin's types and limits into the schema dialect's.
func mysqlColumnData(data schema.Column, typ string) schema.Column {
	switch {
	case typ == TypeUUID:
		data.Type, data.Length = schema.TypeChar, new(36)
	case typ == TypeText && data.Length != nil:
		switch *data.Length {
		case MysqlTextLong:
			data.Length = new(schema.LengthLong)
		case MysqlTextMedium:
			data.Length = new(schema.LengthMedium)
		case MysqlTextTiny:
			data.Length = new(schema.LengthTiny)
		default:
			data.Length = nil
		}
	case slices.Contains([]string{TypeBlob, TypeTinyBlob, TypeMediumBlob, TypeLongBlob, TypeVarbinary, TypeBinary}, typ):
		if data.Length == nil {
			switch typ {
			case TypeTinyBlob:
				data.Length = new(schema.LengthTiny)
			case TypeMediumBlob:
				data.Length = new(schema.LengthMedium)
			case TypeLongBlob:
				data.Length = new(schema.LengthLong)
			}
		}
		if data.Length != nil && *data.Length == MysqlBlobRegular {
			data.Length = nil
		}
		if data.Length != nil && *data.Length > schema.LengthTiny {
			for _, bucket := range []int{schema.LengthTiny, schema.LengthMedium, schema.LengthLong} {
				if bucket >= *data.Length {
					data.Length = new(bucket)
					break
				}
			}
		}
		data.Type = schema.TypeBinary
		data.Fixed = typ == TypeBinary
	case typ == TypeMediumInteger:
		data.Type, data.Length = "mediumint", nil
	case typ == TypeInteger:
		if data.Length != nil && *data.Length == MysqlIntBig {
			data.Type = schema.TypeBigInteger
		}
		data.Length = nil
	case typ == TypeDouble:
		data.Type, data.Length = schema.TypeFloat, new(52)
	}
	return data
}

// indexSQLDefinition declares an index inside CREATE TABLE: [UNIQUE |
// FULLTEXT] KEY [name] (columns), with per-column order and prefix lengths.
func (a *MysqlAdapter) indexSQLDefinition(index *Index) string {
	var b strings.Builder
	switch index.Type() {
	case IndexUnique:
		b.WriteString("UNIQUE ")
	case IndexFulltext:
		b.WriteString("FULLTEXT ")
	}
	b.WriteString("KEY")
	if index.Name() != "" {
		b.WriteString(" " + a.QuoteColumnName(index.Name()))
	}
	order := index.Order()
	parts := make([]string, len(index.Columns()))
	for i, column := range index.Columns() {
		part := a.QuoteColumnName(column)
		if limit := index.ColumnLimits()[column]; limit > 0 {
			part += "(" + strconv.Itoa(limit) + ")"
		}
		if o := order[column]; o != "" {
			part += " " + o
		}
		parts[i] = part
	}
	b.WriteString(" (" + strings.Join(parts, ","))
	if limit := index.Limit(); limit > 0 && index.ColumnLimits() == nil {
		b.WriteString("(" + strconv.Itoa(limit) + ")")
	}
	b.WriteString(")")
	return b.String()
}

// Columns implements Adapter, porting MysqlAdapter::getColumns.
func (a *MysqlAdapter) Columns(ctx context.Context, table string) ([]*Column, error) {
	records, err := a.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return nil, err
	}
	rawTypes := map[string]string{}
	rows, err := fetchAll(ctx, a.conn, "SHOW COLUMNS FROM "+a.QuoteTableName(table))
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		rawTypes[row["Field"].String] = strings.ToLower(row["Type"].String)
	}
	columns := make([]*Column, 0, len(records))
	for _, rec := range records {
		typ, length := mapMysqlColumnType(rec, rawTypes[rec.Name])
		col := NewColumn().
			SetName(rec.Name).
			SetNull(rec.Null == nil || *rec.Null).
			SetType(typ).
			SetLimit(length).
			SetDefault(rec.Default).
			SetScale(rec.Precision).
			SetComment(rec.Comment)
		if rec.Unsigned {
			col.SetSigned(false)
		}
		if rec.AutoIncrement {
			col.SetIdentity(true)
		}
		if rec.OnUpdate != "" {
			col.SetUpdate(rec.OnUpdate)
		}
		columns = append(columns, col)
	}
	return columns, nil
}

func mapMysqlColumnType(rec schema.Column, rawType string) (string, *int) {
	typ, length := rec.Type, rec.Length
	switch typ {
	case schema.TypeDatetimeFractional:
		typ = TypeDatetime
		if rec.Precision != nil {
			length = rec.Precision
		}
	case schema.TypeTimestampFractional:
		typ = TypeTimestamp
		if rec.Precision != nil {
			length = rec.Precision
		}
	case schema.TypeBinary:
		if strings.Contains(rawType, "blob") {
			switch {
			case strings.Contains(rawType, "tinyblob"):
				return TypeTinyBlob, new(MysqlBlobTiny)
			case strings.Contains(rawType, "mediumblob"):
				return TypeMediumBlob, new(MysqlBlobMedium)
			case strings.Contains(rawType, "longblob"):
				return TypeLongBlob, new(MysqlBlobLong)
			default:
				return TypeBlob, new(MysqlBlobRegular)
			}
		}
	}
	return typ, length
}

// DropTable implements Adapter.
func (a *MysqlAdapter) DropTable(ctx context.Context, name string) error {
	a.removeCreatedTable(a.QuoteTableName(name))
	_, err := a.Execute(ctx, "DROP TABLE "+a.QuoteTableName(name))
	return err
}

// TruncateTable implements Adapter.
func (a *MysqlAdapter) TruncateTable(ctx context.Context, name string) error {
	_, err := a.Execute(ctx, "TRUNCATE TABLE "+a.QuoteTableName(name))
	return err
}

// CreateDatabase implements Adapter.
func (a *MysqlAdapter) CreateDatabase(ctx context.Context, name string, options Options) error {
	charset := "utf8"
	if cs, ok := options["charset"].(string); ok && cs != "" {
		charset = cs
	}
	var sql string
	if col, ok := options["collation"].(string); ok && col != "" {
		sql = fmt.Sprintf("CREATE DATABASE %s DEFAULT CHARACTER SET `%s` COLLATE `%s`", a.QuoteTableName(name), charset, col)
	} else {
		sql = fmt.Sprintf("CREATE DATABASE %s DEFAULT CHARACTER SET `%s`", a.QuoteTableName(name), charset)
	}
	if _, err := a.Execute(ctx, sql); err != nil {
		return err
	}
	_, err := a.Execute(ctx, "USE "+a.QuoteTableName(name))
	return err
}

// HasDatabase implements Adapter.
func (a *MysqlAdapter) HasDatabase(ctx context.Context, name string) (bool, error) {
	rows, err := a.FetchAll(ctx, "SELECT SCHEMA_NAME FROM INFORMATION_SCHEMA.SCHEMATA WHERE SCHEMA_NAME = ?", name)
	if err != nil {
		return false, err
	}
	return len(rows) > 0, nil
}

// DropDatabase implements Adapter.
func (a *MysqlAdapter) DropDatabase(ctx context.Context, name string) error {
	_, err := a.Execute(ctx, "DROP DATABASE IF EXISTS "+a.QuoteTableName(name))
	a.clearCreatedTables()
	return err
}

// Execute implements Adapter.
func (a *MysqlAdapter) Execute(ctx context.Context, sql string, params ...any) (int64, error) {
	return a.executeSQL(ctx, a.conn, sql, params...)
}

// Query implements Adapter.
func (a *MysqlAdapter) Query(ctx context.Context, sql string, params ...any) (*database.Statement, error) {
	return a.conn.Query(ctx, sql, params...)
}

// FetchRow implements Adapter.
func (a *MysqlAdapter) FetchRow(ctx context.Context, sql string, params ...any) (map[string]any, error) {
	return fetchRowAny(ctx, a.conn, sql, params...)
}

// FetchAll implements Adapter.
func (a *MysqlAdapter) FetchAll(ctx context.Context, sql string, params ...any) ([]map[string]any, error) {
	return fetchAllAny(ctx, a.conn, sql, params...)
}

// SelectBuilder implements Adapter.
func (a *MysqlAdapter) SelectBuilder() *database.SelectQuery { return a.conn.SelectQuery() }

// InsertBuilder implements Adapter.
func (a *MysqlAdapter) InsertBuilder(table string) *database.InsertQuery {
	return a.conn.InsertQuery(table)
}

// UpdateBuilder implements Adapter.
func (a *MysqlAdapter) UpdateBuilder(table string) *database.UpdateQuery {
	return a.conn.UpdateQuery(table)
}

// DeleteBuilder implements Adapter.
func (a *MysqlAdapter) DeleteBuilder(table string) *database.DeleteQuery {
	return a.conn.DeleteQuery(table)
}

// CastToBool implements Adapter.
func (a *MysqlAdapter) CastToBool(v bool) any { return boolAsInt(v) }

// ToggleBreakpoint implements Adapter.
func (a *MysqlAdapter) ToggleBreakpoint(ctx context.Context, version int64) error {
	return toggleBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, version)
}

// SetBreakpoint implements Adapter.
func (a *MysqlAdapter) SetBreakpoint(ctx context.Context, version int64) error {
	return markBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsInt, version, true)
}

// UnsetBreakpoint implements Adapter.
func (a *MysqlAdapter) UnsetBreakpoint(ctx context.Context, version int64) error {
	return markBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsInt, version, false)
}

// ResetAllBreakpoints implements Adapter.
func (a *MysqlAdapter) ResetAllBreakpoints(ctx context.Context) (int64, error) {
	return resetAllBreakpointsSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsInt)
}

// CreateSchemaTable implements Adapter.
func (a *MysqlAdapter) CreateSchemaTable(ctx context.Context) error {
	return createSchemaTable(ctx, a, a.schemaTable)
}

// VersionLog implements Adapter.
func (a *MysqlAdapter) VersionLog(ctx context.Context) ([]VersionLogEntry, error) {
	return versionLog(ctx, &a.baseAdapter, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName)
}

// Migrated implements Adapter.
func (a *MysqlAdapter) Migrated(ctx context.Context, version int64, name, direction string, start, end time.Time) error {
	return migrated(ctx, a, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, version, name, direction, start, end)
}

// Transactional runs fn in a transaction of the adapter's connection.
func (a *MysqlAdapter) Transactional(ctx context.Context, fn func(ctx context.Context) error) error {
	return a.conn.Transactional(ctx, fn)
}
