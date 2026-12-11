package managertest

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/migrations"
)

// Ports: Migrations/Config/ConfigTest::testArrayAccessMethods, Migrations/Config/ConfigTest::testUndefinedArrayAccess, Migrations/Config/ConfigTest::testGetEnvironmentMethod, Migrations/Config/ConfigTest::testEnvironmentHasMigrationTable, Migrations/Config/ConfigTest::testGetVersionOrder, Migrations/Config/ConfigTest::testIsVersionOrderCreationTime
func TestConfigCoreAndVersionOrder(t *testing.T) {
	cfg := migrations.NewConfig(map[string]any{
		"foo": "bar",
		"dyn": func(c *migrations.Config) any { return "computed" },
		"environment": map[string]any{
			"connection":      "default",
			"migration_table": "custom_log",
		},
	})
	if !cfg.Has("foo") {
		t.Fatal("Has(foo) = false")
	}
	if v, err := cfg.Get("foo"); err != nil || v != "bar" {
		t.Fatalf("Get(foo) = (%v, %v)", v, err)
	}
	if v, err := cfg.Get("dyn"); err != nil || v != "computed" {
		t.Fatalf("Get(dyn) = (%v, %v)", v, err)
	}
	cfg.Set("baz", 42)
	if v, err := cfg.Get("baz"); err != nil || v != 42 {
		t.Fatalf("Get(baz) = (%v, %v)", v, err)
	}
	cfg.Delete("baz")
	if _, err := cfg.Get("baz"); !errors.Is(err, migrations.ErrInvalidArgument) {
		t.Fatalf("Get(deleted) err = %v", err)
	}

	env := cfg.Environment()
	if env["migration_table"] != "custom_log" || env["version_order"] != migrations.VersionOrderCreation {
		t.Fatalf("Environment() = %+v", env)
	}
	if cfg.VersionOrder() != migrations.VersionOrderCreation || !cfg.IsVersionOrderCreationTime() {
		t.Fatal("expected creation version order")
	}
	cfg.Set("version_order", migrations.VersionOrderExecution)
	if cfg.IsVersionOrderCreationTime() {
		t.Fatal("expected execution version order")
	}
}

// Ports: Migrations/Config/ConfigTest::testGetMigrationBaseClassNameGetsDefaultBaseClass, Migrations/Config/ConfigTest::testGetMigrationBaseClassNameGetsDefaultBaseClassWithNamespace, Migrations/Config/ConfigTest::testGetMigrationBaseClassNameGetsAlternativeBaseClass, Migrations/Config/ConfigTest::testGetMigrationBaseClassNameGetsAlternativeBaseClassWithNamespace, Migrations/Config/ConfigTest::testGetMigrationBaseClassNameNoNamespace, Migrations/Config/ConfigTest::testGetMigrationBaseClassNameNoNamespaceNoDrop
func TestConfigMigrationBaseClassName(t *testing.T) {
	cfg := migrations.NewConfig(nil)
	if got := cfg.MigrationBaseClassName(true); got != "AbstractMigration" {
		t.Fatalf("default drop = %q", got)
	}
	if got := cfg.MigrationBaseClassName(false); got != `Phinx\Migration\AbstractMigration` {
		t.Fatalf("default keep = %q", got)
	}

	cfg.Set("migration_base_class", `App\Migration\CustomMigration`)
	if got := cfg.MigrationBaseClassName(true); got != "CustomMigration" {
		t.Fatalf("alt drop = %q", got)
	}
	if got := cfg.MigrationBaseClassName(false); got != `App\Migration\CustomMigration` {
		t.Fatalf("alt keep = %q", got)
	}

	cfg.Set("migration_base_class", "PlainMigration")
	if got := cfg.MigrationBaseClassName(true); got != "PlainMigration" {
		t.Fatalf("plain drop = %q", got)
	}
	if got := cfg.MigrationBaseClassName(false); got != "PlainMigration" {
		t.Fatalf("plain keep = %q", got)
	}
}

// Ports: Migrations/Config/ConfigTest::testDefaultTemplateStyle, Migrations/Config/ConfigTest::testTemplateStyle, Migrations/Config/ConfigTest::testGetTemplateValuesFalseOnEmpty, Migrations/Config/ConfigTest::testIsDryRunDefaultFalse, Migrations/Config/ConfigTest::testIsDryRunWhenFalse, Migrations/Config/ConfigTest::testIsDryRunWhenNotSet
func TestConfigTemplatesAndDryRunFalse(t *testing.T) {
	cfg := migrations.NewConfig(nil)
	if cfg.TemplateStyle() != migrations.TemplateStyleChange {
		t.Fatalf("default style = %q", cfg.TemplateStyle())
	}
	if cfg.TemplateFile() != "" || cfg.TemplateClass() != "" {
		t.Fatal("empty template values should be empty")
	}
	if cfg.IsDryRun() {
		t.Fatal("default IsDryRun should be false")
	}
	cfg.Set("templates", map[string]any{"style": migrations.TemplateStyleUpDown})
	if cfg.TemplateStyle() != migrations.TemplateStyleUpDown {
		t.Fatalf("style = %q, want up_down", cfg.TemplateStyle())
	}
	cfg.Set("environment", map[string]any{"dryrun": false})
	if cfg.IsDryRun() {
		t.Fatal("dryrun=false should be false")
	}
}

// Ports: Migrations/Config/ConfigTest::testIsDryRunWhenTrue, Migrations/Config/ConfigTest::testGetSeedPath, Migrations/Config/ConfigTest::testGetSeedPathThrowsException, Migrations/Config/ConfigMigrationPathsTest::testGetMigrationPaths, Migrations/Config/ConfigMigrationPathsTest::testGetMigrationPathsThrowsExceptionForNoPath
func TestConfigDryRunTrueAndPaths(t *testing.T) {
	cfg := migrations.NewConfig(map[string]any{
		"environment": map[string]any{"dryrun": true},
		"paths": map[string]any{
			"migrations": []string{"/tmp/mig1", "/tmp/mig2"},
			"seeds":      "/tmp/seeds1",
		},
	})
	if !cfg.IsDryRun() {
		t.Fatal("expected IsDryRun true")
	}
	if p, err := cfg.SeedPath(); err != nil || p != "/tmp/seeds1" {
		t.Fatalf("SeedPath = (%q, %v)", p, err)
	}
	if ps, err := cfg.MigrationPaths(); err != nil || len(ps) != 2 || ps[0] != "/tmp/mig1" {
		t.Fatalf("MigrationPaths = (%v, %v)", ps, err)
	}

	empty := migrations.NewConfig(nil)
	if _, err := empty.SeedPath(); !errors.Is(err, migrations.ErrConfigMissing) {
		t.Fatalf("missing SeedPath err = %v", err)
	}
	if _, err := empty.MigrationPaths(); !errors.Is(err, migrations.ErrConfigMissing) {
		t.Fatalf("missing MigrationPaths err = %v", err)
	}
}

// Ports: Migrations/Config/ConfigSeedPathsTest::testGetSeedPathConvertsStringToArray, Migrations/Config/ConfigSeedPathsTest::testGetSeedPaths, Migrations/Config/ConfigSeedPathsTest::testGetSeedPathsThrowsExceptionForNoPath, Migrations/Config/ConfigSeedTemplatePathsTest::testNoCustomSeedTemplate, Migrations/Config/ConfigSeedTemplatePathsTest::testTemplateAndPathAreSet, Migrations/Config/ConfigSeedTemplatePathsTest::testTemplateIsSetButNoPath
func TestConfigSeedPathsAndTemplates(t *testing.T) {
	c1 := migrations.NewConfig(map[string]any{
		"paths": map[string]any{"seeds": "/a/seeds"},
	})
	if ps, err := c1.SeedPaths(); err != nil || len(ps) != 1 || ps[0] != "/a/seeds" {
		t.Fatalf("string SeedPaths = (%v, %v)", ps, err)
	}
	if tmpl, err := c1.SeedTemplatePath(); err != nil || tmpl != "" {
		t.Fatalf("no custom seed template = (%q, %v)", tmpl, err)
	}

	c2 := migrations.NewConfig(map[string]any{
		"paths":     map[string]any{"seeds": []string{"/a/seeds", "/b/seeds"}},
		"templates": map[string]any{"seedFile": "custom.tmpl"},
	})
	if ps, err := c2.SeedPaths(); err != nil || len(ps) != 2 {
		t.Fatalf("array SeedPaths = (%v, %v)", ps, err)
	}
	if tmpl, err := c2.SeedTemplatePath(); err != nil || tmpl != filepath.Join("/a/seeds", "custom.tmpl") {
		t.Fatalf("custom seed template = (%q, %v)", tmpl, err)
	}

	c3 := migrations.NewConfig(map[string]any{
		"templates": map[string]any{"seedFile": "custom.tmpl"},
	})
	if _, err := c3.SeedPaths(); !errors.Is(err, migrations.ErrConfigMissing) {
		t.Fatalf("missing SeedPaths err = %v", err)
	}
	if _, err := c3.SeedTemplatePath(); !errors.Is(err, migrations.ErrConfigMissing) {
		t.Fatalf("template without seed path err = %v", err)
	}
}

// Ports: Migrations/ConfigurationTraitTest::testGetAdapterName, Migrations/ConfigurationTraitTest::testGetConfig, Migrations/ConfigurationTraitTest::testGetConfigWithConnectionName, Migrations/ConfigurationTraitTest::testGetConfigWithPlugin, Migrations/ConfigurationTraitTest::testGetConfigWithDsnOptions, Migrations/ConfigurationTraitTest::testGetConfigNoMigrationsFolderDebugDisabled
func TestConfigurationTraitConfigAndAdapterNames(t *testing.T) {
	for driver, want := range map[string]string{
		"Mysql":                         "mysql",
		"Postgres":                      "postgres",
		"Sqlite":                        "sqlite",
		`Cake\Database\Driver\Mysql`:    "mysql",
		`Cake\Database\Driver\Sqlite`:   "sqlite",
		`Cake\Database\Driver\Postgres`: "postgres",
	} {
		got, err := migrations.AdapterNameForDriver(driver)
		if err != nil || got != want {
			t.Fatalf("AdapterNameForDriver(%q) = (%q, %v), want %q", driver, got, err, want)
		}
	}
	if _, err := migrations.AdapterNameForDriver("UnknownDriver"); !errors.Is(err, migrations.ErrUnsupportedAdapter) {
		t.Fatalf("unknown driver err = %v", err)
	}

	baseDir := t.TempDir()
	cfg, err := migrations.NewManagerFactory(migrations.Options{"base_dir": baseDir}).CreateConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Connection() != "default" {
		t.Fatalf("default connection = %q", cfg.Connection())
	}
	migPath, _ := cfg.MigrationPath()
	if _, err := os.Stat(migPath); !os.IsNotExist(err) {
		t.Fatalf("debug=false should not create missing migrations dir")
	}

	cfgConn, err := migrations.NewManagerFactory(migrations.Options{"connection": "secondary", "base_dir": baseDir}).CreateConfig()
	if err != nil || cfgConn.Connection() != "secondary" {
		t.Fatalf("custom connection = (%v, %v)", cfgConn, err)
	}

	cfgPlug, err := migrations.NewManagerFactory(migrations.Options{"plugin": "Blog", "base_dir": baseDir}).CreateConfig()
	if err != nil || cfgPlug.Environment()["migration_table"] != "blog_phinxlog" {
		t.Fatalf("plugin config = (%+v, %v)", cfgPlug.Environment(), err)
	}

	t.Cleanup(func() {
		_ = os.RemoveAll(baseDir)
	})
}

// Ports: Migrations/ConfigurationTraitTest::testGetConfigNoMigrationsOrSeedsFolderDebugEnabled, Migrations/ConfigurationTraitTest::testGetConfigNoSeedsFolderDebugDisabled
func TestConfigurationTraitDirectoryCreation(t *testing.T) {
	baseDir := t.TempDir()
	origDebug := core.AppConfig().Read("debug")
	t.Cleanup(func() { _ = core.AppConfig().Write("debug", origDebug) })

	_ = core.AppConfig().Write("debug", false)
	cfgOff, err := migrations.NewManagerFactory(migrations.Options{"base_dir": baseDir, "create_dirs": true}).CreateConfig()
	if err != nil {
		t.Fatal(err)
	}
	seedPath, _ := cfgOff.SeedPath()
	if _, err := os.Stat(seedPath); !os.IsNotExist(err) {
		t.Fatal("debug=false should not create seeds dir")
	}

	_ = core.AppConfig().Write("debug", true)
	cfgOn, err := migrations.NewManagerFactory(migrations.Options{"base_dir": baseDir, "create_dirs": true}).CreateConfig()
	if err != nil {
		t.Fatal(err)
	}
	migPath, _ := cfgOn.MigrationPath()
	seedPath, _ = cfgOn.SeedPath()
	if _, err := os.Stat(migPath); err != nil {
		t.Fatalf("debug=true should create migrations dir: %v", err)
	}
	if _, err := os.Stat(seedPath); err != nil {
		t.Fatalf("debug=true should create seeds dir: %v", err)
	}
}
