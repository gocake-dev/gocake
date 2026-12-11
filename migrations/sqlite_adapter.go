package migrations

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
)

// sqliteColumnTypes are the column types the SQLite adapter supports (the
// keys of the plugin's SqliteAdapter::$supportedColumnTypes).
var sqliteColumnTypes = []string{
	TypeBigInteger, TypeBinary, TypeBinaryUUID, TypeBlob, TypeBoolean, TypeChar,
	TypeDate, TypeDatetime, TypeDecimal, TypeDouble, TypeFloat, TypeInteger,
	TypeJSON, TypeJSONB, TypeSmallInteger, TypeString, TypeText, TypeTime,
	TypeTimestamp, TypeTinyInteger, TypeUUID, TypeVarbinary,
}

// SqliteAdapter is the migrations adapter for SQLite. It ports the parts of
// the plugin's SqliteAdapter that create and inspect tables.
type SqliteAdapter struct {
	baseAdapter
	conn    *database.Connection
	dialect *schema.SqliteDialect
	suffix  string
}

// NewSqliteAdapter returns the adapter for a SQLite connection.
func NewSqliteAdapter(conn *database.Connection, schemaTable string) (*SqliteAdapter, error) {
	dialect, err := schema.NewSqliteDialect(conn)
	if err != nil {
		return nil, err
	}
	return &SqliteAdapter{
		baseAdapter: newBaseAdapter(schemaTable, "sqlite"),
		conn:        conn,
		dialect:     dialect,
		suffix:      ".sqlite3",
	}, nil
}

// Connection implements Adapter.
func (a *SqliteAdapter) Connection() *database.Connection { return a.conn }

// AdapterType implements Adapter.
func (a *SqliteAdapter) AdapterType() string { return "sqlite" }

// SetOptions implements Adapter.
func (a *SqliteAdapter) SetOptions(options Options) Adapter {
	a.setOptions(options)
	if s, ok := options["suffix"].(string); ok {
		a.suffix = s
	}
	return a
}

// Connect implements Adapter.
func (a *SqliteAdapter) Connect(ctx context.Context) error {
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

// QuoteTableName implements Adapter.
func (a *SqliteAdapter) QuoteTableName(name string) string { return a.conn.QuoteIdentifier(name) }

// QuoteColumnName implements Adapter.
func (a *SqliteAdapter) QuoteColumnName(name string) string { return a.conn.QuoteIdentifier(name) }

// ColumnTypes implements Adapter.
func (a *SqliteAdapter) ColumnTypes() []string { return slices.Clone(sqliteColumnTypes) }

// IsValidColumnType implements Adapter.
func (a *SqliteAdapter) IsValidColumnType(c *Column) bool {
	return c.IsLiteralType() || slices.Contains(sqliteColumnTypes, c.Type())
}

// Columns implements Adapter.
func (a *SqliteAdapter) Columns(ctx context.Context, table string) ([]*Column, error) {
	return a.getColumns(ctx, table)
}

// HasTable implements Adapter. A name may be qualified with a schema
// ("aux.things", split at the last dot as the plugin's getSchemaName
// does); otherwise the temporary schema is searched first, then each
// attached database. Names compare case-insensitively. A schema that is not
// attached has no tables (the plugin's catch of the failing query).
func (a *SqliteAdapter) HasTable(ctx context.Context, name string) (bool, error) {
	if a.IsDryRunEnabled() && a.hasCreatedTable(a.QuoteTableName(name)) {
		return true, nil
	}
	schema, name := sqliteSchemaName(name)
	schemas, err := a.schemas(ctx)
	if err != nil {
		return false, err
	}
	if schema != "" {
		i := slices.IndexFunc(schemas, func(s string) bool { return strings.EqualFold(s, schema) })
		if i < 0 {
			return false, nil
		}
		schemas = schemas[i : i+1]
	}
	for _, s := range schemas {
		// Deviation: the schema is quoted as one name; the plugin quotes
		// it as a dotted path, so a database attached as "main.db" is
		// never searched there.
		master := `"` + strings.ReplaceAll(s, `"`, `""`) + `".sqlite_master`
		if strings.EqualFold(s, "temp") {
			master = "sqlite_temp_master"
		}
		found, err := a.tableIn(ctx, master, name)
		if err != nil || found {
			return found, err
		}
	}
	return false, nil
}

// sqliteSchemaName splits a table name into its schema and table at the
// last dot that has a character before it (the plugin's getSchemaName);
// a bare name has schema "".
func sqliteSchemaName(name string) (schema, table string) {
	if dot := strings.LastIndexByte(name, '.'); dot > 0 && dot < len(name)-1 {
		return name[:dot], name[dot+1:]
	}
	return "", name
}

// schemas lists "temp" and the attached databases, in PRAGMA order.
func (a *SqliteAdapter) schemas(ctx context.Context) ([]string, error) {
	rows, err := a.conn.Query(ctx, "PRAGMA database_list")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []string{"temp"}
	for rows.Next() {
		var seq int
		var name string
		var file any
		if err := rows.Scan(&seq, &name, &file); err != nil {
			return nil, err
		}
		if name != "temp" {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}

func (a *SqliteAdapter) tableIn(ctx context.Context, master, name string) (bool, error) {
	rows, err := a.conn.Query(ctx, "SELECT name FROM "+master+" WHERE type = 'table' AND lower(name) = ?", strings.ToLower(name))
	if err != nil {
		return false, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var found string
		if err := rows.Scan(&found); err != nil {
			return false, err
		}
		if strings.EqualFold(found, name) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// HasColumn implements Adapter. Column names compare case-insensitively.
func (a *SqliteAdapter) HasColumn(ctx context.Context, table, column string) (bool, error) {
	columns, err := a.dialect.DescribeColumns(ctx, table)
	if err != nil {
		return false, err
	}
	for _, c := range columns {
		if strings.EqualFold(c.Name, column) {
			return true, nil
		}
	}
	return false, nil
}

// HasIndex implements Adapter (see indexCovers).
func (a *SqliteAdapter) HasIndex(ctx context.Context, table string, columns ...string) (bool, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(indexes, func(ix schema.Index) bool { return indexCovers(ix, columns) }), nil
}

// HasIndexByName implements Adapter.
func (a *SqliteAdapter) HasIndexByName(ctx context.Context, table, name string) (bool, error) {
	indexes, err := a.dialect.DescribeIndexes(ctx, table)
	if err != nil {
		return false, err
	}
	for _, index := range indexes {
		if strings.EqualFold(index.Name, name) {
			return true, nil
		}
	}
	return false, nil
}

// CreateTable implements Adapter. Unless the table option `id` is false, an
// identity integer column named `id` (or the option's string) comes first.
// The `primary_key` option names the primary key columns; an identity
// column is a primary key by itself. Indexes are created afterwards.
func (a *SqliteAdapter) CreateTable(ctx context.Context, table *TableDef, columns []*Column, indexes []*Index) error {
	options := table.Options()
	idName, err := idColumnName(options)
	if err != nil {
		return err
	}
	if idName != "" {
		id := NewColumn().SetName(idName).SetType(TypeInteger)
		if _, err := id.SetOptions(Options{"identity": true}); err != nil {
			return err
		}
		columns = append([]*Column{id}, columns...)
	}
	primary, err := primaryKeyColumns(options)
	if err != nil {
		return err
	}
	defs := make([]string, 0, len(columns)+1)
	for _, c := range columns {
		if c.IsIdentity() {
			primary = slices.DeleteFunc(primary, func(name string) bool { return name == c.Name() })
		}
		def, err := a.dialect.ColumnDefinitionSQL(schemaColumn(c))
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
	sql := "CREATE TABLE " + a.QuoteTableName(table.Name()) + " (" + strings.Join(defs, ", ") + ");"
	if _, err := a.Execute(ctx, sql); err != nil {
		return err
	}
	a.addCreatedTable(a.QuoteTableName(table.Name()))
	for _, index := range indexes {
		if _, err := a.Execute(ctx, a.addIndexSQL(table, index)); err != nil {
			return err
		}
	}
	return nil
}

// idColumnName reads the `id` table option: absent or true is "id", false
// is no id column, a string names it.
func idColumnName(options Options) (string, error) {
	switch id := options["id"].(type) {
	case nil:
		return "id", nil
	case bool:
		if id {
			return "id", nil
		}
		return "", nil
	case string:
		return id, nil
	}
	return "", fmt.Errorf("%w: table option `id` must be a bool or a string, not %T", ErrInvalidOption, options["id"])
}

// primaryKeyColumns reads the `primary_key` table option, a column name or a
// list of them.
func primaryKeyColumns(options Options) ([]string, error) {
	switch pk := options["primary_key"].(type) {
	case nil:
		return nil, nil
	case string:
		return []string{pk}, nil
	case []string:
		return slices.Clone(pk), nil
	}
	return nil, fmt.Errorf("%w: table option `primary_key` must be a string or a []string, not %T", ErrInvalidOption, options["primary_key"])
}

// addIndexSQL writes CREATE [UNIQUE] INDEX. An index without a name is
// called <table>_<column>_..._index.
func (a *SqliteAdapter) addIndexSQL(table *TableDef, index *Index) string {
	def := "INDEX"
	if index.Type() == IndexUnique {
		def = "UNIQUE INDEX"
	}
	name := index.Name()
	if name == "" {
		name = table.Name() + "_" + strings.Join(index.Columns(), "_") + "_index"
		if len(index.Columns()) == 0 {
			name = table.Name() + "_index"
		}
	}
	columns := make([]string, len(index.Columns()))
	for i, c := range index.Columns() {
		columns[i] = a.QuoteColumnName(c) + " ASC"
	}
	where := ""
	if index.Where() != "" {
		where = " WHERE " + index.Where()
	}
	return fmt.Sprintf("CREATE %s %s ON %s (%s)%s", def, a.QuoteColumnName(name),
		a.QuoteTableName(table.Name()), strings.Join(columns, ","), where)
}

// DropTable implements Adapter.
func (a *SqliteAdapter) DropTable(ctx context.Context, name string) error {
	a.removeCreatedTable(a.QuoteTableName(name))
	_, err := a.Execute(ctx, "DROP TABLE "+a.QuoteTableName(name))
	return err
}

// TruncateTable implements Adapter: deletes all rows and resets
// sqlite_sequence when present.
func (a *SqliteAdapter) TruncateTable(ctx context.Context, name string) error {
	schemaName, table := sqliteSchemaName(name)
	if schemaName == "" {
		schemaName = "main"
	}
	if _, err := a.Execute(ctx, fmt.Sprintf("DELETE FROM %s.%s", a.QuoteColumnName(schemaName), a.QuoteColumnName(table))); err != nil {
		return err
	}
	hasSeq, err := a.HasTable(ctx, schemaName+".sqlite_sequence")
	if err != nil {
		return err
	}
	if hasSeq {
		_, err = a.Execute(ctx, fmt.Sprintf("DELETE FROM %s.sqlite_sequence WHERE name = ?", a.QuoteColumnName(schemaName)), table)
		return err
	}
	return nil
}

// CreateDatabase implements Adapter: creates the SQLite database file.
func (a *SqliteAdapter) CreateDatabase(_ context.Context, name string, _ Options) error {
	f, err := os.OpenFile(name+a.suffix, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	return f.Close()
}

// HasDatabase implements Adapter: reports whether the SQLite database file exists.
func (a *SqliteAdapter) HasDatabase(_ context.Context, name string) (bool, error) {
	info, err := os.Stat(name + a.suffix)
	if os.IsNotExist(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !info.IsDir(), nil
}

// DropDatabase implements Adapter: removes the SQLite database file.
func (a *SqliteAdapter) DropDatabase(_ context.Context, name string) error {
	a.clearCreatedTables()
	err := os.Remove(name + a.suffix)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

// DatabaseVersionAtLeast reports whether SQLite's version is at least minVersion.
func (a *SqliteAdapter) DatabaseVersionAtLeast(ctx context.Context, minVersion string) (bool, error) {
	row, err := a.FetchRow(ctx, "SELECT sqlite_version() AS v")
	if err != nil || row == nil {
		return false, err
	}
	return compareSemver(fmt.Sprint(row["v"]), minVersion) >= 0, nil
}

func compareSemver(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := range max(len(pa), len(pb)) {
		var va, vb int
		if i < len(pa) {
			va, _ = strconv.Atoi(strings.SplitN(pa[i], "-", 2)[0])
		}
		if i < len(pb) {
			vb, _ = strconv.Atoi(strings.SplitN(pb[i], "-", 2)[0])
		}
		if va < vb {
			return -1
		}
		if va > vb {
			return 1
		}
	}
	return 0
}

// Execute implements Adapter.
func (a *SqliteAdapter) Execute(ctx context.Context, sql string, params ...any) (int64, error) {
	return a.executeSQL(ctx, a.conn, sql, params...)
}

// Query implements Adapter.
func (a *SqliteAdapter) Query(ctx context.Context, sql string, params ...any) (*database.Statement, error) {
	return a.conn.Query(ctx, sql, params...)
}

// FetchRow implements Adapter.
func (a *SqliteAdapter) FetchRow(ctx context.Context, sql string, params ...any) (map[string]any, error) {
	return fetchRowAny(ctx, a.conn, sql, params...)
}

// FetchAll implements Adapter.
func (a *SqliteAdapter) FetchAll(ctx context.Context, sql string, params ...any) ([]map[string]any, error) {
	return fetchAllAny(ctx, a.conn, sql, params...)
}

// SelectBuilder implements Adapter.
func (a *SqliteAdapter) SelectBuilder() *database.SelectQuery { return a.conn.SelectQuery() }

// InsertBuilder implements Adapter.
func (a *SqliteAdapter) InsertBuilder(table string) *database.InsertQuery {
	return a.conn.InsertQuery(table)
}

// UpdateBuilder implements Adapter.
func (a *SqliteAdapter) UpdateBuilder(table string) *database.UpdateQuery {
	return a.conn.UpdateQuery(table)
}

// DeleteBuilder implements Adapter.
func (a *SqliteAdapter) DeleteBuilder(table string) *database.DeleteQuery {
	return a.conn.DeleteQuery(table)
}

// CastToBool implements Adapter.
func (a *SqliteAdapter) CastToBool(v bool) any { return boolAsInt(v) }

// ToggleBreakpoint implements Adapter.
func (a *SqliteAdapter) ToggleBreakpoint(ctx context.Context, version int64) error {
	return toggleBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, version)
}

// SetBreakpoint implements Adapter.
func (a *SqliteAdapter) SetBreakpoint(ctx context.Context, version int64) error {
	return markBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsInt, version, true)
}

// UnsetBreakpoint implements Adapter.
func (a *SqliteAdapter) UnsetBreakpoint(ctx context.Context, version int64) error {
	return markBreakpointSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsInt, version, false)
}

// ResetAllBreakpoints implements Adapter.
func (a *SqliteAdapter) ResetAllBreakpoints(ctx context.Context) (int64, error) {
	return resetAllBreakpointsSQL(ctx, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, boolAsInt)
}

// CreateSchemaTable implements Adapter.
func (a *SqliteAdapter) CreateSchemaTable(ctx context.Context) error {
	return createSchemaTable(ctx, a, a.schemaTable)
}

// createSchemaTable creates the table that records migrations, as the
// plugin's AbstractAdapter::createSchemaTable does for every adapter.
func createSchemaTable(ctx context.Context, a Adapter, name string) error {
	err := NewTable(name, Options{"id": false, "primary_key": "version"}, a).
		AddColumn("version", TypeBigInteger, Options{"null": false}).
		AddColumn("migration_name", TypeString, Options{"limit": 100, "default": nil, "null": true}).
		AddColumn("start_time", TypeTimestamp, Options{"default": nil, "null": true}).
		AddColumn("end_time", TypeTimestamp, Options{"default": nil, "null": true}).
		AddColumn("breakpoint", TypeBoolean, Options{"default": false, "null": false}).
		Save(ctx)
	if err != nil {
		return fmt.Errorf("%w: there was a problem creating the schema table: %w", ErrInvalidArgument, err)
	}
	return nil
}

// VersionLog implements Adapter.
func (a *SqliteAdapter) VersionLog(ctx context.Context) ([]VersionLogEntry, error) {
	return versionLog(ctx, &a.baseAdapter, a.conn, a.QuoteTableName(a.schemaTable), a.QuoteColumnName)
}

// Migrated implements Adapter.
func (a *SqliteAdapter) Migrated(ctx context.Context, version int64, name, direction string, start, end time.Time) error {
	return migrated(ctx, a, a.QuoteTableName(a.schemaTable), a.QuoteColumnName, version, name, direction, start, end)
}

// versionLog reads the schema table in the configured version_order. In
// dry-run mode, a missing schema table returns an empty log.
func versionLog(ctx context.Context, b *baseAdapter, conn *database.Connection, table string, quote func(string) string) ([]VersionLogEntry, error) {
	orderBy, err := b.versionOrderSQL()
	if err != nil {
		return nil, err
	}
	rows, err := conn.Query(ctx, fmt.Sprintf("SELECT %s, %s, %s, %s, %s FROM %s ORDER BY %s",
		quote("version"), quote("migration_name"), quote("start_time"), quote("end_time"), quote("breakpoint"),
		table, orderBy))
	if err != nil {
		if b.IsDryRunEnabled() {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []VersionLogEntry
	for rows.Next() {
		var e VersionLogEntry
		var name *string
		var start, end any
		if err := rows.Scan(&e.Version, &name, &start, &end, &e.Breakpoint); err != nil {
			return nil, err
		}
		e.MigrationName, e.StartTime, e.EndTime = deString(name), logTime(start), logTime(end)
		out = append(out, e)
	}
	return out, rows.Err()
}

// logTime reads a start or end time as "2006-01-02 15:04:05": SQLite and
// MySQL return the text, PostgreSQL's driver a time.Time.
func logTime(v any) string {
	switch v := v.(type) {
	case time.Time:
		return v.Format(time.DateTime)
	case []byte:
		return string(v)
	case string:
		return v
	}
	return ""
}

func deString(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// migrated inserts or deletes the schema table row of a migration. Times are
// written "2006-01-02 15:04:05" in UTC; names are cut to 100 bytes.
func migrated(ctx context.Context, a Adapter, table string, quote func(string) string,
	version int64, name, direction string, start, end time.Time) error {
	switch strings.ToLower(direction) {
	case DirectionUp:
		if len(name) > 100 {
			name = name[:100]
		}
		_, err := a.Execute(ctx, fmt.Sprintf("INSERT INTO %s (%s, %s, %s, %s, %s) VALUES (?, ?, ?, ?, ?);",
			table, quote("version"), quote("migration_name"), quote("start_time"), quote("end_time"), quote("breakpoint")),
			version, name, start.UTC().Format(time.DateTime), end.UTC().Format(time.DateTime), a.CastToBool(false))
		return err
	case DirectionDown:
		_, err := a.Execute(ctx, fmt.Sprintf("DELETE FROM %s WHERE %s = ?", table, quote("version")), version)
		return err
	}
	return fmt.Errorf("%w: unknown migration direction %q", ErrInvalidArgument, direction)
}
