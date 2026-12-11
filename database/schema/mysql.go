package schema

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/database"
)

// MysqlDialect describes and declares tables on a MySQL or MariaDB
// connection. It ports CakePHP's MysqlSchemaDialect.
type MysqlDialect struct {
	conn   *database.Connection
	driver database.Driver
	// serverVersion is conn.ServerVersion; tests replace it to describe as
	// an older server would.
	serverVersion func(context.Context) (string, error)
}

// NewMysqlDialect returns the dialect for a connection whose driver is MySQL.
func NewMysqlDialect(conn *database.Connection) (*MysqlDialect, error) {
	if name := conn.Driver().Name(); name != "Mysql" {
		return nil, fmt.Errorf("%w: the MySQL schema dialect cannot be used with the %s driver", ErrSchema, name)
	}
	return &MysqlDialect{conn: conn, driver: conn.Driver(), serverVersion: conn.ServerVersion}, nil
}

var (
	mysqlColumnType = regexp.MustCompile(`(?i)([a-z]+)(?:\(([0-9,]+)\))?\s*([a-z]+)?`)
	// A text, binary, JSON or spatial default comes back as
	// _utf8mb4\'abc\', or wrapped in a function as fn(_utf8mb4\'abc\').
	mysqlCharsetDefault  = regexp.MustCompile(`(?s)^_(?:[a-zA-Z0-9]+?)\\'(.*)\\'$`)
	mysqlCharsetFunction = regexp.MustCompile(`(?s)^([a-zA-Z0-9_]*\()(_[a-zA-Z0-9]+)\\'(.*)\\'\)$`)
	mysqlLengthNames     = map[string]int{"tiny": LengthTiny, "medium": LengthMedium, "long": LengthLong}
	geospatialTypes      = []string{TypeGeometry, TypePoint, TypeLinestring, TypePolygon}
)

// splitTableName splits "db.table"; a bare name is in the connection's
// database.
func (d *MysqlDialect) splitTableName(table string) (string, string) {
	if db, name, ok := strings.Cut(table, "."); ok {
		return db, name
	}
	return d.driver.Config().Database, table
}

// convertColumn reads a MySQL column type such as "int(11) unsigned" into an
// abstract type with its length, precision and signedness.
func (d *MysqlDialect) convertColumn(declared string) (Column, error) {
	m := mysqlColumnType.FindStringSubmatch(declared)
	if m == nil {
		return Column{}, fmt.Errorf("%w: unable to parse column type from `%s`", ErrSchema, declared)
	}
	col := strings.ToLower(m[1])
	var length, precision *int
	if m[2] != "" {
		l, p, _ := strings.Cut(m[2], ",")
		length, precision = new(phpInt(l)), new(phpInt(p))
	}
	lengthIs := func(n int) bool { return length != nil && *length == n }
	unsigned := strings.EqualFold(m[3], "unsigned")

	if c, ok := typeSpecificColumn(col, length, precision, d.driver); ok {
		return c, nil
	}
	switch {
	case col == "date" || col == "time" || col == "year":
		return Column{Type: col}, nil
	case col == "datetime" || col == "timestamp":
		if length != nil && *length > 0 {
			return Column{Type: col + "fractional", Precision: length}, nil
		}
		return Column{Type: col, Precision: length}, nil
	case (col == "tinyint" && lengthIs(1)) || col == "boolean":
		return Column{Type: TypeBoolean}, nil
	case col == "bit":
		return Column{Type: TypeBit, Length: length}, nil
	case strings.Contains(col, "bigint"):
		return Column{Type: TypeBigInteger, Unsigned: unsigned}, nil
	case col == "tinyint":
		return Column{Type: TypeTinyInteger, Unsigned: unsigned}, nil
	case col == "smallint":
		return Column{Type: TypeSmallInteger, Unsigned: unsigned}, nil
	case col == "int" || col == "integer" || col == "mediumint":
		return Column{Type: TypeInteger, Unsigned: unsigned}, nil
	case col == "char" && lengthIs(36):
		return Column{Type: TypeUUID}, nil
	case col == "char":
		return Column{Type: TypeChar, Length: length}, nil
	case strings.Contains(col, "char"):
		return Column{Type: TypeString, Length: length}, nil
	case strings.Contains(col, "text"):
		var l *int
		if n, ok := mysqlLengthNames[col[:len(col)-4]]; ok {
			l = new(n)
		}
		return Column{Type: TypeText, Length: l}, nil
	case col == "binary" && lengthIs(16):
		return Column{Type: TypeBinaryUUID}, nil
	case col == "uuid":
		return Column{Type: TypeNativeUUID}, nil
	case strings.Contains(col, "blob") || col == "binary" || col == "varbinary":
		l := length
		if n, ok := mysqlLengthNames[col[:len(col)-4]]; ok {
			l = new(n)
		}
		return Column{Type: TypeBinary, Length: l, Fixed: col == "binary"}, nil
	case strings.Contains(col, "float") || strings.Contains(col, "double"):
		return Column{Type: TypeFloat, Length: length, Precision: precision, Unsigned: unsigned}, nil
	case strings.Contains(col, "decimal"):
		return Column{Type: TypeDecimal, Length: length, Precision: precision, Unsigned: unsigned}, nil
	case strings.Contains(col, "json"):
		return Column{Type: TypeJSON}, nil
	case slices.Contains(geospatialTypes, col):
		return Column{Type: col}, nil
	}
	return Column{Type: TypeString}, nil
}

// parseDefault reads a column default as SHOW FULL COLUMNS reports it. The
// charset marker MySQL puts on text, binary, JSON and spatial defaults is
// removed, and MariaDB's current_timestamp() reads as CURRENT_TIMESTAMP.
func parseMysqlDefault(typ string, def sql.NullString, maria ...bool) any {
	if !def.Valid {
		return nil
	}
	value := def.String
	if slices.Contains(geospatialTypes, typ) || typ == TypeBinary || typ == TypeJSON || typ == TypeText {
		value = mysqlCharsetDefault.ReplaceAllString(value, "$1")
		value = mysqlCharsetFunction.ReplaceAllString(value, "$1'$3')")
	}
	if len(maria) > 0 && maria[0] && slices.Contains(dateTimeTypes, typ) && value == "current_timestamp()" {
		return "CURRENT_TIMESTAMP"
	}
	return value
}

// DescribeColumns returns the columns of a table in their declared order.
// On MySQL 8.0.1 and later a spatial column carries the SRID it was declared
// with; MariaDB does not report one.
func (d *MysqlDialect) DescribeColumns(ctx context.Context, table string) (_ []Column, err error) {
	defer wrapDescribeError(&err, "columns", table)
	rows, err := queryRows(ctx, d.conn, "SHOW FULL COLUMNS FROM "+d.driver.QuoteIdentifier(table))
	if err != nil {
		return nil, err
	}
	version, err := d.serverVersion(ctx)
	if err != nil {
		return nil, err
	}
	m, mysql := d.driver.(*database.Mysql)
	columns, err := d.columnsFromRows(rows, mysql && m.IsMariadb(version))
	if err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(columns, func(c Column) bool { return slices.Contains(geospatialTypes, c.Type) }) {
		return columns, nil
	}
	srids, err := d.describeGeometryColumns(ctx, table)
	if err != nil {
		return nil, err
	}
	return withSrids(columns, srids), nil
}

// columnsFromRows turns the rows of SHOW FULL COLUMNS into Columns.
func (d *MysqlDialect) columnsFromRows(rows []map[string]sql.NullString, maria ...bool) ([]Column, error) {
	columns := make([]Column, 0, len(rows))
	for _, row := range rows {
		c, err := d.convertColumn(row["Type"].String)
		if err != nil {
			return nil, err
		}
		c.Name = row["Field"].String
		c.Null = new(row["Null"].String == "YES")
		c.Default = parseMysqlDefault(c.Type, row["Default"], maria...)
		c.Collate = row["Collation"].String
		if c.Comment == "" {
			c.Comment = row["Comment"].String
		}
		extra := strings.TrimSpace(row["Extra"].String)
		if extra == "auto_increment" {
			c.AutoIncrement = true
		}
		if strings.HasSuffix(extra, "on update CURRENT_TIMESTAMP") || strings.HasSuffix(extra, "on update current_timestamp()") {
			c.OnUpdate = "CURRENT_TIMESTAMP"
		}
		columns = append(columns, c)
	}
	return columns, nil
}

// describeGeometryColumns reads the SRID of each spatial column from
// information_schema.ST_GEOMETRY_COLUMNS, by column name. MariaDB and MySQL
// before 8.0.1 have no such view, and report none. A column with no SRID
// constraint is absent or reads NULL there.
func (d *MysqlDialect) describeGeometryColumns(ctx context.Context, table string) (map[string]int, error) {
	version, err := d.serverVersion(ctx)
	if err != nil {
		return nil, err
	}
	if m, ok := d.driver.(*database.Mysql); !ok || m.IsMariadb(version) || database.CompareVersions(m.NormalizeVersion(version), "8.0.1") < 0 {
		return nil, nil
	}
	db, name := d.splitTableName(table)
	rows, err := queryRows(ctx, d.conn, `SELECT COLUMN_NAME AS name, SRS_ID AS srid
		FROM information_schema.ST_GEOMETRY_COLUMNS
		WHERE TABLE_NAME = ? AND TABLE_SCHEMA = ?`, name, db)
	if err != nil {
		return nil, err
	}
	srids := map[string]int{}
	for _, row := range rows {
		if row["srid"].Valid {
			srids[row["name"].String] = phpInt(row["srid"].String)
		}
	}
	return srids, nil
}

// withSrids sets the SRID of each column named in srids.
func withSrids(columns []Column, srids map[string]int) []Column {
	for i := range columns {
		if srid, ok := srids[columns[i].Name]; ok {
			columns[i].Srid = new(srid)
		}
	}
	return columns
}

// DescribeIndexes returns the indexes, unique constraints and primary key of
// a table, in the order SHOW INDEXES lists them. The primary key is named
// "primary".
func (d *MysqlDialect) DescribeIndexes(ctx context.Context, table string) (_ []Index, err error) {
	defer wrapDescribeError(&err, "indexes", table)
	rows, err := queryRows(ctx, d.conn, "SHOW INDEXES FROM "+d.driver.QuoteIdentifier(table))
	if err != nil {
		return nil, err
	}
	return mysqlIndexes(rows), nil
}

// mysqlIndexes groups the rows of SHOW INDEXES into Indexes. A key part on
// an expression (MySQL 8's functional key parts) has no column name: the
// ordinary columns stay in Columns and functional key parts are kept in
// Expressions by position so DDL can reproduce the whole key.
func mysqlIndexes(rows []map[string]sql.NullString) []Index {
	var indexes []Index
	at := map[string]int{}
	for _, row := range rows {
		name := row["Key_name"].String
		typ := ""
		if name == "PRIMARY" {
			name, typ = ConstraintPrimary, ConstraintPrimary
		}
		switch {
		case row["Index_type"].String == "FULLTEXT":
			typ = IndexFulltext
		case typ == ConstraintPrimary:
		case row["Non_unique"].String == "0":
			typ = ConstraintUnique
		default:
			typ = IndexIndex
		}
		i, ok := at[name]
		if !ok {
			i = len(indexes)
			at[name] = i
			indexes = append(indexes, Index{Name: name, Type: typ, Columns: []string{}, Length: map[string]int{}})
		}
		column := row["Column_name"]
		if column.Valid {
			indexes[i].Columns = append(indexes[i].Columns, column.String)
		} else if expression := row["Expression"]; expression.Valid {
			if indexes[i].Expressions == nil {
				indexes[i].Expressions = map[int]string{}
			}
			indexes[i].Expressions[phpInt(row["Seq_in_index"].String)-1] = expression.String
		}
		if sub := phpInt(row["Sub_part"].String); sub != 0 {
			indexes[i].Length[column.String] = sub
		}
	}
	return slices.DeleteFunc(indexes, func(idx Index) bool { return len(idx.Columns) == 0 && len(idx.Expressions) == 0 })
}

// DescribeForeignKeys returns the foreign keys of a table, a key's columns
// in their ordinal order.
func (d *MysqlDialect) DescribeForeignKeys(ctx context.Context, table string) (_ []ForeignKey, err error) {
	defer wrapDescribeError(&err, "foreign keys", table)
	database, name := d.splitTableName(table)
	rows, err := queryRows(ctx, d.conn, `SELECT kcu.CONSTRAINT_NAME, kcu.COLUMN_NAME, kcu.REFERENCED_TABLE_NAME,
		kcu.REFERENCED_COLUMN_NAME, rc.UPDATE_RULE, rc.DELETE_RULE
		FROM information_schema.key_column_usage AS kcu
		INNER JOIN information_schema.referential_constraints AS rc
		ON (kcu.CONSTRAINT_NAME = rc.CONSTRAINT_NAME AND kcu.CONSTRAINT_SCHEMA = rc.CONSTRAINT_SCHEMA)
		WHERE kcu.TABLE_SCHEMA = ? AND kcu.TABLE_NAME = ? AND rc.TABLE_NAME = ?
		ORDER BY kcu.ORDINAL_POSITION ASC`, database, name, name)
	if err != nil {
		return nil, err
	}
	var keys []ForeignKey
	at := map[string]int{}
	for _, row := range rows {
		key := row["CONSTRAINT_NAME"].String
		i, ok := at[key]
		if !ok {
			i = len(keys)
			at[key] = i
			keys = append(keys, ForeignKey{
				Name:            key,
				ReferencedTable: row["REFERENCED_TABLE_NAME"].String,
				Update:          convertOnClause(row["UPDATE_RULE"].String),
				Delete:          convertOnClause(row["DELETE_RULE"].String),
			})
		}
		keys[i].Columns = append(keys[i].Columns, row["COLUMN_NAME"].String)
		keys[i].ReferencedColumns = append(keys[i].ReferencedColumns, row["REFERENCED_COLUMN_NAME"].String)
	}
	return keys, nil
}

// DescribeCheckConstraints returns the CHECK constraints of a table, sorted
// by name. A server without them (MySQL before 8.0.16, MariaDB before
// 10.2.1) has none, and is not asked. MariaDB names a column-level CHECK
// after its column, so two tables can each have one of the same name; the
// query matches the table too, which CakePHP does not.
func (d *MysqlDialect) DescribeCheckConstraints(ctx context.Context, table string) (_ []CheckConstraint, err error) {
	defer wrapDescribeError(&err, "check constraints", table)
	version, err := d.serverVersion(ctx)
	if err != nil {
		return nil, err
	}
	if !d.driver.Supports(database.FeatureCheckConstraints, version) {
		return nil, nil
	}
	sameTable := ""
	if m, ok := d.driver.(*database.Mysql); ok && m.IsMariadb(version) {
		// MySQL's CHECK_CONSTRAINTS has no TABLE_NAME; its check names are
		// unique in a schema.
		sameTable = " AND tc.TABLE_NAME = cc.TABLE_NAME"
	}
	db, name := d.splitTableName(table)
	rows, err := queryRows(ctx, d.conn, `SELECT cc.CONSTRAINT_NAME AS name, cc.CHECK_CLAUSE AS expression
		FROM INFORMATION_SCHEMA.CHECK_CONSTRAINTS AS cc
		INNER JOIN INFORMATION_SCHEMA.TABLE_CONSTRAINTS AS tc ON (
			tc.CONSTRAINT_SCHEMA = cc.CONSTRAINT_SCHEMA AND tc.CONSTRAINT_NAME = cc.CONSTRAINT_NAME`+sameTable+`)
		WHERE tc.CONSTRAINT_SCHEMA = ? AND tc.TABLE_NAME = ? AND tc.CONSTRAINT_TYPE = 'CHECK'
		ORDER BY cc.CONSTRAINT_NAME`, db, name)
	if err != nil {
		return nil, err
	}
	var out []CheckConstraint
	for _, row := range rows {
		out = append(out, CheckConstraint{Name: row["name"].String, Expression: row["expression"].String})
	}
	return out, nil
}

// ListTables returns the names of the tables and views of the connection's
// database, sorted.
func (d *MysqlDialect) ListTables(ctx context.Context) ([]string, error) {
	return d.ListTablesIn(ctx, d.driver.Config().Database)
}

// ListTablesIn returns the names of the tables and views of a database,
// sorted.
func (d *MysqlDialect) ListTablesIn(ctx context.Context, database string) ([]string, error) {
	return d.names(ctx, `SELECT TABLE_NAME FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_TYPE IN ('BASE TABLE', 'VIEW') ORDER BY TABLE_NAME`, database)
}

// ListTablesWithoutViews returns the names of the tables, sorted.
func (d *MysqlDialect) ListTablesWithoutViews(ctx context.Context) ([]string, error) {
	return d.names(ctx, `SELECT TABLE_NAME FROM information_schema.TABLES
		WHERE TABLE_SCHEMA = ? AND TABLE_TYPE = 'BASE TABLE' ORDER BY TABLE_NAME`, d.driver.Config().Database)
}

// HasTable reports whether a table or view of that exact name exists in the
// connection's database.
func (d *MysqlDialect) HasTable(ctx context.Context, table string) (bool, error) {
	tables, err := d.ListTables(ctx)
	return slices.Contains(tables, table), err
}

var (
	mysqlTypeMap = map[string]string{
		TypeTinyInteger:         " TINYINT",
		TypeSmallInteger:        " SMALLINT",
		TypeInteger:             " INTEGER",
		TypeBigInteger:          " BIGINT",
		TypeBinaryUUID:          " BINARY(16)",
		TypeBoolean:             " BOOLEAN",
		TypeFloat:               " FLOAT",
		TypeDecimal:             " DECIMAL",
		TypeDate:                " DATE",
		TypeTime:                " TIME",
		TypeDatetime:            " DATETIME",
		TypeDatetimeFractional:  " DATETIME",
		TypeTimestamp:           " TIMESTAMP",
		TypeTimestampFractional: " TIMESTAMP",
		TypeTimestampTimezone:   " TIMESTAMP",
		TypeChar:                " CHAR",
		TypeUUID:                " CHAR(36)",
		TypeNativeUUID:          " UUID",
		TypeJSON:                " JSON",
		TypeGeometry:            " GEOMETRY",
		TypePoint:               " POINT",
		TypeLinestring:          " LINESTRING",
		TypePolygon:             " POLYGON",
		TypeBit:                 " BIT",
	}
	mysqlHasLength = []string{TypeInteger, TypeChar, TypeSmallInteger, TypeTinyInteger, TypeString, TypeBinary, TypeBit}
	mysqlUnsigned  = []string{TypeTinyInteger, TypeSmallInteger, TypeInteger, TypeBigInteger, TypeFloat, TypeDecimal}
	mysqlCollated  = []string{TypeText, TypeChar, TypeString, TypeUUID}
	dateTimeTypes  = []string{TypeDatetime, TypeDatetimeFractional, TypeTimestamp, TypeTimestampFractional, TypeTimestampTimezone}
)

// lengthName returns "tiny", "medium" or "long" for the lengths that select
// MySQL's sized TEXT and BLOB types.
func lengthName(length *int) (string, bool) {
	if length == nil {
		return "", false
	}
	for name, n := range mysqlLengthNames {
		if n == *length {
			return name, true
		}
	}
	return "", false
}

// ColumnDefinitionSQL writes the SQL that declares a column in CREATE TABLE.
// gocake assumes a server with native JSON (MySQL 5.7, MariaDB 10.2.7).
func (d *MysqlDialect) ColumnDefinitionSQL(c Column) (string, error) {
	var b strings.Builder
	b.WriteString(d.driver.QuoteIdentifier(c.Name))
	length := c.Length
	hasLength := slices.Contains(mysqlHasLength, c.Type)
	hasUnsigned := slices.Contains(mysqlUnsigned, c.Type)
	if sqlType, ok := mysqlTypeMap[c.Type]; ok {
		b.WriteString(sqlType)
	} else {
		switch c.Type {
		case TypeString:
			b.WriteString(" VARCHAR")
			if length == nil {
				length = new(255)
			}
		case TypeText:
			if name, ok := lengthName(length); ok {
				b.WriteString(" " + strings.ToUpper(name) + "TEXT")
			} else {
				b.WriteString(" TEXT")
			}
		case TypeBinary:
			switch name, ok := lengthName(length); {
			case ok:
				b.WriteString(" " + strings.ToUpper(name) + "BLOB")
				length = nil
			case length == nil || *length == 0:
				b.WriteString(" BLOB")
			case c.Fixed:
				b.WriteString(" BINARY")
			default:
				b.WriteString(" VARBINARY")
			}
		default:
			b.WriteString(" " + strings.ToUpper(c.Type))
			hasLength, hasUnsigned = true, true
		}
	}
	if hasLength && length != nil {
		fmt.Fprintf(&b, "(%d)", *length)
	}
	if (c.Type == TypeFloat || c.Type == TypeDecimal) && length != nil {
		if c.Precision != nil {
			fmt.Fprintf(&b, "(%d,%d)", *length, *c.Precision)
		} else {
			fmt.Fprintf(&b, "(%d)", *length)
		}
	}
	if (c.Type == TypeDatetimeFractional || c.Type == TypeTimestampFractional) && c.Precision != nil {
		fmt.Fprintf(&b, "(%d)", *c.Precision)
	}
	if hasUnsigned && c.Unsigned {
		b.WriteString(" UNSIGNED")
	}
	if slices.Contains(mysqlCollated, c.Type) && c.Collate != "" {
		b.WriteString(" COLLATE " + mysqlCollation(c.Collate))
	}
	if c.Null != nil && !*c.Null {
		b.WriteString(" NOT NULL")
	}
	def := c.Default
	if c.AutoIncrement {
		b.WriteString(" AUTO_INCREMENT")
		def = nil
	}
	if c.Null != nil && *c.Null && (c.Type == TypeTimestamp || c.Type == TypeTimestampFractional || c.Type == TypeTimestampTimezone) {
		b.WriteString(" NULL")
		def = nil
	}
	if c.Srid != nil && slices.Contains(geospatialTypes, c.Type) {
		fmt.Fprintf(&b, " SRID %d", *c.Srid)
	}
	if def != nil && (slices.Contains(geospatialTypes, c.Type) || c.Type == TypeBinary || c.Type == TypeText || c.Type == TypeJSON) {
		// Spatial, blob, text and JSON defaults must be expressions.
		value, err := database.SchemaValue(d.driver, def)
		if err != nil {
			return "", fmt.Errorf("column %q default: %w", c.Name, err)
		}
		b.WriteString(" DEFAULT (" + value + ")")
		def = nil
	}
	if s, ok := def.(string); ok && slices.Contains(dateTimeTypes, c.Type) && strings.Contains(strings.ToLower(s), "current_timestamp") {
		b.WriteString(" DEFAULT CURRENT_TIMESTAMP")
		if c.Precision != nil {
			fmt.Fprintf(&b, "(%d)", *c.Precision)
		}
		def = nil
	}
	if def != nil {
		value, err := database.SchemaValue(d.driver, def)
		if err != nil {
			return "", fmt.Errorf("column %q default: %w", c.Name, err)
		}
		b.WriteString(" DEFAULT " + value)
	}
	if c.Comment != "" {
		b.WriteString(" COMMENT " + d.driver.Quote(c.Comment))
	}
	if c.OnUpdate != "" {
		b.WriteString(" ON UPDATE " + mysqlOnUpdate(d.driver, c.OnUpdate))
	}
	return b.String(), nil
}

var (
	mysqlCollationName = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
	mysqlOnUpdateValue = regexp.MustCompile(`(?i)^(CURRENT_TIMESTAMP|NOW|LOCALTIME|LOCALTIMESTAMP)(\(\d*\))?$`)
)

// mysqlCollation writes a collation name as CakePHP does, bare, when it is
// one; anything else is quoted as an identifier with the backtick doubled,
// so a column's collation cannot carry SQL (MySQL then reports an unknown
// collation).
func mysqlCollation(name string) string {
	if mysqlCollationName.MatchString(name) {
		return name
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// mysqlOnUpdate writes an ON UPDATE value as CakePHP does when it is one
// of the current-time functions MySQL accepts there; anything else is
// written as a string literal, which MySQL refuses, so the value cannot
// carry SQL.
func mysqlOnUpdate(driver database.Driver, value string) string {
	if mysqlOnUpdateValue.MatchString(value) {
		return value
	}
	return driver.Quote(value)
}

func (d *MysqlDialect) names(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := queryRows(ctx, d.conn, query, args...)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row["TABLE_NAME"].String)
	}
	return out, nil
}
