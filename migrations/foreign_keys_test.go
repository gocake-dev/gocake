package migrations_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/migrations"
)

// mustFailDrop saves a drop of the foreign keys on columns and wants the
// plugin's "No foreign key on column(s)" error.
func mustFailDrop(t *testing.T, a migrations.Adapter, table string, columns []string, named string) {
	t.Helper()
	err := migrations.NewTable(table, nil, a).DropForeignKey(columns...).Save(context.Background())
	want := "No foreign key on column(s) `" + named + "` exists"
	if !errors.Is(err, migrations.ErrInvalidArgument) || !strings.Contains(err.Error(), want) {
		t.Fatalf("drop on %v: err = %v, want %q", columns, err, want)
	}
}

// refTableWithKey makes ref_table and a table `table` whose ref_table_id
// references its id, the plugin's usual fixture.
func refTableWithKey(t *testing.T, a migrations.Adapter, fk *migrations.ForeignKey) *migrations.Table {
	t.Helper()
	mustSave(t, migrations.NewTable("ref_table", nil, a).AddColumn("field1", migrations.TypeString, nil))
	table := migrations.NewTable("table", nil, a).AddColumn("ref_table_id", migrations.TypeInteger, nil)
	if fk != nil {
		table.AddForeignKeyObject(fk)
	} else {
		table.AddForeignKey([]string{"ref_table_id"}, "ref_table", []string{"id"}, nil)
	}
	mustSave(t, table)
	return table
}

func namedKey(name string, columns []string, refColumns []string) *migrations.ForeignKey {
	ref, _ := migrations.NewTableDef("ref_table", nil)
	return migrations.NewForeignKey().SetName(name).SetColumns(columns...).SetReferencedTable(ref).SetReferencedColumns(refColumns...)
}

// multiColumnFixture makes ref_table with field1 and field2 and unique
// indexes the keys can reference, and `table` with the given keys.
func multiColumnFixture(t *testing.T, a migrations.Adapter, keys ...*migrations.ForeignKey) {
	t.Helper()
	mustSave(t, migrations.NewTable("ref_table", nil, a).
		AddColumn("field1", migrations.TypeString, migrations.Options{"limit": 8}).
		AddColumn("field2", migrations.TypeString, migrations.Options{"limit": 8}).
		AddIndex([]string{"id", "field1"}, migrations.Options{"unique": true}).
		AddIndex([]string{"field1", "id"}, migrations.Options{"unique": true}).
		AddIndex([]string{"id", "field1", "field2"}, migrations.Options{"unique": true}))
	table := migrations.NewTable("table", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddColumn("ref_table_field1", migrations.TypeString, migrations.Options{"limit": 8}).
		AddColumn("ref_table_field2", migrations.TypeString, migrations.Options{"limit": 8})
	for _, k := range keys {
		table.AddForeignKeyObject(k)
	}
	mustSave(t, table)
}

// dropKeysOnMultipleColumns checks that a drop by columns takes only the
// keys on exactly those columns, in that order.
func dropKeysOnMultipleColumns(t *testing.T, a migrations.Adapter) {
	t.Helper()
	ctx := context.Background()
	multiColumnFixture(t, a,
		namedKey("", []string{"ref_table_id", "ref_table_field1"}, []string{"id", "field1"}),
		namedKey("", []string{"ref_table_field1", "ref_table_id"}, []string{"field1", "id"}),
		namedKey("", []string{"ref_table_id", "ref_table_field1", "ref_table_field2"}, []string{"id", "field1", "field2"}))
	has := func(columns ...string) bool {
		ok, err := a.HasForeignKey(ctx, "table", columns, "")
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !has("ref_table_id", "ref_table_field1") {
		t.Fatal("key (id, field1) missing")
	}
	mustSave(t, migrations.NewTable("table", nil, a).DropForeignKey("ref_table_id", "ref_table_field1"))
	if has("ref_table_id", "ref_table_field1") {
		t.Fatal("key (id, field1) not dropped")
	}
	if !has("ref_table_id", "ref_table_field1", "ref_table_field2") || !has("ref_table_field1", "ref_table_id") {
		t.Fatal("a drop must only take keys on exactly the given columns, in that order")
	}
	mustSave(t, migrations.NewTable("table", nil, a).DropForeignKey("ref_table_field1", "ref_table_id"))
	if has("ref_table_field1", "ref_table_id") {
		t.Fatal("key (field1, id) not dropped")
	}
}

// dropIdenticalKeys checks that a drop by columns takes every key on them.
func dropIdenticalKeys(t *testing.T, a migrations.Adapter) {
	t.Helper()
	ctx := context.Background()
	columns, refs := []string{"ref_table_id", "ref_table_field1"}, []string{"id", "field1"}
	multiColumnFixture(t, a, namedKey("ref_table_fk_1", columns, refs), namedKey("ref_table_fk_2", columns, refs))
	check := func(want bool) {
		t.Helper()
		ok, err := a.HasForeignKey(ctx, "table", columns, "")
		mustHave(t, want, ok, err, "HasForeignKey columns")
		for _, name := range []string{"ref_table_fk_1", "ref_table_fk_2"} {
			ok, err := a.HasForeignKey(ctx, "table", nil, name)
			mustHave(t, want, ok, err, "HasForeignKey "+name)
		}
	}
	check(true)
	mustSave(t, migrations.NewTable("table", nil, a).DropForeignKey(columns...))
	check(false)
}

// A foreign key added to a new or an existing table is found by its
// columns, also as `database.table`; a key with NO_ACTION rules lands in
// information_schema pointing at the referenced table.
//
// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testAddForeignKey, Migrations/Db/Adapter/MysqlAdapterTest::testAddForeignKeyForTableWithSignedPK, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithForeignKeys, Migrations/Db/Adapter/MysqlAdapterTest::testHasForeignKeyAsString, Migrations/Db/Adapter/MysqlAdapterTest::testsHasForeignKeyWithSchemaDotTableName
func TestMysqlAdapterAddForeignKey(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	table := refTableWithKey(t, a, nil)
	ok, err := table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, true, ok, err, "HasForeignKey")
	ok, err = table.HasForeignKey(ctx, "ref_table_id2")
	mustHave(t, false, ok, err, "HasForeignKey ref_table_id2")
	db := a.Connection().Driver().Config().Database
	ok, err = a.HasForeignKey(ctx, db+".table", []string{"ref_table_id"}, "")
	mustHave(t, true, ok, err, "HasForeignKey db.table")
	ok, err = a.HasForeignKey(ctx, db+".table", []string{"ref_table_id2"}, "")
	mustHave(t, false, ok, err, "HasForeignKey db.table ref_table_id2")

	mustSave(t, migrations.NewTable("ntable_tag", nil, a).AddColumn("realname", migrations.TypeString, nil))
	mustSave(t, migrations.NewTable("ntable", nil, a).
		AddColumn("realname", migrations.TypeString, nil).
		AddColumn("tag_id", migrations.TypeInteger, nil).
		AddForeignKey([]string{"tag_id"}, "ntable_tag", []string{"id"}, migrations.Options{"delete": "NO_ACTION", "update": "NO_ACTION"}))
	ok, err = a.HasColumn(ctx, "ntable", "realname")
	mustHave(t, true, ok, err, "HasColumn realname")
	rows := fetchRows(t, a, `SELECT TABLE_NAME, COLUMN_NAME, REFERENCED_TABLE_NAME, REFERENCED_COLUMN_NAME
		FROM INFORMATION_SCHEMA.KEY_COLUMN_USAGE WHERE TABLE_SCHEMA = ? AND REFERENCED_TABLE_NAME = 'ntable_tag'`, db)
	if len(rows) != 1 || rows[0]["TABLE_NAME"].String != "ntable" || rows[0]["COLUMN_NAME"].String != "tag_id" ||
		rows[0]["REFERENCED_COLUMN_NAME"].String != "id" {
		t.Fatalf("key_column_usage = %v", rows)
	}
	rules := fetchRows(t, a, `SELECT UPDATE_RULE, DELETE_RULE FROM INFORMATION_SCHEMA.REFERENTIAL_CONSTRAINTS
		WHERE CONSTRAINT_SCHEMA = ? AND TABLE_NAME = 'ntable'`, db)
	if len(rules) != 1 || rules[0]["UPDATE_RULE"].String != "NO ACTION" || rules[0]["DELETE_RULE"].String != "NO ACTION" {
		t.Fatalf("referential_constraints = %v", rules)
	}
}

// A named key is found by its name (exactly) and dropped by it.
//
// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testHasNamedForeignKey, Migrations/Db/Adapter/MysqlAdapterTest::testHasForeignKeyWithConstraintForTableWithSignedPK, Migrations/Db/Adapter/MysqlAdapterTest::testDropForeignKeyByName
func TestMysqlAdapterNamedForeignKey(t *testing.T) {
	namedForeignKey(t, mysqlAdapter(t))
}

func namedForeignKey(t *testing.T, a migrations.Adapter) {
	t.Helper()
	ctx := context.Background()
	table := refTableWithKey(t, a, namedKey("my_constraint", []string{"ref_table_id"}, []string{"id"}))
	for _, columns := range [][]string{{"ref_table_id"}, nil} {
		ok, err := a.HasForeignKey(ctx, "table", columns, "my_constraint")
		mustHave(t, true, ok, err, "HasForeignKey my_constraint")
		ok, err = a.HasForeignKey(ctx, "table", columns, "my_constraint2")
		mustHave(t, false, ok, err, "HasForeignKey my_constraint2")
	}
	ok, err := table.HasForeignKeyByName(ctx, "my_constraint")
	mustHave(t, true, ok, err, "Table.HasForeignKeyByName")
	mustSave(t, table.DropForeignKeyByName("my_constraint"))
	ok, err = table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, false, ok, err, "HasForeignKey after drop")
}

// Dropping by columns compares them case-insensitively on MySQL, and
// columns no key has exactly, in order, are an error naming them.
//
// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testDropForeignKey, Migrations/Db/Adapter/MysqlAdapterTest::testDropForeignKeyAsString, Migrations/Db/Adapter/MysqlAdapterTest::testDropForeignKeyForTableWithSignedPK, Migrations/Db/Adapter/MysqlAdapterTest::testDropForeignKeyCaseInsensitivity, Migrations/Db/Adapter/MysqlAdapterTest::testDropForeignKeyByNonExistentKeyColumns
func TestMysqlAdapterDropForeignKey(t *testing.T) {
	ctx := context.Background()
	a := mysqlAdapter(t)
	table := refTableWithKey(t, a, nil)
	mustSave(t, table.DropForeignKey("ref_table_id"))
	ok, err := table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, false, ok, err, "HasForeignKey after drop")
	mustSave(t, table.AddForeignKey([]string{"ref_table_id"}, "ref_table", nil, nil))
	mustSave(t, table.DropForeignKey("REF_TABLE_ID"))
	ok, err = table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, false, ok, err, "HasForeignKey after upper-case drop")

	mustSave(t, migrations.NewTable("ref2", nil, a).AddColumn("field1", migrations.TypeString, migrations.Options{"limit": 8}).AddIndex([]string{"id", "field1"}, nil))
	mustSave(t, migrations.NewTable("t2", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddColumn("ref_table_field1", migrations.TypeString, migrations.Options{"limit": 8}).
		AddForeignKey([]string{"ref_table_id", "ref_table_field1"}, "ref2", []string{"id", "field1"}, nil))
	for _, columns := range [][]string{{"ref_table_id"}, {"ref_table_field1"}, {"ref_table_field1", "ref_table_id"}, {"non_existent_column"}} {
		mustFailDrop(t, a, "t2", columns, strings.Join(columns, ", "))
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testDropForeignKeyWithMultipleColumns, Migrations/Db/Adapter/MysqlAdapterTest::testDropForeignKeyWithIdenticalMultipleColumns
//
// A drop by columns takes every key on exactly those columns and no other.
func TestMysqlAdapterDropForeignKeyWithMultipleColumns(t *testing.T) {
	dropKeysOnMultipleColumns(t, mysqlAdapter(t))
	dropIdenticalKeys(t, mysqlAdapter(t))
}

type keyCase struct {
	def     string
	columns []string
	want    bool
}

// hasForeignKeyCases are the plugin's provideForeignKeysToCheck with the
// identifier quote q; caseSensitive gives PostgreSQL's two answers that
// differ from MySQL's.
func hasForeignKeyCases(q string, caseSensitive bool) []keyCase {
	return []keyCase{
		{"create table t(a int)", []string{"a"}, false},
		{"create table t(a int)", []string{}, false},
		{"create table t(a int primary key)", []string{"a"}, false},
		{"create table t(a int, foreign key (a) references other(a))", []string{"a"}, true},
		{"create table t(a int, foreign key (a) references other(b))", []string{"a"}, true},
		{"create table t(a int, foreign key (a) references other(b))", []string{"a", "a"}, false},
		{"create table t(a int, foreign key(a) references other(a))", []string{"a"}, true},
		{"create table t(a int, b int, foreign key(a,b) references other(a,b))", []string{"a"}, false},
		{"create table t(a int, b int, foreign key(a,b) references other(a,b))", []string{"a", "b"}, true},
		{"create table t(a int, b int, foreign key(a,b) references other(a,b))", []string{"b", "a"}, false},
		{"create table t(a int, " + q + "B" + q + " int, foreign key(a," + q + "B" + q + ") references other(a,b))", []string{"a", "b"}, !caseSensitive},
		{"create table t(a int, b int, foreign key(a,b) references other(a,b))", []string{"a", "B"}, !caseSensitive},
		{"create table t(a int, b int, c int, foreign key(a,b,c) references other(a,b,c))", []string{"a", "b"}, false},
		{"create table t(a int, foreign key(a) references other(a))", []string{"a", "b"}, false},
		{"create table t(a int, b int, foreign key(a) references other(a), foreign key(b) references other(b))", []string{"a", "b"}, false},
		{"create table t(" + q + "0" + q + " int, foreign key(" + q + "0" + q + ") references other(a))", []string{"0"}, true},
		{"create table t(" + q + "0" + q + " int, foreign key(" + q + "0" + q + ") references other(a))", []string{"0e0"}, false},
		{"create table t(" + q + "0e0" + q + " int, foreign key(" + q + "0e0" + q + ") references other(a))", []string{"0"}, false},
	}
}

func checkHasForeignKeyCases(t *testing.T, a migrations.Adapter, other string, cases []keyCase) {
	t.Helper()
	ctx := context.Background()
	conn := a.Connection()
	if _, err := conn.Execute(ctx, other); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		if _, err := conn.Execute(ctx, c.def); err != nil {
			t.Fatalf("%s: %v", c.def, err)
		}
		ok, err := a.HasForeignKey(ctx, "t", c.columns, "")
		mustHave(t, c.want, ok, err, c.def+" "+strings.Join(c.columns, ","))
		if _, err := conn.Execute(ctx, "DROP TABLE t"); err != nil {
			t.Fatal(err)
		}
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testHasForeignKey
//
// HasForeignKey wants a key on exactly the columns, in order, compared
// case-insensitively, and never mistakes "0" for "0e0".
func TestMysqlAdapterHasForeignKey(t *testing.T) {
	checkHasForeignKeyCases(t, mysqlAdapter(t),
		"CREATE TABLE other(a int, b int, c int, key(a), key(b), key(a,b), key(a,b,c))", hasForeignKeyCases("`", false))
}

// PostgreSQL names a key `<table>_<columns>_fkey` unless told otherwise,
// writes the deferrable mode, and quotes columns named like keywords.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddForeignKey, Migrations/Db/Adapter/PostgresAdapterTest::testAddForeignKeyDeferrable, Migrations/Db/Adapter/PostgresAdapterTest::testForeignKeysAreProperlyEscaped, Migrations/Db/Adapter/PostgresAdapterTest::testHasNamedForeignKey, Migrations/Db/Adapter/PostgresAdapterTest::testDropForeignKeyByName
func TestPostgresAdapterAddForeignKey(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	table := refTableWithKey(t, a, nil)
	ok, err := table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, true, ok, err, "HasForeignKey")
	ok, err = table.HasForeignKeyByName(ctx, "table_ref_table_id_fkey")
	mustHave(t, true, ok, err, "HasForeignKeyByName default name")

	mustSave(t, migrations.NewTable("deferred", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddForeignKey([]string{"ref_table_id"}, "ref_table", []string{"id"}, migrations.Options{"deferrable": "DEFERRED"}))
	dialect, err := schema.NewPostgresDialect(a.Connection())
	if err != nil {
		t.Fatal(err)
	}
	keys, err := dialect.DescribeForeignKeys(ctx, "deferred")
	if err != nil {
		t.Fatal(err)
	}
	if len(keys) != 1 || keys[0].Deferrable != schema.Deferred {
		t.Fatalf("keys = %+v", keys)
	}

	mustSave(t, migrations.NewTable("users", migrations.Options{"id": "user"}, a))
	sessions := migrations.NewTable("sessions", migrations.Options{"id": "session"}, a).
		AddColumn("user", migrations.TypeInteger, nil).
		AddForeignKey([]string{"user"}, "users", []string{"user"}, nil)
	if err := sessions.Create(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = sessions.HasForeignKey(ctx, "user")
	mustHave(t, true, ok, err, "HasForeignKey user")

	t.Run("named", func(t *testing.T) { namedForeignKey(t, postgresAdapter(t)) })
}

// Keys between tables of other schemas are created, found and dropped
// with the schema-qualified names.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddForeignKeyWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testDropForeignKeyWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testForeignKeysAreProperlyEscapedWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testForeignKeysAreProperlyEscapedWithSchema2
func TestPostgresAdapterForeignKeysWithSchema(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	for _, s := range []string{"schema1", "schema2"} {
		if err := a.CreateSchema(ctx, s); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = a.DropSchema(context.Background(), s) })
	}
	mustSave(t, migrations.NewTable("schema1.ref_table", nil, a).AddColumn("field1", migrations.TypeString, nil))
	table := migrations.NewTable("schema2.table", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddForeignKey([]string{"ref_table_id"}, "schema1.ref_table", []string{"id"}, nil)
	mustSave(t, table)
	ok, err := table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, true, ok, err, "HasForeignKey schema2.table")
	mustSave(t, table.DropForeignKey("ref_table_id"))
	ok, err = table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, false, ok, err, "HasForeignKey after drop")

	for _, sessionsSchema := range []string{"schema1", "schema2"} {
		users := "schema1.users_" + sessionsSchema
		if err := migrations.NewTable(users, migrations.Options{"id": "user"}, a).Create(ctx); err != nil {
			t.Fatal(err)
		}
		sessions := migrations.NewTable(sessionsSchema+".sessions", migrations.Options{"id": "session"}, a).
			AddColumn("user", migrations.TypeInteger, nil).
			AddForeignKey([]string{"user"}, users, []string{"user"}, nil)
		if err := sessions.Create(ctx); err != nil {
			t.Fatal(err)
		}
		ok, err := sessions.HasForeignKey(ctx, "user")
		mustHave(t, true, ok, err, "HasForeignKey "+sessionsSchema+".sessions")
	}
}

// PostgreSQL compares columns case-sensitively, a drop by columns no key
// has is an error, and dropping a key leaves a primary key on its column.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testDropForeignKey, Migrations/Db/Adapter/PostgresAdapterTest::testDropForeignKeyByNonExistentKeyColumns, Migrations/Db/Adapter/PostgresAdapterTest::testDropForeignKeyCaseSensitivity, Migrations/Db/Adapter/PostgresAdapterTest::testDropForeignKeyNotDroppingPrimaryKey
func TestPostgresAdapterDropForeignKey(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	table := refTableWithKey(t, a, nil)
	mustSave(t, table.DropForeignKey("ref_table_id"))
	ok, err := table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, false, ok, err, "HasForeignKey after drop")

	mustSave(t, migrations.NewTable("upper", nil, a).
		AddColumn("REF_TABLE_ID", migrations.TypeInteger, nil).
		AddForeignKey([]string{"REF_TABLE_ID"}, "ref_table", []string{"id"}, nil))
	ok, err = a.HasForeignKey(ctx, "upper", []string{"REF_TABLE_ID"}, "")
	mustHave(t, true, ok, err, "HasForeignKey REF_TABLE_ID")
	mustFailDrop(t, a, "upper", []string{"ref_table_id"}, "ref_table_id")

	mustSave(t, migrations.NewTable("ref2", nil, a).AddColumn("field1", migrations.TypeString, nil).AddIndex([]string{"id", "field1"}, migrations.Options{"unique": true}))
	mustSave(t, migrations.NewTable("t2", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddColumn("ref_table_field1", migrations.TypeString, nil).
		AddForeignKey([]string{"ref_table_id", "ref_table_field1"}, "ref2", []string{"id", "field1"}, nil))
	for _, columns := range [][]string{{"ref_table_id"}, {"ref_table_field1"}, {"ref_table_field1", "ref_table_id"}, {"non_existent_column"}} {
		mustFailDrop(t, a, "t2", columns, strings.Join(columns, ", "))
	}

	pk := migrations.NewTable("pk", migrations.Options{"id": false, "primary_key": []string{"ref_table_id"}}, a).
		AddColumn("ref_table_id", migrations.TypeInteger, migrations.Options{"null": false}).
		AddForeignKey([]string{"ref_table_id"}, "ref_table", []string{"id"}, nil)
	mustSave(t, pk)
	mustSave(t, pk.DropForeignKey("ref_table_id"))
	ok, err = a.HasIndexByName(ctx, "pk", "pk_pkey")
	mustHave(t, true, ok, err, "HasIndexByName pk_pkey")
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testDropForeignKeyWithMultipleColumns, Migrations/Db/Adapter/PostgresAdapterTest::testDropForeignKeyWithIdenticalMultipleColumns
//
// A drop by columns takes every key on exactly those columns and no other.
func TestPostgresAdapterDropForeignKeyWithMultipleColumns(t *testing.T) {
	dropKeysOnMultipleColumns(t, postgresAdapter(t))
	dropIdenticalKeys(t, postgresAdapter(t))
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testHasForeignKey
//
// HasForeignKey wants a key on exactly the columns, in order, compared
// case-sensitively on PostgreSQL.
func TestPostgresAdapterHasForeignKey(t *testing.T) {
	checkHasForeignKeyCases(t, postgresAdapter(t),
		"CREATE TABLE other(a int, b int, c int, unique(a), unique(b), unique(a,b), unique(a,b,c))", hasForeignKeyCases(`"`, true))
}

// The builder records a foreign key as an AddForeignKey action carrying
// the referenced table and columns, its rules and its name, whether it was
// given as arguments, as options (the plugin's deprecated
// addForeignKeyWithName) or as an object.
//
// Ports: Migrations/Db/Table/TableTest::testAddForeignKeyPositionalParameters, Migrations/Db/Table/TableTest::testAddForeignKeyWithObject, Migrations/Db/Table/TableTest::testAddForeignKeyWithNamePositionalParameters, Migrations/Db/Table/TableTest::testAddForeignKeyWithNameObject
func TestTableAddForeignKeyActions(t *testing.T) {
	a := sqliteAdapter(t)
	users, _ := migrations.NewTableDef("users", nil)
	object := migrations.NewForeignKey().SetColumns("user_id").SetReferencedTable(users).SetReferencedColumns("id").SetName("fk_user_id")
	if err := object.SetOnDelete("CASCADE"); err != nil {
		t.Fatal(err)
	}
	if err := object.SetOnUpdate("CASCADE"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []*migrations.Table{
		migrations.NewTable("ntable", nil, a).AddForeignKey([]string{"user_id"}, "users", []string{"id"},
			migrations.Options{"delete": "CASCADE", "update": "CASCADE", "name": "fk_user_id"}),
		migrations.NewTable("ntable", nil, a).AddForeignKey([]string{"user_id"}, "users", nil,
			migrations.Options{"delete": "CASCADE", "update": "CASCADE", "constraint": "fk_user_id"}),
		migrations.NewTable("ntable", nil, a).AddForeignKeyObject(object),
	} {
		if table.Err() != nil {
			t.Fatal(table.Err())
		}
		actions := table.Actions()
		if len(actions) != 1 || actions[0].Kind != migrations.ActionAddForeignKey || actions[0].Table.Name() != "ntable" {
			t.Fatalf("actions = %+v", actions)
		}
		key := actions[0].ForeignKey
		if key.ReferencedTable().Name() != "users" || !slices.Equal(key.ReferencedColumns(), []string{"id"}) ||
			!slices.Equal(key.Columns(), []string{"user_id"}) || key.Name() != "fk_user_id" ||
			key.OnDelete() != migrations.Cascade || key.OnUpdate() != migrations.Cascade {
			t.Fatalf("key = %+v", key)
		}
	}
	if err := migrations.NewTable("ntable", nil, a).AddForeignKey([]string{"user_id"}, "", nil, nil).Err(); !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("no referenced table: err = %v", err)
	}
	if err := migrations.NewTable("ntable", nil, a).AddForeignKey([]string{"user_id"}, "users", nil, migrations.Options{"delete": "explode"}).Err(); !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("bad action: err = %v", err)
	}
}

// One save that drops a key, drops the index on its columns and adds a key
// on them again runs the index drop after the key's drop and the new key
// after both, as the plugin's plan resolves the conflict; MySQL refuses to
// drop an index a key still needs.
func TestTableSaveOrdersForeignKeyChanges(t *testing.T) {
	ctx := context.Background()
	for _, a := range []migrations.Adapter{mysqlAdapter(t), postgresAdapter(t)} {
		mustSave(t, migrations.NewTable("parent", nil, a))
		mustSave(t, migrations.NewTable("child", nil, a).
			AddColumn("parent_id", migrations.TypeInteger, nil).
			AddIndex([]string{"parent_id"}, migrations.Options{"name": "child_parent"}).
			AddForeignKey([]string{"parent_id"}, "parent", nil, migrations.Options{"name": "child_parent_fk"}))
		mustSave(t, migrations.NewTable("child", nil, a).
			AddForeignKey([]string{"parent_id"}, "parent", nil, migrations.Options{"name": "child_parent_fk2", "delete": "CASCADE"}).
			RemoveIndex("parent_id").
			DropForeignKey("parent_id"))
		ok, err := a.HasForeignKey(ctx, "child", nil, "child_parent_fk")
		mustHave(t, false, ok, err, "old key")
		ok, err = a.HasForeignKey(ctx, "child", nil, "child_parent_fk2")
		mustHave(t, true, ok, err, "new key")
		ok, err = a.HasIndexByName(ctx, "child", "child_parent")
		mustHave(t, false, ok, err, "dropped index")
	}
}

// Dropping a key by its name and adding one under the same name in one
// save (to change its actions) runs the add in a second ALTER: MySQL
// refuses a duplicate constraint name within one statement. The plugin
// splits only on equal columns; gocake also splits on an equal name.
func TestTableSaveReplacesForeignKeyByName(t *testing.T) {
	ctx := context.Background()
	for _, a := range []migrations.Adapter{mysqlAdapter(t), postgresAdapter(t)} {
		mustSave(t, migrations.NewTable("parent", nil, a))
		mustSave(t, migrations.NewTable("child", nil, a).
			AddColumn("parent_id", migrations.TypeInteger, nil).
			AddForeignKey([]string{"parent_id"}, "parent", nil, migrations.Options{"name": "child_parent_fk"}))
		mustSave(t, migrations.NewTable("child", nil, a).
			DropForeignKeyByName("child_parent_fk").
			AddForeignKey([]string{"parent_id"}, "parent", nil, migrations.Options{"name": "child_parent_fk", "delete": "CASCADE"}))
		ok, err := a.HasForeignKey(ctx, "child", nil, "child_parent_fk")
		mustHave(t, true, ok, err, "replaced key")
	}
}

// A Change migration that adds a foreign key is reverted by dropping it.
//
// Ports: Migrations/Db/Adapter/RecordingAdapterTest::testRecordingAdapterCanInvertAddForeignKey
func TestRecordingAdapterInvertsAddForeignKey(t *testing.T) {
	ctx := context.Background()
	for _, real := range []migrations.Adapter{mysqlAdapter(t), postgresAdapter(t)} {
		mustSave(t, migrations.NewTable("refTable", nil, real))
		mustSave(t, migrations.NewTable("atable", nil, real).AddColumn("ref_table_id", migrations.TypeInteger, nil))
		recorder := migrations.NewRecordingAdapter(real)
		change := func(a migrations.Adapter) {
			mustSave(t, migrations.NewTable("atable", nil, a).AddForeignKey([]string{"ref_table_id"}, "refTable", nil, nil))
		}
		change(recorder)
		inverted, err := recorder.InvertedCommands()
		if err != nil {
			t.Fatal(err)
		}
		if len(inverted) != 1 || inverted[0].Kind != migrations.ActionDropForeignKey || inverted[0].Table.Name() != "atable" ||
			!slices.Equal(inverted[0].ForeignKey.Columns(), []string{"ref_table_id"}) {
			t.Fatalf("inverted = %+v", inverted)
		}
		change(real)
		ok, err := real.HasForeignKey(ctx, "atable", []string{"ref_table_id"}, "")
		mustHave(t, true, ok, err, "key added")
		if err := recorder.ExecuteInvertedCommands(ctx); err != nil {
			t.Fatal(err)
		}
		ok, err = real.HasForeignKey(ctx, "atable", []string{"ref_table_id"}, "")
		mustHave(t, false, ok, err, "key dropped by the inverse")
	}
}
