package migrations_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/migrations"
)

func postgresColumn(t *testing.T, a *migrations.PostgresAdapter, table, name string) schema.Column {
	t.Helper()
	d, err := schema.NewPostgresDialect(a.Connection())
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
	t.Fatalf("no column %s.%s", table, name)
	return schema.Column{}
}

func postgresColumnComment(t *testing.T, a *migrations.PostgresAdapter, table, column string) string {
	t.Helper()
	return queryString(t, a, `SELECT col_description(c.oid, a.attnum) FROM pg_class c
		JOIN pg_attribute a ON a.attrelid = c.oid WHERE c.relname = ? AND a.attname = ?`, table, column)
}

// Columns added to an existing table keep their comment, decimal precision
// and scale, and defaults.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddColumn, Migrations/Db/Adapter/PostgresAdapterTest::testAddColumnWithComment, Migrations/Db/Adapter/PostgresAdapterTest::testCanAddColumnComment, Migrations/Db/Adapter/PostgresAdapterTest::testAddDecimalWithPrecisionAndScale, Migrations/Db/Adapter/PostgresAdapterTest::testAddColumnWithDefaultValue, Migrations/Db/Adapter/PostgresAdapterTest::testAddColumnWithDefaultZero
func TestPostgresAdapterAddColumn(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	table := migrations.NewTable("table1", nil, a)
	mustSave(t, table)
	ok, err := table.HasColumn(ctx, "email")
	mustHave(t, false, ok, err, "HasColumn before")
	mustSave(t, table.AddColumn("email", migrations.TypeString, migrations.Options{"comment": `Comments from column "email"`}))
	ok, err = table.HasColumn(ctx, "email")
	mustHave(t, true, ok, err, "HasColumn after")
	if got := postgresColumnComment(t, a, "table1", "email"); got != `Comments from column "email"` {
		t.Fatalf("comment = %q", got)
	}

	mustSave(t, table.
		AddColumn("number", migrations.TypeDecimal, migrations.Options{"precision": 10, "scale": 2}).
		AddColumn("number2", migrations.TypeDecimal, migrations.Options{"limit": 12}).
		AddColumn("number3", migrations.TypeDecimal, nil).
		AddColumn("default_test", migrations.TypeString, migrations.Options{"default": "test"}).
		AddColumn("default_zero", migrations.TypeInteger, migrations.Options{"default": 0}))
	if c := postgresColumn(t, a, "table1", "number"); c.Length == nil || *c.Length != 10 || c.Precision == nil || *c.Precision != 2 {
		t.Errorf("number = %+v", c)
	}
	if c := postgresColumn(t, a, "table1", "number2"); c.Length == nil || *c.Length != 12 || (c.Precision != nil && *c.Precision != 0) {
		t.Errorf("number2 = %+v", c)
	}
	if c := postgresColumn(t, a, "table1", "default_test"); c.Default != "test" {
		t.Errorf("default_test default = %#v", c.Default)
	}
	if c := postgresColumn(t, a, "table1", "default_zero"); c.Default != "0" {
		t.Errorf("default_zero default = %#v", c.Default)
	}
}

// Boolean defaults are written as TRUE/FALSE, and a column's comment can be
// changed or removed (the comment "null") by changing the column.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddColumnWithDefaultBoolean, Migrations/Db/Adapter/PostgresAdapterTest::testCanChangeColumnComment, Migrations/Db/Adapter/PostgresAdapterTest::testCanRemoveColumnComment
func TestPostgresAdapterBooleanDefaultsAndComments(t *testing.T) {
	a := postgresAdapter(t)
	table := migrations.NewTable("table1", nil, a)
	mustSave(t, table)
	mustSave(t, table.
		AddColumn("default_true", migrations.TypeBoolean, migrations.Options{"default": true}).
		AddColumn("default_false", migrations.TypeBoolean, migrations.Options{"default": false}).
		AddColumn("default_null", migrations.TypeBoolean, migrations.Options{"default": nil, "null": true}))
	// The schema dialect reads boolean defaults back as 1 and 0, as
	// CakePHP's does.
	for name, want := range map[string]string{"default_true": "1", "default_false": "0", "default_null": "<nil>"} {
		if got := fmt.Sprint(postgresColumn(t, a, "table1", name).Default); got != want {
			t.Errorf("%s default = %s, want %s", name, got, want)
		}
	}

	comments := migrations.NewTable("table2", nil, a).AddColumn("field1", migrations.TypeString, migrations.Options{"comment": `Comments from column "field1"`})
	mustSave(t, comments)
	mustSave(t, comments.ChangeColumn("field1", migrations.TypeString, migrations.Options{"comment": `New Comments from column "field1"`}))
	if got := postgresColumnComment(t, a, "table2", "field1"); got != `New Comments from column "field1"` {
		t.Fatalf("changed comment = %q", got)
	}
	mustSave(t, comments.ChangeColumn("field1", migrations.TypeString, migrations.Options{"comment": "null"}))
	if got := postgresColumnComment(t, a, "table2", "field1"); got != "" {
		t.Fatalf("removed comment = %q", got)
	}
}

// Indexes are added with their column order, INCLUDE columns and case kept,
// and dropped by columns or by name.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddIndex, Migrations/Db/Adapter/PostgresAdapterTest::testAddIndexIsCaseSensitive, Migrations/Db/Adapter/PostgresAdapterTest::testAddIndexWithIncludeColumns, Migrations/Db/Adapter/PostgresAdapterTest::testAddIndexWithSort, Migrations/Db/Adapter/PostgresAdapterTest::testDropIndex, Migrations/Db/Adapter/PostgresAdapterTest::testDropIndexByName
func TestPostgresAdapterIndexes(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	table := migrations.NewTable("table1", nil, a).
		AddColumn("email", migrations.TypeString, nil).
		AddColumn("theEmail", migrations.TypeString, nil).
		AddColumn("username", migrations.TypeString, nil).
		AddColumn("firstname", migrations.TypeString, nil).
		AddColumn("lastname", migrations.TypeString, nil)
	mustSave(t, table)
	for _, column := range []string{"email", "theEmail"} {
		ok, err := table.HasIndex(ctx, column)
		mustHave(t, false, ok, err, "HasIndex before "+column)
		mustSave(t, table.AddIndex([]string{column}, nil))
		ok, err = table.HasIndex(ctx, column)
		mustHave(t, true, ok, err, "HasIndex after "+column)
	}

	mustSave(t, table.AddIndex([]string{"email"}, migrations.Options{"name": "table1_include_idx", "include": []string{"firstname", "lastname"}}))
	ok, err := table.HasIndexByName(ctx, "table1_include_idx")
	mustHave(t, true, ok, err, "HasIndexByName include")
	kinds := fetchRows(t, a, `SELECT a.attname AS name, CASE WHEN a.attnum = ANY(i.indkey[0:i.indnkeyatts-1]) THEN 'KEY' ELSE 'INCLUDED' END AS kind
		FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY(i.indkey)
		WHERE c.relname = 'table1_include_idx'`)
	got := map[string]string{}
	for _, r := range kinds {
		got[r["name"].String] = r["kind"].String
	}
	if got["email"] != "KEY" || got["firstname"] != "INCLUDED" || got["lastname"] != "INCLUDED" {
		t.Fatalf("index columns = %v", got)
	}

	mustSave(t, table.AddIndex([]string{"email", "username"}, migrations.Options{
		"name": "table1_email_username", "order": map[string]string{"email": "DESC", "username": "ASC"}}))
	order := queryString(t, a, `SELECT pg_get_indexdef(c.oid) FROM pg_class c WHERE c.relname = 'table1_email_username'`)
	if !strings.Contains(order, `(email DESC, username)`) {
		t.Fatalf("index definition = %s", order)
	}

	for i, tc := range []struct {
		columns []string
		options migrations.Options
	}{
		{[]string{"email"}, nil},
		{[]string{"fname", "lname"}, nil},
		{[]string{"email"}, migrations.Options{"name": "someindexname"}},
		{[]string{"fname", "lname"}, migrations.Options{"name": "multiname"}},
	} {
		tb := migrations.NewTable("drop"+string(rune('a'+i)), nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeString, nil)
		}
		mustSave(t, tb.AddIndex(tc.columns, tc.options))
		mustSave(t, tb.RemoveIndex(tc.columns...))
		ok, err := tb.HasIndex(ctx, tc.columns...)
		mustHave(t, false, ok, err, "HasIndex after drop")
	}
	for _, tc := range []struct {
		table   string
		options migrations.Options
		columns []string
	}{
		{"byname1", migrations.Options{"name": "myemailindex"}, []string{"email"}},
		{"byname2", migrations.Options{"name": "twocolumnuniqueindex", "unique": true}, []string{"fname", "lname"}},
	} {
		tb := migrations.NewTable(tc.table, nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeString, nil)
		}
		mustSave(t, tb.AddIndex(tc.columns, tc.options))
		mustSave(t, tb.RemoveIndexByName(tc.options["name"].(string)))
		ok, err := tb.HasIndex(ctx, tc.columns...)
		mustHave(t, false, ok, err, "HasIndex after drop by name")
	}
}

// Index changes work on tables of another schema, whose index names are
// qualified with that schema.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddIndexWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testAddIndexWithNameWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testDropIndexWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testDropIndexByNameWithSchema
func TestPostgresAdapterIndexesWithSchema(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	if err := a.CreateSchema(ctx, "schema1"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = a.DropSchema(context.Background(), "schema1") })

	for i, options := range []migrations.Options{nil, {"name": "indexEmail"}} {
		tb := migrations.NewTable("schema1.add"+string(rune('a'+i)), nil, a).AddColumn("email", migrations.TypeString, nil)
		mustSave(t, tb)
		ok, err := tb.HasIndex(ctx, "email")
		mustHave(t, false, ok, err, "HasIndex before")
		mustSave(t, tb.AddIndex([]string{"email"}, options))
		ok, err = tb.HasIndex(ctx, "email")
		mustHave(t, true, ok, err, "HasIndex after")
	}
	for i, tc := range []struct {
		columns []string
		options migrations.Options
	}{
		{[]string{"email"}, nil},
		{[]string{"fname", "lname"}, nil},
		{[]string{"email"}, migrations.Options{"name": "someIndexName"}},
		{[]string{"fname", "lname"}, migrations.Options{"name": "multiname"}},
	} {
		tb := migrations.NewTable("schema1.table"+string(rune('5'+i)), nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeString, nil)
		}
		mustSave(t, tb.AddIndex(tc.columns, tc.options))
		mustSave(t, tb.RemoveIndex(tc.columns...))
		ok, err := tb.HasIndex(ctx, tc.columns...)
		mustHave(t, false, ok, err, "HasIndex after drop")
	}
	for _, tc := range []struct {
		table   string
		options migrations.Options
		columns []string
	}{
		{"schema1.Table1", migrations.Options{"name": "myemailIndex"}, []string{"email"}},
		{"schema1.table2", migrations.Options{"name": "twocolumnuniqueindex", "unique": true}, []string{"fname", "lname"}},
	} {
		tb := migrations.NewTable(tc.table, nil, a)
		for _, c := range tc.columns {
			tb.AddColumn(c, migrations.TypeString, nil)
		}
		mustSave(t, tb.AddIndex(tc.columns, tc.options))
		mustSave(t, tb.RemoveIndexByName(tc.options["name"].(string)))
		ok, err := tb.HasIndex(ctx, tc.columns...)
		mustHave(t, false, ok, err, "HasIndex after drop by name")
	}
}

// Changing a column converts its data (text to integers, integers to
// booleans, char to uuid) and sets NULL and the default anew.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumn, Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnFromIntegerToBoolean, Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnFromTextToInteger, Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnWithDefault, Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnWithDropDefault, Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnCharToUuid
func TestPostgresAdapterChangeColumn(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	table := migrations.NewTable("t", nil, a).AddColumn("column1", migrations.TypeString, nil)
	mustSave(t, table)
	mustSave(t, table.ChangeColumn("column1", migrations.TypeString, nil))
	ok, err := a.HasColumn(ctx, "t", "column1")
	mustHave(t, true, ok, err, "HasColumn column1")
	mustSave(t, table.ChangeColumnObject("column1", migrations.NewColumn().SetName("column2").SetType(migrations.TypeString)))
	ok, err = a.HasColumn(ctx, "t", "column2")
	mustHave(t, true, ok, err, "HasColumn column2")

	toBool := migrations.NewTable("b", nil, a).AddColumn("column1", migrations.TypeInteger, migrations.Options{"default": 0})
	mustSave(t, toBool)
	mustSave(t, toBool.ChangeColumn("column1", migrations.TypeBoolean, migrations.Options{"default": "t", "null": true}))
	if c := postgresColumn(t, a, "b", "column1"); c.Null == nil || !*c.Null || fmt.Sprint(c.Default) != "1" {
		t.Errorf("boolean column = %+v", c)
	}

	for i, tc := range []struct {
		typ   string
		value string
	}{{migrations.TypeSmallInteger, "32767"}, {migrations.TypeInteger, "2147483647"}, {migrations.TypeBigInteger, "9223372036854775807"}} {
		name := "n" + string(rune('a'+i))
		tb := migrations.NewTable(name, nil, a).AddColumn("column1", migrations.TypeText, nil)
		mustSave(t, tb)
		if _, err := a.Connection().Execute(ctx, "INSERT INTO "+name+" (column1) VALUES (?)", tc.value); err != nil {
			t.Fatal(err)
		}
		mustSave(t, tb.ChangeColumn("column1", tc.typ, nil))
		if c := postgresColumn(t, a, name, "column1"); c.Type != tc.typ {
			t.Errorf("%s type = %s", tc.typ, c.Type)
		}
		if got := queryString(t, a, "SELECT column1::text FROM "+name); got != tc.value {
			t.Errorf("%s value = %s", tc.typ, got)
		}
	}

	def := migrations.NewTable("d", nil, a).
		AddColumn("column1", migrations.TypeString, nil).
		AddColumn("column2", migrations.TypeString, migrations.Options{"default": "Test"})
	mustSave(t, def)
	mustSave(t, def.
		ChangeColumnObject("column1", migrations.NewColumn().SetName("column1").SetType(migrations.TypeString).SetNull(true).SetDefault("Test")).
		ChangeColumnObject("column2", migrations.NewColumn().SetName("column2").SetType(migrations.TypeString)))
	if c := postgresColumn(t, a, "d", "column1"); c.Null == nil || !*c.Null || c.Default != "Test" {
		t.Errorf("column1 = %+v", c)
	}
	if c := postgresColumn(t, a, "d", "column2"); c.Default != nil {
		t.Errorf("column2 default = %#v", c.Default)
	}

	uuid := migrations.NewTable("u", nil, a).AddColumn("column1", migrations.TypeChar, migrations.Options{"default": nil, "limit": 36})
	mustSave(t, uuid)
	mustSave(t, uuid.ChangeColumn("column1", migrations.TypeUUID, migrations.Options{"default": nil, "null": true}))
	if c := postgresColumn(t, a, "u", "column1"); c.Type != schema.TypeUUID || c.Null == nil || !*c.Null || c.Default != nil {
		t.Errorf("uuid column = %+v", c)
	}
}

// Renaming keeps the case of names; renaming a missing column is an error;
// a removed column is gone.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testRenameColumn, Migrations/Db/Adapter/PostgresAdapterTest::testRenameColumnIsCaseSensitive, Migrations/Db/Adapter/PostgresAdapterTest::testRenamingANonExistentColumn, Migrations/Db/Adapter/PostgresAdapterTest::testDropColumn
func TestPostgresAdapterRenameAndRemoveColumn(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	table := migrations.NewTable("t", nil, a).
		AddColumn("column1", migrations.TypeString, nil).
		AddColumn("columnOne", migrations.TypeString, nil)
	mustSave(t, table)
	mustSave(t, table.RenameColumn("column1", "column2").RenameColumn("columnOne", "columnTwo"))
	for column, want := range map[string]bool{"column1": false, "column2": true, "columnOne": false, "columnTwo": true} {
		ok, err := a.HasColumn(ctx, "t", column)
		mustHave(t, want, ok, err, "HasColumn "+column)
	}
	err := migrations.NewTable("t", nil, a).RenameColumn("column1", "column3").Save(ctx)
	if !errors.Is(err, migrations.ErrInvalidArgument) || !strings.Contains(err.Error(), "the specified column does not exist: column1") {
		t.Fatalf("err = %v", err)
	}
	mustSave(t, migrations.NewTable("t", nil, a).RemoveColumn("column2"))
	ok, err := a.HasColumn(ctx, "t", "column2")
	mustHave(t, false, ok, err, "HasColumn after remove")
}

// Changing a column adds, changes or drops its identity. The plugin's
// cases are marked incomplete because CakePHP's dialect lacked identity
// columns; gocake's has them, so they run here.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnIdentity, Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnDropIdentity, Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnChangeIdentity
func TestPostgresAdapterChangeColumnIdentity(t *testing.T) {
	a := postgresAdapter(t)
	table := migrations.NewTable("t", nil, a).AddColumn("column1", migrations.TypeInteger, migrations.Options{"null": false})
	mustSave(t, table)
	mustSave(t, table.ChangeColumn("column1", migrations.TypeInteger, migrations.Options{"identity": true, "generated": migrations.GeneratedAlways}))
	if c := postgresColumn(t, a, "t", "column1"); !c.AutoIncrement || c.Generated != migrations.GeneratedAlways {
		t.Fatalf("column1 = %+v", c)
	}
	mustSave(t, table.ChangeColumn("column1", migrations.TypeInteger, migrations.Options{"identity": true, "generated": migrations.GeneratedByDefault}))
	if c := postgresColumn(t, a, "t", "column1"); !c.AutoIncrement || c.Generated != migrations.GeneratedByDefault {
		t.Fatalf("column1 after change = %+v", c)
	}
	mustSave(t, table.ChangeColumn("id", migrations.TypeInteger, migrations.Options{"identity": false}))
	if c := postgresColumn(t, a, "t", "id"); c.AutoIncrement {
		t.Fatalf("id = %+v", c)
	}
}

// A default value is data, never SQL: changing a column to a default that
// holds a newline, a statement separator, " NOT NULL" or " DEFAULT NULL"
// runs no other statement and stores the default exactly. The TYPE clause
// used to be cut out of the full definition with a regular expression that
// stopped at the newline, and PostgreSQL ran what followed as a statement
// of its own (REV-39).
func TestPostgresChangeColumnDefaultIsNotSQL(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	mustSave(t, migrations.NewTable("victim", nil, a).AddColumn("v", migrations.TypeString, nil))
	table := migrations.NewTable("t", nil, a).
		AddColumn("c", migrations.TypeString, nil).
		AddColumn("d", migrations.TypeString, nil)
	mustSave(t, table)
	injected := "x\n; DROP TABLE victim; --"
	kept := "a NOT NULL\nb DEFAULT NULL c"
	mustSave(t, table.
		ChangeColumn("c", migrations.TypeString, migrations.Options{"default": injected}).
		ChangeColumn("d", migrations.TypeString, migrations.Options{"default": kept, "null": false}))
	ok, err := a.HasTable(ctx, "victim")
	mustHave(t, true, ok, err, "HasTable victim")
	if c := postgresColumn(t, a, "t", "c"); c.Default != injected {
		t.Errorf("c default = %#v", c.Default)
	}
	if c := postgresColumn(t, a, "t", "d"); c.Default != kept || c.Null == nil || *c.Null {
		t.Errorf("d = %+v", c)
	}
}
