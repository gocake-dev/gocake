// Command bake is a standalone gocake code generator that runs against a
// database DSN without importing an application's model package. This lets
// applications regenerate models, controllers, templates, migrations and
// skeletons even after upstream framework API changes break app builds:
//
//	DATABASE_URL=sqlite:///tmp/app.sqlite go run github.com/gocake-dev/gocake/cmd/bake model Companies --force
//	go run github.com/gocake-dev/gocake/cmd/bake --dsn sqlite:///tmp/app.sqlite all Deals --force
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/gocake-dev/gocake/bake"
	"github.com/gocake-dev/gocake/console"
	_ "github.com/gocake-dev/gocake/database"
	"github.com/gocake-dev/gocake/datasource"
)

type bakeApp struct {
	dsn string
}

func (a *bakeApp) Bootstrap(_ context.Context) error {
	if a.dsn == "" {
		return nil
	}
	cfg, err := datasource.ParseDSN(a.dsn)
	if err != nil {
		return fmt.Errorf("DATABASE_URL / --dsn: %w", err)
	}
	datasource.Drop("default")
	return datasource.SetConfig("default", cfg)
}

func (a *bakeApp) Console(c *console.CommandCollection) *console.CommandCollection {
	register := func(prefix string) {
		add := func(name string, cmd console.Command) {
			if prefix != "" {
				name = prefix + " " + name
			}
			c.Add(name, cmd)
		}
		add("model", bake.NewModelCommand())
		add("controller", bake.NewControllerCommand())
		add("template", bake.NewTemplateCommand())
		add("all", bake.NewAllCommand())
		add("migration", bake.NewMigrationCommand())
		add("test", bake.NewTestCommand())
		add("command", bake.NewClassCommand(bake.CommandKind))
		add("middleware", bake.NewClassCommand(bake.MiddlewareKind))
		add("component", bake.NewClassCommand(bake.ComponentKind))
		add("helper", bake.NewClassCommand(bake.HelperKind))
		add("behavior", bake.NewClassCommand(bake.BehaviorKind))
		add("form", bake.NewClassCommand(bake.FormKind))
		add("mailer", bake.NewClassCommand(bake.MailerKind))
		add("cell", bake.NewClassCommand(bake.CellKind))
		add("enum", bake.NewClassCommand(bake.EnumKind))
		add("fixture", bake.NewClassCommand(bake.FixtureKind))
	}
	register("")
	register("bake")
	return c
}

// extractDSN pulls a leading or embedded --dsn <value> / --dsn=<value> flag
// out of argv before handing the remaining arguments to CommandRunner.
func extractDSN(argv []string) (dsn string, rest []string, err error) {
	dsn = os.Getenv("DATABASE_URL")
	rest = make([]string, 0, len(argv))
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		if arg == "--" {
			rest = append(rest, argv[i:]...)
			break
		}
		if v, ok := strings.CutPrefix(arg, "--dsn="); ok {
			dsn = v
			continue
		}
		if arg == "--dsn" {
			if i+1 >= len(argv) {
				return "", nil, fmt.Errorf("--dsn requires a value")
			}
			i++
			dsn = argv[i]
			continue
		}
		rest = append(rest, arg)
	}
	return dsn, rest, nil
}

func run(ctx context.Context, argv []string, io *console.ConsoleIo) (int, error) {
	dsn, rest, err := extractDSN(argv)
	if err != nil {
		return console.CodeError, err
	}
	app := &bakeApp{dsn: dsn}
	if err := app.Bootstrap(ctx); err != nil {
		return console.CodeError, err
	}
	return console.NewCommandRunner(app, "bake").Run(ctx, rest, io)
}

func main() {
	code, err := run(context.Background(), os.Args, console.NewConsoleIo(nil, nil, nil))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if code == console.CodeSuccess {
			code = console.CodeError
		}
	}
	os.Exit(code)
}
