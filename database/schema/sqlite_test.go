package schema

import (
	"context"
	"database/sql"
	"reflect"
	"slices"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
)

// sqliteDialect returns the dialect of a fresh SQLite database.
func sqliteDialect(t *testing.T) (*SqliteDialect, *database.Connection) {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	d, err := NewSqliteDialect(conn)
	if err != nil {
		t.Fatal(err)
	}
	return d, conn
}

// createTables creates the tables SqliteSchemaDialectTest describes.
func createTables(t *testing.T, conn *database.Connection) {
	t.Helper()
	for _, stmt := range []string{`CREATE TABLE schema_authors (
id INTEGER PRIMARY KEY AUTOINCREMENT,
name VARCHAR(50),
bio TEXT,
created DATETIME
)`, `CREATE TABLE schema_articles (
id INTEGER PRIMARY KEY AUTOINCREMENT,
title VARCHAR(20) DEFAULT 'Let ''em eat cake',
body TEXT,
author_id INT(11) NOT NULL,
unique_id UNSIGNED INTEGER NOT NULL,
published BOOLEAN DEFAULT 0,
reviewed BOOLEAN DEFAULT TRUE,
created DATETIME,
field1 VARCHAR(10) DEFAULT NULL,
field2 VARCHAR(10) DEFAULT 'NULL',
location POINT_TEXT,
CONSTRAINT "title_idx" UNIQUE ("title", "body")
CONSTRAINT "author_fk" FOREIGN KEY ("author_id") REFERENCES "schema_authors" ("id") ON UPDATE CASCADE ON DELETE RESTRICT
CONSTRAINT "author_value_chk" CHECK (author_id > 0)
)`,
		`CREATE INDEX "created_idx" ON "schema_articles" ("created")`,
		`CREATE UNIQUE INDEX "unique_id_idx" ON "schema_articles" ("unique_id")`,
		`CREATE TABLE schema_no_rowid_pk (
id INT PRIMARY KEY
)`, "CREATE TABLE schema_unique_constraint_variations (\n" +
			"id INTEGER PRIMARY KEY AUTOINCREMENT,\n" +
			"no_quotes INTEGER,\n" +
			"'single_''quotes' INTEGER,\n" +
			"\"double_\"\"quotes\" INTEGER,\n" +
			"`tick_``quotes` INTEGER,\n" +
			"[bracket_[quotes] INTEGER,\n" +
			"foo INTEGER,\nbar INTEGER,\nbaz INTEGER,\nzap INTEGER,\n" +
			"CONSTRAINT no_quotes_idx UNIQUE (no_quotes)\n" +
			"CONSTRAINT duplicate_idx UNIQUE (no_quotes)\n" +
			"CONSTRAINT 'single_''quotes_idx' UNIQUE ('single_''quotes')\n" +
			"CONSTRAINT \"double_\"\"quotes_idx\" UNIQUE (\"double_\"\"quotes\")\n" +
			"CONSTRAINT `tick_``quotes_idx` UNIQUE (`tick_``quotes`)\n" +
			"CONSTRAINT [bracket_[quotes_idx] UNIQUE ([bracket_[quotes])\n" +
			"CONSTraint\n    a_cat_walked_over_my_keyboard_idx     UNIque\n" +
			"        (    id  ,'foo',\n            \t    \"bar\",     `baz`,\n    [zap])\n)",
		`CREATE TABLE schema_foreign_key_variations (
id INTEGER PRIMARY KEY AUTOINCREMENT,
author_id INT(11),
author_name VARCHAR(50),
CONSTRAINT author_fk FOREIGN KEY (author_id) REFERENCES schema_authors (id) ON UPDATE CASCADE ON DELETE RESTRICT
CONSTRAINT multi_col_author_fk FOREIGN KEY (author_id, author_name) REFERENCES schema_authors (id, name) ON UPDATE CASCADE
)`, `CREATE TABLE schema_composite (
    "id" INTEGER NOT NULL,
    "site_id" INTEGER NOT NULL,
    "name" VARCHAR(255),
    PRIMARY KEY("id", "site_id")
)`, `CREATE VIEW view_schema_articles AS
    SELECT count(*) as total FROM schema_articles`,
	} {
		if _, err := conn.Execute(context.Background(), stmt); err != nil {
			t.Fatal(err)
		}
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testConvertColumn
//
// Declared SQLite types are free text; reading them into abstract types is
// what lets a reflected table be used without knowing the database. The
// boolean default "Default value" is not a boolean and reads as 0.
func TestSqliteConvertColumn(t *testing.T) {
	d, _ := sqliteDialect(t)
	cases := []struct {
		declared string
		want     Column
	}{
		{"DATETIME", Column{Type: "datetime"}},
		{"DATE", Column{Type: "date"}},
		{"TIME", Column{Type: "time"}},
		{"BOOLEAN", Column{Type: "boolean", Default: 0}},
		{"BIGINT", Column{Type: "biginteger"}},
		{"UNSIGNED BIGINT", Column{Type: "biginteger", Unsigned: true}},
		{"VARCHAR(255)", Column{Type: "string", Length: new(255)}},
		{"CHAR(25)", Column{Type: "char", Length: new(25)}},
		{"CHAR(36)", Column{Type: "uuid"}},
		{"BINARY(16)", Column{Type: "binaryuuid"}},
		{"BINARY(1)", Column{Type: "binary", Length: new(1)}},
		{"BLOB", Column{Type: "binary"}},
		{"INTEGER(11)", Column{Type: "integer", Length: new(11)}},
		{"UNSIGNED INTEGER(11)", Column{Type: "integer", Length: new(11), Unsigned: true}},
		{"TINYINT(3)", Column{Type: "tinyinteger", Length: new(3)}},
		{"UNSIGNED TINYINT(3)", Column{Type: "tinyinteger", Length: new(3), Unsigned: true}},
		{"SMALLINT(5)", Column{Type: "smallinteger", Length: new(5)}},
		{"UNSIGNED SMALLINT(5)", Column{Type: "smallinteger", Length: new(5), Unsigned: true}},
		{"MEDIUMINT(10)", Column{Type: "integer", Length: new(10)}},
		{"FLOAT", Column{Type: "float"}},
		{"DOUBLE", Column{Type: "float"}},
		{"UNSIGNED DOUBLE", Column{Type: "float", Unsigned: true}},
		{"REAL", Column{Type: "float"}},
		{"DECIMAL(11,2)", Column{Type: "decimal", Length: new(11), Precision: new(2)}},
		{"UNSIGNED DECIMAL(11,2)", Column{Type: "decimal", Length: new(11), Precision: new(2), Unsigned: true}},
		{"UUID_TEXT", Column{Type: "uuid"}},
		{"UUID_BLOB", Column{Type: "binaryuuid"}},
		{"GEOMETRY_TEXT", Column{Type: "geometry"}},
		{"POINT_TEXT", Column{Type: "point"}},
		{"LINESTRING_TEXT", Column{Type: "linestring"}},
		{"POLYGON_TEXT", Column{Type: "polygon"}},
	}
	for _, tc := range cases {
		got, err := d.columnFromPragma(pragmaColumn{
			name: "field", declared: tc.declared,
			def: sql.NullString{String: "Default value", Valid: true},
		})
		if err != nil {
			t.Fatalf("%s: %v", tc.declared, err)
		}
		want := tc.want
		want.Name, want.Null = "field", new(true)
		if want.Default == nil {
			want.Default = "Default value"
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s:\n got %+v\nwant %+v", tc.declared, got, want)
		}
	}
	if _, err := d.convertColumn("(11)"); err == nil {
		t.Error("a type without a name parsed without an error")
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testListTables
//
// Listing tables is how migrations and the ORM find out what exists; views
// count as tables except when asked not to.
func TestSqliteListTables(t *testing.T) {
	d, conn := sqliteDialect(t)
	createTables(t, conn)
	ctx := context.Background()
	all, err := d.ListTables(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"schema_articles", "schema_authors", "view_schema_articles"} {
		if !slices.Contains(all, name) {
			t.Errorf("ListTables() = %v, missing %s", all, name)
		}
	}
	tables, err := d.ListTablesWithoutViews(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(tables, "schema_articles") || !slices.Contains(tables, "schema_authors") || slices.Contains(tables, "view_schema_articles") {
		t.Errorf("ListTablesWithoutViews() = %v", tables)
	}
	if slices.Contains(all, "sqlite_sequence") {
		t.Errorf("ListTables() lists SQLite's own sqlite_sequence: %v", all)
	}
	for name, want := range map[string]bool{"schema_articles": true, "view_schema_articles": true, "Schema_Articles": false, "nope": false} {
		if got, err := d.HasTable(ctx, name); err != nil || got != want {
			t.Errorf("HasTable(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testDescribeColumns
//
// The migrations adapter and the ORM read a table's columns from here:
// types, lengths, nullability, unquoted defaults (a quoted 'NULL' is the
// string, a bare NULL is no default) and the auto-incrementing row id. The
// comparison with the TableSchema object comes with TableSchema.
func TestSqliteDescribeColumns(t *testing.T) {
	d, conn := sqliteDialect(t)
	createTables(t, conn)
	got, err := d.DescribeColumns(context.Background(), "schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	want := []Column{
		{Name: "id", Type: "integer", Null: new(false), AutoIncrement: true},
		{Name: "title", Type: "string", Null: new(true), Default: "Let 'em eat cake", Length: new(20)},
		{Name: "body", Type: "text", Null: new(true)},
		{Name: "author_id", Type: "integer", Null: new(false), Length: new(11)},
		{Name: "unique_id", Type: "integer", Null: new(false), Unsigned: true},
		{Name: "published", Type: "boolean", Null: new(true), Default: 0},
		{Name: "reviewed", Type: "boolean", Null: new(true), Default: 1},
		{Name: "created", Type: "datetime", Null: new(true)},
		{Name: "field1", Type: "string", Null: new(true), Length: new(10)},
		{Name: "field2", Type: "string", Null: new(true), Default: "NULL", Length: new(10)},
		{Name: "location", Type: "point", Null: new(true)},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DescribeColumns:\n got %+v\nwant %+v", got, want)
	}
	// A schema prefix is ignored, and a missing table has no columns.
	prefixed, err := d.DescribeColumns(context.Background(), "main.schema_articles")
	if err != nil || len(prefixed) != len(want) {
		t.Errorf("DescribeColumns(main.schema_articles) = %d columns, %v", len(prefixed), err)
	}
	if none, err := d.DescribeColumns(context.Background(), "nope"); err != nil || len(none) != 0 {
		t.Errorf("DescribeColumns(nope) = %v, %v", none, err)
	}
	for name, want := range map[string]bool{"title": true, "Title": false, "nope": false} {
		if got, err := d.HasColumn(context.Background(), "schema_articles", name); err != nil || got != want {
			t.Errorf("HasColumn(%q) = %v, %v; want %v", name, got, err, want)
		}
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testDescribeTableIndexes
//
// SQLite forgets the names of unique constraints; they are recovered from
// the CREATE statement whatever quoting it used, so a migration can find and
// drop them by name. Two constraints on the same columns resolve to one name
// and are reported once.
func TestSqliteDescribeIndexes(t *testing.T) {
	d, conn := sqliteDialect(t)
	createTables(t, conn)
	ctx := context.Background()
	indexes, err := d.DescribeIndexes(ctx, "schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	want := []Index{
		{Name: "unique_id_idx", Type: "unique", Columns: []string{"unique_id"}, Length: map[string]int{}},
		{Name: "created_idx", Type: "index", Columns: []string{"created"}, Length: map[string]int{}},
		{Name: "title_idx", Type: "unique", Columns: []string{"title", "body"}, Length: map[string]int{}},
		{Name: "primary", Type: "primary", Columns: []string{"id"}, Length: map[string]int{}},
	}
	if !reflect.DeepEqual(indexes, want) {
		t.Errorf("DescribeIndexes(schema_articles):\n got %+v\nwant %+v", indexes, want)
	}
	keys, err := d.DescribeForeignKeys(ctx, "schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	wantKey := []ForeignKey{{Name: "author_fk", Columns: []string{"author_id"}, ReferencedTable: "schema_authors",
		ReferencedColumns: []string{"id"}, Update: "cascade", Delete: "restrict"}}
	if !reflect.DeepEqual(keys, wantKey) {
		t.Errorf("DescribeForeignKeys(schema_articles):\n got %+v\nwant %+v", keys, wantKey)
	}

	noRowid, err := d.DescribeIndexes(ctx, "schema_no_rowid_pk")
	if err != nil {
		t.Fatal(err)
	}
	wantNoRowid := []Index{{Name: "sqlite_autoindex_schema_no_rowid_pk_1", Type: "primary", Columns: []string{"id"}, Length: map[string]int{}}}
	if !reflect.DeepEqual(noRowid, wantNoRowid) {
		t.Errorf("DescribeIndexes(schema_no_rowid_pk) = %+v", noRowid)
	}

	variations, err := d.DescribeIndexes(ctx, "schema_unique_constraint_variations")
	if err != nil {
		t.Fatal(err)
	}
	wantVariations := map[string][]string{
		"primary":                           {"id"},
		"a_cat_walked_over_my_keyboard_idx": {"id", "foo", "bar", "baz", "zap"},
		"bracket_[quotes_idx":               {"bracket_[quotes"},
		"tick_`quotes_idx":                  {"tick_`quotes"},
		`double_"quotes_idx`:                {`double_"quotes`},
		"single_'quotes_idx":                {"single_'quotes"},
		"no_quotes_idx":                     {"no_quotes"},
	}
	if len(variations) != len(wantVariations) {
		t.Errorf("DescribeIndexes(variations) = %d indexes, want %d: %+v", len(variations), len(wantVariations), variations)
	}
	for _, ix := range variations {
		wantType := "unique"
		if ix.Name == "primary" {
			wantType = "primary"
		}
		if cols, ok := wantVariations[ix.Name]; !ok || !slices.Equal(cols, ix.Columns) || ix.Type != wantType {
			t.Errorf("unexpected index %+v", ix)
		}
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testDescribeIndexesTextPrimaryKey
//
// A primary key that is not the row id has an automatic index; it is
// reported once, as the primary key, under SQLite's name for it.
func TestSqliteDescribeIndexesTextPrimaryKey(t *testing.T) {
	d, conn := sqliteDialect(t)
	if _, err := conn.Execute(context.Background(), "create table t(a text primary key)"); err != nil {
		t.Fatal(err)
	}
	got, err := d.DescribeIndexes(context.Background(), "t")
	if err != nil {
		t.Fatal(err)
	}
	want := []Index{{Name: "sqlite_autoindex_t_1", Type: "primary", Columns: []string{"a"}, Length: map[string]int{}}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DescribeIndexes(t) = %+v", got)
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testDescribeTableForeignKeys
//
// Foreign keys keep their declared names and column order, single and
// composite, so a migration can drop or check them; ON DELETE without a
// clause reads as noAction.
func TestSqliteDescribeForeignKeys(t *testing.T) {
	d, conn := sqliteDialect(t)
	createTables(t, conn)
	ctx := context.Background()
	keys, err := d.DescribeForeignKeys(ctx, "schema_foreign_key_variations")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]ForeignKey{
		"multi_col_author_fk": {Name: "multi_col_author_fk", Columns: []string{"author_id", "author_name"},
			ReferencedTable: "schema_authors", ReferencedColumns: []string{"id", "name"}, Update: "cascade", Delete: "noAction"},
		"author_fk": {Name: "author_fk", Columns: []string{"author_id"},
			ReferencedTable: "schema_authors", ReferencedColumns: []string{"id"}, Update: "cascade", Delete: "restrict"},
	}
	if len(keys) != 2 {
		t.Fatalf("DescribeForeignKeys = %+v, want 2 keys", keys)
	}
	for _, k := range keys {
		if !reflect.DeepEqual(k, want[k.Name]) {
			t.Errorf("foreign key:\n got %+v\nwant %+v", k, want[k.Name])
		}
	}
	checks := []struct {
		columns []string
		name    string
		want    bool
	}{
		{[]string{"author_id"}, "", true},
		{[]string{"author_id", "author_name"}, "", true},
		{[]string{"author_name", "author_id"}, "", false},
		{nil, "multi_col_author_fk", true},
		{nil, "nope", false},
		{[]string{"author_id"}, "author_fk", true},
		{[]string{"author_id"}, "multi_col_author_fk", false},
	}
	for _, c := range checks {
		if got, err := d.HasForeignKey(ctx, "schema_foreign_key_variations", c.columns, c.name); err != nil || got != c.want {
			t.Errorf("HasForeignKey(%v, %q) = %v, %v; want %v", c.columns, c.name, got, err, c.want)
		}
	}
	for _, c := range []struct {
		columns []string
		name    string
		want    bool
	}{
		{[]string{"created"}, "", true},
		{[]string{"title", "body"}, "title_idx", true},
		{[]string{"body", "title"}, "", false},
		{nil, "unique_id_idx", true},
		{[]string{"created"}, "unique_id_idx", false},
	} {
		if got, err := d.HasIndex(ctx, "schema_articles", c.columns, c.name); err != nil || got != c.want {
			t.Errorf("HasIndex(%v, %q) = %v, %v; want %v", c.columns, c.name, got, err, c.want)
		}
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testDescribeTableCheckConstraints
//
// SQLite has no catalogue of CHECK constraints; they are read from the
// CREATE statement so they survive a table rebuild.
func TestSqliteDescribeCheckConstraints(t *testing.T) {
	d, conn := sqliteDialect(t)
	createTables(t, conn)
	got, err := d.DescribeCheckConstraints(context.Background(), "schema_articles")
	if err != nil {
		t.Fatal(err)
	}
	want := []CheckConstraint{{Name: "author_value_chk", Expression: "author_id > 0"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("DescribeCheckConstraints = %+v", got)
	}
}

// Ports: Database/Schema/SqliteSchemaDialectTest::testColumnSql
//
// Column SQL is what CREATE TABLE and the migrations adapter write. CakePHP
// checks it with a PDO mock that quotes values in double quotes; gocake
// checks it with the real driver, which writes SQL string literals in single
// quotes.
func TestSqliteColumnDefinitionSQL(t *testing.T) {
	d, _ := sqliteDialect(t)
	cases := []struct {
		c    Column
		want string
	}{
		{Column{Name: "title", Type: "foobar", Length: new(25), Null: new(true)}, `"title" FOOBAR(25)`},
		{Column{Name: "title", Type: "string", Length: new(25), Null: new(false)}, `"title" VARCHAR(25) NOT NULL`},
		{Column{Name: "title", Type: "string", Length: new(25), Null: new(true), Default: "ignored"}, `"title" VARCHAR(25) DEFAULT 'ignored'`},
		{Column{Name: "id", Type: "string", Length: new(32), Null: new(false)}, `"id" VARCHAR(32) NOT NULL`},
		{Column{Name: "role", Type: "string", Length: new(10), Null: new(false), Default: "admin"}, `"role" VARCHAR(10) NOT NULL DEFAULT 'admin'`},
		{Column{Name: "title", Type: "string"}, `"title" VARCHAR`},
		{Column{Name: "id", Type: "uuid"}, `"id" CHAR(36)`},
		{Column{Name: "id", Type: "binaryuuid"}, `"id" BINARY(16)`},
		{Column{Name: "body", Type: "text", Null: new(false), Comment: "a comment"}, `"body" TEXT NOT NULL /* a comment */`},
		{Column{Name: "body", Type: "text", Length: new(LengthTiny), Null: new(false)}, `"body" VARCHAR(255) NOT NULL`},
		{Column{Name: "body", Type: "text", Length: new(LengthMedium), Null: new(false)}, `"body" TEXT NOT NULL`},
		{Column{Name: "body", Type: "text", Length: new(LengthLong), Null: new(false)}, `"body" TEXT NOT NULL`},
		{Column{Name: "post_id", Type: "smallinteger", Length: new(5)}, `"post_id" SMALLINT(5)`},
		{Column{Name: "post_id", Type: "smallinteger", Length: new(5), Unsigned: true}, `"post_id" UNSIGNED SMALLINT(5)`},
		{Column{Name: "post_id", Type: "tinyinteger", Length: new(3)}, `"post_id" TINYINT(3)`},
		{Column{Name: "post_id", Type: "tinyinteger", Length: new(3), Unsigned: true}, `"post_id" UNSIGNED TINYINT(3)`},
		{Column{Name: "post_id", Type: "integer", Length: new(11)}, `"post_id" INTEGER(11)`},
		{Column{Name: "post_id", Type: "integer", Length: new(11), Unsigned: true}, `"post_id" UNSIGNED INTEGER(11)`},
		{Column{Name: "post_id", Type: "biginteger", Length: new(20)}, `"post_id" BIGINT`},
		{Column{Name: "post_id", Type: "biginteger", Length: new(20), Unsigned: true}, `"post_id" UNSIGNED BIGINT`},
		{Column{Name: "value", Type: "decimal"}, `"value" DECIMAL`},
		{Column{Name: "value", Type: "decimal", Length: new(11)}, `"value" DECIMAL(11,0)`},
		{Column{Name: "value", Type: "decimal", Length: new(11), Unsigned: true}, `"value" UNSIGNED DECIMAL(11,0)`},
		{Column{Name: "value", Type: "decimal", Length: new(12), Precision: new(5)}, `"value" DECIMAL(12,5)`},
		{Column{Name: "value", Type: "float"}, `"value" FLOAT`},
		{Column{Name: "value", Type: "float", Length: new(11), Precision: new(3)}, `"value" FLOAT(11,3)`},
		{Column{Name: "value", Type: "float", Length: new(11), Precision: new(3), Unsigned: true}, `"value" UNSIGNED FLOAT(11,3)`},
		{Column{Name: "checked", Type: "boolean", Null: new(true), Default: false}, `"checked" BOOLEAN DEFAULT FALSE`},
		{Column{Name: "checked", Type: "boolean", Default: true, Null: new(false)}, `"checked" BOOLEAN NOT NULL DEFAULT TRUE`},
		{Column{Name: "created", Type: "datetime"}, `"created" DATETIME`},
		{Column{Name: "open_date", Type: "datetime", Null: new(false), Default: "2016-12-07 23:04:00"}, `"open_date" DATETIME NOT NULL DEFAULT '2016-12-07 23:04:00'`},
		{Column{Name: "created", Type: "datetime", Default: Expression("CURRENT_TIMESTAMP")}, `"created" DATETIME DEFAULT CURRENT_TIMESTAMP`},
		{Column{Name: "created", Type: "datetime", Default: Expression("now()")}, `"created" DATETIME DEFAULT now()`},
		{Column{Name: "start_date", Type: "date"}, `"start_date" DATE`},
		{Column{Name: "start_time", Type: "time"}, `"start_time" TIME`},
		{Column{Name: "created", Type: "timestamp", Null: new(true)}, `"created" TIMESTAMP DEFAULT NULL`},
		{Column{Name: "g", Type: "geometry"}, `"g" GEOMETRY_TEXT`},
		{Column{Name: "g", Type: "geometry", Null: new(false)}, `"g" GEOMETRY_TEXT NOT NULL`},
		{Column{Name: "p", Type: "point"}, `"p" POINT_TEXT`},
		{Column{Name: "l", Type: "linestring", Null: new(false)}, `"l" LINESTRING_TEXT NOT NULL`},
		{Column{Name: "p", Type: "polygon"}, `"p" POLYGON_TEXT`},
		// An auto-incrementing integer is the row id: no length, no
		// UNSIGNED and no default.
		{Column{Name: "id", Type: "integer", Length: new(11), Unsigned: true, Null: new(false), AutoIncrement: true, Default: 3},
			`"id" INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT`},
	}
	for _, tc := range cases {
		if got := columnSQL(t, d, tc.c); got != tc.want {
			t.Errorf("ColumnDefinitionSQL(%+v)\n got %s\nwant %s", tc.c, got, tc.want)
		}
	}
}

// The SQL a column definition writes is the SQL SQLite reads back: a table
// created from described columns describes the same way.
func TestSqliteColumnDefinitionRoundTrip(t *testing.T) {
	d, conn := sqliteDialect(t)
	ctx := context.Background()
	columns := []Column{
		{Name: "id", Type: "integer", Null: new(false), AutoIncrement: true},
		{Name: "title", Type: "string", Length: new(100), Null: new(false), Default: "it's"},
		{Name: "price", Type: "decimal", Length: new(10), Precision: new(2), Null: new(true)},
		{Name: "published", Type: "boolean", Null: new(true), Default: 1},
		{Name: "created", Type: "datetime", Null: new(true)},
	}
	stmt := "CREATE TABLE things ("
	for i, c := range columns {
		if i > 0 {
			stmt += ", "
		}
		stmt += columnSQL(t, d, c)
	}
	if _, err := conn.Execute(ctx, stmt+")"); err != nil {
		t.Fatal(err)
	}
	got, err := d.DescribeColumns(ctx, "things")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, columns) {
		t.Errorf("round trip:\n got %+v\nwant %+v", got, columns)
	}
}
