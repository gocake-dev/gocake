package migrations

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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

// Errors returned by GenerateDiff when migration history cannot be diffed.
var (
	ErrEmptyHistory     = errors.New("no migration history found; bake a snapshot first")
	ErrHistoryNotInSync = errors.New("migration history is not in sync with the database")
)

// TableDiff describes the schema differences for one existing table.
type TableDiff struct {
	Table              string
	AddedColumns       []schema.Column
	RemovedColumns     []schema.Column
	ChangedColumns     []schema.Column
	PrevColumns        map[string]schema.Column
	AddedIndexes       []schema.Index
	RemovedIndexes     []schema.Index
	AddedConstraints   []schema.Constraint
	RemovedConstraints []schema.Constraint
}

// SchemaDiff holds all differences between a previous schema dump and the
// current live database schema.
type SchemaDiff struct {
	AddedTables   []*schema.TableSchema
	RemovedTables []*schema.TableSchema
	ChangedTables []*TableDiff
}

// IsEmpty reports whether there are no schema differences.
func (d *SchemaDiff) IsEmpty() bool {
	return len(d.AddedTables) == 0 && len(d.RemovedTables) == 0 && len(d.ChangedTables) == 0
}

// ComputeSchemaDiff compares previous against current table schemas.
func ComputeSchemaDiff(previous, current map[string]*schema.TableSchema) *SchemaDiff {
	diff := &SchemaDiff{}
	prevNames := sortedKeys(previous)
	currNames := sortedKeys(current)

	for _, name := range currNames {
		if _, ok := previous[name]; !ok {
			diff.AddedTables = append(diff.AddedTables, current[name])
		}
	}
	for _, name := range prevNames {
		if _, ok := current[name]; !ok {
			diff.RemovedTables = append(diff.RemovedTables, previous[name])
		}
	}
	for _, name := range currNames {
		prevTS, ok := previous[name]
		if !ok {
			continue
		}
		currTS := current[name]
		td := diffTable(prevTS, currTS)
		if len(td.AddedColumns) > 0 || len(td.RemovedColumns) > 0 || len(td.ChangedColumns) > 0 ||
			len(td.AddedIndexes) > 0 || len(td.RemovedIndexes) > 0 ||
			len(td.AddedConstraints) > 0 || len(td.RemovedConstraints) > 0 {
			diff.ChangedTables = append(diff.ChangedTables, td)
		}
	}
	return diff
}

func diffTable(prevTS, currTS *schema.TableSchema) *TableDiff {
	td := &TableDiff{
		Table:       currTS.Name(),
		PrevColumns: map[string]schema.Column{},
	}
	for _, name := range prevTS.Columns() {
		prevCol, _ := prevTS.Column(name)
		td.PrevColumns[name] = prevCol
		if !currTS.HasColumn(name) {
			td.RemovedColumns = append(td.RemovedColumns, prevCol)
		}
	}
	for _, name := range currTS.Columns() {
		currCol, _ := currTS.Column(name)
		prevCol, err := prevTS.Column(name)
		if err != nil {
			td.AddedColumns = append(td.AddedColumns, currCol)
		} else if !reflect.DeepEqual(prevCol, currCol) {
			td.ChangedColumns = append(td.ChangedColumns, currCol)
		}
	}
	for _, name := range currTS.Indexes() {
		currIx, _ := currTS.Index(name)
		if prevIx, err := prevTS.Index(name); err != nil || !reflect.DeepEqual(prevIx, currIx) {
			td.AddedIndexes = append(td.AddedIndexes, currIx)
		}
	}
	for _, name := range prevTS.Indexes() {
		prevIx, _ := prevTS.Index(name)
		if currIx, err := currTS.Index(name); err != nil || !reflect.DeepEqual(prevIx, currIx) {
			td.RemovedIndexes = append(td.RemovedIndexes, prevIx)
		}
	}
	for _, name := range currTS.Constraints() {
		currC, err := currTS.Constraint(name)
		if err != nil {
			continue
		}
		if ix, ok := currC.(*schema.Index); ok && ix.Type == schema.ConstraintPrimary {
			continue
		}
		if prevC, err := prevTS.Constraint(name); err != nil || !reflect.DeepEqual(prevC, currC) {
			td.AddedConstraints = append(td.AddedConstraints, currC)
		}
	}
	for _, name := range prevTS.Constraints() {
		prevC, err := prevTS.Constraint(name)
		if err != nil {
			continue
		}
		if ix, ok := prevC.(*schema.Index); ok && ix.Type == schema.ConstraintPrimary {
			continue
		}
		if currC, err := currTS.Constraint(name); err != nil || !reflect.DeepEqual(prevC, currC) {
			td.RemovedConstraints = append(td.RemovedConstraints, prevC)
		}
	}
	return td
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// DiffOptions configures GenerateDiff.
type DiffOptions struct {
	Name            string
	Connection      string
	Plugin          string
	Source          string
	BaseDir         string
	PluginDir       string
	GenerateOnly    bool
	Tables          []string
	Timestamp       string
	MigrationSource *Source
}

// DiffResult describes a generated schema diff migration.
type DiffResult struct {
	Version   int64
	ClassName string
	FilePath  string
	LockPath  string
	Code      string
	NoAutoID  bool
	Diff      *SchemaDiff
}

// GenerateDiff compares the saved schema-dump lock file with the current
// database schema and writes a Go migration file with Up and Down methods.
// It ports BakeMigrationDiffCommand.
func GenerateDiff(ctx context.Context, opts DiffOptions) (*DiffResult, error) {
	if opts.Name == "" {
		opts.Name = "SchemaDiff"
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
		return nil, fmt.Errorf("%w: invalid diff timestamp %q", ErrInvalidArgument, opts.Timestamp)
	}

	migDir := resolveMigrationDir(opts.BaseDir, opts.Plugin, opts.PluginDir, opts.Source)
	lockPath := filepath.Join(migDir, "schema-dump-"+opts.Connection+".lock")

	// Check migration history sync when a MigrationSource is supplied.
	if opts.MigrationSource != nil {
		statuses, err := NewMigrations(Options{
			"connection": opts.Connection,
			"plugin":     opts.Plugin,
		}, opts.MigrationSource, nil).Status(ctx, nil)
		if err != nil {
			return nil, err
		}
		if len(statuses) == 0 {
			return nil, ErrEmptyHistory
		}
		for _, st := range statuses {
			if st.Status != "up" || st.Missing {
				return nil, ErrHistoryNotInSync
			}
		}
	}

	previous, err := LoadSchemaDump(lockPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, ErrEmptyHistory
		}
		return nil, err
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
	current := make(map[string]*schema.TableSchema, len(tables))
	for _, tbl := range tables {
		ts, err := coll.Describe(ctx, tbl)
		if err != nil {
			return nil, err
		}
		current[tbl] = ts
	}

	// Filter previous tables when Only is set (e.g. plugin table classes).
	if len(opts.Tables) > 0 {
		filtered := map[string]*schema.TableSchema{}
		for _, tbl := range opts.Tables {
			if ts, ok := previous[tbl]; ok {
				filtered[tbl] = ts
			}
		}
		previous = filtered
	}

	diff := ComputeSchemaDiff(previous, current)
	helper := NewMigrationHelper(db)
	noAutoID := helper.HasAutoIdIncompatiblePrimaryKey(diff.AddedTables)
	className := utility.Camelize(opts.Name, "_")
	code := renderDiffGo(className, diff, helper, noAutoID)

	if err := os.MkdirAll(migDir, 0o750); err != nil {
		return nil, err
	}
	fileName := fmt.Sprintf("%s_%s.go", opts.Timestamp, utility.Underscore(className))
	filePath := filepath.Join(migDir, fileName)
	if err := os.WriteFile(filePath, []byte(code), 0o600); err != nil {
		return nil, err
	}
	if err := WriteSchemaDump(lockPath, current); err != nil {
		return nil, err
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

	return &DiffResult{
		Version:   version,
		ClassName: className,
		FilePath:  filePath,
		LockPath:  lockPath,
		Code:      code,
		NoAutoID:  noAutoID,
		Diff:      diff,
	}, nil
}

func renderDiffGo(className string, diff *SchemaDiff, helper *MigrationHelper, noAutoID bool) string {
	var b strings.Builder
	b.WriteString("package migrations\n\n")
	b.WriteString("import (\n\t\"context\"\n\n\tmigration \"github.com/gocake-dev/gocake/migrations\"\n)\n\n")
	fmt.Fprintf(&b, "type %s struct{ migration.BaseMigration }\n\n", className)
	if noAutoID {
		fmt.Fprintf(&b, "func (m *%s) Init(context.Context) error {\n\tm.NoAutoID = true\n\treturn nil\n}\n\n", className)
	}

	// Up
	fmt.Fprintf(&b, "func (m *%s) Up(ctx context.Context) error {\n", className)
	for _, ts := range diff.AddedTables {
		writeCreateTableCode(&b, ts, helper, noAutoID)
	}
	for _, td := range diff.ChangedTables {
		writeTableDiffCode(&b, td, helper, false)
	}
	for _, ts := range diff.RemovedTables {
		fmt.Fprintf(&b, "\tif err := m.Table(%q, nil).Drop(ctx); err != nil {\n\t\treturn err\n\t}\n", ts.Name())
	}
	b.WriteString("\treturn nil\n}\n\n")

	// Down
	fmt.Fprintf(&b, "func (m *%s) Down(ctx context.Context) error {\n", className)
	for _, ts := range diff.RemovedTables {
		writeCreateTableCode(&b, ts, helper, noAutoID)
	}
	for _, td := range diff.ChangedTables {
		writeTableDiffCode(&b, td, helper, true)
	}
	for _, ts := range slices.Backward(diff.AddedTables) {
		fmt.Fprintf(&b, "\tif err := m.Table(%q, nil).Drop(ctx); err != nil {\n\t\treturn err\n\t}\n", ts.Name())
	}
	b.WriteString("\treturn nil\n}\n")
	return b.String()
}

func writeTableDiffCode(b *strings.Builder, td *TableDiff, helper *MigrationHelper, reverse bool) {
	fmt.Fprintf(b, "\tif err := m.Table(%q, nil).\n", td.Table)
	if !reverse {
		for _, c := range td.AddedColumns {
			fmt.Fprintf(b, "\t\tAddColumn(%q, %q, %s).\n", c.Name, c.Type, formatGoOptions(colToOpts(c, helper)))
		}
		for _, c := range td.ChangedColumns {
			fmt.Fprintf(b, "\t\tChangeColumn(%q, %q, %s).\n", c.Name, c.Type, formatGoOptions(colToOpts(c, helper)))
		}
		for _, c := range td.RemovedColumns {
			fmt.Fprintf(b, "\t\tRemoveColumn(%q).\n", c.Name)
		}
		for _, ix := range td.AddedIndexes {
			fmt.Fprintf(b, "\t\tAddIndex(%s, %s).\n", formatGoStringSlice(ix.Columns), formatGoOptions(Options{"name": ix.Name}))
		}
		for _, ix := range td.RemovedIndexes {
			fmt.Fprintf(b, "\t\tRemoveIndexByName(%q).\n", ix.Name)
		}
	} else {
		for _, c := range td.RemovedColumns {
			fmt.Fprintf(b, "\t\tAddColumn(%q, %q, %s).\n", c.Name, c.Type, formatGoOptions(colToOpts(c, helper)))
		}
		for _, c := range td.ChangedColumns {
			prev := td.PrevColumns[c.Name]
			fmt.Fprintf(b, "\t\tChangeColumn(%q, %q, %s).\n", prev.Name, prev.Type, formatGoOptions(colToOpts(prev, helper)))
		}
		for _, c := range td.AddedColumns {
			fmt.Fprintf(b, "\t\tRemoveColumn(%q).\n", c.Name)
		}
		for _, ix := range td.RemovedIndexes {
			fmt.Fprintf(b, "\t\tAddIndex(%s, %s).\n", formatGoStringSlice(ix.Columns), formatGoOptions(Options{"name": ix.Name}))
		}
		for _, ix := range td.AddedIndexes {
			fmt.Fprintf(b, "\t\tRemoveIndexByName(%q).\n", ix.Name)
		}
	}
	b.WriteString("\t\tUpdate(ctx); err != nil {\n\t\treturn err\n\t}\n")
}

func colToOpts(c schema.Column, helper *MigrationHelper) Options {
	opts := Options{}
	if c.Length != nil {
		opts["limit"] = *c.Length
	}
	if c.Null != nil {
		opts["null"] = *c.Null
	}
	if c.Default != nil {
		opts["default"] = c.Default
	}
	if c.Comment != "" {
		opts["comment"] = c.Comment
	}
	if helper.isMysql() {
		opts["signed"] = !c.Unsigned
	}
	return opts
}

// DiffCommand is the CLI command `bake migration_diff`.
type DiffCommand struct {
	console.BaseCommand
	source     *Source
	baseDir    string
	pluginDirs map[string]string
	timestamp  string
}

// NewDiffCommand returns a DiffCommand.
func NewDiffCommand(source *Source) *DiffCommand { return &DiffCommand{source: source} }

// SetBaseDir sets the base config directory.
func (c *DiffCommand) SetBaseDir(dir string) *DiffCommand { c.baseDir = dir; return c }

// SetPluginDir maps plugin to its root directory.
func (c *DiffCommand) SetPluginDir(plugin, dir string) *DiffCommand {
	if c.pluginDirs == nil {
		c.pluginDirs = map[string]string{}
	}
	c.pluginDirs[plugin] = dir
	return c
}

// SetTimestamp fixes the generated migration timestamp.
func (c *DiffCommand) SetTimestamp(ts string) *DiffCommand { c.timestamp = ts; return c }

// Description describes the command in the help listing.
func (c *DiffCommand) Description() string {
	return "Bake a migration diff between the schema lock file and the current database."
}

// BuildOptionParser defines the command's arguments and options.
func (c *DiffCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.AddArgument(console.ArgumentConfig{
		Name:     "name",
		Help:     "Name of the diff migration.",
		Required: false,
	}).AddOptions(
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use"},
		console.OptionConfig{Name: "plugin", Short: "p", Help: "Plugin to bake diff for"},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultMigrationFolder, Help: "Folder for migrations"},
		console.OptionConfig{Name: "generate-only", Boolean: true, Help: "Generate diff file without marking it migrated"},
	)
}

// Execute runs the diff generator.
func (c *DiffCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, _ := args.Argument("name")
	connName, _ := args.Option("connection")
	plugin, _ := args.Option("plugin")
	folder, _ := args.Option("source")
	genOnly, _ := args.BooleanOption("generate-only")

	res, err := GenerateDiff(ctx, DiffOptions{
		Name:            name,
		Connection:      connName,
		Plugin:          plugin,
		Source:          folder,
		BaseDir:         c.baseDir,
		PluginDir:       c.pluginDirs[plugin],
		GenerateOnly:    genOnly,
		Timestamp:       c.timestamp,
		MigrationSource: c.source,
	})
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	io.Out(fmt.Sprintf("<info>Wrote diff `%s`</info>", res.FilePath))
	return console.CodeSuccess, nil
}
