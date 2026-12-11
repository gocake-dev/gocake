package migrations_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testGetSqlType
//
// Each column type is declared under the name that carries its SQLite
// affinity, and a type SQLite cannot store fails before any SQL is
// written. The plugin's Literal row (a Literal type passes through) waits
// for Literal column types, which are not ported (specs/migrations.md).
func TestSqliteAdapterSQLType(t *testing.T) {
	a := memAdapter(t)
	cases := []struct {
		typ   string
		limit *int
		want  string
	}{
		{migrations.TypeBigInteger, nil, migrations.TypeBigInteger},
		{migrations.TypeBinary, nil, migrations.TypeBinary + "_blob"},
		{migrations.TypeBit, nil, ""},
		{migrations.TypeBlob, nil, migrations.TypeBlob},
		{migrations.TypeBoolean, nil, migrations.TypeBoolean + "_integer"},
		{migrations.TypeChar, nil, migrations.TypeChar},
		{migrations.TypeCIDR, nil, ""},
		{migrations.TypeDate, nil, migrations.TypeDate + "_text"},
		{migrations.TypeDatetime, nil, migrations.TypeDatetime + "_text"},
		{migrations.TypeDecimal, nil, migrations.TypeDecimal},
		{migrations.TypeDouble, nil, migrations.TypeDouble},
		{migrations.TypeEnum, nil, ""},
		{migrations.TypeFilestream, nil, ""},
		{migrations.TypeFloat, nil, migrations.TypeFloat},
		{migrations.TypeGeometry, nil, ""},
		{migrations.TypeInet, nil, ""},
		{migrations.TypeInteger, nil, migrations.TypeInteger},
		{migrations.TypeInterval, nil, ""},
		{migrations.TypeJSON, nil, migrations.TypeJSON + "_text"},
		{migrations.TypeJSONB, nil, migrations.TypeJSONB + "_text"},
		{migrations.TypeLinestring, nil, ""},
		{migrations.TypeMacaddr, nil, ""},
		{migrations.TypePoint, nil, ""},
		{migrations.TypePolygon, nil, ""},
		{migrations.TypeSet, nil, ""},
		{migrations.TypeSmallInteger, nil, migrations.TypeSmallInteger},
		{migrations.TypeString, nil, "varchar"},
		{migrations.TypeText, nil, migrations.TypeText},
		{migrations.TypeTime, nil, migrations.TypeTime + "_text"},
		{migrations.TypeTimestamp, nil, migrations.TypeTimestamp + "_text"},
		{migrations.TypeUUID, nil, migrations.TypeUUID + "_text"},
		{migrations.TypeVarbinary, nil, migrations.TypeVarbinary + "_blob"},
		{migrations.TypeString, new(5), "varchar"},
		{"notAType", nil, ""},
	}
	for _, c := range cases {
		got, err := a.SQLType(c.typ, c.limit)
		if c.want == "" {
			if !errors.Is(err, migrations.ErrUnsupportedColumnType) {
				t.Errorf("SQLType(%s) error = %v, want ErrUnsupportedColumnType", c.typ, err)
			}
			continue
		}
		if err != nil {
			t.Errorf("SQLType(%s): %v", c.typ, err)
			continue
		}
		if got.Name != c.want || got.Limit != c.limit {
			t.Errorf("SQLType(%s, %v) = %+v, want %s with the same limit", c.typ, c.limit, got, c.want)
		}
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testGetPhinxType, Migrations/Db/Adapter/SqliteAdapterTest::testPhinxTypeLiteral, Migrations/Db/Adapter/SqliteAdapterTest::testPhinxTypeNotValidTypeRegex
//
// Reading a table back must recognise what any tool may have declared
// (MySQL names, affinity suffixes, tinyint(1) booleans, any case) and keep
// whatever it does not know as a Literal, so that it can be written back
// unchanged. The plugin's test compares with assertEquals, which takes the
// string "decimal" for Literal('decimal'); decimal is a supported type, so
// gocake reports it as one.
func TestSqliteAdapterPhinxType(t *testing.T) {
	a := memAdapter(t)
	num := func(n int) *int {
		if n < 0 {
			return nil
		}
		return &n
	}
	cases := []struct {
		sqlType string
		name    string
		literal bool
		limit   int
		scale   int
	}{
		{"varchar", migrations.TypeString, false, -1, -1},
		{"string", migrations.TypeString, false, -1, -1},
		{"string_text", migrations.TypeString, false, -1, -1},
		{"varchar(5)", migrations.TypeString, false, 5, -1},
		{"varchar(55,2)", migrations.TypeString, false, 55, 2},
		{"char", migrations.TypeChar, false, -1, -1},
		{"boolean", migrations.TypeBoolean, false, -1, -1},
		{"boolean_integer", migrations.TypeBoolean, false, -1, -1},
		{"int", migrations.TypeInteger, false, -1, -1},
		{"integer", migrations.TypeInteger, false, -1, -1},
		{"tinyint", migrations.TypeTinyInteger, false, -1, -1},
		{"tinyint(1)", migrations.TypeBoolean, false, -1, -1},
		{"tinyinteger", migrations.TypeTinyInteger, false, -1, -1},
		{"tinyinteger(1)", migrations.TypeBoolean, false, -1, -1},
		{"smallint", migrations.TypeSmallInteger, false, -1, -1},
		{"smallinteger", migrations.TypeSmallInteger, false, -1, -1},
		{"mediumint", migrations.TypeInteger, false, -1, -1},
		{"mediuminteger", migrations.TypeInteger, false, -1, -1},
		{"bigint", migrations.TypeBigInteger, false, -1, -1},
		{"biginteger", migrations.TypeBigInteger, false, -1, -1},
		{"text", migrations.TypeText, false, -1, -1},
		{"tinytext", migrations.TypeText, false, -1, -1},
		{"mediumtext", migrations.TypeText, false, -1, -1},
		{"longtext", migrations.TypeText, false, -1, -1},
		{"blob", migrations.TypeBlob, false, -1, -1},
		{"tinyblob", migrations.TypeBlob, false, -1, -1},
		{"mediumblob", migrations.TypeBlob, false, -1, -1},
		{"longblob", migrations.TypeBlob, false, -1, -1},
		{"float", migrations.TypeFloat, false, -1, -1},
		{"real", migrations.TypeFloat, false, -1, -1},
		{"double", migrations.TypeDouble, false, -1, -1},
		{"date", migrations.TypeDate, false, -1, -1},
		{"date_text", migrations.TypeDate, false, -1, -1},
		{"datetime", migrations.TypeDatetime, false, -1, -1},
		{"datetime_text", migrations.TypeDatetime, false, -1, -1},
		{"time", migrations.TypeTime, false, -1, -1},
		{"time_text", migrations.TypeTime, false, -1, -1},
		{"timestamp", migrations.TypeTimestamp, false, -1, -1},
		{"timestamp_text", migrations.TypeTimestamp, false, -1, -1},
		{"binary", migrations.TypeBinary, false, -1, -1},
		{"binary_blob", migrations.TypeBinary, false, -1, -1},
		{"varbinary", migrations.TypeVarbinary, false, -1, -1},
		{"varbinary_blob", migrations.TypeVarbinary, false, -1, -1},
		{"json", migrations.TypeJSON, false, -1, -1},
		{"json_text", migrations.TypeJSON, false, -1, -1},
		{"jsonb", migrations.TypeJSONB, false, -1, -1},
		{"jsonb_text", migrations.TypeJSONB, false, -1, -1},
		{"uuid", migrations.TypeUUID, false, -1, -1},
		{"uuid_text", migrations.TypeUUID, false, -1, -1},
		{"decimal", migrations.TypeDecimal, false, -1, -1},
		{"point", "point", true, -1, -1},
		{"polygon", "polygon", true, -1, -1},
		{"linestring", "linestring", true, -1, -1},
		{"geometry", "geometry", true, -1, -1},
		{"bit", "bit", true, -1, -1},
		{"enum", "enum", true, -1, -1},
		{"set", "set", true, -1, -1},
		{"cidr", "cidr", true, -1, -1},
		{"inet", "inet", true, -1, -1},
		{"macaddr", "macaddr", true, -1, -1},
		{"interval", "interval", true, -1, -1},
		{"filestream", "filestream", true, -1, -1},
		{"decimal_text", migrations.TypeDecimal, false, -1, -1},
		{"point_text", "point", true, -1, -1},
		{"polygon_text", "polygon", true, -1, -1},
		{"linestring_text", "linestring", true, -1, -1},
		{"geometry_text", "geometry", true, -1, -1},
		{"bit_text", "bit", true, -1, -1},
		{"enum_text", "enum", true, -1, -1},
		{"set_text", "set", true, -1, -1},
		{"cidr_text", "cidr", true, -1, -1},
		{"inet_text", "inet", true, -1, -1},
		{"macaddr_text", "macaddr", true, -1, -1},
		{"interval_text", "interval", true, -1, -1},
		{"filestream_text", "filestream", true, -1, -1},
		{"bit_text(2,12)", "bit", true, 2, 12},
		{"VARCHAR", migrations.TypeString, false, -1, -1},
		{"STRING", migrations.TypeString, false, -1, -1},
		{"STRING_TEXT", migrations.TypeString, false, -1, -1},
		{"VARCHAR(5)", migrations.TypeString, false, 5, -1},
		{"VARCHAR(55,2)", migrations.TypeString, false, 55, 2},
		{"CHAR", migrations.TypeChar, false, -1, -1},
		{"BOOLEAN", migrations.TypeBoolean, false, -1, -1},
		{"BOOLEAN_INTEGER", migrations.TypeBoolean, false, -1, -1},
		{"INT", migrations.TypeInteger, false, -1, -1},
		{"INTEGER", migrations.TypeInteger, false, -1, -1},
		{"TINYINT", migrations.TypeTinyInteger, false, -1, -1},
		{"TINYINT(1)", migrations.TypeBoolean, false, -1, -1},
		{"TINYINTEGER", migrations.TypeTinyInteger, false, -1, -1},
		{"TINYINTEGER(1)", migrations.TypeBoolean, false, -1, -1},
		{"SMALLINT", migrations.TypeSmallInteger, false, -1, -1},
		{"SMALLINTEGER", migrations.TypeSmallInteger, false, -1, -1},
		{"MEDIUMINT", migrations.TypeInteger, false, -1, -1},
		{"MEDIUMINTEGER", migrations.TypeInteger, false, -1, -1},
		{"BIGINT", migrations.TypeBigInteger, false, -1, -1},
		{"BIGINTEGER", migrations.TypeBigInteger, false, -1, -1},
		{"TEXT", migrations.TypeText, false, -1, -1},
		{"TINYTEXT", migrations.TypeText, false, -1, -1},
		{"MEDIUMTEXT", migrations.TypeText, false, -1, -1},
		{"LONGTEXT", migrations.TypeText, false, -1, -1},
		{"BLOB", migrations.TypeBlob, false, -1, -1},
		{"TINYBLOB", migrations.TypeBlob, false, -1, -1},
		{"MEDIUMBLOB", migrations.TypeBlob, false, -1, -1},
		{"LONGBLOB", migrations.TypeBlob, false, -1, -1},
		{"FLOAT", migrations.TypeFloat, false, -1, -1},
		{"REAL", migrations.TypeFloat, false, -1, -1},
		{"DOUBLE", migrations.TypeDouble, false, -1, -1},
		{"DATE", migrations.TypeDate, false, -1, -1},
		{"DATE_TEXT", migrations.TypeDate, false, -1, -1},
		{"DATETIME", migrations.TypeDatetime, false, -1, -1},
		{"DATETIME_TEXT", migrations.TypeDatetime, false, -1, -1},
		{"TIME", migrations.TypeTime, false, -1, -1},
		{"TIME_TEXT", migrations.TypeTime, false, -1, -1},
		{"TIMESTAMP", migrations.TypeTimestamp, false, -1, -1},
		{"TIMESTAMP_TEXT", migrations.TypeTimestamp, false, -1, -1},
		{"BINARY", migrations.TypeBinary, false, -1, -1},
		{"BINARY_BLOB", migrations.TypeBinary, false, -1, -1},
		{"VARBINARY", migrations.TypeVarbinary, false, -1, -1},
		{"VARBINARY_BLOB", migrations.TypeVarbinary, false, -1, -1},
		{"JSON", migrations.TypeJSON, false, -1, -1},
		{"JSON_TEXT", migrations.TypeJSON, false, -1, -1},
		{"JSONB", migrations.TypeJSONB, false, -1, -1},
		{"JSONB_TEXT", migrations.TypeJSONB, false, -1, -1},
		{"UUID", migrations.TypeUUID, false, -1, -1},
		{"UUID_TEXT", migrations.TypeUUID, false, -1, -1},
		{"DECIMAL", migrations.TypeDecimal, false, -1, -1},
		{"POINT", "point", true, -1, -1},
		{"POLYGON", "polygon", true, -1, -1},
		{"LINESTRING", "linestring", true, -1, -1},
		{"GEOMETRY", "geometry", true, -1, -1},
		{"BIT", "bit", true, -1, -1},
		{"ENUM", "enum", true, -1, -1},
		{"SET", "set", true, -1, -1},
		{"CIDR", "cidr", true, -1, -1},
		{"INET", "inet", true, -1, -1},
		{"MACADDR", "macaddr", true, -1, -1},
		{"INTERVAL", "interval", true, -1, -1},
		{"FILESTREAM", "filestream", true, -1, -1},
		{"DECIMAL_TEXT", migrations.TypeDecimal, false, -1, -1},
		{"POINT_TEXT", "point", true, -1, -1},
		{"POLYGON_TEXT", "polygon", true, -1, -1},
		{"LINESTRING_TEXT", "linestring", true, -1, -1},
		{"GEOMETRY_TEXT", "geometry", true, -1, -1},
		{"BIT_TEXT", "bit", true, -1, -1},
		{"ENUM_TEXT", "enum", true, -1, -1},
		{"SET_TEXT", "set", true, -1, -1},
		{"CIDR_TEXT", "cidr", true, -1, -1},
		{"INET_TEXT", "inet", true, -1, -1},
		{"MACADDR_TEXT", "macaddr", true, -1, -1},
		{"INTERVAL_TEXT", "interval", true, -1, -1},
		{"FILESTREAM_TEXT", "filestream", true, -1, -1},
		{"BIT_TEXT(2,12)", "bit", true, 2, 12},
		{"not a type", "not a type", true, -1, -1},
		{"NOT A TYPE", "NOT A TYPE", true, -1, -1},
		{"not a type(2)", "not a type(2)", true, -1, -1},
		{"NOT A TYPE(2)", "NOT A TYPE(2)", true, -1, -1},
		{"ack", "ack", true, -1, -1},
		{"ACK", "ACK", true, -1, -1},
		{"ack_text", "ack_text", true, -1, -1},
		{"ACK_TEXT", "ACK_TEXT", true, -1, -1},
		{"ack_text(2,12)", "ack_text", true, 2, 12},
		{"ACK_TEXT(12,2)", "ACK_TEXT", true, 12, 2},
		{"fake", "fake", true, -1, -1},
		{"?int?", "?int?", true, -1, -1},
	}
	for _, c := range cases {
		got := a.PhinxType(&c.sqlType)
		want := migrations.PhinxType{Name: c.name, Literal: c.literal, Limit: num(c.limit), Scale: num(c.scale)}
		if fmt.Sprint(got.Name, got.Literal, deref(got.Limit), deref(got.Scale)) != fmt.Sprint(want.Name, want.Literal, deref(want.Limit), deref(want.Scale)) {
			t.Errorf("PhinxType(%q) = %s, want %s", c.sqlType, showPhinxType(got), showPhinxType(want))
		}
	}
	if got := a.PhinxType(nil); got != (migrations.PhinxType{}) {
		t.Errorf("PhinxType(nil) = %s, want no type", showPhinxType(got))
	}
}

func deref(p *int) string {
	if p == nil {
		return "null"
	}
	return fmt.Sprint(*p)
}

func showPhinxType(p migrations.PhinxType) string {
	return fmt.Sprintf("{%q literal=%v limit=%s scale=%s}", p.Name, p.Literal, deref(p.Limit), deref(p.Scale))
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testIsValidColumnType
//
// Table.AddColumn refuses a type the adapter cannot store before any SQL
// runs. The plugin's Literal row waits for Literal column types.
func TestSqliteAdapterIsValidColumnType(t *testing.T) {
	a := memAdapter(t)
	valid := []string{
		migrations.TypeBigInteger, migrations.TypeBinary, migrations.TypeBlob, migrations.TypeBoolean,
		migrations.TypeChar, migrations.TypeDate, migrations.TypeDatetime, migrations.TypeDouble,
		migrations.TypeFloat, migrations.TypeInteger, migrations.TypeJSON, migrations.TypeJSONB,
		migrations.TypeSmallInteger, migrations.TypeString, migrations.TypeText, migrations.TypeTime,
		migrations.TypeUUID, migrations.TypeTimestamp, migrations.TypeVarbinary, migrations.TypeDecimal,
	}
	invalid := []string{
		migrations.TypeBit, migrations.TypeCIDR, migrations.TypeEnum, migrations.TypeFilestream,
		migrations.TypeGeometry, migrations.TypeInet, migrations.TypeInterval, migrations.TypeLinestring,
		migrations.TypeMacaddr, migrations.TypePoint, migrations.TypePolygon, migrations.TypeSet, "someType",
	}
	for _, typ := range valid {
		if !a.IsValidColumnType(migrations.NewColumn().SetType(typ)) {
			t.Errorf("IsValidColumnType(%s) = false, want true", typ)
		}
	}
	for _, typ := range invalid {
		if a.IsValidColumnType(migrations.NewColumn().SetType(typ)) {
			t.Errorf("IsValidColumnType(%s) = true, want false", typ)
		}
	}
}

// execAll runs the statements of a test's table definition one by one.
func execAll(t *testing.T, a migrations.Adapter, def string) {
	t.Helper()
	for _, stmt := range strings.Split(def, ";") {
		mustExec(t, a, stmt)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testHasTable
//
// A table is found in the temporary schema and in attached databases, with
// or without a schema name, case-insensitively, and a hostile name is only
// ever a name.
func TestSqliteAdapterHasTable(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name, create, ask string
		want              bool
	}{
		{"Ordinary table", "t", "t", true},
		{"Ordinary table with schema", "t", "main.t", true},
		{"Temporary table", "temp.t", "t", true},
		{"Temporary table with schema", "temp.t", "temp.t", true},
		{"Attached table", "etc.t", "t", true},
		{"Attached table with schema", "etc.t", "etc.t", true},
		{"Wrong schema 1", "t", "etc.t", false},
		{"Wrong schema 2", "t", "temp.t", false},
		{"Missing schema", "t", "not_attached.t", false},
		{"Malicious table", `"'"`, "'", true},
		{"Malicious missing table", "t", "'", false},
		{"Table name case 1", "t", "T", true},
		{"Table name case 2", "T", "t", true},
		{"Schema name case 1", "main.t", "MAIN.t", true},
		{"Schema name case 2", "MAIN.t", "main.t", true},
		{"Schema name case 3", "temp.t", "TEMP.t", true},
		{"Schema name case 4", "TEMP.t", "temp.t", true},
		{"Schema name case 5", "etc.t", "ETC.t", true},
		{"Schema name case 6", "ETC.t", "etc.t", true},
		{"PHP zero string 1", `"0"`, "0", true},
		{"PHP zero string 2", `"0"`, "0e2", false},
		{"PHP zero string 3", `"0e2"`, "0", false},
	}
	for _, c := range cases {
		a := memAdapter(t)
		mustExec(t, a, "ATTACH DATABASE ':memory:' as etc")
		mustExec(t, a, `ATTACH DATABASE ':memory:' as "main.db"`)
		mustExec(t, a, "DROP TABLE IF EXISTS "+c.create)
		ok, err := a.HasTable(ctx, c.ask)
		mustHave(t, false, ok, err, c.name+" before CREATE")
		mustExec(t, a, "CREATE TABLE "+c.create+" (a text)")
		ok, err = a.HasTable(ctx, c.ask)
		mustHave(t, c.want, ok, err, c.name)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testHasColumn
//
// Column names compare case-insensitively whatever the quoting of the
// CREATE statement, a temporary table shadows the main one, and numeric
// strings are names, not numbers.
func TestSqliteAdapterHasColumn(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		def, column string
		want        bool
	}{
		{"create table t(a text)", "a", true},
		{"create table t(A text)", "a", true},
		{`create table t("a" text)`, "a", true},
		{"create table t([a] text)", "a", true},
		{"create table t('a' text)", "a", true},
		{`create table t("A" text)`, "a", true},
		{"create table t(a text)", "A", true},
		{"create table t(b text)", "a", false},
		{"create table t(b text, a text)", "a", true},
		{`create table t("0" text)`, "0", true},
		{`create table t("0" text)`, "0e0", false},
		{`create table t("0e0" text)`, "0", false},
		{"create table t(b text); create temp table t(a text)", "a", true},
		{"create table not_t(a text)", "a", false},
	}
	for _, c := range cases {
		a := memAdapter(t)
		execAll(t, a, c.def)
		ok, err := a.HasColumn(ctx, "t", c.column)
		mustHave(t, c.want, ok, err, c.def+" / "+c.column)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testHasIndex
//
// An index matches the asked columns in order, case-insensitively; unique
// and primary key constraints count as indexes, and a temporary table
// shadows the main one.
func TestSqliteAdapterHasIndex(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		def     string
		columns []string
		want    bool
	}{
		{"create table t(a text)", []string{"a"}, false},
		{"create table t(a text); create index test on t(a)", []string{"a"}, true},
		{"create table t(a text unique)", []string{"a"}, true},
		{"create table t(a text primary key)", []string{"a"}, true},
		{"create table t(a text unique, b text unique)", []string{"a", "b"}, false},
		{"create table t(a text, b text, unique(a,b))", []string{"a", "b"}, true},
		{"create table t(a text, b text); create index test on t(a,b)", []string{"a", "b"}, true},
		{"create table t(a text, b text); create index test on t(a,b)", []string{"b", "a"}, false},
		{"create table t(a text, b text); create index test on t(a,b)", []string{"a"}, false},
		{"create table t(a text, b text); create index test on t(a)", []string{"a", "b"}, false},
		{"create table t(a text, b text); create index test on t(a,b)", []string{"A", "B"}, true},
		{`create table t("A" text, "B" text); create index test on t("A","B")`, []string{"a", "b"}, true},
		{"create table not_t(a text, b text, unique(a,b))", []string{"A", "B"}, false},
		{"create table t(a text, b text); create index test on t(a)", []string{"a", "a"}, false},
		{"create table t(a text unique); create temp table t(a text)", []string{"a"}, false},
	}
	for _, c := range cases {
		a := memAdapter(t)
		execAll(t, a, c.def)
		ok, err := a.HasIndex(ctx, "t", c.columns...)
		mustHave(t, c.want, ok, err, c.def+" / "+strings.Join(c.columns, ","))
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testHasIndexByName
//
// Index names compare case-insensitively, SQLite's automatic indexes of
// unique and primary key constraints count, and a temporary table shadows
// the main one.
func TestSqliteAdapterHasIndexByName(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		def, index string
		want       bool
	}{
		{"create table t(a text)", "test", false},
		{"create table t(a text); create index test on t(a)", "test", true},
		{"create table t(a text); create index test on t(a)", "TEST", true},
		{`create table t(a text); create index "TEST" on t(a)`, "test", true},
		{"create table t(a text unique)", "sqlite_autoindex_t_1", true},
		{"create table t(a text primary key)", "sqlite_autoindex_t_1", true},
		{"create table not_t(a text); create index test on not_t(a)", "test", false},
		{"create table t(a text unique); create temp table t(a text)", "sqlite_autoindex_t_1", false},
	}
	for _, c := range cases {
		a := memAdapter(t)
		execAll(t, a, c.def)
		ok, err := a.HasIndexByName(ctx, "t", c.index)
		mustHave(t, c.want, ok, err, c.def+" / "+c.index)
	}
}
