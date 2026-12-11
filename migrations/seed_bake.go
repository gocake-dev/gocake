package migrations

import (
	"bytes"
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/template"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/utility"
)

// BakeSeedOptions configures GenerateSeed.
type BakeSeedOptions struct {
	Name           string
	Table          string
	Connection     string
	Source         string
	BaseDir        string
	WithData       bool
	Fields         []string
	Limit          int
	CustomTemplate string
}

// BakeSeedResult describes a generated seed file.
type BakeSeedResult struct {
	ClassName string
	Table     string
	FilePath  string
	Code      string
	Rows      []Row
}

const defaultSeedTemplate = `package seeds

import (
	"context"

	migration "github.com/gocake-dev/gocake/migrations"
)

type {{.ClassName}} struct{ migration.BaseSeed }

func (s *{{.ClassName}}) Run(ctx context.Context) error {
	rows := {{.RowsCode}}
	return s.Table({{printf "%q" .Table}}, nil).Insert(rows...).SaveData(ctx)
}
`

// PrettifyRows formats a slice of Row maps as readable, deterministic Go
// source code (the Go counterpart of BakeSeedCommand::prettifyArray).
func PrettifyRows(rows []Row) string {
	if len(rows) == 0 {
		return "[]migration.Row{}"
	}
	var b strings.Builder
	b.WriteString("[]migration.Row{\n")
	for _, row := range rows {
		keys := slices.Sorted(maps.Keys(row))
		b.WriteString("\t\t{\n")
		for _, k := range keys {
			fmt.Fprintf(&b, "\t\t\t%q: %s,\n", k, formatGoValue(row[k]))
		}
		b.WriteString("\t\t},\n")
	}
	b.WriteString("\t}")
	return b.String()
}

// GenerateSeed creates a Go seed file for opts.Name (and optionally exports
// existing rows from opts.Table when WithData is true). It ports
// BakeSeedCommand.
func GenerateSeed(ctx context.Context, opts BakeSeedOptions) (*BakeSeedResult, error) {
	if opts.Name == "" {
		return nil, fmt.Errorf("%w: seed name is required", ErrInvalidArgument)
	}
	className := utility.Camelize(opts.Name, "_")
	if !strings.HasSuffix(className, "Seed") {
		className += "Seed"
	}
	table := opts.Table
	if table == "" {
		table = utility.Underscore(strings.TrimSuffix(className, "Seed"))
	}
	if opts.Connection == "" {
		opts.Connection = "default"
	}
	if opts.Source == "" {
		opts.Source = DefaultSeedFolder
	}
	if opts.BaseDir == "" {
		opts.BaseDir = "config"
	}

	var rows []Row
	if opts.WithData {
		conn, err := datasource.Get(opts.Connection)
		if err != nil {
			return nil, err
		}
		db, ok := conn.(*database.Connection)
		if !ok {
			return nil, fmt.Errorf("%w: connection %q is not a database connection", ErrInvalidArgument, opts.Connection)
		}
		adapter, err := NewAdapter(db, "")
		if err != nil {
			return nil, err
		}
		colExpr := "*"
		if len(opts.Fields) > 0 {
			quoted := make([]string, len(opts.Fields))
			for i, f := range opts.Fields {
				quoted[i] = adapter.QuoteColumnName(strings.TrimSpace(f))
			}
			colExpr = strings.Join(quoted, ", ")
		}
		query := fmt.Sprintf("SELECT %s FROM %s", colExpr, adapter.QuoteTableName(table))
		if opts.Limit > 0 {
			query += fmt.Sprintf(" LIMIT %d", opts.Limit)
		}
		fetched, err := adapter.FetchAll(ctx, query)
		if err != nil {
			return nil, err
		}
		for _, r := range fetched {
			rows = append(rows, Row(r))
		}
	}

	tmplText := defaultSeedTemplate
	if opts.CustomTemplate != "" {
		tmplText = opts.CustomTemplate
	}
	tmpl, err := template.New("seed").Parse(tmplText)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := tmpl.Execute(&buf, map[string]any{
		"ClassName": className,
		"Table":     table,
		"Rows":      rows,
		"RowsCode":  PrettifyRows(rows),
	}); err != nil {
		return nil, err
	}
	code := buf.String()

	dir := filepath.Join(opts.BaseDir, opts.Source)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, err
	}
	filePath := filepath.Join(dir, utility.Underscore(className)+".go")
	if err := os.WriteFile(filePath, []byte(code), 0o600); err != nil {
		return nil, err
	}

	return &BakeSeedResult{
		ClassName: className,
		Table:     table,
		FilePath:  filePath,
		Code:      code,
		Rows:      rows,
	}, nil
}

// BakeSeedCommand is the CLI command `bake seed`.
type BakeSeedCommand struct {
	console.BaseCommand
	baseDir        string
	customTemplate string
}

// NewBakeSeedCommand returns a BakeSeedCommand.
func NewBakeSeedCommand() *BakeSeedCommand { return &BakeSeedCommand{} }

// SetBaseDir sets the base config directory.
func (c *BakeSeedCommand) SetBaseDir(dir string) *BakeSeedCommand { c.baseDir = dir; return c }

// SetCustomTemplate overrides the seed template (application template override).
func (c *BakeSeedCommand) SetCustomTemplate(tmpl string) *BakeSeedCommand {
	c.customTemplate = tmpl
	return c
}

// Description describes the command in the help listing.
func (c *BakeSeedCommand) Description() string {
	return "Bake a database seed file."
}

// BuildOptionParser defines the command's arguments and options.
func (c *BakeSeedCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.AddArgument(console.ArgumentConfig{
		Name:     "name",
		Help:     "Name of the seed to bake.",
		Required: true,
	}).AddOptions(
		console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to use"},
		console.OptionConfig{Name: "table", Help: "The database table to seed"},
		console.OptionConfig{Name: "data", Boolean: true, Help: "Export data from the table into the seed"},
		console.OptionConfig{Name: "fields", Help: "Comma-separated list of fields to include with --data"},
		console.OptionConfig{Name: "limit", Help: "Maximum number of rows to include with --data"},
		console.OptionConfig{Name: "source", Short: "s", Default: DefaultSeedFolder, Help: "Folder for seeds"},
	)
}

// Execute generates the seed file.
func (c *BakeSeedCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, _ := args.Argument("name")
	connName, _ := args.Option("connection")
	table, _ := args.Option("table")
	withData, _ := args.BooleanOption("data")
	fieldsRaw, _ := args.Option("fields")
	limitRaw, _ := args.Option("limit")
	folder, _ := args.Option("source")

	var fields []string
	if fieldsRaw != "" {
		for _, f := range strings.Split(fieldsRaw, ",") {
			if s := strings.TrimSpace(f); s != "" {
				fields = append(fields, s)
			}
		}
	}
	limit := 0
	if limitRaw != "" {
		var err error
		if limit, err = strconv.Atoi(limitRaw); err != nil || limit < 0 {
			io.Err("<error>invalid --limit value</error>")
			return console.CodeError, nil
		}
	}

	res, err := GenerateSeed(ctx, BakeSeedOptions{
		Name:           name,
		Table:          table,
		Connection:     connName,
		Source:         folder,
		BaseDir:        c.baseDir,
		WithData:       withData,
		Fields:         fields,
		Limit:          limit,
		CustomTemplate: c.customTemplate,
	})
	if err != nil {
		io.Err("<error>" + err.Error() + "</error>")
		return console.CodeError, nil
	}
	io.Out(fmt.Sprintf("<info>Wrote seed `%s`</info>", res.FilePath))
	return console.CodeSuccess, nil
}
