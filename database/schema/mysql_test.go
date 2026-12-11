package schema

import (
	"context"
	"database/sql"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// mysqlDialect returns the dialect of a fresh database on the MySQL server.
func mysqlDialect(t *testing.T) (*MysqlDialect, *database.Connection) {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "mysql"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	d, err := NewMysqlDialect(conn)
	if err != nil {
		t.Fatal(err)
	}
	return d, conn
}

// offlineMysqlDialect returns a MySQL dialect whose connection is never
// opened, for what does not read the database.
func offlineMysqlDialect(t *testing.T) *MysqlDialect {
	t.Helper()
	conn, err := database.Open("offline", "mysql://user:pass@localhost/offline")
	if err != nil {
		t.Fatal(err)
	}
	d, err := NewMysqlDialect(conn)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// isMariaDB reports whether the server is MariaDB, whose reflection differs
// from MySQL's in places CakePHP's tests allow for.
func isMariaDB(t *testing.T, conn *database.Connection) bool {
	t.Helper()
	version, err := conn.ServerVersion(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	m, ok := conn.Driver().(*database.Mysql)
	return ok && m.IsMariadb(version)
}

// createMysqlTables creates the tables MysqlSchemaDialectTest describes.
func createMysqlTables(t *testing.T, conn *database.Connection) {
	t.Helper()
	for _, stmt := range []string{`CREATE TABLE schema_authors (
id INT PRIMARY KEY AUTO_INCREMENT,
name VARCHAR(50),
bio TEXT,
created DATETIME
) ENGINE=InnoDB`, "CREATE TABLE schema_articles (\n" +
		"id BIGINT PRIMARY KEY AUTO_INCREMENT,\n" +
		"title VARCHAR(20) COMMENT 'A title',\n" +
		"body TEXT,\n" +
		"author_id INT NOT NULL,\n" +
		"unique_id INT NOT NULL,\n" +
		"published BOOLEAN DEFAULT 0,\n" +
		"allow_comments TINYINT(1) DEFAULT 0,\n" +
		"location POINT,\n" +
		"year_type YEAR,\n" +
		"config JSON,\n" +
		"created DATETIME,\n" +
		"created_with_precision DATETIME(3) DEFAULT CURRENT_TIMESTAMP(3),\n" +
		"updated DATETIME DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,\n" +
		"KEY `author_idx` (`author_id`),\n" +
		"CONSTRAINT `length_idx` UNIQUE KEY(`title`(4)),\n" +
		"FOREIGN KEY `author_idx` (`author_id`) REFERENCES `schema_authors`(`id`) ON UPDATE CASCADE ON DELETE RESTRICT,\n" +
		"UNIQUE INDEX `unique_id_idx` (`unique_id`)\n" +
		") ENGINE=InnoDB COLLATE=utf8_general_ci",
		`CREATE OR REPLACE VIEW schema_articles_v AS SELECT 1`,
		`CREATE TABLE schema_json (
id INT PRIMARY KEY AUTO_INCREMENT,
data JSON NOT NULL
)`,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
}

// The ORM reads a MySQL table's columns through this conversion; a wrong
// type turns a boolean into a number or a decimal into a float.
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testConvertColumn
func TestMysqlConvertColumn(t *testing.T) {
	d := offlineMysqlDialect(t)
	tests := []struct {
		declared string
		want     Column
	}{
		{"DATETIME", Column{Type: TypeDatetime}},
		{"DATETIME(0)", Column{Type: TypeDatetime, Precision: new(0)}},
		{"DATETIME(6)", Column{Type: TypeDatetimeFractional, Precision: new(6)}},
		{"DATE", Column{Type: TypeDate}},
		{"TIME", Column{Type: TypeTime}},
		{"YEAR", Column{Type: TypeYear}},
		{"TIMESTAMP", Column{Type: TypeTimestamp}},
		{"TIMESTAMP(0)", Column{Type: TypeTimestamp, Precision: new(0)}},
		{"TIMESTAMP(6)", Column{Type: TypeTimestampFractional, Precision: new(6)}},
		{"TINYINT(1)", Column{Type: TypeBoolean}},
		{"TINYINT(1) UNSIGNED", Column{Type: TypeBoolean}},
		{"TINYINT(3)", Column{Type: TypeTinyInteger}},
		{"TINYINT(3) UNSIGNED", Column{Type: TypeTinyInteger, Unsigned: true}},
		{"SMALLINT(4)", Column{Type: TypeSmallInteger}},
		{"SMALLINT(4) UNSIGNED", Column{Type: TypeSmallInteger, Unsigned: true}},
		{"INTEGER(11)", Column{Type: TypeInteger}},
		{"MEDIUMINT(11)", Column{Type: TypeInteger}},
		{"INTEGER(11) UNSIGNED", Column{Type: TypeInteger, Unsigned: true}},
		{"BIGINT", Column{Type: TypeBigInteger}},
		{"BIGINT UNSIGNED", Column{Type: TypeBigInteger, Unsigned: true}},
		{"VARCHAR(255)", Column{Type: TypeString, Length: new(255)}},
		{"CHAR(25)", Column{Type: TypeChar, Length: new(25)}},
		{"CHAR(36)", Column{Type: TypeUUID}},
		{"UUID", Column{Type: TypeNativeUUID}},
		{"BINARY(16)", Column{Type: TypeBinaryUUID}},
		{"BINARY(1)", Column{Type: TypeBinary, Length: new(1), Fixed: true}},
		{"BINARY(20)", Column{Type: TypeBinary, Length: new(20), Fixed: true}},
		{"VARBINARY(20)", Column{Type: TypeBinary, Length: new(20)}},
		{"TEXT", Column{Type: TypeText}},
		{"TINYTEXT", Column{Type: TypeText, Length: new(LengthTiny)}},
		{"MEDIUMTEXT", Column{Type: TypeText, Length: new(LengthMedium)}},
		{"LONGTEXT", Column{Type: TypeText, Length: new(LengthLong)}},
		{"TINYBLOB", Column{Type: TypeBinary, Length: new(LengthTiny)}},
		{"BLOB", Column{Type: TypeBinary}},
		{"MEDIUMBLOB", Column{Type: TypeBinary, Length: new(LengthMedium)}},
		{"LONGBLOB", Column{Type: TypeBinary, Length: new(LengthLong)}},
		{"FLOAT", Column{Type: TypeFloat}},
		{"FLOAT(24)", Column{Type: TypeFloat, Length: new(24), Precision: new(0)}},
		{"DOUBLE", Column{Type: TypeFloat}},
		{"DOUBLE UNSIGNED", Column{Type: TypeFloat, Unsigned: true}},
		{"DECIMAL(11,2) UNSIGNED", Column{Type: TypeDecimal, Length: new(11), Precision: new(2), Unsigned: true}},
		{"DECIMAL(11,2)", Column{Type: TypeDecimal, Length: new(11), Precision: new(2)}},
		{"DECIMAL(5,2)", Column{Type: TypeDecimal, Length: new(5), Precision: new(2)}},
		{"FLOAT(11,2)", Column{Type: TypeFloat, Length: new(11), Precision: new(2)}},
		{"FLOAT(11,2) UNSIGNED", Column{Type: TypeFloat, Length: new(11), Precision: new(2), Unsigned: true}},
		{"DOUBLE(10,4)", Column{Type: TypeFloat, Length: new(10), Precision: new(4)}},
		{"DOUBLE(10,4) UNSIGNED", Column{Type: TypeFloat, Length: new(10), Precision: new(4), Unsigned: true}},
		{"JSON", Column{Type: TypeJSON}},
		{"GEOMETRY", Column{Type: TypeGeometry}},
		{"POINT", Column{Type: TypePoint}},
		{"LINESTRING", Column{Type: TypeLinestring}},
		{"POLYGON", Column{Type: TypePolygon}},
		{"BIT(1)", Column{Type: TypeBit, Length: new(1)}},
		{"BIT(8)", Column{Type: TypeBit, Length: new(8)}},
		{"BIT(64)", Column{Type: TypeBit, Length: new(64)}},
	}
	for _, tt := range tests {
		got, err := d.convertColumn(tt.declared)
		if err != nil {
			t.Fatalf("%s: %v", tt.declared, err)
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %+v, want %+v", tt.declared, got, tt.want)
		}
	}
	if _, err := d.convertColumn("(11)"); err == nil {
		t.Error("a type without a name should not parse")
	}
}

// MySQL reports a blob, text or JSON default with its character set; the
// value the migration wrote must come back.
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testConvertColumnBlobDefault
func TestMysqlDefaultWithCharset(t *testing.T) {
	got := parseMysqlDefault(TypeBinary, sql.NullString{String: `_utf8mb4\'abc\'`, Valid: true})
	if got != "abc" {
		t.Errorf("got %v, want abc", got)
	}
	got = parseMysqlDefault(TypeText, sql.NullString{String: `concat(_utf8mb4\'a\')`, Valid: true})
	if got != "concat('a')" {
		t.Errorf("got %v, want concat('a')", got)
	}
	if got := parseMysqlDefault(TypeString, sql.NullString{}); got != nil {
		t.Errorf("no default: got %v", got)
	}
}

// Listing tables is how the migrations adapter finds its phinxlog table and
// bake finds what to generate; views are listed only where asked for.
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testListTables
func TestMysqlListTables(t *testing.T) {
	d, conn := mysqlDialect(t)
	createMysqlTables(t, conn)
	ctx := context.Background()
	tables, err := d.ListTables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"schema_articles", "schema_articles_v", "schema_authors"} {
		if !slices.Contains(tables, want) {
			t.Errorf("ListTables() = %v, missing %s", tables, want)
		}
	}
	noViews, err := d.ListTablesWithoutViews(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(noViews, "schema_articles_v") || !slices.Contains(noViews, "schema_articles") {
		t.Errorf("ListTablesWithoutViews() = %v", noViews)
	}
	if ok, err := d.HasTable(ctx, "schema_authors"); err != nil || !ok {
		t.Errorf("HasTable(schema_authors) = %v, %v", ok, err)
	}
	if ok, err := d.HasTable(ctx, "missing"); err != nil || ok {
		t.Errorf("HasTable(missing) = %v, %v", ok, err)
	}
}

// The ORM's entities and the forms read their fields from this description.
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeTable
func TestMysqlDescribeColumns(t *testing.T) {
	d, conn := mysqlDialect(t)
	createMysqlTables(t, conn)
	mariadb := isMariaDB(t, conn)
	columns, err := d.DescribeColumns(context.Background(), "schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	collate := "utf8mb3_general_ci"
	want := []Column{
		{Name: "id", Type: TypeBigInteger, Null: new(false), AutoIncrement: true},
		{Name: "title", Type: TypeString, Length: new(20), Null: new(true), Comment: "A title", Collate: collate},
		{Name: "body", Type: TypeText, Null: new(true), Collate: collate},
		{Name: "author_id", Type: TypeInteger, Null: new(false)},
		{Name: "unique_id", Type: TypeInteger, Null: new(false)},
		{Name: "published", Type: TypeBoolean, Null: new(true), Default: "0"},
		{Name: "allow_comments", Type: TypeBoolean, Null: new(true), Default: "0"},
		{Name: "location", Type: TypePoint, Null: new(true)},
		{Name: "year_type", Type: TypeYear, Null: new(true)},
		{Name: "config", Type: TypeJSON, Null: new(true)},
		{Name: "created", Type: TypeDatetime, Null: new(true)},
		{Name: "created_with_precision", Type: TypeDatetimeFractional, Precision: new(3), Null: new(true), Default: "CURRENT_TIMESTAMP(3)"},
		{Name: "updated", Type: TypeDatetime, Null: new(true), Default: "CURRENT_TIMESTAMP", OnUpdate: "CURRENT_TIMESTAMP"},
	}
	if mariadb {
		// MariaDB reports current_timestamp(3) as written, and keeps JSON as
		// LONGTEXT in a binary collation.
		want[11].Default = "current_timestamp(3)"
		want[9] = Column{Name: "config", Type: TypeText, Length: new(LengthLong), Null: new(true), Collate: "utf8mb4_bin"}
	}
	if len(columns) != len(want) {
		t.Fatalf("got %d columns, want %d: %+v", len(columns), len(want), columns)
	}
	for i := range want {
		if !reflect.DeepEqual(columns[i], want[i]) {
			t.Errorf("column %s:\n got %+v\nwant %+v", want[i].Name, columns[i], want[i])
		}
	}
	if _, err := d.DescribeColumns(context.Background(), "missing"); err == nil {
		t.Error("describing a missing table should fail")
	}
}

// Indexes, unique keys with prefix lengths and foreign keys are what
// migrations compare against and bake turns into rules and associations; a
// table prefixed with its database must read the same.
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeTableIndexes, Database/Schema/MysqlSchemaDialectTest::testDescribeTableDatabasePrefix
func TestMysqlDescribeIndexesAndForeignKeys(t *testing.T) {
	d, conn := mysqlDialect(t)
	createMysqlTables(t, conn)
	ctx := context.Background()
	indexes, err := d.DescribeIndexes(ctx, "schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Index{
		"primary":       {Name: "primary", Type: ConstraintPrimary, Columns: []string{"id"}, Length: map[string]int{}},
		"length_idx":    {Name: "length_idx", Type: ConstraintUnique, Columns: []string{"title"}, Length: map[string]int{"title": 4}},
		"unique_id_idx": {Name: "unique_id_idx", Type: ConstraintUnique, Columns: []string{"unique_id"}, Length: map[string]int{}},
		"author_idx":    {Name: "author_idx", Type: IndexIndex, Columns: []string{"author_id"}, Length: map[string]int{}},
	}
	if len(indexes) != len(want) {
		t.Fatalf("got %+v", indexes)
	}
	for _, ix := range indexes {
		if !reflect.DeepEqual(ix, want[ix.Name]) {
			t.Errorf("index %s: got %+v, want %+v", ix.Name, ix, want[ix.Name])
		}
	}
	database := conn.Driver().Config().Database
	prefixed, err := d.DescribeIndexes(ctx, database+".schema_articles")
	if err != nil || !reflect.DeepEqual(prefixed, indexes) {
		t.Errorf("prefixed indexes = %+v, %v", prefixed, err)
	}

	keys, err := d.DescribeForeignKeys(ctx, "schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	name := "schema_articles_ibfk_1"
	if isMariaDB(t, conn) {
		name = "author_idx"
	}
	wantKeys := []ForeignKey{{
		Name: name, Columns: []string{"author_id"}, ReferencedTable: "schema_authors",
		ReferencedColumns: []string{"id"}, Update: ActionCascade, Delete: ActionRestrict,
	}}
	if !reflect.DeepEqual(keys, wantKeys) {
		t.Errorf("foreign keys = %+v, want %+v", keys, wantKeys)
	}
	prefixedKeys, err := d.DescribeForeignKeys(ctx, database+".schema_articles")
	if err != nil || !reflect.DeepEqual(prefixedKeys, keys) {
		t.Errorf("prefixed foreign keys = %+v, %v", prefixedKeys, err)
	}
}

// An auto-increment column need not be the primary key.
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeNonPrimaryAutoIncrement
func TestMysqlDescribeNonPrimaryAutoIncrement(t *testing.T) {
	d, conn := mysqlDialect(t)
	_, err := conn.Execute(context.Background(), "CREATE TABLE `odd_primary_key` (\n"+
		"`id` BIGINT UNSIGNED NOT NULL,\n"+
		"`other_field` INTEGER NOT NULL AUTO_INCREMENT,\n"+
		"PRIMARY KEY (`id`),\n"+
		"UNIQUE KEY `other_field` (`other_field`))")
	if err != nil {
		t.Fatal(err)
	}
	columns, err := d.DescribeColumns(context.Background(), "odd_primary_key")
	if err != nil {
		t.Fatal(err)
	}
	if columns[0].AutoIncrement || !columns[1].AutoIncrement || !columns[0].Unsigned {
		t.Errorf("got %+v", columns)
	}
}

// DECIMAL(5,2) must come back as (5,2), not the server's default size: the
// paginator and forms format prices from it.
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeDecimalPrecisionReflection
func TestMysqlDescribeDecimalPrecision(t *testing.T) {
	d, conn := mysqlDialect(t)
	_, err := conn.Execute(context.Background(), `CREATE TABLE test_decimal_precision (
id INT PRIMARY KEY AUTO_INCREMENT,
amount_small DECIMAL(5,2) NOT NULL,
amount_medium DECIMAL(10,4) NOT NULL,
amount_large DECIMAL(15,6) NOT NULL
) ENGINE=InnoDB`)
	if err != nil {
		t.Fatal(err)
	}
	columns, err := d.DescribeColumns(context.Background(), "test_decimal_precision")
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range [][2]int{{5, 2}, {10, 4}, {15, 6}} {
		c := columns[i+1]
		if c.Type != TypeDecimal || *c.Length != want[0] || *c.Precision != want[1] {
			t.Errorf("%s: got %+v", c.Name, c)
		}
	}
}

// A JSON column on MySQL is native JSON; MariaDB keeps JSON as LONGTEXT, so
// it reads as text there (CakePHP skips the case on MariaDB).
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeJson
func TestMysqlDescribeJSON(t *testing.T) {
	d, conn := mysqlDialect(t)
	createMysqlTables(t, conn)
	columns, err := d.DescribeColumns(context.Background(), "schema_json")
	if err != nil {
		t.Fatal(err)
	}
	want := Column{Name: "data", Type: TypeJSON, Null: new(false)}
	if isMariaDB(t, conn) {
		want = Column{Name: "data", Type: TypeText, Length: new(LengthLong), Null: new(false), Collate: "utf8mb4_bin"}
	}
	if !reflect.DeepEqual(columns[1], want) {
		t.Errorf("got %+v, want %+v", columns[1], want)
	}
}

// Migrations declare their columns through this SQL; every type, default,
// collation and comment the plugin writes must be accepted by MySQL.
//
// Ports: Database/Schema/MysqlSchemaDialectTest::testColumnSql, Database/Schema/MysqlSchemaDialectTest::testColumnDefinitionSqlUnmappedTypeUnsigned
func TestMysqlColumnDefinitionSQL(t *testing.T) {
	d := offlineMysqlDialect(t)
	tests := []struct {
		c    Column
		want string
	}{
		{Column{Name: "title", Type: "foobar", Length: new(25), Null: new(true)}, "`title` FOOBAR(25)"},
		{Column{Name: "title", Type: TypeString, Length: new(25), Null: new(true)}, "`title` VARCHAR(25)"},
		{Column{Name: "title", Type: TypeString, Length: new(25), Null: new(false)}, "`title` VARCHAR(25) NOT NULL"},
		{Column{Name: "title", Type: TypeString, Length: new(25), Null: new(true), Default: "ignored"}, "`title` VARCHAR(25) DEFAULT 'ignored'"},
		{Column{Name: "title", Type: TypeString, Length: new(25), Null: new(true), Default: ""}, "`title` VARCHAR(25) DEFAULT ''"},
		{Column{Name: "role", Type: TypeString, Length: new(10), Null: new(false), Default: "admin"}, "`role` VARCHAR(10) NOT NULL DEFAULT 'admin'"},
		{Column{Name: "role", Type: TypeString, Length: new(10), Null: new(false), Default: Expression("'admin'")}, "`role` VARCHAR(10) NOT NULL DEFAULT 'admin'"},
		{Column{Name: "id", Type: TypeChar, Length: new(32), Fixed: true, Null: new(false)}, "`id` CHAR(32) NOT NULL"},
		{Column{Name: "title", Type: TypeString}, "`title` VARCHAR(255)"},
		{Column{Name: "id", Type: TypeUUID}, "`id` CHAR(36)"},
		{Column{Name: "id", Type: TypeUUID, Collate: "ascii_general_ci"}, "`id` CHAR(36) COLLATE ascii_general_ci"},
		{Column{Name: "id", Type: TypeNativeUUID}, "`id` UUID"},
		{Column{Name: "id", Type: TypeChar, Length: new(36)}, "`id` CHAR(36)"},
		{Column{Name: "id", Type: TypeBinaryUUID}, "`id` BINARY(16)"},
		{Column{Name: "title", Type: TypeString, Length: new(255), Null: new(false), Collate: "utf8_unicode_ci"}, "`title` VARCHAR(255) COLLATE utf8_unicode_ci NOT NULL"},
		{Column{Name: "body", Type: TypeText, Null: new(false)}, "`body` TEXT NOT NULL"},
		{Column{Name: "body", Type: TypeText, Null: new(false), Default: "abc"}, "`body` TEXT NOT NULL DEFAULT ('abc')"},
		{Column{Name: "body", Type: TypeText, Length: new(LengthTiny), Null: new(false)}, "`body` TINYTEXT NOT NULL"},
		{Column{Name: "body", Type: TypeText, Length: new(LengthMedium), Null: new(false)}, "`body` MEDIUMTEXT NOT NULL"},
		{Column{Name: "body", Type: TypeText, Length: new(LengthLong), Null: new(false)}, "`body` LONGTEXT NOT NULL"},
		{Column{Name: "body", Type: TypeText, Null: new(false), Collate: "utf8_unicode_ci"}, "`body` TEXT COLLATE utf8_unicode_ci NOT NULL"},
		{Column{Name: "config", Type: TypeJSON, Null: new(false)}, "`config` JSON NOT NULL"},
		{Column{Name: "config", Type: TypeJSON, Null: new(false), Default: `{"key":"val"}`}, "`config` JSON NOT NULL DEFAULT ('{\\\"key\\\":\\\"val\\\"}')"},
		{Column{Name: "config", Type: TypeJSON, Default: Expression(`'{"key":"v"}'`)}, "`config` JSON DEFAULT ('{\"key\":\"v\"}')"},
		{Column{Name: "body", Type: TypeBinary, Null: new(false)}, "`body` BLOB NOT NULL"},
		{Column{Name: "body", Type: TypeBinary, Null: new(false), Default: "abc"}, "`body` BLOB NOT NULL DEFAULT ('abc')"},
		{Column{Name: "body", Type: TypeBinary, Length: new(LengthTiny), Null: new(false)}, "`body` TINYBLOB NOT NULL"},
		{Column{Name: "body", Type: TypeBinary, Length: new(LengthMedium), Null: new(false)}, "`body` MEDIUMBLOB NOT NULL"},
		{Column{Name: "body", Type: TypeBinary, Length: new(LengthLong), Null: new(false)}, "`body` LONGBLOB NOT NULL"},
		{Column{Name: "bytes", Type: TypeBinary, Length: new(5)}, "`bytes` VARBINARY(5)"},
		{Column{Name: "bit", Type: TypeBinary, Length: new(1)}, "`bit` VARBINARY(1)"},
		{Column{Name: "hash", Type: TypeBinary, Length: new(20), Fixed: true}, "`hash` BINARY(20)"},
		{Column{Name: "post_id", Type: TypeTinyInteger}, "`post_id` TINYINT"},
		{Column{Name: "post_id", Type: TypeTinyInteger, Unsigned: true}, "`post_id` TINYINT UNSIGNED"},
		{Column{Name: "post_id", Type: TypeSmallInteger}, "`post_id` SMALLINT"},
		{Column{Name: "post_id", Type: TypeSmallInteger, Unsigned: true}, "`post_id` SMALLINT UNSIGNED"},
		{Column{Name: "post_id", Type: TypeInteger}, "`post_id` INTEGER"},
		{Column{Name: "post_id", Type: TypeInteger, Unsigned: true}, "`post_id` INTEGER UNSIGNED"},
		{Column{Name: "post_id", Type: TypeBigInteger}, "`post_id` BIGINT"},
		{Column{Name: "post_id", Type: TypeBigInteger, Unsigned: true}, "`post_id` BIGINT UNSIGNED"},
		{Column{Name: "post_id", Type: TypeInteger, AutoIncrement: true}, "`post_id` INTEGER AUTO_INCREMENT"},
		{Column{Name: "post_id", Type: TypeInteger, Null: new(false)}, "`post_id` INTEGER NOT NULL"},
		{Column{Name: "post_id", Type: TypeBigInteger, AutoIncrement: true}, "`post_id` BIGINT AUTO_INCREMENT"},
		{Column{Name: "value", Type: TypeDecimal}, "`value` DECIMAL"},
		{Column{Name: "value", Type: TypeDecimal, Length: new(11), Unsigned: true}, "`value` DECIMAL(11) UNSIGNED"},
		{Column{Name: "value", Type: TypeDecimal, Length: new(12), Precision: new(5)}, "`value` DECIMAL(12,5)"},
		{Column{Name: "value", Type: TypeFloat}, "`value` FLOAT"},
		{Column{Name: "value", Type: TypeFloat, Unsigned: true}, "`value` FLOAT UNSIGNED"},
		{Column{Name: "latitude", Type: TypeFloat, Length: new(53), Null: new(true), Unsigned: true}, "`latitude` FLOAT(53) UNSIGNED"},
		{Column{Name: "value", Type: TypeFloat, Length: new(11), Precision: new(3)}, "`value` FLOAT(11,3)"},
		{Column{Name: "value", Type: "double"}, "`value` DOUBLE"},
		{Column{Name: "value", Type: "double", Unsigned: true, Null: new(false)}, "`value` DOUBLE UNSIGNED NOT NULL"},
		{Column{Name: "checked", Type: TypeBoolean, Default: false}, "`checked` BOOLEAN DEFAULT FALSE"},
		{Column{Name: "checked", Type: TypeBoolean, Default: false, Null: new(false)}, "`checked` BOOLEAN NOT NULL DEFAULT FALSE"},
		{Column{Name: "checked", Type: TypeBoolean, Default: true, Null: new(false)}, "`checked` BOOLEAN NOT NULL DEFAULT TRUE"},
		{Column{Name: "checked", Type: TypeBoolean, Default: false, Null: new(true)}, "`checked` BOOLEAN DEFAULT FALSE"},
		{Column{Name: "created", Type: TypeDatetime, Comment: "Created timestamp"}, "`created` DATETIME COMMENT 'Created timestamp'"},
		{Column{Name: "status_code", Type: TypeInteger, Comment: "404"}, "`status_code` INTEGER COMMENT '404'"},
		{Column{Name: "version", Type: TypeString, Length: new(10), Comment: "1.0"}, "`version` VARCHAR(10) COMMENT '1.0'"},
		{Column{Name: "created", Type: TypeDatetime, Null: new(false), Default: "current_timestamp"}, "`created` DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP"},
		{Column{Name: "created", Type: TypeDatetime, Null: new(false), Default: Expression("now()")}, "`created` DATETIME NOT NULL DEFAULT now()"},
		{Column{Name: "open_date", Type: TypeDatetime, Null: new(false), Default: "2016-12-07 23:04:00"}, "`open_date` DATETIME NOT NULL DEFAULT '2016-12-07 23:04:00'"},
		{Column{Name: "created_with_precision", Type: TypeDatetimeFractional, Precision: new(3), Null: new(false), Default: "current_timestamp"}, "`created_with_precision` DATETIME(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)"},
		{Column{Name: "start_date", Type: TypeDate}, "`start_date` DATE"},
		{Column{Name: "start_time", Type: TypeTime}, "`start_time` TIME"},
		{Column{Name: "created", Type: TypeTimestamp, Null: new(true)}, "`created` TIMESTAMP NULL"},
		{Column{Name: "created", Type: TypeTimestamp, Null: new(false), Default: "current_timestamp"}, "`created` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP"},
		{Column{Name: "created", Type: TypeTimestamp, Null: new(false), Default: "current_timestamp()"}, "`created` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP"},
		{Column{Name: "open_date", Type: TypeTimestamp, Null: new(false), Default: "2016-12-07 23:04:00"}, "`open_date` TIMESTAMP NOT NULL DEFAULT '2016-12-07 23:04:00'"},
		{Column{Name: "created_with_precision", Type: TypeTimestampFractional, Precision: new(3), Null: new(false), Default: "current_timestamp"}, "`created_with_precision` TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3)"},
		{Column{Name: "updated", Type: TypeTimestamp, Null: new(false), Default: "CURRENT_TIMESTAMP", OnUpdate: "CURRENT_TIMESTAMP"}, "`updated` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP"},
		{Column{Name: "g", Type: TypeGeometry}, "`g` GEOMETRY"},
		{Column{Name: "g", Type: TypeGeometry, Null: new(false), Srid: new(4326)}, "`g` GEOMETRY NOT NULL SRID 4326"},
		{Column{Name: "p", Type: TypePoint}, "`p` POINT"},
		{Column{Name: "p", Type: TypePoint, Null: new(false), Srid: new(4326)}, "`p` POINT NOT NULL SRID 4326"},
		{Column{Name: "l", Type: TypeLinestring}, "`l` LINESTRING"},
		{Column{Name: "l", Type: TypeLinestring, Null: new(false), Srid: new(4326)}, "`l` LINESTRING NOT NULL SRID 4326"},
		{Column{Name: "p", Type: TypePolygon}, "`p` POLYGON"},
		{Column{Name: "p", Type: TypePolygon, Default: "POLYGON((30 10,40 40,20 40,10 20,30 10))"}, "`p` POLYGON DEFAULT ('POLYGON((30 10,40 40,20 40,10 20,30 10))')"},
		{Column{Name: "p", Type: TypePolygon, Null: new(false), Srid: new(4326)}, "`p` POLYGON NOT NULL SRID 4326"},
		{Column{Name: "active", Type: TypeBit, Length: new(1)}, "`active` BIT(1)"},
		{Column{Name: "flags", Type: TypeBit, Length: new(8), Null: new(false)}, "`flags` BIT(8) NOT NULL"},
		{Column{Name: "permissions", Type: TypeBit, Length: new(64)}, "`permissions` BIT(64)"},
	}
	for _, tt := range tests {
		if got := columnSQL(t, d, tt.c); got != tt.want {
			t.Errorf("%+v:\n got %s\nwant %s", tt.c, got, tt.want)
		}
	}
}

// Ports: Database/Schema/MysqlSchemaDialectTest::testDescribeTableCheckConstraints, Database/Schema/MysqlSchemaDialectTest::testDescribeTableGeometryNoSrid
//
// A described MySQL table carries its CHECK constraints (as the server
// rewrites them, with quoted names) and its spatial columns with no SRID
// when none was declared, so that the schema written back declares them
// again.
func TestMysqlDescribeTable(t *testing.T) {
	ctx := context.Background()
	d, conn := mysqlDialect(t)
	execAll(t, conn, `CREATE TABLE schema_constraints (
    id BIGINT PRIMARY KEY AUTO_INCREMENT,
    age INT,
    CONSTRAINT age_check CHECK (age >= 18)
) Engine=InnoDB`, `CREATE TABLE schema_geometry (
    id INTEGER,
    geo_line LINESTRING,
    geo_geometry GEOMETRY,
    geo_point POINT,
    geo_polygon POLYGON
)`)
	constraints, err := d.Describe(ctx, "schema_constraints")
	if err != nil {
		t.Fatal(err)
	}
	c, err := constraints.Constraint("age_check")
	if check, ok := c.(*CheckConstraint); err != nil || !ok || check.Name != "age_check" || !strings.Contains(check.Expression, "`age` >= 18") {
		t.Errorf("age_check = %+v, %v", c, err)
	}
	geometry, err := d.Describe(ctx, "schema_geometry")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []Column{
		{Name: "id", Type: TypeInteger, Null: new(true)},
		{Name: "geo_line", Type: TypeLinestring, Null: new(true)},
		{Name: "geo_geometry", Type: TypeGeometry, Null: new(true)},
		{Name: "geo_point", Type: TypePoint, Null: new(true)},
		{Name: "geo_polygon", Type: TypePolygon, Null: new(true)},
	} {
		got, err := geometry.Column(want.Name)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("column %s = %+v, %v; want %+v", want.Name, got, err, want)
		}
	}
}

// MysqlSchemaDialectTest::testDescribeTableConditionalConstraint and
// ::testDescribeTableFunctionalIndex on a real server. They are tagged on
// the row-level tests in describe_rows_test.go, which run everywhere: the
// test server is MariaDB, where this test cannot create the tables.
//
// MySQL 8 indexes expressions; SHOW INDEXES reports such a key part with no
// column name, and describing the table must keep the index with only its
// real columns instead of failing. MariaDB has no expression key parts:
// there the test asserts that the server refuses the table, so that a
// MariaDB which gains them makes this test fail and run the describe
// assertions instead of passing unseen.
func TestMysqlDescribeExpressionIndexes(t *testing.T) {
	ctx := context.Background()
	d, conn := mysqlDialect(t)
	version, err := conn.ServerVersion(ctx)
	if err != nil {
		t.Fatal(err)
	}
	mariadb := conn.Driver().(*database.Mysql).IsMariadb(version)
	_, err = conn.Execute(ctx, `CREATE TABLE conditional_constraint (
    id INT AUTO_INCREMENT PRIMARY KEY,
    config_id INT UNSIGNED NOT NULL,
    status ENUM ('new', 'processing', 'completed', 'failed') DEFAULT 'new' NOT NULL,
    CONSTRAINT unique_index UNIQUE (config_id, (
        (CASE WHEN ((`+"`status`"+` = "new") OR (`+"`status`"+` = "processing")) THEN `+"`status`"+` END)
    ))
)`)
	if mariadb {
		if err == nil {
			t.Fatalf("MariaDB %s created a table with an expression key part; drop the MariaDB branch of this test", version)
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	table, err := d.Describe(ctx, "conditional_constraint")
	if err != nil {
		t.Fatal(err)
	}
	c, err := table.Constraint("unique_index")
	if ix, ok := c.(*Index); err != nil || !ok || ix.Type != ConstraintUnique || !slices.Equal(ix.Columns, []string{"config_id"}) {
		t.Errorf("unique_index = %+v, %v", c, err)
	}
	execAll(t, conn, `CREATE TABLE functional_index (
    id INT AUTO_INCREMENT PRIMARY KEY,
    properties JSON,
    child_ids VARCHAR(400) GENERATED ALWAYS AS (properties->>'$.children[*].id') VIRTUAL
)`, `CREATE INDEX child_ids_idx ON functional_index ((CAST(child_ids AS UNSIGNED ARRAY)))`)
	table, err = d.Describe(ctx, "functional_index")
	if err != nil {
		t.Fatal(err)
	}
	if col, err := table.Column("child_ids"); err != nil || col.Type != TypeString {
		t.Errorf("child_ids = %+v, %v", col, err)
	}
	if ix, err := table.Index("child_ids_idx"); err != nil || ix.Type != IndexIndex || len(ix.Columns) != 0 {
		t.Errorf("child_ids_idx = %+v, %v", ix, err)
	}
}
