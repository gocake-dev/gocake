package bake

import (
	"context"
	"fmt"

	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/utility"
)

// AllCommand is `cake bake all [<Name>]`, Bake's AllCommand: it runs bake
// model, bake controller and bake template for a table, or for every table
// with --everything. Each of them also rewrites its package's wiring
// (tables.go, controllers.go), so the baked code is registered as soon as
// it is written. Without a name it lists the tables it can bake.
type AllCommand struct {
	console.BaseCommand
}

// NewAllCommand returns the command.
func NewAllCommand() *AllCommand { return &AllCommand{} }

// Description describes the command in the help listing.
func (c *AllCommand) Description() string {
	return "Generate the model, controller and templates for a table."
}

// BuildOptionParser defines the name argument and the options.
func (c *AllCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	return p.SetDescription(c.Description()).
		AddArgument(console.ArgumentConfig{Name: "name", Help: "Name of the table to generate code for."}).
		AddOptions(
			console.OptionConfig{Name: "connection", Short: "c", Default: "default", Help: "The datasource connection to get data from."},
			console.OptionConfig{Name: "everything", Boolean: true, Help: "Generate code for all tables."},
			console.OptionConfig{Name: "force", Short: "f", Boolean: true, Help: "Force overwriting existing files without prompting."},
			console.OptionConfig{Name: "prefix", Help: "The namespace/routing prefix of the controller and templates."},
			console.OptionConfig{Name: "model-path", Default: "model", Help: "The directory of the tables and entities."},
			console.OptionConfig{Name: "controller-path", Help: "The directory of the controller; controller, or controller/<prefix> with --prefix, by default."},
			console.OptionConfig{Name: "templates-path", Default: "templates", Help: "The application's templates directory."},
			console.OptionConfig{Name: "webroot", Help: "The application's webroot, for the theme stylesheet; by default webroot next to the templates directory."},
		)
}

// Execute bakes the table's code, every table's with --everything, or
// lists the tables when neither is given. With --everything and --force,
// a table that fails is reported and the others are still baked.
func (c *AllCommand) Execute(ctx context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	connName, _ := args.Option("connection")
	name, _ := args.Argument("name")
	everything, _ := args.BooleanOption("everything")
	force, _ := args.BooleanOption("force")

	io.Out("Bake All")
	io.Hr(0, 63)

	var tables []string
	if name == "" || everything {
		conn, err := databaseConnection(connName)
		if err != nil {
			return console.CodeError, err
		}
		scanner, err := NewScanner(conn)
		if err != nil {
			return console.CodeError, err
		}
		list, err := scanner.ListUnskipped(ctx)
		if err != nil {
			return console.CodeError, err
		}
		for _, t := range RemoveShadowTranslationTables(list) {
			tables = append(tables, utility.Camelize(t, "_"))
		}
		if !everything {
			io.Out("Choose a table to generate from the following:")
			for _, t := range tables {
				io.Out("- " + t)
			}
			return console.CodeSuccess, nil
		}
	} else {
		tables = []string{name}
	}

	common := []string{"--connection", connName}
	if force {
		common = append(common, "--force")
	}
	if quiet, _ := args.BooleanOption("quiet"); quiet {
		common = append(common, "--quiet")
	}
	if verbose, _ := args.BooleanOption("verbose"); verbose {
		common = append(common, "--verbose")
	}
	prefix, _ := args.Option("prefix")
	modelPath, _ := args.Option("model-path")
	controllerPath, _ := args.Option("controller-path")
	templatesPath, _ := args.Option("templates-path")
	templateArgs := []string{"--path", templatesPath, "--model-path", modelPath}
	if webroot, _ := args.Option("webroot"); webroot != "" {
		templateArgs = append(templateArgs, "--webroot", webroot)
	}
	withPrefix := func(argv []string) []string {
		if prefix != "" {
			return append(argv, "--prefix", prefix)
		}
		return argv
	}
	controllerArgs := withPrefix([]string{"--model-path", modelPath})
	if controllerPath != "" {
		controllerArgs = append(controllerArgs, "--path", controllerPath)
	}
	steps := []struct {
		name string
		cmd  interface {
			console.Command
			SetName(string)
		}
		argv []string
	}{
		{"model", NewModelCommand(), []string{"--path", modelPath}},
		{"controller", NewControllerCommand(), controllerArgs},
		{"template", NewTemplateCommand(), withPrefix(templateArgs)},
	}

	errs := 0
	for _, step := range steps {
		step.cmd.SetName(c.RootName() + " bake " + step.name)
		for _, table := range tables {
			argv := append(append([]string{table}, common...), step.argv...)
			code, err := c.ExecuteCommand(ctx, step.cmd, argv, io)
			if err == nil && code == console.CodeSuccess {
				continue
			}
			if !everything || !force {
				if err == nil {
					err = fmt.Errorf("%w: bake %s %s exited with %d", ErrBake, step.name, table, code)
				}
				return console.CodeError, err
			}
			msg := fmt.Sprintf("exit code %d", code)
			if err != nil {
				msg = err.Error()
			}
			io.Error(fmt.Sprintf("Error generating %s for %s: %s", step.name, table, msg))
			errs++
		}
	}
	if errs > 0 {
		io.Warning(fmt.Sprintf("Bake All completed, but with %d errors.", errs))
		return console.CodeError, nil
	}
	io.Success("Bake All complete.")
	return console.CodeSuccess, nil
}
