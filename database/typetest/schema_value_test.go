package typetest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// schemaValueDriver is a SQLite driver for the literal tests, which need
// no server.
func schemaValueDriver(t *testing.T) database.Driver {
	t.Helper()
	d, err := database.NewDriver("Sqlite", map[string]any{"database": ":memory:"})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// Ports: Database/DriverTest::testSchemaValue, Database/Driver/SqliteTest::testSchemaValue
//
// A column default is written into CREATE TABLE as a literal, where no
// placeholder can stand: NULL and the booleans as keywords, numbers bare,
// and text quoted, so a schema written from a described table declares
// the same defaults.
func TestSchemaValue(t *testing.T) {
	d := schemaValueDriver(t)
	for _, tc := range []struct {
		value any
		want  string
	}{
		// DriverTest's provider.
		{nil, "NULL"}, {false, "FALSE"}, {true, "TRUE"}, {1, "1"}, {"0", "0"}, {"42", "42"},
		// SqliteTest's provider (its mock quotes with double quotes; the
		// driver's Quote uses single ones).
		{3.14159, "3.14159"}, {"33", "33"}, {66, "66"}, {0, "0"}, {10e5, "1000000"}, {"farts", "'farts'"},
	} {
		got, err := database.SchemaValue(d, tc.value)
		if err != nil || got != tc.want {
			t.Errorf("SchemaValue(%#v) = %q, %v; want %q", tc.value, got, err, tc.want)
		}
	}
}

// Ports: Database/DriverTest::testSchemaValueConnectionQuoting
//
// Text that is not a number the database would read back unchanged goes
// through the driver's quoting, so a default can never end the literal and
// run as SQL, and "012" or "1e5" keep their text instead of becoming 12 or
// 100000.
func TestSchemaValueQuotesThroughTheDriver(t *testing.T) {
	d := schemaValueDriver(t)
	type level int
	for _, tc := range []struct {
		value any
		want  string
	}{
		{"string", "'string'"}, {"it's", "'it''s'"}, {"012", "'012'"}, {"1,5", "'1,5'"}, {"1e5", "'1e5'"},
		{" 12", " 12"}, {"-3.5", "-3.5"}, {".5", ".5"}, {"abc", "'abc'"}, {[]byte("x"), "'x'"},
		{uint8(7), "7"}, {int64(-9), "-9"}, {level(3), "3"},
	} {
		got, err := database.SchemaValue(d, tc.value)
		if err != nil || got != tc.want {
			t.Errorf("SchemaValue(%#v) = %q, %v; want %q", tc.value, got, err, tc.want)
		}
	}
}

// textOnly is a value with a text form only.
type textOnly struct{ s string }

func (s textOnly) String() string { return s.s }

// A float default is written as PHP's (string) cast writes it, with 14
// significant digits and PHP's exponent form, so the DDL for a float
// default is the SQL CakePHP writes (1000000, not Go's 1e+06); a float32
// is written by its shortest decimal.
func TestSchemaValueFloats(t *testing.T) {
	d := schemaValueDriver(t)
	for _, tc := range []struct {
		value any
		want  string
	}{
		{1000000.0, "1000000"}, {1e14, "1.0E+14"}, {1e13, "10000000000000"}, {1.5e20, "1.5E+20"},
		{0.0001, "0.0001"}, {0.00001, "1.0E-5"}, {-2.5e-7, "-2.5E-7"}, {0.1 + 0.2, "0.3"},
		{1.0 / 3, "0.33333333333333"}, {2.0, "2"}, {0.0, "0"}, {float32(0.1), "0.1"},
		{float32(1e6), "1000000"},
	} {
		got, err := database.SchemaValue(d, tc.value)
		if err != nil || got != tc.want {
			t.Errorf("SchemaValue(%#v) = %q, %v; want %q", tc.value, got, err, tc.want)
		}
	}
}

// An expression is compiled in place (CURRENT_TIMESTAMP, a function call),
// a fmt.Stringer is quoted by its text, and a value with no literal form
// (or an expression that cannot compile) is an error rather than SQL
// built from Go's %v.
func TestSchemaValueExpressionsAndErrors(t *testing.T) {
	d := schemaValueDriver(t)
	got, err := database.SchemaValue(d, database.NewFunctionExpression("CURRENT_TIMESTAMP", nil, nil, ""))
	if err != nil || got != "CURRENT_TIMESTAMP()" {
		t.Errorf("function = %q, %v; want CURRENT_TIMESTAMP()", got, err)
	}
	got, err = database.SchemaValue(d, database.NewIdentifierExpression("created"))
	if err != nil || got != "created" {
		t.Errorf("identifier = %q, %v; want created", got, err)
	}
	if got, err := database.SchemaValue(d, textOnly{"o'k"}); err != nil || got != "'o''k'" {
		t.Errorf("stringer = %q, %v; want 'o''k'", got, err)
	}
	for _, value := range []any{map[string]any{"a": 1}, []int{1}, struct{}{}} {
		if got, err := database.SchemaValue(d, value); !errors.Is(err, database.ErrTypeConversion) {
			t.Errorf("SchemaValue(%#v) = %q, %v; want ErrTypeConversion", value, got, err)
		}
	}
	bad := database.NewQueryExpression([]any{42}, nil, "")
	if got, err := database.SchemaValue(d, bad); err == nil {
		t.Errorf("an expression that does not compile = %q, nil; want its error", got)
	}
}

// Ports: Database/Driver/MysqlTest::testSchema
//
// Schema names the schema the connection works in, which schema
// reflection and migrations scope their catalogue queries to: MySQL's
// database, PostgreSQL's search_path schema. Each is checked against what
// the server itself reports.
func TestDriverSchema(t *testing.T) {
	ctx := context.Background()
	testdb.Run(t, func(t *testing.T, kind, dsn string) {
		c, err := database.Open("test", dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Close() })
		got := c.Driver().Schema()
		var query string
		switch kind {
		case "sqlite":
			if got != "" {
				t.Errorf("SQLite Schema() = %q, want the unset schema setting", got)
			}
			return
		case "mysql":
			if got != c.Driver().Config().Database || !strings.HasPrefix(got, "gocake_") {
				t.Errorf("MySQL Schema() = %q, want the database %q", got, c.Driver().Config().Database)
			}
			query = "SELECT DATABASE()"
		case "postgres":
			if got != "public" {
				t.Errorf("PostgreSQL Schema() = %q, want public", got)
			}
			query = "SELECT current_schema()"
		}
		rows, err := c.Query(ctx, query)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = rows.Close() }()
		var server string
		for rows.Next() {
			if err := rows.Scan(&server); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		if server != got {
			t.Errorf("%s: Schema() = %q, the server works in %q", kind, got, server)
		}
	})
}
