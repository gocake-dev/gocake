package adaptertest

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAdapterType, Migrations/Db/Adapter/PostgresAdapterTest::testHasDatabase, Migrations/Db/Adapter/PostgresAdapterTest::testDropDatabase, Migrations/Db/Adapter/PostgresAdapterTest::testDropAllSchemas, Migrations/Db/Adapter/PostgresAdapterTest::testQueryBuilder, Migrations/Db/Adapter/PostgresAdapterTest::testQueryWithParams
func TestPostgresLifecycleSchemasAndQueries(t *testing.T) {
	ctx := context.Background()
	a := newPostgresAdapter(t)
	if a.AdapterType() != "postgres" {
		t.Fatalf("AdapterType = %q, want postgres", a.AdapterType())
	}

	dbName := randDBName("_pg")
	t.Cleanup(func() { _ = a.DropDatabase(context.Background(), dbName) })
	if err := a.CreateDatabase(ctx, dbName, migrations.Options{"charset": "utf8"}); err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if has, err := a.HasDatabase(ctx, dbName); err != nil || !has {
		t.Fatalf("HasDatabase = (%v, %v)", has, err)
	}
	if err := a.DropDatabase(ctx, dbName); err != nil {
		t.Fatalf("DropDatabase: %v", err)
	}
	if has, err := a.HasDatabase(ctx, dbName); err != nil || has {
		t.Fatalf("HasDatabase after drop = (%v, %v)", has, err)
	}

	// QueryBuilder + QueryWithParams.
	mustSave(t, migrations.NewTable("pg_qb", nil, a).AddColumn("name", migrations.TypeString, nil))
	if _, err := a.InsertBuilder("pg_qb").Insert("name").Values(map[string]any{"name": "one"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdateBuilder("pg_qb").Set("name", "two").Where(map[string]any{"name": "one"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}
	stmt, err := a.Query(ctx, "SELECT name FROM pg_qb WHERE name = ?", "two")
	if err != nil {
		t.Fatal(err)
	}
	if !stmt.Next() {
		t.Fatal("Query with params returned no row")
	}
	_ = stmt.Close()
	if _, err := a.DeleteBuilder("pg_qb").Where(map[string]any{"name": "two"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}

	// DropAllSchemas on a fresh postgres adapter.
	a2 := newPostgresAdapter(t)
	if err := a2.CreateSchema(ctx, "custom_s"); err != nil {
		t.Fatal(err)
	}
	if err := a2.DropAllSchemas(ctx); err != nil {
		t.Fatal(err)
	}
	if has, err := a2.HasSchema(ctx, "custom_s"); err != nil || has {
		t.Fatalf("HasSchema(custom_s) after DropAllSchemas = (%v, %v)", has, err)
	}
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddComment, Migrations/Db/Adapter/PostgresAdapterTest::testChangeComment, Migrations/Db/Adapter/PostgresAdapterTest::testDropComment, Migrations/Db/Adapter/PostgresAdapterTest::testRenameTable, Migrations/Db/Adapter/PostgresAdapterTest::testRenameTableWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testRenameMixedCaseTableAndColumns
func TestPostgresCommentsAndRenames(t *testing.T) {
	ctx := context.Background()
	a := newPostgresAdapter(t)

	mustSave(t, migrations.NewTable("pg_comm", migrations.Options{"comment": "first comment"}, a).
		AddColumn("name", migrations.TypeString, nil))
	row, err := a.FetchRow(ctx, "SELECT obj_description('public.pg_comm'::regclass) AS c")
	if err != nil || fmt.Sprint(row["c"]) != "first comment" {
		t.Fatalf("initial comment = (%+v, %v)", row, err)
	}
	updated := "second comment"
	mustUpdate(t, migrations.NewTable("pg_comm", nil, a).ChangeComment(&updated))
	row, err = a.FetchRow(ctx, "SELECT obj_description('public.pg_comm'::regclass) AS c")
	if err != nil || fmt.Sprint(row["c"]) != "second comment" {
		t.Fatalf("updated comment = (%+v, %v)", row, err)
	}
	mustUpdate(t, migrations.NewTable("pg_comm", nil, a).ChangeComment(nil))
	row, err = a.FetchRow(ctx, "SELECT obj_description('public.pg_comm'::regclass) AS c")
	if err != nil || row["c"] != nil {
		t.Fatalf("dropped comment = (%+v, %v)", row, err)
	}

	// Rename table.
	mustUpdate(t, migrations.NewTable("pg_comm", nil, a).Rename("pg_comm_renamed"))
	if ok, _ := a.HasTable(ctx, "pg_comm_renamed"); !ok {
		t.Fatal("pg_comm_renamed missing")
	}

	// Rename table with schema.
	if err := a.CreateSchema(ctx, "alt"); err != nil {
		t.Fatal(err)
	}
	mustSave(t, migrations.NewTable("alt.t1", nil, a).AddColumn("v", migrations.TypeString, nil))
	mustUpdate(t, migrations.NewTable("alt.t1", nil, a).Rename("t2"))
	if ok, _ := a.HasTable(ctx, "alt.t2"); !ok {
		t.Fatal("alt.t2 missing after schema rename")
	}

	// Mixed-case table & column rename.
	mustSave(t, migrations.NewTable("OrganizationSettings", nil, a).AddColumn("SettingType", migrations.TypeString, nil))
	mustUpdate(t, migrations.NewTable("OrganizationSettings", nil, a).RenameColumn("SettingType", "SettingTypeId"))
	if ok, _ := a.HasColumn(ctx, "OrganizationSettings", "SettingTypeId"); !ok {
		t.Fatal("SettingTypeId missing")
	}
	if ok, _ := a.HasColumn(ctx, "OrganizationSettings", "SettingType"); ok {
		t.Fatal("SettingType should be gone")
	}
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testTruncateTable, Migrations/Db/Adapter/PostgresAdapterTest::testTruncateTableWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testInsertDataWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testTimestampWithTimezoneWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testGetColumns, Migrations/Db/Adapter/PostgresAdapterTest::testGetColumnsWithSchema
func TestPostgresTruncateSchemaAndColumns(t *testing.T) {
	ctx := context.Background()
	a := newPostgresAdapter(t)
	if err := a.CreateSchema(ctx, "alt"); err != nil {
		t.Fatal(err)
	}

	mustSave(t, migrations.NewTable("pg_trunc", nil, a).AddColumn("name", migrations.TypeString, nil).
		Insert(migrations.Row{"name": "a"}, migrations.Row{"name": "b"}))
	if err := migrations.NewTable("pg_trunc", nil, a).Truncate(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := a.FetchAll(ctx, "SELECT * FROM pg_trunc")
	if err != nil || len(rows) != 0 {
		t.Fatalf("pg_trunc rows = (%+v, %v)", rows, err)
	}

	mustSave(t, migrations.NewTable("alt.events", nil, a).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 100}).
		AddColumn("occurred_at", migrations.TypeTimestamp, migrations.Options{"timezone": true}).
		Insert(migrations.Row{"title": "launch"}))
	cols, err := a.Columns(ctx, "alt.events")
	if err != nil || len(cols) != 3 {
		t.Fatalf("alt.events cols = (%+v, %v)", cols, err)
	}
	if !cols[2].IsTimezone() {
		t.Fatalf("occurred_at should have timezone=true")
	}
	if err := migrations.NewTable("alt.events", nil, a).Truncate(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err = a.FetchAll(ctx, `SELECT * FROM "alt"."events"`)
	if err != nil || len(rows) != 0 {
		t.Fatalf("alt.events rows after truncate = (%+v, %v)", rows, err)
	}
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testDumpCreateTable, Migrations/Db/Adapter/PostgresAdapterTest::testDumpCreateTableWithSchema, Migrations/Db/Adapter/PostgresAdapterTest::testDumpInsert, Migrations/Db/Adapter/PostgresAdapterTest::testDumpBulkinsert, Migrations/Db/Adapter/PostgresAdapterTest::testDumpCreateTableAndThenInsert
func TestPostgresDryRunDump(t *testing.T) {
	ctx := context.Background()
	a := newPostgresAdapter(t)
	io, out, _ := newTestIO()
	a.SetIO(io)

	a.SetOptions(migrations.Options{"dryrun": true})
	mustSave(t, migrations.NewTable("dry_pg", nil, a).AddColumn("col1", migrations.TypeString, nil))
	if !strings.Contains(out.String(), `CREATE TABLE "public"."dry_pg"`) {
		t.Fatalf("dry-run create = %q", out.String())
	}

	out.Reset()
	mustSave(t, migrations.NewTable("myschema.dry_pg", nil, a).AddColumn("col1", migrations.TypeString, nil))
	if !strings.Contains(out.String(), `CREATE TABLE "myschema"."dry_pg"`) {
		t.Fatalf("dry-run schema create = %q", out.String())
	}

	out.Reset()
	mustSave(t, migrations.NewTable("dry_pg_both", migrations.Options{"id": false, "primary_key": []string{"col1"}}, a).
		AddColumn("col1", migrations.TypeString, migrations.Options{"null": false}).
		AddColumn("col2", migrations.TypeInteger, nil))
	mustSave(t, migrations.NewTable("dry_pg_both", nil, a).Insert(migrations.Row{"col1": "a", "col2": 1}))
	if !strings.Contains(out.String(), `CREATE TABLE "public"."dry_pg_both"`) || !strings.Contains(out.String(), `INSERT INTO "public"."dry_pg_both"`) {
		t.Fatalf("dry-run create+insert = %q", out.String())
	}

	a.SetOptions(migrations.Options{"dryrun": false})
	realTbl := migrations.NewTable("real_pg", nil, a)
	mustSave(t, realTbl.AddColumn("name", migrations.TypeString, nil).AddColumn("num", migrations.TypeInteger, nil))

	out.Reset()
	a.SetOptions(migrations.Options{"dryrun": true})
	if err := a.Insert(ctx, realTbl.Def(), migrations.Row{"name": "x", "num": 1}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `INSERT INTO "public"."real_pg"`) {
		t.Fatalf("dry-run insert = %q", out.String())
	}
	out.Reset()
	if err := a.BulkInsert(ctx, realTbl.Def(), []migrations.Row{{"name": "a", "num": 1}, {"name": "b", "num": 2}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `VALUES ('a', 1), ('b', 2);`) {
		t.Fatalf("dry-run bulkinsert = %q", out.String())
	}
	rows, err := a.FetchAll(ctx, "SELECT * FROM real_pg")
	if err != nil || len(rows) != 0 {
		t.Fatalf("dry-run inserted rows: %+v", rows)
	}
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddColumnIdentity, Migrations/Db/Adapter/PostgresAdapterTest::testAddColumnWithAutoIdentity, Migrations/Db/Adapter/PostgresAdapterTest::testAddColumnJsonbCompat, Migrations/Db/Adapter/PostgresAdapterTest::testAddStringWithLimit, Migrations/Db/Adapter/PostgresAdapterTest::testAddTimestampWithPrecision, Migrations/Db/Adapter/PostgresAdapterTest::testSerialAliases
func TestPostgresColumnTypesIdentityAndSerials(t *testing.T) {
	ctx := context.Background()
	a := newPostgresAdapter(t)

	mustSave(t, migrations.NewTable("pg_auto", nil, a).
		AddColumn("config", migrations.TypeJSONB, nil).
		AddColumn("short_str", migrations.TypeString, migrations.Options{"limit": 42}).
		AddColumn("ts_prec", migrations.TypeTimestamp, migrations.Options{"precision": 3}))
	cols, err := a.Columns(ctx, "pg_auto")
	if err != nil || len(cols) != 4 {
		t.Fatalf("pg_auto cols = (%+v, %v)", cols, err)
	}
	if !cols[0].IsIdentity() || cols[0].Generated() != migrations.GeneratedByDefault {
		t.Fatalf("id identity = (%v, %q)", cols[0].IsIdentity(), cols[0].Generated())
	}
	if cols[1].Type() != migrations.TypeJSON {
		t.Fatalf("jsonb compat type = %q, want json", cols[1].Type())
	}
	if lim, ok := cols[2].Limit(); !ok || lim != 42 {
		t.Fatalf("short_str limit = (%d, %v), want 42", lim, ok)
	}
	if prec, ok := cols[3].Precision(); !ok || prec != 3 {
		t.Fatalf("ts_prec precision = (%d, %v), want 3", prec, ok)
	}

	// AddColumn with identity ALWAYS.
	mustSave(t, migrations.NewTable("pg_ident_add", migrations.Options{"id": false}, a).
		AddColumn("name", migrations.TypeString, nil))
	mustUpdate(t, migrations.NewTable("pg_ident_add", nil, a).
		AddColumn("seq_id", migrations.TypeInteger, migrations.Options{"identity": true, "generated": migrations.GeneratedAlways, "null": false}))
	cols, err = a.Columns(ctx, "pg_ident_add")
	if err != nil || len(cols) != 2 || !cols[1].IsIdentity() || cols[1].Generated() != migrations.GeneratedAlways {
		t.Fatalf("pg_ident_add cols = (%+v, %v)", cols, err)
	}

	// Serial aliases across smallinteger, integer, biginteger.
	for _, typ := range []string{migrations.TypeSmallInteger, migrations.TypeInteger, migrations.TypeBigInteger} {
		tblName := "ser_" + typ
		mustCreate(t, migrations.NewTable(tblName, migrations.Options{"id": false}, a).
			AddColumn("id", typ, migrations.Options{"identity": true, "generated": nil}))
		cols, err := a.Columns(ctx, tblName)
		if err != nil || len(cols) != 1 || cols[0].Type() != typ || !cols[0].IsIdentity() || cols[0].IsNull() {
			t.Fatalf("%s cols = (%+v, %v)", tblName, cols, err)
		}
	}
}

// Ports: Migrations/Db/Adapter/PostgresAdapterTest::testAddColumnWithBooleanIgnoreLimitCastDefault, Migrations/Db/Adapter/PostgresAdapterTest::testChangeBooleanOptions, Migrations/Db/Adapter/PostgresAdapterTest::testChangeColumnCharToNativeUuid
func TestPostgresBooleanAndNativeUuidChanges(t *testing.T) {
	ctx := context.Background()
	a := newPostgresAdapter(t)

	mustSave(t, migrations.NewTable("pg_bool", nil, a).
		AddColumn("b_true", migrations.TypeBoolean, migrations.Options{"default": 1, "limit": 1, "null": false}).
		AddColumn("b_false", migrations.TypeBoolean, migrations.Options{"default": 0, "limit": 0, "null": false}))
	cols, err := a.Columns(ctx, "pg_bool")
	if err != nil || len(cols) != 3 {
		t.Fatalf("pg_bool cols = (%+v, %v)", cols, err)
	}
	if _, hasLim := cols[1].Limit(); hasLim {
		t.Fatalf("boolean column should ignore limit")
	}
	if cols[1].Default() != 1 || cols[2].Default() != 0 {
		t.Fatalf("boolean defaults = (%#v, %#v), want (1, 0)", cols[1].Default(), cols[2].Default())
	}

	// Change boolean default while preserving existing rows.
	mustCreate(t, migrations.NewTable("pg_bool_chg", migrations.Options{"id": false}, a).
		AddColumn("my_bool", migrations.TypeBoolean, migrations.Options{"default": true, "null": true}))
	mustUpdate(t, migrations.NewTable("pg_bool_chg", nil, a).
		Insert(migrations.Row{"my_bool": true}, migrations.Row{"my_bool": false}, migrations.Row{"my_bool": nil}))
	mustUpdate(t, migrations.NewTable("pg_bool_chg", nil, a).
		ChangeColumn("my_bool", migrations.TypeBoolean, migrations.Options{"default": false, "null": true}))
	cols, err = a.Columns(ctx, "pg_bool_chg")
	if err != nil || len(cols) != 1 || cols[0].Default() != 0 {
		t.Fatalf("changed bool default = (%+v, %v)", cols, err)
	}

	// Change char(36) to nativeuuid.
	mustSave(t, migrations.NewTable("pg_uuid_chg", nil, a).
		AddColumn("column1", migrations.TypeChar, migrations.Options{"default": nil, "limit": 36}))
	mustUpdate(t, migrations.NewTable("pg_uuid_chg", nil, a).
		ChangeColumn("column1", migrations.TypeNativeUUID, migrations.Options{"default": nil, "null": true}))
	col, err := migrations.NewTable("pg_uuid_chg", nil, a).GetColumn(ctx, "column1")
	if err != nil || col == nil || col.Type() != migrations.TypeUUID {
		t.Fatalf("changed uuid col = (%+v, %v)", col, err)
	}
}
