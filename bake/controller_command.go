package bake

import (
	"context"
	"path"
	"path/filepath"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/utility"
)

// ControllerCommand is `cake bake controller [<Name>]`, Bake's
// ControllerCommand: it writes a controller with the index, view, add,
// edit and delete actions for a table that `bake model` has baked.
// Without a name it lists the tables it can bake.
type ControllerCommand struct {
	console.BaseCommand
}

// NewControllerCommand returns the command.
func NewControllerCommand() *ControllerCommand { return &ControllerCommand{} }

// Description describes the command in the help listing.
func (c *ControllerCommand) Description() string {
	return "Create a controller with the actions that list, show, add, edit and delete a table's rows."
}

// BuildOptionParser defines the name argument and the options.
func (c *ControllerCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription("Bake a controller skeleton.").
		AddArgument(console.ArgumentConfig{Name: "name", Help: "Name of the controller to bake (without the `Controller` suffix)."}).
		AddOptions(
			console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to get data from."},
			console.OptionConfig{Name: "path", Help: "The directory to write the file to; controller, or controller/<prefix> with --prefix, by default."},
			console.OptionConfig{Name: "package", Help: "The Go package of the file; the last element of --path by default."},
			console.OptionConfig{Name: "model-path", Default: "model", Help: "The directory of the baked table and entity; its import path is read from the nearest go.mod."},
			console.OptionConfig{Name: "force", Short: "f", Boolean: true, Help: "Force overwriting existing files without prompting."},
			console.OptionConfig{Name: "table", Help: "The table name to use if you have non-conventional table names."},
			console.OptionConfig{Name: "prefix", Help: "The namespace/routing prefix to use."},
			console.OptionConfig{Name: "actions", Help: "The comma separated list of actions to generate: index, view, add, edit, delete."},
			console.OptionConfig{Name: "no-actions", Boolean: true, Help: "Do not generate basic CRUD action methods."},
			noTestOption,
		)
}

// Execute bakes the controller, or lists the tables when no name is
// given.
func (c *ControllerCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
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
		io.Out("Possible controllers based on your current database:")
		for _, t := range tables {
			io.Out("- " + utility.Camelize(t, "_"))
		}
		return console.CodeSuccess, nil
	}
	name = utility.Camelize(name, "_")
	io.Quiet("Baking controller class for " + name + "...")

	ctrl := &Controller{Name: name}
	if ctrl.Prefix, err = prefixOption(args); err != nil {
		return console.CodeError, err
	}
	if list, _ := args.Option("actions"); list != "" {
		ctrl.Actions = splitList(list)
	} else if none, _ := args.BooleanOption("no-actions"); !none {
		ctrl.Actions = ControllerActions()
	}
	var opts ModelOptions
	opts.Table, _ = args.Option("table")
	// Without actions the table is optional, as the table locator makes
	// a generic table for any name: a controller for static pages has
	// none. A table named with --table must exist.
	withTable := len(ctrl.Actions) > 0 || opts.Table != ""
	if !withTable {
		table := opts.Table
		if table == "" {
			table = utility.Underscore(name)
		}
		if withTable, err = scanner.HasTable(ctx, table); err != nil {
			return console.CodeError, err
		}
	}
	if withTable {
		if ctrl.Model, err = scanner.Model(ctx, name, opts); err != nil {
			return console.CodeError, err
		}
	}
	modelPath, _ := args.Option("model-path")
	if ctrl.ModelImport, err = ImportPath(modelPath); err != nil {
		return console.CodeError, err
	}
	if ctrl.ModelPkg, err = PackageName(modelPath); err != nil {
		return console.CodeError, err
	}
	dir, _ := args.Option("path")
	if dir == "" {
		dir = "controller"
		if ctrl.Prefix != "" {
			dir = filepath.Join(dir, filepath.FromSlash(strings.ToLower(ctrl.Prefix)))
		}
	}
	pkg, _ := args.Option("package")
	if pkg == "" {
		pkg = path.Base(filepath.ToSlash(filepath.Clean(dir)))
	}
	src, err := ctrl.Source(pkg)
	if err != nil {
		return console.CodeError, err
	}
	force, _ := args.BooleanOption("force")
	if _, err := createFile(io, filepath.Join(dir, ctrl.File()), string(src), force); err != nil {
		return console.CodeError, err
	}
	wiring, err := ControllersWiring(dir, pkg, ctrl.Prefix, ctrl.ModelImport, modelPath)
	if err != nil {
		return console.CodeError, err
	}
	if err := writeWiring(io, dir, ControllersFile, wiring); err != nil {
		return console.CodeError, err
	}
	t, _ := LookupTestType("controller")
	if err := bakeTestUnless(args, io, TestCase{Type: t, Class: name + "Controller", Package: pkg, Dir: dir}, force); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}
