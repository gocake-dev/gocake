package migrations_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

// mysqlAdapter returns a connected adapter on a fresh MySQL database.
func mysqlAdapter(t *testing.T) *migrations.MysqlAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "mysql"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewMysqlAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

// tableStatus reads one column of SHOW TABLE STATUS for a table.
func tableStatus(t *testing.T, a migrations.Adapter, table, column string) string {
	t.Helper()
	rows, err := a.Connection().Query(context.Background(), "SHOW TABLE STATUS WHERE Name = ?", table)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	names := rows.Columns()
	if !rows.Next() {
		t.Fatalf("no status for %s", table)
	}
	values := make([]sql.NullString, len(names))
	dest := make([]any, len(names))
	for i := range values {
		dest[i] = &values[i]
	}
	if err := rows.Scan(dest...); err != nil {
		t.Fatal(err)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return values[slices.Index(names, column)].String
}

func mysqlColumn(t *testing.T, a *migrations.MysqlAdapter, table, name string) schema.Column {
	t.Helper()
	d, err := schema.NewMysqlDialect(a.Connection())
	if err != nil {
		t.Fatal(err)
	}
	columns, err := d.DescribeColumns(context.Background(), table)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range columns {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("%s has no column %s", table, name)
	return schema.Column{}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testCreatingTheSchemaTableOnConnect, Migrations/Db/Adapter/MysqlAdapterTest::testSchemaTableIsCreatedWithPrimaryKey, Migrations/Db/Adapter/MysqlAdapterTest::testConnection
//
// `migrate` on an empty MySQL database creates phinxlog, keyed by version,
// and creates it again when it has gone.
func TestMysqlAdapterCreatesTheSchemaTableOnConnect(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	ok, err := a.HasTable(ctx, a.SchemaTableName())
	mustHave(t, true, ok, err, "HasTable(phinxlog)")
	ok, err = a.HasIndex(ctx, a.SchemaTableName(), "version")
	mustHave(t, true, ok, err, "HasIndex(phinxlog, version)")
	if err := a.DropTable(ctx, a.SchemaTableName()); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasTable(ctx, a.SchemaTableName())
	mustHave(t, false, ok, err, "HasTable(phinxlog) after drop")
	if err := a.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasTable(ctx, a.SchemaTableName())
	mustHave(t, true, ok, err, "HasTable(phinxlog) after reconnecting")
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testQuoteTableName, Migrations/Db/Adapter/MysqlAdapterTest::testQuoteColumnName
//
// Backquotes let reserved words such as `order` be column names (the
// depot's categories have one).
func TestMysqlAdapterQuoting(t *testing.T) {
	a := mysqlAdapter(t)
	if got := a.QuoteTableName("test_table"); got != "`test_table`" {
		t.Fatalf("QuoteTableName = %s", got)
	}
	if got := a.QuoteColumnName("test_column"); got != "`test_column`" {
		t.Fatalf("QuoteColumnName = %s", got)
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testCreateTable, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithSignedPK, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithUnsignedPK, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableCustomIdColumn, Migrations/Db/Adapter/MysqlAdapterTest::testHasColumn
//
// A new table gets an auto-increment `id` (or the named column) as its
// primary key. Its sign follows the `signed` option; without it the id is
// signed, the plugin's default when Migrations.unsigned_primary_keys is not
// configured (the plugin's own test bootstrap sets it, gocake has no
// Configure yet).
func TestMysqlAdapterCreateTable(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	for _, tt := range []struct {
		table    string
		options  migrations.Options
		id       string
		unsigned bool
	}{
		{"ntable", nil, "id", false},
		{"signed_table", migrations.Options{"signed": true}, "id", false},
		{"unsigned_table", migrations.Options{"signed": false}, "id", true},
		{"custom_table", migrations.Options{"id": "custom_id"}, "custom_id", false},
	} {
		if err := migrations.NewTable(tt.table, tt.options, a).
			AddColumn("realname", migrations.TypeString, nil).
			AddColumn("email", migrations.TypeInteger, nil).
			Save(ctx); err != nil {
			t.Fatal(err)
		}
		ok, err := a.HasTable(ctx, tt.table)
		mustHave(t, true, ok, err, "HasTable("+tt.table+")")
		for _, c := range []string{tt.id, "realname", "email"} {
			ok, err := a.HasColumn(ctx, tt.table, c)
			mustHave(t, true, ok, err, "HasColumn("+c+")")
		}
		ok, err = a.HasColumn(ctx, tt.table, "address")
		mustHave(t, false, ok, err, "HasColumn(address)")
		ok, err = a.HasColumn(ctx, tt.table, "REALNAME")
		mustHave(t, true, ok, err, "HasColumn(REALNAME)")
		id := mysqlColumn(t, a, tt.table, tt.id)
		if !id.AutoIncrement || id.Unsigned != tt.unsigned || id.Type != schema.TypeInteger {
			t.Errorf("%s.%s = %+v", tt.table, tt.id, id)
		}
		ok, err = a.HasIndex(ctx, tt.table, tt.id)
		mustHave(t, true, ok, err, "HasIndex("+tt.id+")")
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithNoPrimaryKey, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithMultiplePrimaryKeys, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithPrimaryKeySetToImplicitId
//
// Join tables have no id and a composite key; naming the implicit id as
// the primary key is the same as leaving it out.
func TestMysqlAdapterPrimaryKeys(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	if err := migrations.NewTable("atable", migrations.Options{"id": false}, a).
		AddColumn("user_id", migrations.TypeInteger, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err := a.HasColumn(ctx, "atable", "id")
	mustHave(t, false, ok, err, "HasColumn(atable.id)")

	if err := migrations.NewTable("ptable", migrations.Options{"id": false, "primary_key": []string{"user_id", "tag_id"}}, a).
		AddColumn("user_id", migrations.TypeInteger, migrations.Options{"null": false}).
		AddColumn("tag_id", migrations.TypeInteger, migrations.Options{"null": false}).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasIndex(ctx, "ptable", "user_id", "tag_id")
	mustHave(t, true, ok, err, "HasIndex(user_id, tag_id)")
	ok, err = a.HasIndex(ctx, "ptable", "USER_ID", "tag_id")
	mustHave(t, true, ok, err, "HasIndex(USER_ID, tag_id)")
	ok, err = a.HasIndex(ctx, "ptable", "tag_id", "user_id")
	mustHave(t, false, ok, err, "HasIndex(tag_id, user_id)")

	if err := migrations.NewTable("ztable", migrations.Options{"primary_key": "id"}, a).
		AddColumn("user_id", migrations.TypeInteger, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasIndex(ctx, "ztable", "id")
	mustHave(t, true, ok, err, "HasIndex(ztable.id)")
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithConflictingPrimaryKeys, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithMultiplePrimaryKeyArraySetToImplicitId
//
// An auto-increment id must be the whole primary key: MySQL would reject
// the table, and the plugin says why first.
func TestMysqlAdapterConflictingPrimaryKeys(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	for _, pk := range []any{"user_id", []string{"id", "user_id"}} {
		err := migrations.NewTable("atable", migrations.Options{"primary_key": pk}, a).
			AddColumn("user_id", migrations.TypeInteger, nil).Save(ctx)
		if !errors.Is(err, migrations.ErrInvalidArgument) || !strings.Contains(err.Error(), "auto incrementing ID field and a primary key") {
			t.Errorf("primary_key %v: err = %v", pk, err)
		}
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithMyISAMEngine, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithLatin1Collate, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableAndInheritDefaultCollation, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithComment
//
// Engine, collation (with its character set) and comment are table
// options; InnoDB and utf8mb4_unicode_ci are the defaults.
func TestMysqlAdapterTableOptions(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	if err := migrations.NewTable("default_table", nil, a).AddColumn("name", migrations.TypeString, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tableStatus(t, a, "default_table", "Engine"); got != "InnoDB" {
		t.Errorf("default engine = %s", got)
	}
	if got := tableStatus(t, a, "default_table", "Collation"); got != "utf8mb4_unicode_ci" {
		t.Errorf("default collation = %s", got)
	}
	if err := migrations.NewTable("myisam_table", migrations.Options{"engine": "MyISAM"}, a).
		AddColumn("name", migrations.TypeString, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tableStatus(t, a, "myisam_table", "Engine"); got != "MyISAM" {
		t.Errorf("engine = %s", got)
	}
	if err := migrations.NewTable("latin1_table", migrations.Options{"collation": "latin1_general_ci"}, a).
		AddColumn("name", migrations.TypeString, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tableStatus(t, a, "latin1_table", "Collation"); got != "latin1_general_ci" {
		t.Errorf("collation = %s", got)
	}
	if err := migrations.NewTable("comment_table", migrations.Options{"comment": "Table's comment"}, a).
		AddColumn("name", migrations.TypeString, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tableStatus(t, a, "comment_table", "Comment"); got != "Table's comment" {
		t.Errorf("comment = %q", got)
	}
	err := migrations.NewTable("bad_table", migrations.Options{"engine": "InnoDB; DROP TABLE x"}, a).
		AddColumn("name", migrations.TypeString, nil).Save(ctx)
	if !errors.Is(err, migrations.ErrInvalidOption) {
		t.Errorf("an engine that is not a name: err = %v", err)
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithMultipleIndexes, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithUniqueIndexes, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithNamedIndex, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithFullTextIndex
//
// Indexes are declared with the table: plain, unique, named and full-text
// ones, found again by their columns or their name.
func TestMysqlAdapterCreateTableWithIndexes(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	err := migrations.NewTable("table1", nil, a).
		AddColumn("email", migrations.TypeString, nil).
		AddColumn("name", migrations.TypeString, nil).
		AddColumn("code", migrations.TypeString, nil).
		AddIndex([]string{"email"}, nil).
		AddIndex([]string{"name"}, migrations.Options{"unique": true}).
		AddIndex([]string{"code"}, migrations.Options{"name": "myemailindex"}).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, columns := range [][]string{{"email"}, {"name"}, {"code"}} {
		ok, err := a.HasIndex(ctx, "table1", columns...)
		mustHave(t, true, ok, err, "HasIndex("+columns[0]+")")
	}
	ok, err := a.HasIndex(ctx, "table1", "email", "name")
	mustHave(t, false, ok, err, "HasIndex(email, name)")
	ok, err = a.HasIndexByName(ctx, "table1", "myemailindex")
	mustHave(t, true, ok, err, "HasIndexByName(myemailindex)")
	ok, err = a.HasIndexByName(ctx, "table1", "missing")
	mustHave(t, false, ok, err, "HasIndexByName(missing)")

	if err := migrations.NewTable("table2", migrations.Options{"engine": "MyISAM"}, a).
		AddColumn("email", migrations.TypeString, nil).
		AddIndex([]string{"email"}, migrations.Options{"type": "fulltext"}).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasIndex(ctx, "table2", "email")
	mustHave(t, true, ok, err, "HasIndex(table2.email)")
	ok, err = a.HasIndex(ctx, "table2", "email", "user_email")
	mustHave(t, false, ok, err, "HasIndex(email, user_email)")
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithSetEnumTypes, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithPrimaryKeyAsUuid, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithPrimaryKeyAsBinaryUuid
//
// MySQL's enum and set columns, and uuid keys stored as CHAR(36) or
// BINARY(16), are declared as the plugin declares them.
func TestMysqlAdapterSpecificColumnTypes(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	if err := migrations.NewTable("enum_test", nil, a).
		AddColumn("status", migrations.TypeEnum, migrations.Options{"values": []string{"pending", "active", "archived"}}).
		AddColumn("kind", migrations.TypeSet, migrations.Options{"values": []string{"a", "b"}}).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"status", "kind"} {
		ok, err := a.HasColumn(ctx, "enum_test", c)
		mustHave(t, true, ok, err, "HasColumn("+c+")")
	}
	for typ, want := range map[string]string{migrations.TypeUUID: schema.TypeUUID, migrations.TypeBinaryUUID: schema.TypeBinaryUUID} {
		table := "ztable_" + typ
		if err := migrations.NewTable(table, migrations.Options{"id": false, "primary_key": "id"}, a).
			AddColumn("id", typ, migrations.Options{"null": false}).
			AddColumn("user_id", migrations.TypeInteger, nil).
			Save(ctx); err != nil {
			t.Fatal(err)
		}
		ok, err := a.HasIndex(ctx, table, "id")
		mustHave(t, true, ok, err, "HasIndex("+table+".id)")
		if c := mysqlColumn(t, a, table, "id"); c.Type != want {
			t.Errorf("%s.id is %s, want %s", table, c.Type, want)
		}
	}
	if slices.Contains(a.ColumnTypes(), migrations.TypeJSONB) || !slices.Contains(a.ColumnTypes(), migrations.TypeEnum) {
		t.Errorf("ColumnTypes() = %v", a.ColumnTypes())
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testHasTableUnderstandsSchemaNotation
//
// "schema.table" names a table in another database.
func TestMysqlAdapterHasTableWithSchema(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	db := a.Connection().Driver().Config().Database
	ok, err := a.HasTable(ctx, db+".phinxlog")
	mustHave(t, true, ok, err, "HasTable(db.phinxlog)")
	ok, err = a.HasTable(ctx, db+".unknown_table")
	mustHave(t, false, ok, err, "HasTable(db.unknown_table)")
	ok, err = a.HasTable(ctx, "unknown_schema.phinxlog")
	mustHave(t, false, ok, err, "HasTable(unknown_schema.phinxlog)")
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testLongTextColumn, Migrations/Db/Adapter/MysqlAdapterTest::testMediumTextColumn, Migrations/Db/Adapter/MysqlAdapterTest::testTinyTextColumn, Migrations/Db/Adapter/MysqlAdapterTest::testDatetimeColumn, Migrations/Db/Adapter/MysqlAdapterTest::testBigIntegerColumn
//
// A text limit picks TINYTEXT, MEDIUMTEXT or LONGTEXT; an integer limit of
// INT_BIG is a BIGINT; datetime and decimal columns keep what the
// migration said.
func TestMysqlAdapterColumnSizes(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	err := migrations.NewTable("t", nil, a).
		AddColumn("long_col", migrations.TypeText, migrations.Options{"limit": migrations.MysqlTextLong}).
		AddColumn("medium_col", migrations.TypeText, migrations.Options{"limit": migrations.MysqlTextMedium}).
		AddColumn("tiny_col", migrations.TypeText, migrations.Options{"limit": migrations.MysqlTextTiny}).
		AddColumn("regular_col", migrations.TypeText, migrations.Options{"limit": migrations.MysqlTextRegular}).
		AddColumn("big_col", migrations.TypeInteger, migrations.Options{"limit": migrations.MysqlIntBig}).
		AddColumn("bigint_col", migrations.TypeBigInteger, nil).
		AddColumn("created", migrations.TypeDatetime, nil).
		AddColumn("price", migrations.TypeDecimal, migrations.Options{"precision": 10, "scale": 2, "null": false}).
		AddColumn("published", migrations.TypeBoolean, migrations.Options{"default": false}).
		Save(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]schema.Column{
		"long_col":    {Type: schema.TypeText, Length: new(schema.LengthLong)},
		"medium_col":  {Type: schema.TypeText, Length: new(schema.LengthMedium)},
		"tiny_col":    {Type: schema.TypeText, Length: new(schema.LengthTiny)},
		"regular_col": {Type: schema.TypeText},
		"big_col":     {Type: schema.TypeBigInteger},
		"bigint_col":  {Type: schema.TypeBigInteger},
		"created":     {Type: schema.TypeDatetime},
		"price":       {Type: schema.TypeDecimal, Length: new(10), Precision: new(2)},
		"published":   {Type: schema.TypeBoolean, Default: "0"},
	} {
		got := mysqlColumn(t, a, "t", name)
		if got.Type != want.Type || !samePtr(got.Length, want.Length) || !samePtr(got.Precision, want.Precision) || got.Default != want.Default {
			t.Errorf("%s = %+v, want %+v", name, got, want)
		}
	}
}

func samePtr(a, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Migrations recorded on MySQL read back in version order, as on SQLite.
func TestMysqlAdapterVersionLog(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	testTime := time.Date(2024, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, v := range []int64{20240201000000, 20240101000000} {
		if err := a.Migrated(ctx, v, "M"+strings.Repeat("x", 120), migrations.DirectionUp, testTime, testTime); err != nil {
			t.Fatal(err)
		}
	}
	log, err := a.VersionLog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Version != 20240101000000 || len(log[0].MigrationName) != 100 || log[0].Breakpoint {
		t.Fatalf("VersionLog() = %+v", log)
	}
	if err := a.Migrated(ctx, 20240101000000, "", migrations.DirectionDown, testTime, testTime); err != nil {
		t.Fatal(err)
	}
	if log, err = a.VersionLog(ctx); err != nil || len(log) != 1 {
		t.Fatalf("after down: %+v, %v", log, err)
	}
}
