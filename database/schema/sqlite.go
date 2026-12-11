package schema

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
)

// SqliteDialect describes and declares tables on a SQLite connection. It
// ports CakePHP's SqliteSchemaDialect.
type SqliteDialect struct {
	conn   *database.Connection
	driver database.Driver
}

// NewSqliteDialect returns the dialect for a connection whose driver is
// SQLite.
func NewSqliteDialect(conn *database.Connection) (*SqliteDialect, error) {
	if name := conn.Driver().Name(); name != "Sqlite" {
		return nil, fmt.Errorf("%w: the SQLite schema dialect cannot be used with the %s driver", ErrSchema, name)
	}
	return &SqliteDialect{conn: conn, driver: conn.Driver()}, nil
}

var (
	sqliteColumnType = regexp.MustCompile(`(?i)(unsigned)?\s*([a-z]+)(?:\(([0-9,\s]+)\))?`)
	sqliteQuotedText = regexp.MustCompile(`(?s)^'(.*)'$`)
)

// convertColumn reads a declared column type such as "UNSIGNED INTEGER(11)"
// into an abstract type, length, precision and signedness.
func (d *SqliteDialect) convertColumn(declared string) (Column, error) {
	if declared == "" {
		return Column{Type: TypeText}, nil
	}
	m := sqliteColumnType.FindStringSubmatch(declared)
	if m == nil {
		return Column{}, fmt.Errorf("%w: unable to parse column type from `%s`", ErrSchema, declared)
	}
	unsigned := strings.EqualFold(m[1], "unsigned")
	col := strings.ToLower(m[2])
	var length, precision *int
	if m[3] != "" {
		parts := strings.Split(m[3], ",")
		l := phpInt(strings.TrimSpace(parts[0]))
		p := 0
		if len(parts) > 1 {
			p = phpInt(strings.TrimSpace(parts[1]))
		}
		length, precision = &l, &p
	}
	lengthIs := func(n int) bool { return length != nil && *length == n }

	if c, ok := typeSpecificColumn(col, length, precision, d.driver); ok {
		return c, nil
	}
	switch {
	case col == "bigint":
		return Column{Type: TypeBigInteger, Length: length, Unsigned: unsigned}, nil
	case col == "smallint":
		return Column{Type: TypeSmallInteger, Length: length, Unsigned: unsigned}, nil
	case col == "tinyint":
		return Column{Type: TypeTinyInteger, Length: length, Unsigned: unsigned}, nil
	case strings.Contains(col, "int") && col != "point":
		return Column{Type: TypeInteger, Length: length, Unsigned: unsigned}, nil
	case strings.Contains(col, "decimal"):
		return Column{Type: TypeDecimal, Length: length, Precision: precision, Unsigned: unsigned}, nil
	case col == "float" || col == "real" || col == "double":
		return Column{Type: TypeFloat, Length: length, Precision: precision, Unsigned: unsigned}, nil
	case strings.Contains(col, "boolean"):
		return Column{Type: TypeBoolean}, nil
	case (col == "binary" && lengthIs(16)) || strings.EqualFold(declared, "uuid_blob"):
		return Column{Type: TypeBinaryUUID}, nil
	case (col == "char" && lengthIs(36)) || col == "uuid":
		return Column{Type: TypeUUID}, nil
	case col == "char":
		return Column{Type: TypeChar, Length: length}, nil
	case strings.Contains(col, "char"):
		return Column{Type: TypeString, Length: length}, nil
	case col == "blob" || col == "clob" || col == "binary" || col == "varbinary":
		return Column{Type: TypeBinary, Length: length}, nil
	case slices.Contains([]string{TypeDate, TypeTime, TypeTimestamp, TypeTimestampFractional,
		TypeTimestampTimezone, TypeDatetime, TypeDatetimeFractional}, col):
		return Column{Type: col}, nil
	case mapJSONTypeForSqlite() && strings.Contains(col, TypeJSON) && !strings.Contains(col, "jsonb"):
		return Column{Type: TypeJSON}, nil
	case slices.Contains([]string{TypeGeometry, TypePoint, TypeLinestring, TypePolygon}, col):
		return Column{Type: col}, nil
	}
	return Column{Type: TypeText}, nil
}

// mapJSONTypeForSqlite reports whether the application configuration sets
// ORM.mapJsonTypeForSqlite to true. SQLite has no JSON column type, so a
// column declared JSON or JSON_TEXT describes as text unless the
// application opts in; then it describes as json, and the ORM encodes and
// decodes its values.
func mapJSONTypeForSqlite() bool {
	return core.AppConfig().Read("ORM.mapJsonTypeForSqlite") == true
}

// phpInt converts a run of digits as PHP's (int) cast does: "" is 0.
func phpInt(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0
	}
	return n
}

// defaultValue reads a default value as SQLite reports it: NULL is no
// default, a quoted string loses its quotes, and a boolean column's default
// becomes 0 or 1.
func defaultValue(def sql.NullString, declared string) any {
	if !def.Valid || def.String == "NULL" {
		return nil
	}
	if strings.EqualFold(declared, TypeBoolean) {
		switch def.String {
		case "0":
			return 0
		case "1":
			return 1
		}
		if phpBoolean(def.String) {
			return 1
		}
		return 0
	}
	if m := sqliteQuotedText.FindStringSubmatch(def.String); m != nil {
		return strings.ReplaceAll(m[1], "''", "'")
	}
	return def.String
}

// phpBoolean reports whether PHP's filter_var(FILTER_VALIDATE_BOOLEAN) reads
// s as true.
func phpBoolean(s string) bool {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "1", "true", "on", "yes":
		return true
	}
	return false
}

// pragmaColumn is a row of PRAGMA table_xinfo.
type pragmaColumn struct {
	name     string
	declared string
	notNull  bool
	def      sql.NullString
	pk       int
}

// columnFromPragma converts a row of PRAGMA table_xinfo into a column.
func (d *SqliteDialect) columnFromPragma(row pragmaColumn) (Column, error) {
	c, err := d.convertColumn(row.declared)
	if err != nil {
		return Column{}, err
	}
	c.Name = row.name
	c.Null = new(!row.notNull)
	c.Default = defaultValue(row.def, row.declared)
	return c, nil
}

// bareTable drops a schema prefix ("main.articles" is "articles").
func bareTable(table string) string {
	if parts := strings.Split(table, "."); len(parts) > 1 {
		return parts[1]
	}
	return table
}

func (d *SqliteDialect) pragmaColumns(ctx context.Context, table string) ([]pragmaColumn, error) {
	var out []pragmaColumn
	var cid, notNull, pk, hidden int64
	var row pragmaColumn
	var declared sql.NullString
	err := d.each(ctx, "PRAGMA table_xinfo("+d.driver.QuoteIdentifier(table)+")", nil,
		[]any{&cid, &row.name, &declared, &notNull, &row.def, &pk, &hidden},
		func() {
			row.declared, row.notNull, row.pk = declared.String, notNull != 0, int(pk)
			out = append(out, row)
		})
	return out, err
}

// DescribeColumns returns the columns of a table in their declared order. A
// lone primary key column is marked as auto-incrementing and NOT NULL. A
// table that does not exist has no columns.
func (d *SqliteDialect) DescribeColumns(ctx context.Context, table string) (_ []Column, err error) {
	defer wrapDescribeError(&err, "columns", table)
	rows, err := d.pragmaColumns(ctx, bareTable(table))
	if err != nil {
		return nil, err
	}
	columns := make([]Column, 0, len(rows))
	var primary []int
	for i, row := range rows {
		c, err := d.columnFromPragma(row)
		if err != nil {
			return nil, err
		}
		if row.pk != 0 {
			primary = append(primary, i)
		}
		columns = append(columns, c)
	}
	if len(primary) == 1 {
		columns[primary[0]].AutoIncrement = true
		columns[primary[0]].Null = new(false)
	}
	return columns, nil
}

// possiblyQuotedIdentifierPattern matches an identifier as the CREATE
// statement may have written it: bare or in any of SQLite's quotes.
func possiblyQuotedIdentifierPattern(identifier string) string {
	identifier = strings.Trim(identifier, "'\"`[]")
	identifier = strings.NewReplacer(`'`, `''`, `"`, `""`, "`", "``").Replace(identifier)
	return "[\\['\"`]?" + regexp.QuoteMeta(identifier) + "[\\]'\"`]?"
}

// normalizePossiblyQuotedIdentifier removes the quotes, and the escaping
// inside them, from an identifier.
func normalizePossiblyQuotedIdentifier(value string) string {
	value = strings.Trim(value, " \t\n\r\x00\x0B")
	inner := func() string {
		r := []rune(value)
		if len(r) < 2 {
			return ""
		}
		return string(r[1 : len(r)-1])
	}
	if strings.HasPrefix(value, "[") && strings.HasSuffix(value, "]") {
		return inner()
	}
	for _, quote := range []string{"`", "'", `"`} {
		if strings.HasPrefix(value, quote) && strings.HasSuffix(value, quote) {
			value = strings.ReplaceAll(value, quote+quote, quote)
			return inner()
		}
	}
	return value
}

func columnsPattern(columns []string) string {
	parts := make([]string, len(columns))
	for i, c := range columns {
		parts[i] = "(?:" + possiblyQuotedIdentifierPattern(c) + ")"
	}
	return strings.Join(parts, `\s*,\s*`)
}

// sqliteConstraintName matches the name after CONSTRAINT: one identifier,
// bare or quoted. CakePHP matches any text up to the constraint's kind,
// which on a single-line CREATE TABLE swallows an earlier constraint
// ("pk PRIMARY KEY (id), CONSTRAINT uq"); gocake reads one name.
const sqliteConstraintName = `(?P<name>"(?:[^"]|"")*"|` + "`(?:[^`]|``)*`" + `|\[[^\]]*\]|'(?:[^']|'')*'|[^\s"'` + "`" + `\[\],()]+)`

// extractIndexName finds the name a CREATE TABLE statement gave the
// constraint of kind (a regular expression such as `UNIQUE`) on columns.
func extractIndexName(tableSQL, kind string, columns []string) (string, bool) {
	re, err := regexp.Compile(`(?i)CONSTRAINT\s*` + sqliteConstraintName + `\s*` + kind + `\s*\(\s*` + columnsPattern(columns) + `\s*\)`)
	if err != nil {
		return "", false
	}
	m := re.FindStringSubmatch(tableSQL)
	if m == nil {
		return "", false
	}
	return normalizePossiblyQuotedIdentifier(m[re.SubexpIndex("name")]), true
}

// extractDeferrable finds the deferrable clause of the foreign key on
// columns. As in CakePHP, the clause is found only when it directly follows
// the column list.
func extractDeferrable(tableSQL string, columns []string) string {
	re, err := regexp.Compile(`(?i)CONSTRAINT\s*` + sqliteConstraintName + `\s*FOREIGN\s+KEY\s*\(\s*` + columnsPattern(columns) +
		`\s*\).*?(?P<deferrable>((?:NOT\s+)?DEFERRABLE)?(?:\s+INITIALLY\s+(DEFERRED|IMMEDIATE)))?`)
	if err != nil {
		return ""
	}
	m := re.FindStringSubmatch(tableSQL)
	if m == nil {
		return ""
	}
	switch m[re.SubexpIndex("deferrable")] {
	case NotDeferred, Deferred, Immediate:
		return m[re.SubexpIndex("deferrable")]
	}
	return ""
}

// createTableSQL returns the CREATE TABLE statement SQLite keeps for table,
// or "" when there is none.
func (d *SqliteDialect) createTableSQL(ctx context.Context, table string) (string, error) {
	var stmt sql.NullString
	found := ""
	err := d.each(ctx, `SELECT sql FROM sqlite_master WHERE "type" = 'table' AND "name" = ?`, []any{table},
		[]any{&stmt}, func() {
			if found == "" {
				found = stmt.String
			}
		})
	return found, err
}

type pragmaIndex struct {
	name   string
	unique bool
	origin string
}

// DescribeIndexes returns the indexes, unique constraints and primary key of
// a table. SQLite does not keep the names of unique constraints; they are
// read back from the CREATE TABLE statement where it names them, and two
// constraints that resolve to the same name are reported once.
func (d *SqliteDialect) DescribeIndexes(ctx context.Context, table string) (_ []Index, err error) {
	defer wrapDescribeError(&err, "indexes", table)
	table = bareTable(table)
	var list []pragmaIndex
	var seq, unique, partial int64
	var row pragmaIndex
	err = d.each(ctx, "PRAGMA index_list("+d.driver.QuoteIdentifier(table)+")", nil,
		[]any{&seq, &row.name, &unique, &row.origin, &partial}, func() {
			row.unique = unique != 0
			list = append(list, row)
		})
	if err != nil {
		return nil, err
	}
	createSQL, err := d.createTableSQL(ctx, table)
	if err != nil {
		return nil, err
	}

	var indexes []Index
	position := map[string]int{}
	put := func(ix Index) {
		if i, ok := position[ix.Name]; ok {
			indexes[i] = ix
			return
		}
		position[ix.Name] = len(indexes)
		indexes = append(indexes, ix)
	}
	foundPrimary := false
	for _, ix := range list {
		var columns []string
		expressionIndex := false
		var seqno, cid int64
		var name sql.NullString
		err := d.each(ctx, "PRAGMA index_info("+d.driver.QuoteIdentifier(ix.name)+")", nil,
			[]any{&seqno, &cid, &name}, func() {
				if !name.Valid {
					expressionIndex = true
					return
				}
				columns = append(columns, name.String)
			})
		if err != nil {
			return nil, err
		}
		definition := ""
		if expressionIndex {
			var create string
			err := d.each(ctx, "SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?", []any{ix.name}, []any{&create}, func() {})
			if err != nil {
				return nil, err
			}
			masked := maskSchemaSQL(create)
			if open := strings.IndexByte(string(masked), '('); open >= 0 {
				definition = strings.TrimSpace(create[open:])
			}
			if definition == "" {
				continue
			}
		}
		kind := IndexIndex
		if ix.unique {
			kind = ConstraintUnique
		}
		if ix.origin == "pk" {
			kind = ConstraintPrimary
			foundPrimary = true
		}
		indexName := ix.name
		if kind == ConstraintUnique && definition == "" {
			if n, ok := extractIndexName(createSQL, "UNIQUE", columns); ok {
				indexName = n
			}
		}
		put(Index{Name: indexName, Type: kind, Columns: columns, Length: map[string]int{}, Definition: definition})
	}
	// An INTEGER PRIMARY KEY is the row id and has no index; read the
	// primary key from the columns instead.
	if !foundPrimary {
		rows, err := d.pragmaColumns(ctx, table)
		if err != nil {
			return nil, err
		}
		var primary []string
		for _, r := range rows {
			if r.pk != 0 {
				primary = append(primary, r.name)
			}
		}
		if primary != nil {
			put(Index{Name: "primary", Type: ConstraintPrimary, Columns: primary, Length: map[string]int{}})
		}
	}
	return indexes, nil
}

// DescribeForeignKeys returns the foreign keys of a table. Their names are
// read from the CREATE TABLE statement; a key it does not name is called
// <columns>_<id>_fk.
func (d *SqliteDialect) DescribeForeignKeys(ctx context.Context, table string) (_ []ForeignKey, err error) {
	defer wrapDescribeError(&err, "foreign keys", table)
	table = bareTable(table)
	type keyRow struct {
		id, seq                  int64
		table, from, update, del string
		to                       sql.NullString
	}
	var rows []keyRow
	var r keyRow
	var match string
	err = d.each(ctx, "PRAGMA foreign_key_list("+d.driver.QuoteIdentifier(table)+")", nil,
		[]any{&r.id, &r.seq, &r.table, &r.from, &r.to, &r.update, &r.del, &match},
		func() { rows = append(rows, r) })
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(rows, func(a, b keyRow) int { return int(a.seq - b.seq) })

	var keys []ForeignKey
	var ids []int64
	at := map[int64]int{}
	for _, row := range rows {
		i, ok := at[row.id]
		if !ok {
			i = len(keys)
			at[row.id] = i
			ids = append(ids, row.id)
			keys = append(keys, ForeignKey{
				ReferencedTable: row.table,
				Update:          convertOnClause(row.update),
				Delete:          convertOnClause(row.del),
			})
		}
		keys[i].Columns = append(keys[i].Columns, row.from)
		keys[i].ReferencedColumns = append(keys[i].ReferencedColumns, row.to.String)
	}

	createSQL, err := d.createTableSQL(ctx, table)
	if err != nil {
		return nil, err
	}
	for i := range keys {
		name, ok := extractIndexName(createSQL, `FOREIGN\s*KEY`, keys[i].Columns)
		if !ok {
			name = strings.Join(keys[i].Columns, "_") + "_" + strconv.FormatInt(ids[i], 10) + "_fk"
		}
		keys[i].Name = name
		keys[i].Deferrable = extractDeferrable(createSQL, keys[i].Columns)
	}
	return keys, nil
}

// DescribeCheckConstraints returns the CHECK constraints of a table, read
// from its CREATE TABLE statement. An unnamed constraint is called check_<n>.
// A "main.table" name reads the table alone, as the other Describe methods do.
func (d *SqliteDialect) DescribeCheckConstraints(ctx context.Context, table string) (_ []CheckConstraint, err error) {
	defer wrapDescribeError(&err, "check constraints", table)
	createSQL, err := d.createTableSQL(ctx, bareTable(table))
	if err != nil {
		return nil, err
	}
	out := sqliteChecks(createSQL)
	return out, nil
}

// ListTables returns the names of the tables and views, sorted.
func (d *SqliteDialect) ListTables(ctx context.Context) ([]string, error) {
	return d.names(ctx, `SELECT name FROM sqlite_master WHERE (type = 'table' OR type = 'view') AND name != 'sqlite_sequence' ORDER BY name`)
}

// ListTablesWithoutViews returns the names of the tables, sorted.
func (d *SqliteDialect) ListTablesWithoutViews(ctx context.Context) ([]string, error) {
	return d.names(ctx, `SELECT name FROM sqlite_master WHERE type = 'table' AND name != 'sqlite_sequence' ORDER BY name`)
}

func (d *SqliteDialect) names(ctx context.Context, query string) ([]string, error) {
	var out []string
	var name string
	err := d.each(ctx, query, nil, []any{&name}, func() { out = append(out, name) })
	return out, err
}

// HasTable reports whether a table or view of that exact name exists.
func (d *SqliteDialect) HasTable(ctx context.Context, table string) (bool, error) {
	tables, err := d.ListTables(ctx)
	return slices.Contains(tables, table), err
}

var (
	sqliteTypeMap = map[string]string{
		TypeBinaryUUID:          " BINARY(16)",
		TypeBinary:              " BLOB",
		TypeUUID:                " CHAR(36)",
		TypeChar:                " CHAR",
		TypeString:              " VARCHAR",
		TypeTinyInteger:         " TINYINT",
		TypeSmallInteger:        " SMALLINT",
		TypeInteger:             " INTEGER",
		TypeBigInteger:          " BIGINT",
		TypeBoolean:             " BOOLEAN",
		TypeFloat:               " FLOAT",
		TypeDecimal:             " DECIMAL",
		TypeDate:                " DATE",
		TypeTime:                " TIME",
		TypeDatetime:            " DATETIME",
		TypeDatetimeFractional:  " DATETIMEFRACTIONAL",
		TypeTimestamp:           " TIMESTAMP",
		TypeTimestampFractional: " TIMESTAMPFRACTIONAL",
		TypeTimestampTimezone:   " TIMESTAMPTIMEZONE",
		TypeJSON:                " TEXT",
		TypeGeometry:            " GEOMETRY_TEXT",
		TypePoint:               " POINT_TEXT",
		TypeLinestring:          " LINESTRING_TEXT",
		TypePolygon:             " POLYGON_TEXT",
	}
	sqliteHasUnsigned  = []string{TypeTinyInteger, TypeSmallInteger, TypeInteger, TypeBigInteger, TypeFloat, TypeDecimal}
	sqliteHasLength    = []string{TypeBinary, TypeString, TypeChar, TypeTinyInteger, TypeSmallInteger, TypeInteger}
	sqliteTimestamps   = []string{TypeDatetime, TypeDatetimeFractional, TypeTimestamp, TypeTimestampFractional, TypeTimestampTimezone}
	sqliteHasPrecision = []string{TypeFloat, TypeDecimal}
)

// ColumnDefinitionSQL writes the SQL that declares a column in CREATE TABLE.
// An auto-incrementing integer column is the table's primary key.
func (d *SqliteDialect) ColumnDefinitionSQL(c Column) (string, error) {
	var b strings.Builder
	b.WriteString(d.driver.QuoteIdentifier(c.Name))
	if !c.AutoIncrement && c.Unsigned && slices.Contains(sqliteHasUnsigned, c.Type) {
		b.WriteString(" UNSIGNED")
	}
	hasLength := slices.Contains(sqliteHasLength, c.Type)
	sqlType, found := sqliteTypeMap[c.Type]
	if c.Type == TypeText {
		found = true
		sqlType = " TEXT"
		if c.Length != nil && *c.Length == LengthTiny {
			sqlType = " VARCHAR"
			hasLength = true
		}
	}
	if !found {
		sqlType = " " + strings.ToUpper(c.Type)
		hasLength = true
	}
	b.WriteString(sqlType)
	if hasLength && c.Length != nil && !c.AutoIncrement {
		fmt.Fprintf(&b, "(%d)", *c.Length)
	}
	if slices.Contains(sqliteHasPrecision, c.Type) && (c.Length != nil || c.Precision != nil) {
		fmt.Fprintf(&b, "(%d,%d)", deref(c.Length), deref(c.Precision))
	}
	if c.Null != nil && !*c.Null {
		b.WriteString(" NOT NULL")
	}
	def := c.Default
	if c.Type == TypeInteger && c.AutoIncrement {
		b.WriteString(" PRIMARY KEY AUTOINCREMENT")
		def = nil
	}
	if c.Null != nil && *c.Null && slices.Contains(sqliteTimestamps, c.Type) {
		b.WriteString(" DEFAULT NULL")
	}
	if def != nil {
		value, err := database.SchemaValue(d.driver, def)
		if err != nil {
			return "", fmt.Errorf("column %q default: %w", c.Name, err)
		}
		b.WriteString(" DEFAULT " + value)
	}
	if c.Comment != "" {
		// CakePHP writes the comment raw; a "*/" in it would end the
		// comment and let the rest be read as SQL.
		b.WriteString(" /* " + strings.ReplaceAll(c.Comment, "*/", "* /") + " */")
	}
	return b.String(), nil
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// each runs a query and calls fn after scanning each row into dest. fn runs
// while the rows are open, so it must not query: on a single-connection pool
// (a private in-memory database) that would wait forever. Collect the rows
// and query afterwards.
func (d *SqliteDialect) each(ctx context.Context, query string, args []any, dest []any, fn func()) error {
	rows, err := d.conn.Query(ctx, query, args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		fn()
	}
	return rows.Err()
}
