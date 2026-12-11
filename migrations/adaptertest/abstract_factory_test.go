package adaptertest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Db/Adapter/AbstractAdapterTest::testOptions, Migrations/Db/Adapter/AbstractAdapterTest::testOptionsSetSchemaTableName, Migrations/Db/Adapter/AbstractAdapterTest::testSchemaTableName
func TestAbstractAdapterOptionsAndSchemaTableName(t *testing.T) {
	a := newSqliteAdapter(t)
	if a.SchemaTableName() != migrations.DefaultSchemaTable {
		t.Fatalf("default SchemaTableName = %q, want %q", a.SchemaTableName(), migrations.DefaultSchemaTable)
	}
	a.SetOptions(migrations.Options{"foo": "bar", "migration_table": "custom_log"})
	if !a.HasOption("foo") || a.Option("foo") != "bar" {
		t.Fatalf("option foo = %v, want bar", a.Option("foo"))
	}
	if a.HasOption("missing") || a.Option("missing") != nil {
		t.Fatalf("missing option should be nil")
	}
	if a.SchemaTableName() != "custom_log" {
		t.Fatalf("SchemaTableName after SetOptions = %q, want custom_log", a.SchemaTableName())
	}
	a.SetSchemaTableName("another_log")
	if a.SchemaTableName() != "another_log" {
		t.Fatalf("SchemaTableName after SetSchemaTableName = %q, want another_log", a.SchemaTableName())
	}
}

// Ports: Migrations/Db/Adapter/AbstractAdapterTest::testGetVersionLog, Migrations/Db/Adapter/AbstractAdapterTest::testGetVersionLogInvalidVersionOrderKO, Migrations/Db/Adapter/AbstractAdapterTest::testGetVersionLongDryRun
func TestAbstractAdapterVersionLogAndOrder(t *testing.T) {
	ctx := context.Background()
	a := newSqliteAdapter(t)
	t1 := time.Date(2024, 1, 2, 10, 0, 0, 0, time.UTC)
	t2 := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
	if err := a.Migrated(ctx, 20240101000001, "First", migrations.DirectionUp, t1, t1); err != nil {
		t.Fatal(err)
	}
	if err := a.Migrated(ctx, 20240101000002, "Second", migrations.DirectionUp, t2, t2); err != nil {
		t.Fatal(err)
	}

	// Creation order: sorted by version ASC.
	log, err := a.VersionLog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Version != 20240101000001 || log[1].Version != 20240101000002 {
		t.Fatalf("creation order = %+v", log)
	}

	// Execution order: sorted by start_time ASC, version ASC.
	a.SetOptions(migrations.Options{"version_order": migrations.VersionOrderExecution})
	log, err = a.VersionLog(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Version != 20240101000002 || log[1].Version != 20240101000001 {
		t.Fatalf("execution order = %+v", log)
	}

	// Invalid version_order returns error.
	a.SetOptions(migrations.Options{"version_order": "bogus"})
	if _, err := a.VersionLog(ctx); !errors.Is(err, migrations.ErrInvalidOption) {
		t.Fatalf("invalid version_order err = %v, want ErrInvalidOption", err)
	}

	// Dry-run mode with missing schema table returns empty slice instead of error.
	a.SetOptions(migrations.Options{
		"version_order":   migrations.VersionOrderCreation,
		"migration_table": "nonexistent_phinxlog",
		"dryrun":          true,
	})
	log, err = a.VersionLog(ctx)
	if err != nil || len(log) != 0 {
		t.Fatalf("dry-run missing schema table = (%+v, %v), want empty nil err", log, err)
	}
}

// Ports: Migrations/Db/Adapter/AdapterFactoryTest::testInstanceIsFactory, Migrations/Db/Adapter/AdapterFactoryTest::testRegisterAdapter, Migrations/Db/Adapter/AdapterFactoryTest::testRegisterAdapterFailure, Migrations/Db/Adapter/AdapterFactoryTest::testGetAdapter, Migrations/Db/Adapter/AdapterFactoryTest::testGetAdapterFailure
func TestAdapterFactoryAdapters(t *testing.T) {
	inst1 := migrations.AdapterFactoryInstance()
	inst2 := migrations.AdapterFactoryInstance()
	if inst1 == nil || inst1 != inst2 {
		t.Fatalf("AdapterFactoryInstance should return singleton")
	}

	f := migrations.NewAdapterFactory()
	if err := f.RegisterAdapter("", nil); !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("RegisterAdapter invalid err = %v", err)
	}
	if err := f.RegisterAdapter("custom", nil); !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("RegisterAdapter nil ctor err = %v", err)
	}
	if _, err := f.Adapter("missing", nil); !errors.Is(err, migrations.ErrAdapterNotRegistered) {
		t.Fatalf("Adapter(missing) err = %v", err)
	}

	base := newSqliteAdapter(t)
	if err := f.RegisterAdapter("custom", func(opts migrations.Options) (migrations.Adapter, error) {
		return base.SetOptions(opts), nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := f.Adapter("custom", migrations.Options{"dryrun": true})
	if err != nil || !got.IsDryRunEnabled() {
		t.Fatalf("Adapter(custom) = (%v, %v)", got, err)
	}
	built, err := f.Adapter("sqlite", migrations.Options{"connection": base.Connection()})
	if err != nil || built.AdapterType() != "sqlite" {
		t.Fatalf("Adapter(sqlite) = (%v, %v)", built, err)
	}
}

// Ports: Migrations/Db/Adapter/AdapterFactoryTest::testRegisterWrapper, Migrations/Db/Adapter/AdapterFactoryTest::testRegisterWrapperFailure, Migrations/Db/Adapter/AdapterFactoryTest::testGetWrapper, Migrations/Db/Adapter/AdapterFactoryTest::testGetWrapperFailure
func TestAdapterFactoryWrappers(t *testing.T) {
	f := migrations.NewAdapterFactory()
	base := newSqliteAdapter(t)
	if err := f.RegisterWrapper("", nil); !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("RegisterWrapper invalid err = %v", err)
	}
	if _, err := f.Wrapper("missing", base); !errors.Is(err, migrations.ErrWrapperNotRegistered) {
		t.Fatalf("Wrapper(missing) err = %v", err)
	}
	rec, err := f.Wrapper("record", base)
	if err != nil || rec.WrappedAdapter() != base {
		t.Fatalf("Wrapper(record) = (%v, %v)", rec, err)
	}
	timed, err := f.Wrapper("timed", base)
	if err != nil || timed.WrappedAdapter() != base {
		t.Fatalf("Wrapper(timed) = (%v, %v)", timed, err)
	}
	if err := f.RegisterWrapper("custom_wrap", func(a migrations.Adapter) migrations.Wrapper {
		return migrations.NewTimedOutputAdapter(a)
	}); err != nil {
		t.Fatal(err)
	}
	w, err := f.Wrapper("custom_wrap", base)
	if err != nil || w.WrappedAdapter() != base {
		t.Fatalf("Wrapper(custom_wrap) = (%v, %v)", w, err)
	}
}

// Ports: Migrations/Db/Adapter/RecordingAdapterTest::testRecordingAdapterCanInvertRenameTable
func TestRecordingAdapterCanInvertRenameTable(t *testing.T) {
	ctx := context.Background()
	base := newSqliteAdapter(t)
	mustSave(t, migrations.NewTable("old_name", nil, base).AddColumn("title", migrations.TypeString, nil))

	rec := migrations.NewRecordingAdapter(base)
	mustUpdate(t, migrations.NewTable("old_name", nil, rec).Rename("new_name"))

	inv, err := rec.InvertedCommands()
	if err != nil {
		t.Fatal(err)
	}
	if len(inv) != 1 || inv[0].Kind != migrations.ActionRenameTable || inv[0].Table.Name() != "new_name" || inv[0].NewName != "old_name" {
		t.Fatalf("inverted rename = %+v", inv)
	}
	// Apply forward rename on base, then invert back.
	mustUpdate(t, migrations.NewTable("old_name", nil, base).Rename("new_name"))
	if err := rec.ExecuteInvertedCommands(ctx); err != nil {
		t.Fatal(err)
	}
	ok, err := base.HasTable(ctx, "old_name")
	if err != nil || !ok {
		t.Fatalf("HasTable(old_name) = (%v, %v), want true", ok, err)
	}
}

// Ports: Migrations/Db/Table/ColumnTest::testColumnNullFeatureFlag, Migrations/Db/Table/ColumnTest::testToArrayDefaultLiteralValue, Migrations/Db/Table/TableTest::testGetColumn
func TestColumnFeatureFlagLiteralAndTableGetColumn(t *testing.T) {
	ctx := context.Background()
	t.Cleanup(func() {
		_ = core.AppConfig().Delete("Migrations.column_null_default")
	})

	c := migrations.NewColumn()
	if !c.IsNull() {
		t.Fatalf("default column should be nullable")
	}
	_ = core.AppConfig().Write("Migrations.column_null_default", false)
	c2 := migrations.NewColumn()
	if c2.IsNull() {
		t.Fatalf("column with Migrations.column_null_default=false should be NOT NULL")
	}
	_ = core.AppConfig().Delete("Migrations.column_null_default")

	cLit := migrations.NewColumn().SetName("created").SetType(migrations.TypeDatetime).SetDefault(migrations.Literal("CURRENT_TIMESTAMP"))
	sc := cLit.ToSchemaColumn()
	expr, ok := sc.Default.(schema.Expression)
	if !ok || string(expr) != "CURRENT_TIMESTAMP" {
		t.Fatalf("ToSchemaColumn default = %#v, want schema.Expression(CURRENT_TIMESTAMP)", sc.Default)
	}

	a := newSqliteAdapter(t)
	tbl := migrations.NewTable("items", nil, a)
	mustSave(t, tbl.AddColumn("title", migrations.TypeString, migrations.Options{"limit": 100}))
	got, err := tbl.GetColumn(ctx, "title")
	if err != nil || got == nil || got.Name() != "title" {
		t.Fatalf("GetColumn(title) = (%+v, %v)", got, err)
	}
	missing, err := tbl.GetColumn(ctx, "nope")
	if err != nil || missing != nil {
		t.Fatalf("GetColumn(nope) = (%+v, %v), want nil", missing, err)
	}
}
