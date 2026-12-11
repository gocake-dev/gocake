package database

import (
	"context"
	"database/sql"
	"fmt"
	"iter"
	"slices"
)

// Statement is the result of a statement that returns rows, CakePHP's
// Statement: Connection.Query and SelectQuery.Execute return one. Its rows
// are read one at a time or all at once; a SelectQuery's are converted
// through the query's select type map (unless results casting is disabled)
// and, when read as a map, passed through the query's result decorators.
// The fetch methods return text the driver reads as bytes as a string.
// Next, Scan and Err read the rows as database/sql's Rows does, into typed
// variables and without conversion. The caller closes the statement (Close,
// CakePHP's closeCursor), unless it reads it to the end with Next,
// FetchAllAssoc, FetchAllNum or Rows, which close it. Execute runs it
// again.
//
// A Statement is not safe for concurrent use. CakePHP's fetch modes are
// methods: 'assoc' is FetchAssoc, 'num' is FetchNum; 'obj' (stdClass) has
// no Go equivalent, the map of FetchAssoc is the row with named fields.
type Statement struct {
	driver     Driver
	rows       *sql.Rows
	run        func(ctx context.Context, args []any) (*sql.Rows, error)
	args       []any
	query      string
	columns    []string
	cast       RowDecorator
	typed      []bool
	decorators []RowDecorator
	values     []any
	dest       []any
}

// newStatement wraps rows, the result of run(ctx, args), which Execute
// calls again. Rows are converted through selectTypes when castEnabled
// (cast; typed tells which columns it converts).
func newStatement(rows *sql.Rows, run func(context.Context, []any) (*sql.Rows, error), query string, args []any, selectTypes map[string]string, castEnabled bool, d Driver, decorators []RowDecorator) (*Statement, error) {
	s := &Statement{
		driver:     d,
		run:        run,
		args:       args,
		query:      query,
		decorators: decorators,
	}
	if err := s.setRows(rows); err != nil {
		return nil, err
	}
	if castEnabled && len(selectTypes) > 0 {
		s.cast = newFieldTypeConverter(selectTypes, d)
		s.typed = make([]bool, len(s.columns))
		for i, col := range s.columns {
			_, s.typed[i] = selectTypes[col]
		}
	}
	return s, nil
}

// setRows makes rows the statement's cursor and reads its columns.
func (s *Statement) setRows(rows *sql.Rows) error {
	columns, err := rows.Columns()
	if err != nil {
		_ = rows.Close()
		return err
	}
	s.rows = rows
	s.columns = columns
	s.values = make([]any, len(columns))
	s.dest = make([]any, len(columns))
	return nil
}

// Execute runs the statement again, Statement::execute: the current
// cursor is closed and the rows are read from the start of a new result.
// With no args the statement's arguments are sent again; otherwise args
// replace them (converted and checked as Connection.Query's are). It runs
// in the transaction or Session ctx carries, if any. The columns of the new
// result must be the ones the statement was built with, since a
// SelectQuery's conversions are by column.
func (s *Statement) Execute(ctx context.Context, args ...any) error {
	if err := s.rows.Close(); err != nil {
		return err
	}
	if len(args) > 0 {
		s.args = args
	}
	rows, err := s.run(ctx, s.args)
	if err != nil {
		return err
	}
	columns := s.columns
	if err := s.setRows(rows); err != nil {
		return err
	}
	if s.typed != nil && !slices.Equal(columns, s.columns) {
		_ = s.Close()
		return fmt.Errorf("database: statement ran again returned columns %v, not %v", s.columns, columns)
	}
	return nil
}

// Next prepares the next row for Scan, as database/sql's Rows.Next does:
// it returns false when there are no more rows or reading failed (see
// Err), and the cursor is then closed.
func (s *Statement) Next() bool { return s.rows.Next() }

// Scan copies the columns of the row Next prepared into dest, as
// database/sql's Rows.Scan does. The select type map and decorators do
// not apply: dest's types choose the conversion.
func (s *Statement) Scan(dest ...any) error { return s.readError(s.rows.Scan(dest...)) }

// Err returns the error that ended a Next loop, if any.
func (s *Statement) Err() error { return s.readError(s.rows.Err()) }

// QueryString returns the SQL the statement ran, Statement::queryString.
func (s *Statement) QueryString() string { return s.query }

// Columns returns the names of the columns of the result, in order.
func (s *Statement) Columns() []string { return append([]string(nil), s.columns...) }

// ColumnCount returns the number of columns of the result,
// Statement::columnCount.
func (s *Statement) ColumnCount() int { return len(s.columns) }

// Close releases the cursor, Statement::closeCursor. It may be called
// more than once.
func (s *Statement) Close() error { return s.rows.Close() }

// next reads the next row as values in column order, before any
// conversion. ok is false when there are no more rows; the cursor is then
// closed and err is the error that ended the iteration, if any.
func (s *Statement) next() (values []any, ok bool, err error) {
	if !s.rows.Next() {
		if err := s.rows.Err(); err != nil {
			_ = s.rows.Close()
			return nil, false, s.readError(err)
		}
		return nil, false, s.rows.Close()
	}
	for i := range s.values {
		s.values[i] = nil
		s.dest[i] = &s.values[i]
	}
	if err := s.rows.Scan(s.dest...); err != nil {
		return nil, false, s.readError(fmt.Errorf("database: reading a row: %w", err))
	}
	out := make([]any, len(s.values))
	for i, v := range s.values {
		if b, isBytes := v.([]byte); isBytes {
			out[i] = string(b)
			continue
		}
		out[i] = v
	}
	return out, true, nil
}

// assoc makes a map of column to value from values and converts and
// decorates it.
func (s *Statement) assoc(values []any) (map[string]any, error) {
	row := make(map[string]any, len(values))
	for i, col := range s.columns {
		row[col] = values[i]
	}
	var err error
	if s.cast != nil {
		if row, err = s.cast(row); err != nil {
			return nil, err
		}
	}
	for _, d := range s.decorators {
		if row, err = d(row); err != nil {
			return nil, err
		}
	}
	return row, nil
}

// num converts the typed columns of values through the select type map,
// by column name. Decorators work on maps and do not apply here.
func (s *Statement) num(values []any) ([]any, error) {
	if s.cast == nil {
		return values, nil
	}
	row := map[string]any{}
	for i, col := range s.columns {
		if s.typed[i] {
			row[col] = values[i]
		}
	}
	row, err := s.cast(row)
	if err != nil {
		return nil, err
	}
	for i, col := range s.columns {
		if s.typed[i] {
			values[i] = row[col]
		}
	}
	return values, nil
}

// FetchAssoc reads the next row as a map of column (alias) to value,
// converted and decorated, Statement::fetchAssoc. When there are no more
// rows it returns an empty map, as CakePHP returns [], and closes the
// cursor.
func (s *Statement) FetchAssoc() (map[string]any, error) {
	values, ok, err := s.next()
	if err != nil {
		return nil, err
	}
	if !ok {
		return map[string]any{}, nil
	}
	row, err := s.assoc(values)
	return row, s.readError(err)
}

// FetchNum reads the next row as its values in column order, converted
// through the select type map by column name, CakePHP's fetch('num').
// Result decorators take maps and are not applied. It returns nil when
// there are no more rows (CakePHP's false) and closes the cursor.
func (s *Statement) FetchNum() ([]any, error) {
	values, ok, err := s.next()
	if err != nil || !ok {
		return nil, err
	}
	row, err := s.num(values)
	return row, s.readError(err)
}

// FetchColumn reads the next row and returns the value at position,
// Statement::fetchColumn. ok is false when there is no row or no such
// column (CakePHP returns false for both, which a boolean column's false
// value could not be told from).
func (s *Statement) FetchColumn(position int) (value any, ok bool, err error) {
	row, err := s.FetchNum()
	if err != nil || row == nil || position < 0 || position >= len(row) {
		return nil, false, s.readError(err)
	}
	return row[position], true, nil
}

// FetchAllAssoc reads every remaining row as FetchAssoc does and closes
// the cursor, CakePHP's fetchAll('assoc'). With no rows it returns an
// empty list.
func (s *Statement) FetchAllAssoc() ([]map[string]any, error) {
	out := []map[string]any{}
	for row, err := range s.Rows() {
		if err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, nil
}

// FetchAllNum reads every remaining row as FetchNum does and closes the
// cursor, CakePHP's fetchAll('num'). With no rows it returns an empty
// list.
func (s *Statement) FetchAllNum() ([][]any, error) {
	out := [][]any{}
	for {
		row, err := s.FetchNum()
		if err != nil {
			_ = s.rows.Close()
			return nil, err
		}
		if row == nil {
			return out, nil
		}
		out = append(out, row)
	}
}

// Rows iterates over the remaining rows as FetchAssoc reads them,
// Statement::getIterator. The cursor is closed when the iteration ends,
// whether it ran to the end, stopped early or met an error (yielded once,
// with a nil row).
func (s *Statement) Rows() iter.Seq2[map[string]any, error] {
	return func(yield func(map[string]any, error) bool) {
		defer func() { _ = s.rows.Close() }()
		for {
			values, ok, err := s.next()
			if err != nil {
				yield(nil, s.readError(err))
				return
			}
			if !ok {
				return
			}
			row, err := s.assoc(values)
			if err != nil {
				yield(nil, s.readError(err))
				return
			}
			if !yield(row, nil) {
				return
			}
		}
	}
}

// readError closes a failed cursor and preserves its statement for diagnostics.
func (s *Statement) readError(err error) error {
	if err == nil {
		return nil
	}
	_ = s.rows.Close()
	return newQueryError(s.driver, s.query, s.args, err)
}
