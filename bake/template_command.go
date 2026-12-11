package bake

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/utility"
)

// TemplateCommand is `cake bake template [<Name> [<template> [<action>]]]`,
// Bake's TemplateCommand: it writes the index, view, add and edit
// templates of a controller that `bake controller` has baked, or one
// template (under another file name with <action>). Without a name it
// lists the tables it can bake.
type TemplateCommand struct {
	console.BaseCommand
}

// NewTemplateCommand returns the command.
func NewTemplateCommand() *TemplateCommand { return &TemplateCommand{} }

// Description describes the command in the help listing.
func (c *TemplateCommand) Description() string { return "Create a view template." }

// BuildOptionParser defines the arguments and the options.
func (c *TemplateCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription("Bake views for a controller, using built-in templates.").
		AddArgument(console.ArgumentConfig{Name: "name", Help: "Name of the controller views to bake."}).
		AddArgument(console.ArgumentConfig{Name: "template", Help: "Will bake a single action's file. The templates are index, add, edit and view."}).
		AddArgument(console.ArgumentConfig{Name: "action", Help: "Will bake the template in <template> but create the filename named <action>."}).
		AddOptions(
			console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to get data from."},
			console.OptionConfig{Name: "path", Default: "templates", Help: "The application's templates directory; the files go to <path>/<prefix>/<Controller>."},
			console.OptionConfig{Name: "webroot", Help: "The application's webroot, where the theme stylesheet css/style.css is written when it does not exist; by default webroot next to <path>."},
			console.OptionConfig{Name: "model-path", Default: "model", Help: "The directory of the baked table and entity, whose package name the controller's variables avoid."},
			console.OptionConfig{Name: "force", Short: "f", Boolean: true, Help: "Force overwriting existing files without prompting."},
			console.OptionConfig{Name: "table", Help: "The table name to use if you have non-conventional table names."},
			console.OptionConfig{Name: "controller", Help: "The controller name if you have a controller that does not follow conventions."},
			console.OptionConfig{Name: "prefix", Help: "The routing prefix to generate views for."},
			console.OptionConfig{Name: "index-columns", Default: "0", Help: "Limit for the number of index columns."},
		)
}

// Execute bakes the templates, or lists the tables when no name is given.
func (c *TemplateCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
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
		io.Out("Possible tables to bake view templates for based on your current database:")
		for _, t := range tables {
			io.Out("- " + utility.Camelize(t, "_"))
		}
		return console.CodeSuccess, nil
	}
	name = utility.Camelize(name, "_")
	t := &Templates{Name: name}
	if ctrl, _ := args.Option("controller"); ctrl != "" {
		t.Name = ctrl
	}
	if t.Prefix, err = prefixOption(args); err != nil {
		return console.CodeError, err
	}
	modelPath, _ := args.Option("model-path")
	if t.ModelPkg, err = PackageName(modelPath); err != nil {
		return console.CodeError, err
	}
	columns, _ := args.Option("index-columns")
	if t.IndexColumns, err = strconv.Atoi(columns); err != nil || t.IndexColumns < 0 {
		return console.CodeError, fmt.Errorf("%w: --index-columns must be a number of columns, not %q", ErrBake, columns)
	}

	var opts ModelOptions
	opts.Table, _ = args.Option("table")
	if t.Model, err = scanner.Model(ctx, name, opts); err != nil {
		return console.CodeError, err
	}
	if err := hideEntityFields(modelPath, t.Model); err != nil {
		return console.CodeError, err
	}
	t.Targets = map[string]*Model{}
	for _, a := range t.Model.Associations {
		if a.Self || t.Targets[a.Target] != nil {
			continue
		}
		if t.Targets[a.Target], err = scanner.Target(ctx, a.Target); err != nil {
			return console.CodeError, err
		}
		if err := hideEntityFields(modelPath, t.Targets[a.Target]); err != nil {
			return console.CodeError, err
		}
	}

	sub, err := t.Dir()
	if err != nil {
		return console.CodeError, err
	}
	templatesDir, _ := args.Option("path")
	dir := filepath.Join(templatesDir, filepath.FromSlash(sub))
	force, _ := args.BooleanOption("force")
	bakeOne := func(template, action string) error {
		file, err := t.File(action)
		if err != nil {
			return err
		}
		src, err := t.Source(template)
		if err != nil {
			return err
		}
		io.Out("", fmt.Sprintf("Baking `%s` view template file...", action))
		_, err = createFile(io, filepath.Join(dir, file), string(src), force)
		return err
	}
	if template, _ := args.Argument("template"); template != "" {
		action, _ := args.Argument("action")
		if action == "" {
			action = template
		}
		if err := bakeOne(template, action); err != nil {
			return console.CodeError, err
		}
	} else {
		for _, action := range templateActions {
			if err := bakeOne(action, action); err != nil {
				return console.CodeError, err
			}
		}
	}
	// The pages link the theme stylesheet through the layout; a new
	// application gets one with its first baked pages.
	webroot, _ := args.Option("webroot")
	if webroot == "" {
		webroot = filepath.Join(filepath.Dir(filepath.Clean(templatesDir)), "webroot")
	}
	if err := bakeThemeStylesheet(webroot, io); err != nil {
		return console.CodeError, err
	}
	return console.CodeSuccess, nil
}

// ThemeStylesheet is the theme stylesheet's path under an application's
// webroot. The layouts of the bootstrap template set link it after
// Bootstrap (specs/view.md).
const ThemeStylesheet = "css/style.css"

// bakeThemeStylesheet writes the embedded theme stylesheet to
// <webroot>/css/style.css when no file is there. It never overwrites one,
// not even with --force: the stylesheet is the application's own from the
// moment it exists, unlike the pages, which bake regenerates.
func bakeThemeStylesheet(webroot string, io *console.ConsoleIo) error {
	path := filepath.Join(webroot, filepath.FromSlash(ThemeStylesheet))
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&fs.ModeSymlink != 0 {
			return fmt.Errorf("%w: refusing to write theme stylesheet through symlink %s", ErrBake, path)
		}
		return nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: the theme stylesheet %s: %w", ErrBake, path, err)
	}
	src, err := templateFS.ReadFile("templates/webroot/" + ThemeStylesheet)
	if err != nil {
		return fmt.Errorf("%w: the theme stylesheet template: %w", ErrBake, err)
	}
	io.Out("", "Baking the theme stylesheet...")
	_, err = createFile(io, path, string(src), false)
	return err
}

// hideEntityFields marks the model's hidden columns from its baked entity
// in dir (<entity>_entity.go): a field tagged json:"-" is hidden, as
// TemplateCommand reads newEmptyEntity()->getHidden(). Without an entity
// file, or when it hides nothing, token, password and passwd are hidden.
func hideEntityFields(dir string, m *Model) error {
	hidden, err := entityHidden(filepath.Join(dir, m.EntityFile()), m)
	if err != nil {
		return err
	}
	if len(hidden) == 0 {
		for i := range m.Columns {
			m.Columns[i].Hidden = isDefaultHidden(m.Columns[i].Name)
		}
		return nil
	}
	for i := range m.Columns {
		m.Columns[i].Hidden = slices.Contains(hidden, m.Columns[i].Name)
	}
	return nil
}

// entityHidden returns the columns that the struct m.Entity in the Go
// file path leaves out of JSON; none when the file does not exist. A
// field's column is its orm tag's name, or the column bake gave the field.
func entityHidden(path string, m *Model) ([]string, error) {
	src, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%w: reading the entity %s: %w", ErrBake, path, err)
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, src, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("%w: reading the entity %s: %w", ErrBake, path, err)
	}
	var hidden []string
	ast.Inspect(file, func(n ast.Node) bool {
		spec, ok := n.(*ast.TypeSpec)
		if !ok {
			return true
		}
		st, ok := spec.Type.(*ast.StructType)
		if !ok || spec.Name.Name != m.Entity {
			return false
		}
		for _, f := range st.Fields.List {
			if f.Tag == nil || len(f.Names) == 0 {
				continue
			}
			raw, err := strconv.Unquote(f.Tag.Value)
			if err != nil {
				continue
			}
			tag := reflect.StructTag(raw)
			if tag.Get("json") != "-" {
				continue
			}
			for _, name := range f.Names {
				column, _, _ := strings.Cut(tag.Get("orm"), ",")
				if column == "" {
					for _, c := range m.Columns {
						if c.Field == name.Name {
							column = c.Name
						}
					}
				}
				if column != "" {
					hidden = append(hidden, column)
				}
			}
		}
		return false
	})
	return hidden, nil
}
