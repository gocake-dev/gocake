package migrations

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
)

// DumpCommand dumps the current database schema to a lock file
// (`schema-dump-<connection>.lock`) in the migrations folder, used when
// baking schema diffs. It ports the plugin's DumpCommand.
type DumpCommand struct {
	console.BaseCommand
	baseDir    string
	pluginDirs map[string]string
}

// NewDumpCommand returns a DumpCommand.
func NewDumpCommand() *DumpCommand {
	return &DumpCommand{}
}

// SetBaseDir sets the base config directory (default "config").
func (c *DumpCommand) SetBaseDir(dir string) *DumpCommand {
	c.baseDir = dir
	return c
}

// SetPluginDir maps plugin to its root directory for plugin dumps.
func (c *DumpCommand) SetPluginDir(plugin, dir string) *DumpCommand {
	if c.pluginDirs == nil {
		c.pluginDirs = map[string]string{}
	}
	c.pluginDirs[plugin] = dir
	return c
}

// Description describes the command in the help listing.
func (c *DumpCommand) Description() string {
	return "Dumps the current schema of the database to be used while baking a diff."
}

// BuildOptionParser defines the command's options.
func (c *DumpCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(
		"Dumps the current schema of the database to be used while baking a diff",
		"",
		"<info>migrations dump -c secondary</info>",
	).AddOptions(
		console.OptionConfig{Name: "plugin", Short: "p", Help: "The plugin to dump migrations for"},
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use"},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultMigrationFolder, Help: "The folder under config that migrations are in"},
	)
}

// Execute writes schema-dump-<connection>.lock to the migrations directory.
func (c *DumpCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	plugin, _ := args.Option("plugin")
	folder, _ := args.Option("source")
	connName, _ := args.Option("connection")
	if connName == "" {
		connName = "default"
	}

	opts := Options{
		"plugin":     plugin,
		"source":     folder,
		"connection": connName,
	}
	if c.baseDir != "" {
		opts["base_dir"] = c.baseDir
	}
	if plugin != "" {
		if dir, ok := c.pluginDirs[plugin]; ok {
			opts["plugin_dir"] = dir
		} else if c.pluginDirs != nil {
			io.Err(fmt.Sprintf("<error>Plugin `%s` could not be found.</error>", plugin))
			return console.CodeError, nil
		}
	}

	cfg, err := NewManagerFactory(opts).CreateConfig()
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	path, err := cfg.MigrationPath()
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	if info, statErr := os.Stat(path); statErr != nil || !info.IsDir() {
		io.Verbose("<info>No migrations directory found, skipping dump.</info>")
		return console.CodeSuccess, nil
	}

	conn, err := datasource.Get(connName)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	db, ok := conn.(*database.Connection)
	if !ok {
		io.Err(fmt.Sprintf("<error>Connection `%s` is not a database connection.</error>", connName))
		return console.CodeError, nil
	}
	collection, err := schema.NewCollection(db)
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	tables, err := NewTableFinder(connName).TableNames(ctx, collection, TableFinderOptions{})
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	dump := make(map[string]*schema.TableSchema, len(tables))
	for _, table := range tables {
		ts, err := collection.Describe(ctx, table)
		if err != nil {
			io.Err("<error>" + err.Error() + "</error>")
			return console.CodeError, nil
		}
		dump[table] = ts
	}

	filePath := filepath.Join(path, "schema-dump-"+connName+".lock")
	io.Verbose(fmt.Sprintf("<info>Writing dump file `%s`...</info>", filePath))
	if err := WriteSchemaDump(filePath, dump); err != nil {
		io.Err(fmt.Sprintf("<error>An error occurred while writing dump file `%s`: %s</error>", filePath, err.Error()))
		return console.CodeError, nil
	}
	io.Verbose(fmt.Sprintf("<info>Dump file `%s` was successfully written</info>", filePath))
	return console.CodeSuccess, nil
}

type dumpedTable struct {
	Name        string                   `json:"name"`
	Columns     []schema.Column          `json:"columns"`
	Indexes     []schema.Index           `json:"indexes,omitempty"`
	Keys        []schema.Index           `json:"keys,omitempty"`
	ForeignKeys []schema.ForeignKey      `json:"foreign_keys,omitempty"`
	Checks      []schema.CheckConstraint `json:"checks,omitempty"`
	Options     map[string]any           `json:"options,omitempty"`
}

func tableToDump(ts *schema.TableSchema) dumpedTable {
	dt := dumpedTable{
		Name:    ts.Name(),
		Options: ts.Options(),
	}
	for _, name := range ts.Columns() {
		if c, err := ts.Column(name); err == nil {
			dt.Columns = append(dt.Columns, c)
		}
	}
	for _, name := range ts.Indexes() {
		if ix, err := ts.Index(name); err == nil {
			dt.Indexes = append(dt.Indexes, ix)
		}
	}
	for _, name := range ts.Constraints() {
		c, err := ts.Constraint(name)
		if err != nil {
			continue
		}
		switch v := c.(type) {
		case *schema.Index:
			dt.Keys = append(dt.Keys, *v)
		case *schema.ForeignKey:
			dt.ForeignKeys = append(dt.ForeignKeys, *v)
		case *schema.CheckConstraint:
			dt.Checks = append(dt.Checks, *v)
		}
	}
	return dt
}

func dumpToTable(dt dumpedTable) *schema.TableSchema {
	ts := schema.NewTableSchema(dt.Name)
	for _, c := range dt.Columns {
		// JSON unmarshals numbers in Default as float64; keep intact.
		ts.AddColumn(c)
	}
	for _, ix := range dt.Indexes {
		_ = ts.AddIndex(ix)
	}
	for _, k := range dt.Keys {
		kCopy := k
		_ = ts.AddConstraint(&kCopy)
	}
	for _, fk := range dt.ForeignKeys {
		fkCopy := fk
		_ = ts.AddConstraint(&fkCopy)
	}
	for _, ck := range dt.Checks {
		ckCopy := ck
		_ = ts.AddConstraint(&ckCopy)
	}
	if len(dt.Options) > 0 {
		ts.SetOptions(dt.Options)
	}
	return ts
}

// WriteSchemaDump serializes a schema snapshot map to path as JSON.
func WriteSchemaDump(path string, dump map[string]*schema.TableSchema) error {
	raw := make(map[string]dumpedTable, len(dump))
	for k, ts := range dump {
		raw[k] = tableToDump(ts)
	}
	data, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// LoadSchemaDump reads a schema snapshot map previously written by
// WriteSchemaDump.
func LoadSchemaDump(path string) (map[string]*schema.TableSchema, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw map[string]dumpedTable
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	dump := make(map[string]*schema.TableSchema, len(raw))
	for k, dt := range raw {
		dump[k] = dumpToTable(dt)
	}
	return dump, nil
}
