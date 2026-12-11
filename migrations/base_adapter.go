package migrations

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
)

// Version order options for Adapter.VersionLog and Manager.Rollback.
const (
	VersionOrderCreation  = "creation"
	VersionOrderExecution = "execution"
)

// baseAdapter holds the options, IO, schema table name and dry-run state
// shared by SqliteAdapter, MysqlAdapter and PostgresAdapter. It ports the
// common machinery of the plugin's AbstractAdapter.
type baseAdapter struct {
	options       Options
	io            *console.ConsoleIo
	schemaTable   string
	createdTables []string
}

func newBaseAdapter(schemaTable, adapterType string) baseAdapter {
	if schemaTable == "" {
		schemaTable = DefaultSchemaTable
	}
	return baseAdapter{
		options: Options{
			"adapter":         adapterType,
			"migration_table": schemaTable,
			"version_order":   VersionOrderCreation,
		},
		schemaTable: schemaTable,
	}
}

// SchemaTableName implements Adapter.
func (b *baseAdapter) SchemaTableName() string { return b.schemaTable }

// SetSchemaTableName sets the name of the table that records migrations.
func (b *baseAdapter) SetSchemaTableName(name string) {
	if name == "" {
		return
	}
	b.schemaTable = name
	if b.options == nil {
		b.options = Options{}
	}
	b.options["migration_table"] = name
}

// Options returns a copy of the adapter's options map.
func (b *baseAdapter) Options() Options {
	out := Options{}
	for k, v := range b.options {
		out[k] = v
	}
	return out
}

// setOptions merges or replaces adapter options, keeping defaults for
// unspecified internal keys like version_order and adapter.
func (b *baseAdapter) setOptions(options Options) {
	if b.options == nil {
		b.options = Options{}
	}
	next := Options{}
	if v, ok := b.options["adapter"]; ok {
		next["adapter"] = v
	}
	if v, ok := b.options["version_order"]; ok {
		next["version_order"] = v
	}
	for k, v := range options {
		next[k] = v
	}
	b.options = next
	if name, ok := next["migration_table"].(string); ok && name != "" {
		b.schemaTable = name
	}
}

// HasOption reports whether option name is set to a non-nil value.
func (b *baseAdapter) HasOption(name string) bool {
	v, ok := b.options[name]
	return ok && v != nil
}

// Option returns the value of option name, or nil if not set.
func (b *baseAdapter) Option(name string) any {
	return b.options[name]
}

// SetIO sets the console IO used for verbose and dry-run SQL output.
func (b *baseAdapter) SetIO(io *console.ConsoleIo) { b.io = io }

// IO returns the adapter's console IO, or nil.
func (b *baseAdapter) IO() *console.ConsoleIo { return b.io }

// IsDryRunEnabled reports whether the adapter dumps SQL instead of
// executing statements.
func (b *baseAdapter) IsDryRunEnabled() bool {
	v, ok := b.options["dryrun"].(bool)
	return ok && v
}

// verboseLog writes sql to IO when dry-run is enabled or IO is verbose.
func (b *baseAdapter) verboseLog(sql string) {
	if b.io == nil {
		return
	}
	if !b.IsDryRunEnabled() && b.io.Level() != console.Verbose {
		return
	}
	b.io.Out(sql)
}

func (b *baseAdapter) addCreatedTable(quoted string) {
	if !strings.HasSuffix(quoted, "phinxlog") && !strings.HasSuffix(quoted, `"phinxlog"`) && !strings.HasSuffix(quoted, "`phinxlog`") {
		b.createdTables = append(b.createdTables, quoted)
	}
}

func (b *baseAdapter) updateCreatedTableName(oldQuoted, newQuoted string) {
	for i, name := range b.createdTables {
		if name == oldQuoted {
			b.createdTables[i] = newQuoted
			return
		}
	}
}

func (b *baseAdapter) removeCreatedTable(quoted string) {
	b.createdTables = slices.DeleteFunc(b.createdTables, func(s string) bool { return s == quoted })
}

func (b *baseAdapter) hasCreatedTable(quoted string) bool {
	return slices.Contains(b.createdTables, quoted)
}

func (b *baseAdapter) clearCreatedTables() {
	b.createdTables = nil
}

// versionOrderSQL returns the ORDER BY clause for VersionLog, or an error
// for an unknown version_order option.
func (b *baseAdapter) versionOrderSQL() (string, error) {
	order, _ := b.options["version_order"].(string)
	if order == "" {
		order = VersionOrderCreation
	}
	switch order {
	case VersionOrderCreation:
		return "version ASC", nil
	case VersionOrderExecution:
		return "start_time ASC, version ASC", nil
	default:
		return "", fmt.Errorf("%w: invalid version_order configuration option %q", ErrInvalidOption, order)
	}
}

// executeSQL formats sql with a trailing semicolon, logs it in dry-run or
// verbose mode, and executes it unless dry-run is active.
func (b *baseAdapter) executeSQL(ctx context.Context, conn *database.Connection, sql string, params ...any) (int64, error) {
	stmt := strings.TrimRight(sql, "; \t\n\r\x00\x0b") + ";"
	b.verboseLog(stmt)
	if b.IsDryRunEnabled() {
		return 0, nil
	}
	res, err := conn.Execute(ctx, stmt, params...)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, nil
	}
	return n, nil
}

// fetchAllAny executes sql and returns every row as a map of column name to
// Go value (the plugin's fetchAll).
func fetchAllAny(ctx context.Context, conn *database.Connection, query string, args ...any) ([]map[string]any, error) {
	rows, err := conn.Query(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names := rows.Columns()
	var out []map[string]any
	for rows.Next() {
		values := make([]any, len(names))
		dest := make([]any, len(names))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			return nil, err
		}
		row := make(map[string]any, len(names))
		for i, name := range names {
			if bs, ok := values[i].([]byte); ok {
				row[name] = string(bs)
			} else {
				row[name] = values[i]
			}
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// fetchRowAny executes sql and returns the first row, or nil if no rows.
func fetchRowAny(ctx context.Context, conn *database.Connection, query string, args ...any) (map[string]any, error) {
	rows, err := fetchAllAny(ctx, conn, query, args...)
	if err != nil || len(rows) == 0 {
		return nil, err
	}
	return rows[0], nil
}

// ErrQueryType is returned for an unknown query builder type.
var ErrQueryType = errors.New("query type must be one of: select, insert, update, delete")

// toggleBreakpoint flips the breakpoint flag on version in the schema table.
func toggleBreakpointSQL(ctx context.Context, conn *database.Connection, table string, quoteCol func(string) string, version int64) error {
	q := fmt.Sprintf(
		"UPDATE %s SET %s = CASE %s WHEN true THEN false ELSE true END, %s = %s WHERE %s = ?",
		table, quoteCol("breakpoint"), quoteCol("breakpoint"), quoteCol("start_time"), quoteCol("start_time"), quoteCol("version"),
	)
	_, err := conn.Execute(ctx, q, version)
	return err
}

// markBreakpointSQL sets the breakpoint flag on version in the schema table.
func markBreakpointSQL(ctx context.Context, conn *database.Connection, table string, quoteCol func(string) string, castBool func(bool) any, version int64, state bool) error {
	q := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = %s WHERE %s = ?",
		table, quoteCol("breakpoint"), quoteCol("start_time"), quoteCol("start_time"), quoteCol("version"),
	)
	_, err := conn.Execute(ctx, q, castBool(state), version)
	return err
}

// resetAllBreakpointsSQL clears every breakpoint in the schema table and
// returns how many rows changed.
func resetAllBreakpointsSQL(ctx context.Context, conn *database.Connection, table string, quoteCol func(string) string, castBool func(bool) any) (int64, error) {
	q := fmt.Sprintf(
		"UPDATE %s SET %s = ?, %s = %s WHERE %s <> ?",
		table, quoteCol("breakpoint"), quoteCol("start_time"), quoteCol("start_time"), quoteCol("breakpoint"),
	)
	res, err := conn.Execute(ctx, q, castBool(false), castBool(false))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
