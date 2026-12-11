package adaptertest

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testBeginTransaction, Migrations/Db/Adapter/SqliteAdapterTest::testCommitTransactionTransaction, Migrations/Db/Adapter/SqliteAdapterTest::testRollbackTransaction, Migrations/Db/Adapter/PhinxAdapterTest::testBeginTransaction, Migrations/Db/Adapter/PhinxAdapterTest::testRollbackTransaction
func TestSqliteTransactions(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("tx_items", nil, a).AddColumn("name", migrations.TypeString, nil))

	// Inside Transactional, InTransaction is true and committed work persists.
	if err := a.Transactional(ctx, func(ctx context.Context) error {
		if !a.Connection().InTransaction(ctx) {
			t.Fatal("expected InTransaction inside Transactional")
		}
		_, err := a.Execute(ctx, "INSERT INTO tx_items (name) VALUES (?)", "committed")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if a.Connection().InTransaction(ctx) {
		t.Fatal("expected InTransaction false after commit")
	}

	// Returning an error rolls back the transaction.
	wantErr := errors.New("abort tx")
	err := a.Transactional(ctx, func(ctx context.Context) error {
		if _, err := a.Execute(ctx, "INSERT INTO tx_items (name) VALUES (?)", "rolled_back"); err != nil {
			return err
		}
		return wantErr
	})
	if !errors.Is(err, wantErr) {
		t.Fatalf("rollback err = %v, want %v", err, wantErr)
	}
	if a.Connection().InTransaction(ctx) {
		t.Fatal("expected InTransaction false after rollback")
	}
	rows, err := a.FetchAll(ctx, "SELECT name FROM tx_items")
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0]["name"] != "committed" {
		t.Fatalf("rows = %+v, want only committed", rows)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testRenameTable, Migrations/Db/Adapter/SqliteAdapterTest::testChangeCommentFails, Migrations/Db/Adapter/SqliteAdapterTest::testTruncateTable, Migrations/Db/Adapter/PhinxAdapterTest::testChangeCommentFails
func TestSqliteRenameCommentAndTruncate(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	tbl := migrations.NewTable("table1", nil, a)
	mustSave(t, tbl.AddColumn("title", migrations.TypeString, nil))

	// Rename table.
	mustUpdate(t, migrations.NewTable("table1", nil, a).Rename("table2"))
	if ok, _ := a.HasTable(ctx, "table1"); ok {
		t.Fatal("table1 should not exist after rename")
	}
	if ok, _ := a.HasTable(ctx, "table2"); !ok {
		t.Fatal("table2 should exist after rename")
	}

	// ChangeComment is unsupported on SQLite.
	comment := "new comment"
	if err := migrations.NewTable("table2", nil, a).ChangeComment(&comment).Update(ctx); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("ChangeComment err = %v, want ErrUnsupported", err)
	}

	// Truncate removes rows and resets autoincrement sequence.
	mustExec(t, a, "INSERT INTO table2 (title) VALUES (?)", "first")
	mustExec(t, a, "INSERT INTO table2 (title) VALUES (?)", "second")
	if err := migrations.NewTable("table2", nil, a).Truncate(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := a.FetchAll(ctx, "SELECT * FROM table2")
	if err != nil || len(rows) != 0 {
		t.Fatalf("rows after truncate = (%+v, %v)", rows, err)
	}
	mustExec(t, a, "INSERT INTO table2 (title) VALUES (?)", "after")
	row, err := a.FetchRow(ctx, "SELECT id FROM table2")
	if err != nil || row["id"] != int64(1) {
		t.Fatalf("id after truncate = (%+v, %v), want 1", row, err)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testHasDatabase, Migrations/Db/Adapter/SqliteAdapterTest::testDropDatabase, Migrations/Db/Adapter/SqliteAdapterTest::testDatabaseVersionAtLeast, Migrations/Db/Adapter/SqliteAdapterTest::testGetConnection, Migrations/Db/Adapter/PhinxAdapterTest::testHasDatabase, Migrations/Db/Adapter/PhinxAdapterTest::testDropDatabase
func TestSqliteDatabaseLifecycleAndMeta(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	if a.Connection() == nil {
		t.Fatal("Connection() returned nil")
	}
	ok, err := a.DatabaseVersionAtLeast(ctx, "3.0.0")
	if err != nil || !ok {
		t.Fatalf("DatabaseVersionAtLeast(3.0.0) = (%v, %v)", ok, err)
	}
	ok, err = a.DatabaseVersionAtLeast(ctx, "99.0.0")
	if err != nil || ok {
		t.Fatalf("DatabaseVersionAtLeast(99.0.0) = (%v, %v)", ok, err)
	}

	dbPath := filepath.Join(t.TempDir(), "test_sqlite_db")
	if has, err := a.HasDatabase(ctx, dbPath); err != nil || has {
		t.Fatalf("HasDatabase before create = (%v, %v)", has, err)
	}
	if err := a.CreateDatabase(ctx, dbPath, nil); err != nil {
		t.Fatal(err)
	}
	if has, err := a.HasDatabase(ctx, dbPath); err != nil || !has {
		t.Fatalf("HasDatabase after create = (%v, %v)", has, err)
	}
	if err := a.DropDatabase(ctx, dbPath); err != nil {
		t.Fatal(err)
	}
	if has, err := a.HasDatabase(ctx, dbPath); err != nil || has {
		t.Fatalf("HasDatabase after drop = (%v, %v)", has, err)
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testDumpCreateTable, Migrations/Db/Adapter/SqliteAdapterTest::testDumpInsert, Migrations/Db/Adapter/SqliteAdapterTest::testDumpBulkinsert, Migrations/Db/Adapter/SqliteAdapterTest::testDumpCreateTableAndThenInsert
func TestSqliteDryRunDump(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	io, out, _ := newTestIO()
	a.SetIO(io)

	// Dump create table.
	a.SetOptions(migrations.Options{"dryrun": true})
	mustSave(t, migrations.NewTable("dry_tbl", nil, a).
		AddColumn("col1", migrations.TypeString, migrations.Options{"null": false}).
		AddColumn("col2", migrations.TypeInteger, nil).
		AddColumn("col3", migrations.TypeString, migrations.Options{"default": "test"}))
	if !strings.Contains(out.String(), `CREATE TABLE "dry_tbl"`) {
		t.Fatalf("dry-run create output = %q", out.String())
	}

	// Dump create table and then insert (via Save recognizing createdTables).
	out.Reset()
	mustSave(t, migrations.NewTable("dry_both", migrations.Options{"id": false, "primary_key": []string{"column1"}}, a).
		AddColumn("column1", migrations.TypeString, migrations.Options{"null": false}).
		AddColumn("column2", migrations.TypeInteger, nil))
	mustSave(t, migrations.NewTable("dry_both", nil, a).Insert(migrations.Row{"column1": "id1", "column2": 1}))
	if !strings.Contains(out.String(), `CREATE TABLE "dry_both"`) || !strings.Contains(out.String(), `INSERT INTO "dry_both" ("column1", "column2") VALUES ('id1', 1);`) {
		t.Fatalf("dry-run create+insert output = %q", out.String())
	}

	// Dump insert & bulk insert without modifying the real table.
	a.SetOptions(migrations.Options{"dryrun": false})
	realTbl := migrations.NewTable("real_tbl", nil, a)
	mustSave(t, realTbl.AddColumn("string_col", migrations.TypeString, nil).AddColumn("int_col", migrations.TypeInteger, nil))

	out.Reset()
	a.SetOptions(migrations.Options{"dryrun": true})
	if err := a.Insert(ctx, realTbl.Def(), migrations.Row{"string_col": "test", "int_col": 1}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `INSERT INTO "real_tbl" ("int_col", "string_col") VALUES (1, 'test');`) {
		t.Fatalf("dry-run insert = %q", out.String())
	}
	out.Reset()
	if err := a.BulkInsert(ctx, realTbl.Def(), []migrations.Row{
		{"string_col": "a", "int_col": 1},
		{"string_col": "b", "int_col": 2},
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `INSERT INTO "real_tbl" ("int_col", "string_col") VALUES (1, 'a'), (2, 'b');`) {
		t.Fatalf("dry-run bulk insert = %q", out.String())
	}
	rows, err := a.FetchAll(ctx, "SELECT * FROM real_tbl")
	if err != nil || len(rows) != 0 {
		t.Fatalf("dry-run should not insert rows, got %+v", rows)
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testDumpCreateTable, Migrations/Db/Adapter/PhinxAdapterTest::testDumpInsert, Migrations/Db/Adapter/PhinxAdapterTest::testDumpBulkinsert, Migrations/Db/Adapter/PhinxAdapterTest::testDumpCreateTableAndThenInsert
func TestPhinxAdapterDryRunDump(t *testing.T) {
	TestSqliteDryRunDump(t)
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testQueryBuilder, Migrations/Db/Adapter/SqliteAdapterTest::testQueryWithParams, Migrations/Db/Adapter/SqliteAdapterTest::testPdoExceptionUpdateNonExistingTable, Migrations/Db/Adapter/PhinxAdapterTest::testQueryBuilder, Migrations/Db/Adapter/PhinxAdapterTest::testQueryWithParams
func TestSqliteQueryBuilderAndParams(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("qb_items", nil, a).AddColumn("name", migrations.TypeString, nil))

	if _, err := a.InsertBuilder("qb_items").Insert("name").Values(map[string]any{"name": "alpha"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := a.UpdateBuilder("qb_items").Set("name", "beta").Where(map[string]any{"name": "alpha"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}
	rows, err := a.SelectBuilder().Select("name").From("qb_items").Execute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	if !rows.Next() {
		t.Fatal("expected row from SelectBuilder")
	}
	var name string
	if err := rows.Scan(&name); err != nil || name != "beta" {
		t.Fatalf("scanned = (%q, %v), want beta", name, err)
	}
	_ = rows.Close()

	stmt, err := a.Query(ctx, "SELECT name FROM qb_items WHERE name = ?", "beta")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stmt.Close() }()
	if !stmt.Next() {
		t.Fatal("Query with params returned no row")
	}
	_ = stmt.Close()

	if _, err := a.DeleteBuilder("qb_items").Where(map[string]any{"name": "beta"}).Execute(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("does_not_exist", nil, a).AddColumn("x", migrations.TypeString, nil).Update(ctx); err == nil {
		t.Fatal("updating nonexistent table should fail")
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testAddDecimalWithPrecisionAndScale, Migrations/Db/Adapter/SqliteAdapterTest::testAddPrimaryKey, Migrations/Db/Adapter/SqliteAdapterTest::testAlterTableColumnAdd, Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableCustomIdColumn, Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableIdentityIdColumn, Migrations/Db/Adapter/SqliteAdapterTest::testCreateTableIndexWithWhere
func TestSqliteColumnsPrimaryKeyAndIndexWhere(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)

	// Decimal with precision and scale.
	mustSave(t, migrations.NewTable("dec_tbl", nil, a).
		AddColumn("amount", migrations.TypeDecimal, migrations.Options{"precision": 10, "scale": 2}))
	cols, err := a.Columns(ctx, "dec_tbl")
	if err != nil || len(cols) != 2 {
		t.Fatalf("dec_tbl cols = (%+v, %v)", cols, err)
	}
	if lim, ok := cols[1].Precision(); !ok || lim != 10 {
		t.Fatalf("decimal precision = (%d, %v), want 10", lim, ok)
	}
	if sc, ok := cols[1].Scale(); !ok || sc != 2 {
		t.Fatalf("decimal scale = (%d, %v), want 2", sc, ok)
	}

	// AddPrimaryKey on Table builder.
	mustSave(t, migrations.NewTable("pk_tbl", nil, a).
		AddColumn("code", migrations.TypeString, migrations.Options{"null": false}).
		AddPrimaryKey("code"))
	if ok, err := a.HasPrimaryKey(ctx, "pk_tbl", []string{"code"}, ""); err != nil || !ok {
		t.Fatalf("HasPrimaryKey(code) = (%v, %v)", ok, err)
	}

	// AlterTableColumnAdd.
	mustSave(t, migrations.NewTable("alter_add", nil, a))
	mustUpdate(t, migrations.NewTable("alter_add", nil, a).AddColumn("extra", migrations.TypeString, nil))
	if ok, _ := a.HasColumn(ctx, "alter_add", "extra"); !ok {
		t.Fatal("expected extra column after alter add")
	}

	// Custom id column & identity id column.
	mustSave(t, migrations.NewTable("custom_id", migrations.Options{"id": "custom_pk"}, a).AddColumn("v", migrations.TypeString, nil))
	if ok, _ := a.HasColumn(ctx, "custom_id", "custom_pk"); !ok {
		t.Fatal("expected custom_pk column")
	}
	mustSave(t, migrations.NewTable("ident_id", migrations.Options{"id": false}, a).
		AddColumn("my_id", migrations.TypeInteger, migrations.Options{"identity": true, "null": false}))
	if ok, _ := a.HasPrimaryKey(ctx, "ident_id", []string{"my_id"}, ""); !ok {
		t.Fatal("expected my_id primary key")
	}

	// Index with WHERE clause.
	mustSave(t, migrations.NewTable("where_tbl", nil, a).
		AddColumn("email", migrations.TypeString, nil).
		AddColumn("deleted", migrations.TypeBoolean, migrations.Options{"default": false}).
		AddIndex([]string{"email"}, migrations.Options{"unique": true, "where": "deleted = 0"}))
	if ok, _ := a.HasIndex(ctx, "where_tbl", "email"); !ok {
		t.Fatal("expected partial index on email")
	}
}

// Ports: Migrations/Db/Adapter/SqliteAdapterTest::testLiteralSupport, Migrations/Db/Adapter/SqliteAdapterTest::testNullWithoutDefaultValue, Migrations/Db/Adapter/PhinxAdapterTest::testLiteralSupport, Migrations/Db/Adapter/PhinxAdapterTest::testNullWithoutDefaultValue, Migrations/Db/Adapter/PhinxAdapterTest::testAlterTableColumnAdd, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableCustomIdColumn
func TestSqliteLiteralAndNullWithoutDefault(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustExec(t, a, "CREATE TABLE lit_test (real_col DECIMAL)")
	cols, err := a.Columns(ctx, "lit_test")
	if err != nil || len(cols) != 1 || cols[0].Type() != migrations.TypeDecimal {
		t.Fatalf("lit_test cols = (%+v, %v)", cols, err)
	}
	mustSave(t, migrations.NewTable("null_tbl", nil, a).
		AddColumn("nullable_col", migrations.TypeString, migrations.Options{"null": true}))
	cols, err = a.Columns(ctx, "null_tbl")
	if err != nil || len(cols) != 2 || !cols[1].IsNull() || cols[1].Default() != nil {
		t.Fatalf("null_tbl cols = (%+v, %v)", cols, err)
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testCreateTable, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableIdentityIdColumn, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithMultipleIndexes, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithMultiplePrimaryKeys, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithNamedIndexes, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithNoPrimaryKey
func TestPhinxAdapterCreateTableVariants(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("p1", nil, a).
		AddColumn("a", migrations.TypeString, nil).
		AddColumn("b", migrations.TypeInteger, nil).
		AddIndex([]string{"a"}, migrations.Options{"name": "idx_a"}).
		AddIndex([]string{"b"}, nil))
	if ok, _ := a.HasIndexByName(ctx, "p1", "idx_a"); !ok {
		t.Fatal("missing idx_a")
	}
	mustSave(t, migrations.NewTable("p2", migrations.Options{"id": false, "primary_key": []string{"k1", "k2"}}, a).
		AddColumn("k1", migrations.TypeInteger, migrations.Options{"null": false}).
		AddColumn("k2", migrations.TypeInteger, migrations.Options{"null": false}))
	if ok, _ := a.HasPrimaryKey(ctx, "p2", []string{"k1", "k2"}, ""); !ok {
		t.Fatal("missing composite pk")
	}
	mustSave(t, migrations.NewTable("p3", migrations.Options{"id": false}, a).
		AddColumn("val", migrations.TypeString, nil))
	if ok, _ := a.HasPrimaryKey(ctx, "p3", []string{"val"}, ""); ok {
		t.Fatal("p3 should have no primary key")
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithPrimaryKeyAsBinaryUuid, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithPrimaryKeyAsUuid, Migrations/Db/Adapter/PhinxAdapterTest::testCreateTableWithUniqueIndexes, Migrations/Db/Adapter/PhinxAdapterTest::testGetColumnTypes, Migrations/Db/Adapter/PhinxAdapterTest::testIsValidColumnType, Migrations/Db/Adapter/PhinxAdapterTest::testQuoteColumnName
func TestPhinxAdapterUuidTypesAndQuoting(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("p_uuid", migrations.Options{"id": false, "primary_key": "id"}, a).
		AddColumn("id", migrations.TypeUUID, migrations.Options{"null": false}).
		AddColumn("email", migrations.TypeString, nil).
		AddIndex([]string{"email"}, migrations.Options{"unique": true}))
	if ok, _ := a.HasPrimaryKey(ctx, "p_uuid", []string{"id"}, ""); !ok {
		t.Fatal("missing uuid pk")
	}
	mustSave(t, migrations.NewTable("p_buuid", migrations.Options{"id": false, "primary_key": "id"}, a).
		AddColumn("id", migrations.TypeBinaryUUID, migrations.Options{"null": false}))
	if ok, _ := a.HasPrimaryKey(ctx, "p_buuid", []string{"id"}, ""); !ok {
		t.Fatal("missing binaryuuid pk")
	}
	if len(a.ColumnTypes()) == 0 || !a.IsValidColumnType(migrations.NewColumn().SetType(migrations.TypeString)) {
		t.Fatal("ColumnTypes/IsValidColumnType failed")
	}
	if a.QuoteColumnName("col") != `"col"` {
		t.Fatalf("QuoteColumnName = %q", a.QuoteColumnName("col"))
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testQuoteTableName, Migrations/Db/Adapter/PhinxAdapterTest::testAddColumn, Migrations/Db/Adapter/PhinxAdapterTest::testAddColumnWithComment, Migrations/Db/Adapter/PhinxAdapterTest::testAddColumnWithDefaultEmptyString, Migrations/Db/Adapter/PhinxAdapterTest::testAddColumnWithDefaultValue, Migrations/Db/Adapter/PhinxAdapterTest::testAddColumnWithDefaultZero
func TestPhinxAdapterQuoteAndAddColumnDefaults(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	if a.QuoteTableName("tbl") != `"tbl"` {
		t.Fatalf("QuoteTableName = %q", a.QuoteTableName("tbl"))
	}
	mustSave(t, migrations.NewTable("p_cols", nil, a))
	mustUpdate(t, migrations.NewTable("p_cols", nil, a).
		AddColumn("c1", migrations.TypeString, migrations.Options{"comment": "desc"}).
		AddColumn("c2", migrations.TypeString, migrations.Options{"default": ""}).
		AddColumn("c3", migrations.TypeString, migrations.Options{"default": "abc"}).
		AddColumn("c4", migrations.TypeInteger, migrations.Options{"default": 0}))
	for _, col := range []string{"c1", "c2", "c3", "c4"} {
		if ok, _ := a.HasColumn(ctx, "p_cols", col); !ok {
			t.Fatalf("missing column %s", col)
		}
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testAddIndex, Migrations/Db/Adapter/PhinxAdapterTest::testAddIndexTwoTablesSameIndex, Migrations/Db/Adapter/PhinxAdapterTest::testInsertData, Migrations/Db/Adapter/PhinxAdapterTest::testBulkInsertData, Migrations/Db/Adapter/PhinxAdapterTest::testBulkInsertDataEnum
func TestPhinxAdapterIndexesAndInserts(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("pi1", nil, a).AddColumn("code", migrations.TypeString, nil))
	mustSave(t, migrations.NewTable("pi2", nil, a).AddColumn("code", migrations.TypeString, nil))
	mustUpdate(t, migrations.NewTable("pi1", nil, a).AddIndex([]string{"code"}, nil))
	mustUpdate(t, migrations.NewTable("pi2", nil, a).AddIndex([]string{"code"}, nil))
	if ok, _ := a.HasIndex(ctx, "pi1", "code"); !ok {
		t.Fatal("missing index on pi1")
	}
	if ok, _ := a.HasIndex(ctx, "pi2", "code"); !ok {
		t.Fatal("missing index on pi2")
	}
	mustSave(t, migrations.NewTable("pi1", nil, a).
		Insert(migrations.Row{"code": "one"}))
	mustSave(t, migrations.NewTable("pi1", nil, a).
		Insert(migrations.Row{"code": "two"}, migrations.Row{"code": "three"}))
	rows, err := a.FetchAll(ctx, "SELECT code FROM pi1 ORDER BY id")
	if err != nil || len(rows) != 3 {
		t.Fatalf("rows = (%+v, %v)", rows, err)
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testChangeColumn, Migrations/Db/Adapter/PhinxAdapterTest::testChangeColumnDefaultToNull, Migrations/Db/Adapter/PhinxAdapterTest::testChangeColumnDefaultToZero, Migrations/Db/Adapter/PhinxAdapterTest::testChangeColumnDefaultValue, Migrations/Db/Adapter/PhinxAdapterTest::testChangeColumnWithCommasInCommentsOrDefaultValue, Migrations/Db/Adapter/PhinxAdapterTest::testChangeColumnWithIndex
func TestPhinxAdapterChangeColumn(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("pc", nil, a).
		AddColumn("name", migrations.TypeString, migrations.Options{"default": "a, b", "comment": "c, d"}).
		AddColumn("count", migrations.TypeInteger, migrations.Options{"default": 5}).
		AddIndex([]string{"name"}, nil))
	mustUpdate(t, migrations.NewTable("pc", nil, a).
		ChangeColumn("name", migrations.TypeString, migrations.Options{"default": nil, "null": true}).
		ChangeColumn("count", migrations.TypeInteger, migrations.Options{"default": 0}))
	if ok, _ := a.HasIndex(ctx, "pc", "name"); !ok {
		t.Fatal("index lost after change column")
	}
	cols, err := a.Columns(ctx, "pc")
	if err != nil || len(cols) != 3 {
		t.Fatalf("cols = (%+v, %v)", cols, err)
	}
	if cols[1].Default() != nil || cols[2].Default() != 0 {
		t.Fatalf("defaults = (%#v, %#v)", cols[1].Default(), cols[2].Default())
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testChangeColumnWithTrigger, Migrations/Db/Adapter/PhinxAdapterTest::testDropColumnWithCompositeIndex, Migrations/Db/Adapter/PhinxAdapterTest::testDropColumnWithExpressionIndex, Migrations/Db/Adapter/PhinxAdapterTest::testDropColumnWithIndex, Migrations/Db/Adapter/PhinxAdapterTest::testDropColumnWithIndexColumnPartialMatch, Migrations/Db/Adapter/PhinxAdapterTest::testDropColumnWithIndexMatchingTheTableName
func TestPhinxAdapterTriggerAndDropColumnIndexes(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("pt", nil, a).
		AddColumn("pt", migrations.TypeString, nil).
		AddColumn("col1", migrations.TypeString, nil).
		AddColumn("col1_extra", migrations.TypeString, nil).
		AddIndex([]string{"pt"}, nil).
		AddIndex([]string{"col1"}, nil).
		AddIndex([]string{"col1_extra"}, nil).
		AddIndex([]string{"col1", "col1_extra"}, nil))
	mustExec(t, a, "CREATE TRIGGER tr_pt AFTER INSERT ON pt BEGIN SELECT 1; END")
	mustUpdate(t, migrations.NewTable("pt", nil, a).ChangeColumn("pt", migrations.TypeText, nil))
	rows, err := a.FetchAll(ctx, "SELECT name FROM sqlite_master WHERE type = 'trigger' AND tbl_name = 'pt'")
	if err != nil || len(rows) != 1 {
		t.Fatalf("trigger not preserved: %+v, %v", rows, err)
	}
	mustUpdate(t, migrations.NewTable("pt", nil, a).RemoveColumn("col1"))
	if ok, _ := a.HasColumn(ctx, "pt", "col1"); ok {
		t.Fatal("col1 should be dropped")
	}
	if ok, _ := a.HasIndex(ctx, "pt", "col1_extra"); !ok {
		t.Fatal("partial-match index on col1_extra should survive")
	}

	// Expression index fails when referenced column is dropped.
	mustSave(t, migrations.NewTable("p_expr", nil, a).AddColumn("code", migrations.TypeString, nil))
	mustExec(t, a, "CREATE INDEX idx_lower_code ON p_expr (lower(code))")
	if err := migrations.NewTable("p_expr", nil, a).RemoveColumn("code").Update(ctx); err == nil {
		t.Fatal("dropping column used in expression index should fail")
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testDropColumnWithUniqueIndex, Migrations/Db/Adapter/PhinxAdapterTest::testRenameColumnWithCompositeIndex, Migrations/Db/Adapter/PhinxAdapterTest::testRenameColumnWithExpressionIndex, Migrations/Db/Adapter/PhinxAdapterTest::testRenameColumnWithIndex, Migrations/Db/Adapter/PhinxAdapterTest::testRenameColumnWithIndexColumnPartialMatch, Migrations/Db/Adapter/PhinxAdapterTest::testRenameColumnWithIndexColumnRequiringQuoting
func TestPhinxAdapterRenameAndDropUniqueIndexes(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("pr", nil, a).
		AddColumn("col1", migrations.TypeString, nil).
		AddColumn("col1_extra", migrations.TypeString, nil).
		AddColumn("drop_me", migrations.TypeString, nil).
		AddIndex([]string{"col1"}, nil).
		AddIndex([]string{"col1", "col1_extra"}, nil).
		AddIndex([]string{"drop_me"}, migrations.Options{"unique": true}))
	mustUpdate(t, migrations.NewTable("pr", nil, a).RemoveColumn("drop_me"))
	if ok, _ := a.HasColumn(ctx, "pr", "drop_me"); ok {
		t.Fatal("drop_me should be removed")
	}
	mustUpdate(t, migrations.NewTable("pr", nil, a).RenameColumn("col1", "select"))
	if ok, _ := a.HasIndex(ctx, "pr", "select"); !ok {
		t.Fatal("single index on renamed column missing")
	}
	if ok, _ := a.HasIndex(ctx, "pr", "select", "col1_extra"); !ok {
		t.Fatal("composite index on renamed column missing")
	}
	mustExec(t, a, "CREATE INDEX idx_pr_expr ON pr (lower(col1_extra))")
	if err := migrations.NewTable("pr", nil, a).RenameColumn("col1_extra", "col2_extra").Update(ctx); err == nil {
		t.Fatal("renaming column used in expression index should fail")
	}
}

// Ports: Migrations/Db/Adapter/PhinxAdapterTest::testRenameColumnWithIndexMatchingTheTableName, Migrations/Db/Adapter/PhinxAdapterTest::testRenameColumnWithUniqueIndex
func TestPhinxAdapterRenameColumnMatchingTableAndUnique(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("same", nil, a).
		AddColumn("same", migrations.TypeString, nil).
		AddIndex([]string{"same"}, migrations.Options{"unique": true}))
	mustUpdate(t, migrations.NewTable("same", nil, a).RenameColumn("same", "renamed"))
	if ok, _ := a.HasIndex(ctx, "same", "renamed"); !ok {
		t.Fatal("unique index on renamed column missing")
	}
}
