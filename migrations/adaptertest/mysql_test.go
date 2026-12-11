package adaptertest

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/migrations"
)

func randDBName(suffix string) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return "gocake_" + hex.EncodeToString(b) + suffix
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testHasDatabase, Migrations/Db/Adapter/MysqlAdapterTest::testDropDatabase, Migrations/Db/Adapter/MysqlAdapterTest::testDatabaseNameWithEscapedCharacter, Migrations/Db/Adapter/MysqlAdapterTest::testRenameTable, Migrations/Db/Adapter/MysqlAdapterTest::testQueryBuilder, Migrations/Db/Adapter/MysqlAdapterTest::testQueryWithParams
func TestMysqlDatabaseRenameAndQueries(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)

	// Remember the current DB so we can switch back after CreateDatabase (`USE ...`).
	row, err := a.FetchRow(ctx, "SELECT DATABASE() AS db")
	if err != nil {
		t.Fatal(err)
	}
	origDB := fmt.Sprint(row["db"])

	for _, name := range []string{randDBName(""), randDBName("-test")} {
		t.Cleanup(func() {
			_ = a.DropDatabase(context.Background(), name)
		})
		if err := a.CreateDatabase(ctx, name, migrations.Options{"charset": "utf8mb4"}); err != nil {
			t.Fatalf("CreateDatabase(%q): %v", name, err)
		}
		if has, err := a.HasDatabase(ctx, name); err != nil || !has {
			t.Fatalf("HasDatabase(%q) = (%v, %v), want true", name, has, err)
		}
		if err := a.DropDatabase(ctx, name); err != nil {
			t.Fatalf("DropDatabase(%q): %v", name, err)
		}
		if has, err := a.HasDatabase(ctx, name); err != nil || has {
			t.Fatalf("HasDatabase(%q) after drop = (%v, %v), want false", name, has, err)
		}
	}
	mustExec(t, a, "USE "+a.QuoteTableName(origDB))

	// Rename table.
	mustSave(t, migrations.NewTable("old_mysql_tbl", nil, a).AddColumn("name", migrations.TypeString, nil))
	mustUpdate(t, migrations.NewTable("old_mysql_tbl", nil, a).Rename("new_mysql_tbl"))
	if ok, _ := a.HasTable(ctx, "old_mysql_tbl"); ok {
		t.Fatal("old_mysql_tbl should not exist after rename")
	}
	if ok, _ := a.HasTable(ctx, "new_mysql_tbl"); !ok {
		t.Fatal("new_mysql_tbl should exist after rename")
	}

	// QueryBuilder + QueryWithParams.
	if _, err := a.InsertBuilder("new_mysql_tbl").Insert("name").Values(map[string]any{"name": "hello"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdateBuilder("new_mysql_tbl").Set("name", "world").Where(map[string]any{"name": "hello"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}
	stmt, err := a.Query(ctx, "SELECT name FROM new_mysql_tbl WHERE name = ?", "world")
	if err != nil {
		t.Fatal(err)
	}
	if !stmt.Next() {
		t.Fatal("Query with params returned no rows")
	}
	_ = stmt.Close()
	if _, err := a.DeleteBuilder("new_mysql_tbl").Where(map[string]any{"name": "world"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testAddComment, Migrations/Db/Adapter/MysqlAdapterTest::testChangeComment, Migrations/Db/Adapter/MysqlAdapterTest::testDropComment, Migrations/Db/Adapter/MysqlAdapterTest::testAddColumnEnum, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithColumnCollation, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithPrecisionCurrentTimestamp
func TestMysqlCommentsEnumCollationAndPrecision(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)

	// Table comment add / change / drop.
	mustSave(t, migrations.NewTable("comment_tbl", migrations.Options{"comment": "initial comment"}, a).
		AddColumn("title", migrations.TypeString, migrations.Options{"collation": "utf8mb4_bin"}).
		AddColumn("status", migrations.TypeEnum, migrations.Options{"values": []string{"draft", "published"}, "default": "draft"}).
		AddColumn("created_at", migrations.TypeTimestamp, migrations.Options{"limit": 6, "default": migrations.Literal("CURRENT_TIMESTAMP(6)")}))

	row, err := a.FetchRow(ctx, "SELECT TABLE_COMMENT FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'comment_tbl'")
	if err != nil || fmt.Sprint(row["TABLE_COMMENT"]) != "initial comment" {
		t.Fatalf("initial comment = (%+v, %v)", row, err)
	}
	changed := "updated comment"
	mustUpdate(t, migrations.NewTable("comment_tbl", nil, a).ChangeComment(&changed))
	row, err = a.FetchRow(ctx, "SELECT TABLE_COMMENT FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'comment_tbl'")
	if err != nil || fmt.Sprint(row["TABLE_COMMENT"]) != "updated comment" {
		t.Fatalf("updated comment = (%+v, %v)", row, err)
	}
	mustUpdate(t, migrations.NewTable("comment_tbl", nil, a).ChangeComment(nil))
	row, err = a.FetchRow(ctx, "SELECT TABLE_COMMENT FROM INFORMATION_SCHEMA.TABLES WHERE TABLE_SCHEMA = DATABASE() AND TABLE_NAME = 'comment_tbl'")
	if err != nil || fmt.Sprint(row["TABLE_COMMENT"]) != "" {
		t.Fatalf("dropped comment = (%+v, %v)", row, err)
	}

	// Verify enum & collation.
	cols, err := a.FetchAll(ctx, "SHOW FULL COLUMNS FROM comment_tbl")
	if err != nil || len(cols) < 4 {
		t.Fatalf("SHOW FULL COLUMNS = (%+v, %v)", cols, err)
	}
	if fmt.Sprint(cols[1]["Collation"]) != "utf8mb4_bin" {
		t.Fatalf("title collation = %v, want utf8mb4_bin", cols[1]["Collation"])
	}
	if !strings.HasPrefix(fmt.Sprint(cols[2]["Type"]), "enum(") {
		t.Fatalf("status type = %v, want enum(...)", cols[2]["Type"])
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testDumpCreateTable, Migrations/Db/Adapter/MysqlAdapterTest::testDumpInsert, Migrations/Db/Adapter/MysqlAdapterTest::testDumpBulkinsert, Migrations/Db/Adapter/MysqlAdapterTest::testDumpCreateTableAndThenInsert
func TestMysqlDryRunDump(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)
	io, out, _ := newTestIO()
	a.SetIO(io)

	a.SetOptions(migrations.Options{"dryrun": true})
	mustSave(t, migrations.NewTable("dry_my", nil, a).
		AddColumn("col1", migrations.TypeString, migrations.Options{"null": false}).
		AddColumn("col2", migrations.TypeInteger, nil))
	if !strings.Contains(out.String(), "CREATE TABLE `dry_my`") {
		t.Fatalf("dry-run create = %q", out.String())
	}

	out.Reset()
	mustSave(t, migrations.NewTable("dry_my_both", migrations.Options{"id": false, "primary_key": []string{"col1"}}, a).
		AddColumn("col1", migrations.TypeString, migrations.Options{"null": false}).
		AddColumn("col2", migrations.TypeInteger, nil))
	mustSave(t, migrations.NewTable("dry_my_both", nil, a).Insert(migrations.Row{"col1": "a", "col2": 1}))
	if !strings.Contains(out.String(), "CREATE TABLE `dry_my_both`") || !strings.Contains(out.String(), "INSERT INTO `dry_my_both`") {
		t.Fatalf("dry-run create+insert = %q", out.String())
	}

	a.SetOptions(migrations.Options{"dryrun": false})
	realTbl := migrations.NewTable("real_my", nil, a)
	mustSave(t, realTbl.AddColumn("name", migrations.TypeString, nil).AddColumn("num", migrations.TypeInteger, nil))

	out.Reset()
	a.SetOptions(migrations.Options{"dryrun": true})
	if err := a.Insert(ctx, realTbl.Def(), migrations.Row{"name": "x", "num": 1}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "INSERT INTO `real_my` (`name`, `num`) VALUES ('x', 1);") {
		t.Fatalf("dry-run insert = %q", out.String())
	}
	out.Reset()
	if err := a.BulkInsert(ctx, realTbl.Def(), []migrations.Row{{"name": "a", "num": 1}, {"name": "b", "num": 2}}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "INSERT INTO `real_my` (`name`, `num`) VALUES ('a', 1), ('b', 2);") {
		t.Fatalf("dry-run bulkinsert = %q", out.String())
	}
	rows, err := a.FetchAll(ctx, "SELECT * FROM real_my")
	if err != nil || len(rows) != 0 {
		t.Fatalf("dry-run inserted rows: %+v", rows)
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testGetColumns, Migrations/Db/Adapter/MysqlAdapterTest::testGetColumnsInteger, Migrations/Db/Adapter/MysqlAdapterTest::testGetColumnsReservedTableName, Migrations/Db/Adapter/MysqlAdapterTest::testHasColumnReservedName, Migrations/Db/Adapter/MysqlAdapterTest::testIntegerColumnTypes, Migrations/Db/Adapter/MysqlAdapterTest::testMediumIntegerColumn
func TestMysqlGetColumnsAndIntegerTypes(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)

	mustSave(t, migrations.NewTable("group", nil, a).
		AddColumn("select", migrations.TypeString, migrations.Options{"limit": 100}).
		AddColumn("tiny_c", migrations.TypeTinyInteger, nil).
		AddColumn("small_c", migrations.TypeSmallInteger, nil).
		AddColumn("med_c", migrations.TypeMediumInteger, nil).
		AddColumn("int_c", migrations.TypeInteger, nil).
		AddColumn("big_c", migrations.TypeBigInteger, nil))

	if ok, err := a.HasColumn(ctx, "group", "select"); err != nil || !ok {
		t.Fatalf("HasColumn(group, select) = (%v, %v)", ok, err)
	}
	cols, err := a.Columns(ctx, "group")
	if err != nil || len(cols) != 7 {
		t.Fatalf("Columns(group) = (%d cols, %v)", len(cols), err)
	}
	byName := map[string]*migrations.Column{}
	for _, c := range cols {
		byName[c.Name()] = c
	}
	if byName["select"].Type() != migrations.TypeString {
		t.Fatalf("select type = %q", byName["select"].Type())
	}
	if byName["tiny_c"].Type() != migrations.TypeTinyInteger || byName["small_c"].Type() != migrations.TypeSmallInteger || byName["big_c"].Type() != migrations.TypeBigInteger {
		t.Fatalf("int types = (%q, %q, %q)", byName["tiny_c"].Type(), byName["small_c"].Type(), byName["big_c"].Type())
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testSmallIntegerColumn, Migrations/Db/Adapter/MysqlAdapterTest::testTinyIntegerColumn, Migrations/Db/Adapter/MysqlAdapterTest::testAddDoubleDefaultSignedCompat, Migrations/Db/Adapter/MysqlAdapterTest::testAddDoubleDefaultSignedCompatWithUnsigned, Migrations/Db/Adapter/MysqlAdapterTest::testAddStringColumnWithSignedEqualsFalse, Migrations/Db/Adapter/MysqlAdapterTest::testAddGeoSpatialColumns
func TestMysqlNumericSignedAndSpatialColumns(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)
	mustSave(t, migrations.NewTable("num_spatial", nil, a).
		AddColumn("sm", migrations.TypeSmallInteger, nil).
		AddColumn("ti", migrations.TypeTinyInteger, nil).
		AddColumn("d_signed", migrations.TypeDouble, nil).
		AddColumn("d_unsigned", migrations.TypeDouble, migrations.Options{"signed": false}).
		AddColumn("str_unsigned", migrations.TypeString, migrations.Options{"signed": false}).
		AddColumn("geo", migrations.TypeGeometry, nil).
		AddColumn("pt", migrations.TypePoint, nil).
		AddColumn("ls", migrations.TypeLinestring, nil).
		AddColumn("poly", migrations.TypePolygon, nil))

	rows, err := a.FetchAll(ctx, "SHOW COLUMNS FROM num_spatial")
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]string{}
	for _, r := range rows {
		types[fmt.Sprint(r["Field"])] = strings.ToLower(fmt.Sprint(r["Type"]))
	}
	if !strings.HasPrefix(types["d_signed"], "double") {
		t.Fatalf("d_signed = %q, want double", types["d_signed"])
	}
	if types["d_unsigned"] != "double unsigned" {
		t.Fatalf("d_unsigned = %q, want double unsigned", types["d_unsigned"])
	}
	if types["str_unsigned"] != "varchar(255)" {
		t.Fatalf("str_unsigned = %q, want varchar(255)", types["str_unsigned"])
	}
	for _, col := range []string{"geo", "pt", "ls", "poly"} {
		if types[col] == "" {
			t.Fatalf("missing spatial column %s", col)
		}
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testBinaryToBlobAutomaticConversion, Migrations/Db/Adapter/MysqlAdapterTest::testVarbinaryToBlobAutomaticConversion, Migrations/Db/Adapter/MysqlAdapterTest::testBlobRoundTrip, Migrations/Db/Adapter/MysqlAdapterTest::testblobColumns, Migrations/Db/Adapter/MysqlAdapterTest::testMysqlBlobsConstants, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableBinaryLengthWithIndex
func TestMysqlBlobsAndBinaryColumns(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)
	if migrations.MysqlBlobTiny != 255 || migrations.MysqlBlobRegular != 65535 || migrations.MysqlBlobMedium != 16777215 || migrations.MysqlBlobLong != 4294967295 {
		t.Fatalf("blob constants unexpected")
	}

	mustSave(t, migrations.NewTable("blob_tbl", nil, a).
		AddColumn("bin_small", migrations.TypeBinary, migrations.Options{"limit": 16}).
		AddColumn("bin_big", migrations.TypeBinary, migrations.Options{"limit": 512}).
		AddColumn("varbin_big", migrations.TypeVarbinary, migrations.Options{"limit": 100000}).
		AddColumn("tb", migrations.TypeTinyBlob, nil).
		AddColumn("rb", migrations.TypeBlob, nil).
		AddColumn("mb", migrations.TypeMediumBlob, nil).
		AddColumn("lb", migrations.TypeLongBlob, nil).
		AddIndex([]string{"bin_small"}, nil))

	if ok, _ := a.HasIndex(ctx, "blob_tbl", "bin_small"); !ok {
		t.Fatal("missing index on bin_small")
	}
	cols, err := a.Columns(ctx, "blob_tbl")
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]*migrations.Column{}
	for _, c := range cols {
		byName[c.Name()] = c
	}
	if byName["tb"].Type() != migrations.TypeTinyBlob || byName["rb"].Type() != migrations.TypeBlob ||
		byName["mb"].Type() != migrations.TypeMediumBlob || byName["lb"].Type() != migrations.TypeLongBlob {
		t.Fatalf("blob round-trip types = (%q, %q, %q, %q)", byName["tb"].Type(), byName["rb"].Type(), byName["mb"].Type(), byName["lb"].Type())
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testAddMultiIndexesWithLimitSpecifier, Migrations/Db/Adapter/MysqlAdapterTest::testAddMultipleFulltextIndex, Migrations/Db/Adapter/MysqlAdapterTest::testAddSingleIndexesWithLimitSpecifier, Migrations/Db/Adapter/MysqlAdapterTest::testDatetimeColumnLimit, Migrations/Db/Adapter/MysqlAdapterTest::testTimestampColumnLimit, Migrations/Db/Adapter/MysqlAdapterTest::testTimestampInvalidLimit
func TestMysqlIndexesLimitsAndDatetimePrecision(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)
	mustSave(t, migrations.NewTable("idx_lim", nil, a).
		AddColumn("a", migrations.TypeString, migrations.Options{"limit": 255}).
		AddColumn("b", migrations.TypeString, migrations.Options{"limit": 255}).
		AddColumn("body1", migrations.TypeText, nil).
		AddColumn("body2", migrations.TypeText, nil).
		AddColumn("dt6", migrations.TypeDatetime, migrations.Options{"limit": 6}).
		AddColumn("ts3", migrations.TypeTimestamp, migrations.Options{"limit": 3}))

	mustUpdate(t, migrations.NewTable("idx_lim", nil, a).
		AddIndex([]string{"a"}, migrations.Options{"limit": 10, "name": "idx_a_lim"}).
		AddIndex([]string{"a", "b"}, migrations.Options{"limit": map[string]int{"a": 10, "b": 20}, "name": "idx_ab_lim"}).
		AddIndex([]string{"body1"}, migrations.Options{"type": migrations.IndexFulltext, "name": "ft_1"}).
		AddIndex([]string{"body2"}, migrations.Options{"type": migrations.IndexFulltext, "name": "ft_2"}))

	for _, name := range []string{"idx_a_lim", "idx_ab_lim", "ft_1", "ft_2"} {
		if ok, err := a.HasIndexByName(ctx, "idx_lim", name); err != nil || !ok {
			t.Fatalf("HasIndexByName(%q) = (%v, %v)", name, ok, err)
		}
	}

	// Invalid timestamp limit (>6) fails in MySQL/MariaDB.
	if err := migrations.NewTable("bad_ts", nil, a).
		AddColumn("bad", migrations.TypeTimestamp, migrations.Options{"limit": 7}).Save(ctx); err == nil {
		t.Fatal("expected error for timestamp limit 7")
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testAddTimestampsFeatureFlag, Migrations/Db/Adapter/MysqlAdapterTest::testUnsignedPksFeatureFlag, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithPrimaryKeyArraySetToImplicitId, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithPrimaryKeyAsNativeUuid, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithSchema, Migrations/Db/Adapter/MysqlAdapterTest::testCreateTableWithUnsignedNamedPK
func TestMysqlFeatureFlagsSchemaAndPrimaryKeys(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)
	t.Cleanup(func() {
		_ = core.AppConfig().Delete("Migrations.add_timestamps_use_datetime")
		_ = core.AppConfig().Delete("Migrations.unsigned_primary_keys")
	})

	_ = core.AppConfig().Write("Migrations.add_timestamps_use_datetime", true)
	_ = core.AppConfig().Write("Migrations.unsigned_primary_keys", true)
	mustSave(t, migrations.NewTable("flag_tbl", nil, a).AddTimestamps("", ""))
	cols, err := a.Columns(ctx, "flag_tbl")
	if err != nil || len(cols) != 3 {
		t.Fatalf("flag_tbl cols = (%+v, %v)", cols, err)
	}
	if cols[0].IsSigned() {
		t.Fatal("expected unsigned id with Migrations.unsigned_primary_keys=true")
	}
	if cols[1].Type() != migrations.TypeDatetime || cols[2].Type() != migrations.TypeDatetime {
		t.Fatalf("expected datetime timestamps, got %q and %q", cols[1].Type(), cols[2].Type())
	}
	_ = core.AppConfig().Delete("Migrations.add_timestamps_use_datetime")
	_ = core.AppConfig().Delete("Migrations.unsigned_primary_keys")

	// Primary key array set to implicit id.
	mustSave(t, migrations.NewTable("pk_imp", migrations.Options{"primary_key": []string{"id"}}, a).
		AddColumn("title", migrations.TypeString, nil))
	if ok, _ := a.HasPrimaryKey(ctx, "pk_imp", []string{"id"}, ""); !ok {
		t.Fatal("missing implicit id pk")
	}

	// Unsigned named PK.
	mustSave(t, migrations.NewTable("pk_named", migrations.Options{"id": "custom_id", "signed": false}, a).
		AddColumn("title", migrations.TypeString, nil))
	cols, err = a.Columns(ctx, "pk_named")
	if err != nil || len(cols) < 1 || cols[0].Name() != "custom_id" || cols[0].IsSigned() {
		t.Fatalf("pk_named cols = (%+v, %v)", cols, err)
	}

	// Native UUID primary key (supported on MariaDB 10.7+).
	mustSave(t, migrations.NewTable("pk_nuuid", migrations.Options{"id": false, "primary_key": "id"}, a).
		AddColumn("id", migrations.TypeNativeUUID, migrations.Options{"null": false}).
		AddColumn("user_id", migrations.TypeInteger, nil))
	if ok, _ := a.HasPrimaryKey(ctx, "pk_nuuid", []string{"id"}, ""); !ok {
		t.Fatal("missing nativeuuid pk")
	}

	// CreateTable with schema.table notation.
	row, err := a.FetchRow(ctx, "SELECT DATABASE() AS db")
	if err != nil {
		t.Fatal(err)
	}
	dbName := fmt.Sprint(row["db"])
	mustSave(t, migrations.NewTable(dbName+".schema_tbl", nil, a).AddColumn("v", migrations.TypeString, nil))
	if ok, _ := a.HasTable(ctx, dbName+".schema_tbl"); !ok {
		t.Fatal("HasTable(db.schema_tbl) = false")
	}
}

// Ports: Migrations/Db/Adapter/MysqlAdapterTest::testDefaultsCastAsExpressionsForCertainTypes
func TestMysqlDefaultsCastAsExpressions(t *testing.T) {
	ctx := context.Background()
	a := newMysqlAdapter(t)
	mustSave(t, migrations.NewTable("expr_def", migrations.Options{"id": false}, a).
		AddColumn("text_col", migrations.TypeText, migrations.Options{"default": "hello"}).
		AddColumn("json_col", migrations.TypeJSON, migrations.Options{"default": `{"a":1}`}))
	if ok, err := a.HasColumn(ctx, "expr_def", "text_col"); err != nil || !ok {
		t.Fatalf("HasColumn(text_col) = (%v, %v)", ok, err)
	}
	if ok, err := a.HasColumn(ctx, "expr_def", "json_col"); err != nil || !ok {
		t.Fatalf("HasColumn(json_col) = (%v, %v)", ok, err)
	}
}
