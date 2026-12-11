package bake

import (
	"context"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
	"github.com/gocake-dev/gocake/utility"
)

// ModelCommand is `cake bake model [<Name>]`, Bake's ModelCommand: it
// writes the table and entity files of a database table. Without a name
// it lists the tables it can bake.
type ModelCommand struct {
	console.BaseCommand
}

// NewModelCommand returns the command.
func NewModelCommand() *ModelCommand { return &ModelCommand{} }

// Description describes the command in the help listing.
func (c *ModelCommand) Description() string {
	return "Create a table and its entity from a database table."
}

// BuildOptionParser defines the name argument and the options.
func (c *ModelCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{Name: "name", Help: "Name of the model to bake (without the Table suffix). You can use Plugin.name to bake plugin models."}).
		AddOptions(
			console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to get data from."},
			console.OptionConfig{Name: "path", Default: "model", Help: "The directory to write the files to."},
			console.OptionConfig{Name: "package", Help: "The Go package of the files; the last element of --path by default."},
			console.OptionConfig{Name: "force", Short: "f", Boolean: true, Help: "Force overwriting existing files without prompting."},
			console.OptionConfig{Name: "table", Help: "The table name to use if you have non-conventional table names."},
			console.OptionConfig{Name: "no-entity", Boolean: true, Help: "Disable generating an entity class."},
			console.OptionConfig{Name: "no-table", Boolean: true, Help: "Disable generating a table class."},
			console.OptionConfig{Name: "fields", Help: "A comma separated list of fields to make accessible."},
			console.OptionConfig{Name: "no-fields", Boolean: true, Help: "Do not generate the Accessible method."},
			console.OptionConfig{Name: "hidden", Help: "A comma separated list of fields to hide."},
			console.OptionConfig{Name: "no-hidden", Boolean: true, Help: "Do not generate hidden fields."},
			console.OptionConfig{Name: "primary-key", Help: "The primary key if you would like to manually set one. Gocake's ORM needs one column."},
			console.OptionConfig{Name: "display-field", Help: "The displayField if you would like to choose one."},
			console.OptionConfig{Name: "no-validation", Boolean: true, Help: "Do not generate validation rules."},
			console.OptionConfig{Name: "no-rules", Boolean: true, Help: "Do not generate a rules checker."},
			console.OptionConfig{Name: "no-associations", Boolean: true, Help: "Disable generating associations."},
			noTestOption,
		)
}

// Execute bakes the model, or lists the tables when no name is given.
func (c *ModelCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	connName, _ := args.Option("connection")
	conn, err := databaseConnection(connName)
	if err != nil {
		return console.CodeError, err
	}
	scanner, err := NewScanner(conn)
	if err != nil {
		return console.CodeError, err
	}
	name, _ := args.Argument("name")
	if name == "" {
		tables, err := scanner.ListUnskipped(ctx)
		if err != nil {
			return console.CodeError, err
		}
		io.Out("Choose a model to bake from the following:")
		for _, t := range tables {
			io.Out("- " + utility.Camelize(t, "_"))
		}
		return console.CodeSuccess, nil
	}
	opts := modelOptions(args)
	io.Out("One moment while associations are detected.")
	model, err := scanner.Model(ctx, name, opts)
	if err != nil {
		return console.CodeError, err
	}
	dir, _ := args.Option("path")
	pkg, _ := args.Option("package")
	if pkg == "" {
		pkg = path.Base(filepath.ToSlash(filepath.Clean(dir)))
	}
	target := Target{Package: pkg, Connection: connName}
	force, _ := args.BooleanOption("force")
	noTable, _ := args.BooleanOption("no-table")
	noEntity, _ := args.BooleanOption("no-entity")
	// Every file is rendered before any is written, so a model whose entity
	// cannot be generated leaves no table file behind.
	var tableSrc, entitySrc []byte
	if !noTable {
		if tableSrc, err = model.TableSource(target); err != nil {
			return console.CodeError, err
		}
	}
	if !noEntity {
		if entitySrc, err = model.EntitySource(target); err != nil {
			return console.CodeError, err
		}
	}
	if !noTable {
		io.Out("", "Baking table class for "+model.Alias+"...")
		if _, err := createFile(io, filepath.Join(dir, model.TableFile()), string(tableSrc), force); err != nil {
			return console.CodeError, err
		}
	}
	if !noEntity {
		io.Out("", "Baking entity class for "+model.Entity+"...")
		if _, err := createFile(io, filepath.Join(dir, model.EntityFile()), string(entitySrc), force); err != nil {
			return console.CodeError, err
		}
	}
	wiring, err := TablesWiring(dir, pkg)
	if err != nil {
		return console.CodeError, err
	}
	if err := writeWiring(io, dir, TablesFile, wiring); err != nil {
		return console.CodeError, err
	}
	// ModelCommand::bakeTest, for the table it has written.
	if !noTable {
		t, _ := LookupTestType("table")
		if err := bakeTestUnless(args, io, TestCase{Type: t, Class: model.Alias + "Table", Package: pkg, Dir: dir}, force); err != nil {
			return console.CodeError, err
		}
	}
	return console.CodeSuccess, nil
}

// modelOptions reads the options that change what Scanner.Model reads.
func modelOptions(args *console.Arguments) ModelOptions {
	var o ModelOptions
	o.Table, _ = args.Option("table")
	o.DisplayField, _ = args.Option("display-field")
	o.PrimaryKey, _ = args.Option("primary-key")
	o.NoAssociations, _ = args.BooleanOption("no-associations")
	o.NoValidation, _ = args.BooleanOption("no-validation")
	o.NoRules, _ = args.BooleanOption("no-rules")
	o.NoFields, _ = args.BooleanOption("no-fields")
	o.NoHidden, _ = args.BooleanOption("no-hidden")
	if f, _ := args.Option("fields"); f != "" {
		o.Fields = splitList(f)
	}
	if h, _ := args.Option("hidden"); h != "" {
		o.Hidden = splitList(h)
	}
	return o
}

// splitList splits a comma separated option, trimming and dropping empty
// items, as bake's explode/trim/array_filter does.
func splitList(s string) []string {
	out := []string{}
	for item := range strings.SplitSeq(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// databaseConnection returns the named datasource as a database
// connection.
func databaseConnection(name string) (*database.Connection, error) {
	c, err := datasource.Get(name)
	if err != nil {
		return nil, err
	}
	conn, ok := c.(*database.Connection)
	if !ok {
		return nil, fmt.Errorf("%w: the connection %q is a %T, not a database connection", ErrBake, name, c)
	}
	return conn, nil
}
