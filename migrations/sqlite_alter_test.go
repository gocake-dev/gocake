package migrations_test

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// mustExec runs a statement on the adapter's connection.
func mustExec(t *testing.T, a migrations.Adapter, query string) {
	t.Helper()
	if _, err := a.Connection().Execute(context.Background(), query); err != nil {
		t.Fatal(err)
	}
}

// mustCreate creates a table with integer columns and indexes on them.
func mustCreate(t *testing.T, tb *migrations.Table, columns []string, indexes ...[]string) {
	t.Helper()
	for _, c := range columns {
		tb.AddColumn(c, migrations.TypeInteger, nil)
	}
	for _, index := range indexes {
		tb.AddIndex(index, nil)
	}
	if err := tb.Create(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func mustUpdate(t *testing.T, tb *migrations.Table) {
	t.Helper()
	if err := tb.Update(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// defaultOf reads a column's default as SQLite's table_info has it.
func defaultOf(t *testing.T, a migrations.Adapter, table string, column int) (string, bool) {
	t.Helper()
	rows := fetchRows(t, a, "pragma table_info("+table+")")
	return rows[column]["dflt_value"].String, rows[column]["dflt_value"].Valid
}

// indexSQL reads the CREATE statement SQLite keeps for an index.
func indexSQL(t *testing.T, a migrations.Adapter, name string) string {
	t.Helper()
	rows := fetchRows(t, a, "SELECT sql FROM sqlite_master WHERE type = 'index' AND name = ?", name)
	if len(rows) != 1 {
		t.Fatalf("index %s: %d rows", name, len(rows))
	}
	return rows[0]["sql"].String
}

// Adding a column to an existing SQLite table copies the table with the
// new column's definition appended, so its default and comment are kept.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAddColumn, Migrations/Db/Adapter/SqliteAdapterTest::testAddColumnWithDefaultValue, Migrations/Db/Adapter/SqliteAdapterTest::testAddColumnWithDefaultZero, Migrations/Db/Adapter/SqliteAdapterTest::testAddColumnWithDefaultEmptyString, Migrations/Db/Adapter/SqliteAdapterTest::testAddColumnWithComment
func TestSqliteAddColumn(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		column, typ string
		options     migrations.Options
		dflt        string
		hasDefault  bool
	}{
		{"email", migrations.TypeString, migrations.Options{"null": true}, "", false},
		{"default_zero", migrations.TypeString, migrations.Options{"default": "test"}, "'test'", true},
		{"default_zero", migrations.TypeInteger, migrations.Options{"default": 0}, "0", true},
		{"default_empty", migrations.TypeString, migrations.Options{"default": ""}, "''", true},
	} {
		a := sqliteAdapter(t)
		tb := migrations.NewTable("table1", nil, a)
		mustSave(t, tb)
		ok, err := tb.HasColumn(ctx, tc.column)
		mustHave(t, false, ok, err, "HasColumn before")
		mustSave(t, tb.AddColumn(tc.column, tc.typ, tc.options))
		ok, err = tb.HasColumn(ctx, tc.column)
		mustHave(t, true, ok, err, "HasColumn after")
		if got, valid := defaultOf(t, a, "table1", 1); got != tc.dflt || valid != tc.hasDefault {
			t.Errorf("%s: dflt_value = %q (%v), want %q (%v)", tc.column, got, valid, tc.dflt, tc.hasDefault)
		}
	}

	a := sqliteAdapter(t)
	mustSave(t, migrations.NewTable("table1", nil, a).AddColumn("column1", migrations.TypeString, migrations.Options{"comment": `Comments from "column1"`}))
	mustSave(t, migrations.NewTable("table1", nil, a).AddColumn("column2", migrations.TypeString, migrations.Options{"comment": "added, later"}))
	rows := fetchRows(t, a, "SELECT sql FROM sqlite_master WHERE type = 'table' AND tbl_name = 'table1'")
	for _, want := range []string{`/* Comments from "column1" */`, `/* added, later */`} {
		if !strings.Contains(rows[0]["sql"].String, want) {
			t.Errorf("CREATE statement %q lacks %q", rows[0]["sql"].String, want)
		}
	}
}

// The CREATE statement is read back as the table was created, so a column
// is added after the last column however the statement quoted its names
// and wherever it broke lines.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAddColumnToIrregularCreateTableStatements
func TestSqliteAddColumnToIrregularCreateTableStatements(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		create string
		want   []string
	}{
		{"CREATE TABLE \"users\"\n( \"id\" INTEGER NOT NULL )", []string{"id", "foo"}},
		{"CREATE TABLE users   (    id INTEGER NOT NULL )", []string{"id", "foo"}},
		{"CREATE TABLE `users` (`id` INTEGER NOT NULL )", []string{"id", "foo"}},
		{"CREATE TABLE [users]\n(\nid INTEGER NOT NULL)", []string{"id", "foo"}},
		{"CREATE TABLE \"users\" ([id] \n INTEGER NOT NULL\n, \"bar\" INTEGER)", []string{"id", "bar", "foo"}},
	} {
		a := sqliteAdapter(t)
		mustExec(t, a, tc.create)
		mustUpdate(t, migrations.NewTable("users", nil, a).AddColumn("foo", migrations.TypeString, nil))
		var got []string
		for _, row := range fetchRows(t, a, "pragma table_info(users)") {
			got = append(got, row["name"].String)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%q: columns = %v, want %v", tc.create, got, tc.want)
		}
		if ok, err := a.HasTable(ctx, "tmp_users"); err != nil || ok {
			t.Errorf("tmp_users left behind (%v)", err)
		}
	}
}

// Renaming a column keeps the rows and renames the column in the indexes
// on it, and only there: not in the table name, not in a column whose
// name starts the same.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumn, Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithIndex, Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithUniqueIndex, Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithCompositeIndex, Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithIndexMatchingTheTableName, Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithIndexColumnPartialMatch
func TestSqliteRenameColumn(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	mustSave(t, migrations.NewTable("t", nil, a).AddColumn("column1", migrations.TypeString, nil))
	mustExec(t, a, "INSERT INTO t (column1) VALUES ('kept')")
	mustSave(t, migrations.NewTable("t", nil, a).RenameColumn("column1", "column2"))
	ok, err := a.HasColumn(ctx, "t", "column1")
	mustHave(t, false, ok, err, "HasColumn column1")
	ok, err = a.HasColumn(ctx, "t", "column2")
	mustHave(t, true, ok, err, "HasColumn column2")
	if rows := fetchRows(t, a, "SELECT column2 FROM t"); len(rows) != 1 || rows[0]["column2"].String != "kept" {
		t.Errorf("rows after rename = %v", rows)
	}

	for _, tc := range []struct {
		table          string
		columns        []string
		index          []string
		unique         bool
		custom         string
		rename, to     string
		before, after  []string
		otherUntouched []string
	}{
		{table: "t", columns: []string{"indexcol"}, index: []string{"indexcol"}, rename: "indexcol", to: "newindexcol",
			before: []string{"indexcol"}, after: []string{"newindexcol"}},
		{table: "t", columns: []string{"indexcol"}, index: []string{"indexcol"}, unique: true, rename: "indexcol", to: "newindexcol",
			before: []string{"indexcol"}, after: []string{"newindexcol"}},
		{table: "t", columns: []string{"indexcol1", "indexcol2"}, index: []string{"indexcol1", "indexcol2"}, rename: "indexcol2", to: "newindexcol2",
			before: []string{"indexcol1", "indexcol2"}, after: []string{"indexcol1", "newindexcol2"}},
		{table: "indexcol", columns: []string{"indexcol"}, index: []string{"indexcol"}, rename: "indexcol", to: "newindexcol",
			before: []string{"indexcol"}, after: []string{"newindexcol"}},
		{table: "t", columns: []string{"indexcol", "indexcolumn"}, custom: "CREATE INDEX custom_idx ON t (indexcolumn, indexcol)", rename: "indexcol", to: "newindexcol",
			before: []string{"indexcolumn", "indexcol"}, after: []string{"indexcolumn", "newindexcol"}},
	} {
		a := sqliteAdapter(t)
		tb := migrations.NewTable(tc.table, nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeInteger, nil)
		}
		if tc.index != nil {
			tb.AddIndex(tc.index, migrations.Options{"unique": tc.unique})
		}
		if err := tb.Create(ctx); err != nil {
			t.Fatal(err)
		}
		if tc.custom != "" {
			mustExec(t, a, tc.custom)
		}
		ok, err := a.HasIndex(ctx, tc.table, tc.before...)
		mustHave(t, true, ok, err, "HasIndex before")
		mustUpdate(t, tb.RenameColumn(tc.rename, tc.to))
		ok, err = a.HasIndex(ctx, tc.table, tc.before...)
		mustHave(t, false, ok, err, "HasIndex old columns")
		ok, err = a.HasIndex(ctx, tc.table, tc.after...)
		mustHave(t, true, ok, err, "HasIndex new columns")
		if ok, err := a.HasTable(ctx, tc.table); err != nil || !ok {
			t.Errorf("table %s lost (%v)", tc.table, err)
		}
	}
}

// Renaming a column that does not exist is refused before anything runs.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testRenamingANonExistentColumn
func TestSqliteRenamingANonExistentColumn(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	mustSave(t, migrations.NewTable("t", nil, a).AddColumn("column1", migrations.TypeString, nil))
	err := migrations.NewTable("t", nil, a).RenameColumn("column2", "column1").Update(ctx)
	if !errors.Is(err, migrations.ErrInvalidArgument) || !strings.Contains(err.Error(), "the specified column doesn't exist: column2") {
		t.Fatalf("err = %v", err)
	}
	if ok, err := a.HasTable(ctx, "tmp_t"); err != nil || ok {
		t.Errorf("tmp_t left behind (%v)", err)
	}
}

// A new name that needs quoting is quoted in the index too.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithIndexColumnRequiringQuoting
func TestSqliteRenameColumnRequiringQuoting(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	tb := migrations.NewTable("t", nil, a)
	mustCreate(t, tb, []string{"indexcol"}, []string{"indexcol"})
	mustUpdate(t, tb.RenameColumn("indexcol", "new index col"))
	ok, err := a.HasIndex(ctx, "t", "indexcol")
	mustHave(t, false, ok, err, "HasIndex indexcol")
	ok, err = a.HasIndex(ctx, "t", "new index col")
	mustHave(t, true, ok, err, "HasIndex new index col")
}

// An index on an expression is created again unchanged, so renaming or
// removing a column it uses fails, and the transaction leaves the table as
// it was.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithExpressionIndex, Migrations/Db/Adapter/SqliteAdapterTest::testDropColumnWithExpressionIndex
func TestSqliteColumnChangeWithExpressionIndex(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		index  string
		change func(*migrations.Table) *migrations.Table
	}{
		{`CREATE INDEX custom_idx ON t ("indexcol", ABS(indexcol))`, func(tb *migrations.Table) *migrations.Table {
			return tb.RenameColumn("indexcol", "newindexcol")
		}},
		{`CREATE INDEX custom_idx ON t (ABS(indexcol))`, func(tb *migrations.Table) *migrations.Table {
			return tb.RemoveColumn("indexcol")
		}},
	} {
		a := sqliteAdapter(t)
		mustCreate(t, migrations.NewTable("t", nil, a), []string{"indexcol"})
		mustExec(t, a, tc.index)
		ok, err := a.HasIndexByName(ctx, "t", "custom_idx")
		mustHave(t, true, ok, err, "HasIndexByName before")
		err = tc.change(migrations.NewTable("t", nil, a)).Update(ctx)
		if err == nil || !strings.Contains(err.Error(), "no such column: indexcol") {
			t.Fatalf("err = %v, want no such column: indexcol", err)
		}
		ok, err = a.HasIndexByName(ctx, "t", "custom_idx")
		mustHave(t, true, ok, err, "HasIndexByName after the failed change")
		ok, err = a.HasColumn(ctx, "t", "indexcol")
		mustHave(t, true, ok, err, "HasColumn after the failed change")
	}
}

var customIndexes = []struct{ create, renamed string }{
	{"CREATE INDEX test_idx ON t(indexcol);", `CREATE INDEX test_idx ON t("newindexcol")`},
	{"CREATE INDEX test_idx ON t(`indexcol`);", `CREATE INDEX test_idx ON t("newindexcol")`},
	{`CREATE INDEX test_idx ON t("indexcol");`, `CREATE INDEX test_idx ON t("newindexcol")`},
	{"CREATE INDEX test_idx ON t([indexcol]);", `CREATE INDEX test_idx ON t("newindexcol")`},
	{"CREATE INDEX test_idx ON t(indexcol ASC);", `CREATE INDEX test_idx ON t("newindexcol" ASC)`},
	{"CREATE INDEX test_idx ON t(`indexcol` ASC);", `CREATE INDEX test_idx ON t("newindexcol" ASC)`},
	{`CREATE INDEX test_idx ON t("indexcol" DESC);`, `CREATE INDEX test_idx ON t("newindexcol" DESC)`},
	{"CREATE INDEX test_idx ON t([indexcol] DESC);", `CREATE INDEX test_idx ON t("newindexcol" DESC)`},
	{"CREATE INDEX test_idx ON t(indexcol COLLATE BINARY);", `CREATE INDEX test_idx ON t("newindexcol" COLLATE BINARY)`},
	{"CREATE INDEX test_idx ON t(indexcol COLLATE BINARY ASC);", `CREATE INDEX test_idx ON t("newindexcol" COLLATE BINARY ASC)`},
	{`
                    cReATE uniQUE inDEx
                        iF   nOT   ExISts
                            main.test_idx   on   t  (
                                ( ((
                                    inDEXcoL
                                ) )) COLLATE   BINARY   ASC
                            );
                `, `CREATE UNIQUE INDEX test_idx   on   t  (
                                ( ((
                                    "newindexcol"
                                ) )) COLLATE   BINARY   ASC
                            )`},
}

var customCompositeIndexes = []struct{ create, renamed string }{
	{"CREATE INDEX test_idx ON t(indexcol1, indexcol2, indexcol3);", `CREATE INDEX test_idx ON t(indexcol1, "newindexcol", indexcol3)`},
	{"CREATE INDEX test_idx ON t(`indexcol1`, `indexcol2`, `indexcol3`);", "CREATE INDEX test_idx ON t(`indexcol1`, \"newindexcol\", `indexcol3`)"},
	{`CREATE INDEX test_idx ON t("indexcol1", "indexcol2", "indexcol3");`, `CREATE INDEX test_idx ON t("indexcol1", "newindexcol", "indexcol3")`},
	{"CREATE INDEX test_idx ON t([indexcol1], [indexcol2], [indexcol3]);", `CREATE INDEX test_idx ON t([indexcol1], "newindexcol", [indexcol3])`},
	{"CREATE INDEX test_idx ON t(indexcol1 ASC, indexcol2 DESC, indexcol3);", `CREATE INDEX test_idx ON t(indexcol1 ASC, "newindexcol" DESC, indexcol3)`},
	{"CREATE INDEX test_idx ON t(`indexcol1` ASC, `indexcol2` DESC, `indexcol3`);", "CREATE INDEX test_idx ON t(`indexcol1` ASC, \"newindexcol\" DESC, `indexcol3`)"},
	{`CREATE INDEX test_idx ON t("indexcol1" ASC, "indexcol2" DESC, "indexcol3");`, `CREATE INDEX test_idx ON t("indexcol1" ASC, "newindexcol" DESC, "indexcol3")`},
	{"CREATE INDEX test_idx ON t([indexcol1] ASC, [indexcol2] DESC, [indexcol3]);", `CREATE INDEX test_idx ON t([indexcol1] ASC, "newindexcol" DESC, [indexcol3])`},
	{"CREATE INDEX test_idx ON t(indexcol1 COLLATE BINARY, indexcol2 COLLATE NOCASE, indexcol3);", `CREATE INDEX test_idx ON t(indexcol1 COLLATE BINARY, "newindexcol" COLLATE NOCASE, indexcol3)`},
	{"CREATE INDEX test_idx ON t(indexcol1 COLLATE BINARY ASC, indexcol2 COLLATE NOCASE DESC, indexcol3);", `CREATE INDEX test_idx ON t(indexcol1 COLLATE BINARY ASC, "newindexcol" COLLATE NOCASE DESC, indexcol3)`},
	{`
                    cReATE uniQUE inDEx
                        iF   nOT   ExISts
                            main.test_idx   on   t  (
                                inDEXcoL1 ,
                                ( ((
                                    inDEXcoL2
                                ) )) COLLATE   BINARY   ASC ,
                                inDEXcoL3
                            );
                `, `CREATE UNIQUE INDEX test_idx   on   t  (
                                inDEXcoL1 ,
                                ( ((
                                    "newindexcol"
                                ) )) COLLATE   BINARY   ASC ,
                                inDEXcoL3
                            )`},
}

// An index written by hand is created again as SQLite kept it, with only
// the renamed column changed, whatever its quoting, collation, order and
// spacing; removing a column of such an index drops the index.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithCustomIndex, Migrations/Db/Adapter/SqliteAdapterTest::testRenameColumnWithCustomCompositeIndex, Migrations/Db/Adapter/SqliteAdapterTest::testDropColumnWithCustomIndex, Migrations/Db/Adapter/SqliteAdapterTest::testDropColumnWithCustomCompositeIndex
func TestSqliteColumnChangesWithCustomIndexes(t *testing.T) {
	ctx := context.Background()
	for _, tc := range customIndexes {
		for _, remove := range []bool{false, true} {
			a := sqliteAdapter(t)
			tb := migrations.NewTable("t", nil, a)
			mustCreate(t, tb, []string{"indexcol"})
			mustExec(t, a, tc.create)
			ok, err := a.HasIndex(ctx, "t", "indexcol")
			mustHave(t, true, ok, err, "HasIndex before")
			if remove {
				mustUpdate(t, tb.RemoveColumn("indexcol"))
				ok, err = a.HasIndex(ctx, "t", "indexcol")
				mustHave(t, false, ok, err, "HasIndex after remove")
				continue
			}
			mustUpdate(t, tb.RenameColumn("indexcol", "newindexcol"))
			ok, err = a.HasIndex(ctx, "t", "newindexcol")
			mustHave(t, true, ok, err, "HasIndex after rename")
			if got := indexSQL(t, a, "test_idx"); got != tc.renamed {
				t.Errorf("%q renamed to\n%q, want\n%q", tc.create, got, tc.renamed)
			}
		}
	}
	for _, tc := range customCompositeIndexes {
		for _, remove := range []bool{false, true} {
			a := sqliteAdapter(t)
			tb := migrations.NewTable("t", nil, a)
			mustCreate(t, tb, []string{"indexcol1", "indexcol2", "indexcol3"})
			mustExec(t, a, tc.create)
			ok, err := a.HasIndex(ctx, "t", "indexcol1", "indexcol2", "indexcol3")
			mustHave(t, true, ok, err, "HasIndex before")
			if remove {
				mustUpdate(t, tb.RemoveColumn("indexcol2"))
				for _, columns := range [][]string{{"indexcol1", "indexcol2", "indexcol3"}, {"indexcol1", "indexcol3"}} {
					ok, err = a.HasIndex(ctx, "t", columns...)
					mustHave(t, false, ok, err, "HasIndex after remove")
				}
				continue
			}
			mustUpdate(t, tb.RenameColumn("indexcol2", "newindexcol"))
			ok, err = a.HasIndex(ctx, "t", "indexcol1", "newindexcol", "indexcol3")
			mustHave(t, true, ok, err, "HasIndex after rename")
			if got := indexSQL(t, a, "test_idx"); got != tc.renamed {
				t.Errorf("%q renamed to\n%q, want\n%q", tc.create, got, tc.renamed)
			}
		}
	}
}

// Changing a column rewrites its definition, under a new name if the new
// column has one, and keeps the other columns' rows.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testChangeColumn, Migrations/Db/Adapter/SqliteAdapterTest::testChangeColumnDefaultValue, Migrations/Db/Adapter/SqliteAdapterTest::testChangeColumnDefaultToZero, Migrations/Db/Adapter/SqliteAdapterTest::testChangeColumnDefaultToNull, Migrations/Db/Adapter/SqliteAdapterTest::testChangeColumnWithCommasInCommentsOrDefaultValue
func TestSqliteChangeColumn(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	mustSave(t, migrations.NewTable("t", nil, a).AddColumn("column1", migrations.TypeString, nil))
	mustExec(t, a, "INSERT INTO t (column1) VALUES ('kept')")
	mustSave(t, migrations.NewTable("t", nil, a).ChangeColumnObject("column1",
		migrations.NewColumn().SetName("column2").SetType(migrations.TypeString)))
	ok, err := a.HasColumn(ctx, "t", "column1")
	mustHave(t, false, ok, err, "HasColumn column1")
	ok, err = a.HasColumn(ctx, "t", "column2")
	mustHave(t, true, ok, err, "HasColumn column2")
	if rows := fetchRows(t, a, "SELECT column2 FROM t"); len(rows) != 1 || rows[0]["column2"].String != "kept" {
		t.Errorf("rows after change = %v", rows)
	}

	for _, tc := range []struct {
		typ        string
		options    migrations.Options
		newColumn  *migrations.Column
		dflt       string
		hasDefault bool
	}{
		{migrations.TypeString, migrations.Options{"default": "test"},
			migrations.NewColumn().SetName("column1").SetType(migrations.TypeString).SetDefault("test1"), "'test1'", true},
		{migrations.TypeInteger, nil,
			migrations.NewColumn().SetName("column1").SetType(migrations.TypeInteger).SetDefault(0), "0", true},
		{migrations.TypeString, migrations.Options{"default": "test"},
			migrations.NewColumn().SetName("column1").SetType(migrations.TypeString).SetDefault(nil), "", false},
		{migrations.TypeString, migrations.Options{"default": "one, two or three", "comment": "three, two or one"},
			migrations.NewColumn().SetName("column1").SetType(migrations.TypeString).SetDefault("another default").SetComment("another comment"),
			"'another default'", true},
	} {
		a := sqliteAdapter(t)
		mustSave(t, migrations.NewTable("t", nil, a).AddColumn("column1", tc.typ, tc.options).AddColumn("column2", migrations.TypeString, nil))
		mustSave(t, migrations.NewTable("t", nil, a).ChangeColumnObject("column1", tc.newColumn))
		if got, valid := defaultOf(t, a, "t", 1); got != tc.dflt || valid != tc.hasDefault {
			t.Errorf("dflt_value = %q (%v), want %q (%v)", got, valid, tc.dflt, tc.hasDefault)
		}
		ok, err := a.HasColumn(ctx, "t", "column2")
		mustHave(t, true, ok, err, "HasColumn column2")
	}
}

// The table's indexes and triggers are created again on the copy, the
// triggers exactly as they were written.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testChangeColumnWithIndex, Migrations/Db/Adapter/SqliteAdapterTest::testChangeColumnWithTrigger
func TestSqliteChangeColumnKeepsIndexesAndTriggers(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	tb := migrations.NewTable("t", nil, a).AddColumn("indexcol", migrations.TypeInteger, nil).AddIndex([]string{"indexcol"}, migrations.Options{"unique": true})
	if err := tb.Create(ctx); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, tb.ChangeColumn("indexcol", migrations.TypeInteger, migrations.Options{"null": false}))
	ok, err := a.HasIndex(ctx, "t", "indexcol")
	mustHave(t, true, ok, err, "HasIndex after change")

	a = sqliteAdapter(t)
	tb = migrations.NewTable("t", nil, a)
	mustCreate(t, tb, []string{"triggercol", "othercol"})
	trigger := `CREATE TRIGGER update_t_othercol UPDATE OF triggercol ON t
                BEGIN
                    UPDATE t SET othercol = new.triggercol;
                END`
	mustExec(t, a, trigger)
	mustUpdate(t, tb.ChangeColumn("triggercol", migrations.TypeInteger, migrations.Options{"null": false}))
	rows := fetchRows(t, a, `SELECT * FROM sqlite_master WHERE "type" = 'trigger' AND tbl_name = 't'`)
	if len(rows) != 1 || rows[0]["name"].String != "update_t_othercol" || rows[0]["sql"].String != trigger {
		t.Fatalf("triggers after change = %v", rows)
	}
	if got := fetchRows(t, a, "pragma table_info(t)")[1]["notnull"].String; got != "1" {
		t.Errorf("triggercol notnull = %s, want 1", got)
	}
}

// Removing a column drops the indexes on it and nothing else, even when
// the table or another column has a name that starts the same.
//
// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testDropColumn, Migrations/Db/Adapter/SqliteAdapterTest::testDropColumnWithIndex, Migrations/Db/Adapter/SqliteAdapterTest::testDropColumnWithUniqueIndex, Migrations/Db/Adapter/SqliteAdapterTest::testDropColumnWithCompositeIndex, Migrations/Db/Adapter/SqliteAdapterTest::testDropColumnWithIndexMatchingTheTableName, Migrations/Db/Adapter/SqliteAdapterTest::testDropColumnWithIndexColumnPartialMatch
func TestSqliteDropColumn(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct{ name, typ string }{{"column1", migrations.TypeString}, {"profile_colour", migrations.TypeInteger}} {
		a := sqliteAdapter(t)
		mustSave(t, migrations.NewTable("t", nil, a).AddColumn(c.name, c.typ, nil).AddColumn("other", migrations.TypeString, nil))
		mustSave(t, migrations.NewTable("t", nil, a).RemoveColumn(c.name))
		ok, err := a.HasColumn(ctx, "t", c.name)
		mustHave(t, false, ok, err, "HasColumn "+c.name)
		ok, err = a.HasColumn(ctx, "t", "other")
		mustHave(t, true, ok, err, "HasColumn other")
		// The last column goes too.
		mustSave(t, migrations.NewTable("t", nil, a).RemoveColumn("other"))
		ok, err = a.HasColumn(ctx, "t", "other")
		mustHave(t, false, ok, err, "HasColumn other after removing it")
	}

	for _, tc := range []struct {
		table   string
		columns []string
		index   []string
		unique  bool
		custom  string
		remove  string
		kept    bool
	}{
		{table: "t", columns: []string{"indexcol"}, index: []string{"indexcol"}, remove: "indexcol"},
		{table: "t", columns: []string{"indexcol"}, index: []string{"indexcol"}, unique: true, remove: "indexcol"},
		{table: "t", columns: []string{"indexcol1", "indexcol2"}, index: []string{"indexcol1", "indexcol2"}, remove: "indexcol2"},
		{table: "indexcol", columns: []string{"indexcol", "indexcolumn"}, index: []string{"indexcolumn"}, remove: "indexcol", kept: true},
		{table: "t", columns: []string{"indexcol", "indexcolumn"}, custom: "CREATE INDEX custom_idx ON t (indexcolumn)", remove: "indexcol", kept: true},
	} {
		a := sqliteAdapter(t)
		tb := migrations.NewTable(tc.table, nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeInteger, nil)
		}
		index := tc.index
		if index != nil {
			tb.AddIndex(index, migrations.Options{"unique": tc.unique})
		} else {
			index = []string{"indexcolumn"}
		}
		if err := tb.Create(ctx); err != nil {
			t.Fatal(err)
		}
		if tc.custom != "" {
			mustExec(t, a, tc.custom)
		}
		ok, err := a.HasIndex(ctx, tc.table, index...)
		mustHave(t, true, ok, err, "HasIndex before")
		mustUpdate(t, tb.RemoveColumn(tc.remove))
		ok, err = a.HasIndex(ctx, tc.table, index...)
		mustHave(t, tc.kept, ok, err, "HasIndex after removing "+tc.remove)
	}
}

// The CREATE statement is matched with patterns, so the column a removal
// cuts out must end at a comma that is not inside a quoted default.
func TestSqliteDropColumnWithCommaInDefault(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	mustSave(t, migrations.NewTable("t", nil, a).
		AddColumn("gone", migrations.TypeString, migrations.Options{"default": "a, 'b'"}).
		AddColumn("kept", migrations.TypeString, migrations.Options{"default": "x"}))
	mustSave(t, migrations.NewTable("t", nil, a).RemoveColumn("gone"))
	rows := fetchRows(t, a, "SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 't'")
	if !regexp.MustCompile(`"kept" VARCHAR`).MatchString(rows[0]["sql"].String) {
		t.Fatalf("CREATE statement after removal = %s", rows[0]["sql"].String)
	}
	ok, err := a.HasColumn(ctx, "t", "gone")
	mustHave(t, false, ok, err, "HasColumn gone")
}

// Renaming a column renames it in the table's own definition only: a
// REFERENCES clause naming another table keeps that table's column (else a
// foreign key would point at a column the parent lacks), a column named
// like the parent table leaves REFERENCES "posts" alone, string literals
// are text, and a self-reference follows the renamed key (REV-40).
func TestSqliteRenameColumnKeepsOtherTablesReferences(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	mustExec(t, a, `CREATE TABLE "posts" ("id" INTEGER PRIMARY KEY)`)
	mustExec(t, a, `CREATE TABLE "comments" ("id" INTEGER PRIMARY KEY,
		"post_id" INTEGER REFERENCES "posts" ("id"),
		"posts" INTEGER REFERENCES "posts" ("id") ON DELETE CASCADE,
		"parent_id" INTEGER REFERENCES "comments" ("id"),
		"note" TEXT DEFAULT '"id"' -- "id" in a comment
	)`)
	mustExec(t, a, `INSERT INTO posts (id) VALUES (1)`)
	mustExec(t, a, `INSERT INTO comments (id, post_id, posts, parent_id) VALUES (1, 1, 1, 1)`)

	mustUpdate(t, migrations.NewTable("comments", nil, a).RenameColumn("id", "comment_id"))
	mustUpdate(t, migrations.NewTable("comments", nil, a).RenameColumn("posts", "post_ref"))

	got := map[string]string{}
	for _, row := range fetchRows(t, a, `PRAGMA foreign_key_list("comments")`) {
		got[row["from"].String] = row["table"].String + "." + row["to"].String
	}
	want := map[string]string{"post_id": "posts.id", "post_ref": "posts.id", "parent_id": "comments.comment_id"}
	for from, to := range want {
		if got[from] != to {
			t.Errorf("foreign key from %s = %q, want %q (all: %v)", from, got[from], to, got)
		}
	}
	rows := fetchRows(t, a, `SELECT comment_id, post_ref, note FROM comments`)
	if len(rows) != 1 || rows[0]["comment_id"].String != "1" || rows[0]["post_ref"].String != "1" {
		t.Errorf("rows after rename = %v", rows)
	}
	mustExec(t, a, `INSERT INTO comments (comment_id) VALUES (2)`)
	if note := fetchRows(t, a, `SELECT note FROM comments WHERE comment_id = 2`)[0]["note"].String; note != `"id"` {
		t.Errorf("default = %q, want the literal \"id\"", note)
	}
	if ok, err := a.HasTable(ctx, "posts"); err != nil || !ok {
		t.Errorf("posts lost (%v)", err)
	}
}
