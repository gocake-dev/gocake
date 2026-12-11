package schema

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// Every way of describing a table wraps a failure to read it in ErrSchema,
// so a caller can tell "this table cannot be described" from other errors
// with one errors.Is, and still finds the cause.
func TestDescribeErrorsWrapErrSchema(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	sqlite, _ := sqliteDialect(t)
	mysql, _ := mysqlDialect(t)
	postgres, _ := postgresDialect(t)
	for name, d := range map[string]Dialect{"sqlite": sqlite, "mysql": mysql, "postgres": postgres} {
		_, colErr := d.DescribeColumns(ctx, "articles")
		_, ixErr := d.DescribeIndexes(ctx, "articles")
		_, fkErr := d.DescribeForeignKeys(ctx, "articles")
		for what, err := range map[string]error{"columns": colErr, "indexes": ixErr, "foreign keys": fkErr} {
			if !errors.Is(err, ErrSchema) || !errors.Is(err, context.Canceled) {
				t.Errorf("%s %s: err = %v, want ErrSchema wrapping context.Canceled", name, what, err)
			}
		}
	}
}

// columnSQL is d.ColumnDefinitionSQL(c), failing the test on an error.
func columnSQL(t *testing.T, d Dialect, c Column) string {
	t.Helper()
	sql, err := d.ColumnDefinitionSQL(c)
	if err != nil {
		t.Fatalf("ColumnDefinitionSQL(%+v): %v", c, err)
	}
	return sql
}

// A default with no SQL literal form fails the column definition with the
// column's name, on every dialect, instead of writing Go's %v of it into
// CREATE TABLE.
func TestColumnDefinitionRejectsDefaultWithoutLiteral(t *testing.T) {
	sqlite, _ := sqliteDialect(t)
	mysql, _ := mysqlDialect(t)
	postgres, _ := postgresDialect(t)
	for name, d := range map[string]Dialect{"sqlite": sqlite, "mysql": mysql, "postgres": postgres} {
		sql, err := d.ColumnDefinitionSQL(Column{Name: "tags", Type: TypeString, Default: []string{"a"}})
		if !errors.Is(err, database.ErrTypeConversion) || !strings.Contains(err.Error(), `"tags"`) {
			t.Errorf("%s: ColumnDefinitionSQL = %q, %v; want ErrTypeConversion naming the column", name, sql, err)
		}
	}
}
