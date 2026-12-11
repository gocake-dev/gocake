package orm

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/database/schema"
)

// AliasLengthError is SetSchema's and Schema's error for a column whose
// field alias (Alias__column) is longer than the connection's driver
// allows (Table::checkAliasLengths): the ORM's queries could not name it.
type AliasLengthError struct {
	// Alias is the table's alias, Column the column, and MaxLength the
	// driver's limit less the two characters of "__".
	Alias, Column string
	MaxLength     int
}

// Error is CakePHP's message.
func (e *AliasLengthError) Error() string {
	return "ORM queries generate field aliases using the table name/alias and column name. " +
		fmt.Sprintf("The table alias `%s` and column `%s` create an alias longer than (%d). ", e.Alias, e.Column, e.MaxLength) +
		"You must change the table schema in the database and shorten either the table or column " +
		"identifier so they fit within the database alias limits."
}

// Schema returns the table's schema, Table::getSchema: described from
// the database the first time (a table that cannot be described is an
// error wrapping schema.ErrSchema) and kept, so that the same
// *schema.TableSchema comes back every time. A change made on it, such
// as SetColumnType, is the table's: the column types the table binds
// and hydrates with are built from it on the first query, so change it
// before the table is used (in the application's table constructor, as
// CakePHP's initialize does) or hand it to SetSchema again. Do not
// modify the returned *schema.TableSchema once the table serves queries
// (TableSchema is not safe for concurrent modification).
func (t *Table[E]) Schema(ctx context.Context) (*schema.TableSchema, error) {
	t.mu.RLock()
	s := t.schema
	t.mu.RUnlock()
	if s != nil {
		return s, nil
	}
	conn, err := t.Connection()
	if err != nil {
		return nil, err
	}
	dialect, err := schema.NewDialect(conn)
	if err != nil {
		return nil, err
	}
	s, err = dialect.Describe(ctx, t.table)
	if err != nil {
		return nil, err
	}
	if err = t.checkAliasLengths(s); err != nil {
		return nil, err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.schema == nil {
		t.schema = s
	}
	return t.schema, nil
}

// SetSchema makes s the table's schema, Table::setSchema, in place of
// the one read from the database, and forgets the column types built
// from the previous one. It fails with an *AliasLengthError when one of
// s's columns cannot be aliased on the table's connection (CakePHP checks
// only in debug mode; gocake always does, as such a table's queries
// would fail).
func (t *Table[E]) SetSchema(s *schema.TableSchema) error {
	if err := t.checkAliasLengths(s); err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.schema = s
	t.types = nil
	return nil
}

// checkAliasLengths is Table::checkAliasLengths: every Alias__column of
// s must fit the driver's MaxAliasLength.
func (t *Table[E]) checkAliasLengths(s *schema.TableSchema) error {
	conn, err := t.Connection()
	if err != nil {
		return err
	}
	limit := conn.Driver().MaxAliasLength()
	if limit == 0 {
		return nil
	}
	for _, name := range s.Columns() {
		if len(t.alias)+2+len(name) > limit {
			return &AliasLengthError{Alias: t.alias, Column: name, MaxLength: limit - 2}
		}
	}
	return nil
}

// Columns returns the columns of the table's Schema, in the order the
// table declares them, Table::getSchema()->columns() with the details of
// each column.
func (t *Table[E]) Columns(ctx context.Context) ([]schema.Column, error) {
	s, err := t.Schema(ctx)
	if err != nil {
		return nil, err
	}
	return columnsOf(s)
}

func columnsOf(s *schema.TableSchema) ([]schema.Column, error) {
	names := s.Columns()
	columns := make([]schema.Column, 0, len(names))
	for _, name := range names {
		c, err := s.Column(name)
		if err != nil {
			return nil, err
		}
		columns = append(columns, c)
	}
	return columns, nil
}
