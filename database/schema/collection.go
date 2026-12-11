package schema

import (
	"context"

	"github.com/gocake-dev/gocake/database"
)

// Collection lists and describes the tables of one connection: CakePHP's
// Schema\Collection. It is what the ORM reads a table's structure from. A
// Collection is safe for concurrent use.
type Collection struct {
	dialect Dialect
}

// NewCollection returns the collection of a connection. A driver with no
// schema dialect is an error wrapping ErrSchema.
func NewCollection(conn *database.Connection) (*Collection, error) {
	d, err := NewDialect(conn)
	if err != nil {
		return nil, err
	}
	return &Collection{dialect: d}, nil
}

// Dialect returns the schema dialect the collection describes tables with.
func (c *Collection) Dialect() Dialect { return c.dialect }

// ListTables returns the names of the tables and views of the connection's
// database or schema, sorted.
func (c *Collection) ListTables(ctx context.Context) ([]string, error) {
	return c.dialect.ListTables(ctx)
}

// ListTablesWithoutViews returns the names of the tables, sorted.
func (c *Collection) ListTablesWithoutViews(ctx context.Context) ([]string, error) {
	return c.dialect.ListTablesWithoutViews(ctx)
}

// Describe returns the TableSchema of a table; the name may be
// "schema.table". A table that cannot be described is an error wrapping
// ErrSchema.
func (c *Collection) Describe(ctx context.Context, table string) (*TableSchema, error) {
	return c.dialect.Describe(ctx, table)
}
