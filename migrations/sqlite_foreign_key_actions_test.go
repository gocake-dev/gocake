package migrations_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

// tableSQL reads the CREATE statement SQLite keeps for a table.
func tableSQL(t *testing.T, a migrations.Adapter, table string) string {
	t.Helper()
	rows := fetchRows(t, a, `SELECT sql FROM sqlite_master WHERE "type" = 'table' AND tbl_name = ?`, table)
	if len(rows) != 1 {
		t.Fatalf("table %s: %d rows in sqlite_master", table, len(rows))
	}
	return rows[0]["sql"].String
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAddForeignKey, Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithForeignKey, Migrations/Db/Adapter/SqliteAdapterTest::testChangeColumnWithForeignKey, Migrations/Db/Adapter/PhinxAdapterTest::testAddForeignKey, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithForeignKey, Migrations/Db/Adapter/PhinxAdapterTest::testChangeColumnWithForeignKey
//
// SQLite cannot add a constraint to a table, so a key declared with a new
// table, or added to an existing one, is written by copying the table; a
// later change of the key's column copies it again and must keep the key.
// (PhinxAdapter only forwards to the SQLite adapter.)
func TestSqliteAdapterAddForeignKey(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	table := refTableWithKey(t, a, nil)
	ok, err := a.HasTable(ctx, "table")
	mustHave(t, true, ok, err, "HasTable")
	ok, err = a.HasForeignKey(ctx, "table", []string{"ref_table_id"}, "")
	mustHave(t, true, ok, err, "HasForeignKey after create")

	another := migrations.NewTable("another_table", nil, a).AddColumn("ref_table_id", migrations.TypeInteger, nil)
	mustSave(t, another)
	mustSave(t, another.AddForeignKey([]string{"ref_table_id"}, "ref_table", []string{"id"}, nil))
	ok, err = another.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, true, ok, err, "HasForeignKey after adding to an existing table")

	mustSave(t, table.ChangeColumn("ref_table_id", migrations.TypeFloat, nil))
	ok, err = table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, true, ok, err, "HasForeignKey after changing the column")
	if sql := tableSQL(t, a, "table"); !strings.Contains(sql, `"ref_table_id" FLOAT`) {
		t.Fatalf("column not changed: %s", sql)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithIndexesAndForeignKey, Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithoutAutoIncrementingPrimaryKeyAndWithForeignKey, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithIndexesAndForeignKey, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithoutAutoIncrementingPrimaryKeyAndWithForeignKey
//
// Copying a new table to add its key keeps the indexes made with it, and
// the key is written with its name and rules as declared, also after a
// composite primary key clause.
func TestSqliteAdapterCreateTableWithIndexesAndForeignKey(t *testing.T) {
	ctx := context.Background()
	want := `CONSTRAINT "fk_master_id" FOREIGN KEY ("master_id") REFERENCES "tbl_master" ("id") ON DELETE NO ACTION ON UPDATE NO ACTION`
	rules := migrations.Options{"delete": "NO_ACTION", "update": "NO_ACTION", "constraint": "fk_master_id"}

	a := sqliteAdapter(t)
	if err := migrations.NewTable("tbl_master", nil, a).Create(ctx); err != nil {
		t.Fatal(err)
	}
	err := migrations.NewTable("tbl_child", nil, a).
		AddColumn("column1", migrations.TypeInteger, nil).
		AddColumn("column2", migrations.TypeInteger, nil).
		AddColumn("master_id", migrations.TypeInteger, nil).
		AddIndex([]string{"column2"}, nil).
		AddIndex([]string{"column1", "column2"}, migrations.Options{"unique": true, "name": "uq_tbl_child_column1_column2_ndx"}).
		AddForeignKey([]string{"master_id"}, "tbl_master", []string{"id"}, rules).
		Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	ok, err := a.HasIndex(ctx, "tbl_child", "column2")
	mustHave(t, true, ok, err, "HasIndex column2")
	ok, err = a.HasIndex(ctx, "tbl_child", "column1", "column2")
	mustHave(t, true, ok, err, "HasIndex column1, column2")
	ok, err = a.HasForeignKey(ctx, "tbl_child", []string{"master_id"}, "")
	mustHave(t, true, ok, err, "HasForeignKey")
	if sql := tableSQL(t, a, "tbl_child"); !strings.Contains(sql, want) {
		t.Fatalf("tbl_child = %s\nwant it to contain %s", sql, want)
	}

	b := sqliteAdapter(t)
	if err := migrations.NewTable("tbl_master", migrations.Options{"id": false, "primary_key": "id"}, b).
		AddColumn("id", migrations.TypeText, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("tbl_child", migrations.Options{"id": false, "primary_key": "master_id"}, b).
		AddColumn("master_id", migrations.TypeText, nil).
		AddForeignKey([]string{"master_id"}, "tbl_master", []string{"id"}, rules).
		Create(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = b.HasForeignKey(ctx, "tbl_child", []string{"master_id"}, "")
	mustHave(t, true, ok, err, "HasForeignKey without an id column")
	if sql := tableSQL(t, b, "tbl_child"); !strings.Contains(sql, want) {
		t.Fatalf("tbl_child = %s\nwant it to contain %s", sql, want)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testDropForeignKey, Migrations/Db/Adapter/SqliteAdapterTest::testDropForeignKeyCaseInsensitivity, Migrations/Db/Adapter/SqliteAdapterTest::testDropForeignKeyByNonExistentKeyColumns, Migrations/Db/Adapter/SqliteAdapterTest::testDropForeignKeyByName
//
// A drop by columns takes only the key on those columns, whatever their
// case; asking for a key that is not there names the columns; SQLite keys
// have no names to drop by.
func TestSqliteAdapterDropForeignKey(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	mustSave(t, migrations.NewTable("ref_table", nil, a).
		AddColumn("field1", migrations.TypeString, nil).
		AddIndex([]string{"field1"}, migrations.Options{"unique": true}))
	table := migrations.NewTable("another_table", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddColumn("ref_table_field", migrations.TypeString, nil).
		AddForeignKey([]string{"ref_table_id"}, "ref_table", []string{"id"}, nil).
		AddForeignKey([]string{"ref_table_field"}, "ref_table", []string{"field1"}, migrations.Options{"update": "CASCADE", "delete": "CASCADE"})
	mustSave(t, table)
	ok, err := table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, true, ok, err, "HasForeignKey ref_table_id")
	mustSave(t, table.DropForeignKey("REF_TABLE_ID"))
	ok, err = table.HasForeignKey(ctx, "ref_table_id")
	mustHave(t, false, ok, err, "HasForeignKey ref_table_id after the drop")
	ok, err = table.HasForeignKey(ctx, "ref_table_field")
	mustHave(t, true, ok, err, "HasForeignKey ref_table_field")
	mustSave(t, table.DropForeignKey("ref_table_field"))
	ok, err = table.HasForeignKey(ctx, "ref_table_field")
	mustHave(t, false, ok, err, "HasForeignKey ref_table_field after the drop")
	ok, err = table.Exists(ctx)
	mustHave(t, true, ok, err, "table exists")

	mustSave(t, migrations.NewTable("ref2", nil, a).
		AddColumn("field1", migrations.TypeString, nil).
		AddIndex([]string{"id", "field1"}, migrations.Options{"unique": true}))
	mustSave(t, migrations.NewTable("t2", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddColumn("ref_table_field1", migrations.TypeString, nil).
		AddForeignKey([]string{"ref_table_id", "ref_table_field1"}, "ref2", []string{"id", "field1"}, nil))
	for _, columns := range [][]string{{"ref_table_id"}, {"ref_table_field1"}, {"ref_table_field1", "ref_table_id"}, {"non_existent_column"}} {
		mustFailDrop(t, a, "t2", columns, strings.Join(columns, ", "))
	}

	mustSave(t, migrations.NewTable("named", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, migrations.Options{"signed": false}).
		AddForeignKeyObject(namedKey("my_constraint", []string{"ref_table_id"}, []string{"id"})))
	err = migrations.NewTable("named", nil, a).DropForeignKeyByName("my_constraint").Save(ctx)
	if !errors.Is(err, migrations.ErrNamedConstraint) || !strings.Contains(err.Error(), "my_constraint") {
		t.Fatalf("drop by name: err = %v", err)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testDropForeignKeyWithQuoteVariants, Migrations/Db/Adapter/SqliteAdapterTest::testDropForeignKeyWithMultipleColumns
//
// A table made by hand may write its keys with any quoting and spacing; a
// drop finds them all, and takes only keys on exactly the given columns
// in that order.
func TestSqliteAdapterDropForeignKeyVariants(t *testing.T) {
	ctx := context.Background()
	conn, err := database.Open("test", testdb.New(t, "sqlite")+"?foreign_keys=false")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewSqliteAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	mustSave(t, migrations.NewTable("ref_table", nil, a).
		AddColumn("field1", migrations.TypeString, nil).
		AddIndex([]string{"field1"}, migrations.Options{"unique": true}))
	mustExec(t, a, "CREATE TABLE `table` (\n"+
		"    `id` INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,\n"+
		"    ref_no_quotes INTEGER NOT NULL,\n"+
		"    ref_no_space INTEGER NOT NULL,\n"+
		"    ref_lots_of_space INTEGER NOT NULL,\n"+
		"    FOREIGN KEY (ref_no_quotes) REFERENCES `ref_table` (`id`),\n"+
		"    FOREIGN KEY(`ref_no_space`,`ref_no_space`)REFERENCES`ref_table`(`id`,`id`),\n"+
		"    foreign      KEY\n"+
		"        ( `ref_lots_of_space`\t\t,`ref_lots_of_space`    )\n"+
		"            REFErences   `ref_table`  (`id`    ,\t`id`)\n"+
		")")
	for _, columns := range [][]string{{"ref_no_quotes"}, {"ref_no_space", "ref_no_space"}, {"ref_lots_of_space", "ref_lots_of_space"}} {
		ok, err := a.HasForeignKey(ctx, "table", columns, "")
		mustHave(t, true, ok, err, "HasForeignKey "+strings.Join(columns, ","))
		mustSave(t, migrations.NewTable("table", nil, a).DropForeignKey(columns...))
		ok, err = a.HasForeignKey(ctx, "table", columns, "")
		mustHave(t, false, ok, err, "HasForeignKey after dropping "+strings.Join(columns, ","))
	}

	dropKeysOnMultipleColumns(t, sqliteAdapter(t))
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAddColumnTableWithConstraint
//
// Adding a column to a table that other tables reference, with foreign
// keys enforced, copies it without losing its rows (dropping the old
// table must not trip the children's keys), and the new column's default
// fills the rows.
func TestSqliteAddColumnTableWithConstraint(t *testing.T) {
	a := fkAdapter(t)
	roles := migrations.NewTable("constraint_roles", nil, a).AddColumn("name", migrations.TypeString, nil)
	mustSave(t, roles)
	mustSave(t, migrations.NewTable("constraint_users", nil, a).
		AddColumn("username", migrations.TypeString, nil).
		AddColumn("role_id", migrations.TypeInteger, migrations.Options{"null": false}).
		AddForeignKey([]string{"role_id"}, "constraint_roles", []string{"id"}, nil))
	mustExec(t, a, "INSERT INTO constraint_roles (name) VALUES ('admin')")
	mustExec(t, a, "INSERT INTO constraint_users (username, role_id) VALUES ('test', 1)")

	mustUpdate(t, migrations.NewTable("constraint_roles", nil, a).
		AddColumn("description", migrations.TypeString, migrations.Options{"default": "short desc"}))
	rows := fetchRows(t, a, "SELECT * FROM constraint_roles LIMIT 1")
	if len(rows) != 1 || rows[0]["description"].String != "short desc" {
		t.Fatalf("constraint_roles = %v, want the new column with its default", rows)
	}
	if n := len(fetchRows(t, a, "SELECT id FROM constraint_users")); n != 1 {
		t.Fatalf("constraint_users rows = %d, want 1", n)
	}
}

// articlesAndComments makes articles and comments, whose article_id
// references articles with RESTRICT rules, with one row each.
func articlesAndComments(t *testing.T, a migrations.Adapter) {
	t.Helper()
	mustSave(t, migrations.NewTable("articles", nil, a))
	mustExec(t, a, "INSERT INTO articles (id) VALUES (1)")
	mustSave(t, migrations.NewTable("comments", nil, a).
		AddColumn("article_id", migrations.TypeInteger, nil).
		AddForeignKey([]string{"article_id"}, "articles", []string{"id"}, migrations.Options{
			"update": migrations.Restrict, "delete": migrations.Restrict,
		}))
	mustExec(t, a, "INSERT INTO comments (id, article_id) VALUES (1, 1)")
	ok, err := a.HasForeignKey(context.Background(), "comments", []string{"article_id"}, "")
	mustHave(t, true, ok, err, "HasForeignKey comments.article_id")
}

func wantCommentsViolation(t *testing.T, err error) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY constraint on `comments` failed") {
		t.Fatalf("err = %v, want a foreign key violation on comments", err)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAlterTableDoesViolateForeignKeyConstraintOnTargetTableChange, Migrations/Db/Adapter/PhinxAdapterTest::testAlterTableDoesViolateForeignKeyConstraintOnTargetTableChange, Migrations/Db/Adapter/SqliteAdapterTest::testAlterTableDoesViolateForeignKeyConstraintOnSourceTableChange, Migrations/Db/Adapter/SqliteAdapterTest::testAlterTableForeignKeyConstraintValidationNotRunningWithDisabledForeignKeys
//
// With foreign keys enforced, an alter of either side of a key fails when
// a child row lacks its parent afterwards; with them off nothing is
// checked. (The plugin's source-table case injects the orphan through a
// mock while the check runs; gocake checks every key before commit, so an
// orphan present before the alter of the child is the same case.)
func TestSqliteAlterValidatesForeignKeys(t *testing.T) {
	ctx := context.Background()
	orphan := func(a migrations.Adapter) {
		mustExec(t, a, "PRAGMA foreign_keys = OFF")
		mustExec(t, a, "DELETE FROM articles")
	}

	a := fkAdapter(t)
	articlesAndComments(t, a)
	orphan(a)
	mustExec(t, a, "PRAGMA foreign_keys = ON")
	wantCommentsViolation(t, migrations.NewTable("articles", nil, a).AddColumn("new_column", migrations.TypeInteger, nil).Update(ctx))
	ok, err := a.HasColumn(ctx, "articles", "new_column")
	mustHave(t, false, ok, err, "articles.new_column after the failed alter")

	b := fkAdapter(t)
	articlesAndComments(t, b)
	orphan(b)
	mustExec(t, b, "PRAGMA foreign_keys = ON")
	wantCommentsViolation(t, migrations.NewTable("comments", nil, b).AddColumn("new_column", migrations.TypeInteger, nil).Update(ctx))

	c := fkAdapter(t)
	articlesAndComments(t, c)
	orphan(c)
	mustUpdate(t, migrations.NewTable("articles", nil, c).AddColumn("new_column1", migrations.TypeInteger, nil))
	mustExec(t, c, "PRAGMA foreign_keys = ON")
	wantCommentsViolation(t, migrations.NewTable("articles", nil, c).AddColumn("new_column2", migrations.TypeInteger, nil).Update(ctx))
}

// refTableChild makes ref_table with one more column and `table` whose
// ref_table_id references it.
func refTableChild(t *testing.T, a migrations.Adapter, column, typ string) *migrations.Table {
	t.Helper()
	ref := migrations.NewTable("ref_table", nil, a).AddColumn(column, typ, nil)
	mustSave(t, ref)
	mustSave(t, migrations.NewTable("table", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddForeignKey([]string{"ref_table_id"}, "ref_table", []string{"id"}, nil))
	return ref
}

// wantReferenceKept checks that `table` still references ref_table and no
// copy of ref_table was left.
func wantReferenceKept(t *testing.T, a migrations.Adapter) {
	t.Helper()
	ctx := context.Background()
	ok, err := a.HasForeignKey(ctx, "table", []string{"ref_table_id"}, "")
	mustHave(t, true, ok, err, "HasForeignKey table.ref_table_id")
	ok, err = a.HasTable(ctx, "tmp_ref_table")
	mustHave(t, false, ok, err, "HasTable tmp_ref_table")
	if sql := tableSQL(t, a, "table"); !strings.Contains(sql, `REFERENCES "ref_table" ("id")`) {
		t.Fatalf("table = %s, want it to reference ref_table", sql)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testForeignKeyReferenceCorrectAfterRenameColumn, Migrations/Db/Adapter/SqliteAdapterTest::testForeignKeyReferenceCorrectAfterChangeColumn, Migrations/Db/Adapter/SqliteAdapterTest::testForeignKeyReferenceCorrectAfterRemoveColumn, Migrations/Db/Adapter/PhinxAdapterTest::testForeignKeyReferenceCorrectAfterRenameColumn, Migrations/Db/Adapter/PhinxAdapterTest::testForeignKeyReferenceCorrectAfterChangeColumn, Migrations/Db/Adapter/PhinxAdapterTest::testForeignKeyReferenceCorrectAfterRemoveColumn
//
// Copying a referenced table renames the copy to the original name; the
// children's keys must name the original table afterwards, not the copy.
func TestSqliteForeignKeyReferenceCorrectAfterColumnChanges(t *testing.T) {
	ctx := context.Background()

	a := sqliteAdapter(t)
	mustSave(t, refTableChild(t, a, "columnToRename", migrations.TypeString).RenameColumn("columnToRename", "renamedColumn"))
	wantReferenceKept(t, a)
	ok, err := a.HasColumn(ctx, "ref_table", "renamedColumn")
	mustHave(t, true, ok, err, "HasColumn renamedColumn")

	b := sqliteAdapter(t)
	mustSave(t, refTableChild(t, b, "columnToChange", migrations.TypeString).ChangeColumn("columnToChange", migrations.TypeText, nil))
	wantReferenceKept(t, b)
	if typ := fetchRows(t, b, "PRAGMA table_info(ref_table)")[1]["type"].String; typ != "TEXT" {
		t.Fatalf("columnToChange type = %q, want TEXT", typ)
	}

	c := sqliteAdapter(t)
	mustSave(t, refTableChild(t, c, "columnToRemove", migrations.TypeString).RemoveColumn("columnToRemove"))
	wantReferenceKept(t, c)
	ok, err = c.HasColumn(ctx, "ref_table", "columnToRemove")
	mustHave(t, false, ok, err, "HasColumn columnToRemove")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testForeignKeyReferenceCorrectAfterDropForeignKey
//
// Dropping a key of a table that is itself referenced copies it; the key
// that references it must survive, and the dropped one must be gone.
func TestSqliteForeignKeyReferenceCorrectAfterDropForeignKey(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	mustSave(t, migrations.NewTable("ref_table_additional", nil, a))
	ref := migrations.NewTable("ref_table", nil, a).
		AddColumn("ref_table_additional_id", migrations.TypeInteger, nil).
		AddForeignKey([]string{"ref_table_additional_id"}, "ref_table_additional", []string{"id"}, nil)
	mustSave(t, ref)
	mustSave(t, migrations.NewTable("table", nil, a).
		AddColumn("ref_table_id", migrations.TypeInteger, nil).
		AddForeignKey([]string{"ref_table_id"}, "ref_table", []string{"id"}, nil))

	mustSave(t, ref.DropForeignKey("ref_table_additional_id"))
	wantReferenceKept(t, a)
	ok, err := a.HasForeignKey(ctx, "ref_table", []string{"ref_table_additional_id"}, "")
	mustHave(t, false, ok, err, "HasForeignKey ref_table.ref_table_additional_id")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testHasForeignKey
//
// A key is found by exactly its columns, in order and compared
// case-insensitively, whether it is written in a column's definition or
// as a table constraint, also on a temporary table that hides another.
func TestSqliteAdapterHasForeignKeyCases(t *testing.T) {
	cases := []struct {
		tableDef string
		key      []string
		want     bool
	}{
		{"create table t(a integer)", []string{"a"}, false},
		{"create table t(a integer)", nil, false},
		{"create table t(a integer primary key)", []string{"a"}, false},
		{"create table t(a integer references other(a))", []string{"a"}, true},
		{"create table t(a integer references other(b))", []string{"a"}, true},
		{"create table t(a integer references other(b))", []string{"a", "a"}, false},
		{"create table t(a integer, foreign key(a) references other(a))", []string{"a"}, true},
		{"create table t(a integer, b integer, foreign key(a,b) references other(a,b))", []string{"a"}, false},
		{"create table t(a integer, b integer, foreign key(a,b) references other(a,b))", []string{"a", "b"}, true},
		{"create table t(a integer, b integer, foreign key(a,b) references other(a,b))", []string{"b", "a"}, false},
		{`create table t(a integer, "B" integer, foreign key(a,"B") references other(a,b))`, []string{"a", "b"}, true},
		{"create table t(a integer, b integer, foreign key(a,b) references other(a,b))", []string{"a", "B"}, true},
		{"create table t(a integer, b integer, c integer, foreign key(a,b,c) references other(a,b,c))", []string{"a", "b"}, false},
		{"create table t(a integer, foreign key(a) references other(a))", []string{"a", "b"}, false},
		{"create table t(a integer references other(a), b integer references other(b))", []string{"a", "b"}, false},
		{"create table t(a integer); create temp table t(a integer references other(a))", []string{"a"}, true},
		{"create temp table t(a integer references other(a))", []string{"a"}, true},
		{`create table t("0" integer references other(a))`, []string{"0"}, true},
		{`create table t("0" integer references other(a))`, []string{"0e0"}, false},
		{`create table t("0e0" integer references other(a))`, []string{"0"}, false},
	}
	for _, c := range cases {
		a := memAdapter(t)
		mustExec(t, a, "CREATE TABLE other(a integer, b integer, c integer)")
		for query := range strings.SplitSeq(c.tableDef, ";") {
			mustExec(t, a, query)
		}
		ok, err := a.HasForeignKey(context.Background(), "t", c.key, "")
		mustHave(t, c.want, ok, err, c.tableDef+" HasForeignKey "+strings.Join(c.key, ","))
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testHasNamedForeignKey
//
// A key's name is read from the CREATE statement however it is quoted or
// spaced; a CHECK constraint's name is not a foreign key.
func TestSqliteAdapterHasNamedForeignKeyCases(t *testing.T) {
	cases := []struct {
		keySQL, name string
		columns      []string
		want         bool
	}{
		{"CONSTRAINT `fk_parent_1_id` FOREIGN KEY (`parent_1_id`) REFERENCES `tbl_parent_1` (`id`)", "fk_parent_1_id", nil, true},
		{"CONSTRAINT [fk_[_brackets] FOREIGN KEY (`parent_1_id`) REFERENCES `tbl_parent_1` (`id`)", "fk_[_brackets", nil, true},
		{"CONSTRAINT `fk_``_ticks` FOREIGN KEY (`parent_1_id`) REFERENCES `tbl_parent_1` (`id`)", "fk_`_ticks", nil, true},
		{`CONSTRAINT "fk_""_double_quotes" FOREIGN KEY (` + "`parent_1_id`) REFERENCES `tbl_parent_1` (`id`)", `fk_"_double_quotes`, nil, true},
		{"CONSTRAINT 'fk_''_single_quotes' FOREIGN KEY (`parent_1_id`) REFERENCES `tbl_parent_1` (`id`)", "fk_'_single_quotes", nil, true},
		{"CONSTRAINT fk_no_quotes FOREIGN KEY (`parent_1_id`) REFERENCES `tbl_parent_1` (`id`)", "fk_no_quotes", nil, true},
		{"CONSTRAINT`fk_no_space`FOREIGN KEY(`parent_1_id`)REFERENCES`tbl_parent_1`(`id`)", "fk_no_space", nil, true},
		{"constraint\n                `fk_lots_of_space`    FOReign\t\tKEY (`parent_1_id`) REFERENCES `tbl_parent_1` (`id`)", "fk_lots_of_space", nil, true},
		{"FOREIGN KEY (`parent_2_id`) REFERENCES `tbl_parent_2` (`id`)", "", []string{"parent_2_id"}, true},
		{"CONSTRAINT `fk_parent_1_id` FOREIGN KEY (`parent_1_id`) REFERENCES `tbl_parent_1` (`id`)", "", []string{"parent_1_id"}, true},
		{"CONSTRAINT `fk_composite_key` FOREIGN KEY (`parent_3_id`,`column`) REFERENCES `tbl_parent_3` (`id`,`column`)", "", []string{"parent_3_id", "column"}, true},
		{"CONSTRAINT `check_constraint_1` CHECK (column<>'world')", "check_constraint_1", nil, false},
	}
	ctx := context.Background()
	for _, c := range cases {
		a := sqliteAdapter(t)
		if err := migrations.NewTable("tbl_parent_1", nil, a).AddColumn("column", migrations.TypeString, nil).Create(ctx); err != nil {
			t.Fatal(err)
		}
		if err := migrations.NewTable("tbl_parent_2", nil, a).Create(ctx); err != nil {
			t.Fatal(err)
		}
		if err := migrations.NewTable("tbl_parent_3", migrations.Options{"id": false, "primary_key": []string{"id", "column"}}, a).
			AddColumn("id", migrations.TypeInteger, nil).AddColumn("column", migrations.TypeString, nil).Create(ctx); err != nil {
			t.Fatal(err)
		}
		mustExec(t, a, "CREATE TABLE `tbl_child` (\n"+
			"    `id` INTEGER NOT NULL PRIMARY KEY AUTOINCREMENT,\n"+
			"    `column` VARCHAR NOT NULL, `parent_1_id` INTEGER NOT NULL,\n"+
			"    `parent_2_id` INTEGER NOT NULL,\n"+
			"    `parent_3_id` INTEGER NOT NULL,\n"+
			"    "+c.keySQL+"\n)")
		ok, err := a.HasForeignKey(ctx, "tbl_child", c.columns, c.name)
		mustHave(t, c.want, ok, err, c.keySQL)
	}
}
