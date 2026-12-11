package commandtest

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/internal/testdb"
	"github.com/gocake-dev/gocake/migrations"
)

func registerDBKind(t *testing.T, name, kind string) *database.Connection {
	t.Helper()
	cfg, err := datasource.ParseDSN(testdb.New(t, kind))
	if err != nil {
		t.Fatal(err)
	}
	datasource.Drop(name)
	if err := datasource.SetConfig(name, cfg); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { datasource.Drop(name) })
	c, err := datasource.Get(name)
	if err != nil {
		t.Fatal(err)
	}
	return c.(*database.Connection)
}

// Ports: Migrations/View/Helper/MigrationHelperTest::testTableMethod, Migrations/View/Helper/MigrationHelperTest::testIndexMethod, Migrations/View/Helper/MigrationHelperTest::testColumnMethod, Migrations/View/Helper/MigrationHelperTest::testValue, Migrations/View/Helper/MigrationHelperTest::testStringifyList
func TestMigrationHelperMethodsAndFormatting(t *testing.T) {
	h := migrations.NewMigrationHelper(nil)

	if h.TableMethod("drop_table") != "drop" || h.TableMethod("create_table") != "create" || h.TableMethod("alter_table") != "update" {
		t.Fatal("TableMethod mismatch")
	}
	if h.IndexMethod("drop_field") != "removeIndex" || h.IndexMethod("add_field") != "addIndex" {
		t.Fatal("IndexMethod mismatch")
	}
	if h.ColumnMethod("drop_field") != "removeColumn" || h.ColumnMethod("alter_field") != "changeColumn" || h.ColumnMethod("add_field") != "addColumn" {
		t.Fatal("ColumnMethod mismatch")
	}

	if h.Value(nil, false) != "null" || h.Value("NULL", false) != "null" ||
		h.Value(true, false) != "true" || h.Value(false, false) != "false" ||
		h.Value("42", false) != "42" || h.Value("42", true) != "'42'" ||
		h.Value("it's", false) != `'it\'s'` {
		t.Fatalf("Value formatting mismatch")
	}

	list := h.StringifyList([]string{"one", "two"}, 4)
	if !strings.Contains(list, "'one',") || !strings.Contains(list, "'two',") {
		t.Fatalf("StringifyList = %q", list)
	}
}

// Ports: Migrations/View/Helper/MigrationHelperTest::testAttributes, Migrations/View/Helper/MigrationHelperTest::testColumn, Migrations/View/Helper/MigrationHelperTest::testColumns, Migrations/View/Helper/MigrationHelperTest::testGetColumnOptionConvertsCollateToCollation, Migrations/View/Helper/MigrationHelperTest::testGetColumnOptionRemovesNullCollate
func TestMigrationHelperSchemaAndCollationOptions(t *testing.T) {
	ctx := context.Background()
	db := registerDBKind(t, "helper_mysql", "mysql")
	a, err := migrations.NewMysqlAdapter(db, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("helper_tbl", migrations.Options{"collation": "utf8mb4_unicode_ci"}, a).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 120, "null": false, "comment": "the title", "collation": "utf8mb4_bin"}).
		AddColumn("price", migrations.TypeDecimal, migrations.Options{"precision": 10, "scale": 2}).
		Create(ctx); err != nil {
		t.Fatal(err)
	}

	coll, err := schema.NewCollection(db)
	if err != nil {
		t.Fatal(err)
	}
	ts, err := coll.Describe(ctx, "helper_tbl")
	if err != nil {
		t.Fatal(err)
	}
	h := migrations.NewMigrationHelper(db)

	attrs := h.Attributes(ts, "title")
	if attrs["limit"] != 120 || attrs["null"] != false || attrs["comment"] != "the title" || attrs["collate"] != "utf8mb4_bin" {
		t.Fatalf("Attributes(title) = %+v", attrs)
	}
	hc := h.Column(ts, "title")
	if hc.ColumnType != migrations.TypeString {
		t.Fatalf("Column(title).ColumnType = %q", hc.ColumnType)
	}
	cols := h.Columns(ts)
	if _, hasID := cols["id"]; hasID {
		t.Fatal("Columns should exclude primary key id")
	}
	if _, hasTitle := cols["title"]; !hasTitle {
		t.Fatal("Columns missing title")
	}

	// getColumnOption converts collate -> collation and drops nil/empty collate.
	opts := h.ColumnOptions(migrations.Options{"collate": "utf8mb4_bin", "limit": 100})
	if opts["collation"] != "utf8mb4_bin" {
		t.Fatalf("expected collation=utf8mb4_bin, got %+v", opts)
	}
	if _, hasCollate := opts["collate"]; hasCollate {
		t.Fatal("collate key should have been removed")
	}
	optsNil := h.ColumnOptions(migrations.Options{"collate": nil, "comment": ""})
	if _, hasCollate := optsNil["collate"]; hasCollate {
		t.Fatal("nil collate should be removed")
	}
	if _, hasCollation := optsNil["collation"]; hasCollation {
		t.Fatal("nil collate should not produce collation")
	}
}

// Ports: Migrations/Command/BakeMigrationSnapshotCommandTest::testNotEmptySnapshot, Migrations/Command/BakeMigrationSnapshotCommandTest::testNotEmptySnapshotNoLock, Migrations/Command/BakeMigrationSnapshotCommandTest::testAutoIdDisabledSnapshot, Migrations/Command/BakeMigrationSnapshotCommandTest::testSnapshotGenerateOnly, Migrations/Command/BakeMigrationSnapshotCommandTest::testPluginBlog, Migrations/Command/BakeMigrationSnapshotCommandTest::testPluginWithCustomConnection
func TestBakeMigrationSnapshotCore(t *testing.T) {
	ctx := context.Background()
	db := registerDBKind(t, "snap_sqlite", "sqlite")
	a, _ := migrations.NewSqliteAdapter(db, "")
	if err := a.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("posts", nil, a).
		AddColumn("title", migrations.TypeString, migrations.Options{"limit": 200, "null": false}).
		AddIndex([]string{"title"}, migrations.Options{"name": "idx_posts_title"}).
		Create(ctx); err != nil {
		t.Fatal(err)
	}

	// Standard snapshot writes file + lock + marks migrated.
	base1 := t.TempDir()
	cmd := migrations.NewSnapshotCommand().SetBaseDir(base1).SetTimestamp("20240101000001")
	code, out, errOut := runCmd(t, cmd, "Initial", "-c", "snap_sqlite")
	if code != console.CodeSuccess || !strings.Contains(out, "20240101000001_initial.go") {
		t.Fatalf("snapshot: code=%d out=%q err=%q", code, out, errOut)
	}
	lockPath := filepath.Join(base1, "Migrations", "schema-dump-snap_sqlite.lock")
	if _, err := os.Stat(lockPath); err != nil {
		t.Fatalf("lock file missing: %v", err)
	}
	log, _ := a.VersionLog(ctx)
	if len(log) != 1 || log[0].Version != 20240101000001 {
		t.Fatalf("snapshot not marked migrated: %+v", log)
	}

	// --no-lock & --generate-only & --disable-autoid.
	base2 := t.TempDir()
	res, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:          "NoLockGen",
		Connection:    "snap_sqlite",
		BaseDir:       base2,
		DisableAutoID: true,
		NoLock:        true,
		GenerateOnly:  true,
		Timestamp:     "20240101000002",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.NoAutoID || !strings.Contains(res.Code, "m.NoAutoID = true") || res.LockPath != "" {
		t.Fatalf("disabled-autoid/no-lock snapshot unexpected: noAutoID=%v lock=%q", res.NoAutoID, res.LockPath)
	}
	log, _ = a.VersionLog(ctx)
	if len(log) != 1 {
		t.Fatalf("generate-only should not mark migrated, log=%+v", log)
	}

	// Plugin + custom connection.
	plugDir := t.TempDir()
	resPlug, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:       "BlogInitial",
		Connection: "snap_sqlite",
		Plugin:     "Blog",
		PluginDir:  plugDir,
		Timestamp:  "20240101000003",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(resPlug.FilePath, filepath.Join(plugDir, "config", "Migrations")) {
		t.Fatalf("plugin snapshot path = %q", resPlug.FilePath)
	}
}

// Ports: Migrations/Command/BakeMigrationSnapshotCommandTest::testSnapshotPostgresTimestampTzColumn, Migrations/Command/BakeMigrationSnapshotCommandTest::testSnapshotWithNonDefaultCollation, Migrations/Command/BakeMigrationSnapshotCommandTest::testSnapshotWithAutoIdCompatibleSignedPrimaryKeys, Migrations/Command/BakeMigrationSnapshotCommandTest::testSnapshotWithAutoIdIncompatibleSignedPrimaryKeys, Migrations/Command/BakeMigrationSnapshotCommandTest::testSnapshotDiffWithAutoIdIncompatibleUnsignedPrimaryKeys
func TestBakeMigrationSnapshotPostgresAndMysqlAutoId(t *testing.T) {
	ctx := context.Background()
	t.Cleanup(func() { _ = core.AppConfig().Delete("Migrations.unsigned_primary_keys") })

	// PostgreSQL timestamptimezone column.
	pgDB := registerDBKind(t, "snap_pg", "postgres")
	pgA, _ := migrations.NewPostgresAdapter(pgDB, "")
	if err := pgA.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("events", nil, pgA).
		AddColumn("occurred_at", migrations.TypeTimestamp, migrations.Options{"timezone": true}).
		Create(ctx); err != nil {
		t.Fatal(err)
	}
	pgRes, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:       "PgEvents",
		Connection: "snap_pg",
		BaseDir:    t.TempDir(),
		Timestamp:  "20240201000001",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pgRes.Code, `"timezone": true`) {
		t.Fatalf("pg snapshot missing timezone option:\n%s", pgRes.Code)
	}

	// MySQL non-default collation + signed/unsigned auto-id compatibility.
	myDB := registerDBKind(t, "snap_mysql", "mysql")
	myA, _ := migrations.NewMysqlAdapter(myDB, "")
	if err := myA.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("signed_tbl", migrations.Options{"collation": "utf8mb4_bin", "signed": true}, myA).
		AddColumn("code", migrations.TypeString, migrations.Options{"limit": 32}).
		Create(ctx); err != nil {
		t.Fatal(err)
	}

	// Signed PK with unsigned_primary_keys=false -> compatible (NoAutoID=false).
	_ = core.AppConfig().Write("Migrations.unsigned_primary_keys", false)
	rCompat, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:         "CompatSigned",
		Connection:   "snap_mysql",
		BaseDir:      t.TempDir(),
		GenerateOnly: true,
		Timestamp:    "20240201000002",
	})
	if err != nil {
		t.Fatal(err)
	}
	if rCompat.NoAutoID || !strings.Contains(rCompat.Code, `"collation": "utf8mb4_bin"`) {
		t.Fatalf("compat signed snapshot unexpected: noAutoID=%v\n%s", rCompat.NoAutoID, rCompat.Code)
	}

	// Signed PK with unsigned_primary_keys=true -> incompatible (NoAutoID=true).
	_ = core.AppConfig().Write("Migrations.unsigned_primary_keys", true)
	rIncompatSigned, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:         "IncompatSigned",
		Connection:   "snap_mysql",
		BaseDir:      t.TempDir(),
		GenerateOnly: true,
		Timestamp:    "20240201000003",
	})
	if err != nil || !rIncompatSigned.NoAutoID {
		t.Fatalf("incompat signed: noAutoID=%v err=%v", rIncompatSigned.NoAutoID, err)
	}

	// Unsigned PK with unsigned_primary_keys=false -> incompatible (NoAutoID=true).
	if err := migrations.NewTable("unsigned_tbl", migrations.Options{"signed": false}, myA).
		AddColumn("v", migrations.TypeString, nil).
		Create(ctx); err != nil {
		t.Fatal(err)
	}
	_ = core.AppConfig().Write("Migrations.unsigned_primary_keys", false)
	rIncompatUnsigned, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:         "IncompatUnsigned",
		Connection:   "snap_mysql",
		BaseDir:      t.TempDir(),
		GenerateOnly: true,
		Tables:       []string{"unsigned_tbl"},
		Timestamp:    "20240201000004",
	})
	if err != nil || !rIncompatUnsigned.NoAutoID {
		t.Fatalf("incompat unsigned: noAutoID=%v err=%v", rIncompatUnsigned.NoAutoID, err)
	}
}

// Ports: Migrations/Command/BakeMigrationDiffCommandTest::testBakingDiff, Migrations/Command/BakeMigrationDiffCommandTest::testBakingDiffSimple, Migrations/Command/BakeMigrationDiffCommandTest::testBakingDiffAddRemove, Migrations/Command/BakeMigrationDiffCommandTest::testBakeMigrationDiffGenerateOnly, Migrations/Command/BakeMigrationDiffCommandTest::testBakeMigrationDiffInCustomFolder, Migrations/Command/BakeMigrationDiffCommandTest::testBakingDiffWithPluginOnlyIncludesTablesWithTableClasses
func TestBakeMigrationDiffCore(t *testing.T) {
	ctx := context.Background()
	db := registerDBKind(t, "diff_sqlite", "sqlite")
	a, _ := migrations.NewSqliteAdapter(db, "")
	if err := a.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("items", nil, a).
		AddColumn("name", migrations.TypeString, migrations.Options{"limit": 100}).
		AddColumn("old_col", migrations.TypeInteger, nil).
		Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("obsolete", nil, a).
		AddColumn("x", migrations.TypeString, nil).
		Create(ctx); err != nil {
		t.Fatal(err)
	}

	// Dump initial schema into custom folder.
	baseDir := t.TempDir()
	customFolder := "CustomMigrations"
	if _, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:       "Base",
		Connection: "diff_sqlite",
		Source:     customFolder,
		BaseDir:    baseDir,
		Timestamp:  "20240301000001",
	}); err != nil {
		t.Fatal(err)
	}

	// Apply live DB changes: add column, remove column, add table, drop table.
	if err := migrations.NewTable("items", nil, a).
		AddColumn("description", migrations.TypeText, nil).
		RemoveColumn("old_col").
		AddIndex([]string{"name"}, migrations.Options{"name": "idx_items_name"}).
		Update(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("obsolete", nil, a).Drop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("categories", nil, a).AddColumn("label", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}

	// Bake diff with GenerateOnly in custom folder.
	res, err := migrations.GenerateDiff(ctx, migrations.DiffOptions{
		Name:         "UpdateItems",
		Connection:   "diff_sqlite",
		Source:       customFolder,
		BaseDir:      baseDir,
		GenerateOnly: true,
		Timestamp:    "20240301000002",
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		`m.Table("categories"`,
		`AddColumn("description"`,
		`RemoveColumn("old_col")`,
		`AddIndex([]string{"name"}`,
		`m.Table("obsolete", nil).Drop(ctx)`,
	} {
		if !strings.Contains(res.Code, want) {
			t.Fatalf("diff code missing %q:\n%s", want, res.Code)
		}
	}
	if !strings.Contains(res.FilePath, customFolder) {
		t.Fatalf("diff path not in custom folder: %q", res.FilePath)
	}

	// Plugin table filtering only includes specified table classes.
	plugBase := t.TempDir()
	if _, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:       "PlugBase",
		Connection: "diff_sqlite",
		BaseDir:    plugBase,
		Tables:     []string{"items"},
		Timestamp:  "20240301000003",
	}); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("ignored_tbl", nil, a).AddColumn("v", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("items", nil, a).AddColumn("sku", migrations.TypeString, nil).Update(ctx); err != nil {
		t.Fatal(err)
	}
	resPlug, err := migrations.GenerateDiff(ctx, migrations.DiffOptions{
		Name:       "PlugDiff",
		Connection: "diff_sqlite",
		BaseDir:    plugBase,
		Tables:     []string{"items"},
		Timestamp:  "20240301000004",
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(resPlug.Code, "ignored_tbl") || !strings.Contains(resPlug.Code, `"sku"`) {
		t.Fatalf("plugin filtered diff unexpected:\n%s", resPlug.Code)
	}
}

// Ports: Migrations/Command/BakeMigrationDiffCommandTest::testEmptyHistoryNoMigrations, Migrations/Command/BakeMigrationDiffCommandTest::testHistoryNotInSync, Migrations/Command/BakeMigrationDiffCommandTest::testBakingDiffWithAutoIdCompatibleSignedPrimaryKeys, Migrations/Command/BakeMigrationDiffCommandTest::testBakingDiffWithAutoIdIncompatibleSignedPrimaryKeys, Migrations/Command/BakeMigrationDiffCommandTest::testBakingDiffWithAutoIdIncompatibleUnsignedPrimaryKeys
func TestBakeMigrationDiffHistoryErrorsAndMysqlAutoId(t *testing.T) {
	ctx := context.Background()
	t.Cleanup(func() { _ = core.AppConfig().Delete("Migrations.unsigned_primary_keys") })

	// Empty history returns ErrEmptyHistory.
	registerConn(t, "diff_hist")
	if _, err := migrations.GenerateDiff(ctx, migrations.DiffOptions{
		Name:            "EmptyDiff",
		Connection:      "diff_hist",
		BaseDir:         t.TempDir(),
		MigrationSource: migrations.NewSource(),
	}); !errors.Is(err, migrations.ErrEmptyHistory) {
		t.Fatalf("empty history err = %v, want ErrEmptyHistory", err)
	}

	// History not in sync (unapplied migration) returns ErrHistoryNotInSync.
	if _, err := migrations.GenerateDiff(ctx, migrations.DiffOptions{
		Name:            "OutOfSyncDiff",
		Connection:      "diff_hist",
		BaseDir:         t.TempDir(),
		MigrationSource: makeTestSource(),
	}); !errors.Is(err, migrations.ErrHistoryNotInSync) {
		t.Fatalf("out of sync err = %v, want ErrHistoryNotInSync", err)
	}

	// MySQL auto-id compatible / incompatible signed & unsigned primary keys in diff.
	myDB := registerDBKind(t, "diff_mysql", "mysql")
	myA, _ := migrations.NewMysqlAdapter(myDB, "")
	if err := myA.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	baseDir := t.TempDir()
	if _, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:       "EmptySnap",
		Connection: "diff_mysql",
		BaseDir:    baseDir,
		Timestamp:  "20240401000001",
	}); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("new_signed", migrations.Options{"signed": true}, myA).AddColumn("v", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}

	_ = core.AppConfig().Write("Migrations.unsigned_primary_keys", false)
	d1, err := migrations.GenerateDiff(ctx, migrations.DiffOptions{
		Name: "DiffSignedCompat", Connection: "diff_mysql", BaseDir: baseDir, GenerateOnly: true, Timestamp: "20240401000002",
	})
	if err != nil || d1.NoAutoID {
		t.Fatalf("compat signed diff: noAutoID=%v err=%v", d1.NoAutoID, err)
	}

	// Reset lock to empty, check incompatible signed (unsigned_primary_keys=true).
	_ = migrations.WriteSchemaDump(filepath.Join(baseDir, "Migrations", "schema-dump-diff_mysql.lock"), map[string]*schema.TableSchema{})
	_ = core.AppConfig().Write("Migrations.unsigned_primary_keys", true)
	d2, err := migrations.GenerateDiff(ctx, migrations.DiffOptions{
		Name: "DiffSignedIncompat", Connection: "diff_mysql", BaseDir: baseDir, GenerateOnly: true, Timestamp: "20240401000003",
	})
	if err != nil || !d2.NoAutoID {
		t.Fatalf("incompat signed diff: noAutoID=%v err=%v", d2.NoAutoID, err)
	}

	// Check incompatible unsigned (unsigned_primary_keys=false).
	if err := migrations.NewTable("new_unsigned", migrations.Options{"signed": false}, myA).AddColumn("v", migrations.TypeString, nil).Create(ctx); err != nil {
		t.Fatal(err)
	}
	_ = migrations.WriteSchemaDump(filepath.Join(baseDir, "Migrations", "schema-dump-diff_mysql.lock"), map[string]*schema.TableSchema{})
	_ = core.AppConfig().Write("Migrations.unsigned_primary_keys", false)
	d3, err := migrations.GenerateDiff(ctx, migrations.DiffOptions{
		Name: "DiffUnsignedIncompat", Connection: "diff_mysql", BaseDir: baseDir, Tables: []string{"new_unsigned"}, GenerateOnly: true, Timestamp: "20240401000004",
	})
	if err != nil || !d3.NoAutoID {
		t.Fatalf("incompat unsigned diff: noAutoID=%v err=%v", d3.NoAutoID, err)
	}
}

// Ports: Migrations/Command/BakeSeedCommandTest::testBasicBaking, Migrations/Command/BakeSeedCommandTest::testBakeWithApplicationTemplate, Migrations/Command/BakeSeedCommandTest::testPrettifyArray, Migrations/Command/BakeSeedCommandTest::testWithData, Migrations/Command/BakeSeedCommandTest::testWithDataAndFields, Migrations/Command/BakeSeedCommandTest::testWithDataAndLimit
func TestBakeSeedCommand(t *testing.T) {
	ctx := context.Background()
	db := registerDBKind(t, "bake_seed_db", "sqlite")
	a, _ := migrations.NewSqliteAdapter(db, "")
	if err := a.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := migrations.NewTable("articles", nil, a).
		AddColumn("title", migrations.TypeString, nil).
		AddColumn("body", migrations.TypeText, nil).
		Insert(
			migrations.Row{"title": "First", "body": "Body1"},
			migrations.Row{"title": "Second", "body": "Body2"},
			migrations.Row{"title": "Third", "body": "Body3"},
		).
		Create(ctx); err != nil {
		t.Fatal(err)
	}

	baseDir := t.TempDir()
	cmd := migrations.NewBakeSeedCommand().SetBaseDir(baseDir)

	// Basic baking.
	code, out, errOut := runCmd(t, cmd, "Articles", "-c", "bake_seed_db")
	if code != console.CodeSuccess || !strings.Contains(out, "articles_seed.go") {
		t.Fatalf("basic bake seed: code=%d out=%q err=%q", code, out, errOut)
	}

	// PrettifyRows formatting.
	pretty := migrations.PrettifyRows([]migrations.Row{{"title": "Hello", "count": 5}})
	if !strings.Contains(pretty, `"count": 5,`) || !strings.Contains(pretty, `"title": "Hello",`) {
		t.Fatalf("PrettifyRows = %q", pretty)
	}

	// WithData, WithDataAndFields, WithDataAndLimit.
	rAll, err := migrations.GenerateSeed(ctx, migrations.BakeSeedOptions{
		Name: "Articles", Connection: "bake_seed_db", BaseDir: baseDir, WithData: true,
	})
	if err != nil || len(rAll.Rows) != 3 || !strings.Contains(rAll.Code, `"Third"`) {
		t.Fatalf("with data: len=%d err=%v", len(rAll.Rows), err)
	}
	rFields, err := migrations.GenerateSeed(ctx, migrations.BakeSeedOptions{
		Name: "Articles", Connection: "bake_seed_db", BaseDir: baseDir, WithData: true, Fields: []string{"title"},
	})
	if err != nil || strings.Contains(rFields.Code, `"Body1"`) || !strings.Contains(rFields.Code, `"First"`) {
		t.Fatalf("with fields: err=%v code=%s", err, rFields.Code)
	}
	rLimit, err := migrations.GenerateSeed(ctx, migrations.BakeSeedOptions{
		Name: "Articles", Connection: "bake_seed_db", BaseDir: baseDir, WithData: true, Limit: 2,
	})
	if err != nil || len(rLimit.Rows) != 2 {
		t.Fatalf("with limit: len=%d err=%v", len(rLimit.Rows), err)
	}

	// Custom application template override.
	rCustom, err := migrations.GenerateSeed(ctx, migrations.BakeSeedOptions{
		Name:           "Articles",
		Connection:     "bake_seed_db",
		BaseDir:        baseDir,
		CustomTemplate: "// Custom App Template for {{.ClassName}} ({{.Table}})\n",
	})
	if err != nil || !strings.Contains(rCustom.Code, "Custom App Template for ArticlesSeed (articles)") {
		t.Fatalf("custom template: code=%q err=%v", rCustom.Code, err)
	}
}

type EncodingMig struct{ migrations.BaseMigration }

func (m *EncodingMig) Change(ctx context.Context) error {
	if err := m.Table("encoded_bin", migrations.Options{"collation": "utf8mb3_bin"}).
		AddColumn("val", migrations.TypeString, nil).Create(ctx); err != nil {
		return err
	}
	return m.Table("encoded_default", nil).AddColumn("val", migrations.TypeString, nil).Create(ctx)
}

// Ports: Migrations/MigrationsTest::testCreateWithEncoding, Migrations/MigrationsTest::testMigrateSnapshotsBuiltin
func TestMigrationsCreateWithEncodingAndSnapshotsBuiltin(t *testing.T) {
	ctx := context.Background()
	myDB := registerDBKind(t, "enc_mysql", "mysql")
	src := migrations.NewSource().Add(20240701000001, &EncodingMig{})
	fac := migrations.NewMigrations(migrations.Options{"connection": "enc_mysql"}, src, nil)
	if ok, err := fac.Migrate(ctx, nil); err != nil || !ok {
		t.Fatalf("Migrate encoding: (%v, %v)", ok, err)
	}

	coll, err := schema.NewCollection(myDB)
	if err != nil {
		t.Fatal(err)
	}
	tsBin, err := coll.Describe(ctx, "encoded_bin")
	if err != nil {
		t.Fatal(err)
	}
	if tsBin.Options()["collation"] != "utf8mb3_bin" {
		t.Fatalf("encoded_bin collation = %v, want utf8mb3_bin", tsBin.Options()["collation"])
	}
	tsDef, err := coll.Describe(ctx, "encoded_default")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(tsDef.Options()["collation"].(string), "utf8mb4_") {
		t.Fatalf("encoded_default collation = %v, want utf8mb4_*", tsDef.Options()["collation"])
	}

	// Snapshot generation from migrated tables succeeds cleanly.
	snap, err := migrations.GenerateSnapshot(ctx, migrations.SnapshotOptions{
		Name:         "BuiltinSnap",
		Connection:   "enc_mysql",
		BaseDir:      t.TempDir(),
		GenerateOnly: true,
		Timestamp:    "20240701000002",
	})
	if err != nil || !strings.Contains(snap.Code, "encoded_bin") || !strings.Contains(snap.Code, "encoded_default") {
		t.Fatalf("builtin snapshot = (%v, %v)", snap, err)
	}

	if _, err := fac.Rollback(ctx, migrations.Options{"target": "all"}); err != nil {
		t.Fatal(err)
	}
}
