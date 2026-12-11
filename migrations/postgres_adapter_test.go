package migrations_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

// postgresAdapter returns a connected adapter on a fresh PostgreSQL
// database.
func postgresAdapter(t *testing.T) *migrations.PostgresAdapter {
	t.Helper()
	conn, err := database.Open("test", testdb.New(t, "postgres"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	a, err := migrations.NewPostgresAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(context.Background()); err != nil {
		t.Fatal(err)
	}
	return a
}

// queryString reads the first column of the first row of a query.
func queryString(t *testing.T, a migrations.Adapter, query string, args ...any) string {
	t.Helper()
	rows, err := a.Connection().Query(context.Background(), query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var s *string
	if rows.Next() {
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if s == nil {
		return ""
	}
	return *s
}

// `migrate` on an empty PostgreSQL database creates phinxlog, keyed by
// version, and creates it again when it has gone.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testCreatingTheSchemaTableOnConnect, Migrations/Db/Adapter/PostgresAdapterTest::testSchemaTableIsCreatedWithPrimaryKey, Migrations/Db/Adapter/PostgresAdapterTest::testConnection
func TestPostgresAdapterCreatesTheSchemaTableOnConnect(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	if a.Connection() == nil {
		t.Fatal("no connection")
	}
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

// Table names are always qualified with their schema, so that a migration
// works whatever the search path is.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testQuoteTableName, Migrations/Db/Adapter/PostgresAdapterTest::testQuoteColumnName, Migrations/Db/Adapter/PostgresAdapterTest::testQuoteSchemaName, Migrations/Db/Adapter/PostgresAdapterTest::testGetGlobalSchemaName
func TestPostgresAdapterQuoting(t *testing.T) {
	a := postgresAdapter(t)
	for _, tt := range []struct{ got, want string }{
		{a.QuoteTableName("table"), `"public"."table"`},
		{a.QuoteTableName("table.table"), `"table"."table"`},
		{a.QuoteColumnName("string"), `"string"`},
		{a.QuoteColumnName("string.string"), `"string"."string"`},
		{a.QuoteSchemaName("schema"), `"schema"`},
		{a.QuoteSchemaName("schema.schema"), `"schema"."schema"`},
	} {
		if tt.got != tt.want {
			t.Errorf("got %s, want %s", tt.got, tt.want)
		}
	}
	conn, err := database.Open("other", "postgres://user:pass@localhost/db?schema=test_schema")
	if err != nil {
		t.Fatal(err)
	}
	other, err := migrations.NewPostgresAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if got := other.QuoteTableName("table"); got != `"test_schema"."table"` {
		t.Errorf("QuoteTableName with schema test_schema = %s", got)
	}
}

// A new table gets an identity `id` (or the named column) as its primary
// key; a table in another schema works the same.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testCreateTable, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableCustomIdColumn, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testCreateSchema, Migrations/Db/Adapter/PostgresAdapterTest::testDropSchema
func TestPostgresAdapterCreateTable(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	if err := a.CreateSchema(ctx, "nschema"); err != nil {
		t.Fatal(err)
	}
	ok, err := a.HasSchema(ctx, "nschema")
	mustHave(t, true, ok, err, "HasSchema(nschema)")
	for _, tt := range []struct {
		table   string
		options migrations.Options
		id      string
	}{
		{"ntable", nil, "id"},
		{"custom_table", migrations.Options{"id": "custom_id"}, "custom_id"},
		{"nschema.ntable", nil, "id"},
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
		ok, err = a.HasIndex(ctx, tt.table, tt.id)
		mustHave(t, true, ok, err, "HasIndex("+tt.id+")")
	}
	// The id is an identity: rows get ids without naming one.
	if _, err := a.Connection().Execute(ctx, `INSERT INTO "ntable" ("realname") VALUES ('a'), ('b')`); err != nil {
		t.Fatal(err)
	}
	if got := queryString(t, a, `SELECT max("id")::text FROM "ntable"`); got != "2" {
		t.Errorf("max(id) = %s, want 2", got)
	}
	ok, err = a.HasTable(ctx, "ntable_missing")
	mustHave(t, false, ok, err, "HasTable(ntable_missing)")
	if err := a.DropSchema(ctx, "nschema"); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasSchema(ctx, "nschema")
	mustHave(t, false, ok, err, "HasSchema(nschema) after drop")
}

// Join tables have no id and a composite key; naming the implicit id as the primary key is the same as leaving it out,
// and uuid keys of each kind work. The plugin's PostgreSQL hasIndex matches
// the key's columns in any order; gocake's HasIndex wants them in order on
// every database (specs/migrations-adapters.md, REV-34b).
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithNoPrimaryKey, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithMultiplePrimaryKeys, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithPrimaryKeySetToImplicitId, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithPrimaryKeyArraySetToImplicitId, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithMultiplePrimaryKeysWithSchema
func TestPostgresAdapterPrimaryKeys(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	if err := migrations.NewTable("atable", migrations.Options{"id": false}, a).
		AddColumn("user_id", migrations.TypeInteger, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err := a.HasColumn(ctx, "atable", "id")
	mustHave(t, false, ok, err, "HasColumn(atable, id)")

	if err := a.CreateSchema(ctx, "schema1"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"table1", "schema1.table1"} {
		if err := migrations.NewTable(table, migrations.Options{"id": false, "primary_key": []string{"user_id", "tag_id"}}, a).
			AddColumn("user_id", migrations.TypeInteger, migrations.Options{"null": false}).
			AddColumn("tag_id", migrations.TypeInteger, migrations.Options{"null": false}).
			Save(ctx); err != nil {
			t.Fatal(err)
		}
		ok, err = a.HasIndex(ctx, table, "user_id", "tag_id")
		mustHave(t, true, ok, err, "HasIndex("+table+", user_id, tag_id)")
		ok, err = a.HasIndex(ctx, table, "tag_id", "user_id")
		mustHave(t, false, ok, err, "HasIndex("+table+", tag_id, user_id)")
		ok, err = a.HasIndex(ctx, table, "tag_id", "user_email")
		mustHave(t, false, ok, err, "HasIndex("+table+", tag_id, user_email)")
	}
	ok, err = a.HasIndexByName(ctx, "table1", "table1_pkey")
	mustHave(t, true, ok, err, "HasIndexByName(table1_pkey)")

	for _, tt := range []struct {
		table   string
		options migrations.Options
	}{
		{"ztable", migrations.Options{"primary_key": "id"}},
		{"ztable2", migrations.Options{"primary_key": []string{"id"}}},
	} {
		if err := migrations.NewTable(tt.table, tt.options, a).
			AddColumn("user_id", migrations.TypeInteger, nil).Save(ctx); err != nil {
			t.Fatal(err)
		}
		ok, err = a.HasIndex(ctx, tt.table, "id")
		mustHave(t, true, ok, err, "HasIndex("+tt.table+", id)")
	}
}

// The plugin refuses an auto-increment id next to a different primary key.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithConflictingPrimaryKeys, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithMultiplePrimaryKeyArraySetToImplicitId
func TestPostgresAdapterConflictingPrimaryKeys(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	for _, pk := range []any{"user_id", []string{"id", "user_id"}} {
		err := migrations.NewTable("atable", migrations.Options{"primary_key": pk}, a).
			AddColumn("user_id", migrations.TypeInteger, nil).Save(ctx)
		if !errors.Is(err, migrations.ErrInvalidArgument) || !strings.Contains(err.Error(), "you cannot enable an auto incrementing ID field and a primary key") {
			t.Errorf("primary_key %v: err = %v", pk, err)
		}
	}
}

// uuid, binaryuuid and nativeuuid are all PostgreSQL's UUID, usable as a
// primary key.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithPrimaryKeyAsUuid, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithPrimaryKeyAsBinaryUuid, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithPrimaryKeyAsNativeUuid
func TestPostgresAdapterUUIDPrimaryKeys(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	for _, typ := range []string{migrations.TypeUUID, migrations.TypeBinaryUUID, migrations.TypeNativeUUID} {
		table := "z" + typ
		if err := migrations.NewTable(table, migrations.Options{"id": false, "primary_key": "id"}, a).
			AddColumn("id", typ, migrations.Options{"null": false}).
			AddColumn("user_id", migrations.TypeInteger, nil).Save(ctx); err != nil {
			t.Fatal(err)
		}
		ok, err := a.HasIndex(ctx, table, "id")
		mustHave(t, true, ok, err, "HasIndex("+table+", id)")
		if got := queryString(t, a, `SELECT data_type::text FROM information_schema.columns WHERE table_name = ? AND column_name = 'id'`, table); got != "uuid" {
			t.Errorf("%s.id is %s, want uuid", table, got)
		}
	}
}

// Indexes are separate CREATE INDEX statements named <table>_<columns>
// unless named; order, WHERE and CONCURRENTLY reach the SQL.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithMultipleIndexes, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithUniqueIndexes, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithNamedIndexes, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithIndexNullOrdering, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithIndexConcurrently, Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableIndexWithWhere
func TestPostgresAdapterCreateTableWithIndexes(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	if err := migrations.NewTable("table1", nil, a).
		AddColumn("email", migrations.TypeString, nil).
		AddColumn("name", migrations.TypeString, nil).
		AddIndex([]string{"email"}, nil).
		AddIndex([]string{"name"}, migrations.Options{"unique": true}).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	for _, c := range [][]string{{"email"}, {"name"}} {
		ok, err := a.HasIndex(ctx, "table1", c...)
		mustHave(t, true, ok, err, "HasIndex("+c[0]+")")
	}
	ok, err := a.HasIndex(ctx, "table1", "email", "user_email")
	mustHave(t, false, ok, err, "HasIndex(email, user_email)")
	ok, err = a.HasIndexByName(ctx, "table1", "table1_email")
	mustHave(t, true, ok, err, "HasIndexByName(table1_email)")
	if def := queryString(t, a, "SELECT indexdef FROM pg_indexes WHERE indexname = 'table1_name'"); !strings.HasPrefix(def, "CREATE UNIQUE INDEX") {
		t.Errorf("table1_name = %s", def)
	}

	if err := migrations.NewTable("table2", nil, a).
		AddColumn("email", migrations.TypeString, nil).
		AddColumn("is_verified", migrations.TypeBoolean, nil).
		AddIndex([]string{"email"}, migrations.Options{"name": "myemailindex", "order": map[string]string{"email": "ASC NULLS FIRST"}}).
		AddIndex([]string{"is_verified", "email"}, migrations.Options{"unique": true, "where": "is_verified = true"}).
		AddIndex([]string{"is_verified"}, migrations.Options{"unique": true, "concurrently": true}).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err = a.HasIndexByName(ctx, "table2", "myemailindex")
	mustHave(t, true, ok, err, "HasIndexByName(myemailindex)")
	if def := queryString(t, a, "SELECT indexdef FROM pg_indexes WHERE indexname = 'myemailindex'"); !strings.Contains(def, "(email NULLS FIRST)") {
		t.Errorf("myemailindex = %s", def)
	}
	if def := queryString(t, a, "SELECT indexdef FROM pg_indexes WHERE indexname = 'table2_is_verified_email'"); !strings.HasPrefix(def, "CREATE UNIQUE INDEX") || !strings.HasSuffix(def, "WHERE (is_verified = true)") {
		t.Errorf("table2_is_verified_email = %s", def)
	}
	ok, err = a.HasIndexByName(ctx, "table2", "table2_is_verified")
	mustHave(t, true, ok, err, "HasIndexByName(table2_is_verified)")
}

// Table and column comments are set with COMMENT ON, also on reserved
// names, and do not leak from one table to the next.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testCreateTableWithComment, Migrations/Db/Adapter/PostgresAdapterTest::testCanAddColumnComment, Migrations/Db/Adapter/PostgresAdapterTest::testCanAddMultipleCommentsToOneTable, Migrations/Db/Adapter/PostgresAdapterTest::testCanAddCommentForColumnWithReservedName, Migrations/Db/Adapter/PostgresAdapterTest::testColumnsAreResetBetweenTables
func TestPostgresAdapterComments(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	if err := migrations.NewTable("ntable", migrations.Options{"comment": "Table comment"}, a).
		AddColumn("comment1", migrations.TypeString, migrations.Options{"comment": "first comment"}).
		AddColumn("comment2", migrations.TypeString, migrations.Options{"comment": `Comments from column "comment2"`}).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("user", nil, a).
		AddColumn("index", migrations.TypeString, migrations.Options{"comment": "reserved"}).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("things", nil, a).
		AddColumn("speed", migrations.TypeInteger, nil).Save(ctx); err != nil {
		t.Fatal(err)
	}
	if got := queryString(t, a, "SELECT obj_description('ntable'::regclass, 'pg_class')"); got != "Table comment" {
		t.Errorf("table comment = %q", got)
	}
	columnComment := `SELECT col_description(?::regclass, (SELECT ordinal_position FROM information_schema.columns
		WHERE table_name = ? AND column_name = ?)::int)`
	for _, tt := range []struct{ table, column, want string }{
		{"ntable", "comment1", "first comment"},
		{"ntable", "comment2", `Comments from column "comment2"`},
		{"user", "index", "reserved"},
		{"things", "speed", ""},
	} {
		if got := queryString(t, a, columnComment, `"`+tt.table+`"`, tt.table, tt.column); got != tt.want {
			t.Errorf("%s.%s comment = %q, want %q", tt.table, tt.column, got, tt.want)
		}
	}
}

// A timestamp keeps its time zone only when asked to.
//
// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testTimestampWithTimezone
func TestPostgresAdapterTimestampWithTimezone(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
	if err := migrations.NewTable("tztable", migrations.Options{"id": false}, a).
		AddColumn("timestamp_tz", migrations.TypeTimestamp, migrations.Options{"timezone": true}).
		AddColumn("time_notz", migrations.TypeTimestamp, nil).
		Save(ctx); err != nil {
		t.Fatal(err)
	}
	for column, want := range map[string]string{"timestamp_tz": "timestamp with time zone", "time_notz": "timestamp without time zone"} {
		if got := queryString(t, a, "SELECT data_type::text FROM information_schema.columns WHERE table_name = 'tztable' AND column_name = ?", column); got != want {
			t.Errorf("%s is %s, want %s", column, got, want)
		}
	}
}

// The adapter accepts PostgreSQL's own types and arrays of supported ones.
func TestPostgresAdapterColumnTypes(t *testing.T) {
	a := postgresAdapter(t)
	for typ, want := range map[string]bool{
		migrations.TypeJSONB: true, migrations.TypeInet: true, migrations.TypeInterval: true,
		"integer[]": true, "string[][]": true, "nosuch[]": false, migrations.TypeEnum: false,
	} {
		if got := a.IsValidColumnType(migrations.NewColumn().SetType(typ)); got != want {
			t.Errorf("IsValidColumnType(%s) = %v, want %v", typ, got, want)
		}
	}
}

// Migrations recorded on PostgreSQL read back in version order with their
// times as on the other servers.
func TestPostgresAdapterVersionLog(t *testing.T) {
	ctx := context.Background()
	a := postgresAdapter(t)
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
	if len(log) != 2 || log[0].Version != 20240101000000 || len(log[0].MigrationName) != 100 || log[0].Breakpoint || log[0].StartTime != "2024-01-01 12:00:00" {
		t.Fatalf("VersionLog() = %+v", log)
	}
	if err := a.Migrated(ctx, 20240101000000, "", migrations.DirectionDown, testTime, testTime); err != nil {
		t.Fatal(err)
	}
	if log, err = a.VersionLog(ctx); err != nil || len(log) != 1 {
		t.Fatalf("after down: %+v, %v", log, err)
	}
}

// NewAdapter picks the PostgreSQL adapter for the Postgres driver.
func TestNewAdapterPostgres(t *testing.T) {
	conn, err := database.Open("offline", "postgres://user:pass@localhost/offline")
	if err != nil {
		t.Fatal(err)
	}
	a, err := migrations.NewAdapter(conn, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := a.(*migrations.PostgresAdapter); !ok {
		t.Errorf("NewAdapter = %T", a)
	}
}
