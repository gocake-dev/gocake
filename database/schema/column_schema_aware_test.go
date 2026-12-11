package schema

import (
	"context"
	"reflect"
	"testing"

	"github.com/gocake-dev/gocake/database"
)

// schemaAwareType is CakePHP's test_app ColumnSchemaAwareType: it declares
// its columns as TEXT (with a marked comment on MySQL) and describes any
// column of its name as a 255-long text column.
type schemaAwareType struct {
	database.NamedType
}

func (schemaAwareType) ToDatabase(v any, _ database.Driver) (any, error) { return v, nil }
func (schemaAwareType) ToGo(v any, _ database.Driver) (any, error)       { return v, nil }
func (schemaAwareType) Marshal(v any) any                                { return v }

func (schemaAwareType) ColumnSQL(t *TableSchema, column string, driver database.Driver) (string, bool, error) {
	c, err := t.Column(column)
	if err != nil {
		return "", false, err
	}
	sql := driver.QuoteIdentifier(column) + " TEXT"
	if c.Null != nil && !*c.Null {
		sql += " NOT NULL"
	}
	if driver.Name() == "Mysql" && c.Comment != "" {
		comment, err := database.SchemaValue(driver, c.Comment+" (schema aware)")
		if err != nil {
			return "", false, err
		}
		sql += " COMMENT " + comment
	}
	return sql, true, nil
}

func (schemaAwareType) ConvertColumnDefinition(Column, database.Driver) (Column, bool) {
	return Column{Type: TypeText, Length: new(255), Comment: "Custom schema aware type comment"}, true
}

// mapSchemaAwareType maps name to schemaAwareType for the test and
// restores the type map afterwards.
func mapSchemaAwareType(t *testing.T, name string) {
	t.Helper()
	saved := database.TypeConstructors()
	t.Cleanup(func() { database.SetTypeConstructors(saved) })
	database.MapType(name, func(n string) database.Type { return schemaAwareType{database.NewNamedType(n)} })
}

// A type of the application's own can decide how its columns are declared
// (a database-specific type, a comment), so tables created from a schema get
// the column the type needs on every database. The statement is run, so it
// is valid SQL there.
//
// Ports: Database/ColumnSchemaAwareTypeTest::testColumnSql
func TestColumnSchemaAwareTypeWritesItsColumn(t *testing.T) {
	mapSchemaAwareType(t, "columnSchemaAwareType")
	sqlite, sqliteConn := sqliteDialect(t)
	mysql, mysqlConn := mysqlDialect(t)
	postgres, postgresConn := postgresDialect(t)
	cases := []struct {
		name string
		d    Dialect
		conn *database.Connection
		want string
	}{
		{"sqlite", sqlite, sqliteConn, `"field" TEXT NOT NULL`},
		{"mysql", mysql, mysqlConn, "`field` TEXT NOT NULL COMMENT 'Lorem ipsum (schema aware)'"},
		{"postgres", postgres, postgresConn, `"field" TEXT NOT NULL`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			table := NewTableSchema("schema_aware",
				Column{Name: "field", Type: "columnSchemaAwareType", Null: new(false), Comment: "Lorem ipsum"})
			got, err := tc.d.ColumnSQL(table, "field")
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %s, want %s", got, tc.want)
			}
			statements, err := table.CreateSQL(tc.conn)
			if err != nil {
				t.Fatal(err)
			}
			run(t, tc.conn, statements)
			if _, err := tc.d.ColumnSQL(table, "missing"); err == nil {
				t.Error("a missing column should be an error")
			}
		})
	}
}

// Only a mapped type is consulted: with the type map cleared, a column is
// written by the dialect as usual instead of falling back to a type built
// for an unknown name.
//
// Ports: Database/ColumnSchemaAwareTypeTest::testColumnSqlForUnmappedType
func TestColumnSQLForUnmappedType(t *testing.T) {
	saved := database.TypeConstructors()
	t.Cleanup(func() { database.SetTypeConstructors(saved) })
	database.ClearTypes()
	dialects := map[string]Dialect{
		"sqlite":   func() Dialect { d, _ := sqliteDialect(t); return d }(),
		"mysql":    offlineMysqlDialect(t),
		"postgres": offlinePostgresDialect(t),
	}
	want := map[string]string{
		"sqlite":   `"field" TIME NOT NULL`,
		"mysql":    "`field` TIME NOT NULL",
		"postgres": `"field" TIME NOT NULL`,
	}
	table := NewTableSchema("table", Column{Name: "field", Type: TypeTime, Null: new(false)})
	for name, d := range dialects {
		got, err := d.ColumnSQL(table, "field")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != want[name] {
			t.Errorf("%s: got %s, want %s", name, got, want[name])
		}
	}
}

// A described column whose database type name is mapped to a
// ColumnSchemaAware type reads as the column the type says, with the name,
// nullability and default the database reports.
func TestColumnSchemaAwareTypeConvertsDescribedColumns(t *testing.T) {
	mapSchemaAwareType(t, "schemaaware")
	want := Column{Type: TypeText, Length: new(255), Comment: "Custom schema aware type comment"}
	mysqlGot, err := offlineMysqlDialect(t).convertColumn("schemaaware(10)")
	if err != nil {
		t.Fatal(err)
	}
	postgresGot, err := offlinePostgresDialect(t).convertColumn("schemaaware")
	if err != nil {
		t.Fatal(err)
	}
	for name, got := range map[string]Column{"mysql": mysqlGot, "postgres": postgresGot} {
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: got %+v, want %+v", name, got, want)
		}
	}

	d, conn := sqliteDialect(t)
	if _, err := conn.Execute(context.Background(), `CREATE TABLE things (id INTEGER, body SCHEMAAWARE NOT NULL DEFAULT 'x')`); err != nil {
		t.Fatal(err)
	}
	columns, err := d.DescribeColumns(context.Background(), "things")
	if err != nil {
		t.Fatal(err)
	}
	body := columns[1]
	if body.Name != "body" || body.Type != TypeText || body.Length == nil || *body.Length != 255 ||
		body.Null == nil || *body.Null || body.Default != "x" {
		t.Errorf("got %+v", body)
	}
	if columns[0].Type != TypeInteger {
		t.Errorf("an unmapped type should convert as usual, got %+v", columns[0])
	}
}
