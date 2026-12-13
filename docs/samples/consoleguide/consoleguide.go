// Package consoleguide holds tested samples for console, command, and console/consoletest.
package consoleguide

import (
	"context"

	"github.com/gocake-dev/gocake/cakehttp"
	"github.com/gocake-dev/gocake/command"
	"github.com/gocake-dev/gocake/console"
	"github.com/gocake-dev/gocake/core"
	"github.com/gocake-dev/gocake/migrations"
	"github.com/gocake-dev/gocake/routing"
)

// GreetCommand greets the named user from the command line.
type GreetCommand struct {
	console.BaseCommand
}

// BuildOptionParser registers the required name argument and --loud option.
func (c *GreetCommand) BuildOptionParser(p *console.OptionParser) *console.OptionParser {
	p.SetDescription("Greet a user.")
	p.AddArgument(console.ArgumentConfig{Name: "name", Help: "Person to greet", Required: true})
	p.AddOption(console.OptionConfig{Name: "loud", Short: "l", Boolean: true, Help: "Uppercase greeting"})
	return p
}

// Execute writes the greeting to io.
func (c *GreetCommand) Execute(_ context.Context, args *console.Arguments, io *console.ConsoleIo) (int, error) {
	name, _ := args.Argument("name")
	msg := "Hello, " + name
	if loud, _ := args.BooleanOption("loud"); loud {
		msg += "!"
	}
	io.Out(msg)
	return console.CodeSuccess, nil
}

// App registers GreetCommand alongside built-in framework commands.
type App struct{}

// Console attaches GreetCommand and the built-in plugin list command.
func (App) Console(commands *console.CommandCollection) *console.CommandCollection {
	return commands.
		Add("greet", &GreetCommand{}).
		Add("plugin loaded", command.NewPluginLoadedCommand(core.NewPluginCollection(nil)))
}

// RegisterDefaultCommands registers version, inspect, server, dev, routes,
// migrations, and all bake * commands alongside application commands in one call.
func RegisterDefaultCommands(c *console.CommandCollection, app cakehttp.Application, routes *routing.RouteCollection, src *migrations.Source) *console.CommandCollection {
	return command.AddDefaultCommands(c, app, routes, src).
		Add("greet", &GreetCommand{})
}

// DevCSRFMiddleware builds CSRF protection that automatically isolates its
// cookie name per worktree when running under `cake dev` (`GOCAKE_DEV_COOKIE_SUFFIX`).
func DevCSRFMiddleware() cakehttp.Middleware {
	return cakehttp.NewCsrfProtectionMiddleware(cakehttp.DevCsrfConfig(cakehttp.CsrfConfig{HTTPOnly: true}))
}
