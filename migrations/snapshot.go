package migrations

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/database/schema"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/utility"
)

// SnapshotOptions configures GenerateSnapshot.
type SnapshotOptions struct {
	Name          string
	Connection    string
	Plugin        string
	Source        string
	BaseDir       string
	PluginDir     string
	DisableAutoID bool
	NoLock        bool
	GenerateOnly  bool
	Tables        []string
	Timestamp     string
}

// SnapshotResult describes a generated schema snapshot migration.
type SnapshotResult struct {
	Version   int64
	ClassName string
	FilePath  string
	LockPath  string
	Code      string
	NoAutoID  bool
	Tables    []string
}

// GenerateSnapshot inspects the database on opts.Connection and writes a Go
// migration file capturing all tables, columns, indexes and foreign keys.
// It ports BakeMigrationSnapshotCommand.
func GenerateSnapshot(ctx context.Context, opts SnapshotOptions) (*SnapshotResult, error) {
	if opts.Name == "" {
		opts.Name = "Initial"
	}
	if opts.Connection == "" {
		opts.Connection = "default"
	}
	if opts.Source == "" {
		opts.Source = DefaultMigrationFolder
	}
	if opts.Timestamp == "" {
		opts.Timestamp = CurrentTimestamp()
	}
	version, err := strconv.ParseInt(opts.Timestamp, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid snapshot timestamp %q", ErrInvalidArgument, opts.Timestamp)
	}

	conn, err := datasource.Get(opts.Connection)
	if err != nil {
		return nil, err
	}
	db, ok := conn.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("%w: connection %q is not a database connection", ErrInvalidArgument, opts.Connection)
	}
	coll, err := schema.NewCollection(db)
	if err != nil {
		return nil, err
	}
	tables, err := NewTableFinder(opts.Connection).TableNames(ctx, coll, TableFinderOptions{Only: opts.Tables})
	if err != nil {
		return nil, err
	}
	slices.Sort(tables)

	schemas := make([]*schema.TableSchema, 0, len(tables))
	dump := make(map[string]*schema.TableSchema, len(tables))
	for _, tbl := range tables {
		ts, err := coll.Describe(ctx, tbl)
		if err != nil {
			return nil, err
		}
		schemas = append(schemas, ts)
		dump[tbl] = ts
	}

	helper := NewMigrationHelper(db)
	noAutoID := opts.DisableAutoID || helper.HasAutoIdIncompatiblePrimaryKey(schemas)
	className := utility.Camelize(opts.Name, "_")
	code := renderSnapshotGo(className, schemas, helper, noAutoID)

	migDir := resolveMigrationDir(opts.BaseDir, opts.Plugin, opts.PluginDir, opts.Source)
	if err := os.MkdirAll(migDir, 0o750); err != nil {
		return nil, err
	}
	fileName := fmt.Sprintf("%s_%s.go", opts.Timestamp, utility.Underscore(className))
	filePath := filepath.Join(migDir, fileName)
	if err := os.WriteFile(filePath, []byte(code), 0o600); err != nil {
		return nil, err
	}

	lockPath := ""
	if !opts.NoLock {
		lockPath = filepath.Join(migDir, "schema-dump-"+opts.Connection+".lock")
		if err := WriteSchemaDump(lockPath, dump); err != nil {
			return nil, err
		}
	}

	if !opts.GenerateOnly {
		adapter, err := NewAdapter(db, SchemaTableNameForPlugin(opts.Plugin))
		if err != nil {
			return nil, err
		}
		if err := adapter.Connect(ctx); err != nil {
			return nil, err
		}
		now := time.Now().UTC()
		if err := adapter.Migrated(ctx, version, className, DirectionUp, now, now); err != nil {
			return nil, err
		}
	}

	return &SnapshotResult{
		Version:   version,
		ClassName: className,
		FilePath:  filePath,
		LockPath:  lockPath,
		Code:      code,
		NoAutoID:  noAutoID,
		Tables:    tables,
	}, nil
}

func resolveMigrationDir(baseDir, plugin, pluginDir, source string) string {
	if baseDir == "" {
		baseDir = "config"
	}
	if plugin != "" {
		if pluginDir != "" {
			return filepath.Join(pluginDir, "config", source)
		}
		return filepath.Join("plugins", plugin, "config", source)
	}
	return filepath.Join(baseDir, source)
}

func renderSnapshotGo(className string, schemas []*schema.TableSchema, helper *MigrationHelper, noAutoID bool) string {
	var b strings.Builder
	b.WriteString("package migrations\n\n")
	b.WriteString("import (\n\t\"context\"\n\n\tmigration \"github.com/gocake-dev/gocake/migrations\"\n)\n\n")
	fmt.Fprintf(&b, "type %s struct{ migration.BaseMigration }\n\n", className)
	if noAutoID {
		fmt.Fprintf(&b, "func (m *%s) Init(context.Context) error {\n\tm.NoAutoID = true\n\treturn nil\n}\n\n", className)
	}
	fmt.Fprintf(&b, "func (m *%s) Up(ctx context.Context) error {\n", className)
	for _, ts := range schemas {
		writeCreateTableCode(&b, ts, helper, noAutoID)
	}
	// Foreign keys are added after all tables are created.
	for _, ts := range schemas {
		writeAddForeignKeysCode(&b, ts, helper)
	}
	b.WriteString("\treturn nil\n}\n\n")

	fmt.Fprintf(&b, "func (m *%s) Down(ctx context.Context) error {\n", className)
	for _, ts := range slices.Backward(schemas) {
		fmt.Fprintf(&b, "\tif err := m.Table(%q, nil).Drop(ctx); err != nil {\n\t\treturn err\n\t}\n", ts.Name())
	}
	b.WriteString("\treturn nil\n}\n")
	return b.String()
}

func writeCreateTableCode(b *strings.Builder, ts *schema.TableSchema, helper *MigrationHelper, noAutoID bool) {
	pks := ts.PrimaryKey()
	tblOpts := Options{}
	if col, ok := ts.Options()["collation"].(string); ok && col != "" {
		tblOpts["collation"] = col
	}
	if noAutoID {
		tblOpts["id"] = false
		if len(pks) > 0 {
			tblOpts["primary_key"] = pks
		}
	}
	fmt.Fprintf(b, "\tif err := m.Table(%q, %s).\n", ts.Name(), formatGoOptions(tblOpts))
	for _, colName := range ts.Columns() {
		if !noAutoID && len(pks) == 1 && pks[0] == colName && colName == "id" {
			continue
		}
		hc := helper.Column(ts, colName)
		colOpts := helper.ColumnOptions(hc.Options)
		if hc.ColumnType == schema.TypeTimestampTimezone {
			colOpts["timezone"] = true
			hc.ColumnType = TypeTimestamp
		}
		fmt.Fprintf(b, "\t\tAddColumn(%q, %q, %s).\n", colName, hc.ColumnType, formatGoOptions(colOpts))
	}
	for _, idxName := range ts.Indexes() {
		ix, err := ts.Index(idxName)
		if err != nil {
			continue
		}
		ixOpts := Options{"name": idxName}
		if ix.Type == schema.IndexFulltext {
			ixOpts["type"] = IndexFulltext
		}
		fmt.Fprintf(b, "\t\tAddIndex(%s, %s).\n", formatGoStringSlice(ix.Columns), formatGoOptions(ixOpts))
	}
	for _, cName := range ts.Constraints() {
		c, err := ts.Constraint(cName)
		if err != nil {
			continue
		}
		ix, ok := c.(*schema.Index)
		if !ok || ix.Type != schema.ConstraintUnique {
			continue
		}
		fmt.Fprintf(b, "\t\tAddIndex(%s, %s).\n", formatGoStringSlice(ix.Columns), formatGoOptions(Options{"name": cName, "unique": true}))
	}
	b.WriteString("\t\tCreate(ctx); err != nil {\n\t\treturn err\n\t}\n")
}

func writeAddForeignKeysCode(b *strings.Builder, ts *schema.TableSchema, helper *MigrationHelper) {
	var fks []*schema.ForeignKey
	for _, cName := range ts.Constraints() {
		c, err := ts.Constraint(cName)
		if err != nil {
			continue
		}
		if fk, ok := c.(*schema.ForeignKey); ok {
			fks = append(fks, fk)
		}
	}
	if len(fks) == 0 {
		return
	}
	fmt.Fprintf(b, "\tif err := m.Table(%q, nil).\n", ts.Name())
	for _, fk := range fks {
		fkOpts := Options{}
		if fk.Name != "" {
			fkOpts["name"] = fk.Name
		}
		if fk.Update != "" {
			fkOpts["update"] = helper.FormatConstraintAction(fk.Update)
		}
		if fk.Delete != "" {
			fkOpts["delete"] = helper.FormatConstraintAction(fk.Delete)
		}
		fmt.Fprintf(b, "\t\tAddForeignKey(%s, %q, %s, %s).\n",
			formatGoStringSlice(fk.Columns), fk.ReferencedTable, formatGoStringSlice(fk.ReferencedColumns), formatGoOptions(fkOpts))
	}
	b.WriteString("\t\tUpdate(ctx); err != nil {\n\t\treturn err\n\t}\n")
}

// SnapshotCommand is the CLI command `bake migration_snapshot`.
type SnapshotCommand struct {
	console.BaseCommand
	baseDir    string
	pluginDirs map[string]string
	timestamp  string
}

// NewSnapshotCommand returns a SnapshotCommand.
func NewSnapshotCommand() *SnapshotCommand { return &SnapshotCommand{} }

// SetBaseDir sets the base config directory.
func (c *SnapshotCommand) SetBaseDir(dir string) *SnapshotCommand { c.baseDir = dir; return c }

// SetPluginDir maps plugin to its root directory.
func (c *SnapshotCommand) SetPluginDir(plugin, dir string) *SnapshotCommand {
	if c.pluginDirs == nil {
		c.pluginDirs = map[string]string{}
	}
	c.pluginDirs[plugin] = dir
	return c
}

// SetTimestamp fixes the generated migration timestamp (for deterministic tests).
func (c *SnapshotCommand) SetTimestamp(ts string) *SnapshotCommand { c.timestamp = ts; return c }

// Description describes the command in the help listing.
func (c *SnapshotCommand) Description() string {
	return "Bake a migration snapshot of the current database schema."
}

// BuildOptionParser defines the command's arguments and options.
func (c *SnapshotCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.AddArgument(console.ArgumentConfig{
		Name:     "name",
		Help:     "Name of the snapshot migration.",
		Required: false,
	}).AddOptions(
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use"},
		console.OptionConfig{Name: "plugin", Short: "p", Help: "Plugin to bake snapshot for"},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultMigrationFolder, Help: "Folder for migrations"},
		console.OptionConfig{Name: "disable-autoid", Boolean: true, Help: "Disable automatic id column generation"},
		console.OptionConfig{Name: "no-lock", Boolean: true, Help: "Do not generate schema dump lock file"},
		console.OptionConfig{Name: "generate-only", Boolean: true, Help: "Generate snapshot file without marking it migrated"},
	)
}

// Execute runs the snapshot generator.
func (c *SnapshotCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, _ := args.Argument("name")
	connName, _ := args.Option("connection")
	plugin, _ := args.Option("plugin")
	folder, _ := args.Option("source")
	disableAutoID, _ := args.BooleanOption("disable-autoid")
	noLock, _ := args.BooleanOption("no-lock")
	genOnly, _ := args.BooleanOption("generate-only")

	res, err := GenerateSnapshot(ctx, SnapshotOptions{
		Name:          name,
		Connection:    connName,
		Plugin:        plugin,
		Source:        folder,
		BaseDir:       c.baseDir,
		PluginDir:     c.pluginDirs[plugin],
		DisableAutoID: disableAutoID,
		NoLock:        noLock,
		GenerateOnly:  genOnly,
		Timestamp:     c.timestamp,
	})
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	io.Out(fmt.Sprintf("<info>Wrote snapshot `%s`</info>", res.FilePath))
	return console.CodeSuccess, nil
}
