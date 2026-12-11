package migrations_test

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// fetchRows reads every row of a query by column name.
func fetchRows(t *testing.T, a migrations.Adapter, query string, args ...any) []map[string]sql.NullString {
	t.Helper()
	return fetchRowsCtx(context.Background(), t, a, query, args...)
}

// fetchRowsCtx is fetchRows through ctx, inside a transaction or session.
func fetchRowsCtx(ctx context.Context, t *testing.T, a migrations.Adapter, query string, args ...any) []map[string]sql.NullString {
	t.Helper()
	rows, err := a.Connection().Query(ctx, query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	names := rows.Columns()
	var out []map[string]sql.NullString
	for rows.Next() {
		values := make([]sql.NullString, len(names))
		dest := make([]any, len(names))
		for i := range values {
			dest[i] = &values[i]
		}
		if err := rows.Scan(dest...); err != nil {
			t.Fatal(err)
		}
		row := map[string]sql.NullString{}
		for i, n := range names {
			row[n] = values[i]
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func mustSave(t *testing.T, table *migrations.Table) {
	t.Helper()
	if err := table.Save(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func fieldNames(rows []map[string]sql.NullString) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r["Field"].String)
	}
	return out
}

// Adding columns to an existing table is what an AddXToY migration does;
// `after` and FIRST place the column, and comments and collations survive.
//
// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testAddColumn, Migrations/Db/Adapter/MysqlAdapterTest::testAddColumnFirst, Migrations/Db/Adapter/MysqlAdapterTest::testAddColumnWithComment, Migrations/Db/Adapter/MysqlAdapterTest::testAddStringColumnWithCustomCollation
func TestMysqlAdapterAddColumn(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	table := migrations.NewTable("table1", nil, a)
	mustSave(t, table)
	ok, err := table.HasColumn(ctx, "email")
	mustHave(t, false, ok, err, "HasColumn before")
	mustSave(t, table.AddColumn("email", migrations.TypeString, nil))
	ok, err = table.HasColumn(ctx, "email")
	mustHave(t, true, ok, err, "HasColumn after")
	mustSave(t, table.AddColumn("realname", migrations.TypeString, migrations.Options{"after": "id"}))
	if got := fieldNames(fetchRows(t, a, "SHOW COLUMNS FROM table1")); !slices.Equal(got, []string{"id", "realname", "email"}) {
		t.Fatalf("columns = %v", got)
	}
	mustSave(t, table.AddColumn("new_id", migrations.TypeInteger, migrations.Options{"after": migrations.MysqlFirst}))
	if got := fieldNames(fetchRows(t, a, "SHOW COLUMNS FROM table1")); got[0] != "new_id" {
		t.Fatalf("columns = %v", got)
	}

	mustSave(t, migrations.NewTable("table2", nil, a).
		AddColumn("column1", migrations.TypeString, migrations.Options{"comment": `Comments from "column1"`}))
	rows := fetchRows(t, a, "SHOW FULL COLUMNS FROM table2")
	if rows[1]["Field"].String != "column1" || rows[1]["Comment"].String != `Comments from "column1"` {
		t.Fatalf("row = %v", rows[1])
	}

	custom := migrations.NewTable("table_custom_collation", migrations.Options{"collation": "utf8mb4_unicode_ci"}, a)
	mustSave(t, custom)
	mustSave(t, custom.AddColumn("string_collation_default", migrations.TypeString, nil))
	mustSave(t, custom.AddColumn("string_collation_custom", migrations.TypeString, migrations.Options{"collation": "utf8mb4_unicode_ci"}))
	rows = fetchRows(t, a, "SHOW FULL COLUMNS FROM table_custom_collation")
	for _, r := range rows[1:] {
		if r["Collation"].String != "utf8mb4_unicode_ci" {
			t.Fatalf("%s collation = %q", r["Field"].String, r["Collation"].String)
		}
	}
}

// Defaults of added columns reach the database as the migration wrote them:
// booleans as 1/0, a Literal unquoted, zero and the empty string kept.
//
// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testAddColumnWithDefaultBoolean, Migrations/Db/Adapter/MysqlAdapterTest::testAddColumnWithDefaultEmptyString, Migrations/Db/Adapter/MysqlAdapterTest::testAddColumnWithDefaultLiteral, Migrations/Db/Adapter/MysqlAdapterTest::testAddColumnWithDefaultValue, Migrations/Db/Adapter/MysqlAdapterTest::testAddColumnWithDefaultZero
func TestMysqlAdapterAddColumnDefaults(t *testing.T) {
	a := mysqlAdapter(t)
	table := migrations.NewTable("table1", nil, a)
	mustSave(t, table)
	mustSave(t, table.
		AddColumn("default_true", migrations.TypeBoolean, migrations.Options{"default": true}).
		AddColumn("default_false", migrations.TypeBoolean, migrations.Options{"default": false}).
		AddColumn("default_null", migrations.TypeBoolean, migrations.Options{"default": nil, "null": true}).
		AddColumn("default_empty", migrations.TypeString, migrations.Options{"default": ""}).
		AddColumn("default_ts", migrations.TypeTimestamp, migrations.Options{"null": false, "default": migrations.Literal("CURRENT_TIMESTAMP")}).
		AddColumn("char_default", migrations.TypeString, migrations.Options{"null": false, "default": migrations.Literal(`"oh hi"`)}).
		AddColumn("default_test", migrations.TypeString, migrations.Options{"default": "test"}).
		AddColumn("default_zero", migrations.TypeInteger, migrations.Options{"default": 0}))
	defaults := map[string]sql.NullString{}
	for _, r := range fetchRows(t, a, "SHOW COLUMNS FROM table1") {
		defaults[r["Field"].String] = r["Default"]
	}
	for name, want := range map[string]string{"default_true": "1", "default_false": "0", "char_default": "oh hi", "default_test": "test", "default_zero": "0"} {
		if got := defaults[name]; !got.Valid || got.String != want {
			t.Errorf("%s default = %v, want %q", name, got, want)
		}
	}
	if defaults["default_null"].Valid {
		t.Errorf("default_null default = %v", defaults["default_null"])
	}
	if got := defaults["default_empty"].String; got != "" {
		t.Errorf("default_empty default = %q", got)
	}
	if got := defaults["default_ts"].String; got != "CURRENT_TIMESTAMP" && got != "current_timestamp()" {
		t.Errorf("default_ts default = %q", got)
	}
}

// Indexes are added to and dropped from existing tables by columns or by
// name; dropping an index by only some of its columns is refused and leaves
// it in place.
//
// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testAddIndex, Migrations/Db/Adapter/MysqlAdapterTest::testAddIndexWithLimit, Migrations/Db/Adapter/MysqlAdapterTest::testAddIndexWithSort, Migrations/Db/Adapter/MysqlAdapterTest::testDropIndex, Migrations/Db/Adapter/MysqlAdapterTest::testDropIndexByName
func TestMysqlAdapterIndexes(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	table := migrations.NewTable("table1", nil, a).AddColumn("email", migrations.TypeString, nil).AddColumn("username", migrations.TypeString, nil)
	mustSave(t, table)
	ok, err := table.HasIndex(ctx, "email")
	mustHave(t, false, ok, err, "HasIndex before")
	mustSave(t, table.AddIndex([]string{"email"}, migrations.Options{"limit": 50}))
	ok, err = table.HasIndex(ctx, "email")
	mustHave(t, true, ok, err, "HasIndex after")
	if got := queryString(t, a, "SELECT SUB_PART FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'table1' AND INDEX_NAME = 'email'"); got != "50" {
		t.Fatalf("SUB_PART = %q", got)
	}
	mustSave(t, table.AddIndex([]string{"email", "username"}, migrations.Options{
		"name": "table1_email_username", "order": map[string]string{"email": "DESC", "username": "ASC"}}))
	ok, err = table.HasIndexByName(ctx, "table1_email_username")
	mustHave(t, true, ok, err, "HasIndexByName")
	for column, want := range map[string]string{"email": "D", "username": "A"} {
		got := queryString(t, a, "SELECT Collation FROM information_schema.STATISTICS WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'table1' AND INDEX_NAME = 'table1_email_username' AND COLUMN_NAME = ?", column)
		if got != want {
			t.Errorf("%s collation = %q, want %q", column, got, want)
		}
	}

	for i, tc := range []struct {
		columns []string
		options migrations.Options
		drop    []string
		dropped bool
	}{
		{[]string{"email"}, nil, []string{"email"}, true},
		{[]string{"fname", "lname"}, nil, []string{"fname", "lname"}, true},
		{[]string{"email"}, migrations.Options{"name": "someindexname"}, []string{"email"}, true},
		{[]string{"fname", "lname"}, migrations.Options{"name": "multiname"}, []string{"fname", "lname"}, true},
		{[]string{"fname", "lname"}, nil, []string{"fname"}, false},
		{[]string{"fname", "lname"}, migrations.Options{"name": "multiname"}, []string{"fname"}, false},
	} {
		tb := migrations.NewTable("drop"+string(rune('a'+i)), nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeString, nil)
		}
		mustSave(t, tb.AddIndex(tc.columns, tc.options))
		ok, err := tb.HasIndex(ctx, tc.columns...)
		mustHave(t, true, ok, err, "HasIndex before drop")
		err = tb.RemoveIndex(tc.drop...).Save(ctx)
		if tc.dropped && err != nil {
			t.Fatal(err)
		}
		if !tc.dropped && !errors.Is(err, migrations.ErrInvalidArgument) {
			t.Fatalf("dropping by %v: err = %v, want ErrInvalidArgument", tc.drop, err)
		}
		ok, err = tb.HasIndex(ctx, tc.columns...)
		mustHave(t, !tc.dropped, ok, err, "HasIndex after drop")
	}

	for _, tc := range []struct {
		table, name string
		columns     []string
	}{{"byname1", "myemailindex", []string{"email"}}, {"byname2", "twocolumnindex", []string{"fname", "lname"}}} {
		tb := migrations.NewTable(tc.table, nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeString, nil)
		}
		mustSave(t, tb.AddIndex(tc.columns, migrations.Options{"name": tc.name}))
		mustSave(t, tb.RemoveIndexByName(tc.name))
		ok, err := tb.HasIndex(ctx, tc.columns...)
		mustHave(t, false, ok, err, "HasIndex after drop by name")
	}
}

// Changing a column keeps or renames it and sets its new default, NULL or
// enum values, which an AlterXOnY migration relies on.
//
// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testChangeColumn, Migrations/Db/Adapter/MysqlAdapterTest::testChangeColumnDefaultToNull, Migrations/Db/Adapter/MysqlAdapterTest::testChangeColumnDefaultToZero, Migrations/Db/Adapter/MysqlAdapterTest::testChangeColumnDefaultValue, Migrations/Db/Adapter/MysqlAdapterTest::testChangeColumnEnum
func TestMysqlAdapterChangeColumn(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	table := migrations.NewTable("t", nil, a).AddColumn("column1", migrations.TypeString, nil)
	mustSave(t, table)
	mustSave(t, table.ChangeColumn("column1", migrations.TypeString, nil))
	ok, err := a.HasColumn(ctx, "t", "column1")
	mustHave(t, true, ok, err, "HasColumn column1")
	mustSave(t, table.ChangeColumnObject("column1", migrations.NewColumn().SetName("column2").SetType(migrations.TypeString)))
	ok, err = a.HasColumn(ctx, "t", "column1")
	mustHave(t, false, ok, err, "HasColumn column1 after rename")
	ok, err = a.HasColumn(ctx, "t", "column2")
	mustHave(t, true, ok, err, "HasColumn column2")

	defaultOf := func(table string) sql.NullString {
		return fetchRows(t, a, "SHOW COLUMNS FROM "+table)[1]["Default"]
	}
	for i, tc := range []struct {
		typ     string
		before  migrations.Options
		after   migrations.Options
		want    string
		wantNil bool
	}{
		{migrations.TypeString, migrations.Options{"default": "test"}, migrations.Options{"default": nil}, "", true},
		{migrations.TypeInteger, nil, migrations.Options{"default": 0}, "0", false},
		{migrations.TypeString, migrations.Options{"default": "test"}, migrations.Options{"default": "test1"}, "test1", false},
	} {
		name := "d" + string(rune('a'+i))
		tb := migrations.NewTable(name, nil, a).AddColumn("column1", tc.typ, tc.before)
		mustSave(t, tb)
		mustSave(t, tb.ChangeColumn("column1", tc.typ, tc.after))
		got := defaultOf(name)
		if got.Valid == tc.wantNil || got.String != tc.want {
			t.Errorf("%v: default = %v, want %q (nil %v)", tc.after, got, tc.want, tc.wantNil)
		}
	}

	enum := migrations.NewTable("e", nil, a).AddColumn("column1", migrations.TypeString, nil)
	mustSave(t, enum)
	mustSave(t, enum.ChangeColumn("column1", migrations.TypeEnum, migrations.Options{"values": []string{"a", "b"}}))
	row := fetchRows(t, a, "SHOW COLUMNS FROM e")[1]
	if row["Default"].Valid || row["Type"].String != "enum('a','b')" {
		t.Fatalf("row = %v", row)
	}
}

// Renaming keeps the column's definition, its comment and a
// CURRENT_TIMESTAMP default; renaming a missing column is an error; removed
// columns are gone.
//
// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testRenameColumn, Migrations/Db/Adapter/MysqlAdapterTest::testRenameColumnPreserveComment, Migrations/Db/Adapter/MysqlAdapterTest::testRenameColumnWithDefaultGeneratedExtra, Migrations/Db/Adapter/MysqlAdapterTest::testRenamingANonExistentColumn, Migrations/Db/Adapter/MysqlAdapterTest::testDropColumn
func TestMysqlAdapterRenameAndRemoveColumn(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	table := migrations.NewTable("t", nil, a).AddColumn("column1", migrations.TypeString, migrations.Options{"comment": "comment1"})
	mustSave(t, table)
	mustSave(t, table.RenameColumn("column1", "column2"))
	ok, err := a.HasColumn(ctx, "t", "column1")
	mustHave(t, false, ok, err, "HasColumn column1")
	ok, err = a.HasColumn(ctx, "t", "column2")
	mustHave(t, true, ok, err, "HasColumn column2")
	if got := fetchRows(t, a, "SHOW FULL COLUMNS FROM t")[1]["Comment"].String; got != "comment1" {
		t.Fatalf("comment = %q", got)
	}

	err = table.RenameColumn("column1", "column3").Save(ctx)
	if !errors.Is(err, migrations.ErrInvalidArgument) || !strings.Contains(err.Error(), "the specified column doesn't exist: column1") {
		t.Fatalf("err = %v", err)
	}

	// A failed save keeps its pending changes, as in the plugin.
	table = migrations.NewTable("t", nil, a)
	mustSave(t, table.AddColumn("last_changed", migrations.TypeDatetime, migrations.Options{"default": "CURRENT_TIMESTAMP", "null": false}))
	mustSave(t, table.RenameColumn("last_changed", "last_changed2"))
	ok, err = a.HasColumn(ctx, "t", "last_changed2")
	mustHave(t, true, ok, err, "HasColumn last_changed2")
	if got := fetchRows(t, a, "SHOW COLUMNS FROM t")[2]["Default"].String; got != "CURRENT_TIMESTAMP" && got != "current_timestamp()" {
		t.Fatalf("default after rename = %q", got)
	}

	mustSave(t, table.RemoveColumn("column2"))
	ok, err = a.HasColumn(ctx, "t", "column2")
	mustHave(t, false, ok, err, "HasColumn after remove")
}

// Renaming a column keeps everything else about it: a byte-wise collation
// (a case-sensitive unique slug must not turn case-insensitive) and an
// expression default, which must stay an expression and not become the
// string 'uuid()' (REV-40).
func TestMysqlRenameColumnKeepsCollationAndExpressionDefault(t *testing.T) {
	a := mysqlAdapter(t)
	mustExec(t, a, "CREATE TABLE posts (id INT PRIMARY KEY, "+
		"slug VARCHAR(191) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL, "+
		"token CHAR(36) NOT NULL DEFAULT (uuid())) CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci")
	mustSave(t, migrations.NewTable("posts", nil, a).RenameColumn("slug", "permalink").RenameColumn("token", "uid"))

	rows := fetchRows(t, a, "SELECT COLUMN_NAME, COLLATION_NAME, CHARACTER_SET_NAME, COLUMN_DEFAULT FROM information_schema.COLUMNS "+
		"WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'posts' ORDER BY ORDINAL_POSITION")
	if len(rows) != 3 || rows[1]["COLUMN_NAME"].String != "permalink" || rows[2]["COLUMN_NAME"].String != "uid" {
		t.Fatalf("columns = %v", rows)
	}
	if got := rows[1]["COLLATION_NAME"].String; got != "utf8mb4_bin" {
		t.Errorf("collation after rename = %q, want utf8mb4_bin", got)
	}
	if got := strings.ToLower(rows[2]["COLUMN_DEFAULT"].String); got != "uuid()" {
		t.Errorf("default after rename = %q, want the expression uuid()", got)
	}
	mustExec(t, a, "INSERT INTO posts (id, permalink) VALUES (1, 'a'), (2, 'b')")
	uids := fetchRows(t, a, "SELECT uid FROM posts ORDER BY id")
	if len(uids) != 2 || len(uids[0]["uid"].String) != 36 || uids[0]["uid"].String == uids[1]["uid"].String {
		t.Errorf("uids = %v, want two different generated uuids", uids)
	}
}
