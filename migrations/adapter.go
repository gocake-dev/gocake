package migrations

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
)

// DefaultSchemaTable is the table that records applied migrations.
const DefaultSchemaTable = "phinxlog"

// Directions a migration runs in.
const (
	DirectionUp   = "up"
	DirectionDown = "down"
)

// ErrUnsupportedAdapter is returned for a connection whose driver has no
// migrations adapter.
var ErrUnsupportedAdapter = errors.New("unsupported migrations adapter")

// Adapter runs the plugin's database operations on one connection. It ports
// the parts of the plugin's AdapterInterface that creating tables and
// recording migrations need.
type Adapter interface {
	// Connection returns the database connection.
	Connection() *database.Connection
	// AdapterType returns the adapter's driver name ("sqlite", "mysql", "postgres").
	AdapterType() string
	// Connect makes sure the server can be reached and creates the schema
	// table when it does not exist yet.
	Connect(ctx context.Context) error
	// SchemaTableName returns the name of the table that records migrations.
	SchemaTableName() string
	// SetSchemaTableName sets the schema table name.
	SetSchemaTableName(name string)
	// SetOptions sets adapter options (e.g. migration_table, version_order, dryrun).
	SetOptions(options Options) Adapter
	// Options returns the adapter options.
	Options() Options
	// HasOption reports whether option name is set.
	HasOption(name string) bool
	// Option returns the value of option name.
	Option(name string) any
	// SetIO sets the ConsoleIo for verbose and dry-run output.
	SetIO(io *console.ConsoleIo)
	// IO returns the adapter's ConsoleIo.
	IO() *console.ConsoleIo
	// IsDryRunEnabled reports whether dry-run SQL dump mode is active.
	IsDryRunEnabled() bool
	// QuoteTableName and QuoteColumnName quote identifiers for the driver.
	QuoteTableName(name string) string
	QuoteColumnName(name string) string
	// ColumnTypes lists the column types the adapter supports.
	ColumnTypes() []string
	// IsValidColumnType reports whether the adapter supports the column's
	// type.
	IsValidColumnType(c *Column) bool
	HasTable(ctx context.Context, name string) (bool, error)
	HasColumn(ctx context.Context, table, column string) (bool, error)
	// Columns returns the columns of table.
	Columns(ctx context.Context, table string) ([]*Column, error)
	// HasIndex reports whether an index (or the primary key) covers exactly
	// columns, in order, compared case-insensitively.
	HasIndex(ctx context.Context, table string, columns ...string) (bool, error)
	HasIndexByName(ctx context.Context, table, name string) (bool, error)
	// HasForeignKey reports whether the table has a foreign key named
	// constraint or, when constraint is "", one on exactly columns, in
	// order. Whether names compare case-insensitively depends on the
	// adapter, as in the plugin.
	HasForeignKey(ctx context.Context, table string, columns []string, constraint string) (bool, error)
	// HasPrimaryKey reports whether the table's primary key is named
	// constraint or, when constraint is "", covers columns. How columns
	// compare depends on the adapter, as in the plugin: SQLite wants the
	// same set (case-insensitively), MySQL and PostgreSQL a subset of the
	// key's columns.
	HasPrimaryKey(ctx context.Context, table string, columns []string, constraint string) (bool, error)
	// CreateTable creates a table with its columns and indexes.
	CreateTable(ctx context.Context, table *TableDef, columns []*Column, indexes []*Index) error
	DropTable(ctx context.Context, name string) error
	// TruncateTable removes every row from table and resets auto-increment where supported.
	TruncateTable(ctx context.Context, name string) error
	// ExecuteActions runs changes to an existing table (the Action kinds
	// other than CreateTable and DropTable), in one ALTER TABLE statement
	// where the database allows it.
	ExecuteActions(ctx context.Context, table *TableDef, actions []Action) error
	// Insert inserts one row into table.
	Insert(ctx context.Context, table *TableDef, row Row) error
	// BulkInsert inserts rows, which have the same columns, into table in
	// one statement; rows of different columns are ErrRowColumns.
	BulkInsert(ctx context.Context, table *TableDef, rows []Row) error
	// HasDatabase reports whether a database named name exists.
	HasDatabase(ctx context.Context, name string) (bool, error)
	// CreateDatabase creates a database named name.
	CreateDatabase(ctx context.Context, name string, options Options) error
	// DropDatabase drops the database named name if it exists.
	DropDatabase(ctx context.Context, name string) error
	// Execute runs a SQL statement and returns the affected row count.
	Execute(ctx context.Context, sql string, params ...any) (int64, error)
	// Query runs a SQL query and returns its rows.
	Query(ctx context.Context, sql string, params ...any) (*database.Statement, error)
	// FetchRow runs a SQL query and returns the first row, or nil.
	FetchRow(ctx context.Context, sql string, params ...any) (map[string]any, error)
	// FetchAll runs a SQL query and returns all rows.
	FetchAll(ctx context.Context, sql string, params ...any) ([]map[string]any, error)
	// SelectBuilder, InsertBuilder, UpdateBuilder and DeleteBuilder return query builders on the connection.
	SelectBuilder() *database.SelectQuery
	InsertBuilder(table string) *database.InsertQuery
	UpdateBuilder(table string) *database.UpdateQuery
	DeleteBuilder(table string) *database.DeleteQuery
	// CreateSchemaTable creates the table that records migrations.
	CreateSchemaTable(ctx context.Context) error
	// VersionLog returns the applied migrations, in the configured version_order.
	VersionLog(ctx context.Context) ([]VersionLogEntry, error)
	// Migrated records that a migration ran in direction (DirectionUp
	// inserts a row, DirectionDown deletes it).
	Migrated(ctx context.Context, version int64, name, direction string, start, end time.Time) error
	// ToggleBreakpoint, SetBreakpoint, UnsetBreakpoint and ResetAllBreakpoints manage breakpoints in the schema table.
	ToggleBreakpoint(ctx context.Context, version int64) error
	SetBreakpoint(ctx context.Context, version int64) error
	UnsetBreakpoint(ctx context.Context, version int64) error
	ResetAllBreakpoints(ctx context.Context) (int64, error)
	// CastToBool converts v to the adapter's boolean representation.
	CastToBool(v bool) any
	// Transactional runs fn, a migration's body, in a transaction of the
	// adapter's connection. SqliteAdapter suspends foreign key enforcement
	// around it; the others run Connection.Transactional. A wrapper that
	// embeds an Adapter forwards it with the rest.
	Transactional(ctx context.Context, fn func(ctx context.Context) error) error
}

// VersionLogEntry is one row of the schema table.
type VersionLogEntry struct {
	Version       int64
	MigrationName string
	StartTime     string
	EndTime       string
	Breakpoint    bool
}

// NewAdapter returns the adapter for the connection's driver, recording
// migrations in schemaTable (DefaultSchemaTable when "").
func NewAdapter(conn *database.Connection, schemaTable string) (Adapter, error) {
	if schemaTable == "" {
		schemaTable = DefaultSchemaTable
	}
	switch conn.Driver().Name() {
	case "Sqlite":
		return NewSqliteAdapter(conn, schemaTable)
	case "Mysql":
		return NewMysqlAdapter(conn, schemaTable)
	case "Postgres":
		return NewPostgresAdapter(conn, schemaTable)
	}
	return nil, fmt.Errorf("%w: no adapter for the %s driver yet", ErrUnsupportedAdapter, conn.Driver().Name())
}

// datetimeTypes are the column types whose default may be the SQL
// expression CURRENT_TIMESTAMP rather than a string.
var datetimeTypes = []string{TypeDatetime, TypeTimestamp, TypeTime, TypeDate}

// schemaColumn converts a column into the description that the database
// package's schema dialects write, as the plugin's Column::toArray does.
func schemaColumn(c *Column) schema.Column {
	typ := c.Type()
	length, hasLength := c.Limit()
	precision, hasPrecision := c.Precision()
	scale, hasScale := c.Scale()
	if hasPrecision {
		switch typ {
		case TypeTimestamp:
			typ = schema.TypeTimestampFractional
		case TypeDatetime:
			typ = schema.TypeDatetimeFractional
		}
	}
	out := schema.Column{
		Name:          c.Name(),
		Type:          typ,
		Null:          new(c.IsNull()),
		Unsigned:      !c.IsSigned(),
		AutoIncrement: c.IsIdentity(),
		Generated:     c.Generated(),
		Comment:       c.Comment(),
		Collate:       c.Collation(),
		OnUpdate:      c.Update(),
	}
	if srid, ok := c.Srid(); ok {
		out.Srid = new(srid)
	}
	// CakePHP's decimal is (length, precision); the plugin's is
	// (precision, scale).
	if typ == TypeDecimal {
		if hasPrecision {
			out.Length = new(precision)
		} else if hasLength {
			out.Length = new(length)
		}
		if hasScale {
			out.Precision = new(scale)
		}
	} else {
		if hasLength {
			out.Length = new(length)
		}
		if hasScale {
			out.Precision = new(scale)
		} else if hasPrecision {
			out.Precision = new(precision)
		}
	}
	switch def := c.Default().(type) {
	case Literal:
		out.Default = schema.Expression(def)
	case string:
		// Deviation: the SQLite dialect would write CURRENT_TIMESTAMP as a
		// quoted string; the plugin's own default writer leaves it bare for
		// date and time columns, and so does gocake.
		if strings.HasPrefix(strings.ToUpper(def), "CURRENT_TIMESTAMP") && slices.Contains(datetimeTypes, c.Type()) {
			out.Default = schema.Expression(def)
		} else {
			out.Default = def
		}
	default:
		out.Default = def
	}
	return out
}

// indexCovers reports whether index has exactly columns, in order, names
// compared case-insensitively. It is the one meaning of Adapter.HasIndex on
// every database; the plugin's adapters differ (MySQL lowercases only the
// asked columns, PostgreSQL compares sets case-sensitively), which
// specs/migrations-adapters.md records.
func indexCovers(index schema.Index, columns []string) bool {
	return slices.EqualFunc(index.Columns, columns, strings.EqualFold)
}
