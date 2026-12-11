package migrations_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testGetSqlType, Migrations/Db/Adapter/MysqlAdapterTest::testGetSqlTypeIntegerConversion, Migrations/Db/Adapter/MysqlAdapterTest::testGetPhinxTypeFromSQLDefinition
func TestMysqlSQLAndPhinxTypes(t *testing.T) {
	a := mysqlAdapter(t)
	lim := func(v int) *int { return &v }

	sqlCases := []struct {
		typ       string
		limit     *int
		wantName  string
		wantLimit *int
	}{
		{migrations.TypeString, nil, "varchar", lim(255)},
		{migrations.TypeString, lim(100), "varchar", lim(100)},
		{migrations.TypeChar, nil, "char", lim(255)},
		{migrations.TypeText, nil, "text", nil},
		{migrations.TypeText, lim(migrations.MysqlTextTiny), "tinytext", nil},
		{migrations.TypeText, lim(migrations.MysqlTextMedium), "mediumtext", nil},
		{migrations.TypeText, lim(migrations.MysqlTextLong), "longtext", nil},
		{migrations.TypeBinary, nil, "binary", lim(255)},
		{migrations.TypeBinary, lim(512), "blob", nil},
		{migrations.TypeVarbinary, nil, "varbinary", lim(255)},
		{migrations.TypeVarbinary, lim(100000), "mediumblob", nil},
		{migrations.TypeBinaryUUID, nil, "binary", lim(16)},
		{migrations.TypeBlob, nil, "blob", nil},
		{migrations.TypeTinyBlob, nil, "tinyblob", nil},
		{migrations.TypeMediumBlob, nil, "mediumblob", nil},
		{migrations.TypeLongBlob, nil, "longblob", nil},
		{migrations.TypeBit, nil, "bit", lim(64)},
		{migrations.TypeBoolean, nil, "tinyint", lim(1)},
		{migrations.TypeUUID, nil, "char", lim(36)},
		{migrations.TypeYear, nil, "year", lim(4)},
		{migrations.TypeFloat, nil, "float", nil},
		{migrations.TypeDouble, nil, "double", nil},
		{migrations.TypeDecimal, nil, "decimal", nil},
		{migrations.TypeDatetime, lim(6), "datetime", lim(6)},
		{migrations.TypeTimestamp, lim(3), "timestamp", lim(3)},
		// Integer conversions
		{migrations.TypeInteger, nil, "int", lim(11)},
		{migrations.TypeInteger, lim(migrations.MysqlIntTiny), "tinyint", lim(4)},
		{migrations.TypeInteger, lim(migrations.MysqlIntSmall), "smallint", lim(6)},
		{migrations.TypeInteger, lim(migrations.MysqlIntMedium), "mediumint", lim(8)},
		{migrations.TypeInteger, lim(migrations.MysqlIntBig), "bigint", lim(20)},
		{migrations.TypeBigInteger, nil, "bigint", lim(20)},
		{migrations.TypeMediumInteger, nil, "mediumint", lim(8)},
		{migrations.TypeSmallInteger, nil, "smallint", lim(6)},
		{migrations.TypeTinyInteger, nil, "tinyint", lim(4)},
	}
	for _, tc := range sqlCases {
		got, err := a.SQLType(tc.typ, tc.limit)
		if err != nil {
			t.Fatalf("SQLType(%q, %v): %v", tc.typ, tc.limit, err)
		}
		if got.Name != tc.wantName {
			t.Errorf("SQLType(%q, %v).Name = %q, want %q", tc.typ, tc.limit, got.Name, tc.wantName)
		}
		if (got.Limit == nil) != (tc.wantLimit == nil) || (got.Limit != nil && *got.Limit != *tc.wantLimit) {
			t.Errorf("SQLType(%q, %v).Limit = %v, want %v", tc.typ, tc.limit, got.Limit, tc.wantLimit)
		}
	}
	if _, err := a.SQLType("unknown_type", nil); !errors.Is(err, migrations.ErrUnsupportedColumnType) {
		t.Fatalf("SQLType(unknown_type) = %v, want ErrUnsupportedColumnType", err)
	}

	phinxCases := []struct {
		def      string
		wantName string
		literal  bool
		values   []string
	}{
		{"varchar(255)", migrations.TypeString, false, nil},
		{"char(36)", migrations.TypeUUID, false, nil},
		{"tinyint(1)", migrations.TypeBoolean, false, nil},
		{"tinyint(4)", migrations.TypeTinyInteger, false, nil},
		{"smallint(6)", migrations.TypeSmallInteger, false, nil},
		{"mediumint(8)", migrations.TypeMediumInteger, false, nil},
		{"int(11)", migrations.TypeInteger, false, nil},
		{"bigint(20)", migrations.TypeBigInteger, false, nil},
		{"binary(16)", migrations.TypeBinaryUUID, false, nil},
		{"tinyblob", migrations.TypeTinyBlob, false, nil},
		{"blob", migrations.TypeBlob, false, nil},
		{"mediumblob", migrations.TypeMediumBlob, false, nil},
		{"longblob", migrations.TypeLongBlob, false, nil},
		{"tinytext", migrations.TypeText, false, nil},
		{"mediumtext", migrations.TypeText, false, nil},
		{"longtext", migrations.TypeText, false, nil},
		{"enum('a','b''c','d\\ne')", migrations.TypeEnum, false, []string{"a", "b'c", "d\ne"}},
		{"set('x','y')", migrations.TypeSet, false, []string{"x", "y"}},
		{"customtype", "customtype", true, nil},
	}
	for _, tc := range phinxCases {
		got, err := a.PhinxType(tc.def)
		if err != nil {
			t.Fatalf("PhinxType(%q): %v", tc.def, err)
		}
		if got.Name != tc.wantName || got.Literal != tc.literal {
			t.Errorf("PhinxType(%q) = {%q, lit=%v}, want {%q, lit=%v}", tc.def, got.Name, got.Literal, tc.wantName, tc.literal)
		}
		if tc.values != nil {
			if len(got.Values) != len(tc.values) {
				t.Errorf("PhinxType(%q).Values = %q, want %q", tc.def, got.Values, tc.values)
			} else {
				for i := range tc.values {
					if got.Values[i] != tc.values[i] {
						t.Errorf("PhinxType(%q).Values[%d] = %q, want %q", tc.def, i, got.Values[i], tc.values[i])
					}
				}
			}
		}
	}
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testGetPhinxType, Migrations/Db/Adapter/PostgresAdapterTest::testInvalidSqlType
func TestPostgresSQLAndPhinxTypes(t *testing.T) {
	a := postgresAdapter(t)
	phinxCases := map[string]string{
		"character varying":           migrations.TypeString,
		"varchar":                     migrations.TypeString,
		"character":                   migrations.TypeChar,
		"char":                        migrations.TypeChar,
		"text":                        migrations.TypeText,
		"json":                        migrations.TypeJSON,
		"jsonb":                       migrations.TypeJSONB,
		"smallint":                    migrations.TypeSmallInteger,
		"int4":                        migrations.TypeInteger,
		"integer":                     migrations.TypeInteger,
		"numeric":                     migrations.TypeDecimal,
		"bigint":                      migrations.TypeBigInteger,
		"real":                        migrations.TypeFloat,
		"double precision":            migrations.TypeDouble,
		"bytea":                       migrations.TypeBinary,
		"interval":                    migrations.TypeInterval,
		"timetz":                      migrations.TypeTime,
		"date":                        migrations.TypeDate,
		"timestamp without time zone": migrations.TypeDatetime,
		"timestamptz":                 migrations.TypeDatetime,
		"bool":                        migrations.TypeBoolean,
		"uuid":                        migrations.TypeUUID,
		"cidr":                        migrations.TypeCIDR,
		"inet":                        migrations.TypeInet,
		"macaddr":                     migrations.TypeMacaddr,
	}
	for sqlType, want := range phinxCases {
		got, err := a.PhinxType(sqlType)
		if err != nil || got != want {
			t.Errorf("PhinxType(%q) = (%q, %v), want %q", sqlType, got, err, want)
		}
	}
	if _, err := a.PhinxType("unknown_pg_type"); !errors.Is(err, migrations.ErrUnsupportedColumnType) {
		t.Fatalf("PhinxType(unknown_pg_type) = %v, want ErrUnsupportedColumnType", err)
	}
	if _, err := a.SQLType("idontexist", nil); !errors.Is(err, migrations.ErrUnsupportedColumnType) {
		t.Fatalf("SQLType(idontexist) = %v, want ErrUnsupportedColumnType", err)
	}
	if spec, err := a.SQLType("integer[]", nil); err != nil || spec.Name != "integer[]" {
		t.Fatalf("SQLType(integer[]) = (%+v, %v)", spec, err)
	}
}

// Ports: Migrations/Db/Adapter/AbstractAdapterTest::testCurrentTimestampDefaultValueQuoting, Migrations/Db/Adapter/AbstractAdapterTest::testGetDefaultValueDefinition
func TestAbstractAdapterDefaultValueDefinition(t *testing.T) {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	castBool := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}

	cases := []struct {
		def     any
		colType string
		want    string
	}{
		{nil, migrations.TypeString, ""},
		{"hello", migrations.TypeString, " DEFAULT 'hello'"},
		{123, migrations.TypeInteger, " DEFAULT 123"},
		{true, migrations.TypeBoolean, " DEFAULT 1"},
		{false, migrations.TypeBoolean, " DEFAULT 0"},
		{1, migrations.TypeBoolean, " DEFAULT 1"},
		{0, migrations.TypeBoolean, " DEFAULT 0"},
		{migrations.Literal("NOW()"), migrations.TypeDatetime, " DEFAULT NOW()"},
		{"CURRENT_TIMESTAMP", migrations.TypeTimestamp, " DEFAULT CURRENT_TIMESTAMP"},
		{"CURRENT_TIMESTAMP", migrations.TypeDatetime, " DEFAULT CURRENT_TIMESTAMP"},
		{"CURRENT_TIMESTAMP", migrations.TypeDate, " DEFAULT CURRENT_TIMESTAMP"},
		{"CURRENT_TIMESTAMP", migrations.TypeTime, " DEFAULT CURRENT_TIMESTAMP"},
		{"CURRENT_TIMESTAMP", migrations.TypeString, " DEFAULT 'CURRENT_TIMESTAMP'"},
		{"current_timestamp", migrations.TypeString, " DEFAULT 'current_timestamp'"},
	}
	for _, tc := range cases {
		got := migrations.DefaultValueDefinition(tc.def, tc.colType, quote, castBool)
		if got != tc.want {
			t.Errorf("DefaultValueDefinition(%#v, %q) = %q, want %q", tc.def, tc.colType, got, tc.want)
		}
	}
}
