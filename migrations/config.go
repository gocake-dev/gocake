package migrations

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

// Template style constants of the plugin's Config class.
const (
	TemplateStyleChange = "change"
	TemplateStyleUpDown = "up_down"

	DefaultMigrationFolder = "Migrations"
	DefaultSeedFolder      = "Seeds"
)

// ErrConfigMissing is returned when a required configuration key or path is
// not set.
var ErrConfigMissing = errors.New("configuration value missing")

// Config holds migrations configuration (paths, environment, version order,
// template settings, feature flags). It ports Migrations\Config\Config.
type Config struct {
	values map[string]any
}

// NewConfig returns a Config backed by values.
func NewConfig(values map[string]any) *Config {
	cp := map[string]any{}
	maps.Copy(cp, values)
	return &Config{values: cp}
}

// Get reads key, evaluating a func(*Config) any closure if stored there.
func (c *Config) Get(key string) (any, error) {
	v, ok := c.values[key]
	if !ok {
		return nil, fmt.Errorf("%w: identifier %q is not defined", ErrInvalidArgument, key)
	}
	if fn, ok := v.(func(*Config) any); ok {
		return fn(c), nil
	}
	return v, nil
}

// Set stores value under key.
func (c *Config) Set(key string, value any) {
	if c.values == nil {
		c.values = map[string]any{}
	}
	c.values[key] = value
}

// Has reports whether key exists and is non-nil.
func (c *Config) Has(key string) bool {
	v, ok := c.values[key]
	return ok && v != nil
}

// Delete removes key from the configuration.
func (c *Config) Delete(key string) {
	delete(c.values, key)
}

// Environment returns a copy of the environment map with version_order
// populated, or nil if no environment is configured.
func (c *Config) Environment() map[string]any {
	raw, ok := c.values["environment"].(map[string]any)
	if !ok || len(raw) == 0 {
		return nil
	}
	out := make(map[string]any, len(raw)+1)
	maps.Copy(out, raw)
	out["version_order"] = c.VersionOrder()
	return out
}

// MigrationPath returns the first configured migrations directory.
func (c *Config) MigrationPath() (string, error) {
	paths, err := c.MigrationPaths()
	if err != nil {
		return "", err
	}
	return paths[0], nil
}

// MigrationPaths returns all configured migrations directories.
func (c *Config) MigrationPaths() ([]string, error) {
	paths, ok := c.values["paths"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: migrations path missing from config file", ErrConfigMissing)
	}
	return extractConfigPaths(paths["migrations"], "migrations")
}

// SeedPath returns the first configured seeds directory.
func (c *Config) SeedPath() (string, error) {
	paths, err := c.SeedPaths()
	if err != nil {
		return "", err
	}
	return paths[0], nil
}

// SeedPaths returns all configured seeds directories.
func (c *Config) SeedPaths() ([]string, error) {
	paths, ok := c.values["paths"].(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%w: seeds path missing from config file", ErrConfigMissing)
	}
	return extractConfigPaths(paths["seeds"], "seeds")
}

func extractConfigPaths(raw any, label string) ([]string, error) {
	switch v := raw.(type) {
	case string:
		if v == "" {
			return nil, fmt.Errorf("%w: %s path missing from config file", ErrConfigMissing, label)
		}
		return []string{v}, nil
	case []string:
		if len(v) == 0 {
			return nil, fmt.Errorf("%w: %s path missing from config file", ErrConfigMissing, label)
		}
		return v, nil
	default:
		return nil, fmt.Errorf("%w: %s path missing from config file", ErrConfigMissing, label)
	}
}

// MigrationBaseClassName returns the configured migration base class name,
// optionally stripping any leading namespace.
func (c *Config) MigrationBaseClassName(dropNamespace bool) string {
	name, _ := c.values["migration_base_class"].(string)
	if name == "" {
		name = `Phinx\Migration\AbstractMigration`
	}
	if !dropNamespace {
		return name
	}
	if idx := strings.LastIndex(name, `\`); idx >= 0 {
		return name[idx+1:]
	}
	return name
}

// SeedBaseClassName returns the configured seed base class name, optionally
// stripping any leading namespace.
func (c *Config) SeedBaseClassName(dropNamespace bool) string {
	name, _ := c.values["seed_base_class"].(string)
	if name == "" {
		name = `Phinx\Seed\AbstractSeed`
	}
	if !dropNamespace {
		return name
	}
	if idx := strings.LastIndex(name, `\`); idx >= 0 {
		return name[idx+1:]
	}
	return name
}

// Connection returns the configured connection name, or "" if unset.
func (c *Config) Connection() string {
	env, _ := c.values["environment"].(map[string]any)
	conn, _ := env["connection"].(string)
	return conn
}

// TemplateFile returns the configured migration template file path, or "".
func (c *Config) TemplateFile() string {
	tmpl, _ := c.values["templates"].(map[string]any)
	f, _ := tmpl["file"].(string)
	return f
}

// TemplateClass returns the configured migration template class, or "".
func (c *Config) TemplateClass() string {
	tmpl, _ := c.values["templates"].(map[string]any)
	cls, _ := tmpl["class"].(string)
	return cls
}

// TemplateStyle returns TemplateStyleUpDown if explicitly configured, or
// TemplateStyleChange by default.
func (c *Config) TemplateStyle() string {
	tmpl, _ := c.values["templates"].(map[string]any)
	if s, _ := tmpl["style"].(string); s == TemplateStyleUpDown {
		return TemplateStyleUpDown
	}
	return TemplateStyleChange
}

// SeedTemplateFile returns the configured custom seed template file, or "".
func (c *Config) SeedTemplateFile() string {
	tmpl, _ := c.values["templates"].(map[string]any)
	f, _ := tmpl["seedFile"].(string)
	return f
}

// SeedTemplatePath resolves the custom seed template file path, returning an
// error if a seed template is configured without a valid path.
func (c *Config) SeedTemplatePath() (string, error) {
	f := c.SeedTemplateFile()
	if f == "" {
		return "", nil
	}
	if filepath.IsAbs(f) {
		return f, nil
	}
	paths, err := c.SeedPaths()
	if err != nil {
		return "", err
	}
	return filepath.Join(paths[0], f), nil
}

// VersionOrder returns the configured version order ("creation" by default).
func (c *Config) VersionOrder() string {
	if v, ok := c.values["version_order"].(string); ok && v != "" {
		return v
	}
	return VersionOrderCreation
}

// IsVersionOrderCreationTime reports whether version order is creation time.
func (c *Config) IsVersionOrderCreationTime() bool {
	return c.VersionOrder() == VersionOrderCreation
}

// IsDryRun reports whether dry-run mode is enabled in the environment config.
func (c *Config) IsDryRun() bool {
	env, _ := c.values["environment"].(map[string]any)
	v, _ := env["dryrun"].(bool)
	return v
}

// AdapterNameForDriver maps a CakePHP / gocake database driver name to the
// plugin's adapter name (ConfigurationTrait::getAdapterName).
func AdapterNameForDriver(driverName string) (string, error) {
	switch strings.ToLower(driverName) {
	case "mysql", `cake\database\driver\mysql`:
		return "mysql", nil
	case "postgres", "postgresql", `cake\database\driver\postgres`:
		return "postgres", nil
	case "sqlite", `cake\database\driver\sqlite`:
		return "sqlite", nil
	case "sqlserver", `cake\database\driver\sqlserver`:
		return "sqlserver", nil
	default:
		return "", fmt.Errorf("%w: could not infer database type from driver %q", ErrUnsupportedAdapter, driverName)
	}
}

// ManagerFactory constructs a Config and Manager from CLI/runtime options
// (`connection`, `plugin`, `source`, `dry-run`, `version_order`, `base_dir`).
// It ports Migrations\Migration\ManagerFactory.
type ManagerFactory struct {
	options Options
}

// NewManagerFactory returns a ManagerFactory with options.
func NewManagerFactory(options Options) *ManagerFactory {
	cp := Options{}
	maps.Copy(cp, options)
	return &ManagerFactory{options: cp}
}

// CreateConfig builds a Config from the factory's options. If `connection`
// contains "://", it is parsed as a DSN and registered under datasource name
// "tmp" (porting ManagerFactoryTest::testDsnConnection).
func (f *ManagerFactory) CreateConfig() (*Config, error) {
	connName, _ := f.options["connection"].(string)
	if connName == "" {
		connName = "default"
	}
	if strings.Contains(connName, "://") {
		cfg, err := datasource.ParseDSN(connName)
		if err != nil {
			return nil, err
		}
		datasource.Drop("tmp")
		if err := datasource.SetConfig("tmp", cfg); err != nil {
			return nil, err
		}
		connName = "tmp"
	}

	sourceDir, _ := f.options["source"].(string)
	if sourceDir == "" {
		sourceDir = DefaultMigrationFolder
	}
	plugin, _ := f.options["plugin"].(string)
	baseDir, _ := f.options["base_dir"].(string)
	if baseDir == "" {
		baseDir = "config"
	}

	migrationPath := filepath.Join(baseDir, sourceDir)
	seedPath := filepath.Join(baseDir, DefaultSeedFolder)
	if plugin != "" {
		if plugDir, ok := f.options["plugin_dir"].(string); ok && plugDir != "" {
			migrationPath = filepath.Join(plugDir, "config", sourceDir)
			seedPath = filepath.Join(plugDir, "config", DefaultSeedFolder)
		} else {
			migrationPath = filepath.Join("plugins", plugin, "config", sourceDir)
			seedPath = filepath.Join("plugins", plugin, "config", DefaultSeedFolder)
		}
	}

	migrationTable := DefaultSchemaTable
	if plugin != "" {
		migrationTable = strings.ToLower(strings.ReplaceAll(plugin, "/", "_")) + "_phinxlog"
	}
	if mt, ok := f.options["migration_table"].(string); ok && mt != "" {
		migrationTable = mt
	}

	dryRun, _ := f.options["dry-run"].(bool)
	if !dryRun {
		dryRun, _ = f.options["dryrun"].(bool)
	}
	versionOrder, _ := f.options["version_order"].(string)
	if versionOrder == "" {
		versionOrder = VersionOrderCreation
	}

	// Ensure directories exist when debug is enabled and auto_create is requested.
	if debug, _ := core.AppConfig().Read("debug").(bool); debug {
		if createDirs, _ := f.options["create_dirs"].(bool); createDirs {
			_ = os.MkdirAll(migrationPath, 0o750)
			_ = os.MkdirAll(seedPath, 0o750)
		}
	}

	env := map[string]any{
		"connection":      connName,
		"migration_table": migrationTable,
		"dryrun":          dryRun,
	}
	values := map[string]any{
		"paths": map[string]any{
			"migrations": migrationPath,
			"seeds":      seedPath,
		},
		"environment":          env,
		"plugin":               plugin,
		"source":               sourceDir,
		"version_order":        versionOrder,
		"migration_base_class": `Migrations\BaseMigration`,
		"feature_flags": map[string]any{
			"unsigned_primary_keys": core.AppConfig().Read("Migrations.unsigned_primary_keys"),
			"column_null_default":   core.AppConfig().Read("Migrations.column_null_default"),
		},
	}
	return NewConfig(values), nil
}

// CreateManager creates a Manager configured from the factory's options.
func (f *ManagerFactory) CreateManager(ctx context.Context, io *console.ConsoleIo, source *Source, seeds *SeedSource) (*Manager, error) {
	cfg, err := f.CreateConfig()
	if err != nil {
		return nil, err
	}
	connName := cfg.Connection()
	conn, err := datasource.Get(connName)
	if err != nil {
		return nil, err
	}
	db, ok := conn.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("%w: connection %q is not a database connection", ErrInvalidArgument, connName)
	}
	env := cfg.Environment()
	schemaTable, _ := env["migration_table"].(string)
	adapter, err := NewAdapter(db, schemaTable)
	if err != nil {
		return nil, err
	}
	adapter.SetIO(io)
	adapter.SetOptions(Options{
		"migration_table": schemaTable,
		"version_order":   cfg.VersionOrder(),
		"dryrun":          cfg.IsDryRun(),
	})
	if !cfg.IsDryRun() {
		if err := adapter.Connect(ctx); err != nil {
			return nil, err
		}
	}
	if source == nil {
		source = NewSource()
	}
	mgr := NewManager(adapter, source, io)
	mgr.SetConfig(cfg)
	if seeds != nil {
		mgr.SetSeeds(seeds)
	}
	return mgr, nil
}
