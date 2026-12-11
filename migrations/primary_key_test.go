package migrations_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// changePrimaryKeyCases runs the plugin's change, add and drop cases of a
// primary key on an adapter: a key moves to other columns, is added to a
// table without one and is dropped.
func changePrimaryKeyCases(t *testing.T, newAdapter func(t *testing.T) migrations.Adapter, newKey []string) {
	t.Helper()
	ctx := context.Background()
	notNull := migrations.Options{"null": false}

	a := newAdapter(t)
	table := migrations.NewTable("table1", migrations.Options{"id": false, "primary_key": "column1"}, a).
		AddColumn("column1", migrations.TypeInteger, notNull).
		AddColumn("column2", migrations.TypeInteger, nil).
		AddColumn("column3", migrations.TypeInteger, nil)
	mustSave(t, table)
	mustSave(t, table.ChangePrimaryKey(newKey...))
	ok, err := a.HasPrimaryKey(ctx, "table1", []string{"column1"}, "")
	mustHave(t, false, ok, err, "HasPrimaryKey column1 after the change")
	ok, err = table.HasPrimaryKey(ctx, newKey...)
	mustHave(t, true, ok, err, "HasPrimaryKey on the new columns")

	a = newAdapter(t)
	table = migrations.NewTable("table1", migrations.Options{"id": false}, a).
		AddColumn("column1", migrations.TypeInteger, nil).
		AddColumn("column2", migrations.TypeInteger, nil)
	mustSave(t, table)
	mustSave(t, table.ChangePrimaryKey("column1"))
	ok, err = a.HasPrimaryKey(ctx, "table1", []string{"column1"}, "")
	mustHave(t, true, ok, err, "HasPrimaryKey after adding one")

	a = newAdapter(t)
	table = migrations.NewTable("table1", migrations.Options{"id": false, "primary_key": "column1"}, a).
		AddColumn("column1", migrations.TypeInteger, notNull).
		AddColumn("column2", migrations.TypeInteger, nil)
	mustSave(t, table)
	mustSave(t, table.ChangePrimaryKey())
	ok, err = a.HasPrimaryKey(ctx, "table1", []string{"column1"}, "")
	mustHave(t, false, ok, err, "HasPrimaryKey after dropping it")
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testAddPrimarykey, Migrations/Db/Adapter/MysqlAdapterTest::testChangePrimaryKey, Migrations/Db/Adapter/MysqlAdapterTest::testDropPrimaryKey
//
// A migration that re-keys a table (a junction table getting a composite
// key, or a key dropped before a new id) is a DROP/ADD PRIMARY KEY.
func TestMysqlAdapterChangePrimaryKey(t *testing.T) {
	changePrimaryKeyCases(t, func(t *testing.T) migrations.Adapter { return mysqlAdapter(t) }, []string{"column2", "column3"})
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddPrimaryKey, Migrations/Db/Adapter/PostgresAdapterTest::testChangePrimaryKey, Migrations/Db/Adapter/PostgresAdapterTest::testDropPrimaryKey
//
// PostgreSQL drops the key by its constraint name and adds the new one as
// <table>_pkey, so the name stays the one CREATE TABLE gives.
func TestPostgresAdapterChangePrimaryKey(t *testing.T) {
	changePrimaryKeyCases(t, func(t *testing.T) migrations.Adapter { return postgresAdapter(t) }, []string{"column2", "column3"})
	ctx := context.Background()
	a := postgresAdapter(t)
	table := migrations.NewTable("table1", migrations.Options{"id": false}, a).AddColumn("column1", migrations.TypeInteger, nil)
	mustSave(t, table)
	mustSave(t, table.ChangePrimaryKey("column1"))
	ok, err := table.HasPrimaryKeyByName(ctx, "table1_pkey")
	mustHave(t, true, ok, err, "HasPrimaryKeyByName table1_pkey")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testChangePrimaryKey, Migrations/Db/Adapter/SqliteAdapterTest::testChangePrimaryKeyNonInteger, Migrations/Db/Adapter/SqliteAdapterTest::testDropPrimaryKey, Migrations/Db/Adapter/PhinxAdapterTest::testChangePrimaryKey, Migrations/Db/Adapter/PhinxAdapterTest::testChangePrimaryKeyNonInteger, Migrations/Db/Adapter/PhinxAdapterTest::testDropPrimaryKey
//
// SQLite cannot alter a key: the table is copied without it and copied
// again with the new column declared PRIMARY KEY, keeping the rows, for an
// integer column (which becomes the rowid) and for a string one.
func TestSqliteAdapterChangePrimaryKey(t *testing.T) {
	ctx := context.Background()
	for _, typ := range []string{migrations.TypeInteger, migrations.TypeString} {
		a := memAdapter(t)
		table := migrations.NewTable("table1", migrations.Options{"id": false, "primary_key": "column1"}, a).
			AddColumn("column1", typ, nil).
			AddColumn("column2", typ, nil)
		mustSave(t, table)
		mustExec(t, a, "INSERT INTO table1 (column1, column2) VALUES ('1', '2')")
		mustSave(t, table.ChangePrimaryKey("column2"))
		ok, err := a.HasPrimaryKey(ctx, "table1", []string{"column1"}, "")
		mustHave(t, false, ok, err, typ+": HasPrimaryKey column1")
		ok, err = a.HasPrimaryKey(ctx, "table1", []string{"column2"}, "")
		mustHave(t, true, ok, err, typ+": HasPrimaryKey column2")
		if rows := fetchRows(t, a, "SELECT column1, column2 FROM table1"); len(rows) != 1 || rows[0]["column2"].String != "2" {
			t.Fatalf("%s: rows after the change = %v", typ, rows)
		}
	}

	a := memAdapter(t)
	table := migrations.NewTable("table1", migrations.Options{"id": false, "primary_key": "column1"}, a).
		AddColumn("column1", migrations.TypeInteger, nil).
		AddColumn("column2", migrations.TypeInteger, nil)
	mustSave(t, table)
	mustSave(t, table.ChangePrimaryKey())
	ok, err := a.HasPrimaryKey(ctx, "table1", []string{"column1"}, "")
	mustHave(t, false, ok, err, "HasPrimaryKey after dropping it")
	ok, err = a.HasPrimaryKey(ctx, "table1", nil, "")
	mustHave(t, true, ok, err, "HasPrimaryKey of no columns after dropping it")
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testAddPrimaryKey, Migrations/Db/Adapter/SqliteAdapterTest::testAddMultipleColumnPrimaryKeyFails, Migrations/Db/Adapter/PhinxAdapterTest::testAddMultipleColumnPrimaryKeyFails
//
// A key is added to a table that has none; SQLite's adapter writes a key
// into one column definition only, so a key on two columns is refused
// before anything is copied.
func TestSqliteAdapterAddPrimaryKey(t *testing.T) {
	ctx := context.Background()
	a := memAdapter(t)
	table := migrations.NewTable("table1", migrations.Options{"id": false}, a).
		AddColumn("column1", migrations.TypeInteger, nil).
		AddColumn("column2", migrations.TypeInteger, nil)
	mustSave(t, table)
	mustSave(t, table.ChangePrimaryKey("column1"))
	ok, err := a.HasPrimaryKey(ctx, "table1", []string{"column1"}, "")
	mustHave(t, true, ok, err, "HasPrimaryKey column1")

	b := memAdapter(t)
	table = migrations.NewTable("table1", nil, b).
		AddColumn("column1", migrations.TypeInteger, nil).
		AddColumn("column2", migrations.TypeInteger, nil)
	mustSave(t, table)
	err = table.ChangePrimaryKey("column1", "column2").Save(ctx)
	if !errors.Is(err, migrations.ErrInvalidArgument) || !strings.Contains(err.Error(), `Invalid value for primary key: ["column1","column2"]`) {
		t.Fatalf("err = %v, want ErrInvalidArgument", err)
	}
	ok, err = b.HasPrimaryKey(ctx, "table1", []string{"id"}, "")
	mustHave(t, true, ok, err, "HasPrimaryKey id after the refused change")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testHasPrimaryKey, Migrations/Db/Adapter/SqliteAdapterTest::testHasNamedPrimaryKey, Migrations/Db/Adapter/PhinxAdapterTest::testHasNamedPrimaryKey
//
// The key is compared as a set of names, whatever the CREATE statement's
// quoting, and a temporary table shadows the main one; SQLite has no named
// constraints to ask for.
func TestSqliteAdapterHasPrimaryKey(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		def  string
		key  []string
		want bool
	}{
		{"create table t(a integer)", []string{"a"}, false},
		{"create table t(a integer)", nil, true},
		{"create table t(a integer primary key)", []string{"a"}, true},
		{"create table t(a integer primary key)", nil, false},
		{"create table t(a integer PRIMARY KEY)", []string{"a"}, true},
		{"create table t(`a` integer PRIMARY KEY)", []string{"a"}, true},
		{`create table t("a" integer PRIMARY KEY)`, []string{"a"}, true},
		{"create table t([a] integer PRIMARY KEY)", []string{"a"}, true},
		{"create table t('a' integer PRIMARY KEY)", []string{"a"}, true},
		{"create table t(`a.a` integer PRIMARY KEY)", []string{"a.a"}, true},
		{"create table t(a integer primary key)", []string{"a", "b"}, false},
		{"create table t(a integer, primary key(a))", []string{"a"}, true},
		{`create table t(a integer, primary key("a"))`, []string{"a"}, true},
		{"create table t(a integer, primary key([a]))", []string{"a"}, true},
		{"create table t(a integer, primary key(`a`))", []string{"a"}, true},
		{"create table t(a integer, b integer primary key)", []string{"a"}, false},
		{"create table t(a integer, b text primary key)", []string{"b"}, true},
		{"create table t(a integer, b integer default 2112 primary key)", []string{"a"}, false},
		{"create table t(a integer, b integer primary key)", []string{"b"}, true},
		{"create table t(a integer, b integer primary key)", []string{"b", "b"}, true},
		{"create table t(a integer, b integer, primary key(a,b))", []string{"b", "a"}, true},
		{"create table t(a integer, b integer, primary key(a,b))", []string{"a", "b"}, true},
		{"create table t(a integer, b integer, primary key(a,b))", []string{"a"}, false},
		{"create table t(a integer, b integer, primary key(a,b))", []string{"a", "b", "c"}, false},
		{"create table t(a integer, b integer, primary key(a,b))", []string{"a", "B"}, true},
		{`create table t(a integer, "B" integer, primary key(a,b))`, []string{"a", "b"}, true},
		{"create table t(a integer, b integer, constraint t_pk primary key(a,b))", []string{"a", "b"}, true},
		{"create table t(a integer); create temp table t(a integer primary key)", []string{"a"}, true},
		{"create temp table t(a integer primary key)", []string{"a"}, true},
		{`create table t("0" integer primary key)`, []string{"0"}, true},
		{`create table t("0" integer primary key)`, []string{"0e0"}, false},
		{`create table t("0e0" integer primary key)`, []string{"0"}, false},
		{"create table not_t(a integer)", []string{"a"}, false},
	}
	for _, c := range cases {
		a := memAdapter(t)
		for _, stmt := range strings.Split(c.def, ";") {
			mustExec(t, a, stmt)
		}
		ok, err := a.HasPrimaryKey(ctx, "t", c.key, "")
		mustHave(t, c.want, ok, err, c.def+" "+strings.Join(c.key, ","))
	}
	if _, err := memAdapter(t).HasPrimaryKey(ctx, "t", nil, "named_constraint"); !errors.Is(err, migrations.ErrNamedConstraint) || !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("named constraint: err = %v, want ErrNamedConstraint", err)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testGetColumns, Migrations/Db/Adapter/PhinxAdapterTest::testGetColumns, Migrations/Db/Adapter/SqliteAdapterTest::testGetColumnsForIdentity
//
// GetColumns reads a table back as Column objects: CakePHP's type names,
// lengths as limits, decimal scale, nullability, and identity only for a
// lone primary key column.
func TestSqliteAdapterGetColumns(t *testing.T) {
	ctx := context.Background()
	a := memAdapter(t)
	mustExec(t, a, "create table t(a integer, b text, c char(5), d integer(12,6), e integer not null, f integer null, g decimal(12,6))")
	columns, err := a.GetColumns(ctx, "t")
	if err != nil {
		t.Fatal(err)
	}
	type col struct {
		name, typ   string
		null        bool
		limit       int
		hasLimit    bool
		scale       int
		hasScale    bool
		hasIdentity bool
	}
	want := []col{
		{name: "a", typ: "integer", null: true},
		{name: "b", typ: "text", null: true},
		{name: "c", typ: "char", null: true, limit: 5, hasLimit: true},
		{name: "d", typ: "integer", null: true, limit: 12, hasLimit: true},
		{name: "e", typ: "integer"},
		{name: "f", typ: "integer", null: true},
		{name: "g", typ: "decimal", null: true, limit: 12, hasLimit: true, scale: 6, hasScale: true},
	}
	if len(columns) != len(want) {
		t.Fatalf("got %d columns, want %d", len(columns), len(want))
	}
	for i, w := range want {
		c := columns[i]
		limit, hasLimit := c.Limit()
		precision, hasPrecision := c.Precision()
		scale, hasScale := c.Scale()
		got := col{c.Name(), c.Type(), c.IsNull(), limit, hasLimit, scale, hasScale, c.IsIdentity()}
		if got != w || precision != limit || hasPrecision != hasLimit {
			t.Errorf("column %d = %+v (precision %d), want %+v", i, got, precision, w)
		}
	}

	identities := []struct {
		def  string
		want []string
	}{
		{"create table t(a text)", nil},
		{"create table t(a text primary key)", []string{"a"}},
		{"create table t(a integer, b text, primary key(a,b))", nil},
		{"create table t(a integer primary key desc)", []string{"a"}},
		{"create table t(a integer primary key) without rowid", []string{"a"}},
		{"create table t(a integer primary key)", []string{"a"}},
		{"CREATE TABLE T(A INTEGER PRIMARY KEY)", []string{"A"}},
		{"create table t(a integer, primary key(a))", []string{"a"}},
	}
	for _, c := range identities {
		a := memAdapter(t)
		mustExec(t, a, c.def)
		columns, err := a.GetColumns(ctx, "t")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, col := range columns {
			if col.IsIdentity() {
				got = append(got, col.Name())
			}
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: identity columns = %v, want %v", c.def, got, c.want)
		}
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testGetColumnsForDefaults, Migrations/Db/Adapter/SqliteAdapterTest::testGetColumnsForBooleanDefaults
//
// A default read back must be written again unchanged by a later copy of
// the table: strings as literals, CURRENT_* bare, numbers as numbers, NULL
// through comments and parentheses, anything else as an expression.
func TestSqliteAdapterGetColumnsDefaults(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		def  string
		want any
	}{
		{"create table t(a integer)", nil},
		{"create table t(a integer default null)", nil},
		{"create table t(a integer default NULL)", nil},
		{"create table t(a integer default nuLL)", nil},
		{"create table t(a integer default ( ( null ) ))", nil},
		{"create table t(a integer default ( /* this is perfectly fine */ null ))", nil},
		{"create table t(a integer default ( /* this\nis\nperfectly\nfine */ null ))", nil},
		{"create table t(a integer default ( -- this is perfectly fine, too\n null ))", nil},
		{"create table t(a integer default ( -- this is perfectly fine, too\r\n null ))", nil},
		{"create table t(a date default current_date)", "CURRENT_DATE"},
		{"create table t(a date default CURRENT_DATE)", "CURRENT_DATE"},
		{"create table t(a date default CURRENT_date)", "CURRENT_DATE"},
		{"create table t(a time default current_time)", "CURRENT_TIME"},
		{"create table t(a time default CURRENT_TIME)", "CURRENT_TIME"},
		{"create table t(a time default CURRENT_time)", "CURRENT_TIME"},
		{"create table t(a datetime default current_timestamp)", "CURRENT_TIMESTAMP"},
		{"create table t(a datetime default CURRENT_TIMESTAMP)", "CURRENT_TIMESTAMP"},
		{"create table t(a datetime default CURRENT_timestamp)", "CURRENT_TIMESTAMP"},
		{"create table t(a text default '')", migrations.Literal("")},
		{"create table t(a text default 'value!')", migrations.Literal("value!")},
		{"create table t(a text default 'O''Brien')", migrations.Literal("O'Brien")},
		{"create table t(a text default 'CURRENT_TIMESTAMP')", migrations.Literal("CURRENT_TIMESTAMP")},
		{"create table t(a text default 'current_timestamp')", migrations.Literal("current_timestamp")},
		{"create table t(a text default '' /* comment */)", migrations.Literal("")},
		{"create table t(a integer default 0xff)", 255},
		{"create table t(a integer default 0XFF)", 255},
		{"create table t(a integer default 0x1F)", 31},
		{"create table t(a integer default 1)", 1},
		{"create table t(a integer default -1)", -1},
		{"create table t(a integer default +1)", 1},
		{"create table t(a integer default 2112)", 2112},
		{"create table t(a integer default 002112)", 2112},
		{"create table t(a boolean default 1)", 1},
		{"create table t(a boolean default 0)", 0},
		{"create table t(a boolean default -1)", 0},
		{"create table t(a boolean default 2)", 0},
		{"create table t(a float default 1.0)", 1.0},
		{"create table t(a float default +1.0)", 1.0},
		{"create table t(a float default -1.0)", -1.0},
		{"create table t(a float default 1.)", 1.0},
		{"create table t(a float default 0.1)", 0.1},
		{"create table t(a float default .1)", 0.1},
		{"create table t(a float default 1e0)", 1.0},
		{"create table t(a float default 1e+0)", 1.0},
		{"create table t(a float default 1e+1)", 10.0},
		{"create table t(a float default 1e-1)", 0.1},
		{"create table t(a float default 1E-1)", 0.1},
		{"create table t(a float default x'ff')", migrations.Literal("x'ff'")},
		{"create table t(a float default X'FF')", migrations.Literal("X'FF'")},
		{"create table t(a float default ((2) + (2)))", migrations.Literal("(2) + (2)")},
		{"create table t(a float default ('/*' || '*/'))", migrations.Literal("/*' || '*/")},
		{"create table t(a boolean default true)", 1},
		{"create table t(a boolean default TRUE)", 1},
		{"create table t(a boolean default TRue)", 1},
		{"create table t(a boolean default false)", 0},
		{"create table t(a boolean default FALSE)", 0},
		{"create table t(a boolean default FALse)", 0},
	}
	for _, c := range cases {
		a := memAdapter(t)
		mustExec(t, a, c.def)
		columns, err := a.GetColumns(ctx, "t")
		if err != nil {
			t.Fatal(err)
		}
		if got := columns[0].Default(); got != c.want {
			t.Errorf("%q: default = %#v, want %#v", c.def, got, c.want)
		}
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAlterTableWithConstraints, Migrations/Db/Adapter/PhinxAdapterTest::testAlterTableWithConstraints
//
// Adding a column to a table that carries a foreign key copies the table
// with the key in its CREATE statement; the columns read back unchanged.
func TestSqliteAlterTableWithConstraints(t *testing.T) {
	ctx := context.Background()
	a := memAdapter(t)
	table := migrations.NewTable("table1", nil, a)
	if err := table.Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("table2", nil, a).Create(ctx); err != nil {
		t.Fatal(err)
	}
	mustUpdate(t, table.AddColumn("table2_id", migrations.TypeInteger, migrations.Options{"null": false}).
		AddForeignKey([]string{"table2_id"}, "table2", []string{"id"}, migrations.Options{"delete": "SET NULL"}))
	mustUpdate(t, table.AddColumn("column3", migrations.TypeString, migrations.Options{"default": nil, "null": true}))

	columns, err := a.GetColumns(ctx, "table1")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		name, typ string
		null      bool
	}{{"id", "integer", false}, {"table2_id", "integer", false}, {"column3", "string", true}}
	if len(columns) != len(want) {
		t.Fatalf("got %d columns, want %d", len(columns), len(want))
	}
	for i, w := range want {
		c := columns[i]
		if c.Name() != w.name || c.Type() != w.typ || c.IsNull() != w.null || c.Default() != nil {
			t.Errorf("column %d = %s %s null=%v default=%#v, want %+v", i, c.Name(), c.Type(), c.IsNull(), c.Default(), w)
		}
	}
	ok, err := a.HasForeignKey(ctx, "table1", []string{"table2_id"}, "")
	mustHave(t, true, ok, err, "HasForeignKey table2_id")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAlterTableDoesNotViolateRestrictedForeignKeyConstraint, Migrations/Db/Adapter/PhinxAdapterTest::testAlterTableDoesNotViolateRestrictedForeignKeyConstraint
//
// With foreign keys enforced and a child row referencing it with RESTRICT
// rules, every kind of change to the parent (columns, indexes, keys and
// its primary key) copies it without deleting or orphaning that row.
func TestSqliteAlterTableDoesNotViolateRestrictedForeignKeyConstraint(t *testing.T) {
	a := fkAdapter(t)
	articlesAndComments(t, a)
	articles := func() *migrations.Table { return migrations.NewTable("articles", nil, a) }
	mustUpdate(t, articles().AddColumn("new_column", migrations.TypeInteger, nil))
	mustUpdate(t, articles().RenameColumn("new_column", "new_column_renamed"))
	mustUpdate(t, articles().ChangeColumn("new_column_renamed", migrations.TypeInteger, migrations.Options{"default": 1}))
	mustUpdate(t, articles().RemoveColumn("new_column_renamed"))
	mustUpdate(t, articles().AddIndex([]string{"id"}, migrations.Options{"name": "ID_IDX"}))
	mustUpdate(t, articles().RemoveIndex("id"))
	mustUpdate(t, articles().AddForeignKey([]string{"id"}, "comments", []string{"id"}, nil))
	mustUpdate(t, articles().DropForeignKey("id"))
	mustUpdate(t, articles().
		AddColumn("id2", migrations.TypeInteger, nil).
		AddIndex([]string{"id"}, migrations.Options{"unique": true}).
		ChangePrimaryKey("id2"))

	ok, err := a.HasPrimaryKey(context.Background(), "articles", []string{"id2"}, "")
	mustHave(t, true, ok, err, "HasPrimaryKey id2")
	if rows := fetchRows(t, a, "SELECT article_id FROM comments"); len(rows) != 1 || rows[0]["article_id"].String != "1" {
		t.Fatalf("comments = %v, want the row kept", rows)
	}
	if rows := fetchRows(t, a, "SELECT id FROM articles"); len(rows) != 1 || rows[0]["id"].String != "1" {
		t.Fatalf("articles = %v, want the row kept", rows)
	}
	if rows := fetchRows(t, a, "PRAGMA foreign_keys"); rows[0]["foreign_keys"].String != "1" {
		t.Fatalf("foreign_keys = %q, want enforcement back on", rows[0]["foreign_keys"].String)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testForeignKeyReferenceCorrectAfterChangePrimaryKey, Migrations/Db/Adapter/PhinxAdapterTest::testForeignKeyReferenceCorrectAfterChangePrimaryKey
//
// Re-keying a referenced table copies it twice; the child's REFERENCES
// clause must still name the table (not its temporary copy) and the new
// key column becomes the identity.
func TestSqliteForeignKeyReferenceCorrectAfterChangePrimaryKey(t *testing.T) {
	ctx := context.Background()
	a := memAdapter(t)
	ref := refTableChild(t, a, "additional_id", migrations.TypeInteger)
	mustSave(t, ref.AddIndex([]string{"id"}, migrations.Options{"unique": true}).ChangePrimaryKey("additional_id"))
	wantReferenceKept(t, a)
	columns, err := a.GetColumns(ctx, "ref_table")
	if err != nil {
		t.Fatal(err)
	}
	if !columns[1].IsIdentity() || columns[1].Name() != "additional_id" {
		t.Fatalf("column 1 = %s identity=%v, want additional_id as identity", columns[1].Name(), columns[1].IsIdentity())
	}
}

// ChangePrimaryKey queues one action with its columns; a Change migration
// cannot revert it (the plugin's RecordingAdapter has no inverse for it).
func TestTableChangePrimaryKeyAction(t *testing.T) {
	a := memAdapter(t)
	table := migrations.NewTable("t", nil, a).ChangePrimaryKey("a", "b")
	actions := table.Actions()
	if len(actions) != 1 || actions[0].Kind != migrations.ActionChangePrimaryKey || !reflect.DeepEqual(actions[0].PrimaryKey, []string{"a", "b"}) {
		t.Fatalf("actions = %+v", actions)
	}
	rec := migrations.NewRecordingAdapter(a)
	mustSave(t, migrations.NewTable("t", migrations.Options{"id": false}, a).AddColumn("a", migrations.TypeInteger, nil))
	if err := migrations.NewTable("t", nil, rec).ChangePrimaryKey("a").Update(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := rec.InvertedCommands(); !errors.Is(err, migrations.ErrIrreversibleMigration) {
		t.Fatalf("InvertedCommands err = %v, want ErrIrreversibleMigration", err)
	}
}
