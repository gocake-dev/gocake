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

// PostgresDefaultSrid is the spatial reference system of a geospatial column
// that does not state one.
const PostgresDefaultSrid = 4326

// PostgresDialect describes and declares tables on a PostgreSQL connection.
// It ports CakePHP's PostgresSchemaDialect. gocake assumes PostgreSQL 10 or
// later, so auto-incrementing columns are identity columns, never SERIAL.
type PostgresDialect struct {
	conn   *database.Connection
	driver database.Driver
}

// NewPostgresDialect returns the dialect for a connection whose driver is
// PostgreSQL.
func NewPostgresDialect(conn *database.Connection) (*PostgresDialect, error) {
	if name := conn.Driver().Name(); name != "Postgres" {
		return nil, fmt.Errorf("%w: the PostgreSQL schema dialect cannot be used with the %s driver", ErrSchema, name)
	}
	return &PostgresDialect{conn: conn, driver: conn.Driver()}, nil
}

var (
	postgresColumnType = regexp.MustCompile(`(?i)([a-z\s]+)(?:\(([0-9,]+)\))?`)
	postgresQuotedCast = regexp.MustCompile(`(?s)^'(.*)'(?:::.*)$`)
	postgresCheck      = regexp.MustCompile(`(?is)^CHECK \((.*)\)$`)
)

// Schema returns the schema tables live in when their name has none: the
// connection's search path, "public" by default.
func (d *PostgresDialect) Schema() string {
	if s := d.driver.Config().Schema; s != "" {
		return s
	}
	return "public"
}

// SplitTableName splits "schema.table"; a bare name is in the connection's
// schema.
func (d *PostgresDialect) SplitTableName(table string) (string, string) {
	if schema, name, ok := strings.Cut(table, "."); ok {
		name, _, _ = strings.Cut(name, ".")
		return schema, name
	}
	return d.Schema(), table
}

// convertColumn reads a PostgreSQL data type such as "character varying" or
// "timestamp with time zone" into an abstract type and length.
func (d *PostgresDialect) convertColumn(declared string) (Column, error) {
	m := postgresColumnType.FindStringSubmatch(declared)
	if m == nil {
		return Column{}, fmt.Errorf("%w: unable to parse column type from `%s`", ErrSchema, declared)
	}
	col := strings.ToLower(m[1])
	var length *int
	if m[2] != "" {
		l, _, _ := strings.Cut(m[2], ",")
		length = new(phpInt(l))
	}
	if c, ok := typeSpecificColumn(col, length, nil, d.driver); ok {
		return c, nil
	}
	switch {
	case slices.Contains([]string{"date", "time", "boolean", "inet", "cidr", "macaddr", "citext", "interval"}, col):
		return Column{Type: col}, nil
	case col == "timestamptz" || col == "timestamp with time zone":
		return Column{Type: TypeTimestampTimezone}, nil
	case strings.Contains(col, "timestamp"):
		return Column{Type: TypeTimestampFractional}, nil
	case strings.Contains(col, "time"):
		return Column{Type: TypeTime}, nil
	case col == "serial" || col == "integer":
		return Column{Type: TypeInteger, Length: new(10)}, nil
	case col == "bigserial" || col == "bigint":
		return Column{Type: TypeBigInteger, Length: new(20)}, nil
	case col == "smallint":
		return Column{Type: TypeSmallInteger, Length: new(5)}, nil
	case col == "uuid":
		return Column{Type: TypeUUID}, nil
	case col == "char":
		return Column{Type: TypeChar, Length: length}, nil
	case strings.Contains(col, "character"):
		return Column{Type: TypeString, Length: length}, nil
	case strings.Contains(col, "money") || col == "string":
		// money is text with a currency sign before the number.
		return Column{Type: TypeString, Length: length}, nil
	case strings.Contains(col, "text"):
		return Column{Type: TypeText}, nil
	case col == "bytea":
		return Column{Type: TypeBinary}, nil
	case col == "real" || strings.Contains(col, "double"):
		return Column{Type: TypeFloat}, nil
	case strings.Contains(col, "numeric") || strings.Contains(col, "decimal"):
		return Column{Type: TypeDecimal}, nil
	case strings.Contains(col, "json"):
		return Column{Type: TypeJSON}, nil
	case col == "geometry" || col == "geography":
		return Column{Type: col}, nil
	}
	return Column{Type: TypeString, Length: length}, nil
}

// postgresColumnRow is a row of the column query, the fields of
// information_schema.columns that a column description reads.
type postgresColumnRow struct {
	Name, Type, Default, Null, Collation, Comment, IdentityGeneration string
	HasDefault                                                        bool
	CharLength, DatetimePrecision, NumericPrecision, NumericScale     sql.NullString
	HasSerial                                                         bool
	// Postgis is what PostGIS's geometry_columns or geography_columns says
	// of the column, nil when it says nothing.
	Postgis *postgisColumn
}

// postgisColumn is a row of PostGIS's geometry_columns or geography_columns
// view: the shape a column is constrained to and its SRID.
type postgisColumn struct {
	Type string
	Srid int
}

// describe turns a row of the column query into a Column, as CakePHP's
// describeColumns does for each row.
func (d *PostgresDialect) describe(row postgresColumnRow) (Column, error) {
	c, err := d.convertColumn(row.Type)
	if err != nil {
		return Column{}, err
	}
	c.Name = row.Name
	if row.HasDefault {
		c.Default = postgresDefault(row.Default)
		if c.Type == TypeBoolean {
			switch row.Default {
			case "true":
				c.Default = 1
			case "false":
				c.Default = 0
			}
		}
	}
	c.AutoIncrement = row.HasSerial
	c.Null = new(row.Null == "YES")
	c.Collate = row.Collation
	if c.Comment == "" {
		c.Comment = row.Comment
	}
	if n := phpInt(row.CharLength.String); n != 0 {
		c.Length = new(n)
	}
	switch c.Type {
	case TypeDecimal:
		c.Length = nullInt(row.NumericPrecision)
		c.Precision = nil
		if n := phpInt(row.NumericScale.String); n != 0 {
			c.Precision = new(n)
		}
	case TypeTimestampFractional:
		c.Precision = nullInt(row.DatetimePrecision)
		if c.Precision != nil && *c.Precision == 0 {
			c.Type = TypeTimestamp
		}
	case TypeTimestampTimezone:
		c.Precision = nullInt(row.DatetimePrecision)
	}
	c.Generated = row.IdentityGeneration
	if row.Postgis != nil {
		shape := strings.ToLower(row.Postgis.Type)
		if shape != "" {
			shape = strings.ToUpper(shape[:1]) + shape[1:]
		}
		c.GeometryType = shape
		c.Srid = new(row.Postgis.Srid)
	}
	return c, nil
}

func nullInt(s sql.NullString) *int {
	if !s.Valid {
		return nil
	}
	return new(phpInt(s.String))
}

// postgresDefault reads a column default as PostgreSQL reports it: a
// sequence and a typed NULL are no default, and a quoted literal loses its
// quotes and cast ('bob'::character varying is bob). Anything else, such as
// a function call, is returned as it is.
func postgresDefault(def string) any {
	if isNumeric(def) {
		return def
	}
	if strings.HasPrefix(def, "nextval") || strings.HasPrefix(def, "NULL::") {
		return nil
	}
	return postgresQuotedCast.ReplaceAllString(def, "$1")
}

// DescribeColumns returns the columns of a table ("schema.table" or a name
// in the connection's schema) in their declared order. A PostGIS geometry or
// geography column carries its shape and SRID, read from PostGIS's
// geometry_columns and geography_columns views when the table has one.
func (d *PostgresDialect) DescribeColumns(ctx context.Context, table string) (_ []Column, err error) {
	defer wrapDescribeError(&err, "columns", table)
	schema, name := d.SplitTableName(table)
	rows, err := queryRows(ctx, d.conn, `SELECT DISTINCT table_schema AS schema,
		column_name AS name,
		data_type AS type,
		udt_name,
		is_identity,
		is_nullable AS null,
		column_default AS default,
		character_maximum_length AS char_length,
		c.collation_name,
		d.description as comment,
		ordinal_position,
		c.datetime_precision,
		c.numeric_precision as column_precision,
		c.numeric_scale as column_scale,
		c.identity_generation,
		pg_get_serial_sequence(attr.attrelid::regclass::text, attr.attname) IS NOT NULL AS has_serial
	FROM information_schema.columns c
	INNER JOIN pg_catalog.pg_namespace ns ON (ns.nspname = table_schema)
	INNER JOIN pg_catalog.pg_class cl ON (cl.relnamespace = ns.oid AND cl.relname = table_name)
	LEFT JOIN pg_catalog.pg_index i ON (i.indrelid = cl.oid AND i.indkey[0] = c.ordinal_position)
	LEFT JOIN pg_catalog.pg_description d on (cl.oid = d.objoid AND d.objsubid = c.ordinal_position)
	LEFT JOIN pg_catalog.pg_attribute attr ON (cl.oid = attr.attrelid AND column_name = attr.attname)
	WHERE table_name = ? AND table_schema = ? AND table_catalog = ?
	ORDER BY ordinal_position`, name, schema, d.driver.Config().Database)
	if err != nil {
		return nil, err
	}
	postgis := map[string]postgisColumn{}
	for _, kind := range []string{"geometry", "geography"} {
		if !slices.ContainsFunc(rows, func(r map[string]sql.NullString) bool { return r["udt_name"].String == kind }) {
			continue
		}
		if err := d.describePostgisColumns(ctx, kind, name, schema, postgis); err != nil {
			return nil, err
		}
	}
	columns := make([]Column, 0, len(rows))
	for _, row := range rows {
		var info *postgisColumn
		if p, ok := postgis[row["name"].String]; ok {
			info = &p
		}
		typ := row["type"].String
		if typ == "USER-DEFINED" {
			typ = row["udt_name"].String
		}
		c, err := d.describe(postgresColumnRow{
			Name:               row["name"].String,
			Type:               typ,
			Default:            row["default"].String,
			HasDefault:         row["default"].Valid,
			Null:               row["null"].String,
			Collation:          row["collation_name"].String,
			Comment:            row["comment"].String,
			IdentityGeneration: row["identity_generation"].String,
			CharLength:         row["char_length"],
			DatetimePrecision:  row["datetime_precision"],
			NumericPrecision:   row["column_precision"],
			NumericScale:       row["column_scale"],
			HasSerial:          pgBool(row["has_serial"]),
			Postgis:            info,
		})
		if err != nil {
			return nil, err
		}
		columns = append(columns, c)
	}
	return columns, nil
}

// describePostgisColumns adds to into the shape and SRID of the table's
// columns of a PostGIS kind ("geometry" or "geography"), by column name. A
// column already in into keeps what it has, as CakePHP's array union does.
func (d *PostgresDialect) describePostgisColumns(ctx context.Context, kind, table, schema string, into map[string]postgisColumn) error {
	rows, err := queryRows(ctx, d.conn, `SELECT f_`+kind+`_column AS name, type, srid
		FROM `+kind+`_columns
		WHERE f_table_name = ? AND f_table_schema = ? AND f_table_catalog = ?`, table, schema, d.driver.Config().Database)
	if err != nil {
		return err
	}
	for _, row := range rows {
		if _, ok := into[row["name"].String]; !ok {
			into[row["name"].String] = postgisColumn{Type: row["type"].String, Srid: phpInt(row["srid"].String)}
		}
	}
	return nil
}

// pgBool reads a boolean column as database/sql converted it to a string.
func pgBool(v sql.NullString) bool {
	return v.Valid && (v.String == "true" || v.String == "t" || v.String == "1")
}

// DescribeIndexes returns the indexes, unique constraints and primary key of
// a table. The primary key is named "primary" and carries its constraint
// name in Constraint. Primary key first, then unique keys, then indexes, each
// group by name. A key's columns are listed in the index's order, and
// columns past the key columns are Include; CakePHP lists them in the
// table's column order and sorts by table name, not index name.
func (d *PostgresDialect) DescribeIndexes(ctx context.Context, table string) (_ []Index, err error) {
	defer wrapDescribeError(&err, "indexes", table)
	schema, name := d.SplitTableName(table)
	rows, err := queryRows(ctx, d.conn, `SELECT
		c2.relname,
		a.attname,
		i.indisprimary,
		i.indisunique,
		i.indnkeyatts,
		am.amname
	FROM pg_catalog.pg_namespace n
	INNER JOIN pg_catalog.pg_class c ON (n.oid = c.relnamespace)
	INNER JOIN pg_catalog.pg_index i ON (c.oid = i.indrelid)
	INNER JOIN pg_catalog.pg_class c2 ON (c2.oid = i.indexrelid)
	INNER JOIN pg_catalog.pg_attribute a ON (a.attrelid = c.oid AND i.indrelid::regclass = a.attrelid::regclass)
	INNER JOIN pg_catalog.pg_am am ON (c2.relam = am.oid)
	WHERE n.nspname = ?
	AND i.indexprs IS NULL
	AND a.attnum = ANY(i.indkey)
	AND c.relname = ?
	ORDER BY i.indisprimary DESC, i.indisunique DESC, c2.relname, array_position(i.indkey::int2[], a.attnum)`, schema, name)
	if err != nil {
		return nil, err
	}
	var indexes []Index
	at := map[string]int{}
	for _, row := range rows {
		typ, key, constraint := IndexIndex, row["relname"].String, ""
		if pgBool(row["indisprimary"]) {
			constraint, key, typ = key, ConstraintPrimary, ConstraintPrimary
		}
		if pgBool(row["indisunique"]) && typ == IndexIndex {
			typ = ConstraintUnique
		}
		i, ok := at[key]
		if !ok {
			i = len(indexes)
			at[key] = i
			indexes = append(indexes, Index{Name: key, Type: typ, Columns: []string{}, Length: map[string]int{}})
			if method := row["amname"].String; method != "" && method != "btree" {
				indexes[i].AccessMethod = method
			}
		}
		if constraint != "" {
			indexes[i].Constraint = constraint
		}
		if len(indexes[i].Columns) < phpInt(row["indnkeyatts"].String) {
			indexes[i].Columns = append(indexes[i].Columns, row["attname"].String)
		} else {
			indexes[i].Include = append(indexes[i].Include, row["attname"].String)
		}
	}
	return indexes, nil
}

// DescribeForeignKeys returns the foreign keys of a table, sorted by name,
// each with its columns in the key's order.
func (d *PostgresDialect) DescribeForeignKeys(ctx context.Context, table string) (_ []ForeignKey, err error) {
	defer wrapDescribeError(&err, "foreign keys", table)
	schema, name := d.SplitTableName(table)
	rows, err := queryRows(ctx, d.conn, `SELECT
		c.conname AS name,
		c.contype AS type,
		a.attname AS column_name,
		array_position(c.conkey, a.attnum) AS column_order,
		c.confmatchtype AS match_type,
		c.confupdtype AS on_update,
		c.confdeltype AS on_delete,
		c.confrelid::regclass::text AS references_table,
		ab.attname AS references_field,
		array_position(c.confkey, ab.attnum) AS references_field_order,
		c.condeferrable AS deferrable,
		c.condeferred AS initially_deferred
	FROM pg_catalog.pg_namespace n
	INNER JOIN pg_catalog.pg_class cl ON (n.oid = cl.relnamespace)
	INNER JOIN pg_catalog.pg_constraint c ON (n.oid = c.connamespace)
	INNER JOIN pg_catalog.pg_attribute a ON (a.attrelid = cl.oid AND c.conrelid = a.attrelid AND a.attnum = ANY(c.conkey))
	INNER JOIN pg_catalog.pg_attribute ab ON (a.attrelid = cl.oid AND c.confrelid = ab.attrelid AND ab.attnum = ANY(c.confkey))
	WHERE n.nspname = ?
	AND cl.relname = ?
	ORDER BY name, column_order ASC, references_field_order ASC`, schema, name)
	if err != nil {
		return nil, err
	}
	var keys []ForeignKey
	at := map[string]int{}
	// The query joins every column of a key with every referenced column,
	// so each position is seen several times; place them by position.
	columns := map[string]map[int]string{}
	referenced := map[string]map[int]string{}
	for _, row := range rows {
		key := row["name"].String
		if _, ok := at[key]; !ok {
			at[key] = len(keys)
			keys = append(keys, ForeignKey{
				Name:            key,
				ReferencedTable: row["references_table"].String,
				Update:          postgresOnClause(row["on_update"].String),
				Delete:          postgresOnClause(row["on_delete"].String),
				Deferrable:      postgresDeferrable(row["deferrable"], row["initially_deferred"]),
			})
			columns[key], referenced[key] = map[int]string{}, map[int]string{}
		}
		columns[key][phpInt(row["column_order"].String)-1] = row["column_name"].String
		referenced[key][phpInt(row["references_field_order"].String)-1] = row["references_field"].String
	}
	for i := range keys {
		keys[i].Columns = positional(columns[keys[i].Name])
		keys[i].ReferencedColumns = positional(referenced[keys[i].Name])
	}
	return keys, nil
}

// positional lists a map's values in the order of their keys.
func positional(m map[int]string) []string {
	positions := make([]int, 0, len(m))
	for p := range m {
		positions = append(positions, p)
	}
	slices.Sort(positions)
	out := make([]string, len(positions))
	for i, p := range positions {
		out[i] = m[p]
	}
	return out
}

// postgresOnClause turns pg_constraint's action letter into an Action
// constant; like CakePHP, SET DEFAULT ('d') reads as ActionSetNull.
func postgresOnClause(clause string) string {
	switch clause {
	case "r":
		return ActionRestrict
	case "a":
		return ActionNoAction
	case "c":
		return ActionCascade
	}
	return ActionSetNull
}

// postgresDeferrable reads condeferrable and condeferred.
func postgresDeferrable(deferrable, initially sql.NullString) string {
	switch {
	case !deferrable.Valid:
		return ""
	case !pgBool(deferrable):
		return NotDeferred
	case pgBool(initially):
		return Deferred
	}
	return Immediate
}

// DescribeCheckConstraints returns the CHECK constraints of a table, sorted
// by name, each expression without the CHECK ((...)) PostgreSQL wraps it in.
func (d *PostgresDialect) DescribeCheckConstraints(ctx context.Context, table string) (_ []CheckConstraint, err error) {
	defer wrapDescribeError(&err, "check constraints", table)
	schema, name := d.SplitTableName(table)
	rows, err := queryRows(ctx, d.conn, `SELECT
		con.conname AS name,
		pg_get_constraintdef(con.oid) AS expression
	FROM pg_catalog.pg_constraint AS con
	INNER JOIN pg_catalog.pg_namespace AS ns ON (ns.oid = con.connamespace)
	INNER JOIN pg_catalog.pg_class AS cls ON (cls.oid = con.conrelid)
	WHERE ns.nspname = ? AND cls.relname = ? AND con.contype = 'c'
	ORDER BY con.conname`, schema, name)
	if err != nil {
		return nil, err
	}
	var out []CheckConstraint
	for _, row := range rows {
		out = append(out, CheckConstraint{
			Name:       row["name"].String,
			Expression: postgresCheckExpression(row["expression"].String),
		})
	}
	return out, nil
}

// ListTables returns the names of the tables and views of the connection's
// schema, sorted.
func (d *PostgresDialect) ListTables(ctx context.Context) ([]string, error) {
	return d.ListTablesIn(ctx, d.Schema())
}

// ListTablesIn returns the names of the tables and views of a schema,
// sorted.
func (d *PostgresDialect) ListTablesIn(ctx context.Context, schema string) ([]string, error) {
	return d.names(ctx, `SELECT table_name as name FROM information_schema.tables
		WHERE table_schema = ? ORDER BY name`, schema)
}

// ListTablesWithoutViews returns the names of the tables of the connection's
// schema, sorted.
func (d *PostgresDialect) ListTablesWithoutViews(ctx context.Context) ([]string, error) {
	return d.names(ctx, `SELECT table_name as name FROM information_schema.tables
		WHERE table_schema = ? AND table_type = 'BASE TABLE' ORDER BY name`, d.Schema())
}

// HasTable reports whether a table or view of that exact name exists in the
// connection's schema.
func (d *PostgresDialect) HasTable(ctx context.Context, table string) (bool, error) {
	tables, err := d.ListTables(ctx)
	return slices.Contains(tables, table), err
}

func (d *PostgresDialect) names(ctx context.Context, query string, args ...any) ([]string, error) {
	rows, err := queryRows(ctx, d.conn, query, args...)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, row["name"].String)
	}
	return out, nil
}

var (
	postgresTypeMap = map[string]string{
		TypeTinyInteger:         " SMALLINT",
		TypeSmallInteger:        " SMALLINT",
		TypeInteger:             " INT",
		TypeBigInteger:          " BIGINT",
		TypeBinary:              " BYTEA",
		TypeBinaryUUID:          " UUID",
		TypeBoolean:             " BOOLEAN",
		TypeFloat:               " FLOAT",
		TypeDecimal:             " DECIMAL",
		TypeDate:                " DATE",
		TypeTime:                " TIME",
		TypeDatetime:            " TIMESTAMP",
		TypeDatetimeFractional:  " TIMESTAMP",
		TypeTimestamp:           " TIMESTAMP",
		TypeTimestampFractional: " TIMESTAMP",
		TypeTimestampTimezone:   " TIMESTAMPTZ",
		TypeUUID:                " UUID",
		TypeNativeUUID:          " UUID",
		TypeChar:                " CHAR",
		TypeCitext:              " CITEXT",
		TypeJSON:                " JSONB",
		TypeInterval:            " INTERVAL",
		TypeGeometry:            " GEOGRAPHY(GEOMETRY, %d)",
		TypePoint:               " GEOGRAPHY(POINT, %d)",
		TypeLinestring:          " GEOGRAPHY(LINESTRING, %d)",
		TypePolygon:             " GEOGRAPHY(POLYGON, %d)",
		TypeCidr:                " CIDR",
		TypeInet:                " INET",
		TypeMacaddr:             " MACADDR",
	}
	postgresIntegers  = []string{TypeTinyInteger, TypeSmallInteger, TypeInteger, TypeBigInteger}
	postgresCollated  = []string{TypeText, TypeString, TypeChar}
	postgresPrecision = []string{TypeFloat, TypeDatetime, TypeDatetimeFractional, TypeTimestamp, TypeTimestampFractional, TypeTimestampTimezone}
)

// ColumnDefinitionSQL writes the SQL that declares a column in CREATE TABLE.
func (d *PostgresDialect) ColumnDefinitionSQL(c Column) (string, error) {
	var b strings.Builder
	b.WriteString(d.driver.QuoteIdentifier(c.Name))
	hasLength := c.Type == TypeChar || c.Type == TypeString
	isTinyText := c.Type == TypeText && c.Length != nil && *c.Length == LengthTiny
	switch sqlType, ok := postgresTypeMap[c.Type]; {
	case ok && slices.Contains(geospatialTypes, c.Type):
		srid := PostgresDefaultSrid
		if c.Srid != nil {
			srid = *c.Srid
		}
		fmt.Fprintf(&b, sqlType, srid)
	case ok:
		b.WriteString(sqlType)
	case c.Type == TypeText && !isTinyText:
		b.WriteString(" TEXT")
	case c.Type == TypeString || isTinyText:
		b.WriteString(" VARCHAR")
		hasLength = true
	default:
		b.WriteString(" " + strings.ToUpper(c.Type))
		hasLength = true
	}
	if hasLength && c.Length != nil && *c.Length != 0 {
		fmt.Fprintf(&b, "(%d)", *c.Length)
	}
	if slices.Contains(postgresCollated, c.Type) && c.Collate != "" {
		b.WriteString(` COLLATE "` + strings.ReplaceAll(c.Collate, `"`, `""`) + `"`)
	}
	if slices.Contains(postgresPrecision, c.Type) && c.Precision != nil {
		fmt.Fprintf(&b, "(%d)", *c.Precision)
	}
	if c.Type == TypeDecimal && (c.Length != nil || c.Precision != nil) {
		length, precision := "", 0
		if c.Length != nil {
			length = fmt.Sprint(*c.Length)
		}
		if c.Precision != nil {
			precision = *c.Precision
		}
		fmt.Fprintf(&b, "(%s,%d)", length, precision)
	}
	if c.Null != nil && !*c.Null {
		b.WriteString(" NOT NULL")
	}
	if c.AutoIncrement && slices.Contains(postgresIntegers, c.Type) {
		generated := c.Generated
		if generated != "" && generated != "ALWAYS" && generated != "BY DEFAULT" {
			return "", fmt.Errorf("%w: invalid identity generation", ErrSchema)
		}
		if generated == "" {
			generated = "BY DEFAULT"
		}
		b.WriteString(" GENERATED " + generated + " AS IDENTITY")
	}
	switch def := c.Default; {
	case def != nil && slices.Contains(dateTimeTypes, c.Type) && isCurrentTimestamp(def):
		b.WriteString(" DEFAULT CURRENT_TIMESTAMP")
	case def != nil:
		if c.Type == TypeBoolean {
			def = phpTruthy(def)
		}
		value, err := database.SchemaValue(d.driver, def)
		if err != nil {
			return "", fmt.Errorf("column %q default: %w", c.Name, err)
		}
		b.WriteString(" DEFAULT " + value)
	case c.Null != nil && *c.Null:
		b.WriteString(" DEFAULT NULL")
	}
	return b.String(), nil
}

// isCurrentTimestamp reports whether a default is the string
// "current_timestamp" in any case.
func isCurrentTimestamp(def any) bool {
	s, ok := def.(string)
	return ok && strings.EqualFold(s, "current_timestamp")
}

// phpTruthy is PHP's (bool) cast of a default value.
func phpTruthy(v any) bool {
	switch v := v.(type) {
	case bool:
		return v
	case string:
		return v != "" && v != "0"
	case int:
		return v != 0
	case int64:
		return v != 0
	case float64:
		return v != 0
	case Expression:
		return v != ""
	}
	return v != nil
}

func postgresCheckExpression(def string) string {
	match := postgresCheck.FindStringSubmatch(def)
	if match == nil {
		return def
	}
	expression := match[1]
	if outerParentheses(expression) {
		expression = expression[1 : len(expression)-1]
	}
	return expression
}

// outerParentheses reports whether one pair encloses the whole expression.
func outerParentheses(expression string) bool {
	if !strings.HasPrefix(expression, "(") || !strings.HasSuffix(expression, ")") {
		return false
	}
	depth := 0
	quoted := false
	for i := 0; i < len(expression); i++ {
		c := expression[i]
		if c == '\'' {
			if quoted && i+1 < len(expression) && expression[i+1] == '\'' {
				i++
				continue
			}
			quoted = !quoted
		}
		if quoted {
			continue
		}
		switch c {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 && i < len(expression)-1 {
				return false
			}
		}
	}
	return depth == 0
}
