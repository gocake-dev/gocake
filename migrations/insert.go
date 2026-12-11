package migrations

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/database"
)

// Row is one row of data to insert: column name to value. A Literal value
// is written into the statement as SQL (Literal("CURRENT_TIMESTAMP")); a
// bool is stored the way the adapter stores booleans; a time.Time is
// converted to UTC and written as "2006-01-02 15:04:05" with its fraction
// of a second, if any ("...05.25"); anything else is bound as a parameter.
type Row map[string]any

// ErrRowColumns is returned by BulkInsert when the rows do not all have the
// same columns: one statement has one column list, and a row with other
// columns would lose values or bind NULL for columns it does not name.
var ErrRowColumns = errors.New("migrations: rows of a bulk insert must have the same columns")

// insertTimeLayout writes a time with up to microseconds, trailing zeros
// (and the dot) dropped, which all three databases read as a datetime.
const insertTimeLayout = "2006-01-02 15:04:05.999999"

// insertSQL writes the plugin's generateInsertSql/generateBulkInsertSql:
// INSERT INTO table (columns) [override ]VALUES (...), (...), with "?" for
// bound values and the SQL of Literal values. The columns are those of the
// first row in sorted order (a Go map has no order); the caller has checked
// with sameColumns that every row has exactly those columns. It returns the
// statement and the values to bind, booleans converted by castBool.
func insertSQL(quoteTable, quoteColumn func(string) string, table, override string, rows []Row, castBool func(bool) any) (string, []any) {
	columns := slices.Sorted(maps.Keys(rows[0]))
	quoted := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = quoteColumn(c)
	}
	var b strings.Builder
	b.WriteString("INSERT INTO ")
	b.WriteString(quoteTable(table))
	b.WriteString(" (")
	b.WriteString(strings.Join(quoted, ", "))
	b.WriteString(") ")
	b.WriteString(override)
	b.WriteString("VALUES ")
	var args []any
	for i, row := range rows {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("(")
		for j, c := range columns {
			if j > 0 {
				b.WriteString(", ")
			}
			switch v := row[c].(type) {
			case Literal:
				b.WriteString(string(v))
				continue
			case bool:
				args = append(args, castBool(v))
			case time.Time:
				args = append(args, v.UTC().Format(insertTimeLayout))
			default:
				args = append(args, v)
			}
			b.WriteString("?")
		}
		b.WriteString(")")
	}
	return b.String(), args
}

// sameColumns reports whether every row has exactly the columns of the
// first, so that the rows can go into one statement.
func sameColumns(rows []Row) bool {
	for _, row := range rows[1:] {
		if len(row) != len(rows[0]) {
			return false
		}
		for c := range row {
			if _, ok := rows[0][c]; !ok {
				return false
			}
		}
	}
	return true
}

// dryRunInsertSQL writes a complete INSERT statement with values formatted
// inline for dry-run output (matching AbstractAdapter::generateInsertSql /
// generateBulkInsertSql).
func dryRunInsertSQL(conn *database.Connection, quoteTable, quoteColumn func(string) string, table, override string, rows []Row, castBool func(bool) any) string {
	columns := slices.Sorted(maps.Keys(rows[0]))
	quoted := make([]string, len(columns))
	for i, c := range columns {
		quoted[i] = quoteColumn(c)
	}
	var b strings.Builder
	b.WriteString("INSERT INTO ")
	b.WriteString(quoteTable(table))
	b.WriteString(" (")
	b.WriteString(strings.Join(quoted, ", "))
	b.WriteString(") ")
	b.WriteString(override)
	b.WriteString("VALUES ")
	for i, row := range rows {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString("(")
		for j, c := range columns {
			if j > 0 {
				b.WriteString(", ")
			}
			b.WriteString(quoteDryRunValue(conn, row[c], castBool))
		}
		b.WriteString(")")
	}
	b.WriteString(";")
	return b.String()
}

func quoteDryRunValue(conn *database.Connection, v any, castBool func(bool) any) string {
	switch val := v.(type) {
	case nil:
		return "null"
	case Literal:
		return string(val)
	case bool:
		b := castBool(val)
		if bv, ok := b.(bool); ok {
			if bv {
				return "true"
			}
			return "false"
		}
		return fmt.Sprint(b)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return fmt.Sprint(val)
	case time.Time:
		return conn.Driver().Quote(val.UTC().Format(insertTimeLayout))
	case string:
		return conn.Driver().Quote(val)
	default:
		return conn.Driver().Quote(fmt.Sprint(val))
	}
}

// execInsert runs one INSERT statement for rows; no rows is a no-op, and
// rows of different columns are ErrRowColumns. When dry-run is active, the
// formatted SQL is printed to base.io and nothing is executed.
func execInsert(ctx context.Context, b *baseAdapter, conn *database.Connection, quoteTable, quoteColumn func(string) string, table, override string, rows []Row, castBool func(bool) any) error {
	if len(rows) == 0 {
		return nil
	}
	if !sameColumns(rows) {
		return fmt.Errorf("insert into %q: %w", table, ErrRowColumns)
	}
	if b.IsDryRunEnabled() {
		if b.io != nil {
			b.io.Out(dryRunInsertSQL(conn, quoteTable, quoteColumn, table, override, rows, castBool))
		}
		return nil
	}
	query, args := insertSQL(quoteTable, quoteColumn, table, override, rows, castBool)
	_, err := conn.Execute(ctx, query, args...)
	return err
}

// boolAsInt is the plugin's castToBool for databases that store booleans
// as integers (MySQL and SQLite).
func boolAsInt(v bool) any {
	if v {
		return 1
	}
	return 0
}

// boolAsBool is PostgresAdapter::castToBool.
func boolAsBool(v bool) any { return v }

// Insert implements Adapter.
func (a *SqliteAdapter) Insert(ctx context.Context, table *TableDef, row Row) error {
	return execInsert(ctx, &a.baseAdapter, a.conn, a.QuoteTableName, a.QuoteColumnName, table.Name(), "", []Row{row}, boolAsInt)
}

// BulkInsert implements Adapter.
func (a *SqliteAdapter) BulkInsert(ctx context.Context, table *TableDef, rows []Row) error {
	return execInsert(ctx, &a.baseAdapter, a.conn, a.QuoteTableName, a.QuoteColumnName, table.Name(), "", rows, boolAsInt)
}

// Insert implements Adapter.
func (a *MysqlAdapter) Insert(ctx context.Context, table *TableDef, row Row) error {
	return execInsert(ctx, &a.baseAdapter, a.conn, a.QuoteTableName, a.QuoteColumnName, table.Name(), "", []Row{row}, boolAsInt)
}

// BulkInsert implements Adapter.
func (a *MysqlAdapter) BulkInsert(ctx context.Context, table *TableDef, rows []Row) error {
	return execInsert(ctx, &a.baseAdapter, a.conn, a.QuoteTableName, a.QuoteColumnName, table.Name(), "", rows, boolAsInt)
}

// postgresOverride lets an insert set an identity column (the plugin's
// OVERRIDE_SYSTEM_VALUE, written because useIdentity is always on).
const postgresOverride = "OVERRIDING SYSTEM VALUE "

// Insert implements Adapter.
func (a *PostgresAdapter) Insert(ctx context.Context, table *TableDef, row Row) error {
	return execInsert(ctx, &a.baseAdapter, a.conn, a.QuoteTableName, a.QuoteColumnName, table.Name(), postgresOverride, []Row{row}, boolAsBool)
}

// BulkInsert implements Adapter.
func (a *PostgresAdapter) BulkInsert(ctx context.Context, table *TableDef, rows []Row) error {
	return execInsert(ctx, &a.baseAdapter, a.conn, a.QuoteTableName, a.QuoteColumnName, table.Name(), postgresOverride, rows, boolAsBool)
}
