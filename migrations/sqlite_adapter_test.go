package migrations_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

func mustHave(t *testing.T, want bool, got bool, err error, what string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	if got != want {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testCreatingTheSchemaTableOnConnect
//
// Connecting creates the table that records migrations, and creates it
// again when it has gone, so `migrate` works on an empty database.
func TestSqliteAdapterCreatesTheSchemaTableOnConnect(t *testing.T) {
	ctx := context.Background()
	dsn := testdb.New(t, "sqlite")
	conn, err := database.Open("test", dsn)
	if err != nil {
		t.Fatal(err)
	}
	a, err := migrations.NewSqliteAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err := a.HasTable(ctx, a.SchemaTableName())
	mustHave(t, true, ok, err, "HasTable(phinxlog)")
	if err := a.DropTable(ctx, a.SchemaTableName()); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasTable(ctx, a.SchemaTableName())
	mustHave(t, false, ok, err, "HasTable(phinxlog) after drop")
	_ = conn.Close()

	conn, err = database.Open("test", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if a, err = migrations.NewSqliteAdapter(conn, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasTable(ctx, a.SchemaTableName())
	mustHave(t, true, ok, err, "HasTable(phinxlog) after reconnecting")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testSchemaTableIsCreatedWithPrimaryKey
//
// The version is the schema table's primary key, so one migration cannot
// be recorded twice.
func TestSqliteAdapterSchemaTablePrimaryKey(t *testing.T) {
	a := sqliteAdapter(t)
	ok, err := a.HasIndex(context.Background(), a.SchemaTableName(), "version")
	mustHave(t, true, ok, err, "HasIndex(phinxlog, version)")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testQuoteTableName, Migrations/Db/Adapter/SqliteAdapterTest::testQuoteColumnName
//
// Identifiers are quoted the SQLite way so that reserved words work as
// table and column names.
func TestSqliteAdapterQuoting(t *testing.T) {
	a := sqliteAdapter(t)
	if got := a.QuoteTableName("test_table"); got != `"test_table"` {
		t.Fatalf("QuoteTableName = %s", got)
	}
	if got := a.QuoteColumnName("test_column"); got != `"test_column"` {
		t.Fatalf("QuoteColumnName = %s", got)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testCreateTable
//
// A new table gets an `id` primary key unless told otherwise, as every
// CakePHP table expects.
func TestSqliteAdapterCreateTable(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	if err := migrations.NewTable("ntable", nil, a).
		AddColumn("realname", migrations.TypeString, nil).
		AddColumn("email", migrations.TypeInteger, nil).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err := a.HasTable(ctx, "ntable")
	mustHave(t, true, ok, err, "HasTable(ntable)")
	for _, c := range []string{"id", "realname", "email"} {
		ok, err := a.HasColumn(ctx, "ntable", c)
		mustHave(t, true, ok, err, "HasColumn("+c+")")
	}
	ok, err = a.HasColumn(ctx, "ntable", "address")
	mustHave(t, false, ok, err, "HasColumn(address)")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithNoPrimaryKey
//
// `id: false` leaves the id column out, for join tables.
func TestSqliteAdapterCreateTableWithNoPrimaryKey(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	if err := migrations.NewTable("atable", migrations.Options{"id": false}, a).
		AddColumn("user_id", migrations.TypeInteger, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err := a.HasColumn(ctx, "atable", "id")
	mustHave(t, false, ok, err, "HasColumn(id)")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithMultiplePrimaryKeys
//
// A composite primary key, as a join table has, covers its columns in the
// order given.
func TestSqliteAdapterCreateTableWithMultiplePrimaryKeys(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	if err := migrations.NewTable("table1", migrations.Options{"id": false, "primary_key": []string{"user_id", "tag_id"}}, a).
		AddColumn("user_id", migrations.TypeInteger, nil).
		AddColumn("tag_id", migrations.TypeInteger, nil).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		columns []string
		want    bool
	}{
		{[]string{"user_id", "tag_id"}, true},
		{[]string{"USER_ID", "tag_id"}, true},
		{[]string{"tag_id", "USER_ID"}, false},
		{[]string{"tag_id", "user_email"}, false},
	} {
		ok, err := a.HasIndex(ctx, "table1", tc.columns...)
		mustHave(t, tc.want, ok, err, "HasIndex")
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithPrimaryKeyAsUuid, Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithPrimaryKeyAsBinaryUuid
//
// A primary key need not be an integer: UUID keys are indexed too.
func TestSqliteAdapterCreateTableWithUUIDPrimaryKey(t *testing.T) {
	ctx := context.Background()
	for _, typ := range []string{migrations.TypeUUID, migrations.TypeBinaryUUID} {
		a := sqliteAdapter(t)
		if err := migrations.NewTable("ztable", migrations.Options{"id": false, "primary_key": "id"}, a).
			AddColumn("id", typ, nil).Save(ctx); err != nil {
			t.Fatal(err)
		}
		ok, err := a.HasColumn(ctx, "ztable", "id")
		mustHave(t, true, ok, err, typ+": HasColumn(id)")
		ok, err = a.HasIndex(ctx, "ztable", "id")
		mustHave(t, true, ok, err, typ+": HasIndex(id)")
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithMultipleIndexes, Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithUniqueIndexes, Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableWithNamedIndexes
//
// Indexes declared with a new table exist once it is created, under their
// own name when they have one.
func TestSqliteAdapterCreateTableWithIndexes(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	if err := migrations.NewTable("table1", nil, a).
		AddColumn("email", migrations.TypeString, nil).
		AddColumn("name", migrations.TypeString, nil).
		AddIndex([]string{"email"}, nil).
		AddIndex([]string{"name"}, nil).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		columns []string
		want    bool
	}{
		{[]string{"email"}, true},
		{[]string{"name"}, true},
		{[]string{"email", "user_email"}, false},
		{[]string{"email", "user_name"}, false},
	} {
		ok, err := a.HasIndex(ctx, "table1", tc.columns...)
		mustHave(t, tc.want, ok, err, "HasIndex")
	}

	a = sqliteAdapter(t)
	if err := migrations.NewTable("table1", nil, a).
		AddColumn("email", migrations.TypeString, nil).
		AddIndex([]string{"email"}, migrations.Options{"unique": true}).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err := a.HasIndex(ctx, "table1", "email")
	mustHave(t, true, ok, err, "unique HasIndex(email)")
	ok, err = a.HasIndex(ctx, "table1", "email", "user_email")
	mustHave(t, false, ok, err, "unique HasIndex(email, user_email)")
	if _, err := a.Connection().Execute(ctx, `INSERT INTO "table1" ("email") VALUES ('a'), ('a')`); err == nil {
		t.Fatal("a unique index accepted a duplicate")
	}

	a = sqliteAdapter(t)
	if err := migrations.NewTable("table1", nil, a).
		AddColumn("email", migrations.TypeString, nil).
		AddIndex([]string{"email"}, migrations.Options{"name": "myemailindex"}).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasIndex(ctx, "table1", "email")
	mustHave(t, true, ok, err, "named HasIndex(email)")
	ok, err = a.HasIndexByName(ctx, "table1", "myemailindex")
	mustHave(t, true, ok, err, "HasIndexByName(myemailindex)")
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testGetColumnTypes
//
// The adapter accepts exactly the column types SQLite can store.
func TestSqliteAdapterColumnTypes(t *testing.T) {
	got := sqliteAdapter(t).ColumnTypes()
	want := []string{
		migrations.TypeBigInteger, migrations.TypeBinary, migrations.TypeBlob, migrations.TypeBoolean,
		migrations.TypeChar, migrations.TypeDate, migrations.TypeDatetime, migrations.TypeDecimal,
		migrations.TypeDouble, migrations.TypeFloat, migrations.TypeInteger, migrations.TypeJSON,
		migrations.TypeJSONB, migrations.TypeSmallInteger, migrations.TypeString, migrations.TypeText,
		migrations.TypeTime, migrations.TypeUUID, migrations.TypeBinaryUUID, migrations.TypeTimestamp,
		migrations.TypeTinyInteger, migrations.TypeVarbinary,
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("ColumnTypes() = %v, want %v", got, want)
	}
}

// Recording a migration up inserts its row and down deletes it; the log
// reads back in version order.
func TestSqliteAdapterMigratedAndVersionLog(t *testing.T) {
	ctx := context.Background()
	a := sqliteAdapter(t)
	start := time.Date(2024, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, v := range []int64{20240102000000, 20240101000000} {
		if err := a.Migrated(ctx, v, "M"+string(rune('A'+v%7)), migrations.DirectionUp, start, start.Add(time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	log, err := a.VersionLog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Version != 20240101000000 || log[1].Version != 20240102000000 ||
		log[0].StartTime == "" || log[0].Breakpoint {
		t.Fatalf("log = %+v", log)
	}
	if err := a.Migrated(ctx, 20240101000000, "", migrations.DirectionDown, start, start); err != nil {
		t.Fatal(err)
	}
	if log, err = a.VersionLog(ctx); err != nil || len(log) != 1 || log[0].Version != 20240102000000 {
		t.Fatalf("after down: %+v, %v", log, err)
	}
}
